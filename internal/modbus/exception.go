package modbus

import "fmt"

// ExceptionCode is the byte of an exception response that states why the
// server did not perform the request (APP §7).
type ExceptionCode uint8

// Exception codes defined by APP §7. Codes 0x07, 0x09 and every code above
// 0x0B are not defined; servers may still send them.
const (
	IllegalFunction                    ExceptionCode = 0x01
	IllegalDataAddress                 ExceptionCode = 0x02
	IllegalDataValue                   ExceptionCode = 0x03
	ServerDeviceFailure                ExceptionCode = 0x04
	Acknowledge                        ExceptionCode = 0x05
	ServerDeviceBusy                   ExceptionCode = 0x06
	MemoryParityError                  ExceptionCode = 0x08
	GatewayPathUnavailable             ExceptionCode = 0x0A
	GatewayTargetDeviceFailedToRespond ExceptionCode = 0x0B
)

// exceptionNames holds the APP §7 names of the defined exception codes.
var exceptionNames = map[ExceptionCode]string{
	IllegalFunction:                    "Illegal Function",
	IllegalDataAddress:                 "Illegal Data Address",
	IllegalDataValue:                   "Illegal Data Value",
	ServerDeviceFailure:                "Server Device Failure",
	Acknowledge:                        "Acknowledge",
	ServerDeviceBusy:                   "Server Device Busy",
	MemoryParityError:                  "Memory Parity Error",
	GatewayPathUnavailable:             "Gateway Path Unavailable",
	GatewayTargetDeviceFailedToRespond: "Gateway Target Device Failed to Respond",
}

// Defined reports whether APP §7 defines c.
func (c ExceptionCode) Defined() bool {
	_, ok := exceptionNames[c]
	return ok
}

// String returns the APP §7 name of c, or "unknown exception code" for a
// code that APP §7 does not define.
func (c ExceptionCode) String() string {
	if name, ok := exceptionNames[c]; ok {
		return name
	}
	return "unknown exception code"
}

// ExceptionError reports an exception response: the server received the
// request but did not perform it (APP §7). It is a valid response, not a
// protocol error, and it carries no data.
type ExceptionError struct {
	// Function is the function code of the request.
	Function FunctionCode
	Code     ExceptionCode
}

func (e *ExceptionError) Error() string {
	return fmt.Sprintf("modbus exception 0x%02X (%v) for function code 0x%02X", byte(e.Code), e.Code, byte(e.Function))
}

// checkResponseFunction verifies that resp answers a request with function
// code req. A normal response repeats req; an exception response carries
// req plus 0x80 and exactly one exception code (APP §7) and is returned as
// an *ExceptionError. Any other function code is a *ProtocolError (TCP
// §4.4.1.3).
func checkResponseFunction(req FunctionCode, resp PDU) error {
	switch resp.Function {
	case req:
		return nil
	case req | exceptionFlag:
		if len(resp.Data) != exceptionPDUSize-1 {
			return &ProtocolError{
				Kind:   ErrPDUSize,
				Field:  "exception response PDU",
				Detail: fmt.Sprintf("%d bytes, want %d", resp.Size(), exceptionPDUSize),
				Spec:   "APP §4.1, §7",
			}
		}
		return &ExceptionError{Function: req, Code: ExceptionCode(resp.Data[0])}
	}
	return &ProtocolError{
		Kind:   ErrFunctionCode,
		Field:  "function code",
		Detail: fmt.Sprintf("0x%02X does not answer request 0x%02X (want 0x%02X or 0x%02X)", byte(resp.Function), byte(req), byte(req), byte(req|exceptionFlag)),
		Spec:   "TCP §4.4.1.3, APP §7",
	}
}
