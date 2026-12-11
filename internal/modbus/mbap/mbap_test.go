package mbap

import (
	"bytes"
	"errors"
	"io"
	"net"
	"os"
	"slices"
	"testing"
	"testing/iotest"
	"time"

	"github.com/emanuel-sonnek/modbusly/internal/modbus"
)

// Specification vectors.
var (
	// TCP §4.4.1.2: request ADU reading register #5 (address 4) of a server
	// connected directly, transaction identifier 0x1501, unit identifier 0xFF.
	specRequest    = []byte{0x15, 0x01, 0x00, 0x00, 0x00, 0x06, 0xFF, 0x03, 0x00, 0x04, 0x00, 0x01}
	specRequestADU = ADU{TransactionID: 0x1501, UnitID: 0xFF, PDU: []byte{0x03, 0x00, 0x04, 0x00, 0x01}}

	// The normal response PDU of APP §6.3 framed as a server answers the
	// request above: identifiers copied, length 1 + 8 (TCP §3.1.3).
	specResponse = []byte{0x15, 0x01, 0x00, 0x00, 0x00, 0x09, 0xFF, 0x03, 0x06, 0x02, 0x2B, 0x00, 0x00, 0x00, 0x64}

	// The exception response PDU of APP §7 framed the same way.
	specException = []byte{0x15, 0x01, 0x00, 0x00, 0x00, 0x03, 0xFF, 0x81, 0x02}
)

// frame returns an ADU with protocol identifier 0, the given Length field and
// pduSize PDU bytes, regardless of whether Length matches pduSize.
func frame(length uint16, pduSize int) []byte {
	b := []byte{0x00, 0x01, 0x00, 0x00, byte(length >> 8), byte(length), 0xFF}
	for i := range pduSize {
		b = append(b, byte(0x03+i))
	}
	return b
}

// validFrame returns a well-formed ADU with a PDU of pduSize bytes.
func validFrame(pduSize int) []byte { return frame(uint16(1+pduSize), pduSize) }

func wantProtocolError(t *testing.T, err, kind error) {
	t.Helper()
	var pe *modbus.ProtocolError
	if !errors.As(err, &pe) {
		t.Fatalf("error = %v (%T), want *modbus.ProtocolError", err, err)
	}
	if !errors.Is(err, kind) {
		t.Fatalf("error = %v, want kind %v", err, kind)
	}
}

func TestADU_MarshalBinary(t *testing.T) {
	t.Run("request of TCP §4.4.1.2 encodes byte for byte", func(t *testing.T) {
		got, err := specRequestADU.MarshalBinary()
		if err != nil || !bytes.Equal(got, specRequest) {
			t.Errorf("MarshalBinary() = % X, %v, want % X, nil", got, err, specRequest)
		}
	})
	t.Run("identifier boundaries are encoded big-endian", func(t *testing.T) {
		for _, a := range []ADU{
			{TransactionID: 0x0000, UnitID: 0x00, PDU: []byte{0x07}},
			{TransactionID: 0xFFFF, UnitID: 0xFF, PDU: []byte{0x07}},
			{TransactionID: 0x00FF, UnitID: 0x01, PDU: []byte{0x07}},
		} {
			want := []byte{byte(a.TransactionID >> 8), byte(a.TransactionID), 0, 0, 0, 2, a.UnitID, 0x07}
			got, err := a.MarshalBinary()
			if err != nil || !bytes.Equal(got, want) {
				t.Errorf("MarshalBinary(%+v) = % X, %v, want % X", a, got, err, want)
			}
		}
	})

	tests := []struct {
		name     string
		pduSize  int
		wantSize int // 0: cannot be built
	}{
		{name: "empty PDU cannot be built", pduSize: 0},
		{name: "PDU of 1 byte gives length 2 and a 8-byte ADU", pduSize: 1, wantSize: 8},
		{name: "PDU of 253 bytes gives length 254 and a 260-byte ADU", pduSize: 253, wantSize: 260},
		{name: "PDU of 254 bytes cannot be built", pduSize: 254},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := ADU{TransactionID: 1, UnitID: 0xFF, PDU: make([]byte, tt.pduSize)}

			got, err := a.MarshalBinary()

			if tt.wantSize == 0 {
				if !errors.Is(err, modbus.ErrPDUSize) || got != nil {
					t.Fatalf("MarshalBinary() = % X, %v, want nil, %v", got, err, modbus.ErrPDUSize)
				}
				return
			}
			if err != nil || len(got) != tt.wantSize {
				t.Fatalf("MarshalBinary() = %d bytes, %v, want %d bytes", len(got), err, tt.wantSize)
			}
			if length := int(got[4])<<8 | int(got[5]); length != tt.pduSize+1 {
				t.Errorf("Length field = %d, want %d", length, tt.pduSize+1)
			}
		})
	}
}

