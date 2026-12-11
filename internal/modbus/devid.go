package modbus

import (
	"bytes"
	"fmt"
	"strings"
)

// EncapsulatedInterfaceTransport is function code 43, the MODBUS
// Encapsulated Interface (MEI) Transport (APP §6.19). The first data byte
// of request and normal response is the MEI type, which selects the
// interface.
const EncapsulatedInterfaceTransport FunctionCode = 0x2B

// MEIType is the MODBUS Encapsulated Interface type of an Encapsulated
// Interface Transport request (APP §6.19). Only 13 and 14 are assigned;
// 0–12 and 15–255 are reserved (APP Annex A).
type MEIType uint8

// The assigned MEI types (APP §6.19–§6.21).
const (
	// MEICANopenGeneralReference is the CANopen General Reference (APP
	// §6.20). APP defines only its framing; its content is specified by
	// CiA (APP Annex B), which Modbusly does not interpret.
	MEICANopenGeneralReference MEIType = 0x0D
	// MEIReadDeviceIdentification is Read Device Identification (APP
	// §6.21).
	MEIReadDeviceIdentification MEIType = 0x0E
)

// ReadDeviceIDCode selects the access type of a Read Device Identification
// request (APP §6.21): stream access to one of three categories of
// objects, or individual access to one object.
type ReadDeviceIDCode uint8

// The four access types of APP §6.21.
const (
	// ReadDeviceIDBasic streams the basic objects 0x00–0x02.
	ReadDeviceIDBasic ReadDeviceIDCode = 0x01
	// ReadDeviceIDRegular streams the basic and regular objects
	// 0x00–0x7F.
	ReadDeviceIDRegular ReadDeviceIDCode = 0x02
	// ReadDeviceIDExtended streams the basic, regular and extended
	// objects 0x00–0xFF.
	ReadDeviceIDExtended ReadDeviceIDCode = 0x03
	// ReadDeviceIDIndividual reads one object.
	ReadDeviceIDIndividual ReadDeviceIDCode = 0x04
)

// Stream reports whether c is one of the stream access codes 01–03.
func (c ReadDeviceIDCode) Stream() bool {
	return c >= ReadDeviceIDBasic && c <= ReadDeviceIDExtended
}

func (c ReadDeviceIDCode) String() string {
	switch c {
	case ReadDeviceIDBasic:
		return "basic"
	case ReadDeviceIDRegular:
		return "regular"
	case ReadDeviceIDExtended:
		return "extended"
	case ReadDeviceIDIndividual:
		return "individual"
	}
	return fmt.Sprintf("ReadDeviceIDCode(0x%02X)", uint8(c))
}

// ConformityLevel is the identification conformity level a server reports
// in every Read Device Identification response (APP §6.21): the category
// it supports in its low bits, and in the high bit whether it also
// supports individual access. The defined values are 0x01–0x03 and
// 0x81–0x83.
type ConformityLevel uint8

// individualAccessFlag is the bit of a conformity level that states
// support for individual access (APP §6.21: 0x81–0x83).
const individualAccessFlag ConformityLevel = 0x80

// Valid reports whether APP §6.21 defines l.
func (l ConformityLevel) Valid() bool {
	c := ReadDeviceIDCode(l &^ individualAccessFlag)
	return c.Stream()
}

// Category returns the highest category of objects the server provides:
// ReadDeviceIDBasic, ReadDeviceIDRegular or ReadDeviceIDExtended. It is
// meaningful only if l is Valid.
func (l ConformityLevel) Category() ReadDeviceIDCode {
	return ReadDeviceIDCode(l &^ individualAccessFlag)
}

// IndividualAccess reports whether the server supports individual access
// (ReadDeviceIDIndividual) in addition to stream access.
func (l ConformityLevel) IndividualAccess() bool { return l&individualAccessFlag != 0 }

