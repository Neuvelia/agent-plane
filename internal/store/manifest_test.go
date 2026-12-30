package store

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/resume"
)

// Store part of F3.3 criterion 17: every launch setting and every graph input
// is read back as it was written.
func TestResumeRestoresLaunchContext(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	dir := t.TempDir()
	want := Manifest{
		GraphPath: filepath.Join(dir, "graph.yaml"), WorkspacePath: dir,
		RedactEnv: []string{"TOKEN"}, RunTimeout: 90*time.Second + 1, CancelGrace: 7 * time.Second,
		Adapters:     []ManifestAdapter{{ID: "codex", Binary: filepath.Join(dir, "codex")}, {ID: "opencode", Binary: filepath.Join(dir, "opencode"), Option: "provider/model"}},
		WorktreeRoot: filepath.Join(dir, "trees"), RetainWorktrees: "always",
		RecordValues: true, RecordDiffs: true, KeepShellLogs: true, PolicyMode: "enforce",
	}
	inputs := map[string]graph.Value{"job": graph.NewStringValue("build"), "dry": graph.NewBooleanValue(false)}
	openResumableRun(t, s, want, inputs)
	got, err := s.ReadManifest(runA)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.GraphInputs) != len(inputs) {
		t.Fatalf("graph inputs %v", got.GraphInputs)
	}
	for name, hash := range got.GraphInputs {
		if value, state, err := s.ReadValue(runA, hash); err != nil || state != resume.ValueFileVerified || !reflect.DeepEqual(value, inputs[name]) {
			t.Errorf("input %s: %#v %v %v", name, value, state, err)
		}
	}
	want.FormatVersion, want.RunID, want.GraphInputs = ManifestVersion, runA, got.GraphInputs
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("manifest\n%+v\nwant\n%+v", got, want)
	}
}

