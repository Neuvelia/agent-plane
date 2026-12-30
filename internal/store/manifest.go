package store

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

const (
	manifestFile = "resume.json"
	// ManifestVersion is the format this build writes unless a launch setting
	// needs a later one.
	ManifestVersion = 1
	// manifestVersionCheckOutput is the format of a manifest that sets
	// keep_check_output, so an older build refuses it instead of dropping the
	// setting (ADR-0099). This build reads both formats.
	manifestVersionCheckOutput = 2
	// maxManifestBytes bounds what ReadManifest accepts.
	maxManifestBytes = 1 << 20
)

// Manifest is the launch context of a run started with --resumable: what a new
// process needs to continue it and the event log does not hold (F3.3 FR4,
// ADR-0070 decision 4). It holds local paths and variable names, never a secret
// value or a credential. A reader treats every field as untrusted input.
type Manifest struct {
	// FormatVersion, RunID and GraphInputs are set by the writer. GraphInputs maps
	// each supplied graph input to the hash of its value file.
	FormatVersion int               `json:"format_version"`
	RunID         string            `json:"run_id"`
	GraphInputs   map[string]string `json:"graph_inputs"`
	// GraphPath is the absolute path of the graph file. WorkspacePath is the
	// runner's working directory, which relative paths of the graph start from.
	GraphPath     string `json:"graph_path"`
	WorkspacePath string `json:"workspace_path"`
	// RedactEnv holds the --redact-env names, without values.
	RedactEnv []string `json:"redact_env"`
	// RunTimeout is the --run-timeout cap; zero means none was given.
	RunTimeout  time.Duration `json:"run_timeout_ns"`
	CancelGrace time.Duration `json:"cancel_grace_ns"`
	// Adapters are the Agent adapters the run could use, sorted by ID.
	Adapters []ManifestAdapter `json:"adapters"`
	// WorktreeRoot is --worktree-root as given; empty means the default.
	WorktreeRoot    string `json:"worktree_root"`
	RetainWorktrees string `json:"retain_worktrees"`
	RecordValues    bool   `json:"record_values"`
	RecordDiffs     bool   `json:"record_diffs"`
	KeepShellLogs   bool   `json:"keep_shell_logs"`
	// KeepCheckOutput is --keep-check-output; only format 2 holds it.
	KeepCheckOutput bool `json:"keep_check_output,omitempty"`
	// PolicyMode is --policy-mode, so that a resume cannot weaken it unnoticed.
	PolicyMode string `json:"policy_mode"`
}

// ManifestAdapter is one selected adapter with its binary and, for an adapter
// that has one, its option (the model of OpenCode).
type ManifestAdapter struct {
	ID     string `json:"id"`
	Binary string `json:"binary"`
	Option string `json:"option,omitempty"`
}

// ErrNoManifest means that the run was not started with --resumable.
var ErrNoManifest = errors.New("run has no resume manifest")

// UnsupportedManifestError reports a manifest format this build does not read.
type UnsupportedManifestError struct{ Version int }

func (e *UnsupportedManifestError) Error() string {
	return fmt.Sprintf("unsupported resume manifest version %d (this build reads %d and %d)", e.Version, ManifestVersion, manifestVersionCheckOutput)
}

// launchRecord is what a resumable writer stores besides the log.
type launchRecord struct {
	manifest Manifest
	inputs   map[string]graph.Value
	kept     map[string]bool // hashes of the value files this writer put in place
}

// NewResumableWriter is NewWriter for a run started with --resumable. The value
// files of inputs and the manifest are written with the run directory, before
// its first event: if one of them fails, so does the first Append. KeepValue
// then stores the accepted outputs.
func (s Store) NewResumableWriter(graphBytes []byte, manifest Manifest, inputs map[string]graph.Value) *Writer {
	w := s.NewWriter(graphBytes)
	w.launch = &launchRecord{manifest: manifest, inputs: maps.Clone(inputs), kept: map[string]bool{}}
	return w
}

// write stores the graph inputs and then the manifest that names them in dir,
// the run directory under construction. A nil record writes nothing.
func (l *launchRecord) write(ops fsOps, dir, runID string) error {
	if l == nil {
		return nil
	}
	if !l.manifest.validText() {
		return errors.New("write resume manifest: a path or name is not valid UTF-8, so a resume could not restore it")
	}
	// The caller syncs dir afterwards, which makes the entry of values/ durable.
	if err := ops.Mkdir(filepath.Join(dir, valuesDir)); err != nil {
		return fmt.Errorf("create values directory: %w", err)
	}
	manifest := l.manifest
	manifest.FormatVersion, manifest.RunID = manifest.formatVersion(), runID
	manifest.GraphInputs = make(map[string]string, len(l.inputs))
	for _, name := range slices.Sorted(maps.Keys(l.inputs)) {
		hash, err := l.keep(ops, dir, l.inputs[name])
		if err != nil {
			return fmt.Errorf("store graph input %q: %w", name, err)
		}
		manifest.GraphInputs[name] = hash
	}
	data, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return fmt.Errorf("encode resume manifest: %w", err)
	}
	if len(data) >= maxManifestBytes {
		return fmt.Errorf("resume manifest would exceed %d bytes", maxManifestBytes)
	}
	if err := ops.WriteFileSync(filepath.Join(dir, manifestFile), append(data, '\n')); err != nil {
		return fmt.Errorf("write resume manifest: %w", err)
	}
	return nil
}

