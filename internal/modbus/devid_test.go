package modbus

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
)

// obj is an identification object for building responses.
type obj struct {
	id    byte
	value string
}

// devIDResponse builds a normal Read Device Identification response as APP
// §6.21 lays it out, with the number of objects and every object length
// computed from the objects.
func devIDResponse(code, conformity, more, next byte, objects ...obj) PDU {
	data := []byte{0x0E, code, conformity, more, next, byte(len(objects))}
	for _, o := range objects {
		data = append(data, o.id, byte(len(o.value)))
		data = append(data, o.value...)
	}
	return PDU{Function: 0x2B, Data: data}
}

// wantObjects compares decoded objects with objs.
func wantObjects(t *testing.T, got []DeviceObject, objs ...obj) {
	t.Helper()
	want := make([]DeviceObject, len(objs))
	for i, o := range objs {
		want[i] = DeviceObject{ID: o.id, Value: []byte(o.value)}
	}
	if !slices.EqualFunc(got, want, func(a, b DeviceObject) bool { return a.ID == b.ID && bytes.Equal(a.Value, b.Value) }) {
		t.Errorf("objects = %q, want %q", got, want)
	}
}

// deviationFields returns the fields of devs, for comparisons.
func deviationFields(devs []ProtocolDeviation) []string {
	var fields []string
	for _, d := range devs {
		fields = append(fields, d.Field)
	}
	return fields
}

func TestReadDeviceIdentificationRequest_specificationExamples(t *testing.T) {
	// APP §6.21, "Example of a Read Device Identification request for
	// Basic device identification": every object in one response. The
	// example prints object length 0x0D for "Product code XX", which has
	// 15 characters; the response here uses the true lengths.
	req := ReadDeviceIdentificationRequest{Code: ReadDeviceIDBasic, ObjectID: 0}
	p, err := req.Encode()
	if got, want := marshalled(t, p, err), []byte{0x2B, 0x0E, 0x01, 0x00}; !bytes.Equal(got, want) {
		t.Errorf("request PDU = % X, want % X", got, want)
	}
	resp := devIDResponse(0x01, 0x01, 0x00, 0x00,
		obj{0x00, "Company identification"}, obj{0x01, "Product code XX"}, obj{0x02, "V2.11"})
	if resp.Data[7] != 0x16 {
		t.Fatalf("test data: VendorName length %#02x, APP prints 0x16", resp.Data[7])
	}

	id, devs, err := req.Parse(resp)

	if err != nil || devs != nil {
		t.Fatalf("Parse() error = %v, deviations %v; want none", err, devs)
	}
	if id.Code != ReadDeviceIDBasic || id.Conformity != 0x01 || id.MoreFollows || id.NextObjectID != 0 {
		t.Errorf("header = %+v, want code 01, conformity 01, no more, next 00", id)
	}
	wantObjects(t, id.Objects, obj{0x00, "Company identification"}, obj{0x01, "Product code XX"}, obj{0x02, "V2.11"})
}

func TestReadDeviceIdentificationRequest_specificationExampleAsPrintedIsRejected(t *testing.T) {
	// The bytes APP §6.21 prints for the single-response example announce
	// 13 bytes (0x0D) for the 15-character "Product code XX". Read as
	// printed, the last two characters become the next object's header
	// and its value is cut short: the example contradicts itself, and the
	// strict decoder rejects it rather than guessing.
	data := []byte{0x0E, 0x01, 0x01, 0x00, 0x00, 0x03, 0x00, 0x16}
	data = append(data, "Company identification"...)
	data = append(data, 0x01, 0x0D)
	data = append(data, "Product code XX"...)
	data = append(data, 0x02, 0x05)
	data = append(data, "V2.11"...)
	req := ReadDeviceIdentificationRequest{Code: ReadDeviceIDBasic}

	_, _, err := req.Parse(PDU{Function: 0x2B, Data: data})

	var pe *ProtocolError
	if !errors.As(err, &pe) || !errors.Is(err, ErrTruncated) {
		t.Errorf("Parse() error = %v, want a *ProtocolError of kind ErrTruncated", err)
	}
}

