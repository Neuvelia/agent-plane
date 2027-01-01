package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/Neuvelia/tarmind/internal/adapter/runexport"
	"github.com/Neuvelia/tarmind/internal/adapter/yamlgraph"
	"github.com/Neuvelia/tarmind/internal/api"
	"github.com/Neuvelia/tarmind/internal/store"
)

const runsExportName = "runs export"

// errOutputInStore refuses an --output inside the run store: the export is a
// read and never writes into the store (F3.7 requirement 1).
var errOutputInStore = errors.New("--output must not be inside --store-dir")

// exportRequest is the parsed command line of runs export.
type exportRequest struct {
	runID    string
	format   string
	output   string
	storeDir string
}

// runsExportCommand writes one stored run as an export format v1 document
// (F3.7, ADR-0075). It reads only through store.Read, emits no event and
// changes nothing in the store.
func runsExportCommand(args []string, stdout, stderr io.Writer) int {
	req, err := parseExportArgs(args)
	if err != nil {
		return usageError(runsExportName, err, false, stdout, stderr)
	}
	output, err := resolveRunOutput(req.output, req.storeDir, req.runID)
	if err != nil {
		return usageError(runsExportName, err, false, stdout, stderr)
	}
	record, code := readExportableRun(req, stdout, stderr)
	if code != exitOK {
		return code
	}
	doc, err := exportDocument(record, req.format, stderr)
	if err != nil {
		return commandError(runsExportName, "error", "internal", err, nil, false, stdout, stderr, exitInternal)
	}
	if output == "" {
		if req.format == "json" {
			stdout = exactBytes(stdout)
		}
		if _, err := stdout.Write(doc); err != nil {
			return presentationError(err, stderr)
		}
		return exitOK
	}
	if err := writeFileAtomic(output, "export", doc); err != nil {
		return commandError(runsExportName, "error", "internal", err, nil, false, stdout, stderr, exitInternal)
	}
	return exitOK
}

func parseExportArgs(args []string) (exportRequest, error) {
	var req exportRequest
	fs := newFlagSet(runsExportName)
	fs.StringVar(&req.format, "format", "", "export `FORMAT`: json or csv")
	fs.StringVar(&req.output, "output", "", "write to `FILE` instead of stdout")
	fs.StringVar(&req.storeDir, "store-dir", defaultStoreDir, "run store `DIR`")
	runID, err := parseOperand(fs, args, "runs export requires a run ID first")
	if err != nil {
		return exportRequest{}, err
	}
	req.runID = runID
	if fs.NArg() != 0 {
		return exportRequest{}, errors.New("unexpected positional argument")
	}
	if req.format != "json" && req.format != "csv" {
		return exportRequest{}, fmt.Errorf("--format must be json or csv, got %q", req.format)
	}
	return req, nil
}

// readForExport reads a stored run and refuses one that is still being written
// with api.ErrExportRunning. The command and GET /runs/{id}/export share it.
func readForExport(runStore store.Store, runID string) (store.Record, error) {
	record, err := runStore.Read(runID)
	if errors.Is(err, store.ErrRunStarting) || (err == nil && record.Summary.Status == store.StatusRunning) {
		return store.Record{}, api.ErrExportRunning
	}
	return record, err
}

// exportDocument renders a stored run; warnings receives what the document
// cannot say about a graph snapshot that does not parse.
func exportDocument(record store.Record, format string, warnings io.Writer) ([]byte, error) {
	return renderExport(format, exportInput(record, warnings))
}

// exporter is the Server.Export seam of serve (F3.7c, ADR-0100).
func exporter(runStore store.Store) api.ExportFunc {
	return func(runID string, format api.ExportFormat) ([]byte, error) {
		record, err := readForExport(runStore, runID)
		if err != nil {
			return nil, err
		}
		doc, err := exportDocument(record, string(format), io.Discard)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", api.ErrExportFailed, err)
		}
		return doc, nil
	}
}

// readExportableRun reads the run for the command. A missing run or an
// unreadable log is exit 4, as for runs show.
func readExportableRun(req exportRequest, stdout, stderr io.Writer) (store.Record, int) {
	record, err := readForExport(store.Store{Dir: req.storeDir}, req.runID)
	if errors.Is(err, api.ErrExportRunning) {
		return store.Record{}, commandError(runsExportName, "error", "usage", err, nil, false, stdout, stderr, exitUsage)
	}
	if err != nil {
		err = explainUnknownRun(err, req.runID, req.storeDir)
		return store.Record{}, commandError(runsExportName, "error", "input", err, nil, false, stdout, stderr, exitRun)
	}
	if record.Summary.Truncated {
		if _, err := fmt.Fprintln(stderr, "warning: event log ends with an incomplete line; exporting the readable prefix"); err != nil {
			return store.Record{}, presentationError(err, stderr)
		}
	}
	return record, exitOK
}

// exportInput maps a stored run to the export model's input. Only node ids and
// types are taken from the graph snapshot; an unparsable snapshot leaves every
// node type unknown and is reported on stderr.
func exportInput(record store.Record, stderr io.Writer) runexport.Input {
	in := runexport.Input{
		Events:    record.Events,
		NodeTypes: map[string]string{},
		Status:    record.Summary.Status,
		Truncated: record.Summary.Truncated,
	}
	def, err := yamlgraph.Parse(record.Graph)
	if err != nil {
		// A failed warning changes nothing in the export, so it is not an error.
		_, _ = fmt.Fprintf(stderr, "warning: graph snapshot cannot be parsed, node types are omitted: %v\n", err)
		return in
	}
	for id, node := range def.Nodes {
		in.NodeTypes[id] = node.Type
	}
	return in
}

