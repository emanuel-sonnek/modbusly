//go:build release

package main

// Checks of the release artefacts that GoReleaser writes into dist/
// (.goreleaser.yaml): checksums, archive names and contents, file modes,
// build settings, the version stamp, the license notices, and the embedded
// web interface in every binary. They read the files only, so they check
// the binaries of all six targets on any machine; the binary of the machine
// running the test is also started. The release workflow runs them after
// the build (docs/releasing.md). Run them locally with
//
//	MODBUSLY_RELEASE_DIR="$PWD/dist" go test -tags release -run '^TestRelease' ./cmd/modbusly
//
// after npm run build and GoReleaser, so that internal/webui/dist is the
// frontend the binaries embed. Without MODBUSLY_RELEASE_DIR the tests fail
// instead of being skipped, so a job that lost its artefacts cannot pass.

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"debug/buildinfo"
	"debug/macho"
	"debug/pe"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

const releaseDirEnv = "MODBUSLY_RELEASE_DIR"

// releaseTargets are the six supported targets (README.md, Supported
// platforms).
var releaseTargets = []struct{ goos, goarch string }{
	{"linux", "amd64"}, {"linux", "arm64"},
	{"windows", "amd64"}, {"windows", "arm64"},
	{"darwin", "amd64"}, {"darwin", "arm64"},
}

