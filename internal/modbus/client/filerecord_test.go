package client

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/emanuel-sonnek/modbusly/internal/modbus"
	"github.com/emanuel-sonnek/modbusly/internal/modbus/modbustest"
)

// newFileRecords returns n values for the records of file from record on;
// record record + i gets the complement of its initial value on the
// deterministic server, so that every written record changes.
func newFileRecords(file int, record uint16, n int) []uint16 {
	v := make([]uint16, n)
	for i := range v {
		v[i] = ^modbustest.FileRecordAt(file, int(record)+i)
	}
	return v
}

// writeFileRecordPDU encodes a Write File Record request, which is also its
// acknowledgement, as APP §6.15 lays it out, independently of package
// modbus.
func writeFileRecordPDU(records ...modbus.FileRecordData) []byte {
	var data []byte
	for _, rec := range records {
		data = append(data, 6)
		data = append(data, be(rec.File, rec.Record, uint16(len(rec.Values)))...)
		data = append(data, be(rec.Values...)...)
	}
	return append([]byte{0x15, byte(len(data))}, data...)
}

// fileRecordWrite is WriteFileRecord as a writeMethod: it writes n records
// of file 1 from record number address in one sub-request. Its items are
// not in the four data tables, so it joins only the write tests that do
// not read items back (allWriteMethods).
var fileRecordWrite = writeMethod{
	name: "WriteFileRecord", fc: 0x15, max: 122,
	write: func(c *Client, ctx context.Context, a uint16, n int) (WriteResult, error) {
		return c.WriteFileRecord(ctx, []modbus.FileRecordData{{File: 1, Record: a, Values: newFileRecords(1, a, n)}})
	},
	ack: func(a uint16, n int) []byte {
		return writeFileRecordPDU(modbus.FileRecordData{File: 1, Record: a, Values: newFileRecords(1, a, n)})
	},
}

// readFileBack reads the records of file from lo to hi - 1, in requests of
// at most 100 records.
func readFileBack(t *testing.T, c *Client, file uint16, lo, hi int) []uint16 {
	t.Helper()
	var got []uint16
	for from := lo; from < hi; from += 100 {
		n := min(100, hi-from)
		r, err := c.ReadFileRecord(context.Background(), []modbus.FileRecordRange{{File: file, Record: uint16(from), Length: uint16(n)}})
		if err != nil {
			t.Fatalf("read-back of file %d records %d-%d: %v", file, from, from+n-1, err)
		}
		got = append(got, r.Records[0]...)
	}
	return got
}

// initialFile returns the initial contents of the records of file from lo
// to hi - 1.
func initialFile(file, lo, hi int) []uint16 {
	var v []uint16
	for r := lo; r < hi; r++ {
		v = append(v, modbustest.FileRecordAt(file, r))
	}
	return v
}

func TestReadFileRecord_againstDeterministicServer(t *testing.T) {
	many := make([]modbus.FileRecordRange, 35)
	for i := range many {
		many[i] = modbus.FileRecordRange{File: uint16(1 + i%10), Record: uint16(37 * i), Length: 1}
	}
	tests := []struct {
		name   string
		ranges []modbus.FileRecordRange
	}{
		{"one record", []modbus.FileRecordRange{{File: 1, Record: 0, Length: 1}}},
		{"the APP §6.14 example ranges", []modbus.FileRecordRange{{File: 4, Record: 1, Length: 2}, {File: 3, Record: 9, Length: 2}}},
		{"35 sub-requests", many},
		{"121 records, the largest response", []modbus.FileRecordRange{{File: 10, Record: 5000, Length: 121}}},
		{"the last record of a file", []modbus.FileRecordRange{{File: 2, Record: 9999, Length: 1}}},
		{"ranges ending at the last record", []modbus.FileRecordRange{{File: 2, Record: 9990, Length: 10}, {File: 9, Record: 9998, Length: 2}}},
		{"overlapping ranges of one file", []modbus.FileRecordRange{{File: 5, Record: 100, Length: 10}, {File: 5, Record: 105, Length: 10}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := modbustest.NewServer(t, modbustest.Config{Size: modbus.TableSize})
			c := connectTo(t, s.Addr())

			r, err := c.ReadFileRecord(context.Background(), tt.ranges)

			if err != nil {
				t.Fatalf("ReadFileRecord: %v", err)
			}
			if len(r.Records) != len(tt.ranges) {
				t.Fatalf("%d record groups for %d ranges", len(r.Records), len(tt.ranges))
			}
			for i, rg := range tt.ranges {
				if want := initialFile(int(rg.File), int(rg.Record), int(rg.Record)+int(rg.Length)); !slices.Equal(r.Records[i], want) {
					t.Errorf("range %d (%+v): %#04x, want %#04x", i, rg, r.Records[i], want)
				}
			}
			if want := byte(7 * len(tt.ranges)); r.Request.PDU[0] != 0x14 || r.Request.PDU[1] != want {
				t.Errorf("request starts % X, want 14 %02X", r.Request.PDU[:2], want)
			}
			if r.Deviations != nil || s.Requests() != 1 {
				t.Errorf("deviations %v, %d requests; want none and 1", r.Deviations, s.Requests())
			}
		})
	}
}