func (l ConformityLevel) String() string {
	if !l.Valid() {
		return fmt.Sprintf("undefined conformity level 0x%02X", uint8(l))
	}
	access := "stream access only"
	if l.IndividualAccess() {
		access = "stream and individual access"
	}
	return fmt.Sprintf("%v identification, %s (0x%02X)", l.Category(), access, uint8(l))
}

// Object identifiers of the objects whose meaning APP §6.21 defines. All
// of them are ASCII strings. 0x00–0x02 are mandatory (basic category),
// 0x03–0x06 optional (regular category); 0x07–0x7F are reserved, and
// 0x80–0xFF are private, product-dependent objects (extended category).
const (
	ObjectVendorName          = 0x00
	ObjectProductCode         = 0x01
	ObjectMajorMinorRevision  = 0x02
	ObjectVendorURL           = 0x03
	ObjectProductName         = 0x04
	ObjectModelName           = 0x05
	ObjectUserApplicationName = 0x06
)

// deviceObjectNames holds the APP §6.21 names of the defined objects.
var deviceObjectNames = [...]string{
	ObjectVendorName:          "VendorName",
	ObjectProductCode:         "ProductCode",
	ObjectMajorMinorRevision:  "MajorMinorRevision",
	ObjectVendorURL:           "VendorUrl",
	ObjectProductName:         "ProductName",
	ObjectModelName:           "ModelName",
	ObjectUserApplicationName: "UserApplicationName",
}

// DeviceObjectName returns the APP §6.21 name of object id, "reserved" for
// 0x07–0x7F and "private" for the product-dependent objects 0x80–0xFF.
func DeviceObjectName(id uint8) string {
	switch {
	case int(id) < len(deviceObjectNames):
		return deviceObjectNames[id]
	case id < 0x80:
		return "reserved"
	}
	return "private"
}

// DeviceObjectCategory returns the category object id belongs to (APP
// §6.21): ReadDeviceIDBasic for 0x00–0x02, ReadDeviceIDRegular for
// 0x03–0x7F, ReadDeviceIDExtended for 0x80–0xFF. A stream of a category
// carries the objects of that category and of the lower ones.
func DeviceObjectCategory(id uint8) ReadDeviceIDCode {
	switch {
	case id <= ObjectMajorMinorRevision:
		return ReadDeviceIDBasic
	case id < 0x80:
		return ReadDeviceIDRegular
	}
	return ReadDeviceIDExtended
}

// DeviceObject is one identification object: its identifier and its value
// as the server sent it. APP §6.21 types the objects 0x00–0x06 as ASCII
// strings; the private objects are device dependent, so values are kept as
// bytes and never converted.
type DeviceObject struct {
	ID    uint8
	Value []byte
}

// DeviceIdentification is one decoded Read Device Identification response
// (APP §6.21).
type DeviceIdentification struct {
	// Code repeats the request's Read Device ID code.
	Code       ReadDeviceIDCode
	Conformity ConformityLevel
	// MoreFollows reports, for stream access, that further objects need
	// another transaction starting at NextObjectID.
	MoreFollows  bool
	NextObjectID uint8
	// Objects are the objects of the response in the order the server
	// sent them. Values share no memory with the response.
	Objects []DeviceObject
}

// Sizes and values of Read Device Identification fields (APP §6.21).
const (
	// deviceIDHeaderSize is the response data before the object list: MEI
	// type, Read Device ID code, conformity level, More Follows, next
	// object ID and number of objects.
	deviceIDHeaderSize = 6
	moreFollowsNone    = 0x00
	moreFollowsMore    = 0xFF
)

// ReadDeviceIdentificationRequest reads identification objects (APP
// §6.21). For stream access (codes 01–03) ObjectID is the first object to
// obtain: 0 in the first transaction, then the next object ID of the
// previous response; DeviceIdentificationStream runs these transactions.
// For individual access (code 04) ObjectID names the one object to read.
// Every object ID 0x00–0xFF is valid.
type ReadDeviceIdentificationRequest struct {
	Code     ReadDeviceIDCode
	ObjectID uint8
}

