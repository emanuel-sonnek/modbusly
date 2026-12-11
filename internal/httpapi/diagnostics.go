package httpapi

import (
	"context"
	"encoding/hex"
	"errors"
	"net/http"
	"strconv"

	"github.com/emanuel-sonnek/modbusly/internal/modbus"
	"github.com/emanuel-sonnek/modbusly/internal/modbus/client"
	"github.com/emanuel-sonnek/modbusly/internal/modbus/inspect"
	"github.com/emanuel-sonnek/modbusly/internal/problem"
	"github.com/emanuel-sonnek/modbusly/internal/session"
)

// deviceIdentification answers POST /api/v1/connections/{id}/device-identification:
// a Read Device Identification access (0x2B / 0x0E, APP §6.21). It is a
// read, so it needs no write mode. As for reads, the answer is 200 once
// the request reached the Modbus client.
func (a *api) deviceIdentification(w http.ResponseWriter, r *http.Request) {
	var req deviceIDRequestDTO
	if !decode(w, r, &req) {
		return
	}
	code, ok := requiredInt(w, "readDeviceIdCode", req.ReadDeviceIDCode, 1, 4, "1 (basic), 2 (regular), 3 (extended) or 4 (one object)")
	if !ok {
		return
	}
	object := 0
	if code == int(modbus.ReadDeviceIDIndividual) {
		if object, ok = requiredInt(w, "objectId", req.ObjectID, 0, 255, "0 to 255"); !ok {
			return
		}
	} else if req.ObjectID != nil {
		outOfRange(w, "objectId", "absent: a stream access (codes 1 to 3) starts at object 0")
		return
	}
	res, err := a.sessions.ReadDeviceIdentification(r.Context(), owner(r), r.PathValue("id"), session.DeviceIDRequest{
		Code:     modbus.ReadDeviceIDCode(code),
		ObjectID: uint8(object),
	})
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, newDeviceIDResponseDTO(res))
}

func (a *api) history(w http.ResponseWriter, r *http.Request) {
	h, err := a.sessions.History(owner(r), r.PathValue("id"))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	d := historyDTO{Trace: h.Trace, Size: h.Size, Dropped: h.Dropped, Entries: make([]historyEntryDTO, 0, len(h.Entries))}
	for _, e := range h.Entries {
		d.Entries = append(d.Entries, newHistoryEntryDTO(e, false))
	}
	writeJSON(w, http.StatusOK, d)
}

// historyEntry answers GET /api/v1/connections/{id}/history/{seq}: the
// entry with its frames annotated field by field.
func (a *api) historyEntry(w http.ResponseWriter, r *http.Request) {
	seq, err := strconv.ParseUint(r.PathValue("seq"), 10, 64)
	if err != nil {
		problem.Write(w, http.StatusNotFound, "history_entry_not_found", "no history entry with this ID on this connection")
		return
	}
	e, err := a.sessions.HistoryEntry(owner(r), r.PathValue("id"), seq)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, newHistoryEntryDTO(e, true))
}