func TestADU_AppendBinary_leavesBufferUnchangedOnError(t *testing.T) {
	prefix := []byte{0xAA}
	got, err := ADU{PDU: make([]byte, modbus.MaxPDUSize+1)}.AppendBinary(prefix)
	if !errors.Is(err, modbus.ErrPDUSize) || !bytes.Equal(got, prefix) {
		t.Errorf("AppendBinary() = % X, %v, want % X, %v", got, err, prefix, modbus.ErrPDUSize)
	}
}

func TestParseADU_specificationExamples(t *testing.T) {
	tests := []struct {
		name string
		adu  []byte
		want ADU
	}{
		{name: "request of TCP §4.4.1.2", adu: specRequest, want: specRequestADU},
		{name: "normal response of APP §6.3", adu: specResponse,
			want: ADU{TransactionID: 0x1501, UnitID: 0xFF, PDU: []byte{0x03, 0x06, 0x02, 0x2B, 0x00, 0x00, 0x00, 0x64}}},
		{name: "exception response of APP §7", adu: specException,
			want: ADU{TransactionID: 0x1501, UnitID: 0xFF, PDU: []byte{0x81, 0x02}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseADU(tt.adu)
			if err != nil {
				t.Fatalf("ParseADU() error = %v", err)
			}
			if got.TransactionID != tt.want.TransactionID || got.UnitID != tt.want.UnitID || !bytes.Equal(got.PDU, tt.want.PDU) {
				t.Errorf("ParseADU() = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestParseADU_header(t *testing.T) {
	tests := []struct {
		name    string
		adu     []byte
		wantErr error // nil: accepted
	}{
		{name: "length 0 is rejected", adu: frame(0, 0), wantErr: ErrLength},
		{name: "length 1 (unit identifier without PDU) is rejected", adu: frame(1, 0), wantErr: ErrLength},
		{name: "length 2 (function code only) is accepted", adu: validFrame(1)},
		{name: "length 254 (PDU of 253 bytes, ADU of 260) is accepted", adu: validFrame(253)},
		{name: "length 255 is rejected", adu: frame(255, 254), wantErr: ErrLength},
		{name: "length 0xFFFF is rejected", adu: frame(0xFFFF, 0), wantErr: ErrLength},
		{name: "protocol identifier 1 is rejected", adu: []byte{0, 1, 0x00, 0x01, 0, 2, 0xFF, 0x03}, wantErr: ErrProtocolID},
		{name: "protocol identifier 0xFFFF is rejected", adu: []byte{0, 1, 0xFF, 0xFF, 0, 2, 0xFF, 0x03}, wantErr: ErrProtocolID},
		{name: "protocol identifier is checked before a length above 254", adu: []byte{0, 1, 0x00, 0x01, 0xFF, 0xFF, 0xFF}, wantErr: ErrProtocolID},
		{name: "protocol identifier is checked before a length below 2", adu: []byte{0, 1, 0x00, 0x01, 0x00, 0x00, 0xFF}, wantErr: ErrProtocolID},
		{name: "unit identifier 0 is accepted", adu: []byte{0, 1, 0, 0, 0, 2, 0x00, 0x03}},
		{name: "PDU content is not interpreted", adu: []byte{0, 1, 0, 0, 0, 2, 0xFF, 0x00}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := ParseADU(tt.adu)
			if tt.wantErr == nil {
				if err != nil {
					t.Fatalf("ParseADU(% X) error = %v, want nil", tt.adu, err)
				}
				return
			}
			wantProtocolError(t, err, tt.wantErr)
		})
	}
}

func TestParseADU_everyTruncationIsRejected(t *testing.T) {
	for _, full := range [][]byte{specRequest, specException, validFrame(253)} {
		for n := range len(full) {
			_, err := ParseADU(full[:n])
			wantProtocolError(t, err, modbus.ErrTruncated)
		}
	}
}

func TestParseADU_trailingDataIsRejected(t *testing.T) {
	tests := []struct {
		name string
		adu  []byte
	}{
		{name: "one extra byte", adu: append(slices.Clone(specRequest), 0x00)},
		{name: "a second complete ADU", adu: append(slices.Clone(specRequest), specRequest...)},
		{name: "PDU longer than announced at the 260-byte boundary", adu: append(validFrame(253), 0x00)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := ParseADU(tt.adu)
			wantProtocolError(t, err, modbus.ErrTrailingData)
		})
	}
}

func TestParseADU_pduCannotOverwriteInput(t *testing.T) {
	buf := append(slices.Clone(specRequest), 0xEE)
	a, err := ParseADU(buf[:len(specRequest)])
	if err != nil {
		t.Fatalf("ParseADU() error = %v", err)
	}

	_ = append(a.PDU, 0xFF)

	if buf[len(specRequest)] != 0xEE {
		t.Errorf("appending to PDU overwrote the byte after the ADU")
	}
}

// segmentReader returns its segments one per Read call, as TCP may deliver
// them, and io.EOF after the last one.
type segmentReader struct{ segments [][]byte }

func (r *segmentReader) Read(p []byte) (int, error) {
	for len(r.segments) > 0 && len(r.segments[0]) == 0 {
		r.segments = r.segments[1:]
	}
	if len(r.segments) == 0 {
		return 0, io.EOF
	}
	n := copy(p, r.segments[0])
	r.segments[0] = r.segments[0][n:]
	return n, nil
}

func readOne(t *testing.T, r io.Reader, want []byte) {
	t.Helper()
	got, err := ReadADU(r)
	if err != nil {
		t.Fatalf("ReadADU() error = %v", err)
	}
	enc, err := got.MarshalBinary()
	if err != nil || !bytes.Equal(enc, want) {
		t.Fatalf("ReadADU() = % X, want % X", enc, want)
	}
}

func TestReadADU_fragmentation(t *testing.T) {
	t.Run("ADU split into two segments at every position", func(t *testing.T) {
		for _, full := range [][]byte{specRequest, specResponse, validFrame(253)} {
			for i := 1; i < len(full); i++ {
				r := &segmentReader{segments: [][]byte{slices.Clone(full[:i]), slices.Clone(full[i:])}}
				readOne(t, r, full)
				if _, err := ReadADU(r); err != io.EOF {
					t.Fatalf("split at %d: ReadADU() after the frame error = %v, want io.EOF", i, err)
				}
			}
		}
	})
	t.Run("ADU delivered byte by byte", func(t *testing.T) {
		readOne(t, iotest.OneByteReader(bytes.NewReader(validFrame(253))), validFrame(253))
	})
	t.Run("ADU delivered in halves of each read", func(t *testing.T) {
		readOne(t, iotest.HalfReader(bytes.NewReader(specResponse)), specResponse)
	})
	t.Run("ADU whose last read also returns io.EOF", func(t *testing.T) {
		r := iotest.DataErrReader(bytes.NewReader(specResponse))
		readOne(t, r, specResponse)
		if _, err := ReadADU(r); err != io.EOF {
			t.Fatalf("ReadADU() after the frame error = %v, want io.EOF", err)
		}
	})
	t.Run("several ADUs in one segment are read one at a time", func(t *testing.T) {
		frames := [][]byte{specRequest, specException, validFrame(1), validFrame(253), specResponse}
		r := &segmentReader{segments: [][]byte{slices.Concat(frames...)}}
		for _, f := range frames {
			readOne(t, r, f)
		}
		if _, err := ReadADU(r); err != io.EOF {
			t.Fatalf("ReadADU() after the last frame error = %v, want io.EOF", err)
		}
	})
	t.Run("ADUs straddling segment boundaries are read one at a time", func(t *testing.T) {
		stream := slices.Concat(specRequest, specResponse, specException)
		r := &segmentReader{segments: [][]byte{stream[:3], stream[3:17], stream[17:30], stream[30:]}}
		readOne(t, r, specRequest)
		readOne(t, r, specResponse)
		readOne(t, r, specException)
	})
}

func TestReadADU_streamEnds(t *testing.T) {
	t.Run("empty stream is a clean end", func(t *testing.T) {
		if _, err := ReadADU(bytes.NewReader(nil)); err != io.EOF {
			t.Fatalf("ReadADU() error = %v, want io.EOF", err)
		}
	})
	t.Run("stream ending inside a frame is unexpected at every position", func(t *testing.T) {
		for _, full := range [][]byte{specRequest, validFrame(253)} {
			for n := 1; n < len(full); n++ {
				_, err := ReadADU(bytes.NewReader(full[:n]))
				if !errors.Is(err, io.ErrUnexpectedEOF) {
					t.Fatalf("ReadADU(%d of %d bytes) error = %v, want io.ErrUnexpectedEOF", n, len(full), err)
				}
			}
		}
	})
}

func TestReadADU_invalidHeader(t *testing.T) {
	tests := []struct {
		name    string
		header  []byte
		wantErr error
	}{
		{name: "length 0", header: frame(0, 0), wantErr: ErrLength},
		{name: "length 1", header: frame(1, 0), wantErr: ErrLength},
		{name: "length 255", header: frame(255, 0), wantErr: ErrLength},
		{name: "length 0xFFFF", header: frame(0xFFFF, 0), wantErr: ErrLength},
		{name: "protocol identifier 1", header: []byte{0, 1, 0, 1, 0, 6, 0xFF}, wantErr: ErrProtocolID},
	}
	for _, tt := range tests {
		t.Run(tt.name+" is rejected after reading only the header", func(t *testing.T) {
			// 64 KiB follow the header, as a hostile server could send.
			r := bytes.NewReader(append(slices.Clone(tt.header), make([]byte, 1<<16)...))

			_, err := ReadADU(r)

			wantProtocolError(t, err, tt.wantErr)
			if consumed := r.Size() - int64(r.Len()); consumed != HeaderSize {
				t.Errorf("consumed %d bytes, want %d", consumed, HeaderSize)
			}
		})
	}
}

// recordingReader records the largest buffer it was asked to fill and the
// number of bytes it delivered.
type recordingReader struct {
	r        io.Reader
	maxAsked int
	consumed int
}

func (r *recordingReader) Read(p []byte) (int, error) {
	r.maxAsked = max(r.maxAsked, len(p))
	n, err := r.r.Read(p)
	r.consumed += n
	return n, err
}

func TestReadADU_boundedMemory(t *testing.T) {
	t.Run("reads never request more than one PDU and never pass the frame end", func(t *testing.T) {
		stream := slices.Concat(validFrame(253), validFrame(253))
		r := &recordingReader{r: bytes.NewReader(stream)}

		readOne(t, r, validFrame(253))

		if r.maxAsked > modbus.MaxPDUSize {
			t.Errorf("largest read request = %d bytes, want at most %d", r.maxAsked, modbus.MaxPDUSize)
		}
		if r.consumed != MaxADUSize {
			t.Errorf("consumed %d bytes, want %d", r.consumed, MaxADUSize)
		}
	})
	t.Run("PDU buffer has exactly the announced size", func(t *testing.T) {
		for _, n := range []int{1, 2, 100, 253} {
			a, err := ReadADU(bytes.NewReader(validFrame(n)))
			if err != nil {
				t.Fatalf("ReadADU() error = %v", err)
			}
			if cap(a.PDU) != n {
				t.Errorf("PDU of %d bytes has capacity %d", n, cap(a.PDU))
			}
		}
	})
	t.Run("a maximum frame costs at most two allocations", func(t *testing.T) {
		full := validFrame(253)
		r := bytes.NewReader(full)
		allocs := testing.AllocsPerRun(100, func() {
			r.Reset(full)
			if _, err := ReadADU(r); err != nil {
				t.Fatal(err)
			}
		})
		if allocs > 2 {
			t.Errorf("ReadADU allocates %v times per frame, want at most 2", allocs)
		}
	})
}

// errAfterReader returns data, then err on the next Read.
type errAfterReader struct {
	data []byte
	err  error
}

func (r *errAfterReader) Read(p []byte) (int, error) {
	if len(r.data) == 0 {
		return 0, r.err
	}
	n := copy(p, r.data)
	r.data = r.data[n:]
	return n, nil
}

func TestReadADU_readErrors(t *testing.T) {
	errReset := errors.New("connection reset")
	tests := []struct {
		name string
		r    io.Reader
		want error
	}{
		{name: "timeout inside the header is returned", r: iotest.TimeoutReader(iotest.OneByteReader(bytes.NewReader(specRequest))), want: iotest.ErrTimeout},
		{name: "error inside the header is returned", r: &errAfterReader{data: specRequest[:4], err: errReset}, want: errReset},
		{name: "error inside the PDU is returned", r: &errAfterReader{data: specRequest[:9], err: errReset}, want: errReset},
		{name: "error right after the header is returned", r: &errAfterReader{data: specRequest[:HeaderSize], err: errReset}, want: errReset},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := ReadADU(tt.r)
			if !errors.Is(err, tt.want) {
				t.Fatalf("ReadADU() error = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestReadADU_connectionDeadline(t *testing.T) {
	client, server := net.Pipe()
	t.Cleanup(func() {
		_ = client.Close()
		_ = server.Close()
	})
	// A deadline in the past fails the read at once, as an expired response
	// timeout does, without waiting on the clock.
	if err := client.SetReadDeadline(time.Now()); err != nil {
		t.Fatal(err)
	}

	_, err := ReadADU(client)

	if !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("ReadADU() error = %v, want os.ErrDeadlineExceeded", err)
	}
}

// recordingWriter records each Write call; it accepts at most limit bytes
// per call when limit is positive.
type recordingWriter struct {
	writes [][]byte
	limit  int
	err    error
}

func (w *recordingWriter) Write(p []byte) (int, error) {
	if w.err != nil {
		return 0, w.err
	}
	n := len(p)
	if w.limit > 0 {
		n = min(n, w.limit)
	}
	w.writes = append(w.writes, slices.Clone(p[:n]))
	return n, nil
}

func TestWriteADU(t *testing.T) {
	t.Run("ADU is written with one Write call", func(t *testing.T) {
		w := &recordingWriter{}
		if err := WriteADU(w, specRequestADU); err != nil {
			t.Fatalf("WriteADU() error = %v", err)
		}
		if len(w.writes) != 1 || !bytes.Equal(w.writes[0], specRequest) {
			t.Errorf("writes = % X, want one write of % X", w.writes, specRequest)
		}
	})
	t.Run("ADU of 260 bytes is written with one Write call", func(t *testing.T) {
		w := &recordingWriter{}
		if err := WriteADU(w, ADU{PDU: make([]byte, modbus.MaxPDUSize)}); err != nil {
			t.Fatalf("WriteADU() error = %v", err)
		}
		if len(w.writes) != 1 || len(w.writes[0]) != MaxADUSize {
			t.Errorf("got %d writes, want one of %d bytes", len(w.writes), MaxADUSize)
		}
	})
	t.Run("invalid ADU writes nothing", func(t *testing.T) {
		w := &recordingWriter{}
		err := WriteADU(w, ADU{PDU: make([]byte, modbus.MaxPDUSize+1)})
		if !errors.Is(err, modbus.ErrPDUSize) || len(w.writes) != 0 {
			t.Errorf("WriteADU() = %v with %d writes, want %v and none", err, len(w.writes), modbus.ErrPDUSize)
		}
	})
	t.Run("short write without an error is reported", func(t *testing.T) {
		err := WriteADU(&recordingWriter{limit: 5}, specRequestADU)
		if !errors.Is(err, io.ErrShortWrite) {
			t.Errorf("WriteADU() error = %v, want io.ErrShortWrite", err)
		}
	})
	t.Run("writer error is returned", func(t *testing.T) {
		errClosed := errors.New("closed")
		err := WriteADU(&recordingWriter{err: errClosed}, specRequestADU)
		if !errors.Is(err, errClosed) {
			t.Errorf("WriteADU() error = %v, want %v", err, errClosed)
		}
	})
}
