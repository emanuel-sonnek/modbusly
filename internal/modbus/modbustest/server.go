// Package modbustest provides a deterministic Modbus TCP server for tests
// of the packages that use the Modbus client, in the manner of
// net/http/httptest. It is imported only by tests and never enters the
// binary.
package modbustest

import (
	"bytes"
	"encoding/binary"
	"io"
	"net"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/emanuel-sonnek/modbusly/internal/modbus/mbap"
)

// Server is a deterministic Modbus TCP server on a loopback port that
// answers the read function codes 0x01–0x04, the write function codes
// 0x05, 0x06, 0x0F, 0x10 and 0x16, 0x17, the file record function codes
// 0x14 and 0x15, Read FIFO Queue 0x18, Read Device Identification 0x2B /
// 0x0E if configured, and the user-defined function code 0x64, which it
// answers with its request data reversed. The data tables and files start
// with fixed contents; writes change coils, holding registers and file
// records, so that a read-back shows what a write did. It needs no script:
// it serves every connection on its own.
//
// It is written independently of package modbus's codecs: it parses
// requests and packs responses itself, following APP §6.1–§6.6, §6.11,
// §6.12, §6.14–§6.18, §6.21 and the order of checks in their state
// diagrams (Figures 11–16, 21–28, 30), so integration tests compare two
// implementations rather than one with itself. It is not an
// interoperability test; that needs independent servers.
type Server struct {
	ln  net.Listener
	cfg Config
	// requests counts the request ADUs received on all connections.
	requests atomic.Int64

	mu sync.Mutex
	// coils, registers and records hold the items written so far; the
	// others still have their initial contents, CoilAt,
	// HoldingRegisterAt and FileRecordAt.
	coils     map[int]bool
	registers map[int]uint16
	records   map[fileRecord]uint16
	// open counts the connections being served; changed is closed and
	// replaced whenever it changes.
	open    int
	changed chan struct{}
	// exchanges holds the bytes of every request and response, in the
	// order the requests arrived.
	exchanges []Exchange
}

// Exchange is one request ADU as the server read it from the connection
// and the response ADU as it wrote it, byte for byte.
type Exchange struct {
	Request, Response []byte
}

// fileRecord is the location of one record: file number and record number.
type fileRecord struct{ file, record int }

// Config is the fixed behaviour of a Server.
type Config struct {
	// Size is the number of items in each data table; reads beyond it get
	// exception 02. Files 1 to Files have min(Size, 10000) records each.
	Size int
	// Unsupported function codes get exception 01; Failing ones get
	// exception 04 after the request passed every check.
	Unsupported []byte
	Failing     []byte
	// Identity is the device identification served by 0x2B / 0x0E; nil
	// answers 0x2B with exception 01.
	Identity *Identity
}

// Identity is the device identification of a Server (APP §6.21).
type Identity struct {
	Conformity byte
	Objects    map[byte]string
	// Segment is the largest object list, in bytes, of one stream
	// response; 0 means as much as fits into the PDU, 246 bytes.
	Segment int
}

// Deterministic initial contents of the four data tables, as functions of
// the address, chosen so that neighbouring items differ.

// CoilAt is the initial state of the coil at address a.
func CoilAt(a int) bool { return a%3 == 0 }

// DiscreteInputAt is the state of the discrete input at address a.
func DiscreteInputAt(a int) bool { return a%5 == 1 || a%7 == 0 }

// HoldingRegisterAt is the initial value of the holding register at
// address a.
func HoldingRegisterAt(a int) uint16 { return uint16(a*7) ^ 0xA55A }

// InputRegisterAt is the value of the input register at address a.
func InputRegisterAt(a int) uint16 { return uint16(0xFFFF - a) }

// Files is the number of files, numbered from 1; requests for other
// files get exception 02.
const Files = 10

// FileRecordAt is the initial contents of a record. Records of one file
// differ from each other and from the same record of the other files.
func FileRecordAt(file, record int) uint16 { return uint16(file<<12^record*5) ^ 0x0C3C }

