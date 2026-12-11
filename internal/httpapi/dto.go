package httpapi

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"github.com/emanuel-sonnek/modbusly/internal/modbus"
	"github.com/emanuel-sonnek/modbusly/internal/modbus/client"
	"github.com/emanuel-sonnek/modbusly/internal/modbus/mbap"
	"github.com/emanuel-sonnek/modbusly/internal/session"
	"github.com/emanuel-sonnek/modbusly/internal/values"
)

// JSON shapes of the API (docs/api.md). Requests use pointers so that a
// missing field can be told from a zero value.

type statusDTO struct {
	Version string     `json:"version"`
	Exposed bool       `json:"exposed"`
	Session sessionDTO `json:"session"`
	Limits  limitsDTO  `json:"limits"`
}

type sessionDTO struct {
	ExpiresAt          string `json:"expiresAt"`
	IdleTimeoutSeconds int    `json:"idleTimeoutSeconds"`
}

type limitsDTO struct {
	MaxConnections     int `json:"maxConnections"`
	JournalSize        int `json:"journalSize"`
	HistorySize        int `json:"historySize"`
	MaxBodyBytes       int `json:"maxBodyBytes"`
	MaxRequestIDLength int `json:"maxRequestIdLength"`
	RecentConnections  int `json:"recentConnections"`
	MaxDevices         int `json:"maxDevices"`
	MaxReads           int `json:"maxReads"`
}

type openRequest struct {
	Name              *string `json:"name"`
	DeviceID          *string `json:"deviceId"`
	Host              *string `json:"host"`
	Port              *int    `json:"port"`
	UnitID            *int    `json:"unitId"`
	ConnectTimeoutMs  *int    `json:"connectTimeoutMs"`
	ResponseTimeoutMs *int    `json:"responseTimeoutMs"`
	WriteMode         *string `json:"writeMode"`
}

type patchRequest struct {
	WriteMode *string `json:"writeMode"`
	Trace     *bool   `json:"trace"`
	// The connection's settings; any of them reconnects with the new
	// settings (UpdateSettings), a missing one keeps its value.
	Name              *string `json:"name"`
	Host              *string `json:"host"`
	Port              *int    `json:"port"`
	UnitID            *int    `json:"unitId"`
	ConnectTimeoutMs  *int    `json:"connectTimeoutMs"`
	ResponseTimeoutMs *int    `json:"responseTimeoutMs"`
	// DeviceID is raw so that null (no device) differs from a missing field.
	DeviceID json.RawMessage `json:"deviceId"`
	// Reads replaces the connection's own saved reads; nil if missing.
	Reads *[]readRequestEntry `json:"reads"`
}

type connectionDTO struct {
	ID                 string    `json:"id"`
	Name               *string   `json:"name"`
	DeviceID           *string   `json:"deviceId"`
	Host               string    `json:"host"`
	Port               int       `json:"port"`
	UnitID             int       `json:"unitId"`
	ConnectTimeoutMs   int64     `json:"connectTimeoutMs"`
	ResponseTimeoutMs  int64     `json:"responseTimeoutMs"`
	Reads              []readDTO `json:"reads"`
	WriteMode          string    `json:"writeMode"`
	Trace              bool      `json:"trace"`
	State              string    `json:"state"`
	Responding         bool      `json:"responding"`
	LastError          *string   `json:"lastError"`
	DiscardedResponses uint64    `json:"discardedResponses"`
	CreatedAt          string    `json:"createdAt"`
}

