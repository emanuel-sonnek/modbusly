package modbus

import (
	"encoding/binary"
	"fmt"
)

// ReadFIFOQueue is the function code of Read FIFO Queue (APP §6.18).
const ReadFIFOQueue FunctionCode = 0x18

// MaxFIFOCount is the largest FIFO count of a normal Read FIFO Queue
// response (APP §6.18): up to 32 registers are read, the count register
// and up to 31 queued registers. A server whose queue holds more answers
// with exception 03.
const MaxFIFOCount = 31

// ReadFIFOQueueRequest reads the first-in-first-out queue of registers
// whose pointer register is at the zero-based Address (APP §6.18). Every
// address 0–65535 is valid. The server returns the number of queued
// registers and their contents; reading does not clear the queue.
type ReadFIFOQueueRequest struct {
	Address uint16
}

// Validate reports whether r may be sent. Every Read FIFO Queue request is
// valid: APP §6.18 allows every FIFO pointer address. Validate exists so
// that all requests share it.
func (r ReadFIFOQueueRequest) Validate() error { return nil }

// Encode returns the request PDU: function code and FIFO pointer address,
// big-endian (APP §4.2, §6.18). It never fails.
func (r ReadFIFOQueueRequest) Encode() (PDU, error) {
	return PDU{Function: ReadFIFOQueue, Data: binary.BigEndian.AppendUint16(make([]byte, 0, 2), r.Address)}, nil
}

// ParseQueue decodes the response to r (APP §6.18). values are the queued
// registers in the order the server sent them, each high byte first (APP
// §4.2); for an empty queue they are empty but not nil.
//
// The response carries a 2-byte byte count, the 2-byte FIFO count and the
// queued registers. The checks run in this order: function code; byte
// count present; data after it exactly byte count bytes long (shorter:
// truncated, longer: trailing data); byte count equal to 2 + 2 × FIFO
// count; FIFO count at most MaxFIFOCount. A failure is a *ProtocolError.
// An exception response is returned as an *ExceptionError. Values are
// never returned together with an error.
func (r ReadFIFOQueueRequest) ParseQueue(resp PDU) ([]uint16, error) {
	if err := checkResponseFunction(ReadFIFOQueue, resp); err != nil {
		return nil, err
	}
	const spec = "APP §6.18"
	if len(resp.Data) < 2 {
		return nil, &ProtocolError{
			Kind:   ErrTruncated,
			Field:  "byte count",
			Detail: fmt.Sprintf("%d of 2 bytes", len(resp.Data)),
			Spec:   spec,
		}
	}
	byteCount := int(binary.BigEndian.Uint16(resp.Data))
	data := resp.Data[2:]
	if len(data) != byteCount {
		kind := ErrTruncated
		if len(data) > byteCount {
			kind = ErrTrailingData
		}
		return nil, &ProtocolError{
			Kind:   kind,
			Field:  "FIFO count and FIFO value registers",
			Detail: fmt.Sprintf("%d bytes, byte count announces %d", len(data), byteCount),
			Spec:   spec,
		}
	}
	if byteCount < 2 {
		return nil, &ProtocolError{
			Kind:   ErrByteCount,
			Field:  "byte count",
			Detail: fmt.Sprintf("%d, too short for the 2-byte FIFO count", byteCount),
			Spec:   spec,
		}
	}
	fifoCount := int(binary.BigEndian.Uint16(data))
	if want := 2 + 2*fifoCount; byteCount != want {
		return nil, &ProtocolError{
			Kind:   ErrByteCount,
			Field:  "byte count",
			Detail: fmt.Sprintf("%d, want %d for FIFO count %d", byteCount, want, fifoCount),
			Spec:   spec,
		}
	}
	if fifoCount > MaxFIFOCount {
		return nil, &ProtocolError{
			Kind:   ErrFieldValue,
			Field:  "FIFO count",
			Detail: fmt.Sprintf("%d, the maximum is %d", fifoCount, MaxFIFOCount),
			Spec:   spec,
		}
	}
	return decodeRegisters(data[2:]), nil
}
