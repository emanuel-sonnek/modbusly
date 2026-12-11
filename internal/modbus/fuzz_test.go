package modbus

import (
	"bytes"
	"errors"
	"slices"
	"testing"
)

// FuzzParseResponse checks that ParseResponse never panics on arbitrary
// input, rejects every input outside the APP §4.1 rules with a
// *ProtocolError, and that every accepted PDU encodes back to its input.
func FuzzParseResponse(f *testing.F) {
	f.Add([]byte{0x03, 0x06, 0x02, 0x2B, 0x00, 0x00, 0x00, 0x64}) // APP §6.3
	f.Add([]byte{0x81, 0x02})                                     // APP §7
	f.Add([]byte{})
	f.Add([]byte{0x00})
	f.Add([]byte{0x80, 0x01})
	f.Add([]byte{0x83, 0x02, 0x00})
	f.Add(filled(0x03, MaxPDUSize))
	f.Add(filled(0x03, MaxPDUSize+1))

	f.Fuzz(func(t *testing.T, b []byte) {
		p, err := ParseResponse(b)
		if err != nil {
			var pe *ProtocolError
			if !errors.As(err, &pe) || pe.Kind == nil {
				t.Fatalf("ParseResponse(% X) error = %v (%T), want *ProtocolError with a kind", b, err, err)
			}
			return
		}
		if len(b) < MinPDUSize || len(b) > MaxPDUSize {
			t.Fatalf("ParseResponse accepted %d bytes", len(b))
		}
		if p.Function == 0 || p.Function == exceptionFlag {
			t.Fatalf("ParseResponse accepted function code %#02x", p.Function)
		}
		if p.Function.IsException() && p.Size() != exceptionPDUSize {
			t.Fatalf("ParseResponse accepted an exception response of %d bytes", p.Size())
		}
		enc, err := p.MarshalBinary()
		if err != nil || !bytes.Equal(enc, b) {
			t.Fatalf("round trip: MarshalBinary() = % X, %v, want % X", enc, err, b)
		}
	})
}

// FuzzReadRequest_Encode checks Encode against the request limits of APP
// §6.1–§6.4 and the address range rule, computed independently, and that
// every accepted request encodes its fields big-endian.
func FuzzReadRequest_Encode(f *testing.F) {
	f.Add(byte(0x01), uint16(19), uint16(19))
	f.Add(byte(0x03), uint16(107), uint16(3))
	f.Add(byte(0x02), uint16(0xFFFF), uint16(2))
	f.Add(byte(0x04), uint16(0), uint16(126))
	f.Add(byte(0x05), uint16(0), uint16(1))

	f.Fuzz(func(t *testing.T, fc byte, address, quantity uint16) {
		req := ReadRequest{Function: FunctionCode(fc), Address: address, Quantity: quantity}
		limit := map[byte]int{0x01: 2000, 0x02: 2000, 0x03: 125, 0x04: 125}[fc]
		valid := limit > 0 && quantity >= 1 && int(quantity) <= limit && int(address)+int(quantity) <= 65536

		p, err := req.Encode()

		if (err == nil) != valid {
			t.Fatalf("Encode(%+v) error = %v, want valid = %v", req, err, valid)
		}
		if err != nil {
			return
		}
		want := []byte{fc, byte(address >> 8), byte(address), byte(quantity >> 8), byte(quantity)}
		got, err := p.MarshalBinary()
		if err != nil || !bytes.Equal(got, want) || p.ValidateRequest() != nil {
			t.Fatalf("Encode(%+v) = % X, %v, want % X", req, got, err, want)
		}
	})
}

// pduOf splits b into function code and data without any check, so that
// the read decoders also see PDUs that ParseResponse would reject.
func pduOf(b []byte) (PDU, bool) {
	if len(b) == 0 {
		return PDU{}, false
	}
	return PDU{Function: FunctionCode(b[0]), Data: b[1:]}, true
}

// checkReadError fails unless err is what a read decoder may return for
// req: a request error if req is invalid, otherwise a *ProtocolError with a
// kind or an *ExceptionError.
func checkReadError(t *testing.T, req ReadRequest, err error) {
	t.Helper()
	if req.Validate() != nil {
		if !errors.Is(err, ErrQuantity) && !errors.Is(err, ErrAddressRange) {
			t.Fatalf("invalid request %+v: error = %v, want a request error", req, err)
		}
		return
	}
	var pe *ProtocolError
	var ee *ExceptionError
	if !(errors.As(err, &pe) && pe.Kind != nil) && !errors.As(err, &ee) {
		t.Fatalf("error = %v (%T), want *ProtocolError with a kind or *ExceptionError", err, err)
	}
}

