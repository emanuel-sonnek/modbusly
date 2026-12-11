package modbus

import (
	"bytes"
	"errors"
	"slices"
	"testing"
)

// marshalled returns the encoded request PDU p, failing the test on error
// or if p may not be sent.
func marshalled(t *testing.T, p PDU, err error) []byte {
	t.Helper()
	if err != nil {
		t.Fatalf("Encode() error = %v", err)
	}
	b, err := p.MarshalBinary()
	if err != nil {
		t.Fatalf("MarshalBinary() error = %v", err)
	}
	if err := p.ValidateRequest(); err != nil {
		t.Errorf("encoded request fails ValidateRequest: %v", err)
	}
	return b
}

// fileRanges returns n ranges of length records each, in files 1-10 and
// at different record numbers.
func fileRanges(n int, length uint16) []FileRecordRange {
	rs := make([]FileRecordRange, n)
	for i := range rs {
		rs[i] = FileRecordRange{File: uint16(1 + i%10), Record: uint16(100 * i), Length: length}
	}
	return rs
}

// fileRecordsData returns n sub-requests of length records each, in files
// 1-10 and at different record numbers, with distinct values.
func fileRecordsData(n, length int) []FileRecordData {
	rs := make([]FileRecordData, n)
	for i := range rs {
		values := make([]uint16, length)
		for j := range values {
			values[j] = uint16(0x1000*i + j)
		}
		rs[i] = FileRecordData{File: uint16(1 + i%10), Record: uint16(100 * i), Values: values}
	}
	return rs
}

// readFileResponse builds the normal Read File Record response carrying
// records, one sub-response each, as APP §6.14 lays it out.
func readFileResponse(records ...[]uint16) PDU {
	var data []byte
	for _, rec := range records {
		data = append(data, byte(1+2*len(rec)), FileReferenceType)
		for _, v := range rec {
			data = append(data, byte(v>>8), byte(v))
		}
	}
	return PDU{Function: ReadFileRecord, Data: append([]byte{byte(len(data))}, data...)}
}

func TestReadFileRecordRequest_specificationExample(t *testing.T) {
	// APP §6.14: two registers from file 4 starting at record 1, two
	// registers from file 3 starting at record 9.
	req := ReadFileRecordRequest{Ranges: []FileRecordRange{
		{File: 4, Record: 1, Length: 2},
		{File: 3, Record: 9, Length: 2},
	}}
	wantPDU := []byte{
		0x14,
		0x0E,                                     // byte count
		0x06, 0x00, 0x04, 0x00, 0x01, 0x00, 0x02, // sub-request 1
		0x06, 0x00, 0x03, 0x00, 0x09, 0x00, 0x02, // sub-request 2
	}
	resp := response(0x14,
		0x0C,                               // response data length
		0x05, 0x06, 0x0D, 0xFE, 0x00, 0x20, // sub-response 1
		0x05, 0x06, 0x33, 0xCD, 0x00, 0x40) // sub-response 2

	if err := req.Validate(); err != nil {
		t.Errorf("Validate() = %v, want nil", err)
	}
	p, err := req.Encode()
	if got := marshalled(t, p, err); !bytes.Equal(got, wantPDU) {
		t.Errorf("request PDU = % X, want % X", got, wantPDU)
	}
	records, err := req.ParseRecords(resp)
	if want := [][]uint16{{0x0DFE, 0x0020}, {0x33CD, 0x0040}}; err != nil || !slices.EqualFunc(records, want, slices.Equal) {
		t.Errorf("ParseRecords() = %#04x, %v; want %#04x", records, err, want)
	}
}