func (a *api) clearHistory(w http.ResponseWriter, r *http.Request) {
	if err := a.sessions.ClearHistory(owner(r), r.PathValue("id")); err != nil {
		a.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type deviceIDRequestDTO struct {
	ReadDeviceIDCode *int `json:"readDeviceIdCode"`
	ObjectID         *int `json:"objectId"`
}

type conformityDTO struct {
	Level            int    `json:"level"`
	Category         string `json:"category"`
	IndividualAccess bool   `json:"individualAccess"`
}

type deviceObjectDTO struct {
	ID       int    `json:"id"`
	Name     string `json:"name"`
	Category string `json:"category"`
	Hex      string `json:"hex"`
	// Text is the value if every byte is printable ASCII, else null.
	Text *string `json:"text"`
}

type deviceIDResponseDTO struct {
	ReadDeviceIDCode int               `json:"readDeviceIdCode"`
	ObjectID         *int              `json:"objectId"`
	Conformity       *conformityDTO    `json:"conformity"`
	Objects          []deviceObjectDTO `json:"objects"`
	Error            *errorDTO         `json:"error"`
	Transactions     []transactionDTO  `json:"transactions"`
	Deviations       []deviationDTO    `json:"deviations"`
	HistoryID        uint64            `json:"historyId"`
}

func newDeviceIDResponseDTO(res session.DeviceIDResult) deviceIDResponseDTO {
	d := deviceIDResponseDTO{
		ReadDeviceIDCode: int(res.Request.Code),
		Error:            newErrorDTO(res.Err),
		Transactions:     make([]transactionDTO, 0, len(res.Transactions)),
		Deviations:       []deviationDTO{},
		HistoryID:        res.HistoryID,
	}
	if res.Request.Code == modbus.ReadDeviceIDIndividual {
		id := int(res.Request.ObjectID)
		d.ObjectID = &id
	}
	for _, t := range res.Transactions {
		d.Transactions = append(d.Transactions, newTransactionDTO(t))
		d.Deviations = append(d.Deviations, newDeviationDTOs(t.Deviations)...)
	}
	if res.Err != nil {
		return d
	}
	l := res.Conformity
	d.Conformity = &conformityDTO{Level: int(l), Category: l.Category().String(), IndividualAccess: l.IndividualAccess()}
	d.Objects = make([]deviceObjectDTO, 0, len(res.Objects))
	for _, o := range res.Objects {
		d.Objects = append(d.Objects, deviceObjectDTO{
			ID:       int(o.ID),
			Name:     modbus.DeviceObjectName(o.ID),
			Category: modbus.DeviceObjectCategory(o.ID).String(),
			Hex:      hex.EncodeToString(o.Value),
			Text:     printableASCII(o.Value),
		})
	}
	return d
}

// printableASCII returns b as text if every byte is printable ASCII, which
// is what APP §6.21 types objects 0x00–0x06 as. Anything else is shown only
// as hexadecimal, so that device bytes never reach the page as control
// characters.
func printableASCII(b []byte) *string {
	for _, c := range b {
		if c < 0x20 || c > 0x7E {
			return nil
		}
	}
	s := string(b)
	return &s
}

type historyDTO struct {
	Trace   bool              `json:"trace"`
	Size    int               `json:"size"`
	Dropped uint64            `json:"dropped"`
	Entries []historyEntryDTO `json:"entries"`
}

type historyEntryDTO struct {
	ID               uint64                  `json:"id"`
	Kind             string                  `json:"kind"`
	At               string                  `json:"at"`
	DurationMicros   int64                   `json:"durationMicros"`
	FunctionCode     *int                    `json:"functionCode"`
	FunctionName     *string                 `json:"functionName"`
	Address          *int                    `json:"address"`
	Quantity         *int                    `json:"quantity"`
	ReadDeviceIDCode *int                    `json:"readDeviceIdCode"`
	ObjectID         *int                    `json:"objectId"`
	Outcome          *string                 `json:"outcome"`
	Error            *errorDTO               `json:"error"`
	Traced           bool                    `json:"traced"`
	Omitted          int                     `json:"omittedTransactions"`
	Transactions     []historyTransactionDTO `json:"transactions"`
	SettingsChange   *settingsChangeDTO      `json:"settingsChange"`
}

// settingsChangeDTO is what a settingsChanged entry changed.
type settingsChangeDTO struct {
	From           endpointDTO `json:"from"`
	To             endpointDTO `json:"to"`
	WriteModeReset bool        `json:"writeModeReset"`
}

type endpointDTO struct {
	Host   string `json:"host"`
	Port   int    `json:"port"`
	UnitID int    `json:"unitId"`
}

func newEndpointDTO(e session.Endpoint) endpointDTO {
	return endpointDTO{Host: e.Host, Port: int(e.Port), UnitID: int(e.UnitID)}
}

type historyTransactionDTO struct {
	Sent            bool    `json:"sent"`
	TransactionID   *int    `json:"transactionId"`
	UnitID          *int    `json:"unitId"`
	SentAt          *string `json:"sentAt"`
	ReceivedAt      *string `json:"receivedAt"`
	RoundTripMicros *int64  `json:"roundTripMicros"`
	// The frames and their annotated fields, only in the answer for one
	// entry: the list is refreshed every few seconds and needs neither.
	Request        *string        `json:"request"`
	Response       *string        `json:"response"`
	Deviations     []deviationDTO `json:"deviations"`
	RequestFields  []fieldDTO     `json:"requestFields,omitempty"`
	ResponseFields []fieldDTO     `json:"responseFields,omitempty"`
}

type fieldDTO struct {
	Offset  int     `json:"offset"`
	Length  int     `json:"length"`
	Name    string  `json:"name"`
	Value   string  `json:"value"`
	Spec    string  `json:"spec"`
	Problem *string `json:"problem"`
}

func intPtr(v int) *int { return &v }

// newHistoryEntryDTO converts e; with detail, it carries the frames and
// their annotated fields.
func newHistoryEntryDTO(e session.HistoryEntry, detail bool) historyEntryDTO {
	d := historyEntryDTO{
		ID:             e.Seq,
		Kind:           e.Kind.String(),
		At:             timestamp(e.At),
		DurationMicros: e.Duration.Microseconds(),
		Traced:         e.Traced,
		Omitted:        e.Omitted,
		Transactions:   make([]historyTransactionDTO, 0, len(e.Transactions)),
	}
	switch e.Kind {
	case session.OpRead, session.OpWrite, session.OpDeviceIdentification:
		name := e.Function.Name()
		d.FunctionCode, d.FunctionName = intPtr(int(e.Function)), &name
		d.Error = newErrorDTO(e.Err)
	default:
		d.Error = newConnectionErrorDTO(e.Kind, e.Err)
	}
	switch e.Kind {
	case session.OpRead, session.OpWrite:
		d.Address, d.Quantity = intPtr(int(e.Address)), intPtr(int(e.Quantity))
	case session.OpDeviceIdentification:
		d.ReadDeviceIDCode = intPtr(int(e.DeviceIDCode))
		if e.DeviceIDCode == modbus.ReadDeviceIDIndividual {
			d.ObjectID = intPtr(int(e.ObjectID))
		}
	}
	if e.Kind == session.OpWrite {
		o := outcomeName(e.Outcome)
		d.Outcome = &o
	}
	if e.Change != nil {
		d.SettingsChange = &settingsChangeDTO{From: newEndpointDTO(e.Change.From), To: newEndpointDTO(e.Change.To), WriteModeReset: e.Change.WriteModeReset}
	}
	var annotated []session.FrameFields
	if detail {
		annotated = e.Fields()
	}
	for i, x := range e.Transactions {
		t := historyTransactionDTO{Sent: x.Sent, Deviations: newDeviationDTOs(x.Deviations)}
		if x.Sent {
			t.TransactionID, t.UnitID = intPtr(int(x.TransactionID)), intPtr(int(x.UnitID))
			s := timestamp(x.SentAt)
			t.SentAt = &s
		}
		if !x.ReceivedAt.IsZero() {
			s := timestamp(x.ReceivedAt)
			t.ReceivedAt = &s
			rt := x.RoundTrip().Microseconds()
			t.RoundTripMicros = &rt
		}
		if detail {
			t.Request, t.Response = hexOrNil(x.Request), hexOrNil(x.Response)
			t.RequestFields, t.ResponseFields = newFieldDTOs(annotated[i].Request), newFieldDTOs(annotated[i].Response)
		}
		d.Transactions = append(d.Transactions, t)
	}
	return d
}

func hexOrNil(b []byte) *string {
	if b == nil {
		return nil
	}
	s := hex.EncodeToString(b)
	return &s
}

func newFieldDTOs(fs []inspect.Field) []fieldDTO {
	out := make([]fieldDTO, 0, len(fs))
	for _, f := range fs {
		d := fieldDTO{Offset: f.Offset, Length: f.Length, Name: f.Name, Value: f.Value, Spec: f.Spec}
		if f.Problem != "" {
			d.Problem = &f.Problem
		}
		out = append(out, d)
	}
	return out
}

// newConnectionErrorDTO classifies the error of a connection event:
// connect_timeout, connect_failed, closed and cancelled for connection
// attempts, connection_lost for a loss. Nothing is sent in any of them.
func newConnectionErrorDTO(kind session.OperationKind, err error) *errorDTO {
	if err == nil {
		return nil
	}
	d := &errorDTO{Code: "connect_failed", Message: err.Error()}
	switch {
	case kind == session.OpConnectionLost:
		d.Code = "connection_lost"
	case errors.Is(err, client.ErrConnectTimeout):
		d.Code = "connect_timeout"
	case errors.Is(err, client.ErrClosed):
		d.Code = "closed"
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		d.Code = "cancelled"
	}
	return d
}
