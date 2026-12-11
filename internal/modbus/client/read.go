package client

import (
	"context"

	"github.com/emanuel-sonnek/modbusly/internal/modbus"
)

// BitsResult is a Read Coils or Read Discrete Inputs transaction.
type BitsResult struct {
	Result
	// Values[i] is the status of the item at the requested address + i;
	// true means ON. Nil unless the read succeeded.
	Values []bool
}

// RegistersResult is a Read Holding Registers or Read Input Registers
// transaction.
type RegistersResult struct {
	Result
	// Values[i] is the register at the requested address + i. Nil unless
	// the read succeeded.
	Values []uint16
}

// FIFOResult is a Read FIFO Queue transaction.
type FIFOResult struct {
	Result
	// Values are the queued registers in the order the server sent them,
	// at most 31. Empty but not nil for an empty queue; nil unless the
	// read succeeded.
	Values []uint16
}

// ReadCoils reads quantity coils (1–2000) starting at the zero-based
// address (APP §6.1).
//
// The read methods share these rules. A request that is invalid, because
// the quantity is outside its limits or the range would end beyond address
// 65535, is not sent; its error wraps modbus.ErrQuantity or
// modbus.ErrAddressRange. Otherwise the request is sent once with Do and
// the response is decoded. An exception response yields an error wrapping
// *modbus.ExceptionError; a response that does not match the request, such
// as a wrong byte count, yields an error wrapping *modbus.ProtocolError and
// leaves the connection open. In both cases the result still holds the
// transaction, so that the raw response can be shown, but no values.
// Protocol deviations, such as non-zero padding bits, are added to
// Result.Deviations. Every error is a *TransactionError.
func (c *Client) ReadCoils(ctx context.Context, address, quantity uint16) (BitsResult, error) {
	return c.readBits(ctx, modbus.ReadRequest{Function: modbus.ReadCoils, Address: address, Quantity: quantity})
}

// ReadDiscreteInputs reads quantity discrete inputs (1–2000) starting at the
// zero-based address (APP §6.2), following the rules of ReadCoils.
func (c *Client) ReadDiscreteInputs(ctx context.Context, address, quantity uint16) (BitsResult, error) {
	return c.readBits(ctx, modbus.ReadRequest{Function: modbus.ReadDiscreteInputs, Address: address, Quantity: quantity})
}

// ReadHoldingRegisters reads quantity holding registers (1–125) starting at
// the zero-based address (APP §6.3), following the rules of ReadCoils.
func (c *Client) ReadHoldingRegisters(ctx context.Context, address, quantity uint16) (RegistersResult, error) {
	return c.readRegisters(ctx, modbus.ReadRequest{Function: modbus.ReadHoldingRegisters, Address: address, Quantity: quantity})
}

// ReadInputRegisters reads quantity input registers (1–125) starting at the
// zero-based address (APP §6.4), following the rules of ReadCoils.
func (c *Client) ReadInputRegisters(ctx context.Context, address, quantity uint16) (RegistersResult, error) {
	return c.readRegisters(ctx, modbus.ReadRequest{Function: modbus.ReadInputRegisters, Address: address, Quantity: quantity})
}

func (c *Client) readBits(ctx context.Context, req modbus.ReadRequest) (BitsResult, error) {
	r, err := c.doRead(ctx, req)
	if err != nil {
		return BitsResult{Result: r}, err
	}
	values, deviations, err := req.ParseBits(r.PDU)
	if err != nil {
		return BitsResult{Result: r}, responseError(r, err)
	}
	r.Deviations = append(r.Deviations, deviations...)
	return BitsResult{Result: r, Values: values}, nil
}

func (c *Client) readRegisters(ctx context.Context, req modbus.ReadRequest) (RegistersResult, error) {
	r, err := c.doRead(ctx, req)
	if err != nil {
		return RegistersResult{Result: r}, err
	}
	values, err := req.ParseRegisters(r.PDU)
	if err != nil {
		return RegistersResult{Result: r}, responseError(r, err)
	}
	return RegistersResult{Result: r, Values: values}, nil
}

// ReadFIFOQueue reads the FIFO queue whose pointer register is at the
// zero-based address (APP §6.18), following the rules of ReadCoils. Every
// address is valid, so no request is rejected before sending. The server
// answers with the number of queued registers, at most 31, and their
// contents; reading does not remove them from the queue. A FIFO count
// above 31, or a byte count that does not match the FIFO count, is a
// protocol error.
func (c *Client) ReadFIFOQueue(ctx context.Context, address uint16) (FIFOResult, error) {
	req := modbus.ReadFIFOQueueRequest{Address: address}
	r, err := c.doRead(ctx, req)
	if err != nil {
		return FIFOResult{Result: r}, err
	}
	values, err := req.ParseQueue(r.PDU)
	if err != nil {
		return FIFOResult{Result: r}, responseError(r, err)
	}
	return FIFOResult{Result: r, Values: values}, nil
}

// encoder is a request of package modbus: it validates and encodes itself.
type encoder interface {
	Encode() (modbus.PDU, error)
}

// doRead validates and encodes req and runs it as one transaction.
func (c *Client) doRead(ctx context.Context, req encoder) (Result, error) {
	pdu, err := req.Encode()
	if err != nil {
		return Result{}, &TransactionError{Err: err}
	}
	return c.Do(ctx, pdu)
}

// responseError reports that the response of the sent transaction r could
// not be decoded or was an exception response.
func responseError(r Result, err error) error {
	return &TransactionError{Sent: true, TransactionID: r.Request.TransactionID, Err: err}
}