func TestReadFileRecordRequest_limits(t *testing.T) {
	one := func(file, record, length uint16) ReadFileRecordRequest {
		return ReadFileRecordRequest{Ranges: []FileRecordRange{{File: file, Record: record, Length: length}}}
	}
	tests := []struct {
		name    string
		req     ReadFileRecordRequest
		wantErr error // nil means valid
	}{
		{"one sub-request of one record", one(1, 0, 1), nil},
		{"35 sub-requests", ReadFileRecordRequest{Ranges: fileRanges(35, 1)}, nil},
		{"35 sub-requests of 2 records: response data length 210", ReadFileRecordRequest{Ranges: fileRanges(35, 2)}, nil},
		{"no sub-requests", ReadFileRecordRequest{}, ErrQuantity},
		{"36 sub-requests", ReadFileRecordRequest{Ranges: fileRanges(36, 1)}, ErrQuantity},
		{"file number 0", one(0, 0, 1), ErrFieldValue},
		{"file number 0xFFFF", one(0xFFFF, 0, 1), nil},
		{"file number 11, beyond what legacy equipment supports, is valid", one(11, 0, 1), nil},
		{"record length 0", one(1, 0, 0), ErrQuantity},
		{"record 0x270F, the last", one(1, 0x270F, 1), nil},
		{"record 0x2710", one(1, 0x2710, 1), ErrAddressRange},
		{"record 0xFFFF", one(1, 0xFFFF, 1), ErrAddressRange},
		{"two records from the last", one(1, 0x270F, 2), ErrAddressRange},
		{"121 records: response data length 244", one(1, 0, 121), nil},
		{"122 records: response data length 246", one(1, 0, 122), ErrPDUSize},
		{"record length 0xFFFF", one(1, 0, 0xFFFF), ErrAddressRange},
		{"35 sub-requests of 3 records: response data length 280", ReadFileRecordRequest{Ranges: fileRanges(35, 3)}, ErrPDUSize},
		{"overlapping ranges in one file", ReadFileRecordRequest{Ranges: []FileRecordRange{{1, 10, 5}, {1, 12, 5}}}, nil},
		// APP Figure 24 checks the byte count before each sub-request.
		{"the number of sub-requests is checked before the ranges", ReadFileRecordRequest{Ranges: append(fileRanges(35, 1), FileRecordRange{})}, ErrQuantity},
		{"a later invalid sub-request is found", ReadFileRecordRequest{Ranges: append(fileRanges(3, 1), FileRecordRange{File: 1, Record: 9999, Length: 2})}, ErrAddressRange},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, err := tt.req.Encode()

			if !errors.Is(err, tt.wantErr) || !errors.Is(tt.req.Validate(), tt.wantErr) {
				t.Fatalf("Encode() error = %v, Validate() = %v, want %v", err, tt.req.Validate(), tt.wantErr)
			}
			if tt.wantErr == nil {
				if want := 2 + 7*len(tt.req.Ranges); p.Size() != want || p.ValidateRequest() != nil {
					t.Errorf("encoded request of %d bytes, want %d; ValidateRequest: %v", p.Size(), want, p.ValidateRequest())
				}
				return
			}
			var pe *ProtocolError
			if p.Function != 0 || p.Data != nil || errors.As(err, &pe) {
				t.Errorf("Encode() = %+v, %v, want no PDU and a request error, not a protocol error", p, err)
			}
			records, err := tt.req.ParseRecords(readFileResponse([]uint16{0}))
			if records != nil || !errors.Is(err, tt.wantErr) {
				t.Errorf("ParseRecords() = %v, %v, want the request error %v", records, err, tt.wantErr)
			}
		})
	}
}