// renderExport builds the whole document in memory so that a failure never
// leaves a partial export behind.
func renderExport(format string, in runexport.Input) ([]byte, error) {
	run, err := runexport.Build(in)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if format == "csv" {
		err = runexport.WriteCSV(&buf, run)
	} else {
		err = runexport.WriteJSON(&buf, run)
	}
	return buf.Bytes(), err
}

// resolveOutput returns the path the export is written to and refuses one
// inside the store. The output's directory is resolved as the kernel would
// resolve it: symlinks first, then "..", so "link/../x" is checked in the
// directory it really names, not in the one a lexical clean suggests. The
// write then uses exactly the resolved path. Directories are compared by
// identity (os.SameFile), not by path text, so neither a symlink nor a
// case-insensitive file system can hide the store.
func resolveOutput(output, storeDir string) (string, error) {
	if output == "" {
		return "", nil
	}
	dir, base, err := splitOutput(output)
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		dir = resolved
	} else {
		dir = filepath.Clean(dir) // a missing directory: the write reports it
	}
	target := filepath.Join(dir, base)
	// The store is read at the cleaned path (filepath.Join), so that one is
	// checked: "" is the current directory, and ".." drops the name before it.
	storeInfo, err := os.Stat(filepath.Clean(storeDir))
	if err != nil {
		return target, nil // no store directory: nothing to write into; Read reports it
	}
	if insideDirectory(target, storeInfo) {
		return "", errOutputInStore
	}
	return target, nil
}

// resolveRunOutput is resolveOutput for a command that reads one run. The run's
// directory may be a link, so what it leads to is part of the store too.
func resolveRunOutput(output, storeDir, runID string) (string, error) {
	target, err := resolveOutput(output, storeDir)
	if err != nil || target == "" || !store.ValidRunID(runID) {
		return target, err
	}
	runInfo, err := os.Stat(filepath.Join(storeDir, runID))
	if err == nil && insideDirectory(target, runInfo) {
		return "", errOutputInStore
	}
	return target, nil // an absent run: Read reports it
}

// splitOutput splits an --output path into its absolute, uncleaned directory
// and its last element. Cleaning is left to filepath.EvalSymlinks, which
// applies ".." after resolving the symlink before it.
func splitOutput(output string) (string, string, error) {
	path := output
	if !filepath.IsAbs(path) {
		wd, err := os.Getwd()
		if err != nil {
			return "", "", fmt.Errorf("--output %q: %w", output, err)
		}
		path = wd + string(filepath.Separator) + path
	}
	cut := len(path) - 1
	for cut >= 0 && !os.IsPathSeparator(path[cut]) {
		cut--
	}
	base := path[cut+1:]
	if base == "" || base == "." || base == ".." {
		return "", "", fmt.Errorf("--output %q must name a file", output)
	}
	return path[:cut+1], base, nil
}

// insideDirectory reports whether path or one of its parents is the directory
// described by dirInfo.
func insideDirectory(path string, dirInfo os.FileInfo) bool {
	for {
		if info, err := os.Stat(path); err == nil && os.SameFile(info, dirInfo) {
			return true
		}
		parent := filepath.Dir(path)
		if parent == path {
			return false
		}
		path = parent
	}
}

// writeFileAtomic writes data to a temporary file next to path and renames it
// into place, so a failure leaves neither a partial file nor a stray temporary.
// os.CreateTemp creates the file with mode 0600, like the store files; the umask
// can only narrow it. Each prepare runs on the temporary file before the data.
// A path in /dev or /proc, or a link that leads there, is refused untouched.
func writeFileAtomic(path, what string, data []byte, prepare ...func(*os.File) error) error {
	if err := refuseSystemOutput(path); err != nil {
		return writeFailure(what, path, err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tarmind-"+what+"-*.tmp")
	if err != nil {
		return writeFailure(what, path, err)
	}
	name := tmp.Name()
	for _, step := range prepare {
		if err == nil {
			err = step(tmp)
		}
	}
	if err == nil {
		err = writeAndClose(tmp, data)
	} else {
		err = errors.Join(err, tmp.Close())
	}
	if err == nil {
		err = os.Rename(name, path)
	}
	if err != nil {
		return errors.Join(writeFailure(what, path, err), removeIfPresent(name))
	}
	return nil
}

// writeFailure names the target quoted, as it is text from the command line.
func writeFailure(what, path string, err error) error {
	return fmt.Errorf("write %s %q: %w", what, path, systemCause(err))
}

// systemCause is the reason of a file system error without its paths, which the
// system error would repeat unquoted.
func systemCause(err error) error {
	var pathError *fs.PathError
	var linkError *os.LinkError
	switch {
	case errors.As(err, &pathError):
		return pathError.Err
	case errors.As(err, &linkError):
		return linkError.Err
	}
	return err
}

func writeAndClose(f *os.File, data []byte) error {
	_, err := f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	return errors.Join(err, f.Close())
}

func removeIfPresent(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove temporary file %q: %w", path, systemCause(err))
	}
	return nil
}