func TestDeviceIdentificationStream_specificationExample(t *testing.T) {
	// APP §6.21, the example of a device that needs two transactions. As
	// printed, both responses announce 3 objects but carry 2 and 1, and
	// the second object's length 0x1C is one short of its 29 characters;
	// the responses here carry what the example lists, with the true
	// counts and lengths.
	s, err := NewDeviceIdentificationStream(ReadDeviceIDBasic)
	if err != nil {
		t.Fatalf("NewDeviceIdentificationStream: %v", err)
	}
	steps := []struct {
		wantRequest []byte
		resp        PDU
	}{
		{[]byte{0x2B, 0x0E, 0x01, 0x00}, devIDResponse(0x01, 0x01, 0xFF, 0x02,
			obj{0x00, "Company identification"}, obj{0x01, "Product code XXXXXXXXXXXXXXXX"})},
		{[]byte{0x2B, 0x0E, 0x01, 0x02}, devIDResponse(0x01, 0x01, 0x00, 0x00, obj{0x02, "V2.11"})},
	}
	for i, step := range steps {
		req, ok := s.Request()
		p, err := req.Encode()
		if got := marshalled(t, p, err); !ok || !bytes.Equal(got, step.wantRequest) {
			t.Fatalf("transaction %d: request % X (%v), want % X", i+1, got, ok, step.wantRequest)
		}
		if s.Objects() != nil || s.Done() {
			t.Errorf("transaction %d: objects or done before the stream completed", i+1)
		}
		if devs, err := s.Add(step.resp); err != nil || devs != nil {
			t.Fatalf("transaction %d: Add() = %v, %v; want no deviations", i+1, devs, err)
		}
	}
	if _, ok := s.Request(); ok || !s.Done() || s.Err() != nil || s.Conformity() != 0x01 {
		t.Errorf("after the last response: more requests %v, done %v, err %v, conformity %v", ok, s.Done(), s.Err(), s.Conformity())
	}
	wantObjects(t, s.Objects(), obj{0x00, "Company identification"}, obj{0x01, "Product code XXXXXXXXXXXXXXXX"}, obj{0x02, "V2.11"})
}

func TestReadDeviceIdentificationRequest_codesAndObjectIDs(t *testing.T) {
	for code := range 256 {
		for _, object := range []uint8{0x00, 0x02, 0x06, 0x07, 0x7F, 0x80, 0xFF} {
			req := ReadDeviceIdentificationRequest{Code: ReadDeviceIDCode(code), ObjectID: object}
			valid := code >= 1 && code <= 4

			p, err := req.Encode()

			if !valid {
				if err == nil || !errors.Is(err, ErrFieldValue) || !errors.Is(req.Validate(), ErrFieldValue) {
					t.Errorf("code %#02x: Encode() error = %v, want ErrFieldValue", code, err)
				}
				var pe *ProtocolError
				if errors.As(err, &pe) {
					t.Errorf("code %#02x: request error is a *ProtocolError", code)
				}
				continue
			}
			if got, want := marshalled(t, p, err), []byte{0x2B, 0x0E, byte(code), object}; !bytes.Equal(got, want) {
				t.Errorf("code %#02x object %#02x: request % X, want % X", code, object, got, want)
			}
		}
	}
}

func TestReadDeviceIdentificationRequest_decodeEveryExceptionCode(t *testing.T) {
	for _, code := range []ReadDeviceIDCode{ReadDeviceIDBasic, ReadDeviceIDIndividual} {
		req := ReadDeviceIdentificationRequest{Code: code}
		for ec := range 256 {
			id, devs, err := req.Parse(PDU{Function: 0xAB, Data: []byte{byte(ec)}})

			var ee *ExceptionError
			if id.Objects != nil || devs != nil || !errors.As(err, &ee) || *ee != (ExceptionError{Function: 0x2B, Code: ExceptionCode(ec)}) {
				t.Errorf("code %v exception %#02x: %+v, %v, %v; want only *ExceptionError", code, ec, id, devs, err)
			}
		}
	}
}