func TestReadManifestRefusesWhatItCannotTrust(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	openResumableRun(t, s, testManifest(t), nil)
	path := filepath.Join(s.Dir, runA, manifestFile)
	valid, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]map[string]any{
		"another run":    {"run_id": runB},
		"relative graph": {"graph_path": "graph.yaml"},
		"no workspace":   {"workspace_path": ""},
		"bad hash":       {"graph_inputs": map[string]string{"job": "../x"}},
		"no grace":       {"cancel_grace_ns": 0},
		"negative limit": {"run_timeout_ns": -1},
		"unknown field":  {"api_key": "x"},
	} {
		if _, err := readChanged(t, s, path, valid, change); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	var unsupported *UnsupportedManifestError
	if _, err := readChanged(t, s, path, valid, map[string]any{"format_version": 3, "new_field": true}); !errors.As(err, &unsupported) || unsupported.Version != 3 {
		t.Errorf("a newer format gave %v", err)
	}
	if err := os.WriteFile(path, valid[:len(valid)/2], 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReadManifest(runA); err == nil || errors.Is(err, ErrNoManifest) {
		t.Errorf("a torn manifest gave %v", err)
	}
}

func readChanged(t *testing.T, s Store, path string, valid []byte, change map[string]any) (Manifest, error) {
	t.Helper()
	var fields map[string]any
	if err := json.Unmarshal(valid, &fields); err != nil {
		t.Fatal(err)
	}
	for name, value := range change {
		fields[name] = value
	}
	data, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return s.ReadManifest(runA)
}

func TestManifestAndInputsAreWrittenBeforeTheLog(t *testing.T) {
	dir := t.TempDir()
	rec := &recFS{dir: dir}
	openResumableRun(t, Store{Dir: dir, fs: rec}, testManifest(t), map[string]graph.Value{"job": graph.NewStringValue("x")})
	manifest, log := slices.Index(rec.ops, "write-sync-"+manifestFile), slices.Index(rec.ops, "create-log")
	value := slices.IndexFunc(rec.ops, func(op string) bool { return strings.HasPrefix(op, "write-sync-"+artifactTempStart) })
	if value < 0 || manifest < value || log < manifest {
		t.Fatalf("order: %v", rec.ops)
	}
}

// manifestlessFS cannot write the manifest.
type manifestlessFS struct{ osFS }

func (f manifestlessFS) WriteFileSync(path string, data []byte) error {
	if filepath.Base(path) == manifestFile {
		return errors.New("disk full")
	}
	return f.osFS.WriteFileSync(path, data)
}

// Without its manifest the run could not be resumed, so it does not begin: the
// first event is refused and the runtime then starts nothing.
func TestRunWithoutItsManifestIsNotStored(t *testing.T) {
	s := Store{Dir: t.TempDir(), fs: manifestlessFS{}}
	w := s.NewResumableWriter([]byte("schema_version: 0\n"), testManifest(t), nil)
	if err := w.Append(started(runA, time.Now().UTC())); err == nil || !strings.Contains(err.Error(), "resume manifest") {
		t.Fatalf("append: %v", err)
	}
	_ = w.Close()
	if runs, err := s.List(); err != nil || (publishByRename && len(runs) != 0) {
		t.Fatalf("listed %+v, %v", runs, err)
	}
}

// failingFS fails one step of the creation.
type failingFS struct {
	osFS
	storeDir string
	step     string
}

func (f failingFS) CreateLog(path string) (logFile, error) {
	if f.step == "log" {
		return nil, errors.New("disk full")
	}
	return f.osFS.CreateLog(path)
}

func (f failingFS) SyncDir(path string) error {
	if f.step == "store sync" && path == f.storeDir {
		return errors.New("disk full")
	}
	return f.osFS.SyncDir(path)
}

func TestFailedCreationLeavesNoPrivateFile(t *testing.T) {
	for _, step := range []string{"log", "store sync"} {
		dir := t.TempDir()
		s := Store{Dir: dir, fs: failingFS{storeDir: dir, step: step}}
		w := s.NewResumableWriter([]byte("schema_version: 0\n"), testManifest(t), map[string]graph.Value{"job": graph.NewStringValue("x")})
		if err := w.Append(started(runA, time.Now().UTC())); err == nil {
			t.Fatalf("%s: the failure was not reported", step)
		}
		_ = w.Close()
		for _, pattern := range []string{filepath.Join(dir, "*", valuesDir), filepath.Join(dir, "*", manifestFile), filepath.Join(dir, ".*", valuesDir)} {
			if left, err := filepath.Glob(pattern); err != nil || len(left) != 0 {
				t.Errorf("%s: left %v, %v", step, left, err)
			}
		}
	}
}

func TestManifestRefusesAPathItCannotRestore(t *testing.T) {
	manifest := testManifest(t)
	manifest.WorktreeRoot = filepath.Join(manifest.WorkspacePath, "a\xffb")
	w := Store{Dir: t.TempDir()}.NewResumableWriter([]byte("schema_version: 0\n"), manifest, nil)
	if err := w.Append(started(runA, time.Now().UTC())); err == nil || !strings.Contains(err.Error(), "UTF-8") {
		t.Fatalf("append: %v", err)
	}
	_ = w.Close()
}

func TestPruneRemovesValueFilesAndManifest(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	now := time.Now().UTC()
	w := openResumableRun(t, s, testManifest(t), nil)
	keepValue(t, w, graph.NewStringValue("x"))
	if err := w.Append(finished(runA, 2, "succeeded", now.Add(-48*time.Hour))); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	setRetention(t, s, Retention{MaxAgeDays: 1})
	plan, err := s.PlanPrune(context.Background(), now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Prune(context.Background(), plan); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(s.Dir, runA)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the run directory is still there: %v", err)
	}
}

// roadmap: F3.5a-AC2, F3.5a-AC8
// keep_check_output moves the manifest to format 2; without it the file is the
// format an older build reads.
func TestManifestFormatFollowsKeepCheckOutput(t *testing.T) {
	for _, keep := range []bool{false, true} {
		s := Store{Dir: t.TempDir()}
		want := testManifest(t)
		want.KeepCheckOutput = keep
		openResumableRun(t, s, want, nil)
		path := filepath.Join(s.Dir, runA, manifestFile)
		written, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		got, err := s.ReadManifest(runA)
		format := 1
		if keep {
			format = 2
		}
		if err != nil || got.FormatVersion != format || got.KeepCheckOutput != keep || strings.Contains(string(written), "keep_check_output") != keep {
			t.Fatalf("keep=%v: %+v, %v in %s", keep, got, err, written)
		}
		if _, err := readChanged(t, s, path, written, map[string]any{"format_version": 3 - format}); err == nil {
			t.Errorf("keep=%v was accepted as format %d", keep, 3-format)
		}
	}
}
