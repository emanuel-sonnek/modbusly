package device

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// newStore returns a Store in a fresh directory below the test's temporary
// directory, so that the store has to create it.
func newStore(t *testing.T) *Store {
	t.Helper()
	s := NewStore(filepath.Join(t.TempDir(), "modbusly"))
	s.now = func() time.Time { return time.Date(2026, 10, 29, 12, 0, 0, 123456789, time.FixedZone("CET", 3600)) }
	return s
}

func create(t *testing.T, s *Store, d Draft) Device {
	t.Helper()
	p, err := s.Create(d)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	return p
}

// TestStore_ignoresAProfileFile checks that the profiles.json of the
// device profiles that devices replaced (ADR 0005) is neither read nor
// changed nor deleted.
func TestStore_ignoresAProfileFile(t *testing.T) {
	s := newStore(t)
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(s.dir, "profiles.json")
	content := `{"schemaVersion":1,"profiles":[{"id":"` + strings.Repeat("ab", 16) + `","name":"Old","points":[]}]}`
	if err := os.WriteFile(old, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	if all, err := s.List(); err != nil || len(all) != 0 {
		t.Fatalf("List() = %v, %v; want no devices and no error", all, err)
	}
	create(t, s, validDraft())
	data, err := os.ReadFile(old)
	if err != nil || string(data) != content {
		t.Errorf("profiles.json after saving a device = %q, %v; want it unchanged", data, err)
	}
	if s.Path() != filepath.Join(s.dir, "devices.json") {
		t.Errorf("Path() = %q, want devices.json in the directory", s.Path())
	}
}

func TestStore_emptyWithoutFile(t *testing.T) {
	s := newStore(t)
	all, err := s.List()
	if err != nil || len(all) != 0 {
		t.Fatalf("List() = %v, %v; want no devices", all, err)
	}
	if _, err := os.Stat(s.dir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the directory exists before anything was saved (%v)", err)
	}
}

func TestStore_createGetListUpdateDelete(t *testing.T) {
	s := newStore(t)
	d := validDraft()
	d.Name = "  Boiler room meter  "
	d.Reads[0].Label = " Voltages "
	p := create(t, s, d)

	if !ValidID(p.ID) {
		t.Errorf("ID %q is not a valid ID", p.ID)
	}
	if p.Name != "Boiler room meter" || p.Reads[0].Label != "Voltages" {
		t.Errorf("names = %q, %q; want them trimmed", p.Name, p.Reads[0].Label)
	}
	want := time.Date(2026, 10, 29, 11, 0, 0, 123000000, time.UTC)
	if !p.CreatedAt.Equal(want) || p.CreatedAt.Location() != time.UTC || !p.UpdatedAt.Equal(want) {
		t.Errorf("timestamps = %v, %v; want %v in UTC with milliseconds", p.CreatedAt, p.UpdatedAt, want)
	}

	got, err := s.Get(p.ID)
	if err != nil || !equal(got, p) {
		t.Fatalf("Get = %+v, %v; want %+v", got, err, p)
	}

	other := validDraft()
	other.Name = "a meter"
	q := create(t, s, other)
	all, err := s.List()
	if err != nil || len(all) != 2 || all[0].ID != q.ID || all[1].ID != p.ID {
		t.Fatalf("List = %+v, %v; want both, ordered by name without regard to case", all, err)
	}

	s.now = func() time.Time { return time.Date(2026, 10, 29, 13, 0, 0, 0, time.UTC) }
	changed := validDraft()
	changed.Host = "meter-1.example"
	changed.Reads = nil
	u, err := s.Update(p.ID, changed)
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if u.Host != "meter-1.example" || len(u.Reads) != 0 || !u.CreatedAt.Equal(p.CreatedAt) || u.UpdatedAt.Hour() != 13 {
		t.Errorf("Update = %+v; want the new settings, the old creation time and a new update time", u)
	}

	if err := s.Delete(p.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := s.Get(p.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("Get after Delete = %v, want ErrNotFound", err)
	}
	if err := s.Delete(p.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("Delete twice = %v, want ErrNotFound", err)
	}
}

func TestStore_devicesSurviveANewStore(t *testing.T) {
	s := newStore(t)
	p := create(t, s, validDraft())

	reopened := NewStore(s.dir)
	got, err := reopened.Get(p.ID)
	if err != nil || !equal(got, p) {
		t.Errorf("after reopening: %+v, %v; want %+v", got, err, p)
	}
}

func TestStore_seesChangesOfAnotherStoreOnTheSameFile(t *testing.T) {
	a := newStore(t)
	b := NewStore(a.dir)
	p := create(t, a, validDraft())
	if _, err := b.Get(p.ID); err != nil {
		t.Errorf("the second store does not see the device: %v", err)
	}
	if err := b.Delete(p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Get(p.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("the first store still sees the deleted device: %v", err)
	}
}

func TestStore_unknownIDs(t *testing.T) {
	s := newStore(t)
	create(t, s, validDraft())
	for _, id := range []string{newID(), "../../etc/passwd", "", strings.Repeat("F", 32)} {
		if _, err := s.Get(id); !errors.Is(err, ErrNotFound) {
			t.Errorf("Get(%q) = %v, want ErrNotFound", id, err)
		}
		if _, err := s.Update(id, validDraft()); !errors.Is(err, ErrNotFound) {
			t.Errorf("Update(%q) = %v, want ErrNotFound", id, err)
		}
		if err := s.Delete(id); !errors.Is(err, ErrNotFound) {
			t.Errorf("Delete(%q) = %v, want ErrNotFound", id, err)
		}
	}
}

func TestStore_namesAreUniqueWithoutRegardToCase(t *testing.T) {
	s := newStore(t)
	p := create(t, s, validDraft())
	d := validDraft()
	d.Name = "BOILER ROOM METER"
	if _, err := s.Create(d); !errors.Is(err, ErrNameTaken) {
		t.Errorf("Create with a taken name = %v, want ErrNameTaken", err)
	}
	other := validDraft()
	other.Name = "Other"
	q := create(t, s, other)
	if _, err := s.Update(q.ID, d); !errors.Is(err, ErrNameTaken) {
		t.Errorf("Update to a taken name = %v, want ErrNameTaken", err)
	}
	// A device keeps its own name, also in another case.
	if _, err := s.Update(p.ID, d); err != nil {
		t.Errorf("Update of a device to its own name in capitals = %v, want nil", err)
	}
}

func TestStore_invalidDraftsChangeNothing(t *testing.T) {
	s := newStore(t)
	p := create(t, s, validDraft())
	before := readFile(t, s)
	d := validDraft()
	d.Reads[0].Quantity = 126
	if _, err := s.Create(d); !isField(err, "reads[0].quantity") {
		t.Errorf("Create = %v, want a ValidationError for reads[0].quantity", err)
	}
	if _, err := s.Update(p.ID, d); !isField(err, "reads[0].quantity") {
		t.Errorf("Update = %v, want a ValidationError for reads[0].quantity", err)
	}
	if after := readFile(t, s); after != before {
		t.Error("an invalid draft changed the file")
	}
}

func TestStore_deviceLimit(t *testing.T) {
	s := newStore(t)
	full := make([]Device, MaxDevices)
	for i := range full {
		d := validDraft()
		d.Name = fmt.Sprintf("Device %d", i)
		d.Reads = manyReads(MaxReads)
		full[i] = Device{ID: newID(), Draft: d}
	}
	// Saved at once: a hundred saves of their own would only add time.
	if err := s.save(full); err != nil {
		t.Fatal(err)
	}
	d := validDraft()
	d.Name = "One too many"
	if _, err := s.Create(d); !errors.Is(err, ErrLimit) {
		t.Errorf("Create beyond the limit = %v, want ErrLimit", err)
	}
	info, err := os.Stat(s.Path())
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("a file with %d devices of %d saved reads has %d bytes", MaxDevices, MaxReads, info.Size())
	if info.Size() > MaxFileBytes/2 {
		t.Errorf("a full file has %d bytes; MaxFileBytes (%d) leaves too little room", info.Size(), MaxFileBytes)
	}
	if _, err := NewStore(s.dir).List(); err != nil {
		t.Errorf("a full file cannot be read again: %v", err)
	}
}

func TestStore_fileFormat(t *testing.T) {
	s := newStore(t)
	p := create(t, s, validDraft())
	want := fmt.Sprintf(`{
  "schemaVersion": 1,
  "devices": [
    {
      "id": %q,
      "name": "Boiler room meter",
      "host": "192.0.2.10",
      "port": 502,
      "unitId": 1,
      "connectTimeoutMs": 3000,
      "responseTimeoutMs": 2000,
      "reads": [
        {
          "label": "Voltages",
          "table": "inputRegisters",
          "address": 0,
          "quantity": 6
        },
        {
          "label": "Device name",
          "table": "holdingRegisters",
          "address": 52,
          "quantity": 10
        }
      ],
      "createdAt": "2026-10-29T11:00:00.123Z",
      "updatedAt": "2026-10-29T11:00:00.123Z"
    }
  ]
}
`, p.ID)
	if got := readFile(t, s); got != want {
		t.Errorf("file =\n%s\nwant\n%s", got, want)
	}
}

func TestStore_writesPrivateFilesAtomically(t *testing.T) {
	s := newStore(t)
	create(t, s, validDraft())
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != FileName {
		t.Errorf("directory holds %v; want only %s, no temporary file", entries, FileName)
	}
	if runtime.GOOS == "windows" {
		t.Skip("Unix permissions do not apply on Windows")
	}
	assertMode(t, s.dir, 0o700)
	assertMode(t, s.Path(), 0o600)
}

func TestStore_keepsTheModeOfAnExistingDirectory(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix permissions do not apply on Windows")
	}
	s := newStore(t)
	if err := os.Mkdir(s.dir, 0o750); err != nil {
		t.Fatal(err)
	}
	create(t, s, validDraft())
	assertMode(t, s.dir, 0o750)
	assertMode(t, s.Path(), 0o600)
}

func TestStore_failedSaveLeavesTheFileAndNoTemporaryFile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("directory permissions cannot prevent creating files on Windows")
	}
	s := newStore(t)
	create(t, s, validDraft())
	before := readFile(t, s)
	if err := os.Chmod(s.dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(s.dir, 0o700) })
	if f, err := os.CreateTemp(s.dir, "probe"); err == nil {
		// Running as root: permissions do not stop writes.
		f.Close()
		t.Skip("the directory stays writable (running as root?)")
	}
	d := validDraft()
	d.Name = "Second"
	if _, err := s.Create(d); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("Create in a read-only directory = %v, want ErrUnavailable", err)
	}
	if err := os.Chmod(s.dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if after := readFile(t, s); after != before {
		t.Error("a failed save changed the file")
	}
	entries, _ := os.ReadDir(s.dir)
	if len(entries) != 1 {
		t.Errorf("directory holds %v after a failed save; want only %s", entries, FileName)
	}
}