func TestReadDeviceIdentificationRequest_malformedResponses(t *testing.T) {
	basic := ReadDeviceIdentificationRequest{Code: ReadDeviceIDBasic}
	individual := ReadDeviceIdentificationRequest{Code: ReadDeviceIDIndividual, ObjectID: 0x04}
	good := devIDResponse(0x01, 0x01, 0x00, 0x00, obj{0x00, "V"}, obj{0x01, "P"}, obj{0x02, "1"})
	with := func(p PDU, i int, b byte) PDU {
		d := slices.Clone(p.Data)
		d[i] = b
		return PDU{Function: p.Function, Data: d}
	}
	cut := func(p PDU, n int) PDU { return PDU{Function: p.Function, Data: p.Data[:n]} }
	tests := []struct {
		name  string
		req   ReadDeviceIdentificationRequest
		resp  PDU
		kind  error
		field string
	}{
		{"answered by Read Holding Registers", basic, response(0x03, 0x02, 0x00, 0x01), ErrFunctionCode, "function code"},
		{"exception response of 3 bytes", basic, response(0xAB, 0x02, 0x00), ErrPDUSize, "exception response PDU"},
		{"no data", basic, response(0x2B), ErrTruncated, "MEI type"},
		{"MEI type 0x0D", basic, with(good, 0, 0x0D), ErrEcho, "MEI type"},
		{"MEI type 0x00", basic, with(good, 0, 0x00), ErrEcho, "MEI type"},
		{"header cut after the MEI type", basic, cut(good, 1), ErrTruncated, "response header"},
		{"header cut before the number of objects", basic, cut(good, 5), ErrTruncated, "response header"},
		{"Read Device ID code 02 for 01", basic, with(good, 1, 0x02), ErrEcho, "Read Device ID code"},
		{"Read Device ID code 04 for 01", basic, with(good, 1, 0x04), ErrEcho, "Read Device ID code"},
		{"conformity level 0x00", basic, with(good, 2, 0x00), ErrFieldValue, "conformity level"},
		{"conformity level 0x04", basic, with(good, 2, 0x04), ErrFieldValue, "conformity level"},
		{"conformity level 0x80", basic, with(good, 2, 0x80), ErrFieldValue, "conformity level"},
		{"conformity level 0x84", basic, with(good, 2, 0x84), ErrFieldValue, "conformity level"},
		{"conformity level 0xFF", basic, with(good, 2, 0xFF), ErrFieldValue, "conformity level"},
		{"More Follows 0x01", basic, with(good, 3, 0x01), ErrFieldValue, "More Follows"},
		{"More Follows 0xFE", basic, with(good, 3, 0xFE), ErrFieldValue, "More Follows"},
		{"number of objects one too high", basic, with(good, 5, 4), ErrTruncated, "object 4 of 4"},
		{"number of objects one too low", basic, with(good, 5, 2), ErrTrailingData, "object list"},
		{"object value cut short", basic, cut(good, len(good.Data)-1), ErrTruncated, "object 3 of 3 (ID 0x02) value"},
		{"object length byte missing", basic, cut(good, len(good.Data)-2), ErrTruncated, "object 3 of 3"},
		{"object ID and length missing", basic, cut(good, len(good.Data)-3), ErrTruncated, "object 3 of 3"},
		{"object length beyond the PDU", basic, with(good, 7, 0xF0), ErrTruncated, "object 1 of 3 (ID 0x00) value"},
		{"trailing byte", basic, PDU{Function: 0x2B, Data: append(slices.Clone(good.Data), 0x00)}, ErrTrailingData, "object list"},
		{"individual access with More Follows 0xFF", individual, devIDResponse(0x04, 0x81, 0xFF, 0x05, obj{0x04, "Name"}), ErrFieldValue, "More Follows"},
		{"individual access with no object", individual, devIDResponse(0x04, 0x81, 0x00, 0x00), ErrFieldValue, "number of objects"},
		{"individual access with two objects", individual, devIDResponse(0x04, 0x81, 0x00, 0x00, obj{0x04, "Name"}, obj{0x05, "Model"}), ErrFieldValue, "number of objects"},
		{"individual access answered with another object", individual, devIDResponse(0x04, 0x81, 0x00, 0x00, obj{0x00, "Vendor"}), ErrEcho, "object ID"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			id, devs, err := tt.req.Parse(tt.resp)

			var pe *ProtocolError
			if !errors.As(err, &pe) || !errors.Is(err, tt.kind) || pe.Field != tt.field {
				t.Fatalf("Parse() error = %v, want a *ProtocolError of kind %v in field %q", err, tt.kind, tt.field)
			}
			if id.Objects != nil || devs != nil || id.Code != 0 || id.Conformity != 0 {
				t.Errorf("Parse() returned %+v, %v together with an error", id, devs)
			}
			if pe.Spec == "" || pe.Detail == "" {
				t.Errorf("error %+v, want a detail and a specification section", pe)
			}
		})
	}
}