func TestReadFileRecordRequest_largestRequestAndResponse(t *testing.T) {
	req := ReadFileRecordRequest{Ranges: fileRanges(35, 2)}
	p, err := req.Encode()
	if got := marshalled(t, p, err); len(got) != 2+245 || got[1] != 0xF5 {
		t.Errorf("request has %d bytes and byte count %#02x, want 247 and 0xF5", len(got), got[1])
	}

	single := ReadFileRecordRequest{Ranges: []FileRecordRange{{File: 1, Record: 0, Length: 121}}}
	values := make([]uint16, 121)
	for i := range values {
		values[i] = uint16(0xA500 + i)
	}
	resp := readFileResponse(values)
	b, _ := resp.MarshalBinary()
	if _, err := ParseResponse(b); err != nil || len(b) != 246 {
		t.Fatalf("largest response: %d bytes, ParseResponse: %v", len(b), err)
	}
	records, err := single.ParseRecords(resp)
	if err != nil || len(records) != 1 || !slices.Equal(records[0], values) {
		t.Errorf("ParseRecords() = %v, %v; want the 121 values", records, err)
	}
}

func TestReadFileRecordRequest_35SubResponsesInOrder(t *testing.T) {
	req := ReadFileRecordRequest{Ranges: fileRanges(35, 2)}
	want := make([][]uint16, 35)
	for i := range want {
		want[i] = []uint16{uint16(i), uint16(0x8000 | i)}
	}

	records, err := req.ParseRecords(readFileResponse(want...))

	if err != nil || !slices.EqualFunc(records, want, slices.Equal) {
		t.Errorf("ParseRecords() = %v, %v; want %v", records, err, want)
	}
}

func TestReadFileRecordRequest_malformedResponses(t *testing.T) {
	// Two sub-requests: 2 records, then 1 record.
	req := ReadFileRecordRequest{Ranges: []FileRecordRange{{File: 4, Record: 1, Length: 2}, {File: 3, Record: 9, Length: 1}}}
	tests := []struct {
		name      string
		resp      PDU
		wantErr   error
		wantField string
	}{
		{"no response data length", response(0x14), ErrTruncated, "response data length"},
		{"response data length one less", response(0x14, 0x09, 0x05, 0x06, 0, 1, 0, 2, 0x03, 0x06, 0), ErrByteCount, "response data length"},
		{"response data length one more", response(0x14, 0x0B, 0x05, 0x06, 0, 1, 0, 2, 0x03, 0x06, 0, 3, 0), ErrByteCount, "response data length"},
		{"response data length 0", response(0x14, 0x00), ErrByteCount, "response data length"},
		{"sub-responses truncated", response(0x14, 0x0A, 0x05, 0x06, 0, 1, 0, 2, 0x03, 0x06, 0), ErrTruncated, "sub-responses"},
		{"sub-responses missing", response(0x14, 0x0A), ErrTruncated, "sub-responses"},
		{"trailing byte", response(0x14, 0x0A, 0x05, 0x06, 0, 1, 0, 2, 0x03, 0x06, 0, 3, 0), ErrTrailingData, "sub-responses"},
		{"sub-response lengths swapped", response(0x14, 0x0A, 0x03, 0x06, 0, 1, 0x05, 0x06, 0, 2, 0, 3), ErrByteCount, "sub-response 1 file response length"},
		{"second sub-response length without the reference type", response(0x14, 0x0A, 0x05, 0x06, 0, 1, 0, 2, 0x02, 0x06, 0, 3), ErrByteCount, "sub-response 2 file response length"},
		{"file response length in registers", response(0x14, 0x0A, 0x02, 0x06, 0, 1, 0, 2, 0x03, 0x06, 0, 3), ErrByteCount, "sub-response 1 file response length"},
		{"reference type 0", response(0x14, 0x0A, 0x05, 0x00, 0, 1, 0, 2, 0x03, 0x06, 0, 3), ErrFieldValue, "sub-response 1 reference type"},
		{"reference type 7 in the second sub-response", response(0x14, 0x0A, 0x05, 0x06, 0, 1, 0, 2, 0x03, 0x07, 0, 3), ErrFieldValue, "sub-response 2 reference type"},
		{"request echoed", response(0x14, 0x0E, 0x06, 0x00, 0x04, 0x00, 0x01, 0x00, 0x02, 0x06, 0x00, 0x03, 0x00, 0x09, 0x00, 0x01), ErrByteCount, "response data length"},
		{"answered by Write File Record", response(0x15, 0x0A, 0x05, 0x06, 0, 1, 0, 2, 0x03, 0x06, 0, 3), ErrFunctionCode, "function code"},
		{"exception of Write File Record", response(0x95, 0x02), ErrFunctionCode, "function code"},
		{"exception response without code", response(0x94), ErrPDUSize, "exception response PDU"},
		{"exception response of 3 bytes", response(0x94, 0x08, 0x00), ErrPDUSize, "exception response PDU"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			records, err := req.ParseRecords(tt.resp)

			if records != nil {
				t.Errorf("records %v returned with a malformed response", records)
			}
			var pe *ProtocolError
			if !errors.As(err, &pe) || !errors.Is(err, tt.wantErr) {
				t.Fatalf("ParseRecords() = %v, want a *ProtocolError of kind %v", err, tt.wantErr)
			}
			if pe.Field != tt.wantField || pe.Spec == "" || pe.Detail == "" {
				t.Errorf("ProtocolError = %+v, want field %q, a detail and a citation", pe, tt.wantField)
			}
		})
	}
	// The same response with correct lengths is accepted.
	records, err := req.ParseRecords(response(0x14, 0x0A, 0x05, 0x06, 0, 1, 0, 2, 0x03, 0x06, 0, 3))
	if want := [][]uint16{{1, 2}, {3}}; err != nil || !slices.EqualFunc(records, want, slices.Equal) {
		t.Errorf("ParseRecords() = %v, %v; want %v", records, err, want)
	}
}