// NewServer starts a server with configuration cfg. It and all its
// connections are closed when the test ends.
func NewServer(t testing.TB, cfg Config) *Server {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	s := &Server{
		ln:        ln,
		cfg:       cfg,
		coils:     map[int]bool{},
		registers: map[int]uint16{},
		records:   map[fileRecord]uint16{},
		changed:   make(chan struct{}),
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	var conns []net.Conn
	closed := false
	wg.Go(func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			if closed {
				mu.Unlock()
				conn.Close()
				return
			}
			conns = append(conns, conn)
			s.addOpen(1)
			wg.Go(func() {
				defer s.addOpen(-1)
				s.serve(conn)
			})
			mu.Unlock()
		}
	})
	t.Cleanup(func() {
		ln.Close()
		mu.Lock()
		closed = true
		for _, conn := range conns {
			conn.Close()
		}
		mu.Unlock()
		wg.Wait()
	})
	return s
}

// Addr returns the server's address as "127.0.0.1:port".
func (s *Server) Addr() string { return s.ln.Addr().String() }

// Requests returns the number of request ADUs received so far on all
// connections.
func (s *Server) Requests() int64 { return s.requests.Load() }

// Exchanges returns the bytes of every request received and response sent
// so far on all connections, in the order the requests arrived. A request
// whose response could not be written has the response the server tried
// to write.
func (s *Server) Exchanges() []Exchange {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.exchanges)
}

func (s *Server) addOpen(d int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.open += d
	close(s.changed)
	s.changed = make(chan struct{})
}

// WaitOpenConnections waits up to timeout until exactly n connections are
// being served and fails the test otherwise. A connection stops being
// served once the server has read the end of its stream, so this shows
// that a client closed its connection.
func (s *Server) WaitOpenConnections(t testing.TB, n int, timeout time.Duration) {
	t.Helper()
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	for {
		s.mu.Lock()
		open, changed := s.open, s.changed
		s.mu.Unlock()
		if open == n {
			return
		}
		select {
		case <-changed:
		case <-deadline.C:
			t.Fatalf("server has %d open connections after %v, want %d", open, timeout, n)
		}
	}
}

// serve answers requests on conn until it is closed. The bytes of each
// request are recorded as they are read, not re-encoded, so that tests
// compare what the client sent with what the server received.
func (s *Server) serve(conn net.Conn) {
	defer conn.Close()
	var read bytes.Buffer
	in := io.TeeReader(conn, &read)
	for {
		req, err := mbap.ReadADU(in)
		if err != nil {
			return
		}
		raw := bytes.Clone(read.Bytes())
		read.Reset()
		s.requests.Add(1)
		// TCP §3.1.3: transaction and unit identifier are copied.
		out, err := mbap.ADU{TransactionID: req.TransactionID, UnitID: req.UnitID, PDU: s.respond(req.PDU)}.MarshalBinary()
		if err != nil {
			return
		}
		s.mu.Lock()
		s.exchanges = append(s.exchanges, Exchange{Request: raw, Response: out})
		s.mu.Unlock()
		if _, err := conn.Write(out); err != nil {
			return
		}
	}
}

// Coil returns the current state of the coil at address a.
func (s *Server) Coil(a int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if v, ok := s.coils[a]; ok {
		return v
	}
	return CoilAt(a)
}

// HoldingRegister returns the current value of the holding register at
// address a.
func (s *Server) HoldingRegister(a int) uint16 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.holdingRegisterLocked(a)
}

// holdingRegisterLocked is HoldingRegister for a caller that holds s.mu.
func (s *Server) holdingRegisterLocked(a int) uint16 {
	if v, ok := s.registers[a]; ok {
		return v
	}
	return HoldingRegisterAt(a)
}

// respond returns the response PDU to a request PDU.
func (s *Server) respond(req []byte) []byte {
	fc := req[0]
	exception := func(code byte) []byte { return []byte{fc | 0x80, code} }
	if slices.Contains(s.cfg.Unsupported, fc) {
		return exception(0x01)
	}
	switch fc {
	case 0x01, 0x02, 0x03, 0x04:
		return s.read(req, exception)
	case 0x05, 0x06:
		return s.writeSingle(req, exception)
	case 0x0F, 0x10:
		return s.writeMultiple(req, exception)
	case 0x16:
		return s.maskWrite(req, exception)
	case 0x17:
		return s.readWrite(req, exception)
	case 0x14, 0x15:
		return s.fileRecords(req, exception)
	case 0x18:
		return s.readFIFO(req, exception)
	case 0x2B:
		return s.deviceIdentification(req, exception)
	case 0x64:
		resp := slices.Clone(req)
		slices.Reverse(resp[1:])
		return resp
	}
	return exception(0x01)
}

