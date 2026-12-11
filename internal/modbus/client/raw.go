package client

import (
	"context"

	"github.com/emanuel-sonnek/modbusly/internal/modbus"
)

// RawRequest sends req unchanged as one transaction and returns the
// server's answer without interpreting it (docs/compliance.md §1). It is
// meant for requests Modbusly has no typed method for: user-defined,
// serial-line-only, reserved and unassigned function codes, and the
// CANopen General Reference 0x2B / 0x0D.
//
// category is the category the caller warned the user about and the user
// confirmed; req is sent only if modbus.ClassifyRequest(req) equals it, so
// a reserved or serial-line-only code is never sent as if it were a
// standard request. Otherwise, or if req is not a valid request (function
// code 1–127, at most 253 bytes, 0x08 with its sub-function, 0x2B with its
// MEI type), nothing is sent and the error wraps modbus.ErrCategory,
// modbus.ErrFunctionCode or modbus.ErrPDUSize. req.Data is copied before
// the request waits for the connection.
//
// A raw request may change the device in ways Modbusly cannot know, so it
// follows the rules of WriteSingleCoil: it is sent exactly once, never
// repeated, and its outcome is classified like a write. OutcomeConfirmed
// means only that the server sent a normal response; its content is in
// Result.PDU and is not checked, except that a response to 0x2B must
// repeat the MEI type (APP §6.19).
func (c *Client) RawRequest(ctx context.Context, req modbus.PDU, category modbus.FunctionCategory) (WriteResult, error) {
	return c.write(ctx, modbus.RawRequest{PDU: req, Category: category})
}