// FuzzReadRequest_ParseBits checks that ParseBits never panics, accepts a
// response only if it has exactly the byte count the quantity requires,
// and that the values, packed again least significant bit first, reproduce
// the response data except for the padding, whose non-zero bits and only
// those are reported as a deviation.
func FuzzReadRequest_ParseBits(f *testing.F) {
	f.Add(false, uint16(19), uint16(19), []byte{0x01, 0x03, 0xCD, 0x6B, 0x05}) // APP §6.1
	f.Add(true, uint16(196), uint16(22), []byte{0x02, 0x03, 0xAC, 0xDB, 0x35}) // APP §6.2
	f.Add(false, uint16(1185), uint16(1), []byte{0x81, 0x02})                  // APP §7
	f.Add(false, uint16(0), uint16(1), []byte{0x01, 0x01, 0xFF})
	f.Add(false, uint16(0), uint16(9), []byte{0x01, 0x02, 0x00})
	f.Add(true, uint16(0), uint16(2000), append([]byte{0x02, 250}, make([]byte, 250)...))
	f.Add(false, uint16(0), uint16(0), []byte{0x01, 0x00})

	f.Fuzz(func(t *testing.T, inputs bool, address, quantity uint16, b []byte) {
		fc := ReadCoils
		if inputs {
			fc = ReadDiscreteInputs
		}
		req := ReadRequest{Function: fc, Address: address, Quantity: quantity}
		resp, ok := pduOf(b)
		if !ok {
			return
		}

		values, deviations, err := req.ParseBits(resp)

		if err != nil {
			if values != nil || deviations != nil {
				t.Fatalf("values or deviations returned together with %v", err)
			}
			checkReadError(t, req, err)
			return
		}
		n := (int(quantity) + 7) / 8
		if resp.Function != fc || len(resp.Data) != 1+n || int(resp.Data[0]) != n || len(values) != int(quantity) {
			t.Fatalf("accepted % X for quantity %d with %d values", b, quantity, len(values))
		}
		data := resp.Data[1:]
		packed := make([]byte, n)
		for i, v := range values {
			if v {
				packed[i/8] |= 1 << (i % 8)
			}
		}
		want := bytes.Clone(data)
		if used := int(quantity) % 8; used != 0 {
			want[n-1] &= 1<<used - 1
		}
		if !bytes.Equal(packed, want) {
			t.Fatalf("values pack to % X, want % X", packed, want)
		}
		if padded := !bytes.Equal(data, want); padded != (len(deviations) == 1) || len(deviations) > 1 {
			t.Fatalf("non-zero padding %v, deviations %v", padded, deviations)
		}
	})
}

// FuzzReadRequest_ParseRegisters checks that ParseRegisters never panics,
// accepts a response only if it has exactly 2 bytes per requested register,
// and that the values are the big-endian words of the response data.
func FuzzReadRequest_ParseRegisters(f *testing.F) {
	f.Add(false, uint16(107), uint16(3), []byte{0x03, 0x06, 0x02, 0x2B, 0x00, 0x00, 0x00, 0x64}) // APP §6.3
	f.Add(true, uint16(8), uint16(1), []byte{0x04, 0x02, 0x00, 0x0A})                            // APP §6.4
	f.Add(false, uint16(0), uint16(1), []byte{0x83, 0x02})
	f.Add(false, uint16(0), uint16(2), []byte{0x03, 0x03, 0x12, 0x34, 0x56})
	f.Add(true, uint16(0), uint16(125), append([]byte{0x04, 250}, make([]byte, 250)...))
	f.Add(false, uint16(0xFFFF), uint16(2), []byte{0x03, 0x04, 0, 0, 0, 0})

	f.Fuzz(func(t *testing.T, input bool, address, quantity uint16, b []byte) {
		fc := ReadHoldingRegisters
		if input {
			fc = ReadInputRegisters
		}
		req := ReadRequest{Function: fc, Address: address, Quantity: quantity}
		resp, ok := pduOf(b)
		if !ok {
			return
		}

		values, err := req.ParseRegisters(resp)

		if err != nil {
			if values != nil {
				t.Fatalf("values returned together with %v", err)
			}
			checkReadError(t, req, err)
			return
		}
		n := 2 * int(quantity)
		if resp.Function != fc || len(resp.Data) != 1+n || int(resp.Data[0]) != n || len(values) != int(quantity) {
			t.Fatalf("accepted % X for quantity %d with %d values", b, quantity, len(values))
		}
		for i, v := range values {
			if want := uint16(resp.Data[1+2*i])<<8 | uint16(resp.Data[2+2*i]); v != want {
				t.Fatalf("values[%d] = %#04x, want %#04x", i, v, want)
			}
		}
	})
}

// checkWriteResponse fails unless CheckResponse accepted resp exactly when
// it is the normal response with function code fc and data want, and
// otherwise returned a *ProtocolError with a kind or an *ExceptionError.
func checkWriteResponse(t *testing.T, fc FunctionCode, want []byte, resp PDU, err error) {
	t.Helper()
	echo := resp.Function == fc && bytes.Equal(resp.Data, want)
	if err == nil {
		if !echo {
			t.Fatalf("accepted %#02x % X, want only %#02x % X", resp.Function, resp.Data, fc, want)
		}
		return
	}
	if echo {
		t.Fatalf("rejected the exact echo: %v", err)
	}
	var pe *ProtocolError
	var ee *ExceptionError
	if !(errors.As(err, &pe) && pe.Kind != nil) && !errors.As(err, &ee) {
		t.Fatalf("error = %v (%T), want *ProtocolError with a kind or *ExceptionError", err, err)
	}
}

// FuzzWriteSingleRequests checks that Write Single Coil and Write Single
// Register encode every request as APP §6.5 and §6.6 lay it out, with only
// 0xFF00 and 0x0000 as coil values, and that CheckResponse never panics and
// accepts exactly the echo of the request.
func FuzzWriteSingleRequests(f *testing.F) {
	f.Add(false, uint16(172), uint16(1), []byte{0x05, 0x00, 0xAC, 0xFF, 0x00}) // APP §6.5
	f.Add(true, uint16(1), uint16(3), []byte{0x06, 0x00, 0x01, 0x00, 0x03})    // APP §6.6
	f.Add(false, uint16(0), uint16(0), []byte{0x85, 0x02})
	f.Add(false, uint16(0), uint16(0), []byte{0x05, 0x00, 0x00, 0x00, 0x01})
	f.Add(true, uint16(0xFFFF), uint16(0xFFFF), []byte{0x06, 0xFF, 0xFF, 0xFF, 0xFF, 0x00})

	f.Fuzz(func(t *testing.T, register bool, address, value uint16, b []byte) {
		var req writeRequest
		fc := WriteSingleCoil
		field := uint16(0x0000)
		if register {
			fc, field = WriteSingleRegister, value
			req = WriteSingleRegisterRequest{Address: address, Value: value}
		} else {
			if value != 0 {
				field = 0xFF00
			}
			req = WriteSingleCoilRequest{Address: address, On: value != 0}
		}
		want := []byte{byte(address >> 8), byte(address), byte(field >> 8), byte(field)}

		p, err := req.Encode()
		if err != nil || p.Function != fc || !bytes.Equal(p.Data, want) || p.ValidateRequest() != nil {
			t.Fatalf("Encode(%+v) = %+v, %v, want %#02x % X", req, p, err, fc, want)
		}
		resp, ok := pduOf(b)
		if !ok {
			return
		}
		checkWriteResponse(t, fc, want, resp, req.CheckResponse(resp))
	})
}

