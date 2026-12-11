// Package device stores devices: saved connection settings and saved
// reads, kept in one JSON file in the user's configuration directory
// (docs/devices.md).
//
// A device is written only when the user saves it; it holds no
// credentials, no session data, no values read from a server and no write
// mode, so that a connection opened from a device still starts read-only
// (ADR 0003). A saved read describes a read request only; nothing that
// writes is saved. Opening a connection copies the settings: changing or
// deleting a device never changes an open connection.
//
// The file is read before every operation and replaced atomically after
// every change. A file that cannot be read, is invalid or has a newer
// schema version is never overwritten; the Store reports ErrUnavailable
// until the user fixes or moves it.
package device

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/emanuel-sonnek/modbusly/internal/modbus"
	"github.com/emanuel-sonnek/modbusly/internal/modbus/client"
)

// Limits of the device file (docs/devices.md, "Limits").
const (
	// MaxDevices is the number of devices the file may hold.
	MaxDevices = 100
	// MaxReads is the number of saved reads one device may hold.
	MaxReads = 256
	// MaxNameLength is the number of characters of a device name or the
	// label of a saved read.
	MaxNameLength = 64
)

// Errors of the Store.
var (
	// ErrNotFound means no device has the ID.
	ErrNotFound = errors.New("device: not found")
	// ErrNameTaken means another device has the same name, compared
	// without regard to case.
	ErrNameTaken = errors.New("device: name already used by another device")
	// ErrLimit means the file holds MaxDevices devices already.
	ErrLimit = errors.New("device: device limit reached")
	// ErrUnavailable means the device file cannot be used: it cannot be
	// read or written, is invalid, or has a newer schema version. Nothing
	// was changed.
	ErrUnavailable = errors.New("device: device file unavailable")
)

// ValidationError reports the first invalid field of a device. Field is
// a path such as "name" or "reads[3].quantity".
type ValidationError struct {
	Field  string
	Detail string
}

func (e *ValidationError) Error() string {
	return "device: invalid " + e.Field + ": " + e.Detail
}

func invalid(field, format string, args ...any) error {
	return &ValidationError{Field: field, Detail: fmt.Sprintf(format, args...)}
}

// Table is a data table of the Modbus data model (APP §4.3), named as in
// the API.
type Table string

// The four data tables.
const (
	Coils            Table = "coils"
	DiscreteInputs   Table = "discreteInputs"
	InputRegisters   Table = "inputRegisters"
	HoldingRegisters Table = "holdingRegisters"
)

// maxQuantity returns the largest quantity of one read of the table
// (APP §6.1–§6.4), or 0 for an unknown table.
func (t Table) maxQuantity() int {
	switch t {
	case Coils, DiscreteInputs:
		return modbus.MaxReadBits
	case InputRegisters, HoldingRegisters:
		return modbus.MaxReadRegisters
	}
	return 0
}

// Read is a saved read: a read request of one data table that the user
// labelled, to send again later.
type Read struct {
	Label string
	Table Table
	// Address is the zero-based start address 0–65535 (APP §4.4).
	Address int
	// Quantity is 1–2000 for coils and discrete inputs and 1–125 for
	// registers (APP §6.1–§6.4); Address + Quantity is at most 65536.
	Quantity int
}

// Draft is what the user enters for a device: everything but its ID and
// timestamps.
type Draft struct {
	Name string
	// Host is an IP address or host name, Port 1–65535, UnitID 0–255.
	Host   string
	Port   int
	UnitID int
	// ConnectTimeoutMs and ResponseTimeoutMs are 100–60000.
	ConnectTimeoutMs  int
	ResponseTimeoutMs int
	Reads             []Read
}

// Device is a saved device.
type Device struct {
	ID string
	Draft
	CreatedAt time.Time
	UpdatedAt time.Time
}

var idPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)

// ValidID reports whether id has the form of a device ID: 32 lower-case
// hexadecimal digits.
func ValidID(id string) bool {
	return idPattern.MatchString(id)
}