// Validate reports whether r may be sent: its Read Device ID code is one
// of 01–04 (APP §6.21; a server answers any other with exception 03). An
// invalid code is a plain error wrapping ErrFieldValue.
func (r ReadDeviceIdentificationRequest) Validate() error {
	if r.Code < ReadDeviceIDBasic || r.Code > ReadDeviceIDIndividual {
		return fmt.Errorf("modbus: %w: Read Device ID code 0x%02X, want 0x01..0x04 (APP §6.21)", ErrFieldValue, uint8(r.Code))
	}
	return nil
}

// Encode returns the request PDU: function code 0x2B, MEI type 0x0E, Read
// Device ID code and object ID (APP §6.21). It fails if Validate does.
func (r ReadDeviceIdentificationRequest) Encode() (PDU, error) {
	if err := r.Validate(); err != nil {
		return PDU{}, err
	}
	data := []byte{byte(MEIReadDeviceIdentification), byte(r.Code), r.ObjectID}
	return PDU{Function: EncapsulatedInterfaceTransport, Data: data}, nil
}

// Parse decodes the response to r (APP §6.19, §6.21). The checks run in
// this order, and a failure is a *ProtocolError:
//
//   - function code (an exception response is an *ExceptionError);
//   - MEI type present and equal to 0x0E, the echo APP §6.19 requires
//     (ErrEcho);
//   - the rest of the header present (ErrTruncated);
//   - Read Device ID code equal to the request's (ErrEcho);
//   - conformity level one of 0x01–0x03, 0x81–0x83 (ErrFieldValue);
//   - More Follows 0x00 or 0xFF, and 0x00 for individual access
//     (ErrFieldValue);
//   - for individual access, number of objects 1 (ErrFieldValue);
//   - every object's identifier, length and value present (ErrTruncated),
//     and nothing after the last object (ErrTrailingData);
//   - for individual access, the object ID equal to the request's
//     (ErrEcho).
//
// The response is still usable, but differs from APP §6.21, in these
// cases, which are returned as deviations: next object ID other than 0
// while More Follows is 0x00 (APP: "must be set to 00"); for stream
// access, an object above the requested category or above the server's
// own conformity level; an object 0x00–0x06 whose value is not ASCII; for
// individual access, a server whose conformity level states stream access
// only. Nothing is returned together with an error. Parse fails with
// Validate's error if r is invalid.
func (r ReadDeviceIdentificationRequest) Parse(resp PDU) (DeviceIdentification, []ProtocolDeviation, error) {
	if err := r.Validate(); err != nil {
		return DeviceIdentification{}, nil, err
	}
	if err := checkResponseFunction(EncapsulatedInterfaceTransport, resp); err != nil {
		return DeviceIdentification{}, nil, err
	}
	const spec = "APP §6.21"
	d := resp.Data
	if err := checkMEIEcho(MEIReadDeviceIdentification, d); err != nil {
		return DeviceIdentification{}, nil, err
	}
	if len(d) < deviceIDHeaderSize {
		return DeviceIdentification{}, nil, &ProtocolError{
			Kind:   ErrTruncated,
			Field:  "response header",
			Detail: fmt.Sprintf("%d of %d bytes after the function code", len(d), deviceIDHeaderSize),
			Spec:   spec,
		}
	}
	id := DeviceIdentification{
		Code:         ReadDeviceIDCode(d[1]),
		Conformity:   ConformityLevel(d[2]),
		MoreFollows:  d[3] == moreFollowsMore,
		NextObjectID: d[4],
	}
	if id.Code != r.Code {
		return DeviceIdentification{}, nil, &ProtocolError{
			Kind:   ErrEcho,
			Field:  "Read Device ID code",
			Detail: fmt.Sprintf("0x%02X, request 0x%02X", d[1], uint8(r.Code)),
			Spec:   spec,
		}
	}
	if !id.Conformity.Valid() {
		return DeviceIdentification{}, nil, &ProtocolError{
			Kind:   ErrFieldValue,
			Field:  "conformity level",
			Detail: fmt.Sprintf("0x%02X, want 0x01..0x03 or 0x81..0x83", d[2]),
			Spec:   spec,
		}
	}
	if d[3] != moreFollowsNone && d[3] != moreFollowsMore {
		return DeviceIdentification{}, nil, &ProtocolError{
			Kind:   ErrFieldValue,
			Field:  "More Follows",
			Detail: fmt.Sprintf("0x%02X, want 0x00 or 0xFF", d[3]),
			Spec:   spec,
		}
	}
	individual := r.Code == ReadDeviceIDIndividual
	if individual && id.MoreFollows {
		return DeviceIdentification{}, nil, &ProtocolError{
			Kind:   ErrFieldValue,
			Field:  "More Follows",
			Detail: "0xFF, must be 0x00 for individual access",
			Spec:   spec,
		}
	}
	n := int(d[5])
	if individual && n != 1 {
		return DeviceIdentification{}, nil, &ProtocolError{
			Kind:   ErrFieldValue,
			Field:  "number of objects",
			Detail: fmt.Sprintf("%d, must be 1 for individual access", n),
			Spec:   spec,
		}
	}
	objects, err := parseDeviceObjects(d[deviceIDHeaderSize:], n)
	if err != nil {
		return DeviceIdentification{}, nil, err
	}
	if individual && objects[0].ID != r.ObjectID {
		return DeviceIdentification{}, nil, &ProtocolError{
			Kind:   ErrEcho,
			Field:  "object ID",
			Detail: fmt.Sprintf("0x%02X, request 0x%02X", objects[0].ID, r.ObjectID),
			Spec:   spec,
		}
	}
	id.Objects = objects
	return id, r.deviations(id), nil
}

