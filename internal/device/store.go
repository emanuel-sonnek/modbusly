package device

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// SchemaVersion is the version of the file format this package writes and
// reads (docs/devices.md). A file with another version is refused.
const SchemaVersion = 1

// FileName is the name of the device file in the configuration
// directory. It is fixed: no part of a path comes from a request.
const FileName = "devices.json"

// MaxFileBytes bounds the device file read. MaxDevices devices with
// MaxReads saved reads each stay well below it.
const MaxFileBytes = 8 << 20

// Store reads and writes the device file of one directory. It is safe for
// concurrent use within a process; across processes, the last write wins
// (each change replaces the file as a whole, so it is never torn).
type Store struct {
	dir string
	now func() time.Time

	mu sync.Mutex
}

// NewStore returns the Store of the device file in dir. Nothing is read
// or created until it is used; dir is created with mode 0700 on the first
// save.
func NewStore(dir string) *Store {
	return &Store{dir: dir, now: time.Now}
}

// Path returns the path of the device file.
func (s *Store) Path() string {
	return filepath.Join(s.dir, FileName)
}

// List returns every device, ordered by name without regard to case.
func (s *Store) List() ([]Device, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.load()
}

// Get returns the device with the ID.
func (s *Store) Get(id string) (Device, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	all, err := s.load()
	if err != nil {
		return Device{}, err
	}
	i := index(all, id)
	if i < 0 {
		return Device{}, ErrNotFound
	}
	return all[i], nil
}