func TestReadDeviceIdentificationRequest_individualAccess(t *testing.T) {
	for _, object := range []uint8{0x00, 0x04, 0x07, 0x80, 0xFF} {
		req := ReadDeviceIdentificationRequest{Code: ReadDeviceIDIndividual, ObjectID: object}
		value := fmt.Sprintf("object %#02x", object)

		id, devs, err := req.Parse(devIDResponse(0x04, 0x83, 0x00, 0x00, obj{object, value}))

		if err != nil || devs != nil || id.Code != ReadDeviceIDIndividual || id.Conformity != 0x83 {
			t.Errorf("object %#02x: Parse() = %+v, %v, %v", object, id, devs, err)
		}
		wantObjects(t, id.Objects, obj{object, value})
	}
}

func TestReadDeviceIdentificationRequest_deviations(t *testing.T) {
	tests := []struct {
		name   string
		code   ReadDeviceIDCode
		resp   PDU
		fields []string
	}{
		{"conforming basic response", ReadDeviceIDBasic,
			devIDResponse(0x01, 0x01, 0x00, 0x00, obj{0x00, "V"}, obj{0x01, "P"}, obj{0x02, "1"}), nil},
		{"next object ID set although no more follow", ReadDeviceIDBasic,
			devIDResponse(0x01, 0x01, 0x00, 0x05, obj{0x00, "V"}), []string{"next object ID"}},
		{"regular object in a basic stream", ReadDeviceIDBasic,
			devIDResponse(0x01, 0x83, 0x00, 0x00, obj{0x02, "1"}, obj{0x03, "URL"}), []string{"object 0x03"}},
		{"private object in a regular stream", ReadDeviceIDRegular,
			devIDResponse(0x02, 0x83, 0x00, 0x00, obj{0x06, "App"}, obj{0x80, "x"}), []string{"object 0x80"}},
		{"reserved object 0x7F belongs to the regular category", ReadDeviceIDRegular,
			devIDResponse(0x02, 0x02, 0x00, 0x00, obj{0x7F, "r"}), nil},
		{"regular object from a basic server asked for extended", ReadDeviceIDExtended,
			devIDResponse(0x03, 0x01, 0x00, 0x00, obj{0x04, "Name"}), []string{"object 0x04"}},
		{"extended stream carries every category", ReadDeviceIDExtended,
			devIDResponse(0x03, 0x03, 0x00, 0x00, obj{0x00, "V"}, obj{0x06, "A"}, obj{0x80, "\xff\x00"}, obj{0xFF, "z"}), nil},
		{"non-ASCII VendorName", ReadDeviceIDBasic,
			devIDResponse(0x01, 0x01, 0x00, 0x00, obj{0x00, "Caf\xc3\xa9"}), []string{"object 0x00 (VendorName)"}},
		{"non-ASCII UserApplicationName", ReadDeviceIDRegular,
			devIDResponse(0x02, 0x02, 0x00, 0x00, obj{0x06, "\x80"}), []string{"object 0x06 (UserApplicationName)"}},
		{"individual access from a server claiming stream access only", ReadDeviceIDIndividual,
			devIDResponse(0x04, 0x02, 0x00, 0x00, obj{0x00, "V"}), []string{"conformity level"}},
		{"individual access from a server that supports it", ReadDeviceIDIndividual,
			devIDResponse(0x04, 0x81, 0x00, 0x00, obj{0x00, "V"}), nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := ReadDeviceIdentificationRequest{Code: tt.code}

			id, devs, err := req.Parse(tt.resp)

			if err != nil || id.Objects == nil {
				t.Fatalf("Parse() error = %v, want the response decoded", err)
			}
			if got := deviationFields(devs); !slices.Equal(got, tt.fields) {
				t.Errorf("deviations %v, want fields %q", devs, tt.fields)
			}
			for _, d := range devs {
				if d.Spec != "APP §6.21" || d.Detail == "" {
					t.Errorf("deviation %+v, want a detail and APP §6.21", d)
				}
			}
		})
	}
}

