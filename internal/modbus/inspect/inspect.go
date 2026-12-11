// Package inspect annotates Modbus TCP ADUs field by field for the frame
// inspector (docs/ux/workflows.md §6): every byte of a frame belongs to
// exactly one field, and each field has a name, a value as people read it
// and the specification section that defines it, for example
// "Byte count 20 (2 × 10 registers), APP §6.3".
//
// Annotation describes frames; it decides nothing. The client validates
// responses (packages modbus and modbus/client), and a frame the client
// rejected is annotated as far as it goes, with the field that breaks a
// rule marked by a Problem. Any byte sequence can be annotated: malformed,
// truncated and oversized input never causes a panic.
package inspect

import (
	"encoding/binary"
	"fmt"
	"strconv"
	"strings"

	"github.com/emanuel-sonnek/modbusly/internal/modbus"
)

// Field is one field of a frame.
type Field struct {
	// Offset and Length locate the field's bytes in the ADU.
	Offset int
	Length int
	// Name names the field as the specification does, for example
	// "Transaction identifier".
	Name string
	// Value is the field's meaning, for example "10 (0x000A)".
	Value string
	// Spec is the section that defines the field, for example "TCP §3.1.3".
	Spec string
	// Problem says how the field departs from the specification or from
	// the request it answers; empty if it does not.
	Problem string
}

// Section references used for every frame.
const (
	specMBAP      = "TCP §3.1.3"
	specException = "APP §7"
	specDeviceID  = "APP §6.21"
)

// mbapSize is the size of the MBAP header (TCP §3.1.3).
const mbapSize = 7

// Request annotates a request ADU, MBAP header included.
func Request(adu []byte) []Field {
	a := &annotator{b: adu}
	a.header(nil)
	fc, ok := a.function(nil)
	if !ok {
		a.endsEarly()
		return a.fields
	}
	pdu := adu[mbapSize:]
	known := decoded(fc)
	switch fc {
	case modbus.ReadCoils, modbus.ReadDiscreteInputs:
		a.requestRange(fc, "Quantity of "+bitItems(fc), 2000)
	case modbus.ReadHoldingRegisters, modbus.ReadInputRegisters:
		a.requestRange(fc, "Quantity of "+registerItems(fc), 125)
	case modbus.WriteSingleCoil:
		a.address("Output address", fc.Section())
		a.coilValue(fc.Section(), nil)
	case modbus.WriteSingleRegister:
		a.address("Register address", fc.Section())
		a.u16("Register value", fc.Section(), registerValue, nil)
	case modbus.WriteMultipleCoils:
		q, ok := a.requestRange(fc, "Quantity of outputs", 1968)
		if ok && a.byteCount(fc.Section(), (q+7)/8) {
			a.bits(fc.Section(), "Outputs", int(binary.BigEndian.Uint16(pdu[1:])), q)
		}
	case modbus.WriteMultipleRegisters:
		q, ok := a.requestRange(fc, "Quantity of registers", 123)
		if ok && a.byteCount(fc.Section(), 2*q) {
			a.registers(fc.Section(), int(binary.BigEndian.Uint16(pdu[1:])), q)
		}
	case modbus.EncapsulatedInterfaceTransport:
		if mei, ok := a.meiType(nil); ok && mei == modbus.MEIReadDeviceIdentification {
			known = true
			a.u8("Read Device ID code", specDeviceID, readDeviceIDCode, nil)
			a.u8("Object ID", specDeviceID, objectName, nil)
		}
	}
	a.trailing(known, fc.Section())
	return a.fields
}

