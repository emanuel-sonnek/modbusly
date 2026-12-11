package client

import (
	"context"
	"errors"
	"fmt"

	"github.com/emanuel-sonnek/modbusly/internal/modbus"
)

// WriteOutcome is what is known about a write attempt (GLOSSARY.md, "Write
// outcome"; docs/compliance.md §7). A write changes a physical process, and
// a Modbus TCP client cannot always tell whether it took effect, so the
// outcome is one of five classes rather than success or failure.
//
// The zero value is OutcomeUnknown, the one outcome that never claims more
// than is known.
type WriteOutcome int

const (
	// OutcomeUnknown: the request was handed to TCP, completely or in
	// part, but no valid response says whether the server applied it. The
	// causes are a response timeout, a connection lost or closed after
	// sending, a context that ended after sending, a response that is a
	// protocol error (including one that does not echo the request), and
	// exception codes raised during or after execution (0x04, 0x08, 0x0B)
	// or not defined by APP §7. Only a read-back can tell what the server
	// now holds; the write must not be repeated blindly.
	OutcomeUnknown WriteOutcome = iota
	// OutcomeNotSent: nothing was handed to TCP, because the request was
	// invalid, the client was not connected, the connection ended or the
	// context ended while the request waited. The server cannot have acted
	// on it.
	OutcomeNotSent
	// OutcomeConfirmed: the server sent the normal response, and it
	// repeats the request as the specification requires. For a raw
	// request, whose response Modbusly does not interpret, it means only
	// that a normal response arrived.
	OutcomeConfirmed
	// OutcomeRejected: the server answered with an exception code that it
	// raises before executing a request (0x01, 0x02, 0x03, APP §4.5,
	// Figure 9), could not accept the request (0x06, TCP §4.4.2.5), or as
	// a gateway could not reach the target device (0x0A). Nothing was
	// written.
	OutcomeRejected
	// OutcomeAccepted: the server answered Acknowledge (0x05): it accepted
	// the request, but completion is not confirmed.
	OutcomeAccepted
)

func (o WriteOutcome) String() string {
	switch o {
	case OutcomeUnknown:
		return "unknown"
	case OutcomeNotSent:
		return "not sent"
	case OutcomeConfirmed:
		return "confirmed"
	case OutcomeRejected:
		return "rejected"
	case OutcomeAccepted:
		return "accepted"
	}
	return fmt.Sprintf("WriteOutcome(%d)", int(o))
}

// WriteResult is a write transaction and its outcome.
type WriteResult struct {
	Result
	Outcome WriteOutcome
}

// ReadWriteResult is a Read/Write Multiple Registers transaction: the
// outcome of its write and the registers it read.
type ReadWriteResult struct {
	WriteResult
	// Values[i] is the holding register at the read address + i, as the
	// server read it after the write. Nil unless the outcome is
	// OutcomeConfirmed.
	Values []uint16
}

// WriteSingleCoil sets the coil at the zero-based address to ON (on is
// true) or OFF (APP §6.5). The value is a bool, so only the output values
// 0xFF00 and 0x0000 can be sent.
//
// The write methods share these rules. A request that is invalid, because
// the quantity is outside its limits or the range would end beyond address
// 65535, is not sent; its error wraps modbus.ErrQuantity or
// modbus.ErrAddressRange. Otherwise the request is sent exactly once with
// Do: never again after a timeout, a connection loss, a reconnect or an
// exception response such as Server Device Busy (ADR 0003). The response
// must repeat the request as its function code requires; one that does not
// yields an error wrapping *modbus.ProtocolError (kind modbus.ErrEcho for a
// field that differs) and leaves the connection open. An exception response
// yields an error wrapping *modbus.ExceptionError.
//
// WriteResult.Outcome classifies the attempt; the error is nil exactly when
// the outcome is OutcomeConfirmed. A failure after the request was handed
// to TCP is OutcomeUnknown, never a definite failure, unless an exception
// response says otherwise. The result holds the transaction also with an
// error, so that the raw frames can be shown. Every error is a
// *TransactionError.
func (c *Client) WriteSingleCoil(ctx context.Context, address uint16, on bool) (WriteResult, error) {
	return c.write(ctx, modbus.WriteSingleCoilRequest{Address: address, On: on})
}

// WriteSingleRegister sets the holding register at the zero-based address
// to value (APP §6.6), following the rules of WriteSingleCoil.
func (c *Client) WriteSingleRegister(ctx context.Context, address, value uint16) (WriteResult, error) {
	return c.write(ctx, modbus.WriteSingleRegisterRequest{Address: address, Value: value})
}

// WriteMultipleCoils sets len(values) coils (1–1968) starting at the
// zero-based address (APP §6.11), following the rules of WriteSingleCoil.
// values[i] is the new state of the coil at address + i; true means ON.
// The values are encoded before the request waits for the connection, so
// the caller may reuse the slice once the method has returned.
func (c *Client) WriteMultipleCoils(ctx context.Context, address uint16, values []bool) (WriteResult, error) {
	return c.write(ctx, modbus.WriteMultipleCoilsRequest{Address: address, Values: values})
}