func TestReadFileRecord_invalidRequestsAreNeverSent(t *testing.T) {
	s := modbustest.NewServer(t, modbustest.Config{Size: modbus.TableSize})
	c := connectTo(t, s.Addr())
	one := func(file, record, length uint16) []modbus.FileRecordRange {
		return []modbus.FileRecordRange{{File: file, Record: record, Length: length}}
	}
	tests := []struct {
		name    string
		ranges  []modbus.FileRecordRange
		wantErr error
	}{
		{"no ranges", nil, modbus.ErrQuantity},
		{"36 ranges", slices.Repeat(one(1, 0, 1), 36), modbus.ErrQuantity},
		{"file number 0", one(0, 0, 1), modbus.ErrFieldValue},
		{"no records", one(1, 0, 0), modbus.ErrQuantity},
		{"record number 0x2710", one(1, 0x2710, 1), modbus.ErrAddressRange},
		{"two records from the last", one(1, 9999, 2), modbus.ErrAddressRange},
		{"122 records: the response would exceed 245 bytes", one(1, 0, 122), modbus.ErrPDUSize},
		{"35 ranges of 3 records", slices.Repeat(one(1, 0, 3), 35), modbus.ErrPDUSize},
	}
	for _, tt := range tests {
		t.Run(tt.name+" is rejected before sending", func(t *testing.T) {
			r, err := c.ReadFileRecord(context.Background(), tt.ranges)

			wantTxError(t, err, false, tt.wantErr)
			if r.Records != nil || r.Request.PDU != nil || !r.SentAt.IsZero() {
				t.Errorf("result = %+v, want nothing sent and no records", r)
			}
		})
	}
	if got := s.Requests(); got != 0 {
		t.Errorf("server received %d requests, want none", got)
	}
}

func TestReadFileRecord_exceptionResponsesFromDeterministicServer(t *testing.T) {
	// The server has files 1-10 with 100 records each.
	tests := []struct {
		name   string
		cfg    modbustest.Config
		ranges []modbus.FileRecordRange
		want   modbus.ExceptionCode
	}{
		{"the last record of file 10", modbustest.Config{Size: 100}, []modbus.FileRecordRange{{File: 10, Record: 99, Length: 1}}, 0},
		{"file 11 is missing", modbustest.Config{Size: 100}, []modbus.FileRecordRange{{File: 11, Record: 0, Length: 1}}, modbus.IllegalDataAddress},
		{"record 100 is missing", modbustest.Config{Size: 100}, []modbus.FileRecordRange{{File: 1, Record: 99, Length: 2}}, modbus.IllegalDataAddress},
		{"a missing record in the second range", modbustest.Config{Size: 100}, []modbus.FileRecordRange{{File: 1, Record: 0, Length: 1}, {File: 2, Record: 100, Length: 1}}, modbus.IllegalDataAddress},
		{"function code not supported", modbustest.Config{Size: 100, Unsupported: []byte{0x14}}, []modbus.FileRecordRange{{File: 1, Record: 0, Length: 1}}, modbus.IllegalFunction},
		{"server failed to read", modbustest.Config{Size: 100, Failing: []byte{0x14}}, []modbus.FileRecordRange{{File: 1, Record: 0, Length: 1}}, modbus.ServerDeviceFailure},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := modbustest.NewServer(t, tt.cfg)
			c := connectTo(t, s.Addr())

			r, err := c.ReadFileRecord(context.Background(), tt.ranges)

			if tt.want == 0 {
				if err != nil || len(r.Records) != 1 {
					t.Fatalf("ReadFileRecord: %v, %v", r.Records, err)
				}
				return
			}
			wantTxError(t, err, true)
			var ee *modbus.ExceptionError
			if !errors.As(err, &ee) || *ee != (modbus.ExceptionError{Function: modbus.ReadFileRecord, Code: tt.want}) || r.Records != nil {
				t.Fatalf("error = %v, records %v; want exception %#02x and no records", err, r.Records, tt.want)
			}
			if st := c.Status(); st.State != StateConnected || !st.Responding {
				t.Errorf("status = %+v, want connected and responding after an exception response", st)
			}
		})
	}
}