// semVer is a release version as the release workflow accepts it: SemVer
// 2.0.0 without build metadata, which image tags cannot carry.
var semVer = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*)?$`)

type archiveEntry struct {
	mode     fs.FileMode
	modified time.Time
	owner    string // "uid:gid" in tar archives, empty in zip archives
	data     []byte
}

type release struct {
	dir     string
	version string
}

func openRelease(t *testing.T) release {
	t.Helper()
	dir := os.Getenv(releaseDirEnv)
	if dir == "" {
		t.Fatalf("%s is not set; point it at the dist directory GoReleaser wrote", releaseDirEnv)
	}
	if !filepath.IsAbs(dir) {
		t.Fatalf("%s = %q, want an absolute path", releaseDirEnv, dir)
	}
	var meta struct {
		ProjectName string `json:"project_name"`
		Version     string `json:"version"`
	}
	data, err := os.ReadFile(filepath.Join(dir, "metadata.json"))
	if err != nil {
		t.Fatalf("read GoReleaser metadata: %v", err)
	}
	if err := json.Unmarshal(data, &meta); err != nil {
		t.Fatalf("metadata.json: %v", err)
	}
	if meta.ProjectName != "modbusly" || !semVer.MatchString(meta.Version) {
		t.Fatalf("metadata.json names project %q, version %q; want modbusly and a SemVer version without build metadata", meta.ProjectName, meta.Version)
	}
	return release{dir: dir, version: meta.Version}
}

// archiveName is the file name .goreleaser.yaml gives the archive of a
// target.
func (r release) archiveName(goos, goarch string) string {
	ext := ".tar.gz"
	if goos == "windows" {
		ext = ".zip"
	}
	return "modbusly_" + r.version + "_" + goos + "_" + goarch + ext
}

func TestRelease_checksumsCoverExactlyTheArchives(t *testing.T) {
	r := openRelease(t)

	f, err := os.Open(filepath.Join(r.dir, "checksums.txt"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	listed := map[string]string{}
	line := regexp.MustCompile(`^([0-9a-f]{64})  ([^/\\]+)$`)
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		m := line.FindStringSubmatch(sc.Text())
		if m == nil {
			t.Fatalf("checksums.txt: malformed line %q", sc.Text())
		}
		if _, dup := listed[m[2]]; dup {
			t.Errorf("checksums.txt lists %s twice", m[2])
		}
		listed[m[2]] = m[1]
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}

	var want []string
	for _, target := range releaseTargets {
		want = append(want, r.archiveName(target.goos, target.goarch))
	}
	var got []string
	for name := range listed {
		got = append(got, name)
	}
	slices.Sort(want)
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Fatalf("checksums.txt lists %q, want %q", got, want)
	}

	// No other archive lies next to them, for example from an earlier build.
	for _, pattern := range []string{"*.tar.gz", "*.zip"} {
		matches, err := filepath.Glob(filepath.Join(r.dir, pattern))
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range matches {
			if _, ok := listed[filepath.Base(m)]; !ok {
				t.Errorf("archive %s is not in checksums.txt", filepath.Base(m))
			}
		}
	}

	for name, sum := range listed {
		data, err := os.ReadFile(filepath.Join(r.dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if got := sha256.Sum256(data); hex.EncodeToString(got[:]) != sum {
			t.Errorf("%s: SHA-256 %x, checksums.txt says %s", name, got, sum)
		}
	}
}

func TestRelease_archives(t *testing.T) {
	r := openRelease(t)
	license := readRepoFile(t, "LICENSE")
	readme := readRepoFile(t, "README.md")
	frontend := frontendFiles(t)
	toolchain := goModToolchain(t)

	for _, target := range releaseTargets {
		name := r.archiveName(target.goos, target.goarch)
		t.Run(name, func(t *testing.T) {
			entries := readArchive(t, filepath.Join(r.dir, name))

			// One directory named like the archive, holding exactly these
			// four regular files; nothing outside it, no links.
			dir := strings.TrimSuffix(strings.TrimSuffix(name, ".zip"), ".tar.gz")
			binary := dir + "/modbusly"
			if target.goos == "windows" {
				binary += ".exe"
			}
			wantModes := map[string]fs.FileMode{
				binary:                          0o755,
				dir + "/LICENSE":                0o644,
				dir + "/README.md":              0o644,
				dir + "/THIRD_PARTY_NOTICES.md": 0o644,
			}
			var names []string
			for n := range entries {
				names = append(names, n)
			}
			var wantNames []string
			for n := range wantModes {
				wantNames = append(wantNames, n)
			}
			slices.Sort(names)
			slices.Sort(wantNames)
			if !slices.Equal(names, wantNames) {
				t.Fatalf("entries %q, want %q", names, wantNames)
			}

			var modified time.Time
			for n, e := range entries {
				if e.mode != wantModes[n] {
					t.Errorf("%s: mode %v, want %v", n, e.mode, wantModes[n])
				}
				if e.owner != "" && e.owner != "0:0" {
					t.Errorf("%s: owner %s, want 0:0", n, e.owner)
				}
				// Every file carries the commit time, so the archive does
				// not depend on when it was built.
				if modified.IsZero() {
					modified = e.modified
				} else if !e.modified.Equal(modified) {
					t.Errorf("%s: modified %v, want %v like the other files", n, e.modified, modified)
				}
			}

			if !bytes.Equal(entries[dir+"/LICENSE"].data, license) {
				t.Error("LICENSE differs from the repository's")
			}
			if !bytes.Equal(entries[dir+"/README.md"].data, readme) {
				t.Error("README.md differs from the repository's")
			}
			checkNotices(t, entries[dir+"/THIRD_PARTY_NOTICES.md"].data, toolchain, frontend["third-party-licenses.md"])
			checkBinary(t, entries[binary].data, target.goos, target.goarch, toolchain, frontend)
			if target.goos == "windows" {
				checkWindowsResources(t, entries[binary].data, r.version)
			}

			if target.goos == runtime.GOOS && target.goarch == runtime.GOARCH {
				checkVersionOutput(t, entries[binary].data, r.version)
			}
		})
	}
}

// checkBinary checks the build settings of a release binary and that it
// embeds every file of the frontend build byte for byte (go:embed stores
// files uncompressed).
func checkBinary(t *testing.T, bin []byte, goos, goarch, toolchain string, frontend map[string][]byte) {
	t.Helper()
	info, err := buildinfo.Read(bytes.NewReader(bin))
	if err != nil {
		t.Fatalf("read build information: %v", err)
	}
	if info.GoVersion != toolchain {
		t.Errorf("built with %s, want %s (toolchain of go.mod)", info.GoVersion, toolchain)
	}
	if info.Path != "github.com/emanuel-sonnek/modbusly/cmd/modbusly" {
		t.Errorf("main package %s, want github.com/emanuel-sonnek/modbusly/cmd/modbusly", info.Path)
	}
	settings := map[string]string{}
	for _, s := range info.Settings {
		settings[s.Key] = s.Value
	}
	for k, v := range map[string]string{"CGO_ENABLED": "0", "-trimpath": "true", "GOOS": goos, "GOARCH": goarch} {
		if settings[k] != v {
			t.Errorf("build setting %s = %q, want %q", k, settings[k], v)
		}
	}
	if tags := strings.Split(settings["-tags"], ","); !slices.Contains(tags, "embedui") {
		t.Errorf("build tags %q, want embedui", settings["-tags"])
	}
	for _, d := range info.Deps {
		t.Errorf("module dependency %s %s linked into the binary", d.Path, d.Version)
	}

	// Apple silicon runs only signed arm64 code; the Go linker signs
	// darwin/arm64 binaries ad hoc, and nothing after it may remove that.
	if goos == "darwin" && goarch == "arm64" && !hasCodeSignature(t, bin) {
		t.Error("darwin/arm64 binary has no code signature (LC_CODE_SIGNATURE)")
	}

	for name, data := range frontend {
		if !bytes.Contains(bin, data) {
			t.Errorf("frontend file %s is not embedded", name)
		}
	}
}

// checkWindowsResources checks that a Windows binary carries the resources
// of scripts/windows-resources.sh: a resource section with the icon and the
// version information naming the product and the release version (stored as
// UTF-16LE strings).
func checkWindowsResources(t *testing.T, bin []byte, version string) {
	t.Helper()
	f, err := pe.NewFile(bytes.NewReader(bin))
	if err != nil {
		t.Fatalf("read PE binary: %v", err)
	}
	section := f.Section(".rsrc")
	if section == nil {
		t.Fatal("no resource section (.rsrc): icon and version information missing")
	}
	data, err := section.Data()
	if err != nil {
		t.Fatalf("read resource section: %v", err)
	}
	// go-winres stores the 256 px icon image as PNG.
	if !bytes.Contains(data, []byte("\x89PNG\r\n\x1a\n")) {
		t.Error("resource section lacks the application icon (winres/icon-256.png)")
	}
	for _, s := range []string{"ProductName", "Modbusly", "ProductVersion", version} {
		if !bytes.Contains(data, utf16LE(s)) {
			t.Errorf("version information lacks %q", s)
		}
	}
}

func utf16LE(s string) []byte {
	b := make([]byte, 0, 2*len(s))
	for _, r := range s {
		b = append(b, byte(r), byte(r>>8))
	}
	return b
}

// hasCodeSignature reports whether a Mach-O binary has a code signature
// load command.
func hasCodeSignature(t *testing.T, bin []byte) bool {
	t.Helper()
	const lcCodeSignature = 0x1d
	f, err := macho.NewFile(bytes.NewReader(bin))
	if err != nil {
		t.Fatalf("read Mach-O binary: %v", err)
	}
	for _, l := range f.Loads {
		if raw := l.Raw(); len(raw) >= 4 && f.ByteOrder.Uint32(raw) == lcCodeSignature {
			return true
		}
	}
	return false
}

// checkNotices checks that THIRD_PARTY_NOTICES.md holds the Go license of
// the build toolchain and every package of the frontend's license list.
func checkNotices(t *testing.T, notices []byte, toolchain string, webLicenses []byte) {
	t.Helper()
	text := string(notices)
	if !strings.Contains(text, "## Go standard library and runtime ("+toolchain+")") {
		t.Errorf("THIRD_PARTY_NOTICES.md does not name the Go standard library of %s", toolchain)
	}
	if !strings.Contains(text, "Copyright 2009 The Go Authors.") {
		t.Error("THIRD_PARTY_NOTICES.md lacks the Go license")
	}
	packages := regexp.MustCompile(`(?m)^## (.+)$`).FindAllStringSubmatch(string(webLicenses), -1)
	if len(packages) == 0 {
		t.Fatal("third-party-licenses.md of the frontend lists no package")
	}
	for _, p := range packages {
		if !strings.Contains(text, "\n### "+p[1]+"\n") {
			t.Errorf("THIRD_PARTY_NOTICES.md lacks %s", p[1])
		}
	}
	for _, css := range []string{"### tailwindcss - ", "### tw-animate-css - "} {
		if !strings.Contains(text, css) {
			t.Errorf("THIRD_PARTY_NOTICES.md lacks the stylesheet package %s", strings.TrimPrefix(css, "### "))
		}
	}
}