func newConnectionDTO(info session.Info) connectionDTO {
	s := info.Settings
	d := connectionDTO{
		ID:                 info.ID,
		Name:               optional(s.Name),
		DeviceID:           optional(s.DeviceID),
		Host:               s.Host,
		Port:               int(s.Port),
		UnitID:             int(s.UnitID),
		ConnectTimeoutMs:   s.DialTimeout.Milliseconds(),
		ResponseTimeoutMs:  s.ResponseTimeout.Milliseconds(),
		Reads:              newReadDTOs(info.Reads),
		WriteMode:          info.WriteMode.String(),
		Trace:              info.Trace,
		State:              info.Status.State.String(),
		Responding:         info.Status.Responding,
		DiscardedResponses: info.Status.Discarded,
		CreatedAt:          timestamp(info.Created),
	}
	if info.Status.Err != nil {
		msg := info.Status.Err.Error()
		d.LastError = &msg
	}
	return d
}

type readRequestDTO struct {
	FunctionCode *int `json:"functionCode"`
	Address      *int `json:"address"`
	Quantity     *int `json:"quantity"`
}

type readResponseDTO struct {
	FunctionCode int            `json:"functionCode"`
	Address      int            `json:"address"`
	Quantity     int            `json:"quantity"`
	Bits         []bool         `json:"bits,omitempty"`
	Registers    []uint16       `json:"registers,omitempty"`
	Text         *readTextDTO   `json:"text,omitempty"`
	Error        *errorDTO      `json:"error"`
	Transaction  transactionDTO `json:"transaction"`
	Deviations   []deviationDTO `json:"deviations"`
	HistoryID    uint64         `json:"historyId"`
}

// readTextDTO carries both byte orders, so that switching between them
// sends no Modbus request.
type readTextDTO struct {
	HighByteFirst textDTO `json:"highByteFirst"`
	LowByteFirst  textDTO `json:"lowByteFirst"`
}

type textDTO struct {
	Registers []string `json:"registers"`
	Combined  string   `json:"combined"`
}

func newReadTextDTO(registers []uint16) *readTextDTO {
	if registers == nil {
		return nil
	}
	high, low := values.DecodeText(registers, values.HighByteFirst), values.DecodeText(registers, values.LowByteFirst)
	return &readTextDTO{
		HighByteFirst: textDTO{Registers: high.Registers, Combined: high.Combined},
		LowByteFirst:  textDTO{Registers: low.Registers, Combined: low.Combined},
	}
}

type writeRequestDTO struct {
	RequestID    *string `json:"requestId"`
	FunctionCode *int    `json:"functionCode"`
	Address      *int    `json:"address"`
	Coils        []bool  `json:"coils"`
	Registers    []int   `json:"registers"`
}

type writeResultDTO struct {
	RequestID    string         `json:"requestId"`
	FunctionCode int            `json:"functionCode"`
	Address      int            `json:"address"`
	Coils        []bool         `json:"coils,omitempty"`
	Registers    []uint16       `json:"registers,omitempty"`
	At           string         `json:"at"`
	Outcome      string         `json:"outcome"`
	Replayed     bool           `json:"replayed"`
	Error        *errorDTO      `json:"error"`
	Transaction  transactionDTO `json:"transaction"`
	Deviations   []deviationDTO `json:"deviations"`
	HistoryID    uint64         `json:"historyId"`
}

func newWriteResultDTO(res session.WriteResult) writeResultDTO {
	req := res.Request
	return writeResultDTO{
		RequestID:    req.RequestID,
		FunctionCode: int(req.Function),
		Address:      int(req.Address),
		Coils:        req.Coils,
		Registers:    req.Registers,
		At:           timestamp(res.At),
		Outcome:      outcomeName(res.Outcome),
		Replayed:     res.Replayed,
		Error:        newErrorDTO(res.Err),
		Transaction:  newTransactionDTO(res.Result),
		Deviations:   newDeviationDTOs(res.Result.Deviations),
		HistoryID:    res.HistoryID,
	}
}

// outcomeName is the JSON name of a write outcome (GLOSSARY.md).
func outcomeName(o client.WriteOutcome) string {
	switch o {
	case client.OutcomeNotSent:
		return "notSent"
	case client.OutcomeConfirmed:
		return "confirmed"
	case client.OutcomeRejected:
		return "rejected"
	case client.OutcomeAccepted:
		return "accepted"
	}
	return "unknown"
}