func TestReadFileRecord_malformedResponsesYieldNoRecords(t *testing.T) {
	// Two ranges: file 4 records 1-2, file 3 record 9.
	ranges := []modbus.FileRecordRange{{File: 4, Record: 1, Length: 2}, {File: 3, Record: 9, Length: 1}}
	tests := []struct {
		name    string
		resp    []byte
		wantErr error
	}{
		{"response data length one less", []byte{0x14, 0x09, 0x05, 0x06, 0, 1, 0, 2, 0x03, 0x06, 0}, modbus.ErrByteCount},
		{"one sub-response for two ranges", []byte{0x14, 0x06, 0x05, 0x06, 0, 1, 0, 2}, modbus.ErrByteCount},
		{"sub-response lengths swapped", []byte{0x14, 0x0A, 0x03, 0x06, 0, 1, 0x05, 0x06, 0, 2, 0, 3}, modbus.ErrByteCount},
		{"reference type 7", []byte{0x14, 0x0A, 0x05, 0x06, 0, 1, 0, 2, 0x03, 0x07, 0, 3}, modbus.ErrFieldValue},
		{"records truncated", []byte{0x14, 0x0A, 0x05, 0x06, 0, 1, 0, 2, 0x03, 0x06, 0}, modbus.ErrTruncated},
		{"trailing byte", []byte{0x14, 0x0A, 0x05, 0x06, 0, 1, 0, 2, 0x03, 0x06, 0, 3, 0}, modbus.ErrTrailingData},
		{"answered by Read Holding Registers", []byte{0x03, 0x02, 0x00, 0x01}, modbus.ErrFunctionCode},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, p := connected(t, 0)
			done := make(chan struct{})
			var r FileRecordResult
			var err error
			go func() {
				defer close(done)
				r, err = c.ReadFileRecord(context.Background(), ranges)
			}()
			req := p.readADU()
			if want := []byte{0x14, 0x0E, 0x06, 0x00, 0x04, 0x00, 0x01, 0x00, 0x02, 0x06, 0x00, 0x03, 0x00, 0x09, 0x00, 0x01}; !bytes.Equal(req.PDU, want) {
				t.Errorf("request PDU % X, want % X", req.PDU, want)
			}
			p.reply(req, tt.resp)
			select {
			case <-done:
			case <-time.After(testTimeout):
				t.Fatal("ReadFileRecord did not return")
			}

			wantTxError(t, err, true, tt.wantErr)
			var pe *modbus.ProtocolError
			if !errors.As(err, &pe) || r.Records != nil {
				t.Errorf("error %v, records %v; want a *modbus.ProtocolError and no records", err, r.Records)
			}
			if !bytes.Equal(r.Response.PDU, tt.resp) {
				t.Errorf("Result.Response.PDU = % X, want the raw response % X", r.Response.PDU, tt.resp)
			}
			p.expectSilence(50 * time.Millisecond)
			if st := c.Status(); st.State != StateConnected {
				t.Errorf("state = %v, want connected", st.State)
			}
		})
	}
}

func TestReadFileRecord_exception08IsDecoded(t *testing.T) {
	c, p := connected(t, 0)
	done := make(chan error, 1)
	go func() {
		_, err := c.ReadFileRecord(context.Background(), []modbus.FileRecordRange{{File: 1, Record: 0, Length: 1}})
		done <- err
	}()
	p.reply(p.readADU(), []byte{0x94, 0x08})

	err := <-done

	var ee *modbus.ExceptionError
	if !errors.As(err, &ee) || ee.Code != modbus.MemoryParityError || ee.Code.String() != "Memory Parity Error" {
		t.Errorf("error = %v, want exception 08 Memory Parity Error", err)
	}
}