// checkVersionOutput runs the binary for this machine and checks its
// version stamp.
func checkVersionOutput(t *testing.T, bin []byte, version string) {
	t.Helper()
	exe := filepath.Join(t.TempDir(), "modbusly")
	if runtime.GOOS == "windows" {
		exe += ".exe"
	}
	if err := os.WriteFile(exe, bin, 0o755); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(exe, "version").CombinedOutput()
	if err != nil {
		t.Fatalf("modbusly version: %v; output: %s", err, out)
	}
	if want := "modbusly " + version + "\nweb interface: embedded\n"; string(out) != want {
		t.Errorf("modbusly version printed %q, want %q", out, want)
	}
}

func readArchive(t *testing.T, file string) map[string]archiveEntry {
	t.Helper()
	var entries map[string]archiveEntry
	var err error
	if strings.HasSuffix(file, ".zip") {
		entries, err = readZip(file)
	} else {
		entries, err = readTarGz(file)
	}
	if err != nil {
		t.Fatalf("%s: %v", filepath.Base(file), err)
	}
	return entries
}

func readTarGz(file string) (map[string]archiveEntry, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return nil, err
	}
	tr := tar.NewReader(gz)
	entries := map[string]archiveEntry{}
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return entries, nil
		}
		if err != nil {
			return nil, err
		}
		if h.Typeflag != tar.TypeReg {
			return nil, errors.New(h.Name + ": not a regular file")
		}
		if err := addEntry(entries, h.Name); err != nil {
			return nil, err
		}
		data, err := io.ReadAll(tr)
		if err != nil {
			return nil, err
		}
		entries[h.Name] = archiveEntry{
			mode:     fs.FileMode(h.Mode).Perm(),
			modified: h.ModTime,
			owner:    strconv.Itoa(h.Uid) + ":" + strconv.Itoa(h.Gid),
			data:     data,
		}
	}
}