// checkMEIEcho checks that the data of a normal Encapsulated Interface
// Transport response starts with the request's MEI type (APP §6.19).
func checkMEIEcho(want MEIType, data []byte) error {
	const spec = "APP §6.19"
	if len(data) == 0 {
		return &ProtocolError{Kind: ErrTruncated, Field: "MEI type", Detail: "missing", Spec: spec}
	}
	if got := MEIType(data[0]); got != want {
		return &ProtocolError{
			Kind:   ErrEcho,
			Field:  "MEI type",
			Detail: fmt.Sprintf("0x%02X, request 0x%02X", uint8(got), uint8(want)),
			Spec:   spec,
		}
	}
	return nil
}

// parseDeviceObjects decodes the list of n objects that b must hold
// exactly: per object its identifier, its length and that many bytes of
// value. The values are copies.
func parseDeviceObjects(b []byte, n int) ([]DeviceObject, error) {
	const spec = "APP §6.21"
	objects := make([]DeviceObject, 0, n)
	for i := range n {
		if len(b) < 2 {
			return nil, &ProtocolError{
				Kind:   ErrTruncated,
				Field:  fmt.Sprintf("object %d of %d", i+1, n),
				Detail: fmt.Sprintf("%d of 2 bytes of object ID and length", len(b)),
				Spec:   spec,
			}
		}
		id, length := b[0], int(b[1])
		if len(b)-2 < length {
			return nil, &ProtocolError{
				Kind:   ErrTruncated,
				Field:  fmt.Sprintf("object %d of %d (ID 0x%02X) value", i+1, n, id),
				Detail: fmt.Sprintf("%d of %d bytes", len(b)-2, length),
				Spec:   spec,
			}
		}
		objects = append(objects, DeviceObject{ID: id, Value: bytes.Clone(b[2 : 2+length])})
		b = b[2+length:]
	}
	if len(b) != 0 {
		return nil, &ProtocolError{
			Kind:   ErrTrailingData,
			Field:  "object list",
			Detail: fmt.Sprintf("%d bytes after the %d announced objects", len(b), n),
			Spec:   spec,
		}
	}
	return objects, nil
}