func TestWriteFileRecord_readBackFromDeterministicServer(t *testing.T) {
	sub := func(file, record uint16, n int) modbus.FileRecordData {
		return modbus.FileRecordData{File: file, Record: record, Values: newFileRecords(int(file), record, n)}
	}
	var many []modbus.FileRecordData
	for i := range 27 {
		many = append(many, sub(uint16(1+i%10), uint16(300*i), 1))
	}
	tests := []struct {
		name    string
		records []modbus.FileRecordData
	}{
		{"one record", []modbus.FileRecordData{sub(1, 0, 1)}},
		{"the APP §6.15 example: three records of file 4 from record 7", []modbus.FileRecordData{
			{File: 4, Record: 7, Values: []uint16{0x06AF, 0x04BE, 0x100D}},
		}},
		{"122 records, the largest sub-request", []modbus.FileRecordData{sub(3, 1000, 122)}},
		{"27 sub-requests, the most that fit", many},
		{"the last record of a file", []modbus.FileRecordData{sub(10, 9999, 1)}},
		{"two files in one request", []modbus.FileRecordData{sub(4, 7, 3), sub(3, 9, 2)}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := modbustest.NewServer(t, modbustest.Config{Size: modbus.TableSize})
			c := connectTo(t, s.Addr())

			r, err := c.WriteFileRecord(context.Background(), tt.records)

			wantOutcome(t, writeDone{r, err}, OutcomeConfirmed)
			if want := writeFileRecordPDU(tt.records...); !bytes.Equal(r.Request.PDU, want) || !bytes.Equal(r.Response.PDU, want) {
				t.Errorf("request % X, acknowledgement % X; want both % X", r.Request.PDU, r.Response.PDU, want)
			}
			// Each written range and its neighbours, read back.
			for _, rec := range tt.records {
				lo := max(0, int(rec.Record)-1)
				hi := min(modbus.FileRecords, int(rec.Record)+len(rec.Values)+1)
				want := initialFile(int(rec.File), lo, hi)
				copy(want[int(rec.Record)-lo:], rec.Values)
				if got := readFileBack(t, c, rec.File, lo, hi); !slices.Equal(got, want) {
					t.Errorf("file %d from record %d: %#04x, want %#04x", rec.File, lo, got, want)
				}
			}
			// Files are not the holding registers.
			if got, want := readBack(t, c, false, 0, 10), expectedTable(false, 0, 10, 0, 0); !slices.Equal(got, want) {
				t.Errorf("holding registers changed by a file write: %#04x", got)
			}
		})
	}
}

func TestWriteFileRecord_invalidRequestsAreNeverSent(t *testing.T) {
	s := modbustest.NewServer(t, modbustest.Config{Size: modbus.TableSize})
	c := connectTo(t, s.Addr())
	one := func(file, record uint16, n int) []modbus.FileRecordData {
		return []modbus.FileRecordData{{File: file, Record: record, Values: make([]uint16, n)}}
	}
	tests := []struct {
		name    string
		records []modbus.FileRecordData
		wantErr error
	}{
		{"no sub-requests", nil, modbus.ErrQuantity},
		{"no records", one(1, 0, 0), modbus.ErrQuantity},
		{"file number 0", one(0, 0, 1), modbus.ErrFieldValue},
		{"record number 0x2710", one(1, 0x2710, 1), modbus.ErrAddressRange},
		{"two records from the last", one(1, 9999, 2), modbus.ErrAddressRange},
		{"123 records", one(1, 0, 123), modbus.ErrPDUSize},
		{"28 sub-requests", slices.Repeat(one(1, 0, 1), 28), modbus.ErrPDUSize},
	}
	for _, tt := range tests {
		t.Run(tt.name+" is rejected before sending", func(t *testing.T) {
			r, err := c.WriteFileRecord(context.Background(), tt.records)

			wantTxError(t, err, false, tt.wantErr)
			wantOutcome(t, writeDone{r, err}, OutcomeNotSent)
			if r.Request.PDU != nil || !r.SentAt.IsZero() {
				t.Errorf("result = %+v, want nothing sent", r.Result)
			}
		})
	}
	if got := s.Requests(); got != 0 {
		t.Errorf("server received %d requests, want none", got)
	}
}

func TestWriteFileRecord_rejectedSubRequestWritesNothing(t *testing.T) {
	// As APP Figure 25 requires, the server checks every sub-request before
	// it writes, so exception 02 for the second sub-request leaves the
	// first unwritten.
	s := modbustest.NewServer(t, modbustest.Config{Size: 100})
	c := connectTo(t, s.Addr())

	r, err := c.WriteFileRecord(context.Background(), []modbus.FileRecordData{
		{File: 1, Record: 0, Values: newFileRecords(1, 0, 5)},
		{File: 11, Record: 0, Values: []uint16{1}},
	})

	wantOutcome(t, writeDone{r, err}, OutcomeRejected)
	var ee *modbus.ExceptionError
	if !errors.As(err, &ee) || ee.Code != modbus.IllegalDataAddress {
		t.Errorf("error = %v, want exception 02", err)
	}
	if got, want := readFileBack(t, c, 1, 0, 6), initialFile(1, 0, 6); !slices.Equal(got, want) {
		t.Errorf("file 1 changed by a rejected request: %#04x, want %#04x", got, want)
	}
}

