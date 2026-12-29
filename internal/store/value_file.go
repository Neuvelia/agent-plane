package store

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"unicode/utf8"

	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/resume"
)

// Value files hold the typed values a resume needs: the accepted outputs and the
// graph inputs of a run started with --resumable (F3.3 FR4, ADR-0070 decision 4).
// A file is <store>/<run_id>/values/<sha256>.json, named by the SHA-256 of its own
// bytes. The values are complete and not redacted, so nothing outside the store
// may ship these files.

const (
	valuesDir       = "values"
	valueFileSuffix = ".json"
	// MaxValueFileBytes is the most one value file holds. A larger value is not
	// written, so a reader may call a larger file corrupt.
	MaxValueFileBytes = 64 << 20
)

// errNotResumable is a KeepValue on a writer that stores no launch context.
var errNotResumable = errors.New("the run is not stored as resumable")

var valueHashPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

// valueRecord is the content of a value file. Text is the exact text of the
// value: the string, the JSON number or document as it was written, "true" or
// "false", or the artifact reference. Bytes replaces it when the text is not
// valid UTF-8, which a JSON string cannot carry unchanged.
type valueRecord struct {
	Type  graph.ValueType `json:"type"`
	Text  *string         `json:"text,omitempty"`
	Bytes []byte          `json:"base64,omitempty"`
}

func encodeValue(value graph.Value) ([]byte, error) {
	text, err := textOf(value)
	if err != nil {
		return nil, err
	}
	record := valueRecord{Type: value.Type()}
	if utf8.ValidString(text) {
		record.Text = &text
	} else {
		record.Bytes = []byte(text)
	}
	data, err := json.Marshal(record)
	if err != nil {
		return nil, fmt.Errorf("encode value: %w", err)
	}
	if len(data) > MaxValueFileBytes {
		return nil, fmt.Errorf("value file would exceed %d bytes", MaxValueFileBytes)
	}
	return data, nil
}

func textOf(value graph.Value) (string, error) {
	switch value.Type() {
	case graph.ValueTypeString:
		text, _ := value.AsString()
		return text, nil
	case graph.ValueTypeNumber:
		number, _ := value.AsNumber()
		return number.String(), nil
	case graph.ValueTypeBoolean:
		if set, _ := value.AsBoolean(); set {
			return "true", nil
		}
		return "false", nil
	case graph.ValueTypeJSON:
		raw, _ := value.AsJSON()
		return string(raw), nil
	case graph.ValueTypeArtifactRef:
		ref, _ := value.AsArtifactRef()
		return ref, nil
	}
	return "", fmt.Errorf("value has unknown type %q", value.Type())
}

func decodeValue(data []byte) (graph.Value, error) {
	var record valueRecord
	if err := decodeStrict(data, &record); err != nil {
		return graph.Value{}, err
	}
	if (record.Text == nil) == (record.Bytes == nil) {
		return graph.Value{}, errors.New("value file must hold either text or base64")
	}
	text := string(record.Bytes)
	if record.Text != nil {
		text = *record.Text
	}
	return valueFrom(record.Type, text)
}

func valueFrom(kind graph.ValueType, text string) (graph.Value, error) {
	switch kind {
	case graph.ValueTypeString:
		return graph.NewStringValue(text), nil
	case graph.ValueTypeNumber:
		return graph.NewNumberValue(json.Number(text))
	case graph.ValueTypeBoolean:
		if text != "true" && text != "false" {
			return graph.Value{}, errors.New("invalid boolean value")
		}
		return graph.NewBooleanValue(text == "true"), nil
	case graph.ValueTypeJSON:
		return graph.NewJSONValue(json.RawMessage(text))
	case graph.ValueTypeArtifactRef:
		return graph.NewArtifactRefValue(text)
	}
	return graph.Value{}, fmt.Errorf("value has unknown type %q", kind)
}

// KeepValue stores one accepted value and returns the hash that names its file.
// The file is synced and in place when it returns, so a value_ref event written
// afterwards never names a file that a crash can lose. Only the writer of a
// resumable run keeps values: one made by NewResumableWriter, after its first
// Append returned without error, or one that reopened a run with a manifest. It
// may run beside Append but not beside another KeepValue.
func (w *Writer) KeepValue(value graph.Value) (string, error) {
	if w.launch == nil || w.runDir == "" {
		return "", errNotResumable
	}
	return w.launch.keep(w.store.ops(), w.runDir, value)
}