// FuzzWriteMultipleCoilsRequest checks Encode against the limits of APP
// §6.11 and the address range rule, computed independently; that the
// outputs are packed least significant bit first with zero padding; and
// that CheckResponse never panics and accepts exactly the starting address
// and quantity of a valid request.
func FuzzWriteMultipleCoilsRequest(f *testing.F) {
	f.Add(uint16(19), uint16(10), []byte{0xCD, 0x01}, []byte{0x0F, 0x00, 0x13, 0x00, 0x0A}) // APP §6.11
	f.Add(uint16(0), uint16(0), []byte{}, []byte{0x0F, 0x00, 0x00, 0x00, 0x00})
	f.Add(uint16(0), uint16(1969), []byte{0xFF}, []byte{0x8F, 0x03})
	f.Add(uint16(0xFFFF), uint16(2), []byte{0x03}, []byte{0x0F, 0xFF, 0xFF, 0x00, 0x02})
	f.Add(uint16(0), uint16(9), []byte{0xFF, 0xFF}, []byte{0x0F, 0x00, 0x00, 0x00, 0x09, 0x00})

	f.Fuzz(func(t *testing.T, address, quantity uint16, pattern []byte, b []byte) {
		values := make([]bool, quantity)
		for i := range values {
			if len(pattern) > 0 {
				values[i] = pattern[i/8%len(pattern)]>>(i%8)&1 == 1
			}
		}
		req := WriteMultipleCoilsRequest{Address: address, Values: values}
		valid := quantity >= 1 && quantity <= 1968 && int(address)+int(quantity) <= 65536

		p, err := req.Encode()

		if (err == nil) != valid {
			t.Fatalf("Encode(%d coils at %d) error = %v, want valid = %v", quantity, address, err, valid)
		}
		resp, ok := pduOf(b)
		if !valid {
			if ok && req.CheckResponse(resp) == nil {
				t.Fatalf("CheckResponse accepted a response to an invalid request")
			}
			return
		}
		n := (int(quantity) + 7) / 8
		if p.Function != WriteMultipleCoils || len(p.Data) != 5+n || p.ValidateRequest() != nil {
			t.Fatalf("Encode() = %+v, want 5 + %d data bytes", p, n)
		}
		if got, want := p.Data[:5], []byte{byte(address >> 8), byte(address), byte(quantity >> 8), byte(quantity), byte(n)}; !bytes.Equal(got, want) {
			t.Fatalf("header = % X, want % X", got, want)
		}
		for i := range n * 8 {
			bit := p.Data[5+i/8]>>(i%8)&1 == 1
			if i < int(quantity) && bit != values[i] || i >= int(quantity) && bit {
				t.Fatalf("bit %d = %v; %d outputs %v", i, bit, quantity, values)
			}
		}
		if ok {
			checkWriteResponse(t, WriteMultipleCoils, p.Data[:4], resp, req.CheckResponse(resp))
		}
	})
}

// FuzzWriteMultipleRegistersRequest checks Encode against the limits of
// APP §6.12 and the address range rule, computed independently; that the
// registers are encoded big-endian behind byte count 2 × quantity; and that
// CheckResponse never panics and accepts exactly the starting address and
// quantity of a valid request.
func FuzzWriteMultipleRegistersRequest(f *testing.F) {
	f.Add(uint16(1), uint16(2), []byte{0x00, 0x0A, 0x01, 0x02}, []byte{0x10, 0x00, 0x01, 0x00, 0x02}) // APP §6.12
	f.Add(uint16(0), uint16(0), []byte{}, []byte{0x10, 0x00, 0x00, 0x00, 0x00})
	f.Add(uint16(0), uint16(124), []byte{0xFF}, []byte{0x90, 0x02})
	f.Add(uint16(0xFFFF), uint16(2), []byte{0x12, 0x34}, []byte{0x10, 0xFF, 0xFF, 0x00, 0x02})
	f.Add(uint16(0), uint16(123), []byte{0xA5, 0x5A}, []byte{0x10, 0x00, 0x00, 0x00, 0x7B})

	f.Fuzz(func(t *testing.T, address, quantity uint16, pattern []byte, b []byte) {
		values := make([]uint16, quantity)
		for i := range values {
			if len(pattern) > 1 {
				j := 2 * i % (len(pattern) - 1)
				values[i] = uint16(pattern[j])<<8 | uint16(pattern[j+1])
			}
		}
		req := WriteMultipleRegistersRequest{Address: address, Values: values}
		valid := quantity >= 1 && quantity <= 123 && int(address)+int(quantity) <= 65536

		p, err := req.Encode()

		if (err == nil) != valid {
			t.Fatalf("Encode(%d registers at %d) error = %v, want valid = %v", quantity, address, err, valid)
		}
		resp, ok := pduOf(b)
		if !valid {
			if ok && req.CheckResponse(resp) == nil {
				t.Fatalf("CheckResponse accepted a response to an invalid request")
			}
			return
		}
		if p.Function != WriteMultipleRegisters || len(p.Data) != 5+2*int(quantity) || p.ValidateRequest() != nil {
			t.Fatalf("Encode() = %+v, want 5 + %d data bytes", p, 2*quantity)
		}
		if got, want := p.Data[:5], []byte{byte(address >> 8), byte(address), byte(quantity >> 8), byte(quantity), byte(2 * quantity)}; !bytes.Equal(got, want) {
			t.Fatalf("header = % X, want % X", got, want)
		}
		for i, v := range values {
			if got := uint16(p.Data[5+2*i])<<8 | uint16(p.Data[6+2*i]); got != v {
				t.Fatalf("register %d encoded as %#04x, want %#04x", i, got, v)
			}
		}
		if ok {
			checkWriteResponse(t, WriteMultipleRegisters, p.Data[:4], resp, req.CheckResponse(resp))
		}
	})
}