// read answers a read request (APP §6.1–§6.4).
func (s *Server) read(req []byte, exception func(byte) []byte) []byte {
	fc := req[0]
	limit := 0x07D0
	if fc == 0x03 || fc == 0x04 {
		limit = 0x007D
	}
	if len(req) != 5 {
		return exception(0x03)
	}
	address := int(binary.BigEndian.Uint16(req[1:]))
	quantity := int(binary.BigEndian.Uint16(req[3:]))
	if quantity < 1 || quantity > limit {
		return exception(0x03)
	}
	if address+quantity > s.cfg.Size {
		return exception(0x02)
	}
	if slices.Contains(s.cfg.Failing, fc) {
		return exception(0x04)
	}

	switch fc {
	case 0x01, 0x02:
		at := s.Coil
		if fc == 0x02 {
			at = DiscreteInputAt
		}
		status := make([]byte, (quantity+7)/8)
		for i := range quantity {
			if at(address + i) {
				status[i/8] |= 1 << (i % 8)
			}
		}
		return append([]byte{fc, byte(len(status))}, status...)
	default:
		at := s.HoldingRegister
		if fc == 0x04 {
			at = InputRegisterAt
		}
		resp := []byte{fc, byte(2 * quantity)}
		for i := range quantity {
			resp = binary.BigEndian.AppendUint16(resp, at(address+i))
		}
		return resp
	}
}

// writeSingle answers Write Single Coil or Write Single Register (APP
// §6.5, §6.6) with an echo of the request.
func (s *Server) writeSingle(req []byte, exception func(byte) []byte) []byte {
	fc := req[0]
	if len(req) != 5 {
		return exception(0x03)
	}
	address := int(binary.BigEndian.Uint16(req[1:]))
	value := binary.BigEndian.Uint16(req[3:])
	if fc == 0x05 && value != 0xFF00 && value != 0x0000 {
		return exception(0x03)
	}
	if address >= s.cfg.Size {
		return exception(0x02)
	}
	if slices.Contains(s.cfg.Failing, fc) {
		return exception(0x04)
	}
	s.mu.Lock()
	if fc == 0x05 {
		s.coils[address] = value == 0xFF00
	} else {
		s.registers[address] = value
	}
	s.mu.Unlock()
	return slices.Clone(req)
}

// writeMultiple answers Write Multiple Coils or Write Multiple Registers
// (APP §6.11, §6.12) with the starting address and quantity.
func (s *Server) writeMultiple(req []byte, exception func(byte) []byte) []byte {
	fc := req[0]
	if len(req) < 6 {
		return exception(0x03)
	}
	address := int(binary.BigEndian.Uint16(req[1:]))
	quantity := int(binary.BigEndian.Uint16(req[3:]))
	byteCount := int(req[5])
	limit, wantCount := 0x07B0, (quantity+7)/8
	if fc == 0x10 {
		limit, wantCount = 0x007B, 2*quantity
	}
	if quantity < 1 || quantity > limit || byteCount != wantCount || len(req) != 6+byteCount {
		return exception(0x03)
	}
	if address+quantity > s.cfg.Size {
		return exception(0x02)
	}
	if slices.Contains(s.cfg.Failing, fc) {
		return exception(0x04)
	}
	values := req[6:]
	s.mu.Lock()
	for i := range quantity {
		if fc == 0x0F {
			s.coils[address+i] = values[i/8]>>(i%8)&1 == 1
		} else {
			s.registers[address+i] = binary.BigEndian.Uint16(values[2*i:])
		}
	}
	s.mu.Unlock()
	return slices.Clone(req[:5])
}