func TestStore_neverOverwritesAFileItCannotUse(t *testing.T) {
	valid := func(id string) string {
		return `{"id":"` + id + `","name":"M","host":"192.0.2.1","port":502,"unitId":1,"connectTimeoutMs":3000,"responseTimeoutMs":2000,"reads":[],"createdAt":"2026-10-29T11:00:00.123Z","updatedAt":"2026-10-29T11:00:00.123Z"}`
	}
	id := strings.Repeat("ab", 16)
	tests := []struct {
		name    string
		content string
		message string
	}{
		{"not JSON", "not json", "not a single JSON object"},
		{"an array", "[]", "not a single JSON object"},
		{"no schema version", `{"devices":[]}`, "schemaVersion is missing"},
		{"a newer schema version", `{"schemaVersion":2,"devices":[],"labels":{}}`, "schemaVersion 2 is not supported"},
		{"an unknown field", `{"schemaVersion":1,"devices":[],"extra":1}`, "unknown field"},
		{"data after the object", `{"schemaVersion":1,"devices":[]} {}`, "after top-level value"},
		{"an invalid ID", `{"schemaVersion":1,"devices":[` + strings.Replace(valid(id), id, "../x", 1) + `]}`, "devices[0].id"},
		{"a duplicate ID", `{"schemaVersion":1,"devices":[` + valid(id) + `,` + strings.Replace(valid(id), `"M"`, `"N"`, 1) + `]}`, "devices[1].id"},
		{"a duplicate name", `{"schemaVersion":1,"devices":[` + valid(id) + `,` + valid(strings.Repeat("cd", 16)) + `]}`, "devices[1].name"},
		{"an invalid saved read", `{"schemaVersion":1,"devices":[` + strings.Replace(valid(id), `"reads":[]`, `"reads":[{"label":"R","table":"coils","address":0,"quantity":2001}]`, 1) + `]}`, "devices[0].reads[0].quantity"},
		{"a saved read without a quantity", `{"schemaVersion":1,"devices":[` + strings.Replace(valid(id), `"reads":[]`, `"reads":[{"label":"R","table":"coils","address":0}]`, 1) + `]}`, "devices[0].reads[0].quantity"},
		{"a device with points", `{"schemaVersion":1,"devices":[` + strings.Replace(valid(id), `"reads":[]`, `"points":[]`, 1) + `]}`, "unknown field"},
		{"a label with white space around it", `{"schemaVersion":1,"devices":[` + strings.Replace(valid(id), `"reads":[]`, `"reads":[{"label":"R ","table":"coils","address":0,"quantity":1}]`, 1) + `]}`, "surrounding white space"},
		{"an invalid host", `{"schemaVersion":1,"devices":[` + strings.Replace(valid(id), "192.0.2.1", "a b", 1) + `]}`, "devices[0].host"},
		{"a name with white space around it", `{"schemaVersion":1,"devices":[` + strings.Replace(valid(id), `"M"`, `" M"`, 1) + `]}`, "surrounding white space"},
		{"a value of the wrong type", `{"schemaVersion":1,"devices":[` + strings.Replace(valid(id), `"port":502`, `"port":"502"`, 1) + `]}`, "port"},
		{"too large", `{"schemaVersion":1,"devices":[]}` + strings.Repeat(" ", MaxFileBytes), "larger than"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newStore(t)
			if err := os.MkdirAll(s.dir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(s.Path(), []byte(tt.content), 0o600); err != nil {
				t.Fatal(err)
			}
			_, err := s.List()
			if !errors.Is(err, ErrUnavailable) || !strings.Contains(err.Error(), tt.message) {
				t.Errorf("List() = %v; want ErrUnavailable mentioning %q", err, tt.message)
			}
			d := validDraft()
			if _, err := s.Create(d); !errors.Is(err, ErrUnavailable) {
				t.Errorf("Create = %v, want ErrUnavailable", err)
			}
			if err := s.Delete(id); !errors.Is(err, ErrUnavailable) {
				t.Errorf("Delete = %v, want ErrUnavailable", err)
			}
			if got := readFile(t, s); got != tt.content {
				t.Error("the file was changed")
			}
		})
	}
}

