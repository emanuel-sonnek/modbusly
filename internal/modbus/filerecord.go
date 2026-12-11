package modbus

import (
	"encoding/binary"
	"fmt"
)

// Function codes of the file record operations (APP §6.14, §6.15).
const (
	ReadFileRecord  FunctionCode = 0x14
	WriteFileRecord FunctionCode = 0x15
)

// FileReferenceType is the reference type of every sub-request and
// sub-response of the file record operations; APP §6.14 and §6.15 allow
// only 6. The request types have no field for it: they always send 6.
const FileReferenceType = 6

// Limits of the file record operations (APP §6.14, §6.15).
const (
	// FileRecords is the number of records in each file, addressed 0–9999
	// (0x0000–0x270F). A record is one 16-bit register.
	FileRecords = 10000
	// MaxReadFileSubRequests is the largest number of sub-requests in one
	// Read File Record request: each takes 7 bytes, and the byte count is
	// at most 0xF5.
	MaxReadFileSubRequests = 35
	// MaxReadFileResponseLength is the largest response data length of
	// Read File Record, 0xF5: 2 bytes per sub-response plus 2 per record.
	// It also keeps the response within MaxPDUSize, as APP §6.14 requires.
	MaxReadFileResponseLength = 0xF5
	// MaxWriteFileRequestLength is the largest request data length of
	// Write File Record, 0xFB: 7 bytes per sub-request plus 2 per record.
	// With function code and length byte, the request then has
	// MaxPDUSize bytes.
	MaxWriteFileRequestLength = 0xFB
)

// Sizes of the fixed parts of the file record PDUs (APP §6.14, §6.15).
const (
	// fileSubRequestSize is a sub-request without record data: reference
	// type, file number, record number and record length.
	fileSubRequestSize = 7
	// fileSubResponseHeader is the file response length byte and the
	// reference type that start each Read File Record sub-response.
	fileSubResponseHeader = 2
)

// FileRecordRange names Length contiguous records of one file, starting at
// record number Record: one sub-request of Read File Record (APP §6.14).
// File is 1–65535; the records must end within the file, Record + Length ≤
// FileRecords. APP §6.14 and §6.15 note that file numbers above 10 may not
// work with legacy equipment; they are still valid.
type FileRecordRange struct {
	File   uint16
	Record uint16
	Length uint16
}

// FileRecordData is one sub-request of Write File Record (APP §6.15): it
// writes Values to len(Values) contiguous records of File, starting at
// record number Record. Values[i] is the new value of record Record + i;
// the record length is len(Values). The limits of FileRecordRange apply.
type FileRecordData struct {
	File   uint16
	Record uint16
	Values []uint16
}

// checkFileRange reports whether n records of file starting at record are
// a valid sub-request, the one at index i: the file number is not 0
// (APP §6.14, §6.15: 0x0001–0xFFFF), n is at least 1, and the records end
// within the file (APP §6.14, §6.15: records 0x0000–0x270F). Neither APP
// section bounds the record length from below; a sub-request without
// records is rejected as Modbusly policy, like a read or write of zero
// items.
func checkFileRange(i int, file, record uint16, n int, spec string) error {
	if file == 0 {
		return fmt.Errorf("modbus: %w: sub-request %d: file number 0, want 1..65535 (%s)", ErrFieldValue, i+1, spec)
	}
	if n < 1 {
		return fmt.Errorf("modbus: %w: sub-request %d: record length 0, want at least 1 (%s)", ErrQuantity, i+1, spec)
	}
	if end := int(record) + n; end > FileRecords {
		return fmt.Errorf("modbus: %w: sub-request %d: %d records from record %d of file %d reach record %d, the last is %d (%s)",
			ErrAddressRange, i+1, n, record, file, end-1, FileRecords-1, spec)
	}
	return nil
}

// ReadFileRecordRequest reads the records of one or more ranges, each in
// one file, in a single transaction (APP §6.14). The ranges may be in
// different files, apart from each other or overlapping; the response
// carries one sub-response per range, in order.
type ReadFileRecordRequest struct {
	Ranges []FileRecordRange
}

// Validate reports whether r may be sent. As in APP Figure 24, the number
// of sub-requests is checked first: 1 to MaxReadFileSubRequests, the byte
// count range 0x07–0xF5. Then each range in order, as checkFileRange
// describes. Last, the expected response must fit: its data length, 2
// bytes per range plus 2 per record, must not exceed
// MaxReadFileResponseLength. APP §6.14 states this limit as the response
// data length range and as the 253-byte PDU rule; the range is the
// stricter of the two.
func (r ReadFileRecordRequest) Validate() error {
	if n := len(r.Ranges); n < 1 || n > MaxReadFileSubRequests {
		return fmt.Errorf("modbus: %w: %d sub-requests, want 1..%d (APP §6.14)", ErrQuantity, n, MaxReadFileSubRequests)
	}
	length := 0
	for i, rg := range r.Ranges {
		if err := checkFileRange(i, rg.File, rg.Record, int(rg.Length), "APP §6.14"); err != nil {
			return err
		}
		if length += fileSubResponseHeader + 2*int(rg.Length); length > MaxReadFileResponseLength {
			return fmt.Errorf("modbus: %w: the expected response data length reaches %d bytes at sub-request %d, the maximum is %d (APP §6.14)",
				ErrPDUSize, length, i+1, MaxReadFileResponseLength)
		}
	}
	return nil
}