// maskWrite answers Mask Write Register (APP §6.16, Figure 26) with an echo
// of the request. It computes the new contents bit by bit: where the AND
// mask has a 1 the current bit stays, where it has a 0 the OR mask's bit is
// taken.
func (s *Server) maskWrite(req []byte, exception func(byte) []byte) []byte {
	if len(req) != 7 {
		return exception(0x03)
	}
	address := int(binary.BigEndian.Uint16(req[1:]))
	andMask := binary.BigEndian.Uint16(req[3:])
	orMask := binary.BigEndian.Uint16(req[5:])
	if address >= s.cfg.Size {
		return exception(0x02)
	}
	if slices.Contains(s.cfg.Failing, req[0]) {
		return exception(0x04)
	}
	s.mu.Lock()
	current := s.holdingRegisterLocked(address)
	var result uint16
	for bit := range 16 {
		m := uint16(1) << bit
		source := orMask
		if andMask&m != 0 {
			source = current
		}
		result |= source & m
	}
	s.registers[address] = result
	s.mu.Unlock()
	return slices.Clone(req)
}

// readWrite answers Read/Write Multiple Registers (APP §6.17, Figure 27):
// both quantities and the byte count are checked, then both ranges, and
// only then is anything written; the write is performed before the read.
func (s *Server) readWrite(req []byte, exception func(byte) []byte) []byte {
	if len(req) < 10 {
		return exception(0x03)
	}
	readAddress := int(binary.BigEndian.Uint16(req[1:]))
	readQuantity := int(binary.BigEndian.Uint16(req[3:]))
	writeAddress := int(binary.BigEndian.Uint16(req[5:]))
	writeQuantity := int(binary.BigEndian.Uint16(req[7:]))
	byteCount := int(req[9])
	if readQuantity < 1 || readQuantity > 0x007D || writeQuantity < 1 || writeQuantity > 0x0079 ||
		byteCount != 2*writeQuantity || len(req) != 10+byteCount {
		return exception(0x03)
	}
	if readAddress+readQuantity > s.cfg.Size || writeAddress+writeQuantity > s.cfg.Size {
		return exception(0x02)
	}
	if slices.Contains(s.cfg.Failing, req[0]) {
		return exception(0x04)
	}
	values := req[10:]
	resp := []byte{req[0], byte(2 * readQuantity)}
	s.mu.Lock()
	for i := range writeQuantity {
		s.registers[writeAddress+i] = binary.BigEndian.Uint16(values[2*i:])
	}
	for i := range readQuantity {
		resp = binary.BigEndian.AppendUint16(resp, s.holdingRegisterLocked(readAddress+i))
	}
	s.mu.Unlock()
	return resp
}

// fileRecordLocked returns the current contents of a record; the caller
// holds s.mu.
func (s *Server) fileRecordLocked(file, record int) uint16 {
	if v, ok := s.records[fileRecord{file, record}]; ok {
		return v
	}
	return FileRecordAt(file, record)
}

