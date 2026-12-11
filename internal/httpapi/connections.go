package httpapi

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/emanuel-sonnek/modbusly/internal/device"
	"github.com/emanuel-sonnek/modbusly/internal/modbus"
	"github.com/emanuel-sonnek/modbusly/internal/problem"
	"github.com/emanuel-sonnek/modbusly/internal/session"
)

// required sends the problem response for a missing field.
func required(w http.ResponseWriter, field string) {
	problem.WriteDetails(w, problem.Details{Status: http.StatusBadRequest, Code: "missing_field", Field: field, Detail: "this field is required"})
}

// outOfRange sends the problem response for a number outside its range.
func outOfRange(w http.ResponseWriter, field, want string) {
	problem.WriteDetails(w, problem.Details{Status: http.StatusBadRequest, Code: "invalid_field", Field: field, Detail: "must be " + want})
}

// intField checks an optional integer field against lo..hi; a missing
// field yields def. On failure it has written the problem response.
func intField(w http.ResponseWriter, field string, v *int, def, lo, hi int, want string) (int, bool) {
	if v == nil {
		return def, true
	}
	if *v < lo || *v > hi {
		outOfRange(w, field, want)
		return 0, false
	}
	return *v, true
}

// requiredInt checks a required integer field against lo..hi.
func requiredInt(w http.ResponseWriter, field string, v *int, lo, hi int, want string) (int, bool) {
	if v == nil {
		required(w, field)
		return 0, false
	}
	return intField(w, field, v, 0, lo, hi, want)
}

// parseWriteMode parses the JSON name of a write mode.
func parseWriteMode(w http.ResponseWriter, v string) (session.WriteMode, bool) {
	switch v {
	case "readOnly":
		return session.ReadOnly, true
	case "enabled":
		return session.WritesEnabled, true
	}
	outOfRange(w, "writeMode", `"readOnly" or "enabled"`)
	return 0, false
}

// timeoutField converts an optional timeout in milliseconds; 0 or a
// missing field means the client's default.
func timeoutField(w http.ResponseWriter, field string, v *int) (time.Duration, bool) {
	ms, ok := intField(w, field, v, 0, 0, 60000, "0 (default) or 100 to 60000")
	if !ok {
		return 0, false
	}
	if ms != 0 && ms < 100 {
		outOfRange(w, field, "0 (default) or 100 to 60000")
		return 0, false
	}
	return time.Duration(ms) * time.Millisecond, true
}

// openConnection answers POST /api/v1/connections: it creates a
// connection and connects it. A failed connection attempt still creates the
// connection; its state and lastError say why.
func (a *api) openConnection(w http.ResponseWriter, r *http.Request) {
	var req openRequest
	if !decode(w, r, &req) {
		return
	}
	if req.Host == nil {
		required(w, "host")
		return
	}
	port, ok := intField(w, "port", req.Port, 502, 1, 65535, "1 to 65535")
	if !ok {
		return
	}
	// The unit identifier has no default: 0 is a valid value (TCP
	// §4.4.1.2), so the client must choose.
	unit, ok := requiredInt(w, "unitId", req.UnitID, 0, 255, "0 to 255")
	if !ok {
		return
	}
	dial, ok := timeoutField(w, "connectTimeoutMs", req.ConnectTimeoutMs)
	if !ok {
		return
	}
	resp, ok := timeoutField(w, "responseTimeoutMs", req.ResponseTimeoutMs)
	if !ok {
		return
	}
	mode := session.ReadOnly
	if req.WriteMode != nil {
		if mode, ok = parseWriteMode(w, *req.WriteMode); !ok {
			return
		}
	}
	var name, deviceID string
	if req.Name != nil {
		name = strings.TrimSpace(*req.Name)
	}
	if req.DeviceID != nil {
		deviceID = *req.DeviceID
		// Checked here only if the session layer would accept its form,
		// so that a malformed ID is reported as such.
		if device.ValidID(deviceID) && !a.checkDeviceReference(w, r, deviceID) {
			return
		}
	}

	info, err := a.sessions.Open(r.Context(), owner(r), session.Settings{
		Name:            name,
		DeviceID:        deviceID,
		Host:            *req.Host,
		Port:            uint16(port),
		UnitID:          uint8(unit),
		DialTimeout:     dial,
		ResponseTimeout: resp,
		WriteMode:       mode,
	})
	if err != nil {
		a.fail(w, r, err)
		return
	}
	w.Header().Set("Location", "/api/v1/connections/"+info.ID)
	writeJSON(w, http.StatusCreated, newConnectionDTO(info))
}