// transactionDTO shows a transaction as it happened on the wire. ADUs are
// hexadecimal strings; fields of what did not happen are null.
type transactionDTO struct {
	Sent             bool    `json:"sent"`
	TransactionID    *int    `json:"transactionId"`
	UnitID           *int    `json:"unitId"`
	Request          *string `json:"request"`
	Response         *string `json:"response"`
	SentAt           *string `json:"sentAt"`
	ReceivedAt       *string `json:"receivedAt"`
	RoundTripMicros  *int64  `json:"roundTripMicros"`
	ResponseFunction *int    `json:"responseFunctionCode"`
}

func newTransactionDTO(r client.Result) transactionDTO {
	d := transactionDTO{Sent: !r.SentAt.IsZero()}
	if d.Sent {
		id, unit := int(r.Request.TransactionID), int(r.Request.UnitID)
		d.TransactionID, d.UnitID = &id, &unit
		d.Request = aduHex(r.Request)
		t := timestamp(r.SentAt)
		d.SentAt = &t
	}
	if !r.ReceivedAt.IsZero() {
		d.Response = aduHex(r.Response)
		t := timestamp(r.ReceivedAt)
		d.ReceivedAt = &t
		rt := r.RoundTrip().Microseconds()
		d.RoundTripMicros = &rt
		if len(r.Response.PDU) > 0 {
			fc := int(r.Response.PDU[0])
			d.ResponseFunction = &fc
		}
	}
	return d
}

func aduHex(a mbap.ADU) *string {
	b, err := a.MarshalBinary()
	if err != nil {
		return nil
	}
	s := hex.EncodeToString(b)
	return &s
}

type deviationDTO struct {
	Field  string `json:"field"`
	Detail string `json:"detail"`
	Spec   string `json:"spec"`
}

func newDeviationDTOs(ds []modbus.ProtocolDeviation) []deviationDTO {
	out := make([]deviationDTO, 0, len(ds))
	for _, d := range ds {
		out = append(out, deviationDTO{Field: d.Field, Detail: d.Detail, Spec: d.Spec})
	}
	return out
}

// errorDTO classifies the error of a transaction (docs/api.md, "Modbus
// errors").
type errorDTO struct {
	Code          string  `json:"code"`
	Message       string  `json:"message"`
	Sent          bool    `json:"sent"`
	ExceptionCode *int    `json:"exceptionCode,omitempty"`
	ExceptionName *string `json:"exceptionName,omitempty"`
	Spec          *string `json:"spec,omitempty"`
}

func newErrorDTO(err error) *errorDTO {
	if err == nil {
		return nil
	}
	d := &errorDTO{Code: "transport_error", Message: err.Error()}
	var te *client.TransactionError
	if errors.As(err, &te) {
		d.Sent = te.Sent
	}
	var ee *modbus.ExceptionError
	var pe *modbus.ProtocolError
	switch {
	case errors.As(err, &ee):
		d.Code = "exception"
		code, name := int(ee.Code), ee.Code.String()
		d.ExceptionCode, d.ExceptionName = &code, &name
	case errors.As(err, &pe):
		d.Code = "protocol_error"
		d.Spec = &pe.Spec
	case errors.Is(err, client.ErrTimeout):
		d.Code = "timeout"
	case errors.Is(err, client.ErrNotConnected):
		d.Code = "not_connected"
	case errors.Is(err, client.ErrConnectionLost):
		d.Code = "connection_lost"
	case errors.Is(err, client.ErrClosed):
		d.Code = "closed"
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		d.Code = "cancelled"
	}
	return d
}

type journalDTO struct {
	Entries []writeResultDTO `json:"entries"`
}

type connectionListDTO struct {
	Connections []connectionDTO `json:"connections"`
}

// timestamp formats t in RFC 3339 UTC with milliseconds.
func timestamp(t time.Time) string {
	return t.UTC().Format("2006-01-02T15:04:05.000Z07:00")
}