// Response annotates a response ADU, MBAP header included. req is the
// request ADU it answers: its transaction identifier, unit identifier,
// function code and quantities are what the response is compared with.
// A req that is not a complete request leaves those comparisons out.
func Response(adu, req []byte) []Field {
	r := parseRequest(req)
	a := &annotator{b: adu}
	a.header(r)
	fc, ok := a.function(r)
	if !ok {
		a.endsEarly()
		return a.fields
	}
	if fc.IsException() {
		a.u8("Exception code", specException, exceptionName, nil)
		a.trailing(true, specException)
		return a.fields
	}
	known := decoded(fc)
	switch fc {
	case modbus.ReadCoils, modbus.ReadDiscreteInputs:
		n, matches, ok := a.responseByteCount(fc, r, func(q int) (int, string) {
			return (q + 7) / 8, fmt.Sprintf("⌈%d %s / 8⌉", q, bitItems(fc))
		})
		if ok {
			// With the byte count the request asks for, the bits beyond the
			// quantity are padding; otherwise every bit is shown.
			count := 8 * n
			if matches {
				count = r.quantity()
			}
			a.bits(fc.Section(), bitStatusName(fc), r.address(), count)
		}
	case modbus.ReadHoldingRegisters, modbus.ReadInputRegisters:
		n, _, ok := a.responseByteCount(fc, r, func(q int) (int, string) {
			return 2 * q, fmt.Sprintf("2 × %d %s", q, registerItems(fc))
		})
		if ok {
			// A register cut short is shown as truncated.
			a.registers(fc.Section(), r.address(), (n+1)/2)
		}
	case modbus.WriteSingleCoil:
		a.address("Output address", fc.Section(), r.echo(0))
		a.coilValue(fc.Section(), r.echo(2))
	case modbus.WriteSingleRegister:
		a.address("Register address", fc.Section(), r.echo(0))
		a.u16("Register value", fc.Section(), registerValue, r.echo(2))
	case modbus.WriteMultipleCoils:
		a.address("Starting address", fc.Section(), r.echo(0))
		a.u16("Quantity of outputs", fc.Section(), decimal, r.echo(2))
	case modbus.WriteMultipleRegisters:
		a.address("Starting address", fc.Section(), r.echo(0))
		a.u16("Quantity of registers", fc.Section(), decimal, r.echo(2))
	case modbus.EncapsulatedInterfaceTransport:
		if mei, ok := a.meiType(r.echo(0)); ok && mei == modbus.MEIReadDeviceIdentification {
			known = true
			a.deviceIdentification(r)
		}
	}
	a.trailing(known, fc.Section())
	return a.fields
}

// request is the context a response is compared with: the PDU data of a
// complete request ADU.
type request struct {
	transactionID, unitID []byte
	function              modbus.FunctionCode
	data                  []byte
}

// parseRequest returns the context of req, or nil if req is not a
// complete ADU with a function code.
func parseRequest(req []byte) *request {
	if len(req) <= mbapSize {
		return nil
	}
	return &request{
		transactionID: req[0:2],
		unitID:        req[6:7],
		function:      modbus.FunctionCode(req[7]),
		data:          req[mbapSize+1:],
	}
}

// echo returns the two request data bytes at i, which a response repeats,
// or nil if r has none there.
func (r *request) echo(i int) []byte {
	if r == nil || len(r.data) < i+2 {
		return nil
	}
	return r.data[i : i+2]
}

// address returns the starting address of a read request, or 0.
func (r *request) address() int {
	if b := r.echo(0); b != nil {
		return int(binary.BigEndian.Uint16(b))
	}
	return 0
}

// quantity returns the quantity of a read request, or -1 if unknown.
func (r *request) quantity() int {
	if b := r.echo(2); b != nil {
		return int(binary.BigEndian.Uint16(b))
	}
	return -1
}

// annotator walks one frame and collects its fields.
type annotator struct {
	b      []byte
	at     int
	fields []Field
}

func (a *annotator) left() int { return len(a.b) - a.at }

// take adds a field of n bytes and returns them. If fewer than n bytes are
// left, the remaining bytes become the field, marked as truncated, and ok
// is false; nothing is added if no byte is left.
func (a *annotator) take(n int, name, spec string) (f *Field, b []byte, ok bool) {
	if a.left() == 0 {
		return nil, nil, false
	}
	if a.left() < n {
		got := a.left()
		a.add(Field{Name: name, Spec: spec, Length: got,
			Value:   hexBytes(a.b[a.at:]),
			Problem: fmt.Sprintf("truncated: %d of %d bytes", got, n)})
		return nil, nil, false
	}
	b = a.b[a.at : a.at+n]
	f = a.add(Field{Name: name, Spec: spec, Length: n})
	return f, b, true
}