func TestReadFileRecordRequest_recordsShareNoMemoryWithTheResponse(t *testing.T) {
	req := ReadFileRecordRequest{Ranges: []FileRecordRange{{File: 1, Record: 0, Length: 2}}}
	resp := readFileResponse([]uint16{0x1234, 0x5678})
	records, err := req.ParseRecords(resp)
	if err != nil {
		t.Fatalf("ParseRecords: %v", err)
	}

	for i := range resp.Data {
		resp.Data[i] = 0xFF
	}

	if want := []uint16{0x1234, 0x5678}; !slices.Equal(records[0], want) {
		t.Errorf("records changed with the response: %#04x, want %#04x", records[0], want)
	}
}

func TestReadFileRecordRequest_decodeEveryExceptionCode(t *testing.T) {
	req := ReadFileRecordRequest{Ranges: fileRanges(1, 1)}
	for code := range 256 {
		records, err := req.ParseRecords(PDU{Function: 0x94, Data: []byte{byte(code)}})

		var ee *ExceptionError
		if records != nil || !errors.As(err, &ee) || *ee != (ExceptionError{Function: ReadFileRecord, Code: ExceptionCode(code)}) {
			t.Errorf("exception code %#02x: %v, %v; want no records and *ExceptionError with that code", code, records, err)
		}
	}
}

func TestFileRecordRequests_exception08IsMemoryParityError(t *testing.T) {
	// APP §7: exception 08 is used with function codes 20 and 21 when the
	// extended file area fails a consistency check.
	_, readErr := ReadFileRecordRequest{Ranges: fileRanges(1, 1)}.ParseRecords(response(0x94, 0x08))
	writeErr := WriteFileRecordRequest{Records: fileRecordsData(1, 1)}.CheckResponse(response(0x95, 0x08))
	for _, err := range []error{readErr, writeErr} {
		var ee *ExceptionError
		if !errors.As(err, &ee) || ee.Code != MemoryParityError || ee.Code.String() != "Memory Parity Error" {
			t.Errorf("error = %v, want exception 08 Memory Parity Error", err)
		}
	}
}