// deviations lists how the decoded response id to r differs from APP
// §6.21 without preventing its use (see Parse).
func (r ReadDeviceIdentificationRequest) deviations(id DeviceIdentification) []ProtocolDeviation {
	const spec = "APP §6.21"
	var devs []ProtocolDeviation
	if !id.MoreFollows && id.NextObjectID != 0 {
		devs = append(devs, ProtocolDeviation{
			Field:  "next object ID",
			Detail: fmt.Sprintf("0x%02X with More Follows 0x00, must be 0x00", id.NextObjectID),
			Spec:   spec,
		})
	}
	if r.Code == ReadDeviceIDIndividual && !id.Conformity.IndividualAccess() {
		devs = append(devs, ProtocolDeviation{
			Field:  "conformity level",
			Detail: fmt.Sprintf("0x%02X states stream access only, but individual access was answered", uint8(id.Conformity)),
			Spec:   spec,
		})
	}
	// A server asked for a higher category than it supports answers at
	// its conformity level (APP §6.21), so a stream may carry objects up
	// to the lower of the two.
	limit := min(r.Code, id.Conformity.Category())
	for _, o := range id.Objects {
		if r.Code.Stream() && DeviceObjectCategory(o.ID) > limit {
			devs = append(devs, ProtocolDeviation{
				Field: fmt.Sprintf("object 0x%02X", o.ID),
				Detail: fmt.Sprintf("%s object in a %v stream from a server with conformity level 0x%02X",
					DeviceObjectCategory(o.ID), r.Code, uint8(id.Conformity)),
				Spec: spec,
			})
		}
		if int(o.ID) < len(deviceObjectNames) && !isASCII(o.Value) {
			devs = append(devs, ProtocolDeviation{
				Field:  fmt.Sprintf("object 0x%02X (%s)", o.ID, DeviceObjectName(o.ID)),
				Detail: "value is not an ASCII string",
				Spec:   spec,
			})
		}
	}
	return devs
}

// isASCII reports whether every byte of b is below 0x80.
func isASCII(b []byte) bool {
	for _, c := range b {
		if c >= 0x80 {
			return false
		}
	}
	return true
}

// DeviceIdentificationStream runs the transactions of one stream access
// (APP §6.21) as a pure state machine: it says which request to send
// next and takes each response, but sends nothing itself. The first
// request asks for object 0, as APP requires; while a response says More
// Follows, the next request asks for its next object ID.
//
// Loop guard (Modbusly policy): a server that does not know an object ID
// restarts at object 0 (APP §6.21), so a stream could repeat forever. A
// next object ID that was already requested in this stream therefore ends
// it with a *ProtocolError. Since every request asks for a different one
// of the 256 object IDs, a stream has at most 256 transactions.
//
// The zero value is not usable; create a stream with
// NewDeviceIdentificationStream.
type DeviceIdentificationStream struct {
	code       ReadDeviceIDCode
	next       uint8
	requested  [256]bool
	received   [256]bool
	done       bool
	err        error
	started    bool
	conformity ConformityLevel
	objects    []DeviceObject
}

// NewDeviceIdentificationStream starts a stream access for code, which
// must be ReadDeviceIDBasic, ReadDeviceIDRegular or ReadDeviceIDExtended;
// otherwise it returns an error wrapping ErrFieldValue.
func NewDeviceIdentificationStream(code ReadDeviceIDCode) (*DeviceIdentificationStream, error) {
	if !code.Stream() {
		return nil, fmt.Errorf("modbus: %w: Read Device ID code 0x%02X is not a stream access code, want 0x01..0x03 (APP §6.21)", ErrFieldValue, uint8(code))
	}
	return &DeviceIdentificationStream{code: code, objects: []DeviceObject{}}, nil
}