func TestStore_aDirectoryInPlaceOfTheFile(t *testing.T) {
	s := newStore(t)
	if err := os.MkdirAll(s.Path(), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := s.List(); !errors.Is(err, ErrUnavailable) {
		t.Errorf("List() = %v, want ErrUnavailable", err)
	}
	if _, err := s.Create(validDraft()); !errors.Is(err, ErrUnavailable) {
		t.Errorf("Create = %v, want ErrUnavailable", err)
	}
}

func TestStore_concurrentChangesAreAllKept(t *testing.T) {
	s := newStore(t)
	const n = 20
	var wg sync.WaitGroup
	ids := make([]string, n)
	errs := make([]error, n)
	for i := range n {
		wg.Go(func() {
			d := validDraft()
			d.Name = fmt.Sprintf("Device %02d", i)
			p, err := s.Create(d)
			ids[i], errs[i] = p.ID, err
			if err == nil {
				d.Host = "192.0.2.99"
				_, errs[i] = s.Update(p.ID, d)
			}
		})
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("goroutine %d: %v", i, err)
		}
	}
	all, err := s.List()
	if err != nil || len(all) != n {
		t.Fatalf("List = %d devices, %v; want %d", len(all), err, n)
	}
	for _, p := range all {
		if p.Host != "192.0.2.99" || !slices.Contains(ids, p.ID) {
			t.Errorf("device %+v lost an update", p)
		}
	}
}