// add appends f at the current position and advances past it.
func (a *annotator) add(f Field) *Field {
	f.Offset = a.at
	a.at += f.Length
	a.fields = append(a.fields, f)
	return &a.fields[len(a.fields)-1]
}

// endsEarly marks a frame that ends before its function code at its last
// field, unless that field is already marked.
func (a *annotator) endsEarly() {
	if len(a.fields) == 0 {
		return
	}
	if last := &a.fields[len(a.fields)-1]; last.Problem == "" {
		last.Problem = "the frame ends here; an ADU has at least the 7-byte MBAP header and a function code"
	}
}

// header annotates the MBAP header (TCP §3.1.3), comparing the
// identifiers with those of request r if given.
func (a *annotator) header(r *request) {
	var tid, unit []byte
	if r != nil {
		tid, unit = r.transactionID, r.unitID
	}
	a.u16("Transaction identifier", specMBAP, hex16, tid)
	if f, b, ok := a.take(2, "Protocol identifier", specMBAP); ok {
		v := binary.BigEndian.Uint16(b)
		f.Value = decimal(v)
		if v == 0 {
			f.Value = "0 (Modbus)"
		} else {
			f.Problem = "must be 0 for Modbus"
		}
	}
	if f, b, ok := a.take(2, "Length", specMBAP); ok {
		v := int(binary.BigEndian.Uint16(b))
		f.Value = fmt.Sprintf("%d bytes follow (unit identifier and PDU)", v)
		if got := len(a.b) - 6; v != got {
			f.Problem = fmt.Sprintf("announces %d bytes, but %d follow", v, got)
		}
	}
	if f, b, ok := a.take(1, "Unit identifier", specMBAP); ok {
		f.Value = fmt.Sprintf("%d (0x%02X)", b[0], b[0])
		if unit != nil && b[0] != unit[0] {
			f.Problem = fmt.Sprintf("differs from the request's %d (0x%02X); a server copies it (TCP §3.1.3), a device addressed directly may ignore it (TCP §4.4.1.3)", unit[0], unit[0])
		}
	}
}

// function annotates the function code. For a response it checks that the
// code answers request r: the request's code, or that code plus 0x80 for
// an exception response (TCP §4.4.1.3, APP §7).
func (a *annotator) function(r *request) (modbus.FunctionCode, bool) {
	spec := "APP §4.1"
	f, b, ok := a.take(1, "Function code", spec)
	if !ok {
		return 0, false
	}
	fc := modbus.FunctionCode(b[0])
	switch {
	case fc.IsException():
		req := fc &^ 0x80
		f.Value = fmt.Sprintf("0x%02X: exception response to %s", byte(fc), functionLabel(req))
		f.Spec = specException
	case fc == 0:
		f.Value = "0x00"
		f.Problem = "function code 0 is not valid"
	default:
		f.Value = functionLabel(fc)
		if s := fc.Section(); s != "" {
			f.Spec = s
		}
	}
	if r != nil && fc != r.function && fc != r.function|0x80 {
		f.Problem = fmt.Sprintf("does not answer request 0x%02X (expected 0x%02X or 0x%02X)", byte(r.function), byte(r.function), byte(r.function|0x80))
	}
	return fc, true
}

// requestRange annotates the starting address and quantity of a read or
// multiple write request and checks the quantity against 1..max (APP
// §6.1–§6.4, §6.11, §6.12) and the end of the address space.
func (a *annotator) requestRange(fc modbus.FunctionCode, quantityName string, max int) (int, bool) {
	start, ok := a.address("Starting address", fc.Section())
	if !ok {
		return 0, false
	}
	f, b, ok := a.take(2, quantityName, fc.Section())
	if !ok {
		return 0, false
	}
	q := int(binary.BigEndian.Uint16(b))
	f.Value = decimal(uint16(q))
	switch {
	case q < 1 || q > max:
		f.Problem = fmt.Sprintf("must be 1 to %d", max)
	case start+q > 65536:
		f.Problem = fmt.Sprintf("the range ends beyond address 65535 (last address %d)", start+q-1)
	}
	return q, true
}