func TestWriteFileRecordRequest_specificationExample(t *testing.T) {
	// APP §6.15: three registers in file 4 starting at record 7.
	req := WriteFileRecordRequest{Records: []FileRecordData{{File: 4, Record: 7, Values: []uint16{0x06AF, 0x04BE, 0x100D}}}}
	wantPDU := []byte{
		0x15,
		0x0D,                                     // request data length
		0x06, 0x00, 0x04, 0x00, 0x07, 0x00, 0x03, // reference type, file, record, record length
		0x06, 0xAF, 0x04, 0xBE, 0x10, 0x0D, // record data
	}

	if err := req.Validate(); err != nil {
		t.Errorf("Validate() = %v, want nil", err)
	}
	if got := encoded(t, req); !bytes.Equal(got, wantPDU) {
		t.Errorf("request PDU = % X, want % X", got, wantPDU)
	}
	// The normal response is an echo of the request.
	if err := req.CheckResponse(response(wantPDU...)); err != nil {
		t.Errorf("CheckResponse(echo) = %v, want nil", err)
	}
}

func TestWriteFileRecordRequest_limits(t *testing.T) {
	one := func(file, record uint16, n int) WriteFileRecordRequest {
		return WriteFileRecordRequest{Records: []FileRecordData{{File: file, Record: record, Values: make([]uint16, n)}}}
	}
	tests := []struct {
		name    string
		req     WriteFileRecordRequest
		wantErr error // nil means valid
	}{
		{"one sub-request of one record: request data length 9", one(1, 0, 1), nil},
		{"122 records: request data length 251", one(1, 0, 122), nil},
		{"123 records: request data length 253", one(1, 0, 123), ErrPDUSize},
		{"27 sub-requests of one record: request data length 243", WriteFileRecordRequest{Records: fileRecordsData(27, 1)}, nil},
		{"28 sub-requests of one record: request data length 252", WriteFileRecordRequest{Records: fileRecordsData(28, 1)}, ErrPDUSize},
		{"35 sub-requests, the Read File Record maximum", WriteFileRecordRequest{Records: fileRecordsData(35, 1)}, ErrPDUSize},
		{"no sub-requests", WriteFileRecordRequest{}, ErrQuantity},
		{"no records", one(1, 0, 0), ErrQuantity},
		{"file number 0", one(0, 0, 1), ErrFieldValue},
		{"file number 0xFFFF", one(0xFFFF, 0, 1), nil},
		{"record 0x270F, the last", one(1, 0x270F, 1), nil},
		{"record 0x2710", one(1, 0x2710, 1), ErrAddressRange},
		{"two records from the last", one(1, 0x270F, 2), ErrAddressRange},
		{"65537 records, 1 as a 16-bit field", one(1, 0, 65537), ErrAddressRange},
		{"a later invalid sub-request is found", WriteFileRecordRequest{Records: append(fileRecordsData(2, 1), FileRecordData{File: 0, Values: []uint16{1}})}, ErrFieldValue},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, err := tt.req.Encode()

			if !errors.Is(err, tt.wantErr) || !errors.Is(tt.req.Validate(), tt.wantErr) {
				t.Fatalf("Encode() error = %v, Validate() = %v, want %v", err, tt.req.Validate(), tt.wantErr)
			}
			if tt.wantErr == nil {
				want := 2
				for _, rec := range tt.req.Records {
					want += 7 + 2*len(rec.Values)
				}
				if p.Size() != want || int(p.Data[0]) != want-2 || p.ValidateRequest() != nil {
					t.Errorf("encoded request of %d bytes with data length %d, want %d; ValidateRequest: %v", p.Size(), p.Data[0], want, p.ValidateRequest())
				}
				return
			}
			var pe *ProtocolError
			if p.Function != 0 || p.Data != nil || errors.As(err, &pe) {
				t.Errorf("Encode() = %+v, %v, want no PDU and a request error, not a protocol error", p, err)
			}
			if err := tt.req.CheckResponse(response(0x15, 0x09, 0x06, 0, 1, 0, 0, 0, 1, 0, 0)); !errors.Is(err, tt.wantErr) {
				t.Errorf("CheckResponse() = %v, want the request error %v", err, tt.wantErr)
			}
		})
	}
}