func TestReadDeviceIdentificationRequest_objectsShareNoMemoryWithTheResponse(t *testing.T) {
	resp := devIDResponse(0x01, 0x01, 0x00, 0x00, obj{0x00, "Vendor"}, obj{0x01, ""})
	id, _, err := ReadDeviceIdentificationRequest{Code: ReadDeviceIDBasic}.Parse(resp)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	for i := range resp.Data {
		resp.Data[i] = 0xEE
	}
	wantObjects(t, id.Objects, obj{0x00, "Vendor"}, obj{0x01, ""})
	if id.Objects[1].Value == nil {
		t.Error("an empty object value is nil, want empty")
	}
}

func TestReadDeviceIdentificationRequest_largestResponse(t *testing.T) {
	// The response header takes 7 of the 253 PDU bytes, so one object
	// value can be 244 bytes long (APP §6.21: an object is indivisible and
	// must fit one response).
	value := strings.Repeat("A", MaxPDUSize-7-2)
	resp := devIDResponse(0x03, 0x83, 0x00, 0x00, obj{0x80, value})
	if resp.Size() != MaxPDUSize {
		t.Fatalf("test data: %d bytes", resp.Size())
	}
	id, _, err := ReadDeviceIdentificationRequest{Code: ReadDeviceIDExtended}.Parse(resp)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	wantObjects(t, id.Objects, obj{0x80, value})
}

func TestDeviceIdentificationStream_newRejectsNonStreamCodes(t *testing.T) {
	for code := range 256 {
		s, err := NewDeviceIdentificationStream(ReadDeviceIDCode(code))
		if stream := code >= 1 && code <= 3; stream != (err == nil) || stream != (s != nil) {
			t.Errorf("code %#02x: %v, %v", code, s, err)
		}
		if err != nil && !errors.Is(err, ErrFieldValue) {
			t.Errorf("code %#02x: error %v, want ErrFieldValue", code, err)
		}
	}
}

// runStream adds resps to a new stream of code in order and returns the
// object IDs it requested, the deviation fields per response and the
// first error.
func runStream(t *testing.T, code ReadDeviceIDCode, resps ...PDU) (*DeviceIdentificationStream, []uint8, [][]string, error) {
	t.Helper()
	s, err := NewDeviceIdentificationStream(code)
	if err != nil {
		t.Fatalf("NewDeviceIdentificationStream: %v", err)
	}
	var requested []uint8
	var devs [][]string
	for _, resp := range resps {
		req, ok := s.Request()
		if !ok {
			t.Fatalf("no request after %d responses", len(requested))
		}
		requested = append(requested, req.ObjectID)
		d, err := s.Add(resp)
		if err != nil {
			return s, requested, devs, err
		}
		devs = append(devs, deviationFields(d))
	}
	return s, requested, devs, nil
}

func TestDeviceIdentificationStream_continuation(t *testing.T) {
	s, requested, devs, err := runStream(t, ReadDeviceIDExtended,
		devIDResponse(0x03, 0x83, 0xFF, 0x03, obj{0x00, "V"}, obj{0x01, "P"}, obj{0x02, "1"}),
		devIDResponse(0x03, 0x83, 0xFF, 0x80, obj{0x03, "U"}, obj{0x04, "N"}),
		devIDResponse(0x03, 0x83, 0xFF, 0xF0, obj{0x80, "x"}),
		devIDResponse(0x03, 0x83, 0x00, 0x00, obj{0xF0, "y"}, obj{0xFF, "z"}),
	)

	if err != nil || !s.Done() {
		t.Fatalf("stream error = %v, done %v", err, s.Done())
	}
	if want := []uint8{0x00, 0x03, 0x80, 0xF0}; !slices.Equal(requested, want) {
		t.Errorf("requested object IDs %#02x, want %#02x", requested, want)
	}
	if !slices.EqualFunc(devs, [][]string{nil, nil, nil, nil}, slices.Equal) {
		t.Errorf("deviations %v, want none", devs)
	}
	wantObjects(t, s.Objects(), obj{0x00, "V"}, obj{0x01, "P"}, obj{0x02, "1"}, obj{0x03, "U"}, obj{0x04, "N"},
		obj{0x80, "x"}, obj{0xF0, "y"}, obj{0xFF, "z"})
	if s.Conformity() != 0x83 {
		t.Errorf("conformity %v, want 0x83", s.Conformity())
	}
	if _, err := s.Add(devIDResponse(0x03, 0x83, 0x00, 0x00)); err == nil {
		t.Error("Add after the stream completed succeeded")
	}
}