// Request returns the request of the next transaction, and false once the
// stream has completed or failed.
func (s *DeviceIdentificationStream) Request() (ReadDeviceIdentificationRequest, bool) {
	if s.done || s.err != nil {
		return ReadDeviceIdentificationRequest{}, false
	}
	return ReadDeviceIdentificationRequest{Code: s.code, ObjectID: s.next}, true
}

// Add takes the response to the request Request returned last. It returns
// the deviations of that response: those Parse reports, an object received
// twice in the stream, a conformity level that differs from the first
// response's, and, with the last response, a basic object 0x00–0x02 that
// the stream did not carry although APP §6.21 makes them mandatory.
//
// An error is that of Parse, or a *ProtocolError of kind ErrFieldValue for
// a repeated next object ID (the loop guard). After an error, or once the
// stream has completed, Add fails and the stream sends nothing more.
func (s *DeviceIdentificationStream) Add(resp PDU) ([]ProtocolDeviation, error) {
	req, ok := s.Request()
	if !ok {
		return nil, fmt.Errorf("modbus: device identification stream already ended")
	}
	id, devs, err := req.Parse(resp)
	if err != nil {
		s.err = err
		return nil, err
	}
	const spec = "APP §6.21"
	s.requested[req.ObjectID] = true
	if !s.started {
		s.started, s.conformity = true, id.Conformity
	} else if id.Conformity != s.conformity {
		devs = append(devs, ProtocolDeviation{
			Field:  "conformity level",
			Detail: fmt.Sprintf("0x%02X, the first response of the stream had 0x%02X", uint8(id.Conformity), uint8(s.conformity)),
			Spec:   spec,
		})
	}
	for _, o := range id.Objects {
		if s.received[o.ID] {
			devs = append(devs, ProtocolDeviation{
				Field:  fmt.Sprintf("object 0x%02X", o.ID),
				Detail: "received again in the same stream",
				Spec:   spec,
			})
		}
		s.received[o.ID] = true
	}
	s.objects = append(s.objects, id.Objects...)
	if !id.MoreFollows {
		s.done = true
		return append(devs, s.missingBasicObjects()...), nil
	}
	if s.requested[id.NextObjectID] {
		s.err = &ProtocolError{
			Kind:   ErrFieldValue,
			Field:  "next object ID",
			Detail: fmt.Sprintf("0x%02X was already requested in this stream; asking again would repeat it without end (Modbusly policy)", id.NextObjectID),
			Spec:   spec,
		}
		return nil, s.err
	}
	s.next = id.NextObjectID
	return devs, nil
}

// missingBasicObjects reports the mandatory basic objects the completed
// stream did not carry.
func (s *DeviceIdentificationStream) missingBasicObjects() []ProtocolDeviation {
	var missing []string
	for id := uint8(ObjectVendorName); id <= ObjectMajorMinorRevision; id++ {
		if !s.received[id] {
			missing = append(missing, fmt.Sprintf("0x%02X (%s)", id, DeviceObjectName(id)))
		}
	}
	if missing == nil {
		return nil
	}
	return []ProtocolDeviation{{
		Field:  "basic device identification",
		Detail: "mandatory objects missing from the stream: " + strings.Join(missing, ", "),
		Spec:   "APP §6.21",
	}}
}

// Done reports whether the stream has completed: a response said no more
// objects follow. A failed stream is not done.
func (s *DeviceIdentificationStream) Done() bool { return s.done }

// Err returns the error that ended the stream, or nil.
func (s *DeviceIdentificationStream) Err() error { return s.err }

// Conformity returns the conformity level of the stream's first response;
// meaningful once a response was added without error.
func (s *DeviceIdentificationStream) Conformity() ConformityLevel { return s.conformity }

// Objects returns the objects of the completed stream in the order they
// were received, empty but not nil if there were none, or nil while it is
// running or after it failed.
func (s *DeviceIdentificationStream) Objects() []DeviceObject {
	if !s.done {
		return nil
	}
	return s.objects
}