func TestWriteFileRecordRequest_everySubRequestIsEncoded(t *testing.T) {
	req := WriteFileRecordRequest{Records: []FileRecordData{
		{File: 0x0102, Record: 0x0304, Values: []uint16{0xA1A2}},
		{File: 0xFFFF, Record: 0x270E, Values: []uint16{0x0000, 0xFFFF}},
	}}
	want := []byte{0x15, 0x14,
		0x06, 0x01, 0x02, 0x03, 0x04, 0x00, 0x01, 0xA1, 0xA2,
		0x06, 0xFF, 0xFF, 0x27, 0x0E, 0x00, 0x02, 0x00, 0x00, 0xFF, 0xFF}

	if got := encoded(t, req); !bytes.Equal(got, want) {
		t.Errorf("request PDU = % X, want % X", got, want)
	}
}

func TestWriteFileRecordRequest_encodingSharesNoMemoryWithTheValues(t *testing.T) {
	values := []uint16{1, 2, 3}
	p, _ := WriteFileRecordRequest{Records: []FileRecordData{{File: 1, Values: values}}}.Encode()
	before := slices.Clone(p.Data)

	values[0] = 0xFFFF

	if !bytes.Equal(p.Data, before) {
		t.Errorf("PDU changed with the values: % X, want % X", p.Data, before)
	}
}

func TestWriteFileRecordRequest_malformedAcknowledgements(t *testing.T) {
	// Two sub-requests: file 4 record 7 with two values, file 3 record 9
	// with one.
	req := WriteFileRecordRequest{Records: []FileRecordData{
		{File: 4, Record: 7, Values: []uint16{0x06AF, 0x04BE}},
		{File: 3, Record: 9, Values: []uint16{0x100D}},
	}}
	echo := func(edit func([]byte) []byte) PDU {
		b := []byte{0x15, 0x14,
			0x06, 0x00, 0x04, 0x00, 0x07, 0x00, 0x02, 0x06, 0xAF, 0x04, 0xBE,
			0x06, 0x00, 0x03, 0x00, 0x09, 0x00, 0x01, 0x10, 0x0D}
		return response(edit(b)...)
	}
	set := func(i int, v byte) func([]byte) []byte {
		return func(b []byte) []byte { b[i] = v; return b }
	}
	tests := []struct {
		name       string
		resp       PDU
		wantErr    error
		wantField  string
		wantDetail string
	}{
		{"request data length differs", echo(set(1, 0x13)), ErrEcho, "request data length", "0x13, request 0x14"},
		{"reference type of sub-request 1", echo(set(2, 0x07)), ErrEcho, "sub-request 1 reference type", "0x07, request 0x06"},
		{"file number of sub-request 1", echo(set(4, 0x05)), ErrEcho, "sub-request 1 file number", "0x0005, request 0x0004"},
		{"record number of sub-request 1", echo(set(5, 0x01)), ErrEcho, "sub-request 1 record number", "0x0107, request 0x0007"},
		{"record length of sub-request 1", echo(set(8, 0x01)), ErrEcho, "sub-request 1 record length", "0x0001, request 0x0002"},
		{"first record of sub-request 1", echo(set(9, 0x07)), ErrEcho, "sub-request 1 record data, record 7", "0x07AF, request 0x06AF"},
		{"second record of sub-request 1", echo(set(12, 0xBF)), ErrEcho, "sub-request 1 record data, record 8", "0x04BF, request 0x04BE"},
		{"reference type of sub-request 2", echo(set(13, 0x00)), ErrEcho, "sub-request 2 reference type", "0x00, request 0x06"},
		{"file number of sub-request 2", echo(set(14, 0x01)), ErrEcho, "sub-request 2 file number", "0x0103, request 0x0003"},
		{"record number of sub-request 2", echo(set(17, 0x0A)), ErrEcho, "sub-request 2 record number", "0x000A, request 0x0009"},
		{"record length of sub-request 2", echo(set(19, 0x02)), ErrEcho, "sub-request 2 record length", "0x0002, request 0x0001"},
		{"record of sub-request 2", echo(set(21, 0x0E)), ErrEcho, "sub-request 2 record data, record 9", "0x100E, request 0x100D"},
		{"last byte missing", echo(func(b []byte) []byte { return b[:len(b)-1] }), ErrTruncated, "echo of the request", "20 data bytes, want 21"},
		{"trailing byte", echo(func(b []byte) []byte { return append(b, 0) }), ErrTrailingData, "echo of the request", "22 data bytes, want 21"},
		{"only the request data length", response(0x15, 0x14), ErrTruncated, "echo of the request", "1 data bytes, want 21"},
		{"no data", response(0x15), ErrTruncated, "echo of the request", "0 data bytes, want 21"},
		{"answered like Write Multiple Registers", response(0x15, 0x00, 0x07, 0x00, 0x02), ErrTruncated, "echo of the request", "4 data bytes, want 21"},
		{"answered by Read File Record", echo(set(0, 0x14)), ErrFunctionCode, "function code", ""},
		{"exception of Read File Record", response(0x94, 0x02), ErrFunctionCode, "function code", ""},
		{"exception response of 3 bytes", response(0x95, 0x02, 0x00), ErrPDUSize, "exception response PDU", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := req.CheckResponse(tt.resp)

			var pe *ProtocolError
			if !errors.As(err, &pe) || !errors.Is(err, tt.wantErr) {
				t.Fatalf("CheckResponse() = %v, want a *ProtocolError of kind %v", err, tt.wantErr)
			}
			if pe.Field != tt.wantField || pe.Spec == "" || pe.Detail == "" || tt.wantDetail != "" && pe.Detail != tt.wantDetail {
				t.Errorf("ProtocolError = %+v, want field %q, detail %q and a citation", pe, tt.wantField, tt.wantDetail)
			}
		})
	}
	if err := req.CheckResponse(echo(func(b []byte) []byte { return b })); err != nil {
		t.Errorf("CheckResponse(exact echo) = %v, want nil", err)
	}
}

