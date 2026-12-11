package httpapi

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/emanuel-sonnek/modbusly/internal/device"
	"github.com/emanuel-sonnek/modbusly/internal/problem"
)

// errNoStore stands for a missing device store: Modbusly found no
// configuration directory.
var errNoStore = fmt.Errorf("%w: no configuration directory; start Modbusly with --config-dir", device.ErrUnavailable)

// store returns the device store, or errNoStore.
func (a *api) store() (*device.Store, error) {
	if a.cfg.Devices == nil {
		return nil, errNoStore
	}
	return a.cfg.Devices, nil
}

// failDevice sends the problem response for an error of the device store.
func (a *api) failDevice(w http.ResponseWriter, r *http.Request, err error) {
	var ve *device.ValidationError
	switch {
	case errors.As(err, &ve):
		problem.WriteDetails(w, problem.Details{Status: http.StatusBadRequest, Code: "invalid_field", Field: ve.Field, Detail: ve.Detail})
	case errors.Is(err, device.ErrNotFound):
		problem.Write(w, http.StatusNotFound, "device_not_found", "no device with this ID")
	case errors.Is(err, device.ErrNameTaken):
		problem.WriteDetails(w, problem.Details{Status: http.StatusConflict, Code: "device_name_taken", Field: "name", Detail: "another device has this name"})
	case errors.Is(err, device.ErrLimit):
		problem.Write(w, http.StatusConflict, "device_limit", fmt.Sprintf("there are %d devices already; delete one first", device.MaxDevices))
	case errors.Is(err, device.ErrUnavailable):
		a.logger.Warn("devices unavailable", "method", r.Method, "path", r.URL.Path, "error", err)
		problem.Write(w, http.StatusServiceUnavailable, "devices_unavailable", err.Error())
	default:
		a.fail(w, r, err)
	}
}

type deviceListDTO struct {
	Devices []deviceDTO `json:"devices"`
	// File is the path of the device file, so that the user can find it,
	// for example to back it up. It is only reported: no request sets it,
	// which stays reserved to --config-dir at startup.
	File string `json:"file"`
}

type deviceDTO struct {
	ID                string    `json:"id"`
	Name              string    `json:"name"`
	Host              string    `json:"host"`
	Port              int       `json:"port"`
	UnitID            int       `json:"unitId"`
	ConnectTimeoutMs  int       `json:"connectTimeoutMs"`
	ResponseTimeoutMs int       `json:"responseTimeoutMs"`
	Reads             []readDTO `json:"reads"`
	CreatedAt         string    `json:"createdAt"`
	UpdatedAt         string    `json:"updatedAt"`
}

type readDTO struct {
	Label    string `json:"label"`
	Table    string `json:"table"`
	Address  int    `json:"address"`
	Quantity int    `json:"quantity"`
}

func newDeviceDTO(d device.Device) deviceDTO {
	return deviceDTO{
		ID: d.ID, Name: d.Name, Host: d.Host, Port: d.Port, UnitID: d.UnitID,
		ConnectTimeoutMs: d.ConnectTimeoutMs, ResponseTimeoutMs: d.ResponseTimeoutMs,
		Reads: newReadDTOs(d.Reads), CreatedAt: timestamp(d.CreatedAt), UpdatedAt: timestamp(d.UpdatedAt),
	}
}

// deviceRequest is the body of POST and PUT: the whole device but its ID
// and timestamps.
type deviceRequest struct {
	Name              *string            `json:"name"`
	Host              *string            `json:"host"`
	Port              *int               `json:"port"`
	UnitID            *int               `json:"unitId"`
	ConnectTimeoutMs  *int               `json:"connectTimeoutMs"`
	ResponseTimeoutMs *int               `json:"responseTimeoutMs"`
	Reads             []readRequestEntry `json:"reads"`
}

type readRequestEntry struct {
	Label    *string `json:"label"`
	Table    *string `json:"table"`
	Address  *int    `json:"address"`
	Quantity *int    `json:"quantity"`
}

// draft converts a device request. Name, host and unit identifier are
// required, as when opening a connection; port and timeouts take the
// defaults of a connection. Every field of a saved read is required.
// Ranges are checked by the store. On failure it has written the problem
// response.
func draft(w http.ResponseWriter, req deviceRequest) (device.Draft, bool) {
	switch {
	case req.Name == nil:
		required(w, "name")
		return device.Draft{}, false
	case req.Host == nil:
		required(w, "host")
		return device.Draft{}, false
	case req.UnitID == nil:
		required(w, "unitId")
		return device.Draft{}, false
	}
	reads, ok := parseReads(w, req.Reads)
	if !ok {
		return device.Draft{}, false
	}
	d := device.Draft{
		Name: *req.Name, Host: *req.Host, Port: 502, UnitID: *req.UnitID,
		ConnectTimeoutMs: 3000, ResponseTimeoutMs: 2000,
		Reads: reads,
	}
	if req.Port != nil {
		d.Port = *req.Port
	}
	if req.ConnectTimeoutMs != nil {
		d.ConnectTimeoutMs = *req.ConnectTimeoutMs
	}
	if req.ResponseTimeoutMs != nil {
		d.ResponseTimeoutMs = *req.ResponseTimeoutMs
	}
	return d, true
}