// discard removes the private files from dir, a run directory that was not
// completed: prune does not see such a directory. A nil record has none.
func (l *launchRecord) discard(dir string) error {
	if l == nil {
		return nil
	}
	err := os.Remove(filepath.Join(dir, manifestFile))
	if errors.Is(err, fs.ErrNotExist) {
		err = nil
	}
	return errors.Join(err, os.RemoveAll(filepath.Join(dir, valuesDir)))
}

func (m Manifest) formatVersion() int {
	if m.KeepCheckOutput {
		return manifestVersionCheckOutput
	}
	return ManifestVersion
}

// validText reports whether JSON can carry every text of m unchanged: it
// replaces bytes that are not valid UTF-8, which a Unix path may hold.
func (m Manifest) validText() bool {
	texts := append([]string{m.GraphPath, m.WorkspacePath, m.WorktreeRoot}, m.RedactEnv...)
	for _, adapter := range m.Adapters {
		texts = append(texts, adapter.Binary, adapter.Option)
	}
	return !slices.ContainsFunc(texts, func(text string) bool { return !utf8.ValidString(text) })
}

// ReadManifest reads the manifest of a run. It returns ErrNoManifest for a run
// without one and *UnsupportedManifestError for another format version. It checks
// the form of the file and that it belongs to the run; the caller validates
// every setting like the matching flag of a new run before it uses it.
func (s Store) ReadManifest(runID string) (Manifest, error) {
	if !ValidRunID(runID) {
		return Manifest{}, fmt.Errorf("invalid run id %q", runID)
	}
	data, err := readPlainFile(filepath.Join(s.Dir, runID, manifestFile), maxManifestBytes)
	if errors.Is(err, fs.ErrNotExist) {
		return Manifest{}, ErrNoManifest
	}
	if err != nil {
		return Manifest{}, fmt.Errorf("read resume manifest: %w", err)
	}
	// encoding/json silently replaces invalid UTF-8, which can change a launch path.
	if !utf8.Valid(data) {
		return Manifest{}, errors.New("decode resume manifest: invalid UTF-8")
	}
	// The version comes first: another format may have other fields.
	var format struct {
		Version int `json:"format_version"`
	}
	if err := json.Unmarshal(data, &format); err != nil {
		return Manifest{}, fmt.Errorf("decode resume manifest: %w", err)
	}
	if format.Version != ManifestVersion && format.Version != manifestVersionCheckOutput {
		return Manifest{}, &UnsupportedManifestError{Version: format.Version}
	}
	var manifest Manifest
	if err := decodeStrict(data, &manifest); err != nil {
		return Manifest{}, fmt.Errorf("decode resume manifest: %w", err)
	}
	if err := manifest.check(runID); err != nil {
		return Manifest{}, fmt.Errorf("invalid resume manifest: %w", err)
	}
	return manifest, nil
}

func (m Manifest) check(runID string) error {
	if m.FormatVersion != m.formatVersion() {
		return errors.New("keep_check_output does not match format_version")
	}
	if m.RunID != runID {
		return errors.New("it belongs to another run")
	}
	if !filepath.IsAbs(m.GraphPath) || !filepath.IsAbs(m.WorkspacePath) {
		return errors.New("graph_path and workspace_path must be absolute")
	}
	if m.RunTimeout < 0 || m.CancelGrace <= 0 {
		return errors.New("run_timeout_ns or cancel_grace_ns is out of range")
	}
	for _, hash := range m.GraphInputs {
		if !valueHashPattern.MatchString(hash) {
			return errors.New("graph_inputs holds an invalid hash")
		}
	}
	return nil
}

// decodeStrict decodes exactly one JSON document without unknown fields.
func decodeStrict(data []byte, into any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(into); err != nil {
		// The message quotes the field name, which is text of the file.
		if strings.HasPrefix(err.Error(), "json: unknown field ") {
			return errors.New("json: unknown field")
		}
		return err
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return errors.New("trailing data")
	}
	return nil
}