func TestWriteFileRecordRequest_decodeEveryExceptionCode(t *testing.T) {
	req := WriteFileRecordRequest{Records: fileRecordsData(2, 3)}
	for code := range 256 {
		err := req.CheckResponse(PDU{Function: 0x95, Data: []byte{byte(code)}})

		var ee *ExceptionError
		if !errors.As(err, &ee) || *ee != (ExceptionError{Function: WriteFileRecord, Code: ExceptionCode(code)}) {
			t.Errorf("exception code %#02x: %v, want *ExceptionError with that code", code, err)
		}
	}
}

func TestFileRecordRequests_functionCodesAndLimits(t *testing.T) {
	// APP §6.14, §6.15.
	if ReadFileRecord != 0x14 || WriteFileRecord != 0x15 || FileReferenceType != 6 {
		t.Errorf("function codes %#02x, %#02x and reference type %d, want 0x14, 0x15, 6", ReadFileRecord, WriteFileRecord, FileReferenceType)
	}
	if FileRecords != 0x270F+1 || MaxReadFileResponseLength != 0xF5 || MaxWriteFileRequestLength != 0xFB {
		t.Errorf("limits %d, %#02x, %#02x, want 10000, 0xF5, 0xFB", FileRecords, MaxReadFileResponseLength, MaxWriteFileRequestLength)
	}
	if MaxReadFileSubRequests != 0xF5/7 || 2+MaxWriteFileRequestLength != MaxPDUSize {
		t.Errorf("MaxReadFileSubRequests = %d, want %d; the largest Write File Record request must fill the PDU", MaxReadFileSubRequests, 0xF5/7)
	}
}