// newID returns a random identifier of 128 bits as 32 hexadecimal digits.
func newID() string {
	b := make([]byte, 16)
	// crypto/rand.Read never returns an error since Go 1.24.
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// normalized returns d with its name, host and labels trimmed of
// surrounding white space.
func (d Draft) normalized() Draft {
	d.Name = strings.TrimSpace(d.Name)
	d.Host = strings.TrimSpace(d.Host)
	reads := make([]Read, len(d.Reads))
	for i, r := range d.Reads {
		r.Label = strings.TrimSpace(r.Label)
		reads[i] = r
	}
	d.Reads = reads
	return d
}

// Validate checks a normalized draft and returns a *ValidationError for
// the first invalid field. Host and timeouts follow the rules of the
// Modbus client, so that a valid device can always be opened, and saved
// reads follow the limits of the read functions, so that each can always
// be sent.
func (d Draft) Validate() error {
	if err := validateName("name", d.Name); err != nil {
		return err
	}
	if d.Host == "" {
		return invalid("host", "must not be empty")
	}
	if len(d.Host) > 253 {
		return invalid("host", "must have at most 253 characters")
	}
	if d.Port < 1 || d.Port > 65535 {
		return invalid("port", "must be 1 to 65535")
	}
	if d.UnitID < 0 || d.UnitID > 255 {
		return invalid("unitId", "must be 0 to 255")
	}
	if err := validateTimeout("connectTimeoutMs", d.ConnectTimeoutMs); err != nil {
		return err
	}
	if err := validateTimeout("responseTimeoutMs", d.ResponseTimeoutMs); err != nil {
		return err
	}
	cfg := client.Config{Address: net.JoinHostPort(d.Host, strconv.Itoa(d.Port))}
	if err := cfg.Validate(); err != nil {
		return invalid("host", "is neither an IP address nor a host name")
	}
	return validateReads(d.Reads)
}

func validateTimeout(field string, ms int) error {
	lo, hi := int(client.MinTimeout/time.Millisecond), int(client.MaxTimeout/time.Millisecond)
	if ms < lo || ms > hi {
		return invalid(field, "must be %d to %d", lo, hi)
	}
	return nil
}

// validateName requires 1–MaxNameLength characters of valid UTF-8 without
// control or format characters, which could hide or reorder what the name
// shows.
func validateName(field, name string) error {
	if name == "" {
		return invalid(field, "must not be empty")
	}
	if !utf8.ValidString(name) {
		return invalid(field, "must be valid UTF-8")
	}
	if utf8.RuneCountInString(name) > MaxNameLength {
		return invalid(field, "must have at most %d characters", MaxNameLength)
	}
	for _, r := range name {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return invalid(field, "must not contain control or formatting characters")
		}
	}
	return nil
}

// CheckReads trims the labels of reads and checks them with the rules of
// a device's saved reads; it returns the trimmed copy, or a
// *ValidationError naming the first invalid field, for example
// "reads[3].quantity". A connection's own saved reads follow these rules
// too (internal/session).
func CheckReads(reads []Read) ([]Read, error) {
	out := make([]Read, len(reads))
	for i, r := range reads {
		r.Label = strings.TrimSpace(r.Label)
		out[i] = r
	}
	if err := validateReads(out); err != nil {
		return nil, err
	}
	return out, nil
}

// validateReads checks each saved read against the limits of its read
// function and that labels are unique within the device. The same range
// may be saved under different labels.
func validateReads(reads []Read) error {
	if len(reads) > MaxReads {
		return invalid("reads", "must have at most %d entries", MaxReads)
	}
	labels := make(map[string]int, len(reads))
	for i, r := range reads {
		field := fmt.Sprintf("reads[%d]", i)
		if err := validateName(field+".label", r.Label); err != nil {
			return err
		}
		maxQuantity := r.Table.maxQuantity()
		if maxQuantity == 0 {
			return invalid(field+".table", `must be "coils", "discreteInputs", "inputRegisters" or "holdingRegisters"`)
		}
		if r.Address < 0 || r.Address >= modbus.TableSize {
			return invalid(field+".address", "must be 0 to %d", modbus.TableSize-1)
		}
		if r.Quantity < 1 || r.Quantity > maxQuantity {
			return invalid(field+".quantity", "must be 1 to %d", maxQuantity)
		}
		// APP §4.4: a request may not reach beyond the last address.
		if r.Address+r.Quantity > modbus.TableSize {
			return invalid(field+".quantity", "reaches beyond address %d", modbus.TableSize-1)
		}
		key := strings.ToLower(r.Label)
		if j, ok := labels[key]; ok {
			return invalid(field+".label", "is the label of saved read %d already", j+1)
		}
		labels[key] = i
	}
	return nil
}
