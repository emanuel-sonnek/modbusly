package modbus

import (
	"bytes"
	"errors"
	"slices"
	"testing"
)

// fifoResponse builds the normal Read FIFO Queue response carrying values,
// as APP §6.18 lays it out.
func fifoResponse(values ...uint16) PDU {
	n := len(values)
	data := []byte{byte((2 + 2*n) >> 8), byte(2 + 2*n), byte(n >> 8), byte(n)}
	for _, v := range values {
		data = append(data, byte(v>>8), byte(v))
	}
	return PDU{Function: ReadFIFOQueue, Data: data}
}

func TestReadFIFOQueueRequest_specificationExample(t *testing.T) {
	// APP §6.18: the queue at pointer register 1246 (0x04DE) holds two
	// registers, 440 (0x01B8) and 4740 (0x1284).
	req := ReadFIFOQueueRequest{Address: 0x04DE}
	resp := response(0x18, 0x00, 0x06, 0x00, 0x02, 0x01, 0xB8, 0x12, 0x84)

	p, err := req.Encode()
	if got, want := marshalled(t, p, err), []byte{0x18, 0x04, 0xDE}; !bytes.Equal(got, want) {
		t.Errorf("request PDU = % X, want % X", got, want)
	}
	values, err := req.ParseQueue(resp)
	if want := []uint16{440, 4740}; err != nil || !slices.Equal(values, want) {
		t.Errorf("ParseQueue() = %v, %v; want %v", values, err, want)
	}
}

func TestReadFIFOQueueRequest_everyAddressIsValid(t *testing.T) {
	for _, a := range []uint16{0, 1, 0x7FFF, 0xFFFF} {
		req := ReadFIFOQueueRequest{Address: a}
		p, err := req.Encode()
		if got, want := marshalled(t, p, err), []byte{0x18, byte(a >> 8), byte(a)}; req.Validate() != nil || !bytes.Equal(got, want) {
			t.Errorf("address %d: request PDU % X, Validate %v; want % X", a, got, req.Validate(), want)
		}
	}
}

func TestReadFIFOQueueRequest_fifoCounts(t *testing.T) {
	req := ReadFIFOQueueRequest{Address: 100}
	for _, n := range []int{0, 1, 2, 30, 31} {
		values := make([]uint16, n)
		for i := range values {
			values[i] = uint16(0xA500 + i)
		}

		got, err := req.ParseQueue(fifoResponse(values...))

		if err != nil || got == nil || !slices.Equal(got, values) {
			t.Errorf("FIFO count %d: ParseQueue() = %v, %v; want %v, not nil", n, got, err, values)
		}
	}
}

