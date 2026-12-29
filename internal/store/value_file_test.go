package store

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/resume"
	"github.com/Neuvelia/tarmind/internal/testenv"
)

func must(t *testing.T) func(graph.Value, error) graph.Value {
	return func(value graph.Value, err error) graph.Value {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
}

// testManifest has only the settings a reader requires.
func testManifest(t *testing.T) Manifest {
	dir := t.TempDir()
	return Manifest{GraphPath: filepath.Join(dir, "graph.yaml"), WorkspacePath: dir, CancelGrace: 5 * time.Second}
}

// openResumableRun returns a writer whose run directory exists.
func openResumableRun(t *testing.T, s Store, manifest Manifest, inputs map[string]graph.Value) *Writer {
	t.Helper()
	w := s.NewResumableWriter([]byte("schema_version: 0\n"), manifest, inputs)
	if err := w.Append(started(runA, time.Now().UTC())); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = w.Close() })
	return w
}

func keepValue(t *testing.T, w *Writer, value graph.Value) string {
	t.Helper()
	hash, err := w.KeepValue(value)
	if err != nil {
		t.Fatal(err)
	}
	return hash
}

func TestValueFileRestoresEveryTypeExactly(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	w := openResumableRun(t, s, testManifest(t), nil)
	ok := must(t)
	for name, value := range map[string]graph.Value{
		"string":        graph.NewStringValue("line\n<&>\u2028\x00 zażółć"),
		"empty string":  graph.NewStringValue(""),
		"invalid UTF-8": graph.NewStringValue("a\xff\xfeb"),
		"number":        ok(graph.NewNumberValue(json.Number("1.50e+3"))),
		"false":         graph.NewBooleanValue(false),
		"true":          graph.NewBooleanValue(true),
		"json":          ok(graph.NewJSONValue(json.RawMessage(`{ "b" : 1.0, "a": "<\u00e9>" }`))),
		"json null":     ok(graph.NewJSONValue(json.RawMessage(`null`))),
		"artifact":      ok(graph.NewArtifactRefValue("sha256-x")),
	} {
		got, state, err := s.ReadValue(runA, keepValue(t, w, value))
		if err != nil || state != resume.ValueFileVerified || !reflect.DeepEqual(got, value) {
			t.Errorf("%s: %#v, state %v, %v; want %#v", name, got, state, err, value)
		}
	}
}

func TestEqualValuesShareOneFile(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	w := openResumableRun(t, s, testManifest(t), map[string]graph.Value{"job": graph.NewStringValue("x")})
	first, second := keepValue(t, w, graph.NewStringValue("x")), keepValue(t, w, graph.NewStringValue("x"))
	if first != second {
		t.Fatal("equal values have different hashes")
	}
	entries, err := os.ReadDir(filepath.Join(s.Dir, runA, valuesDir))
	if err != nil || len(entries) != 1 {
		t.Fatalf("values holds %v, %v", entries, err)
	}
}