// address annotates a 2-byte address, compared with echo if given.
func (a *annotator) address(name, spec string, echo ...[]byte) (int, bool) {
	var e []byte
	if len(echo) > 0 {
		e = echo[0]
	}
	f, ok := a.u16(name, spec, func(v uint16) string { return fmt.Sprintf("%d (0x%04X)", v, v) }, e)
	if !ok {
		return 0, false
	}
	return int(binary.BigEndian.Uint16(a.b[f.Offset:])), true
}

// u16 annotates a 2-byte big-endian field (APP §4.2). If echo is given,
// the field must repeat it.
func (a *annotator) u16(name, spec string, format func(uint16) string, echo []byte) (*Field, bool) {
	f, b, ok := a.take(2, name, spec)
	if !ok {
		return nil, false
	}
	v := binary.BigEndian.Uint16(b)
	f.Value = format(v)
	if echo != nil {
		if want := binary.BigEndian.Uint16(echo); v != want {
			f.Problem = "does not echo the request's " + format(want)
		}
	}
	return f, true
}

// u8 annotates a 1-byte field. If echo is given, the field must repeat
// its first byte.
func (a *annotator) u8(name, spec string, format func(byte) string, echo []byte) (byte, bool) {
	f, b, ok := a.take(1, name, spec)
	if !ok {
		return 0, false
	}
	f.Value = format(b[0])
	if len(echo) > 0 && b[0] != echo[0] {
		f.Problem = "does not echo the request's " + format(echo[0])
	}
	return b[0], true
}

// coilValue annotates the output value of Write Single Coil: 0xFF00 or
// 0x0000 (APP §6.5).
func (a *annotator) coilValue(spec string, echo []byte) {
	f, ok := a.u16("Output value", spec, func(v uint16) string {
		switch v {
		case 0xFF00:
			return "0xFF00 (ON)"
		case 0x0000:
			return "0x0000 (OFF)"
		}
		return hex16(v)
	}, echo)
	if ok && f.Problem == "" {
		if v := binary.BigEndian.Uint16(a.b[f.Offset:]); v != 0xFF00 && v != 0x0000 {
			f.Problem = "must be 0xFF00 (ON) or 0x0000 (OFF)"
		}
	}
}

// byteCount annotates the byte count of a multiple write request, which
// must be want (APP §6.11, §6.12).
func (a *annotator) byteCount(spec string, want int) bool {
	f, b, ok := a.take(1, "Byte count", spec)
	if !ok {
		return false
	}
	f.Value = fmt.Sprintf("%d bytes follow", b[0])
	if int(b[0]) != want {
		f.Problem = fmt.Sprintf("must be %d for the quantity", want)
	}
	if int(b[0]) != a.left() {
		if f.Problem == "" {
			f.Problem = fmt.Sprintf("announces %d bytes, but %d follow", b[0], a.left())
		}
	}
	return true
}

// responseByteCount annotates the byte count of a read response and
// compares it with the size the request asks for (want gives it and its
// derivation). It returns the number of value bytes that follow, at most
// the byte count, and whether the byte count is the one asked for.
func (a *annotator) responseByteCount(fc modbus.FunctionCode, r *request, want func(int) (int, string)) (n int, matches, ok bool) {
	f, b, ok := a.take(1, "Byte count", fc.Section())
	if !ok {
		return 0, false, false
	}
	n = int(b[0])
	f.Value = fmt.Sprintf("%d bytes follow", n)
	if q := r.quantity(); q >= 0 {
		w, how := want(q)
		f.Value = fmt.Sprintf("%d bytes follow (%s = %d)", n, how, w)
		matches = n == w
		if !matches {
			f.Problem = fmt.Sprintf("must be %d for the requested quantity", w)
		}
	}
	if n > a.left() && f.Problem == "" {
		f.Problem = fmt.Sprintf("announces %d bytes, but %d follow", n, a.left())
	}
	return min(n, a.left()), matches, true
}