// keep writes value below runDir unless this writer already did. An existing
// file from an earlier process is replaced and not trusted.
func (l *launchRecord) keep(ops fsOps, runDir string, value graph.Value) (string, error) {
	data, err := encodeValue(value)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	hash := hex.EncodeToString(sum[:])
	if l.kept[hash] {
		return hash, nil
	}
	if err := writeValueFile(ops, runDir, hash, data); err != nil {
		return "", fmt.Errorf("write value file: %w", err)
	}
	l.kept[hash] = true
	return hash, nil
}

func writeValueFile(ops fsOps, runDir, hash string, data []byte) error {
	dir := filepath.Join(runDir, valuesDir)
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%s is not a plain directory", valuesDir)
	}
	var random [8]byte
	if _, err := rand.Read(random[:]); err != nil {
		return fmt.Errorf("name temporary file: %w", err)
	}
	temp := filepath.Join(dir, artifactTempStart+hex.EncodeToString(random[:]))
	err = ops.WriteFileSync(temp, data)
	if err == nil {
		err = ops.Rename(temp, filepath.Join(dir, hash+valueFileSuffix))
	}
	if err != nil {
		if removeErr := os.Remove(temp); removeErr != nil && !errors.Is(removeErr, fs.ErrNotExist) {
			err = errors.Join(err, removeErr)
		}
		return err
	}
	return ops.SyncDir(dir)
}

// ReadValue reads the value file named hash of a run and verifies it. The value
// is set only for resume.ValueFileVerified. A file whose bytes do not match the
// hash, or that match it but hold no value, is resume.ValueFileCorrupt; it is
// never repaired. An error means that the state could not be determined.
func (s Store) ReadValue(runID, hash string) (graph.Value, resume.ValueFileState, error) {
	if !ValidRunID(runID) {
		return graph.Value{}, resume.ValueFileMissing, fmt.Errorf("invalid run id %q", runID)
	}
	if !valueHashPattern.MatchString(hash) {
		return graph.Value{}, resume.ValueFileMissing, errors.New("invalid value hash")
	}
	data, err := readValueFile(filepath.Join(s.Dir, runID, valuesDir), hash)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return graph.Value{}, resume.ValueFileMissing, nil
	case errors.Is(err, errValueCorrupt), errors.Is(err, errFileTooLarge):
		return graph.Value{}, resume.ValueFileCorrupt, nil
	case err != nil:
		return graph.Value{}, resume.ValueFileMissing, err
	}
	value, err := decodeValue(data)
	if err != nil {
		return graph.Value{}, resume.ValueFileCorrupt, nil // undecodable content is a state, not an I/O error
	}
	return value, resume.ValueFileVerified, nil
}

// readValueFile returns the content of the value file named hash in dir, or
// errValueCorrupt when the content has another hash.
func readValueFile(dir, hash string) ([]byte, error) {
	info, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, errNotPlainFile
	}
	data, err := readPlainFile(filepath.Join(dir, hash+valueFileSuffix), MaxValueFileBytes)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(data)
	if hex.EncodeToString(sum[:]) != hash {
		return nil, errValueCorrupt
	}
	return data, nil
}

var (
	errNotPlainFile = errors.New("not a plain file")
	errFileTooLarge = errors.New("file is too large")
	errValueCorrupt = errors.New("value file does not match its hash")
)

// readPlainFile reads a whole regular file of at most limit bytes. It refuses a
// symlink, a device and a file swapped between the check and the open.
func readPlainFile(path string, limit int64) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errNotPlainFile
	}
	_ = os.SameFile(info, info) // Windows loads the file id lazily: pin it before the open
	file, err := os.OpenFile(path, os.O_RDONLY|openPlainFile, 0)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }() // read only
	opened, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !os.SameFile(info, opened) {
		return nil, errNotPlainFile
	}
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, errFileTooLarge
	}
	return data, nil
}