func TestDeviceIdentificationStream_loopGuard(t *testing.T) {
	tests := []struct {
		name  string
		resps []PDU
		want  []uint8 // object IDs requested before the error
	}{
		{"next object ID 0 in the first response", []PDU{
			devIDResponse(0x01, 0x01, 0xFF, 0x00, obj{0x00, "V"}),
		}, []uint8{0x00}},
		{"next object ID repeats the last request", []PDU{
			devIDResponse(0x01, 0x01, 0xFF, 0x01, obj{0x00, "V"}),
			devIDResponse(0x01, 0x01, 0xFF, 0x01),
		}, []uint8{0x00, 0x01}},
		{"server restarts at object 0 and names the same next object again", []PDU{
			devIDResponse(0x02, 0x02, 0xFF, 0x02, obj{0x00, "V"}, obj{0x01, "P"}),
			devIDResponse(0x02, 0x02, 0xFF, 0x02, obj{0x00, "V"}, obj{0x01, "P"}),
		}, []uint8{0x00, 0x02}},
		{"next object ID goes back to an earlier request", []PDU{
			devIDResponse(0x03, 0x03, 0xFF, 0x80, obj{0x00, "V"}),
			devIDResponse(0x03, 0x03, 0xFF, 0x90, obj{0x80, "a"}),
			devIDResponse(0x03, 0x03, 0xFF, 0x80, obj{0x90, "b"}),
		}, []uint8{0x00, 0x80, 0x90}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, requested, _, err := runStream(t, ReadDeviceIDCode(tt.resps[0].Data[1]), tt.resps...)

			var pe *ProtocolError
			if !errors.As(err, &pe) || !errors.Is(err, ErrFieldValue) || pe.Field != "next object ID" {
				t.Fatalf("error = %v, want a *ProtocolError of kind ErrFieldValue for the next object ID", err)
			}
			if !slices.Equal(requested, tt.want) {
				t.Errorf("requested %#02x, want %#02x", requested, tt.want)
			}
			if _, ok := s.Request(); ok || s.Done() || s.Objects() != nil || s.Err() != err {
				t.Errorf("after the loop guard: more requests %v, done %v, objects %v, Err %v", ok, s.Done(), s.Objects(), s.Err())
			}
			if _, err := s.Add(devIDResponse(0x01, 0x01, 0x00, 0x00)); err == nil {
				t.Error("Add after the loop guard succeeded")
			}
		})
	}
}

func TestDeviceIdentificationStream_atMost256Transactions(t *testing.T) {
	// A server that names every object ID once as the next one and then
	// object 0 again: the 256th response is the last that can be taken.
	s, err := NewDeviceIdentificationStream(ReadDeviceIDExtended)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for {
		req, ok := s.Request()
		if !ok {
			break
		}
		n++
		if n > 256 {
			t.Fatal("more than 256 requests")
		}
		next := req.ObjectID + 1 // wraps to 0 after 0xFF
		if _, err := s.Add(devIDResponse(0x03, 0x83, 0xFF, next)); err != nil {
			if n != 256 || !errors.Is(err, ErrFieldValue) {
				t.Fatalf("transaction %d: error %v, want the loop guard at transaction 256", n, err)
			}
		}
	}
	if n != 256 {
		t.Errorf("%d transactions, want 256", n)
	}
}

