package modbus

import "errors"

// Kinds of protocol errors. A ProtocolError unwraps to one of these (or to a
// kind defined by package mbap), so callers classify errors with errors.Is.
var (
	// ErrTruncated means a frame ends before a field it must contain.
	ErrTruncated = errors.New("frame truncated")
	// ErrTrailingData means a frame continues after its announced end.
	ErrTrailingData = errors.New("unexpected trailing data")
	// ErrPDUSize means a PDU is empty, longer than MaxPDUSize, or not of the
	// size its function code requires.
	ErrPDUSize = errors.New("invalid PDU size")
	// ErrFunctionCode means a function code is not allowed where it appears.
	ErrFunctionCode = errors.New("invalid function code")
	// ErrByteCount means the byte count field of a response does not match
	// the quantity requested.
	ErrByteCount = errors.New("byte count mismatch")
	// ErrEcho means a field of a response differs from the request it
	// must repeat: a field of a write acknowledgement, the MEI type of an
	// Encapsulated Interface Transport response, or the Read Device ID
	// code or individually requested object ID of a Read Device
	// Identification response.
	ErrEcho = errors.New("response does not echo the request")
	// ErrFieldValue means a field holds a value its function code does not
	// allow there: in a response, a reference type other than 6, a FIFO
	// count above 31, an undefined conformity level or More Follows value,
	// or a next object ID that would repeat a device identification
	// stream; in a request, file number 0 or a Read Device ID code other
	// than 01–04. A request error of this kind is a plain error, as for
	// ErrPDUSize.
	ErrFieldValue = errors.New("field value not allowed")
)

// ProtocolError reports a received frame that violates the specification so
// that it cannot be decoded (GLOSSARY.md, "Protocol error"). Every field is
// meant for the traffic log and the user: which part of the frame is wrong,
// how, and which rule it breaks.
type ProtocolError struct {
	// Kind classifies the violation; it is one of the Err variables of this
	// package or of package mbap.
	Kind error
	// Field names the offending part of the frame, for example "MBAP length".
	Field string
	// Detail states what is wrong, for example "255 is outside 2..254".
	Detail string
	// Spec cites the rule, for example "TCP §3.1.3".
	Spec string
}

func (e *ProtocolError) Error() string {
	return "modbus protocol error: " + e.Field + ": " + e.Detail + " (" + e.Spec + ")"
}

// Unwrap returns e.Kind, so that errors.Is(err, ErrPDUSize) and similar
// checks work on wrapped protocol errors.
func (e *ProtocolError) Unwrap() error { return e.Kind }

// ProtocolDeviation reports a received frame that differs from the
// specification in a way that still allows decoding (GLOSSARY.md, "Protocol
// deviation"), such as a unit identifier that was not copied. The response
// is accepted; the deviation is shown to the user. Fields have the meaning
// they have in ProtocolError.
type ProtocolDeviation struct {
	Field  string
	Detail string
	Spec   string
}

func (d ProtocolDeviation) String() string {
	return d.Field + ": " + d.Detail + " (" + d.Spec + ")"
}