// bits annotates packed bits one byte per field, least significant bit
// first (APP §6.1, §6.2, §6.11). count is the number of bits that are
// meaningful; set bits beyond it are marked, because they must be 0.
func (a *annotator) bits(spec, name string, start, count int) {
	for i := 0; 8*i < count && a.left() > 0; i++ {
		first := start + 8*i
		n := min(8, count-8*i)
		f, b, _ := a.take(1, fmt.Sprintf("%s at %s", name, addressSpan(first, n)), spec)
		var states []string
		for bit := range n {
			states = append(states, onOff(b[0]>>bit&1 == 1))
		}
		f.Value = fmt.Sprintf("0x%02X: %s", b[0], strings.Join(states, " "))
		if pad := b[0] >> n; n < 8 && pad != 0 {
			f.Problem = "unused high bits must be 0"
		}
	}
}

// registers annotates up to count 16-bit registers (APP §4.2), one field
// each.
func (a *annotator) registers(spec string, start, count int) {
	for i := range count {
		if _, ok := a.u16(fmt.Sprintf("Register at address %d", start+i), spec, registerValue, nil); !ok {
			return
		}
	}
}

// meiType annotates the MEI type of 0x2B (APP §6.19), compared with echo
// if given.
func (a *annotator) meiType(echo []byte) (modbus.MEIType, bool) {
	b, ok := a.u8("MEI type", "APP §6.19", func(v byte) string {
		switch modbus.MEIType(v) {
		case modbus.MEIReadDeviceIdentification:
			return "0x0E: Read Device Identification"
		case modbus.MEICANopenGeneralReference:
			return "0x0D: CANopen General Reference"
		}
		return fmt.Sprintf("0x%02X: reserved", v)
	}, echo)
	return modbus.MEIType(b), ok
}

// deviceIdentification annotates the rest of a Read Device Identification
// response (APP §6.21).
func (a *annotator) deviceIdentification(r *request) {
	var codeEcho []byte
	if r != nil && len(r.data) >= 2 {
		codeEcho = r.data[1:2]
	}
	if _, ok := a.u8("Read Device ID code", specDeviceID, readDeviceIDCode, codeEcho); !ok {
		return
	}
	if f, b, ok := a.take(1, "Conformity level", specDeviceID); ok {
		l := modbus.ConformityLevel(b[0])
		f.Value = l.String()
		if !l.Valid() {
			f.Problem = "must be 0x01–0x03 or 0x81–0x83"
		}
	} else {
		return
	}
	if f, b, ok := a.take(1, "More Follows", specDeviceID); ok {
		switch b[0] {
		case 0x00:
			f.Value = "0x00: no more objects"
		case 0xFF:
			f.Value = "0xFF: more objects follow in another transaction"
		default:
			f.Value = fmt.Sprintf("0x%02X", b[0])
			f.Problem = "must be 0x00 or 0xFF"
		}
	} else {
		return
	}
	if _, ok := a.u8("Next object ID", specDeviceID, objectName, nil); !ok {
		return
	}
	f, b, ok := a.take(1, "Number of objects", specDeviceID)
	if !ok {
		return
	}
	n := int(b[0])
	f.Value = strconv.Itoa(n)
	for i := 1; i <= n; i++ {
		id, ok := a.u8(fmt.Sprintf("Object %d: ID", i), specDeviceID, objectName, nil)
		if !ok {
			return
		}
		length, ok := a.u8(fmt.Sprintf("Object %d: length", i), specDeviceID, func(v byte) string { return fmt.Sprintf("%d bytes", v) }, nil)
		if !ok {
			return
		}
		if length == 0 {
			continue
		}
		vf, v, ok := a.take(int(length), fmt.Sprintf("Object %d: %s", i, modbus.DeviceObjectName(id)), specDeviceID)
		if !ok {
			return
		}
		vf.Value = objectValue(v)
	}
}