func readZip(file string) (map[string]archiveEntry, error) {
	zr, err := zip.OpenReader(file)
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	entries := map[string]archiveEntry{}
	for _, f := range zr.File {
		if !f.Mode().IsRegular() {
			return nil, errors.New(f.Name + ": not a regular file")
		}
		if err := addEntry(entries, f.Name); err != nil {
			return nil, err
		}
		rc, err := f.Open()
		if err != nil {
			return nil, err
		}
		data, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			return nil, err
		}
		entries[f.Name] = archiveEntry{mode: f.Mode().Perm(), modified: f.Modified, data: data}
	}
	return entries, nil
}

// addEntry refuses names that could leave the extraction directory and
// duplicates.
func addEntry(entries map[string]archiveEntry, name string) error {
	if !fs.ValidPath(name) || strings.Contains(name, `\`) || path.Clean(name) != name {
		return errors.New(name + ": unsafe path")
	}
	if _, dup := entries[name]; dup {
		return errors.New(name + ": duplicate entry")
	}
	return nil
}

func readRepoFile(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// frontendFiles reads the frontend build the binaries embed.
func frontendFiles(t *testing.T) map[string][]byte {
	t.Helper()
	root := filepath.Join("..", "..", "internal", "webui", "dist")
	files := map[string][]byte{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		files[filepath.ToSlash(rel)] = data
		return nil
	})
	if err != nil {
		t.Fatalf("read the frontend build: %v", err)
	}
	for _, required := range []string{"index.html", "third-party-licenses.md"} {
		if _, ok := files[required]; !ok {
			t.Fatalf("frontend build has no %s; run npm run build in web/", required)
		}
	}
	return files
}

// goModToolchain returns the toolchain line of go.mod, which release builds
// must use.
func goModToolchain(t *testing.T) string {
	t.Helper()
	m := regexp.MustCompile(`(?m)^toolchain (go\S+)$`).FindSubmatch(readRepoFile(t, "go.mod"))
	if m == nil {
		t.Fatal("go.mod has no toolchain line")
	}
	return string(m[1])
}
