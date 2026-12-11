package mbap

import (
	"bytes"
	"errors"
	"io"
	"slices"
	"testing"

	"github.com/emanuel-sonnek/modbusly/internal/modbus"
)

// FuzzParseADU checks that ParseADU never panics, reports every rejection as
// a *modbus.ProtocolError, and that every accepted ADU is at most 260 bytes
// and encodes back to exactly its input.
func FuzzParseADU(f *testing.F) {
	for _, seed := range [][]byte{
		specRequest, specResponse, specException,
		{}, specRequest[:HeaderSize], frame(0, 0), frame(1, 0), frame(255, 254), frame(0xFFFF, 0),
		validFrame(253), append(validFrame(1), 0x00),
		{0, 1, 0, 1, 0, 2, 0xFF, 0x03},
	} {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, b []byte) {
		a, err := ParseADU(b)
		if err != nil {
			var pe *modbus.ProtocolError
			if !errors.As(err, &pe) || pe.Kind == nil {
				t.Fatalf("ParseADU(% X) error = %v (%T), want *modbus.ProtocolError with a kind", b, err, err)
			}
			return
		}
		if len(b) > MaxADUSize {
			t.Fatalf("ParseADU accepted %d bytes", len(b))
		}
		enc, err := a.MarshalBinary()
		if err != nil || !bytes.Equal(enc, b) {
			t.Fatalf("round trip: MarshalBinary() = % X, %v, want % X", enc, err, b)
		}
	})
}

// chunkReader delivers at most size bytes per Read, like a TCP stream cut
// into segments.
type chunkReader struct {
	data []byte
	size int
}

func (r *chunkReader) Read(p []byte) (int, error) {
	if len(r.data) == 0 {
		return 0, io.EOF
	}
	n := copy(p[:min(len(p), r.size)], r.data)
	r.data = r.data[n:]
	return n, nil
}

// FuzzReadADU reads arbitrary streams in arbitrary segment sizes and compares
// ReadADU with ParseADU: every ADU read must be exactly the next bytes of the
// stream, a framing error must consume only the header, and ReadADU must fail
// wherever ParseADU cannot find a complete frame.
func FuzzReadADU(f *testing.F) {
	f.Add(slices.Concat(specRequest, specResponse, specException), uint8(1))
	f.Add(slices.Concat(validFrame(253), validFrame(1)), uint8(7))
	f.Add(slices.Concat(specRequest, frame(0xFFFF, 0)), uint8(255))
	f.Add(specRequest[:9], uint8(3))
	f.Add([]byte{0, 1, 0, 1, 0, 2, 0xFF, 0x03}, uint8(0))

	f.Fuzz(func(t *testing.T, stream []byte, chunk uint8) {
		r := &recordingReader{r: &chunkReader{data: stream, size: int(chunk) + 1}}
		for {
			start := r.consumed
			a, err := ReadADU(r)
			rest := stream[start:]
			if r.maxAsked > modbus.MaxPDUSize {
				t.Fatalf("read request of %d bytes", r.maxAsked)
			}
			if err == io.EOF {
				if len(rest) != 0 {
					t.Fatalf("io.EOF with %d bytes left", len(rest))
				}
				return
			}
			if err != nil {
				var pe *modbus.ProtocolError
				if errors.As(err, &pe) && r.consumed-start != HeaderSize {
					t.Fatalf("framing error after consuming %d bytes, want %d", r.consumed-start, HeaderSize)
				}
				if !errors.As(err, &pe) && !errors.Is(err, io.ErrUnexpectedEOF) {
					t.Fatalf("ReadADU() error = %v, want a protocol error or io.ErrUnexpectedEOF", err)
				}
				// ParseADU must reject the remainder too: no prefix of it is
				// a complete, valid frame.
				for n := HeaderSize; n <= min(len(rest), MaxADUSize); n++ {
					if _, perr := ParseADU(rest[:n]); perr == nil {
						t.Fatalf("ReadADU() error = %v, but ParseADU accepts the first %d bytes", err, n)
					}
				}
				return
			}
			n := r.consumed - start
			if n > MaxADUSize {
				t.Fatalf("one ADU consumed %d bytes", n)
			}
			want, perr := ParseADU(rest[:n])
			if perr != nil {
				t.Fatalf("ReadADU() read % X, which ParseADU rejects: %v", rest[:n], perr)
			}
			if a.TransactionID != want.TransactionID || a.UnitID != want.UnitID || !bytes.Equal(a.PDU, want.PDU) {
				t.Fatalf("ReadADU() = %+v, ParseADU() = %+v", a, want)
			}
		}
	})
}