// fileRecords answers Read File Record (APP §6.14, Figure 24) with one
// sub-response per sub-request, or Write File Record (APP §6.15, Figure
// 25) with an echo of the request. The byte count is checked first, then
// every sub-request, and only then is anything read or written.
func (s *Server) fileRecords(req []byte, exception func(byte) []byte) []byte {
	fc := req[0]
	// Read: sub-requests of 7 bytes, byte count 0x07-0xF5. Write:
	// sub-requests of 7 bytes plus the record data, 0x09-0xFB.
	lo, hi := 0x07, 0xF5
	if fc == 0x15 {
		lo, hi = 0x09, 0xFB
	}
	if len(req) < 2 || int(req[1]) < lo || int(req[1]) > hi || len(req) != 2+int(req[1]) {
		return exception(0x03)
	}
	type sub struct{ ref, file, record, length, data int }
	var subs []sub
	for at := 2; at < len(req); {
		if len(req)-at < 7 {
			return exception(0x03)
		}
		u := func(k int) int { return int(binary.BigEndian.Uint16(req[at+k:])) }
		sb := sub{ref: int(req[at]), file: u(1), record: u(3), length: u(5), data: at + 7}
		at += 7
		if fc == 0x15 {
			if 2*sb.length > len(req)-at {
				return exception(0x03)
			}
			at += 2 * sb.length
		}
		subs = append(subs, sb)
	}
	records := min(s.cfg.Size, 10000)
	respLength := 0
	for _, sb := range subs {
		if sb.ref != 6 || sb.file < 1 || sb.file > Files || sb.record > 0x270F || sb.length < 1 || sb.record+sb.length > records {
			return exception(0x02)
		}
		respLength += 2 + 2*sb.length
	}
	if fc == 0x14 && respLength > 0xF5 {
		return exception(0x03)
	}
	if slices.Contains(s.cfg.Failing, fc) {
		return exception(0x04)
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if fc == 0x15 {
		for _, sb := range subs {
			for i := range sb.length {
				s.records[fileRecord{sb.file, sb.record + i}] = binary.BigEndian.Uint16(req[sb.data+2*i:])
			}
		}
		return slices.Clone(req)
	}
	resp := []byte{fc, byte(respLength)}
	for _, sb := range subs {
		resp = append(resp, byte(1+2*sb.length), 6)
		for i := range sb.length {
			resp = binary.BigEndian.AppendUint16(resp, s.fileRecordLocked(sb.file, sb.record+i))
		}
	}
	return resp
}

// readFIFO answers Read FIFO Queue (APP §6.18, Figure 28). As in the APP
// example, the queue lives in the holding registers: the pointer register
// holds the FIFO count, the registers after it the queued values. A count
// above 31 gets exception 03; a queue that does not fit into the table
// gets exception 02.
func (s *Server) readFIFO(req []byte, exception func(byte) []byte) []byte {
	if len(req) != 3 {
		return exception(0x03)
	}
	pointer := int(binary.BigEndian.Uint16(req[1:]))
	if pointer >= s.cfg.Size {
		return exception(0x02)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	count := int(s.holdingRegisterLocked(pointer))
	if count > 31 {
		return exception(0x03)
	}
	if pointer+count >= s.cfg.Size {
		return exception(0x02)
	}
	if slices.Contains(s.cfg.Failing, req[0]) {
		return exception(0x04)
	}
	resp := binary.BigEndian.AppendUint16([]byte{req[0]}, uint16(2+2*count))
	for i := range count + 1 {
		resp = binary.BigEndian.AppendUint16(resp, s.holdingRegisterLocked(pointer+i))
	}
	return resp
}

// deviceIdentification answers Encapsulated Interface Transport requests
// (APP §6.19): Read Device Identification (APP §6.21, Figure 30), and
// exception 01 for every other MEI type. A stream request is answered at
// the lower of the requested category and the server's conformity level,
// in ascending object order from the requested object, or from the first
// object if the server does not have the requested one; objects that do
// not fit into the response are left for the next transaction.
func (s *Server) deviceIdentification(req []byte, exception func(byte) []byte) []byte {
	id := s.cfg.Identity
	if id == nil {
		return exception(0x01)
	}
	if len(req) < 2 {
		return exception(0x03)
	}
	if req[1] != 0x0E {
		return exception(0x01)
	}
	if len(req) != 4 {
		return exception(0x03)
	}
	code, object := req[2], req[3]
	if code < 1 || code > 4 {
		return exception(0x03)
	}
	resp := []byte{req[0], 0x0E, code, id.Conformity}
	appendObject := func(b []byte, oid byte) []byte {
		return append(append(b, oid, byte(len(id.Objects[oid]))), id.Objects[oid]...)
	}
	if code == 4 {
		if _, ok := id.Objects[object]; !ok {
			return exception(0x02)
		}
		return appendObject(append(resp, 0x00, 0x00, 1), object)
	}
	// Categories of APP §6.21: 0x00-0x02 basic, 0x03-0x7F regular,
	// 0x80-0xFF extended.
	category := func(oid byte) byte {
		switch {
		case oid <= 0x02:
			return 1
		case oid < 0x80:
			return 2
		}
		return 3
	}
	level := min(code, id.Conformity&0x7F)
	var ids []byte
	for oid := range id.Objects {
		if category(oid) <= level {
			ids = append(ids, oid)
		}
	}
	slices.Sort(ids)
	start := slices.Index(ids, object)
	if start < 0 {
		start = 0
	}
	limit := id.Segment
	if limit == 0 {
		limit = 253 - 7
	}
	var list []byte
	n, more, next := 0, byte(0x00), byte(0x00)
	for _, oid := range ids[start:] {
		if len(list)+2+len(id.Objects[oid]) > limit {
			more, next = 0xFF, oid
			break
		}
		list = appendObject(list, oid)
		n++
	}
	return append(append(resp, more, next, byte(n)), list...)
}
