package client

import (
	"context"

	"github.com/emanuel-sonnek/modbusly/internal/modbus"
)

// DeviceIdentificationResult is a stream access of Read Device
// Identification: one or more transactions.
type DeviceIdentificationResult struct {
	// Transactions are the stream's transactions in order, each with the
	// deviations of its response. After an error, the last one is the
	// transaction that failed, unless nothing was sent.
	Transactions []Result
	// Conformity is the conformity level of the first response; zero
	// unless the stream completed.
	Conformity modbus.ConformityLevel
	// Objects are the objects of all responses in the order received;
	// empty but not nil if the server sent none. Nil unless the stream
	// completed.
	Objects []modbus.DeviceObject
}

// DeviceObjectResult is an individual access of Read Device
// Identification.
type DeviceObjectResult struct {
	Result
	// Conformity is the conformity level the server reported; zero unless
	// the read succeeded.
	Conformity modbus.ConformityLevel
	// Object is the requested object; nil unless the read succeeded.
	Object *modbus.DeviceObject
}

// ReadDeviceIdentification reads the identification objects of category
// code (APP §6.21): modbus.ReadDeviceIDBasic, ReadDeviceIDRegular or
// ReadDeviceIDExtended; any other code is not sent and fails with an
// error wrapping modbus.ErrFieldValue. It follows the rules of ReadCoils
// for each transaction.
//
// The first request asks for object 0. While a response says More
// Follows, the next request asks for the object ID that response names,
// so a stream that does not fit into one response takes several
// transactions (modbus.DeviceIdentificationStream). Each is a new request,
// not a repetition of an earlier one. The stream ends with a protocol
// error if a server names an object ID that was already requested, which
// bounds it to 256 transactions; each transaction has its own response
// timeout, and ctx bounds the whole stream.
//
// A server asked for a higher category than it supports answers at its
// own conformity level, which the result reports. Deviations from APP
// §6.21 that leave the response usable, such as missing mandatory objects
// or objects outside the requested category, are added to the
// Result.Deviations of the transaction that showed them. Every error is a
// *TransactionError; it refers to the last transaction. Objects are
// returned only for a completed stream.
func (c *Client) ReadDeviceIdentification(ctx context.Context, code modbus.ReadDeviceIDCode) (DeviceIdentificationResult, error) {
	s, err := modbus.NewDeviceIdentificationStream(code)
	if err != nil {
		return DeviceIdentificationResult{}, &TransactionError{Err: err}
	}
	var res DeviceIdentificationResult
	for {
		req, more := s.Request()
		if !more {
			break
		}
		r, err := c.doRead(ctx, req)
		if err != nil {
			if r.Request.PDU != nil {
				res.Transactions = append(res.Transactions, r)
			}
			return res, err
		}
		deviations, err := s.Add(r.PDU)
		r.Deviations = append(r.Deviations, deviations...)
		res.Transactions = append(res.Transactions, r)
		if err != nil {
			return res, responseError(r, err)
		}
	}
	res.Conformity, res.Objects = s.Conformity(), s.Objects()
	return res, nil
}

// ReadDeviceIdentificationObject reads the identification object id by
// individual access (APP §6.21, Read Device ID code 04), following the
// rules of ReadCoils. Every id is valid. A server that does not know the
// object answers exception 02. The response must carry More Follows 0x00
// and exactly the requested object; anything else is a protocol error.
// Deviations from APP §6.21, such as a server whose conformity level
// claims stream access only, are added to Result.Deviations.
func (c *Client) ReadDeviceIdentificationObject(ctx context.Context, id uint8) (DeviceObjectResult, error) {
	req := modbus.ReadDeviceIdentificationRequest{Code: modbus.ReadDeviceIDIndividual, ObjectID: id}
	r, err := c.doRead(ctx, req)
	if err != nil {
		return DeviceObjectResult{Result: r}, err
	}
	ident, deviations, err := req.Parse(r.PDU)
	if err != nil {
		return DeviceObjectResult{Result: r}, responseError(r, err)
	}
	r.Deviations = append(r.Deviations, deviations...)
	return DeviceObjectResult{Result: r, Conformity: ident.Conformity, Object: &ident.Objects[0]}, nil
}
