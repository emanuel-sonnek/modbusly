// Package mbap frames Modbus PDUs for TCP: it encodes and decodes the MBAP
// header and reads one ADU at a time from a byte stream. The normative source
// is the MODBUS Messaging on TCP/IP Implementation Guide V1.0b, cited as
// "TCP §3.1.3"; see docs/compliance.md §8.
//
// TCP delivers a byte stream, not messages: one ADU may arrive in several
// segments and several ADUs may arrive in one (TCP §3.1.2). ReadADU therefore
// reads the fixed 7-byte header with io.ReadFull, validates it, and then reads
// exactly the number of bytes its Length field announces. Because the header
// is validated before anything else is read, one frame never consumes or
// allocates more than MaxADUSize bytes, whatever the peer sends.
//
// The package checks framing only: protocol identifier, Length field and the
// PDU size limit. A framing error means the byte stream can no longer be
// split into frames reliably. Whether the PDU is a valid response is checked
// separately with modbus.ParseResponse; an error there leaves the framing
// intact.
//
// Reads and writes are bounded by the deadlines of the underlying connection,
// which the caller sets; this package adds no timeouts of its own.
package mbap

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"

	"github.com/emanuel-sonnek/modbusly/internal/modbus"
)

// Frame sizes (TCP §3.1.2, §3.1.3, APP §4.1).
const (
	// HeaderSize is the MBAP header: transaction identifier (2 bytes),
	// protocol identifier (2), length (2) and unit identifier (1).
	HeaderSize = 7
	// MaxADUSize is the largest Modbus TCP ADU: 253 + 7 = 260 bytes.
	MaxADUSize = HeaderSize + modbus.MaxPDUSize
)

// The Length field counts the bytes that follow it: the unit identifier and
// the PDU (TCP §3.1.3).
const (
	minLength = 1 + modbus.MinPDUSize // 2
	maxLength = 1 + modbus.MaxPDUSize // 254
)

// protocolIdentifier identifies the Modbus protocol (TCP §3.1.3).
const protocolIdentifier = 0

// Kinds of framing errors, in addition to modbus.ErrTruncated and
// modbus.ErrTrailingData. A *modbus.ProtocolError unwraps to them.
var (
	// ErrProtocolID means the protocol identifier is not 0.
	ErrProtocolID = errors.New("invalid protocol identifier")
	// ErrLength means the Length field is outside 2..254.
	ErrLength = errors.New("invalid MBAP length")
)

// ADU is a Modbus TCP application data unit: MBAP header and PDU (TCP
// §3.1.2). The protocol identifier and the Length field are not stored: they
// are derived from PDU when encoding and validated when decoding, so an ADU
// always encodes to the bytes it was decoded from.
type ADU struct {
	// TransactionID pairs a response with its request; the client sets it
	// and the server copies it (TCP §3.1.3).
	TransactionID uint16
	// UnitID addresses a device behind a gateway; the client sets it and
	// the server copies it (TCP §3.1.3, §4.4.1.2).
	UnitID uint8
	// PDU is the function code and data, not interpreted by this package.
	PDU []byte
}

// Size returns the encoded size of a in bytes.
func (a ADU) Size() int { return HeaderSize + len(a.PDU) }

func (a ADU) validate() error {
	if n := len(a.PDU); n < modbus.MinPDUSize || n > modbus.MaxPDUSize {
		return fmt.Errorf("mbap: %w: %d bytes, want %d..%d (APP §4.1, TCP §3.1.2)",
			modbus.ErrPDUSize, n, modbus.MinPDUSize, modbus.MaxPDUSize)
	}
	return nil
}

// AppendBinary appends the encoded a to b, with protocol identifier 0 and the
// Length field computed from the PDU (TCP §3.1.3; all fields big-endian). It
// returns b unchanged and an error if the PDU is empty or larger than
// modbus.MaxPDUSize.
func (a ADU) AppendBinary(b []byte) ([]byte, error) {
	if err := a.validate(); err != nil {
		return b, err
	}
	b = binary.BigEndian.AppendUint16(b, a.TransactionID)
	b = binary.BigEndian.AppendUint16(b, protocolIdentifier)
	b = binary.BigEndian.AppendUint16(b, uint16(1+len(a.PDU)))
	b = append(b, a.UnitID)
	return append(b, a.PDU...), nil
}

// MarshalBinary encodes a as AppendBinary does.
func (a ADU) MarshalBinary() ([]byte, error) {
	if err := a.validate(); err != nil {
		return nil, err
	}
	return a.AppendBinary(make([]byte, 0, a.Size()))
}

// WriteADU encodes a and writes it to w with a single Write call, so that the
// ADU is handed to TCP in one piece and never combined with another ADU (TCP
// §4.2.1.1 rule 6). Nothing is written if a cannot be encoded.
func WriteADU(w io.Writer, a ADU) error {
	var buf [MaxADUSize]byte
	frame, err := a.AppendBinary(buf[:0])
	if err != nil {
		return err
	}
	n, err := w.Write(frame)
	if err != nil {
		return fmt.Errorf("mbap: write ADU: %w", err)
	}
	if n != len(frame) {
		return fmt.Errorf("mbap: write ADU: %w", io.ErrShortWrite)
	}
	return nil
}