// FuzzMaskWriteRegisterRequest checks that Mask Write Register encodes
// every request as APP §6.16 lays it out, that Apply agrees with the bit
// by bit test oracle, and that CheckResponse never panics and accepts
// exactly the echo of the request.
func FuzzMaskWriteRegisterRequest(f *testing.F) {
	f.Add(uint16(4), uint16(0x00F2), uint16(0x0025), uint16(0x0012), []byte{0x16, 0x00, 0x04, 0x00, 0xF2, 0x00, 0x25}) // APP §6.16
	f.Add(uint16(0), uint16(0), uint16(0), uint16(0), []byte{0x96, 0x02})
	f.Add(uint16(0xFFFF), uint16(0xFFFF), uint16(0xFFFF), uint16(0xFFFF), []byte{0x16, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0x00})
	f.Add(uint16(1), uint16(2), uint16(3), uint16(4), []byte{0x16, 0x00, 0x01, 0x00, 0x02})

	f.Fuzz(func(t *testing.T, address, andMask, orMask, current uint16, b []byte) {
		req := MaskWriteRegisterRequest{Address: address, AndMask: andMask, OrMask: orMask}
		want := []byte{byte(address >> 8), byte(address), byte(andMask >> 8), byte(andMask), byte(orMask >> 8), byte(orMask)}

		p, err := req.Encode()
		if err != nil || req.Validate() != nil || p.Function != MaskWriteRegister || !bytes.Equal(p.Data, want) || p.ValidateRequest() != nil {
			t.Fatalf("Encode(%+v) = %+v, %v, want 0x16 % X", req, p, err, want)
		}
		if got, oracle := req.Apply(current), maskOracle(current, andMask, orMask); got != oracle {
			t.Fatalf("Apply(%#04x) = %#04x, oracle %#04x", current, got, oracle)
		}
		resp, ok := pduOf(b)
		if !ok {
			return
		}
		checkWriteResponse(t, MaskWriteRegister, want, resp, req.CheckResponse(resp))
	})
}

// FuzzReadWriteMultipleRegistersRequest checks Encode against the
// independent read and write limits of APP §6.17 and the address range
// rule, computed independently; that the request is laid out as APP §6.17
// specifies; and that ParseRegisters never panics, accepts a response only
// if it has exactly 2 bytes per register to read, and returns the
// big-endian words of its data.
func FuzzReadWriteMultipleRegistersRequest(f *testing.F) {
	f.Add(uint16(3), uint16(6), uint16(14), uint16(3), []byte{0x00, 0xFF},
		[]byte{0x17, 0x0C, 0x00, 0xFE, 0x0A, 0xCD, 0x00, 0x01, 0x00, 0x03, 0x00, 0x0D, 0x00, 0xFF}) // APP §6.17
	f.Add(uint16(0), uint16(125), uint16(0), uint16(121), []byte{0xA5}, append([]byte{0x17, 250}, make([]byte, 250)...))
	f.Add(uint16(0), uint16(126), uint16(0), uint16(1), []byte{}, []byte{0x97, 0x03})
	f.Add(uint16(0), uint16(1), uint16(0), uint16(122), []byte{}, []byte{0x17, 0x02, 0x00, 0x00})
	f.Add(uint16(0xFFFF), uint16(1), uint16(0xFFFF), uint16(2), []byte{0x12, 0x34}, []byte{0x17, 0x02, 0x12, 0x34})
	f.Add(uint16(10), uint16(2), uint16(10), uint16(2), []byte{0x00}, []byte{0x17, 0x04, 0, 0, 0})

	f.Fuzz(func(t *testing.T, readAddress, readQuantity, writeAddress, writeQuantity uint16, pattern, b []byte) {
		values := make([]uint16, writeQuantity)
		for i := range values {
			if len(pattern) > 1 {
				j := 2 * i % (len(pattern) - 1)
				values[i] = uint16(pattern[j])<<8 | uint16(pattern[j+1])
			}
		}
		req := ReadWriteMultipleRegistersRequest{ReadAddress: readAddress, ReadQuantity: readQuantity, WriteAddress: writeAddress, WriteValues: values}
		valid := readQuantity >= 1 && readQuantity <= 125 && writeQuantity >= 1 && writeQuantity <= 121 &&
			int(readAddress)+int(readQuantity) <= 65536 && int(writeAddress)+int(writeQuantity) <= 65536

		p, err := req.Encode()

		if (err == nil) != valid {
			t.Fatalf("Encode(read %d at %d, write %d at %d) error = %v, want valid = %v",
				readQuantity, readAddress, writeQuantity, writeAddress, err, valid)
		}
		resp, ok := pduOf(b)
		if !valid {
			if ok {
				if v, err := req.ParseRegisters(resp); v != nil || (!errors.Is(err, ErrQuantity) && !errors.Is(err, ErrAddressRange)) {
					t.Fatalf("ParseRegisters for an invalid request = %v, %v, want the request error", v, err)
				}
			}
			return
		}
		header := []byte{byte(readAddress >> 8), byte(readAddress), byte(readQuantity >> 8), byte(readQuantity),
			byte(writeAddress >> 8), byte(writeAddress), byte(writeQuantity >> 8), byte(writeQuantity), byte(2 * writeQuantity)}
		if p.Function != ReadWriteMultipleRegisters || len(p.Data) != 9+2*int(writeQuantity) || !bytes.Equal(p.Data[:9], header) || p.ValidateRequest() != nil {
			t.Fatalf("Encode() = %+v, want header % X and %d value bytes", p, header, 2*writeQuantity)
		}
		for i, v := range values {
			if got := uint16(p.Data[9+2*i])<<8 | uint16(p.Data[10+2*i]); got != v {
				t.Fatalf("register %d encoded as %#04x, want %#04x", i, got, v)
			}
		}
		if !ok {
			return
		}

		got, err := req.ParseRegisters(resp)

		if err != nil {
			var pe *ProtocolError
			var ee *ExceptionError
			if got != nil || !(errors.As(err, &pe) && pe.Kind != nil) && !errors.As(err, &ee) {
				t.Fatalf("ParseRegisters() = %v, %v (%T), want no values and *ProtocolError with a kind or *ExceptionError", got, err, err)
			}
			return
		}
		n := 2 * int(readQuantity)
		if resp.Function != ReadWriteMultipleRegisters || len(resp.Data) != 1+n || int(resp.Data[0]) != n || len(got) != int(readQuantity) {
			t.Fatalf("accepted % X for read quantity %d with %d values", b, readQuantity, len(got))
		}
		for i, v := range got {
			if want := uint16(resp.Data[1+2*i])<<8 | uint16(resp.Data[2+2*i]); v != want {
				t.Fatalf("values[%d] = %#04x, want %#04x", i, v, want)
			}
		}
	})
}