func (a *api) listConnections(w http.ResponseWriter, r *http.Request) {
	infos, err := a.sessions.List(owner(r))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	list := connectionListDTO{Connections: make([]connectionDTO, 0, len(infos))}
	for _, info := range infos {
		list.Connections = append(list.Connections, newConnectionDTO(info))
	}
	writeJSON(w, http.StatusOK, list)
}

func (a *api) getConnection(w http.ResponseWriter, r *http.Request) {
	info, err := a.sessions.Get(owner(r), r.PathValue("id"))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, newConnectionDTO(info))
}

// patchConnection answers PATCH /api/v1/connections/{id}; the write mode
// and protocol tracing are the settings that can be changed, at least one
// of them per request.
func (a *api) patchConnection(w http.ResponseWriter, r *http.Request) {
	var req patchRequest
	if !decode(w, r, &req) {
		return
	}
	deviceID, ok := a.patchedDeviceID(w, r, req.DeviceID)
	if !ok {
		return
	}
	var reads []device.Read
	if req.Reads != nil {
		parsed, ok := parseReads(w, *req.Reads)
		if !ok {
			return
		}
		// Checked before anything changes, so that invalid reads change
		// nothing else either.
		checked, err := device.CheckReads(parsed)
		if err != nil {
			a.failDevice(w, r, err)
			return
		}
		reads = checked
	}
	changesSettings := req.Name != nil || req.Host != nil || req.Port != nil || req.UnitID != nil ||
		req.ConnectTimeoutMs != nil || req.ResponseTimeoutMs != nil
	if req.WriteMode == nil && req.Trace == nil && deviceID == nil && !changesSettings && req.Reads == nil {
		required(w, "writeMode")
		return
	}
	var mode session.WriteMode
	if req.WriteMode != nil {
		if changesSettings {
			// A changed endpoint returns the write mode to read-only; enabling
			// writes for it is a separate, explicit step (ADR 0003).
			problem.WriteDetails(w, problem.Details{Status: http.StatusBadRequest, Code: "invalid_field", Field: "writeMode", Detail: "cannot change together with the connection settings"})
			return
		}
		if mode, ok = parseWriteMode(w, *req.WriteMode); !ok {
			return
		}
	}
	// Everything but the settings was checked; patchedSettings checks
	// them against the connection's current ones.
	id := r.PathValue("id")
	info, err := a.sessions.Get(owner(r), id)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	if changesSettings {
		s, ok := patchedSettings(w, req, info.Settings)
		if !ok {
			return
		}
		info, err = a.sessions.UpdateSettings(r.Context(), owner(r), id, s)
	}
	if err == nil && req.WriteMode != nil {
		info, err = a.sessions.SetWriteMode(owner(r), id, mode)
	}
	if err == nil && req.Trace != nil {
		info, err = a.sessions.SetTrace(owner(r), id, *req.Trace)
	}
	if err == nil && deviceID != nil {
		info, err = a.sessions.SetDeviceID(owner(r), id, *deviceID)
	}
	if err == nil && req.Reads != nil {
		info, err = a.sessions.SetReads(owner(r), id, reads)
	}
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, newConnectionDTO(info))
}

// patchedSettings applies the settings fields of a PATCH to the
// connection's current settings, with the rules of POST: a timeout of 0
// takes the client's default. On failure it has written the problem
// response.
func patchedSettings(w http.ResponseWriter, req patchRequest, s session.Settings) (session.Settings, bool) {
	if req.Name != nil {
		s.Name = strings.TrimSpace(*req.Name)
	}
	if req.Host != nil {
		s.Host = *req.Host
	}
	port, ok := intField(w, "port", req.Port, int(s.Port), 1, 65535, "1 to 65535")
	if !ok {
		return s, false
	}
	unit, ok := intField(w, "unitId", req.UnitID, int(s.UnitID), 0, 255, "0 to 255")
	if !ok {
		return s, false
	}
	s.Port, s.UnitID = uint16(port), uint8(unit)
	if req.ConnectTimeoutMs != nil {
		if s.DialTimeout, ok = timeoutField(w, "connectTimeoutMs", req.ConnectTimeoutMs); !ok {
			return s, false
		}
	}
	if req.ResponseTimeoutMs != nil {
		if s.ResponseTimeout, ok = timeoutField(w, "responseTimeoutMs", req.ResponseTimeoutMs); !ok {
			return s, false
		}
	}
	return s, true
}