// header is a decoded MBAP header (TCP §3.1.3).
type header struct {
	transactionID uint16
	protocolID    uint16
	length        uint16
	unitID        uint8
}

// parseHeader decodes and validates an MBAP header. The protocol identifier
// is checked first, because only for protocol 0 does the Length field have a
// known meaning (TCP §4.4.1.3: "After the verification of the Protocol
// Identifier that must be 0x0000, the length gives the size").
func parseHeader(b *[HeaderSize]byte) (header, error) {
	h := header{
		transactionID: binary.BigEndian.Uint16(b[0:2]),
		protocolID:    binary.BigEndian.Uint16(b[2:4]),
		length:        binary.BigEndian.Uint16(b[4:6]),
		unitID:        b[6],
	}
	if h.protocolID != protocolIdentifier {
		return header{}, &modbus.ProtocolError{
			Kind:   ErrProtocolID,
			Field:  "MBAP protocol identifier",
			Detail: fmt.Sprintf("0x%04X, want 0x0000", h.protocolID),
			Spec:   "TCP §3.1.3, §4.4.1.3",
		}
	}
	if h.length < minLength || h.length > maxLength {
		return header{}, &modbus.ProtocolError{
			Kind:   ErrLength,
			Field:  "MBAP length",
			Detail: fmt.Sprintf("%d is outside %d..%d (unit identifier and a PDU of %d..%d bytes)", h.length, minLength, maxLength, modbus.MinPDUSize, modbus.MaxPDUSize),
			Spec:   "TCP §3.1.3, APP §4.1",
		}
	}
	return h, nil
}

// pduSize returns the number of PDU bytes that follow a valid header.
func (h header) pduSize() int { return int(h.length) - 1 }

// ParseADU decodes b, which must hold exactly one ADU. Errors are
// *modbus.ProtocolError: an invalid protocol identifier or Length field,
// fewer bytes than the header announces (modbus.ErrTruncated), or bytes after
// the announced end (modbus.ErrTrailingData). The returned PDU shares memory
// with b; its capacity ends at len(b), so appending to it never overwrites b.
func ParseADU(b []byte) (ADU, error) {
	if len(b) < HeaderSize {
		return ADU{}, &modbus.ProtocolError{
			Kind:   modbus.ErrTruncated,
			Field:  "MBAP header",
			Detail: fmt.Sprintf("%d bytes, want %d", len(b), HeaderSize),
			Spec:   "TCP §3.1.3",
		}
	}
	h, err := parseHeader((*[HeaderSize]byte)(b))
	if err != nil {
		return ADU{}, err
	}
	end := HeaderSize + h.pduSize()
	if len(b) < end {
		return ADU{}, &modbus.ProtocolError{
			Kind:   modbus.ErrTruncated,
			Field:  "PDU",
			Detail: fmt.Sprintf("%d bytes, MBAP length announces %d", len(b)-HeaderSize, h.pduSize()),
			Spec:   "TCP §3.1.3",
		}
	}
	if len(b) > end {
		return ADU{}, &modbus.ProtocolError{
			Kind:   modbus.ErrTrailingData,
			Field:  "ADU",
			Detail: fmt.Sprintf("%d bytes after the end announced by MBAP length %d", len(b)-end, h.length),
			Spec:   "TCP §3.1.3",
		}
	}
	return ADU{TransactionID: h.transactionID, UnitID: h.unitID, PDU: b[HeaderSize:end:end]}, nil
}

// ReadADU reads exactly one ADU from r and nothing beyond it, so the next
// call reads the next ADU even if both arrived in the same TCP segment.
//
// Results:
//   - io.EOF, unwrapped, if r ends before the first byte of a frame: the
//     peer closed the stream between frames.
//   - An error wrapping io.ErrUnexpectedEOF if r ends inside a frame.
//   - A *modbus.ProtocolError (ErrProtocolID or ErrLength) if the header is
//     invalid. Only the 7 header bytes have been consumed, and the
//     rest of the stream cannot be split into frames reliably.
//   - Any other read error, such as a deadline, wrapped.
//
// The PDU is read into a newly allocated slice of exactly the announced size,
// at most modbus.MaxPDUSize bytes.
func ReadADU(r io.Reader) (ADU, error) {
	var hb [HeaderSize]byte
	if _, err := io.ReadFull(r, hb[:]); err != nil {
		if err == io.EOF {
			return ADU{}, io.EOF
		}
		return ADU{}, fmt.Errorf("mbap: read MBAP header: %w", err)
	}
	h, err := parseHeader(&hb)
	if err != nil {
		return ADU{}, err
	}
	pdu := make([]byte, h.pduSize())
	if _, err := io.ReadFull(r, pdu); err != nil {
		if err == io.EOF {
			// The header was complete, so the frame is cut short.
			err = io.ErrUnexpectedEOF
		}
		return ADU{}, fmt.Errorf("mbap: read PDU: %w", err)
	}
	return ADU{TransactionID: h.transactionID, UnitID: h.unitID, PDU: pdu}, nil
}
