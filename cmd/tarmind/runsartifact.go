package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	goruntime "runtime"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/store"
)

const runsArtifactName = "runs artifact"

// artifactNotice says what was masked when the bytes were recorded. The command
// itself masks nothing: that would break the match with the hash (F3.7b).
const artifactNotice = "tarmind: the artifact is stored command output; only --redact-env and secret-reference values were masked when it was recorded, so read it before you share it"

// artifactRequest is the parsed command line of runs artifact.
type artifactRequest struct {
	runID, artifactID, output, storeDir string
}

// runsArtifactCommand writes the verified bytes of one stored artifact to a
// file, or writes nothing and says why (F3.7b). The content never reaches
// stdout or stderr. It emits no event and changes nothing in the store.
func runsArtifactCommand(args []string, stdout, stderr io.Writer) int {
	req, err := parseArtifactArgs(args)
	if err != nil {
		return usageError(runsArtifactName, err, false, stdout, stderr)
	}
	target, err := resolveArtifactOutput(req)
	if err != nil {
		return usageError(runsArtifactName, err, false, stdout, stderr)
	}
	runStore := store.Store{Dir: req.storeDir}
	record, err := runStore.Read(req.runID)
	if err != nil {
		err = explainUnknownRun(err, req.runID, req.storeDir)
		return commandError(runsArtifactName, "error", "input", err, nil, false, stdout, stderr, exitRun)
	}
	if record.Summary.Truncated {
		if _, err := fmt.Fprintln(stderr, "warning: event log ends with an incomplete line"); err != nil {
			return presentationError(err, stderr)
		}
	}
	data, err := verifiedArtifact(runStore, record.Events, req)
	if err != nil {
		return commandError(runsArtifactName, "error", "input", err, nil, false, stdout, stderr, exitRun)
	}
	// The notices come first: no file exists that a person was not told about.
	if err := writeArtifactNotices(stderr, record.Events, req); err != nil {
		return presentationError(err, stderr)
	}
	if err := writeArtifactFile(target, req.output, data); err != nil {
		return commandError(runsArtifactName, "error", "internal", err, nil, false, stdout, stderr, exitInternal)
	}
	return exitOK
}

func parseArtifactArgs(args []string) (artifactRequest, error) {
	var req artifactRequest
	fs := newFlagSet(runsArtifactName)
	fs.StringVar(&req.output, "output", "", "write the artifact to `FILE` (required)")
	fs.StringVar(&req.storeDir, "store-dir", defaultStoreDir, "run store `DIR`")
	// Both operands come first; flags are parsed from the first flag on, so a
	// help flag is answered also when an operand is missing.
	operands := 0
	for operands < 2 && operands < len(args) && args[operands] != "" && args[operands][0] != '-' {
		operands++
	}
	if err := parseFlags(fs, args[operands:]); err != nil {
		return artifactRequest{}, err
	}
	switch {
	case operands < 2:
		return artifactRequest{}, errors.New("runs artifact requires a run ID and an artifact ID first")
	case fs.NArg() != 0:
		return artifactRequest{}, errors.New("unexpected positional argument")
	case req.output == "":
		return artifactRequest{}, errors.New("runs artifact requires --output FILE")
	}
	req.runID, req.artifactID = args[0], args[1]
	return req, nil
}

// resolveArtifactOutput is resolveRunOutput with one rule more: the last element
// must be a local name, which on Windows refuses a reserved device name and a
// stream or drive. On Linux and macOS the rule changes nothing.
func resolveArtifactOutput(req artifactRequest) (string, error) {
	_, base, err := splitOutput(req.output)
	if err != nil {
		return "", err
	}
	if !filepath.IsLocal(base) {
		return "", fmt.Errorf("--output %q must name a file", req.output)
	}
	return resolveRunOutput(req.output, req.storeDir, req.runID)
}

// verifiedArtifact returns the bytes of an artifact that the run's events name.
// Its errors hold the operands and system errors only, never text of the log.
func verifiedArtifact(runStore store.Store, evs []events.Event, req artifactRequest) ([]byte, error) {
	if !store.ValidArtifactID(req.artifactID) {
		return nil, fmt.Errorf("invalid artifact ID %q; %s runs show lists the artifacts of a run", req.artifactID, programName)
	}
	recorded, ok := store.RecordedArtifact(evs, req.artifactID)
	if !ok {
		return nil, fmt.Errorf("run %s has no artifact %s; %s runs show lists its artifacts", req.runID, req.artifactID, programName)
	}
	data, state, err := runStore.ReadArtifact(req.runID, req.artifactID, recorded.SizeBytes)
	switch {
	case errors.Is(err, store.ErrArtifactUnsafe):
		return nil, fmt.Errorf("artifact %s is not a plain file in the store, so it is not read", req.artifactID)
	case err != nil:
		return nil, fmt.Errorf("read artifact %s: %w", req.artifactID, err)
	case state == store.ArtifactMissing:
		return nil, fmt.Errorf("artifact %s is missing: its file was removed from the store", req.artifactID)
	case state == store.ArtifactCorrupt:
		return nil, fmt.Errorf("artifact %s is corrupt: its file does not match the recorded size or hash", req.artifactID)
	}
	return data, nil
}

func writeArtifactNotices(stderr io.Writer, evs []events.Event, req artifactRequest) error {
	if _, err := fmt.Fprintln(stderr, artifactNotice); err != nil {
		return err
	}
	if !artifactCut(evs, req.artifactID) {
		return nil
	}
	_, err := fmt.Fprintf(stderr, "warning: the artifact is incomplete: its output was cut at a storage limit; see %s runs show %s\n", programName, req.runID)
	return err
}

// artifactCut reports whether any record that names the id says it was cut: two
// records can name the same bytes with different losses.
func artifactCut(evs []events.Event, artifactID string) bool {
	for _, e := range evs {
		p, ok := e.Payload.(events.ArtifactRecordedPayload)
		if ok && e.Type == events.ArtifactRecorded && p.ArtifactID == artifactID && p.Truncated {
			return true
		}
	}
	return false
}

// writeArtifactFile replaces target, unless it is, also through a link,
// something other than a regular file. shown is the path as it was given.
func writeArtifactFile(target, shown string, data []byte) error {
	info, err := os.Stat(target)
	switch {
	case err == nil && !info.Mode().IsRegular():
		return fmt.Errorf("write artifact %q: not a regular file", shown)
	case err != nil && !errors.Is(err, os.ErrNotExist):
		return fmt.Errorf("write artifact %q: %w", shown, systemCause(err))
	}
	return writeFileAtomic(target, "artifact", data, ownerOnly)
}

// ownerOnly gives a file mode 0600 whatever the umask. Windows has no such
// mode: the file takes the access rules of its directory.
func ownerOnly(f *os.File) error {
	if goruntime.GOOS == "windows" {
		return nil
	}
	return f.Chmod(0o600)
}
