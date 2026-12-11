package modbus

import "encoding/binary"

// MaskWriteRegister is the function code of Mask Write Register (APP
// §6.16).
const MaskWriteRegister FunctionCode = 0x16

// MaskWriteRegisterRequest changes individual bits of the holding register
// at the zero-based Address (APP §6.16). The server reads the register and
// writes
//
//	(current AND AndMask) OR (OrMask AND (NOT AndMask))
//
// back: a bit that is 1 in AndMask keeps its current value, a bit that is 0
// in AndMask takes the bit of OrMask. Every address and both masks
// 0x0000–0xFFFF are valid. An AndMask of 0x0000 writes OrMask; an AndMask of
// 0xFFFF leaves the register unchanged, whatever OrMask is.
type MaskWriteRegisterRequest struct {
	Address uint16
	AndMask uint16
	OrMask  uint16
}

// Validate reports whether r may be sent. Every Mask Write Register request
// is valid: APP §6.16 allows every address and every mask value. Validate
// exists so that all write requests share it.
func (r MaskWriteRegisterRequest) Validate() error { return nil }

// Apply returns what the register holds after the server performed r, if
// it held current before (APP §6.16). It is a preview: the server reads the
// current contents itself, and the device may change the register again
// afterwards, for example as its program runs (APP §6.16, Note).
func (r MaskWriteRegisterRequest) Apply(current uint16) uint16 {
	return current&r.AndMask | r.OrMask&^r.AndMask
}

// Encode returns the request PDU: function code, reference address,
// And_Mask and Or_Mask, each big-endian (APP §4.2, §6.16). It never fails.
func (r MaskWriteRegisterRequest) Encode() (PDU, error) {
	data := make([]byte, 6)
	binary.BigEndian.PutUint16(data, r.Address)
	binary.BigEndian.PutUint16(data[2:], r.AndMask)
	binary.BigEndian.PutUint16(data[4:], r.OrMask)
	return PDU{Function: MaskWriteRegister, Data: data}, nil
}

// CheckResponse checks the response to r. The normal response is an echo
// of the request (APP §6.16): reference address, And_Mask and Or_Mask equal
// r's. It does not carry the register's new contents.
func (r MaskWriteRegisterRequest) CheckResponse(resp PDU) error {
	return checkEcho(MaskWriteRegister, resp, "APP §6.16",
		echoField{"reference address", r.Address},
		echoField{"And_Mask", r.AndMask},
		echoField{"Or_Mask", r.OrMask})
}