// parseReads converts the saved reads of a request, of a device or of a
// connection; every field is required. Ranges are checked by
// device.CheckReads. On failure it has written the problem response.
func parseReads(w http.ResponseWriter, entries []readRequestEntry) ([]device.Read, bool) {
	reads := make([]device.Read, len(entries))
	for i, rd := range entries {
		field := fmt.Sprintf("reads[%d]", i)
		switch {
		case rd.Label == nil:
			required(w, field+".label")
			return nil, false
		case rd.Table == nil:
			required(w, field+".table")
			return nil, false
		case rd.Address == nil:
			required(w, field+".address")
			return nil, false
		case rd.Quantity == nil:
			required(w, field+".quantity")
			return nil, false
		}
		reads[i] = device.Read{Label: *rd.Label, Table: device.Table(*rd.Table), Address: *rd.Address, Quantity: *rd.Quantity}
	}
	return reads, true
}

func newReadDTOs(reads []device.Read) []readDTO {
	out := make([]readDTO, len(reads))
	for i, rd := range reads {
		out[i] = readDTO{Label: rd.Label, Table: string(rd.Table), Address: rd.Address, Quantity: rd.Quantity}
	}
	return out
}

func (a *api) listDevices(w http.ResponseWriter, r *http.Request) {
	store, err := a.store()
	var all []device.Device
	if err == nil {
		all, err = store.List()
	}
	if err != nil {
		a.failDevice(w, r, err)
		return
	}
	list := deviceListDTO{Devices: make([]deviceDTO, 0, len(all)), File: store.Path()}
	for _, d := range all {
		list.Devices = append(list.Devices, newDeviceDTO(d))
	}
	writeJSON(w, http.StatusOK, list)
}

func (a *api) createDevice(w http.ResponseWriter, r *http.Request) {
	var req deviceRequest
	if !decode(w, r, &req) {
		return
	}
	d, ok := draft(w, req)
	if !ok {
		return
	}
	store, err := a.store()
	var dev device.Device
	if err == nil {
		dev, err = store.Create(d)
	}
	if err != nil {
		a.failDevice(w, r, err)
		return
	}
	a.logger.Info("device created", "device", dev.ID)
	w.Header().Set("Location", "/api/v1/devices/"+dev.ID)
	writeJSON(w, http.StatusCreated, newDeviceDTO(dev))
}

func (a *api) getDevice(w http.ResponseWriter, r *http.Request) {
	store, err := a.store()
	var dev device.Device
	if err == nil {
		dev, err = store.Get(r.PathValue("id"))
	}
	if err != nil {
		a.failDevice(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, newDeviceDTO(dev))
}

func (a *api) updateDevice(w http.ResponseWriter, r *http.Request) {
	var req deviceRequest
	if !decode(w, r, &req) {
		return
	}
	d, ok := draft(w, req)
	if !ok {
		return
	}
	store, err := a.store()
	var dev device.Device
	if err == nil {
		dev, err = store.Update(r.PathValue("id"), d)
	}
	if err != nil {
		a.failDevice(w, r, err)
		return
	}
	a.logger.Info("device updated", "device", dev.ID)
	writeJSON(w, http.StatusOK, newDeviceDTO(dev))
}

func (a *api) deleteDevice(w http.ResponseWriter, r *http.Request) {
	store, err := a.store()
	if err == nil {
		err = store.Delete(r.PathValue("id"))
	}
	if err != nil {
		a.failDevice(w, r, err)
		return
	}
	a.logger.Info("device deleted", "device", r.PathValue("id"))
	w.WriteHeader(http.StatusNoContent)
}

// checkDeviceReference refuses a deviceId that names no device, so that a
// connection never refers to one that did not exist when it was opened.
// On failure it has written the problem response.
func (a *api) checkDeviceReference(w http.ResponseWriter, r *http.Request, id string) bool {
	store, err := a.store()
	if err == nil {
		_, err = store.Get(id)
	}
	switch {
	case err == nil:
		return true
	case errors.Is(err, device.ErrNotFound):
		problem.WriteDetails(w, problem.Details{Status: http.StatusBadRequest, Code: "invalid_field", Field: "deviceId", Detail: "names no device"})
	default:
		a.failDevice(w, r, err)
	}
	return false
}

type recentListDTO struct {
	Recent []recentDTO `json:"recent"`
}

type recentDTO struct {
	Name              *string `json:"name"`
	DeviceID          *string `json:"deviceId"`
	Host              string  `json:"host"`
	Port              int     `json:"port"`
	UnitID            int     `json:"unitId"`
	ConnectTimeoutMs  int64   `json:"connectTimeoutMs"`
	ResponseTimeoutMs int64   `json:"responseTimeoutMs"`
	UsedAt            string  `json:"usedAt"`
}

func (a *api) listRecent(w http.ResponseWriter, r *http.Request) {
	recent, err := a.sessions.Recent(owner(r))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	list := recentListDTO{Recent: make([]recentDTO, 0, len(recent))}
	for _, rc := range recent {
		s := rc.Settings
		list.Recent = append(list.Recent, recentDTO{
			Name: optional(s.Name), DeviceID: optional(s.DeviceID),
			Host: s.Host, Port: int(s.Port), UnitID: int(s.UnitID),
			ConnectTimeoutMs: s.DialTimeout.Milliseconds(), ResponseTimeoutMs: s.ResponseTimeout.Milliseconds(),
			UsedAt: timestamp(rc.At),
		})
	}
	writeJSON(w, http.StatusOK, list)
}

func (a *api) clearRecent(w http.ResponseWriter, r *http.Request) {
	if err := a.sessions.ClearRecent(owner(r)); err != nil {
		a.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// optional returns nil for the empty string, which the API shows as null.
func optional(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