func TestReadFIFOQueueRequest_malformedResponses(t *testing.T) {
	req := ReadFIFOQueueRequest{Address: 0x04DE}
	thirtyTwo := fifoResponse(make([]uint16, 32)...)
	tests := []struct {
		name      string
		resp      PDU
		wantErr   error
		wantField string
	}{
		{"FIFO count 32 with a matching byte count", thirtyTwo, ErrFieldValue, "FIFO count"},
		{"FIFO count 124, the most that fits a PDU", fifoResponse(make([]uint16, 124)...), ErrFieldValue, "FIFO count"},
		{"no byte count", response(0x18), ErrTruncated, "byte count"},
		{"one byte of the byte count", response(0x18, 0x00), ErrTruncated, "byte count"},
		{"byte count 0", response(0x18, 0x00, 0x00), ErrByteCount, "byte count"},
		{"byte count 1", response(0x18, 0x00, 0x01, 0x00), ErrByteCount, "byte count"},
		{"byte count one less than the FIFO count needs", response(0x18, 0x00, 0x05, 0x00, 0x02, 0x01, 0xB8, 0x12), ErrByteCount, "byte count"},
		{"byte count of the registers only", response(0x18, 0x00, 0x04, 0x00, 0x02, 0x01, 0xB8), ErrByteCount, "byte count"},
		{"byte count without the FIFO count bytes", response(0x18, 0x00, 0x04, 0x00, 0x02, 0x01, 0xB8, 0x12, 0x84), ErrTrailingData, "FIFO count and FIFO value registers"},
		{"FIFO count 0xFFFF", response(0x18, 0x00, 0x02, 0xFF, 0xFF), ErrByteCount, "byte count"},
		{"values truncated", response(0x18, 0x00, 0x06, 0x00, 0x02, 0x01, 0xB8, 0x12), ErrTruncated, "FIFO count and FIFO value registers"},
		{"FIFO count missing", response(0x18, 0x00, 0x02), ErrTruncated, "FIFO count and FIFO value registers"},
		{"byte count 0xFFFF", response(0x18, 0xFF, 0xFF, 0x00, 0x00), ErrTruncated, "FIFO count and FIFO value registers"},
		{"trailing byte", response(0x18, 0x00, 0x06, 0x00, 0x02, 0x01, 0xB8, 0x12, 0x84, 0x00), ErrTrailingData, "FIFO count and FIFO value registers"},
		{"one-byte byte count like Read Holding Registers", response(0x18, 0x04, 0x01, 0xB8, 0x12, 0x84), ErrTruncated, "FIFO count and FIFO value registers"},
		{"answered by Read Holding Registers", response(0x03, 0x00, 0x06, 0x00, 0x02, 0x01, 0xB8, 0x12, 0x84), ErrFunctionCode, "function code"},
		{"exception of Read Holding Registers", response(0x83, 0x02), ErrFunctionCode, "function code"},
		{"exception response without code", response(0x98), ErrPDUSize, "exception response PDU"},
		{"exception response of 3 bytes", response(0x98, 0x03, 0x00), ErrPDUSize, "exception response PDU"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			values, err := req.ParseQueue(tt.resp)

			if values != nil {
				t.Errorf("values %v returned with a malformed response", values)
			}
			var pe *ProtocolError
			if !errors.As(err, &pe) || !errors.Is(err, tt.wantErr) {
				t.Fatalf("ParseQueue() = %v, want a *ProtocolError of kind %v", err, tt.wantErr)
			}
			if pe.Field != tt.wantField || pe.Spec == "" || pe.Detail == "" {
				t.Errorf("ProtocolError = %+v, want field %q, a detail and a citation", pe, tt.wantField)
			}
		})
	}
}

func TestReadFIFOQueueRequest_valuesShareNoMemoryWithTheResponse(t *testing.T) {
	resp := fifoResponse(0x1234, 0x5678)
	values, err := ReadFIFOQueueRequest{}.ParseQueue(resp)
	if err != nil {
		t.Fatalf("ParseQueue: %v", err)
	}

	for i := range resp.Data {
		resp.Data[i] = 0xFF
	}

	if want := []uint16{0x1234, 0x5678}; !slices.Equal(values, want) {
		t.Errorf("values changed with the response: %#04x, want %#04x", values, want)
	}
}

func TestReadFIFOQueueRequest_decodeEveryExceptionCode(t *testing.T) {
	req := ReadFIFOQueueRequest{Address: 0x04DE}
	for code := range 256 {
		values, err := req.ParseQueue(PDU{Function: 0x98, Data: []byte{byte(code)}})

		var ee *ExceptionError
		if values != nil || !errors.As(err, &ee) || *ee != (ExceptionError{Function: ReadFIFOQueue, Code: ExceptionCode(code)}) {
			t.Errorf("exception code %#02x: %v, %v; want no values and *ExceptionError with that code", code, values, err)
		}
	}
}

func TestReadFIFOQueueRequest_functionCodeAndLimit(t *testing.T) {
	// APP §6.18.
	if ReadFIFOQueue != 0x18 || MaxFIFOCount != 31 {
		t.Errorf("ReadFIFOQueue = %#02x, MaxFIFOCount = %d, want 0x18, 31", ReadFIFOQueue, MaxFIFOCount)
	}
}