// trailing annotates whatever follows the annotated fields. If known, the
// frame's layout is known and the bytes break it; otherwise they are the
// data of a function this package does not decode, which is not
// interpreted.
func (a *annotator) trailing(known bool, spec string) {
	if a.left() == 0 {
		return
	}
	n := a.left()
	f := Field{Length: n, Value: hexBytes(a.b[a.at:])}
	if known {
		f.Name, f.Problem = "Unexpected data", fmt.Sprintf("%d bytes beyond the fields of this function code", n)
	} else {
		f.Name, f.Spec = "Data", spec
		f.Value = fmt.Sprintf("%d bytes, not interpreted: %s", n, f.Value)
	}
	a.add(f)
}

// decoded reports whether this package annotates every field of fc; for
// 0x2B that depends on the MEI type.
func decoded(fc modbus.FunctionCode) bool {
	switch fc {
	case modbus.ReadCoils, modbus.ReadDiscreteInputs, modbus.ReadHoldingRegisters, modbus.ReadInputRegisters,
		modbus.WriteSingleCoil, modbus.WriteSingleRegister, modbus.WriteMultipleCoils, modbus.WriteMultipleRegisters:
		return true
	}
	return false
}

// functionLabel is "0x03: Read Holding Registers", or the code with its
// category if it has no public name (APP §5).
func functionLabel(fc modbus.FunctionCode) string {
	if name := fc.Name(); name != "" {
		return fmt.Sprintf("0x%02X: %s", byte(fc), name)
	}
	cat := modbus.ClassifyRequest(modbus.PDU{Function: fc})
	return fmt.Sprintf("0x%02X (%v)", byte(fc), cat)
}

func bitItems(fc modbus.FunctionCode) string {
	if fc == modbus.ReadDiscreteInputs {
		return "inputs"
	}
	return "coils"
}

func bitStatusName(fc modbus.FunctionCode) string {
	if fc == modbus.ReadDiscreteInputs {
		return "Input status"
	}
	return "Coil status"
}

func registerItems(fc modbus.FunctionCode) string {
	if fc == modbus.ReadInputRegisters {
		return "input registers"
	}
	return "registers"
}

// addressSpan is "address 8" or "addresses 8–15".
func addressSpan(first, n int) string {
	if n == 1 {
		return fmt.Sprintf("address %d", first)
	}
	return fmt.Sprintf("addresses %d–%d", first, first+n-1)
}

func onOff(on bool) string {
	if on {
		return "ON"
	}
	return "OFF"
}

func decimal(v uint16) string       { return strconv.Itoa(int(v)) }
func hex16(v uint16) string         { return fmt.Sprintf("0x%04X", v) }
func registerValue(v uint16) string { return fmt.Sprintf("%d (0x%04X)", v, v) }

func exceptionName(v byte) string {
	c := modbus.ExceptionCode(v)
	return fmt.Sprintf("0x%02X: %v", v, c)
}

func readDeviceIDCode(v byte) string {
	c := modbus.ReadDeviceIDCode(v)
	switch {
	case c.Stream():
		return fmt.Sprintf("0x%02X: %v (stream access)", v, c)
	case c == modbus.ReadDeviceIDIndividual:
		return "0x04: individual access"
	}
	return fmt.Sprintf("0x%02X: not defined", v)
}

func objectName(v byte) string {
	return fmt.Sprintf("0x%02X: %s", v, modbus.DeviceObjectName(v))
}

// objectValue shows an identification object's value: quoted text if
// every byte is printable ASCII, hexadecimal otherwise.
func objectValue(b []byte) string {
	for _, c := range b {
		if c < 0x20 || c > 0x7E {
			return hexBytes(b) + " (not printable ASCII)"
		}
	}
	return strconv.Quote(string(b))
}

// hexBytes is "01 02 03".
func hexBytes(b []byte) string {
	var s strings.Builder
	for i, c := range b {
		if i > 0 {
			s.WriteByte(' ')
		}
		fmt.Fprintf(&s, "%02x", c)
	}
	return s.String()
}