func FuzzDecode(f *testing.F) {
	s := NewStore(f.TempDir())
	if _, err := s.Create(validDraft()); err != nil {
		f.Fatal(err)
	}
	data, err := os.ReadFile(s.Path())
	if err != nil {
		f.Fatal(err)
	}
	f.Add(data)
	f.Add([]byte(`{"schemaVersion":1,"devices":[]}`))
	f.Add([]byte(`{"schemaVersion":1,"devices":null}`))
	f.Add([]byte(`{"schemaVersion":2}`))
	f.Fuzz(func(t *testing.T, data []byte) {
		all, err := decode(data)
		if err != nil {
			return
		}
		// Whatever is accepted is valid and survives a round trip.
		again, err := encode(all)
		if err != nil {
			t.Fatalf("encode an accepted file: %v", err)
		}
		back, err := decode(again)
		if err != nil {
			t.Fatalf("decode a re-encoded file: %v", err)
		}
		if len(back) != len(all) {
			t.Fatalf("round trip: %d devices, want %d", len(back), len(all))
		}
		for i := range all {
			if !equal(back[i], all[i]) {
				t.Fatalf("round trip changed device %d: %+v, want %+v", i, back[i], all[i])
			}
		}
	})
}

func equal(a, b Device) bool {
	return a.ID == b.ID && a.Name == b.Name && a.Host == b.Host && a.Port == b.Port && a.UnitID == b.UnitID &&
		a.ConnectTimeoutMs == b.ConnectTimeoutMs && a.ResponseTimeoutMs == b.ResponseTimeoutMs &&
		slices.Equal(a.Reads, b.Reads) && a.CreatedAt.Equal(b.CreatedAt) && a.UpdatedAt.Equal(b.UpdatedAt)
}

func readFile(t *testing.T, s *Store) string {
	t.Helper()
	data, err := os.ReadFile(s.Path())
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func assertMode(t *testing.T, path string, want os.FileMode) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != want {
		t.Errorf("mode of %s = %o, want %o", filepath.Base(path), got, want)
	}
}

func isField(err error, field string) bool {
	var ve *ValidationError
	return errors.As(err, &ve) && ve.Field == field
}