// fileRangesFrom derives up to n file record ranges from pattern, so that
// the fuzzer controls file numbers, record numbers and lengths, including
// invalid ones. Each range takes 6 pattern bytes, repeated as needed.
func fileRangesFrom(n byte, pattern []byte) []FileRecordRange {
	if len(pattern) < 6 {
		return make([]FileRecordRange, n)
	}
	rs := make([]FileRecordRange, n)
	for i := range rs {
		at := func(k int) uint16 {
			j := (6*i + k) % (len(pattern) - 1)
			return uint16(pattern[j])<<8 | uint16(pattern[j+1])
		}
		rs[i] = FileRecordRange{File: at(0), Record: at(2), Length: at(4)}
	}
	return rs
}

// FuzzReadFileRecordRequest checks Encode against the limits of APP
// §6.14, computed independently: 1–35 sub-requests, file numbers 1–65535,
// at least one record ending within records 0–9999, and an expected
// response data length of at most 0xF5; that every accepted request is
// laid out as APP §6.14 specifies; and that ParseRecords never panics and
// accepts a response only if it is exactly the response that the returned
// records encode to.
func FuzzReadFileRecordRequest(f *testing.F) {
	f.Add(byte(2), []byte{0x00, 0x04, 0x00, 0x01, 0x00, 0x02, 0x00, 0x03, 0x00, 0x09, 0x00, 0x02},
		[]byte{0x14, 0x0C, 0x05, 0x06, 0x0D, 0xFE, 0x00, 0x20, 0x05, 0x06, 0x33, 0xCD, 0x00, 0x40}) // APP §6.14
	f.Add(byte(1), []byte{0x00, 0x01, 0x27, 0x0F, 0x00, 0x01}, []byte{0x14, 0x04, 0x03, 0x06, 0xAB, 0xCD})
	f.Add(byte(1), []byte{0x00, 0x01, 0x27, 0x10, 0x00, 0x01}, []byte{0x94, 0x02})
	f.Add(byte(35), []byte{0x00, 0x01, 0x00, 0x00, 0x00, 0x01}, []byte{0x94, 0x08})
	f.Add(byte(36), []byte{0x00, 0x01, 0x00, 0x00, 0x00, 0x01}, []byte{0x14, 0x00})
	f.Add(byte(1), []byte{0x00, 0x00, 0x00, 0x00, 0x00, 0x01}, []byte{0x14, 0x04, 0x03, 0x06, 0, 0})
	f.Add(byte(1), []byte{0x00, 0x01, 0x00, 0x00, 0x00, 0x79}, append([]byte{0x14, 0xF4, 0xF3, 0x06}, make([]byte, 242)...))
	f.Add(byte(2), []byte{0x00, 0x01, 0x00, 0x00, 0x00, 0x01}, []byte{0x14, 0x08, 0x03, 0x06, 0, 1, 0x03, 0x07, 0, 2})

	f.Fuzz(func(t *testing.T, n byte, pattern, b []byte) {
		req := ReadFileRecordRequest{Ranges: fileRangesFrom(n, pattern)}
		valid := n >= 1 && n <= 35
		size := 0
		for _, rg := range req.Ranges {
			size += 2 + 2*int(rg.Length)
			valid = valid && rg.File != 0 && rg.Length >= 1 && int(rg.Record)+int(rg.Length) <= 10000
		}
		valid = valid && size <= 0xF5

		p, err := req.Encode()

		if (err == nil) != valid {
			t.Fatalf("Encode(%+v) error = %v, want valid = %v", req.Ranges, err, valid)
		}
		resp, ok := pduOf(b)
		if !valid {
			if ok {
				if records, err := req.ParseRecords(resp); records != nil || err == nil {
					t.Fatalf("ParseRecords for an invalid request = %v, %v, want the request error", records, err)
				}
			}
			return
		}
		want := []byte{byte(7 * n)}
		for _, rg := range req.Ranges {
			want = append(want, 6, byte(rg.File>>8), byte(rg.File), byte(rg.Record>>8), byte(rg.Record), byte(rg.Length>>8), byte(rg.Length))
		}
		if p.Function != ReadFileRecord || !bytes.Equal(p.Data, want) || p.ValidateRequest() != nil {
			t.Fatalf("Encode() = %+v, want 0x14 % X", p, want)
		}
		if !ok {
			return
		}

		records, err := req.ParseRecords(resp)

		if err != nil {
			var pe *ProtocolError
			var ee *ExceptionError
			if records != nil || !(errors.As(err, &pe) && pe.Kind != nil) && !errors.As(err, &ee) {
				t.Fatalf("ParseRecords() = %v, %v (%T), want no records and *ProtocolError with a kind or *ExceptionError", records, err, err)
			}
			return
		}
		if len(records) != len(req.Ranges) {
			t.Fatalf("%d sub-responses for %d sub-requests", len(records), len(req.Ranges))
		}
		var data []byte
		for i, rec := range records {
			if len(rec) != int(req.Ranges[i].Length) {
				t.Fatalf("sub-response %d has %d records, want %d", i+1, len(rec), req.Ranges[i].Length)
			}
			data = append(data, byte(1+2*len(rec)), 6)
			for _, v := range rec {
				data = append(data, byte(v>>8), byte(v))
			}
		}
		if resp.Function != ReadFileRecord || !bytes.Equal(resp.Data, append([]byte{byte(len(data))}, data...)) {
			t.Fatalf("accepted %#02x % X, which the records %v do not encode to", resp.Function, resp.Data, records)
		}
	})
}