func TestDeviceIdentificationStream_parseErrorEndsTheStream(t *testing.T) {
	s, _, _, err := runStream(t, ReadDeviceIDBasic,
		devIDResponse(0x01, 0x01, 0xFF, 0x02, obj{0x00, "V"}, obj{0x01, "P"}),
		devIDResponse(0x02, 0x01, 0x00, 0x00, obj{0x02, "1"}),
	)
	if !errors.Is(err, ErrEcho) {
		t.Fatalf("error = %v, want ErrEcho for the Read Device ID code", err)
	}
	if _, ok := s.Request(); ok || s.Objects() != nil || s.Done() || s.Err() != err {
		t.Errorf("after the error: more requests %v, objects %v, done %v, Err %v", ok, s.Objects(), s.Done(), s.Err())
	}

	ex, _, _, err := runStream(t, ReadDeviceIDRegular, response(0xAB, 0x03))
	var ee *ExceptionError
	if !errors.As(err, &ee) || ee.Code != IllegalDataValue || ex.Err() != err {
		t.Errorf("exception: error = %v, want *ExceptionError 03 that ends the stream", err)
	}
}

func TestDeviceIdentificationStream_deviations(t *testing.T) {
	tests := []struct {
		name  string
		code  ReadDeviceIDCode
		resps []PDU
		want  [][]string
	}{
		{"mandatory basic objects missing", ReadDeviceIDBasic, []PDU{
			devIDResponse(0x01, 0x01, 0x00, 0x00, obj{0x00, "V"}),
		}, [][]string{{"basic device identification"}}},
		{"no object at all", ReadDeviceIDRegular, []PDU{
			devIDResponse(0x02, 0x02, 0x00, 0x00),
		}, [][]string{{"basic device identification"}}},
		{"an object received twice", ReadDeviceIDBasic, []PDU{
			devIDResponse(0x01, 0x01, 0xFF, 0x01, obj{0x00, "V"}),
			devIDResponse(0x01, 0x01, 0x00, 0x00, obj{0x00, "V"}, obj{0x01, "P"}, obj{0x02, "1"}),
		}, [][]string{nil, {"object 0x00"}}},
		{"an object twice in one response", ReadDeviceIDExtended, []PDU{
			devIDResponse(0x03, 0x83, 0x00, 0x00, obj{0x00, "V"}, obj{0x01, "P"}, obj{0x02, "1"}, obj{0x80, "a"}, obj{0x80, "b"}),
		}, [][]string{{"object 0x80"}}},
		{"conformity level changes within the stream", ReadDeviceIDBasic, []PDU{
			devIDResponse(0x01, 0x01, 0xFF, 0x02, obj{0x00, "V"}, obj{0x01, "P"}),
			devIDResponse(0x01, 0x81, 0x00, 0x00, obj{0x02, "1"}),
		}, [][]string{nil, {"conformity level"}}},
		{"response deviations are passed on", ReadDeviceIDBasic, []PDU{
			devIDResponse(0x01, 0x01, 0x00, 0x07, obj{0x00, "V"}, obj{0x01, "P"}, obj{0x02, "1"}),
		}, [][]string{{"next object ID"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, _, devs, err := runStream(t, tt.code, tt.resps...)

			if err != nil || !s.Done() {
				t.Fatalf("stream error = %v, done %v", err, s.Done())
			}
			if !slices.EqualFunc(devs, tt.want, slices.Equal) {
				t.Errorf("deviations per response %q, want %q", devs, tt.want)
			}
		})
	}
	s, _, _, _ := runStream(t, ReadDeviceIDRegular, devIDResponse(0x02, 0x02, 0x00, 0x00))
	if got := s.Objects(); got == nil || len(got) != 0 {
		t.Errorf("objects of an empty stream = %#v, want empty, not nil", got)
	}
}

func TestDeviceIdentificationStream_namesEachMissingBasicObject(t *testing.T) {
	// APP §6.21: VendorName, ProductCode and MajorMinorRevision are
	// mandatory. Every subset of them is sent; the deviation must name
	// exactly the ones left out.
	names := []string{"0x00 (VendorName)", "0x01 (ProductCode)", "0x02 (MajorMinorRevision)"}
	for present := range 8 {
		var objs []obj
		var missing []string
		for id := range 3 {
			if present&(1<<id) != 0 {
				objs = append(objs, obj{byte(id), "x"})
			} else {
				missing = append(missing, names[id])
			}
		}
		s, err := NewDeviceIdentificationStream(ReadDeviceIDBasic)
		if err != nil {
			t.Fatal(err)
		}

		devs, err := s.Add(devIDResponse(0x01, 0x01, 0x00, 0x00, objs...))

		if err != nil {
			t.Fatalf("present %03b: %v", present, err)
		}
		if missing == nil {
			if devs != nil {
				t.Errorf("all basic objects present: deviations %v, want none", devs)
			}
			continue
		}
		want := "mandatory objects missing from the stream: " + strings.Join(missing, ", ")
		if len(devs) != 1 || devs[0].Field != "basic device identification" || devs[0].Detail != want {
			t.Errorf("present %03b: deviations %v, want one with detail %q", present, devs, want)
		}
	}
}

func TestDeviceObjectCatalogue(t *testing.T) {
	// APP §6.21, table of object IDs.
	names := map[uint8]string{
		0x00: "VendorName", 0x01: "ProductCode", 0x02: "MajorMinorRevision", 0x03: "VendorUrl",
		0x04: "ProductName", 0x05: "ModelName", 0x06: "UserApplicationName",
	}
	for i := range 256 {
		id := uint8(i)
		wantName, wantCategory := names[id], ReadDeviceIDRegular
		switch {
		case id >= 0x07 && id <= 0x7F:
			wantName = "reserved"
		case id >= 0x80:
			wantName, wantCategory = "private", ReadDeviceIDExtended
		}
		if id <= 0x02 {
			wantCategory = ReadDeviceIDBasic
		}
		if got := DeviceObjectName(id); got != wantName {
			t.Errorf("DeviceObjectName(%#02x) = %q, want %q", id, got, wantName)
		}
		if got := DeviceObjectCategory(id); got != wantCategory {
			t.Errorf("DeviceObjectCategory(%#02x) = %v, want %v", id, got, wantCategory)
		}
	}
}

func TestConformityLevel(t *testing.T) {
	// APP §6.21: 0x01–0x03 stream access only, 0x81–0x83 also individual
	// access.
	for i := range 256 {
		l := ConformityLevel(i)
		valid := i >= 0x01 && i <= 0x03 || i >= 0x81 && i <= 0x83
		if l.Valid() != valid {
			t.Errorf("ConformityLevel(%#02x).Valid() = %v, want %v", i, l.Valid(), valid)
		}
		if !valid {
			if s := l.String(); !strings.Contains(s, "undefined") {
				t.Errorf("String() = %q for an undefined level", s)
			}
			continue
		}
		if got, want := l.Category(), ReadDeviceIDCode(i&0x7F); got != want {
			t.Errorf("ConformityLevel(%#02x).Category() = %v, want %v", i, got, want)
		}
		if got, want := l.IndividualAccess(), i >= 0x80; got != want {
			t.Errorf("ConformityLevel(%#02x).IndividualAccess() = %v, want %v", i, got, want)
		}
	}
	if got, want := ConformityLevel(0x82).String(), "regular identification, stream and individual access (0x82)"; got != want {
		t.Errorf("String() = %q, want %q", got, want)
	}
	if got, want := ConformityLevel(0x01).String(), "basic identification, stream access only (0x01)"; got != want {
		t.Errorf("String() = %q, want %q", got, want)
	}
}

func TestReadDeviceIDCode_String(t *testing.T) {
	want := map[ReadDeviceIDCode]string{1: "basic", 2: "regular", 3: "extended", 4: "individual", 0: "ReadDeviceIDCode(0x00)", 5: "ReadDeviceIDCode(0x05)"}
	for c, s := range want {
		if c.String() != s || c.Stream() != (c >= 1 && c <= 3) {
			t.Errorf("%d: String() = %q, Stream() = %v; want %q", c, c.String(), c.Stream(), s)
		}
	}
	// APP §6.19, §6.21.
	if EncapsulatedInterfaceTransport != 0x2B || MEIReadDeviceIdentification != 0x0E || MEICANopenGeneralReference != 0x0D {
		t.Error("function code or MEI types differ from APP §6.19–§6.21")
	}
}