// Create validates d and saves it as a new device.
func (s *Store) Create(d Draft) (Device, error) {
	d = d.normalized()
	if err := d.Validate(); err != nil {
		return Device{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	all, err := s.load()
	if err != nil {
		return Device{}, err
	}
	if len(all) >= MaxDevices {
		return Device{}, ErrLimit
	}
	if nameTaken(all, d.Name, "") {
		return Device{}, ErrNameTaken
	}
	now := s.timestamp()
	dev := Device{ID: newID(), Draft: d, CreatedAt: now, UpdatedAt: now}
	if err := s.save(append(all, dev)); err != nil {
		return Device{}, err
	}
	return dev, nil
}

// Update validates d and replaces the device with the ID by it.
func (s *Store) Update(id string, d Draft) (Device, error) {
	d = d.normalized()
	if err := d.Validate(); err != nil {
		return Device{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	all, err := s.load()
	if err != nil {
		return Device{}, err
	}
	i := index(all, id)
	if i < 0 {
		return Device{}, ErrNotFound
	}
	if nameTaken(all, d.Name, id) {
		return Device{}, ErrNameTaken
	}
	all[i].Draft = d
	all[i].UpdatedAt = s.timestamp()
	if err := s.save(all); err != nil {
		return Device{}, err
	}
	return all[i], nil
}

// Delete removes the device with the ID.
func (s *Store) Delete(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	all, err := s.load()
	if err != nil {
		return err
	}
	i := index(all, id)
	if i < 0 {
		return ErrNotFound
	}
	return s.save(slices.Delete(all, i, i+1))
}

// timestamp is the current time in UTC with millisecond precision, as the
// file and the API show it.
func (s *Store) timestamp() time.Time {
	return s.now().UTC().Truncate(time.Millisecond)
}

func index(all []Device, id string) int {
	if !ValidID(id) {
		return -1
	}
	return slices.IndexFunc(all, func(x Device) bool { return x.ID == id })
}

// nameTaken reports whether a device other than except has name.
func nameTaken(all []Device, name, except string) bool {
	return slices.ContainsFunc(all, func(x Device) bool {
		return x.ID != except && strings.EqualFold(x.Name, name)
	})
}

// fileJSON is the device file (docs/devices.md).
type fileJSON struct {
	SchemaVersion int          `json:"schemaVersion"`
	Devices       []deviceJSON `json:"devices"`
}

type deviceJSON struct {
	ID                string     `json:"id"`
	Name              string     `json:"name"`
	Host              string     `json:"host"`
	Port              int        `json:"port"`
	UnitID            int        `json:"unitId"`
	ConnectTimeoutMs  int        `json:"connectTimeoutMs"`
	ResponseTimeoutMs int        `json:"responseTimeoutMs"`
	Reads             []readJSON `json:"reads"`
	CreatedAt         time.Time  `json:"createdAt"`
	UpdatedAt         time.Time  `json:"updatedAt"`
}

type readJSON struct {
	Label    string `json:"label"`
	Table    Table  `json:"table"`
	Address  int    `json:"address"`
	Quantity int    `json:"quantity"`
}

// load reads the file; a missing file holds no devices. The caller holds
// s.mu.
func (s *Store) load() ([]Device, error) {
	f, err := os.Open(s.Path())
	if errors.Is(err, fs.ErrNotExist) {
		return []Device{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, MaxFileBytes+1))
	if err != nil {
		return nil, fmt.Errorf("%w: read %s: %w", ErrUnavailable, s.Path(), err)
	}
	all, err := decode(data)
	if err != nil {
		return nil, fmt.Errorf("%w: %s: %w", ErrUnavailable, s.Path(), err)
	}
	return all, nil
}

// decode parses and validates the content of a device file. Anything it
// accepts can be saved again unchanged.
func decode(data []byte) ([]Device, error) {
	if len(data) > MaxFileBytes {
		return nil, fmt.Errorf("larger than %d bytes", MaxFileBytes)
	}
	// The version first, so that a newer file is reported as such and not
	// as unknown fields. Unmarshal also refuses data after the object.
	var version struct {
		SchemaVersion *int `json:"schemaVersion"`
	}
	if err := json.Unmarshal(data, &version); err != nil {
		return nil, fmt.Errorf("not a single JSON object: %w", err)
	}
	if version.SchemaVersion == nil {
		return nil, errors.New("schemaVersion is missing")
	}
	if *version.SchemaVersion != SchemaVersion {
		return nil, fmt.Errorf("schemaVersion %d is not supported; this version of Modbusly reads version %d", *version.SchemaVersion, SchemaVersion)
	}

	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var file fileJSON
	if err := dec.Decode(&file); err != nil {
		return nil, err
	}
	if len(file.Devices) > MaxDevices {
		return nil, fmt.Errorf("more than %d devices", MaxDevices)
	}

	all := make([]Device, 0, len(file.Devices))
	ids := map[string]bool{}
	for i, dj := range file.Devices {
		at := fmt.Sprintf("devices[%d]", i)
		dev := dj.device()
		if !ValidID(dev.ID) {
			return nil, fmt.Errorf("%s.id: must be 32 lower-case hexadecimal digits", at)
		}
		if ids[dev.ID] {
			return nil, fmt.Errorf("%s.id: used by an earlier device", at)
		}
		ids[dev.ID] = true
		// Stored as written: trimmed names, so normalizing changes nothing.
		if n := dev.normalized(); n.Name != dev.Name || n.Host != dev.Host || !slices.Equal(n.Reads, dev.Reads) {
			return nil, fmt.Errorf("%s: names and host must not have surrounding white space", at)
		}
		if err := dev.Validate(); err != nil {
			var ve *ValidationError
			if errors.As(err, &ve) {
				return nil, fmt.Errorf("%s.%s: %s", at, ve.Field, ve.Detail)
			}
			return nil, err
		}
		if nameTaken(all, dev.Name, "") {
			return nil, fmt.Errorf("%s.name: used by an earlier device", at)
		}
		all = append(all, dev)
	}
	sortDevices(all)
	return all, nil
}

func (dj deviceJSON) device() Device {
	reads := make([]Read, len(dj.Reads))
	for i, r := range dj.Reads {
		reads[i] = Read(r)
	}
	return Device{
		ID: dj.ID,
		Draft: Draft{
			Name: dj.Name, Host: dj.Host, Port: dj.Port, UnitID: dj.UnitID,
			ConnectTimeoutMs: dj.ConnectTimeoutMs, ResponseTimeoutMs: dj.ResponseTimeoutMs,
			Reads: reads,
		},
		CreatedAt: dj.CreatedAt.UTC(),
		UpdatedAt: dj.UpdatedAt.UTC(),
	}
}

func sortDevices(all []Device) {
	slices.SortFunc(all, func(a, b Device) int {
		return cmp.Or(cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), cmp.Compare(a.ID, b.ID))
	})
}

// encode returns the file content for the devices.
func encode(all []Device) ([]byte, error) {
	file := fileJSON{SchemaVersion: SchemaVersion, Devices: make([]deviceJSON, 0, len(all))}
	for _, dev := range all {
		reads := make([]readJSON, len(dev.Reads))
		for i, r := range dev.Reads {
			reads[i] = readJSON(r)
		}
		file.Devices = append(file.Devices, deviceJSON{
			ID: dev.ID, Name: dev.Name, Host: dev.Host, Port: dev.Port, UnitID: dev.UnitID,
			ConnectTimeoutMs: dev.ConnectTimeoutMs, ResponseTimeoutMs: dev.ResponseTimeoutMs,
			Reads: reads, CreatedAt: dev.CreatedAt, UpdatedAt: dev.UpdatedAt,
		})
	}
	data, err := json.MarshalIndent(file, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}

// save replaces the file atomically: the new content goes to a temporary
// file in the same directory, which is synced and then renamed over the
// old one, so that a crash leaves either the old or the new file. The
// caller holds s.mu.
func (s *Store) save(all []Device) (err error) {
	sortDevices(all)
	data, err := encode(all)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return fmt.Errorf("%w: create %s: %w", ErrUnavailable, s.dir, err)
	}
	// CreateTemp creates the file with mode 0600: devices are private to
	// the user.
	tmp, err := os.CreateTemp(s.dir, ".devices-*.tmp")
	if err != nil {
		return fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	defer func() {
		if err != nil {
			_ = tmp.Close()
			_ = os.Remove(tmp.Name())
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		return fmt.Errorf("%w: write %s: %w", ErrUnavailable, tmp.Name(), err)
	}
	if err := tmp.Sync(); err != nil {
		return fmt.Errorf("%w: sync %s: %w", ErrUnavailable, tmp.Name(), err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("%w: close %s: %w", ErrUnavailable, tmp.Name(), err)
	}
	if err := os.Rename(tmp.Name(), s.Path()); err != nil {
		return fmt.Errorf("%w: replace %s: %w", ErrUnavailable, s.Path(), err)
	}
	syncDir(s.dir)
	return nil
}

// syncDir makes the rename durable where the platform supports syncing a
// directory. It is best effort: the rename itself has happened, and
// Windows cannot open directories for syncing.
func syncDir(dir string) {
	d, err := os.Open(dir)
	if err != nil {
		return
	}
	_ = d.Sync()
	_ = d.Close()
}