// fileRecordsFrom derives up to n Write File Record sub-requests from
// pattern: file number, record number and a record length below 256 from
// 5 pattern bytes each, values from the following bytes.
func fileRecordsFrom(n byte, pattern []byte) []FileRecordData {
	rs := make([]FileRecordData, n)
	if len(pattern) < 6 {
		return rs
	}
	for i := range rs {
		at := func(k int) byte { return pattern[(5*i+k)%len(pattern)] }
		values := make([]uint16, at(4))
		for j := range values {
			values[j] = uint16(at(5+2*j))<<8 | uint16(at(6+2*j))
		}
		rs[i] = FileRecordData{File: uint16(at(0))<<8 | uint16(at(1)), Record: uint16(at(2))<<8 | uint16(at(3)), Values: values}
	}
	return rs
}

// FuzzWriteFileRecordRequest checks Encode against the limits of APP
// §6.15, computed independently: at least one sub-request, file numbers
// 1–65535, at least one record ending within records 0–9999, and a request
// data length of at most 0xFB; that every accepted request is laid out as
// APP §6.15 specifies; and that CheckResponse never panics and accepts
// exactly the echo of a valid request.
func FuzzWriteFileRecordRequest(f *testing.F) {
	f.Add(byte(1), []byte{0x00, 0x04, 0x00, 0x07, 0x03, 0x06, 0xAF, 0x04, 0xBE, 0x10, 0x0D},
		[]byte{0x15, 0x0D, 0x06, 0x00, 0x04, 0x00, 0x07, 0x00, 0x03, 0x06, 0xAF, 0x04, 0xBE, 0x10, 0x0D}) // APP §6.15
	f.Add(byte(0), []byte{}, []byte{0x15, 0x00})
	f.Add(byte(1), []byte{0x00, 0x00, 0x00, 0x00, 0x01, 0x00}, []byte{0x95, 0x02})
	f.Add(byte(1), []byte{0x00, 0x01, 0x27, 0x0F, 0x02, 0x00}, []byte{0x95, 0x08})
	f.Add(byte(1), []byte{0x00, 0x01, 0x00, 0x00, 0x7A, 0xA5}, []byte{0x15, 0xFB})
	f.Add(byte(28), []byte{0x00, 0x01, 0x00, 0x00, 0x01, 0x5A}, []byte{0x15, 0x09})
	f.Add(byte(2), []byte{0x00, 0x03, 0x00, 0x09, 0x01, 0x10, 0x0D, 0x00, 0x00, 0x00}, []byte{0x15, 0x09, 0x06, 0x00, 0x03})

	f.Fuzz(func(t *testing.T, n byte, pattern, b []byte) {
		req := WriteFileRecordRequest{Records: fileRecordsFrom(n, pattern)}
		valid := n >= 1
		size := 0
		for _, rec := range req.Records {
			size += 7 + 2*len(rec.Values)
			valid = valid && rec.File != 0 && len(rec.Values) >= 1 && int(rec.Record)+len(rec.Values) <= 10000
		}
		valid = valid && size <= 0xFB

		p, err := req.Encode()

		if (err == nil) != valid {
			t.Fatalf("Encode(%+v) error = %v, want valid = %v", req.Records, err, valid)
		}
		resp, ok := pduOf(b)
		if !valid {
			if ok && req.CheckResponse(resp) == nil {
				t.Fatalf("CheckResponse accepted a response to an invalid request")
			}
			return
		}
		want := []byte{byte(size)}
		for _, rec := range req.Records {
			k := len(rec.Values)
			want = append(want, 6, byte(rec.File>>8), byte(rec.File), byte(rec.Record>>8), byte(rec.Record), byte(k>>8), byte(k))
			for _, v := range rec.Values {
				want = append(want, byte(v>>8), byte(v))
			}
		}
		if p.Function != WriteFileRecord || !bytes.Equal(p.Data, want) || p.ValidateRequest() != nil {
			t.Fatalf("Encode() = %+v, want 0x15 % X", p, want)
		}
		if ok {
			checkWriteResponse(t, WriteFileRecord, want, resp, req.CheckResponse(resp))
		}
	})
}