func TestReadValueReportsMissingAndCorruptFiles(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	w := openResumableRun(t, s, testManifest(t), nil)
	absent := strings.Repeat("0", 64)
	if _, state, err := s.ReadValue(runA, absent); state != resume.ValueFileMissing || err != nil {
		t.Fatalf("no values directory: %v %v", state, err)
	}
	hash := keepValue(t, w, graph.NewStringValue("x"))
	if _, state, err := s.ReadValue(runA, absent); state != resume.ValueFileMissing || err != nil {
		t.Fatalf("no such file: %v %v", state, err)
	}
	path := filepath.Join(s.Dir, runA, valuesDir, hash+valueFileSuffix)
	tampered := []byte(`{"type":"string","text":"y"}`)
	if err := os.WriteFile(path, tampered, 0o600); err != nil {
		t.Fatal(err)
	}
	if value, state, err := s.ReadValue(runA, hash); state != resume.ValueFileCorrupt || err != nil || value.Type() != "" {
		t.Fatalf("changed file: %#v %v %v", value, state, err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != string(tampered) {
		t.Fatalf("a read changed the corrupt file: %s %v", data, err)
	}
	for _, bad := range []string{"", "../resume", strings.Repeat("A", 64), absent + "0"} {
		if _, _, err := s.ReadValue(runA, bad); err == nil {
			t.Errorf("hash %q was accepted", bad)
		}
	}
	if _, _, err := s.ReadValue("../x", absent); err == nil {
		t.Error("an invalid run ID was accepted")
	}
}

func TestDecodeValueRefusesContentThatHoldsNoValue(t *testing.T) {
	for _, content := range []string{
		``, `{}`, `{"type":"string"}`, `{"type":"string","text":"a","base64":"YQ=="}`, `{"type":"other","text":"a"}`,
		`{"type":"number","text":"x"}`, `{"type":"boolean","text":"yes"}`, `{"type":"json","text":"{"}`,
		`{"type":"string","text":"a","more":1}`, `{"type":"string","text":"a"} {}`,
	} {
		if value, err := decodeValue([]byte(content)); err == nil {
			t.Errorf("%s was read as %#v", content, value)
		}
	}
}

func TestReadValueRefusesASymlink(t *testing.T) {
	testenv.RequireDarwinOrLinux(t, "creating a symlink needs a privilege on Windows")
	s := Store{Dir: t.TempDir()}
	w := openResumableRun(t, s, testManifest(t), nil)
	hash := keepValue(t, w, graph.NewStringValue("x"))
	path := filepath.Join(s.Dir, runA, valuesDir, hash+valueFileSuffix)
	outside := filepath.Join(t.TempDir(), "outside")
	if err := os.Rename(path, outside); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, path); err != nil {
		t.Fatal(err)
	}
	if _, state, err := s.ReadValue(runA, hash); err == nil || state == resume.ValueFileVerified {
		t.Fatalf("a link was followed: %v %v", state, err)
	}
}

// A file left by another process is not trusted: writing the same value again
// replaces it.
func TestKeepValueReplacesAFileOfAnotherWriter(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	w := openResumableRun(t, s, testManifest(t), nil)
	hash := keepValue(t, w, graph.NewStringValue("x"))
	runDir := filepath.Join(s.Dir, runA)
	if err := os.WriteFile(filepath.Join(runDir, valuesDir, hash+valueFileSuffix), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	later := &launchRecord{kept: map[string]bool{}}
	if _, err := later.keep(s.ops(), runDir, graph.NewStringValue("x")); err != nil {
		t.Fatal(err)
	}
	if _, state, err := s.ReadValue(runA, hash); state != resume.ValueFileVerified || err != nil {
		t.Fatalf("%v %v", state, err)
	}
}

func TestOrdinaryWriterKeepsNoValues(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	w := s.NewWriter([]byte("schema_version: 0\n"))
	if err := w.Append(started(runA, time.Now().UTC())); err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	if _, err := w.KeepValue(graph.NewStringValue("x")); !errors.Is(err, errNotResumable) {
		t.Fatalf("%v", err)
	}
	for _, name := range []string{valuesDir, manifestFile} {
		if _, err := os.Lstat(filepath.Join(s.Dir, runA, name)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s exists in an ordinary run: %v", name, err)
		}
	}
	if _, err := s.ReadManifest(runA); !errors.Is(err, ErrNoManifest) {
		t.Fatalf("%v", err)
	}
}

func TestValueFilesAndManifestArePrivate(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no permission bits")
	}
	s := Store{Dir: t.TempDir()}
	w := openResumableRun(t, s, testManifest(t), nil)
	hash := keepValue(t, w, graph.NewStringValue("x"))
	for path, want := range map[string]os.FileMode{
		manifestFile: 0o600, valuesDir: 0o700, filepath.Join(valuesDir, hash+valueFileSuffix): 0o600,
	} {
		info, err := os.Lstat(filepath.Join(s.Dir, runA, path))
		if err != nil || info.Mode().Perm() != want {
			t.Errorf("%s: %v, want mode %o, %v", path, info, want, err)
		}
	}
}