// WriteMultipleRegisters sets len(values) holding registers (1–123)
// starting at the zero-based address (APP §6.12), following the rules of
// WriteSingleCoil. values[i] is the new value of the register at address +
// i. The values are encoded before the request waits for the connection,
// so the caller may reuse the slice once the method has returned.
func (c *Client) WriteMultipleRegisters(ctx context.Context, address uint16, values []uint16) (WriteResult, error) {
	return c.write(ctx, modbus.WriteMultipleRegistersRequest{Address: address, Values: values})
}

// MaskWriteRegister changes bits of the holding register at the zero-based
// address (APP §6.16), following the rules of WriteSingleCoil. The server
// reads the register and writes (current AND andMask) OR (orMask AND (NOT
// andMask)) back: bits that are 1 in andMask keep their value, the others
// take the bit of orMask. modbus.MaskWriteRegisterRequest.Apply previews
// the result. The acknowledgement echoes address and masks but not the new
// contents; only a read-back shows them, and the device may have changed
// the register since.
func (c *Client) MaskWriteRegister(ctx context.Context, address, andMask, orMask uint16) (WriteResult, error) {
	return c.write(ctx, modbus.MaskWriteRegisterRequest{Address: address, AndMask: andMask, OrMask: orMask})
}

// ReadWriteMultipleRegisters writes len(values) holding registers (1–121)
// starting at the zero-based writeAddress, then reads readQuantity holding
// registers (1–125) starting at the zero-based readAddress, in one
// transaction (APP §6.17). values[i] is the new value of the register at
// writeAddress + i. The two ranges are validated independently, each
// against its own limit and the end of the table, and may overlap: the
// server performs the write before the read, so the registers both ranges
// cover are read with the values just written, unless the device changed
// them in between. The values are encoded before the request waits for the
// connection, so the caller may reuse the slice once the method has
// returned.
//
// It follows the rules of WriteSingleCoil, except that the normal response
// does not repeat the request: it carries the registers read, and its byte
// count must be 2 × readQuantity. The server sends it only after the write
// was performed, so a normal response that passes this check confirms the
// write and yields ReadWriteResult.Values; any other normal response is a
// protocol error, the outcome unknown and Values nil. Exception codes get
// the outcomes of every write (docs/compliance.md §7). Exception 02 counts
// as rejected because APP Figure 27 checks both ranges before writing; a
// server that deviates from it may have written already (docs/testing.md).
func (c *Client) ReadWriteMultipleRegisters(ctx context.Context, readAddress, readQuantity, writeAddress uint16, values []uint16) (ReadWriteResult, error) {
	req := &readWriter{ReadWriteMultipleRegistersRequest: modbus.ReadWriteMultipleRegistersRequest{
		ReadAddress:  readAddress,
		ReadQuantity: readQuantity,
		WriteAddress: writeAddress,
		WriteValues:  values,
	}}
	r, err := c.write(ctx, req)
	return ReadWriteResult{WriteResult: r, Values: req.values}, err
}

// readWriter is a Read/Write Multiple Registers request as write expects
// it: its response is checked by decoding the registers read, which it
// keeps.
type readWriter struct {
	modbus.ReadWriteMultipleRegistersRequest
	values []uint16
}

func (rw *readWriter) CheckResponse(resp modbus.PDU) error {
	var err error
	rw.values, err = rw.ParseRegisters(resp)
	return err
}

// writer is a write request of package modbus, including
// modbus.RawRequest, or readWriter.
type writer interface {
	encoder
	CheckResponse(modbus.PDU) error
}

// write validates and encodes req, runs it as one transaction and checks
// the response. It calls Do at most once and never loops: this is the only
// place a typed write is sent.
func (c *Client) write(ctx context.Context, req writer) (WriteResult, error) {
	pdu, err := req.Encode()
	if err != nil {
		err = &TransactionError{Err: err}
		return WriteResult{Outcome: writeOutcome(err)}, err
	}
	r, err := c.Do(ctx, pdu)
	if err == nil {
		if cerr := req.CheckResponse(r.PDU); cerr != nil {
			err = responseError(r, cerr)
		}
	}
	return WriteResult{Result: r, Outcome: writeOutcome(err)}, err
}

// writeOutcome classifies the error of a write transaction (compliance
// §7, test set W1). Whatever it cannot place is unknown.
func writeOutcome(err error) WriteOutcome {
	if err == nil {
		return OutcomeConfirmed
	}
	var te *TransactionError
	if !errors.As(err, &te) {
		return OutcomeUnknown
	}
	if !te.Sent {
		return OutcomeNotSent
	}
	var ee *modbus.ExceptionError
	if errors.As(err, &ee) {
		return exceptionOutcome(ee.Code)
	}
	return OutcomeUnknown
}

// exceptionOutcome maps an exception code of a write to its outcome, as
// docs/compliance.md §7 lists them.
func exceptionOutcome(code modbus.ExceptionCode) WriteOutcome {
	switch code {
	case modbus.IllegalFunction, modbus.IllegalDataAddress, modbus.IllegalDataValue,
		modbus.ServerDeviceBusy, modbus.GatewayPathUnavailable:
		return OutcomeRejected
	case modbus.Acknowledge:
		return OutcomeAccepted
	}
	// ServerDeviceFailure: raised during execution, a multi-item write may
	// be partly applied. MemoryParityError and
	// GatewayTargetDeviceFailedToRespond: the target's state is not known.
	// Codes APP §7 does not define have no known meaning.
	return OutcomeUnknown
}