// FuzzReadFIFOQueueRequest checks that Read FIFO Queue encodes every
// pointer address as APP §6.18 lays it out, and that ParseQueue never
// panics and accepts a response only if it is exactly the byte count 2 +
// 2 × FIFO count, a FIFO count of at most 31 and that many registers,
// which it returns.
func FuzzReadFIFOQueueRequest(f *testing.F) {
	f.Add(uint16(0x04DE), []byte{0x18, 0x00, 0x06, 0x00, 0x02, 0x01, 0xB8, 0x12, 0x84}) // APP §6.18
	f.Add(uint16(0), []byte{0x18, 0x00, 0x02, 0x00, 0x00})
	f.Add(uint16(0xFFFF), append([]byte{0x18, 0x00, 0x40, 0x00, 0x1F}, make([]byte, 62)...))
	f.Add(uint16(1), append([]byte{0x18, 0x00, 0x42, 0x00, 0x20}, make([]byte, 64)...))
	f.Add(uint16(2), []byte{0x98, 0x03})
	f.Add(uint16(3), []byte{0x18, 0x00, 0x01, 0x00})

	f.Fuzz(func(t *testing.T, address uint16, b []byte) {
		req := ReadFIFOQueueRequest{Address: address}
		p, err := req.Encode()
		if err != nil || req.Validate() != nil || p.Function != ReadFIFOQueue || !bytes.Equal(p.Data, []byte{byte(address >> 8), byte(address)}) || p.ValidateRequest() != nil {
			t.Fatalf("Encode(%+v) = %+v, %v, want 0x18 and the address", req, p, err)
		}
		resp, ok := pduOf(b)
		if !ok {
			return
		}

		values, err := req.ParseQueue(resp)

		if err != nil {
			var pe *ProtocolError
			var ee *ExceptionError
			if values != nil || !(errors.As(err, &pe) && pe.Kind != nil) && !errors.As(err, &ee) {
				t.Fatalf("ParseQueue() = %v, %v (%T), want no values and *ProtocolError with a kind or *ExceptionError", values, err, err)
			}
			return
		}
		n := len(values)
		if values == nil || n > 31 {
			t.Fatalf("accepted % X with %d values (nil: %v)", b, n, values == nil)
		}
		want := []byte{byte((2 + 2*n) >> 8), byte(2 + 2*n), byte(n >> 8), byte(n)}
		for _, v := range values {
			want = append(want, byte(v>>8), byte(v))
		}
		if resp.Function != ReadFIFOQueue || !bytes.Equal(resp.Data, want) {
			t.Fatalf("accepted %#02x % X, which the values %v do not encode to", resp.Function, resp.Data, values)
		}
	})
}

// FuzzReadDeviceIdentificationRequest checks that Parse never panics,
// returns nothing together with an error, and accepts only responses that
// the decoded identification encodes back to byte for byte, built here
// field by field from APP §6.21, with the individual access rules.
func FuzzReadDeviceIdentificationRequest(f *testing.F) {
	app := []byte{0x2B, 0x0E, 0x01, 0x01, 0x00, 0x00, 0x03, 0x00, 0x16}
	app = append(app, "Company identification"...)
	app = append(app, 0x01, 0x0F)
	app = append(app, "Product code XX"...)
	app = append(app, 0x02, 0x05)
	app = append(app, "V2.11"...)
	f.Add(byte(1), byte(0), app) // APP §6.21, with the true object lengths
	f.Add(byte(1), byte(0), []byte{0x2B, 0x0E, 0x01, 0x01, 0xFF, 0x02, 0x01, 0x00, 0x01, 'V'})
	f.Add(byte(4), byte(5), []byte{0x2B, 0x0E, 0x04, 0x81, 0x00, 0x00, 0x01, 0x05, 0x02, 'M', 'N'})
	f.Add(byte(4), byte(5), []byte{0xAB, 0x02})
	f.Add(byte(3), byte(0x80), []byte{0x2B, 0x0E, 0x03, 0x83, 0x00, 0x00, 0x00})
	f.Add(byte(5), byte(0), []byte{0x2B, 0x0E, 0x05, 0x01, 0x00, 0x00, 0x00})
	f.Add(byte(2), byte(0), []byte{0x2B, 0x0D})

	f.Fuzz(func(t *testing.T, code, object byte, b []byte) {
		req := ReadDeviceIdentificationRequest{Code: ReadDeviceIDCode(code), ObjectID: object}
		p, err := req.Encode()
		valid := code >= 1 && code <= 4
		if valid != (err == nil) || valid != (req.Validate() == nil) {
			t.Fatalf("Encode(%+v) error = %v, Validate %v", req, err, req.Validate())
		}
		if valid && (p.Function != 0x2B || !bytes.Equal(p.Data, []byte{0x0E, code, object}) || p.ValidateRequest() != nil) {
			t.Fatalf("Encode(%+v) = %+v", req, p)
		}
		resp, ok := pduOf(b)
		if !ok {
			return
		}

		id, devs, err := req.Parse(resp)

		if err != nil {
			var pe *ProtocolError
			var ee *ExceptionError
			if id.Objects != nil || devs != nil || valid && !(errors.As(err, &pe) && pe.Kind != nil) && !errors.As(err, &ee) {
				t.Fatalf("Parse() = %+v, %v, %v (%T), want nothing and *ProtocolError with a kind or *ExceptionError", id, devs, err, err)
			}
			return
		}
		conf := byte(id.Conformity)
		if !valid || !(conf >= 1 && conf <= 3 || conf >= 0x81 && conf <= 0x83) || id.Objects == nil {
			t.Fatalf("accepted % X for %+v: %+v", b, req, id)
		}
		more := byte(0x00)
		if id.MoreFollows {
			more = 0xFF
		}
		want := []byte{0x0E, code, conf, more, id.NextObjectID, byte(len(id.Objects))}
		for _, o := range id.Objects {
			want = append(want, o.ID, byte(len(o.Value)))
			want = append(want, o.Value...)
		}
		if resp.Function != 0x2B || !bytes.Equal(resp.Data, want) {
			t.Fatalf("accepted %#02x % X, which %+v does not encode to", resp.Function, resp.Data, id)
		}
		if code == 4 && (id.MoreFollows || len(id.Objects) != 1 || id.Objects[0].ID != object) {
			t.Fatalf("individual access accepted %+v for object %#02x", id, object)
		}
	})
}