// patchedDeviceID reads the deviceId of a PATCH: nil when it is missing,
// the empty string for null, and otherwise an ID that names an existing
// device. On failure it has written the problem response.
func (a *api) patchedDeviceID(w http.ResponseWriter, r *http.Request, raw json.RawMessage) (*string, bool) {
	if len(raw) == 0 {
		return nil, true
	}
	var v *string
	if err := json.Unmarshal(raw, &v); err != nil {
		problem.WriteDetails(w, problem.Details{Status: http.StatusBadRequest, Code: "invalid_field", Field: "deviceId", Detail: "must be a device ID or null"})
		return nil, false
	}
	id := ""
	if v != nil {
		id = *v
	}
	if id == "" {
		return &id, true
	}
	// As when opening a connection, the ID must name an existing device.
	if !device.ValidID(id) {
		problem.WriteDetails(w, problem.Details{Status: http.StatusBadRequest, Code: "invalid_field", Field: "deviceId", Detail: "must be 32 lower-case hexadecimal digits"})
		return nil, false
	}
	if !a.checkDeviceReference(w, r, id) {
		return nil, false
	}
	return &id, true
}

func (a *api) closeConnection(w http.ResponseWriter, r *http.Request) {
	if err := a.sessions.Close(owner(r), r.PathValue("id")); err != nil {
		a.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *api) reconnect(w http.ResponseWriter, r *http.Request) {
	info, err := a.sessions.Reconnect(r.Context(), owner(r), r.PathValue("id"))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, newConnectionDTO(info))
}

// read answers POST /api/v1/connections/{id}/read. Once the request is
// valid, the answer is 200 whatever the device did: values, or an error
// that says what happened, always with the transaction.
func (a *api) read(w http.ResponseWriter, r *http.Request) {
	var req readRequestDTO
	if !decode(w, r, &req) {
		return
	}
	fc, ok := requiredInt(w, "functionCode", req.FunctionCode, 1, 4, "1, 2, 3 or 4")
	if !ok {
		return
	}
	address, ok := requiredInt(w, "address", req.Address, 0, 65535, "0 to 65535")
	if !ok {
		return
	}
	quantity, ok := requiredInt(w, "quantity", req.Quantity, 1, 2000, "1 to 2000 for coils and discrete inputs, 1 to 125 for registers")
	if !ok {
		return
	}
	res, err := a.sessions.Read(r.Context(), owner(r), r.PathValue("id"), session.ReadRequest{
		Function: modbus.FunctionCode(fc),
		Address:  uint16(address),
		Quantity: uint16(quantity),
	})
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, readResponseDTO{
		FunctionCode: fc,
		Address:      address,
		Quantity:     quantity,
		Bits:         res.Bits,
		Registers:    res.Registers,
		Text:         newReadTextDTO(res.Registers),
		Error:        newErrorDTO(res.Err),
		Transaction:  newTransactionDTO(res.Result),
		Deviations:   newDeviationDTOs(res.Result.Deviations),
		HistoryID:    res.HistoryID,
	})
}

// write answers POST /api/v1/connections/{id}/write. Once the write has
// reached the Modbus client, the answer is 200 with its outcome, which may
// be anything from confirmed to unknown; refusals before that are problem
// responses, and nothing was sent for them.
func (a *api) write(w http.ResponseWriter, r *http.Request) {
	var req writeRequestDTO
	if !decode(w, r, &req) {
		return
	}
	if req.RequestID == nil {
		required(w, "requestId")
		return
	}
	fc, ok := requiredInt(w, "functionCode", req.FunctionCode, 0, 255, "5, 6, 15 or 16")
	if !ok {
		return
	}
	address, ok := requiredInt(w, "address", req.Address, 0, 65535, "0 to 65535")
	if !ok {
		return
	}
	var registers []uint16
	if req.Registers != nil {
		registers = make([]uint16, len(req.Registers))
		for i, v := range req.Registers {
			if v < 0 || v > 0xFFFF {
				outOfRange(w, "registers", "a list of integers from 0 to 65535")
				return
			}
			registers[i] = uint16(v)
		}
	}
	res, err := a.sessions.Write(r.Context(), owner(r), r.PathValue("id"), session.WriteRequest{
		RequestID: *req.RequestID,
		Function:  modbus.FunctionCode(fc),
		Address:   uint16(address),
		Coils:     req.Coils,
		Registers: registers,
	})
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, newWriteResultDTO(res))
}

func (a *api) journal(w http.ResponseWriter, r *http.Request) {
	entries, err := a.sessions.Journal(owner(r), r.PathValue("id"))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	j := journalDTO{Entries: make([]writeResultDTO, 0, len(entries))}
	for _, e := range entries {
		j.Entries = append(j.Entries, newWriteResultDTO(e))
	}
	writeJSON(w, http.StatusOK, j)
}