// responseLength returns the response data length the server must
// announce for r: per range the file response length byte, the reference
// type and 2 bytes per record.
func (r ReadFileRecordRequest) responseLength() int {
	n := 0
	for _, rg := range r.Ranges {
		n += fileSubResponseHeader + 2*int(rg.Length)
	}
	return n
}

// Encode returns the request PDU: function code, byte count 7 × number of
// ranges, and per range reference type 6, file number, record number and
// record length, each big-endian (APP §4.2, §6.14). It fails if Validate
// does.
func (r ReadFileRecordRequest) Encode() (PDU, error) {
	if err := r.Validate(); err != nil {
		return PDU{}, err
	}
	n := fileSubRequestSize * len(r.Ranges)
	data := make([]byte, 1, 1+n)
	data[0] = byte(n)
	for _, rg := range r.Ranges {
		data = append(data, FileReferenceType)
		data = binary.BigEndian.AppendUint16(data, rg.File)
		data = binary.BigEndian.AppendUint16(data, rg.Record)
		data = binary.BigEndian.AppendUint16(data, rg.Length)
	}
	return PDU{Function: ReadFileRecord, Data: data}, nil
}

// ParseRecords decodes the response to r (APP §6.14). records[i] holds the
// records of r.Ranges[i]: records[i][j] is record r.Ranges[i].Record + j of
// file r.Ranges[i].File, sent high byte first (APP §4.2).
//
// The checks run in this order: function code; response data length
// present and equal to what r requires; data exactly that long (shorter:
// truncated, longer: trailing data); then per sub-response its file
// response length, which must be 1 + 2 × the range's record length, and
// its reference type, which must be 6. A failure is a *ProtocolError. The
// lower bound 0x07 that APP §6.14 lists for both length fields is not
// applied: its own example has file response length 0x05, and a request
// for one or two records needs less than 7 bytes. An exception response is
// returned as an *ExceptionError. Records are never returned together with
// an error. It fails with Validate's error if r is invalid.
func (r ReadFileRecordRequest) ParseRecords(resp PDU) ([][]uint16, error) {
	if err := r.Validate(); err != nil {
		return nil, err
	}
	if err := checkResponseFunction(ReadFileRecord, resp); err != nil {
		return nil, err
	}
	const spec = "APP §6.14"
	if len(resp.Data) == 0 {
		return nil, &ProtocolError{Kind: ErrTruncated, Field: "response data length", Detail: "missing", Spec: spec}
	}
	want := r.responseLength()
	if got := int(resp.Data[0]); got != want {
		return nil, &ProtocolError{
			Kind:   ErrByteCount,
			Field:  "response data length",
			Detail: fmt.Sprintf("%d, want %d for %d sub-requests", got, want, len(r.Ranges)),
			Spec:   spec,
		}
	}
	data := resp.Data[1:]
	if len(data) != want {
		kind := ErrTruncated
		if len(data) > want {
			kind = ErrTrailingData
		}
		return nil, &ProtocolError{
			Kind:   kind,
			Field:  "sub-responses",
			Detail: fmt.Sprintf("%d bytes, response data length announces %d", len(data), want),
			Spec:   spec,
		}
	}
	// The lengths of all sub-responses add up to len(data), so each
	// sub-response is within data when its length is checked.
	records := make([][]uint16, len(r.Ranges))
	for i, rg := range r.Ranges {
		n := 1 + 2*int(rg.Length)
		if got := int(data[0]); got != n {
			return nil, &ProtocolError{
				Kind:   ErrByteCount,
				Field:  fmt.Sprintf("sub-response %d file response length", i+1),
				Detail: fmt.Sprintf("%d, want %d for %d records", got, n, rg.Length),
				Spec:   spec,
			}
		}
		if ref := data[1]; ref != FileReferenceType {
			return nil, &ProtocolError{
				Kind:   ErrFieldValue,
				Field:  fmt.Sprintf("sub-response %d reference type", i+1),
				Detail: fmt.Sprintf("%d, want %d", ref, FileReferenceType),
				Spec:   spec,
			}
		}
		records[i] = decodeRegisters(data[fileSubResponseHeader : 1+n])
		data = data[1+n:]
	}
	return records, nil
}