// FuzzDeviceIdentificationStream feeds a stream a sequence of responses
// cut from the input and checks the stream state machine: it never
// panics, asks for every object ID at most once and so ends within 256
// transactions, and returns objects exactly when it completed, then all
// objects of all responses in order.
func FuzzDeviceIdentificationStream(f *testing.F) {
	// Each response is a length byte and that many bytes following MEI
	// type and Read Device ID code.
	f.Add(byte(1), []byte{4, 0x01, 0xFF, 0x02, 0x00, 4, 0x01, 0x00, 0x00, 0x00})
	f.Add(byte(3), []byte{7, 0x83, 0xFF, 0x80, 0x01, 0x00, 0x01, 'V', 7, 0x83, 0x00, 0x00, 0x01, 0x80, 0x01, 'x'})
	f.Add(byte(2), []byte{4, 0x02, 0xFF, 0x00, 0x00})
	f.Add(byte(4), []byte{4, 0x01, 0x00, 0x00, 0x00})

	f.Fuzz(func(t *testing.T, code byte, b []byte) {
		s, err := NewDeviceIdentificationStream(ReadDeviceIDCode(code))
		if (err == nil) != (code >= 1 && code <= 3) {
			t.Fatalf("NewDeviceIdentificationStream(%d) error = %v", code, err)
		}
		if err != nil {
			return
		}
		var requested []uint8
		var all []DeviceObject
		for len(b) > 0 {
			req, ok := s.Request()
			if !ok {
				break
			}
			if slices.Contains(requested, req.ObjectID) || len(requested) == 256 {
				t.Fatalf("object ID %#02x requested again after %#02x", req.ObjectID, requested)
			}
			requested = append(requested, req.ObjectID)
			n := min(int(b[0]), len(b)-1)
			data := append([]byte{0x0E, code}, b[1:1+n]...)
			b = b[1+n:]
			resp := PDU{Function: 0x2B, Data: data}
			id, _, perr := req.Parse(resp)

			_, err := s.Add(resp)

			if (err == nil) != (perr == nil) && !errors.Is(err, ErrFieldValue) {
				t.Fatalf("Add() = %v, Parse() = %v", err, perr)
			}
			if err != nil {
				if s.Objects() != nil || s.Done() || s.Err() == nil {
					t.Fatalf("failed stream: objects %v, done %v, Err %v", s.Objects(), s.Done(), s.Err())
				}
				return
			}
			all = append(all, id.Objects...)
		}
		if !s.Done() {
			if s.Objects() != nil {
				t.Fatal("objects of a running stream")
			}
			return
		}
		if got := s.Objects(); got == nil || !slices.EqualFunc(got, all, func(a, b DeviceObject) bool { return a.ID == b.ID && bytes.Equal(a.Value, b.Value) }) {
			t.Fatalf("objects %v, want %v", got, all)
		}
	})
}

// FuzzRawRequest checks that a raw request is accepted exactly when its
// confirmed category is the one categoryOracle and the APP rules give,
// that it is encoded unchanged, and that CheckResponse never panics and
// accepts only a normal response with the request's function code (and
// MEI type for 0x2B).
func FuzzRawRequest(f *testing.F) {
	f.Add(byte(0x41), int(CategoryUserDefined), []byte{0x00, 0x01}, []byte{0x41, 0x12})
	f.Add(byte(0x08), int(CategorySerialLineOnly), []byte{0x00, 0x00, 0xA5, 0x37}, []byte{0x08, 0x00, 0x00, 0xA5, 0x37})
	f.Add(byte(0x2B), int(CategoryPublic), []byte{0x0D, 0x01}, []byte{0x2B, 0x0D})
	f.Add(byte(0x2B), int(CategoryReserved), []byte{0x00}, []byte{0xAB, 0x01})
	f.Add(byte(0x5A), int(CategoryUserDefined), []byte{}, []byte{0x5A})

	f.Fuzz(func(t *testing.T, fc byte, category int, data, b []byte) {
		req := RawRequest{PDU: PDU{Function: FunctionCode(fc), Data: data}, Category: FunctionCategory(category)}
		var want FunctionCategory
		switch {
		case fc == 0 || fc >= 0x80:
			want = CategoryInvalid
		case fc == 0x08 && len(data) >= 2:
			want = CategoryReserved
			if sub := int(data[0])<<8 | int(data[1]); sub <= 18 || sub == 20 {
				want = CategorySerialLineOnly
			}
		case fc == 0x2B && len(data) >= 1:
			want = CategoryReserved
			if data[0] == 13 || data[0] == 14 {
				want = CategoryPublic
			}
		case fc == 0x08 || fc == 0x2B:
			want = CategoryInvalid
		default:
			want = categoryOracle(int(fc))
		}
		if got := ClassifyRequest(req.PDU); got != want {
			t.Fatalf("ClassifyRequest(%#02x % X) = %v, want %v", fc, data, got, want)
		}
		valid := want != CategoryInvalid && req.Category == want && 1+len(data) <= MaxPDUSize
		p, err := req.Encode()
		if valid != (err == nil) || valid != (req.Validate() == nil) {
			t.Fatalf("Encode(%+v) error = %v, want valid %v", req, err, valid)
		}
		if valid && (p.Function != req.PDU.Function || !bytes.Equal(p.Data, data)) {
			t.Fatalf("Encode() = %+v, want the request unchanged", p)
		}
		resp, ok := pduOf(b)
		if !ok {
			return
		}

		err = req.CheckResponse(resp)

		if err != nil {
			return
		}
		if !valid || resp.Function != req.PDU.Function || fc == 0x2B && (len(resp.Data) == 0 || resp.Data[0] != data[0]) {
			t.Fatalf("accepted %#02x % X for %+v", resp.Function, resp.Data, req)
		}
	})
}
