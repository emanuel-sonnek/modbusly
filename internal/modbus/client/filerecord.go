package client

import (
	"context"

	"github.com/emanuel-sonnek/modbusly/internal/modbus"
)

// FileRecordResult is a Read File Record transaction.
type FileRecordResult struct {
	Result
	// Records[i] holds the records of the i-th requested range:
	// Records[i][j] is record ranges[i].Record + j of file ranges[i].File.
	// Nil unless the read succeeded.
	Records [][]uint16
}

// ReadFileRecord reads the records of one or more ranges in one
// transaction (APP §6.14), following the rules of ReadCoils. Each range
// names a file (1–65535), a starting record number and a number of
// records, at least 1 and ending at record 9999 at the latest; a record is
// one 16-bit register. Up to 35 ranges fit in a request, and the response,
// 2 bytes per range plus 2 per record, must not exceed 245 bytes, so one
// range reads at most 121 records. An invalid request is not sent; its
// error wraps modbus.ErrQuantity, modbus.ErrAddressRange,
// modbus.ErrFieldValue (file number 0) or modbus.ErrPDUSize (response too
// large). The ranges are encoded before the request waits for the
// connection, so the caller may reuse the slice once the method has
// returned.
//
// The response must carry one sub-response per range, in order, each with
// reference type 6 and exactly the requested number of records; anything
// else is a protocol error. File numbers above 10 are valid but may not
// work with legacy equipment (APP §6.14).
func (c *Client) ReadFileRecord(ctx context.Context, ranges []modbus.FileRecordRange) (FileRecordResult, error) {
	req := modbus.ReadFileRecordRequest{Ranges: ranges}
	r, err := c.doRead(ctx, req)
	if err != nil {
		return FileRecordResult{Result: r}, err
	}
	records, err := req.ParseRecords(r.PDU)
	if err != nil {
		return FileRecordResult{Result: r}, responseError(r, err)
	}
	return FileRecordResult{Result: r, Records: records}, nil
}

// WriteFileRecord writes the records of one or more sub-requests in one
// transaction (APP §6.15), following the rules of WriteSingleCoil. Each
// sub-request names a file (1–65535), a starting record number and the
// values of at least one record, ending at record 9999 at the latest. The
// request data length, 7 bytes per sub-request plus 2 per record, must not
// exceed 251 bytes, so one sub-request writes at most 122 records and a
// request holds at most 27 sub-requests. An invalid request is not sent;
// its error wraps modbus.ErrQuantity, modbus.ErrAddressRange,
// modbus.ErrFieldValue or modbus.ErrPDUSize. The values are encoded before
// the request waits for the connection, so the caller may reuse the slices
// once the method has returned.
//
// The acknowledgement must echo the request byte for byte; a differing
// byte is an echo mismatch naming its field, and the outcome is unknown.
// Exception 08 Memory Parity Error, which APP §7 reserves for the file
// record functions, is unknown like 04: the file area's state is not
// known. Exception 02 is rejected: APP Figure 25 checks every sub-request
// before the request is processed.
func (c *Client) WriteFileRecord(ctx context.Context, records []modbus.FileRecordData) (WriteResult, error) {
	return c.write(ctx, modbus.WriteFileRecordRequest{Records: records})
}