// WriteFileRecordRequest writes the records of one or more sub-requests,
// each in one file, in a single transaction (APP §6.15).
type WriteFileRecordRequest struct {
	Records []FileRecordData
}

// Validate reports whether r may be sent: it has at least one sub-request,
// each passes checkFileRange in order, and the request data length, 7
// bytes per sub-request plus 2 per record, does not exceed
// MaxWriteFileRequestLength (APP §6.15: 0x09–0xFB, within the 253-byte
// PDU). The lower bound 0x09 holds for every request that passes the other
// checks. APP Figure 25 checks 0x07–0xF5 instead, the range of Read File
// Record; the field definition and the PDU rule are followed here.
func (r WriteFileRecordRequest) Validate() error {
	if len(r.Records) == 0 {
		return fmt.Errorf("modbus: %w: no sub-requests, want at least 1 (APP §6.15)", ErrQuantity)
	}
	length := 0
	for i, rec := range r.Records {
		if err := checkFileRange(i, rec.File, rec.Record, len(rec.Values), "APP §6.15"); err != nil {
			return err
		}
		if length += fileSubRequestSize + 2*len(rec.Values); length > MaxWriteFileRequestLength {
			return fmt.Errorf("modbus: %w: the request data length reaches %d bytes at sub-request %d, the maximum is %d (APP §6.15)",
				ErrPDUSize, length, i+1, MaxWriteFileRequestLength)
		}
	}
	return nil
}

// Encode returns the request PDU: function code, request data length, and
// per sub-request reference type 6, file number, record number, record
// length len(Values) and the values, each big-endian (APP §4.2, §6.15). It
// fails if Validate does.
func (r WriteFileRecordRequest) Encode() (PDU, error) {
	if err := r.Validate(); err != nil {
		return PDU{}, err
	}
	n := 0
	for _, rec := range r.Records {
		n += fileSubRequestSize + 2*len(rec.Values)
	}
	data := make([]byte, 1, 1+n)
	data[0] = byte(n)
	for _, rec := range r.Records {
		data = append(data, FileReferenceType)
		data = binary.BigEndian.AppendUint16(data, rec.File)
		data = binary.BigEndian.AppendUint16(data, rec.Record)
		data = binary.BigEndian.AppendUint16(data, uint16(len(rec.Values)))
		for _, v := range rec.Values {
			data = binary.BigEndian.AppendUint16(data, v)
		}
	}
	return PDU{Function: WriteFileRecord, Data: data}, nil
}

// CheckResponse checks the response to r. The normal response is an echo
// of the request (APP §6.15), byte for byte. The checks run in this order:
// function code, data length, then the first byte that differs, reported
// with the field that contains it, for example "sub-request 2 record
// number". It fails with Validate's error if r is invalid.
func (r WriteFileRecordRequest) CheckResponse(resp PDU) error {
	req, err := r.Encode()
	if err != nil {
		return err
	}
	if err := checkResponseFunction(WriteFileRecord, resp); err != nil {
		return err
	}
	const spec = "APP §6.15"
	want := req.Data
	if len(resp.Data) != len(want) {
		kind := ErrTruncated
		if len(resp.Data) > len(want) {
			kind = ErrTrailingData
		}
		return &ProtocolError{
			Kind:   kind,
			Field:  "echo of the request",
			Detail: fmt.Sprintf("%d data bytes, want %d", len(resp.Data), len(want)),
			Spec:   spec,
		}
	}
	for i := range want {
		if resp.Data[i] == want[i] {
			continue
		}
		name, start, end := r.fieldAt(i)
		return &ProtocolError{
			Kind:   ErrEcho,
			Field:  name,
			Detail: fmt.Sprintf("0x%X, request 0x%X", resp.Data[start:end], want[start:end]),
			Spec:   spec,
		}
	}
	return nil
}

// fileSubRequestFields are the fields of a Write File Record sub-request
// before its record data, with their sizes (APP §6.15).
var fileSubRequestFields = [...]struct {
	name string
	size int
}{{"reference type", 1}, {"file number", 2}, {"record number", 2}, {"record length", 2}}

// fieldAt names the field of r's encoded request data that contains byte
// off and returns the field's bounds [start, end). off must be less than
// the length of the encoded data.
func (r WriteFileRecordRequest) fieldAt(off int) (name string, start, end int) {
	if off == 0 {
		return "request data length", 0, 1
	}
	start = 1
	for i, rec := range r.Records {
		for _, f := range fileSubRequestFields {
			if off < start+f.size {
				return fmt.Sprintf("sub-request %d %s", i+1, f.name), start, start + f.size
			}
			start += f.size
		}
		if off < start+2*len(rec.Values) {
			k := (off - start) / 2
			return fmt.Sprintf("sub-request %d record data, record %d", i+1, int(rec.Record)+k), start + 2*k, start + 2*k + 2
		}
		start += 2 * len(rec.Values)
	}
	return "request data", off, off + 1
}