func TestWriteFileRecord_echoMismatchesAreUnknown(t *testing.T) {
	// File 1, record 7, two records; the request is its own acknowledgement.
	ack := fileRecordWrite.ack(7, 2)
	edit := func(i int, v byte) []byte {
		b := slices.Clone(ack)
		b[i] = v
		return b
	}
	tests := []struct {
		name      string
		resp      []byte
		wantErr   error
		wantField string
	}{
		{"request data length", edit(1, 0x0A), modbus.ErrEcho, "request data length"},
		{"reference type", edit(2, 0x07), modbus.ErrEcho, "sub-request 1 reference type"},
		{"file number", edit(4, 0x02), modbus.ErrEcho, "sub-request 1 file number"},
		{"record number", edit(6, 0x08), modbus.ErrEcho, "sub-request 1 record number"},
		{"record length", edit(8, 0x01), modbus.ErrEcho, "sub-request 1 record length"},
		{"second record", edit(12, ack[12]^1), modbus.ErrEcho, "sub-request 1 record data, record 8"},
		{"record data missing", ack[:9], modbus.ErrTruncated, "echo of the request"},
		{"trailing byte", append(slices.Clone(ack), 0), modbus.ErrTrailingData, "echo of the request"},
		{"answered by Write Multiple Registers", []byte{0x10, 0x00, 0x07, 0x00, 0x02}, modbus.ErrFunctionCode, "function code"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, p := connected(t, 0)
			done := goWrite(context.Background(), c, fileRecordWrite, 7, 2)
			p.reply(p.readADU(), tt.resp)

			d := waitWrite(t, done)

			wantOutcome(t, d, OutcomeUnknown)
			wantTxError(t, d.err, true, tt.wantErr)
			var pe *modbus.ProtocolError
			if !errors.As(d.err, &pe) || pe.Field != tt.wantField {
				t.Errorf("error = %v, want a *modbus.ProtocolError for field %q", d.err, tt.wantField)
			}
			p.expectSilence(50 * time.Millisecond)
			if st := c.Status(); st.State != StateConnected {
				t.Errorf("state = %v, want connected", st.State)
			}
		})
	}
}

func TestWriteFileRecord_exception08IsUnknown(t *testing.T) {
	c, p := connected(t, 0)
	done := goWrite(context.Background(), c, fileRecordWrite, 7, 2)
	p.reply(p.readADU(), []byte{0x95, 0x08})

	d := waitWrite(t, done)

	wantOutcome(t, d, OutcomeUnknown)
	var ee *modbus.ExceptionError
	if !errors.As(d.err, &ee) || ee.Code != modbus.MemoryParityError {
		t.Errorf("error = %v, want exception 08", d.err)
	}
}

func TestFileRecords_concurrentReadsAndWrites(t *testing.T) {
	s := modbustest.NewServer(t, modbustest.Config{Size: modbus.TableSize})
	c := connectTo(t, s.Addr())
	done := make(chan error, 16)
	for i := range 16 {
		file, record := uint16(1+i%10), uint16(500*i)
		go func() {
			if i%2 == 0 {
				_, err := c.WriteFileRecord(context.Background(), []modbus.FileRecordData{{File: file, Record: record, Values: newFileRecords(int(file), record, 4)}})
				done <- err
				return
			}
			r, err := c.ReadFileRecord(context.Background(), []modbus.FileRecordRange{{File: file, Record: record, Length: 4}})
			if err == nil && !slices.Equal(r.Records[0], initialFile(int(file), int(record), int(record)+4)) {
				err = fmt.Errorf("file %d record %d: %#04x", file, record, r.Records[0])
			}
			done <- err
		}()
	}
	for range 16 {
		if err := <-done; err != nil {
			t.Error(err)
		}
	}
	for i := 0; i < 16; i += 2 {
		file, record := uint16(1+i%10), uint16(500*i)
		if got := readFileBack(t, c, file, int(record), int(record)+4); !slices.Equal(got, newFileRecords(int(file), record, 4)) {
			t.Errorf("file %d record %d: %#04x after the write", file, record, got)
		}
	}
}
