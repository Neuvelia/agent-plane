package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"time"

	"github.com/Neuvelia/tarmind/internal/app/diagnostics"
	"github.com/Neuvelia/tarmind/internal/capability"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/store"
	"github.com/Neuvelia/tarmind/internal/version"
)

const diagnosticsName = "diagnostics"

// errDiagnosticsInStore refuses an --output inside the run store: the command
// reports on the store and never writes into it.
var errDiagnosticsInStore = errors.New("--output must not be inside --store-dir")

// diagnosticsDeps is what the command reads besides the store; tests replace it.
type diagnosticsDeps struct {
	capabilities diagnostics.CapabilityDetector
	selfCheck    diagnostics.SelfChecker
	now          func() time.Time
	runtime      diagnostics.Runtime
	os           diagnostics.OS
}

// diagnosticsCommand writes the F3.11 health report (ADR-0076). It runs no
// graph, emits no event, contacts nothing and writes only --output.
func diagnosticsCommand(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	return diagnosticsWith(ctx, diagnosticsDeps{
		// No adapter binary is configured, so no adapter is probed.
		capabilities: detectorPort{capabilityDetector(nil, installedAdapters())},
		selfCheck:    selfCheckPort{},
		now:          time.Now,
		runtime:      diagnostics.Runtime{Version: version.String(), GoVersion: goruntime.Version()},
		os:           diagnostics.OS{Name: goruntime.GOOS, Arch: goruntime.GOARCH},
	}, args, stdout, stderr)
}

type diagnosticsRequest struct {
	output, storeDir string
	jsonMode         bool
}

func diagnosticsWith(ctx context.Context, deps diagnosticsDeps, args []string, stdout, stderr io.Writer) int {
	req, err := parseDiagnosticsArgs(args)
	if err != nil {
		return usageError(diagnosticsName, err, req.jsonMode || wantsJSON(args), stdout, stderr)
	}
	output, err := resolveOutput(req.output, req.storeDir)
	if errors.Is(err, errOutputInStore) {
		err = errDiagnosticsInStore
	}
	if err == nil && namesAbsentStore(output, req.storeDir) {
		err = errors.New("--output must not be the --store-dir path")
	}
	if err != nil {
		return usageError(diagnosticsName, err, req.jsonMode, stdout, stderr)
	}
	doc, err := diagnostics.Build(ctx, diagnostics.Sources{
		Runs:         storePort{store.Store{Dir: req.storeDir}},
		Capabilities: deps.capabilities, SelfCheck: deps.selfCheck,
		Now: deps.now, Runtime: deps.runtime, OS: deps.os,
	})
	var bundle []byte
	if err == nil {
		bundle, err = json.Marshal(doc)
	}
	if ctx.Err() != nil {
		return interruptedCommand(diagnosticsName, ctx.Err(), req.jsonMode, stdout, stderr)
	}
	if err != nil {
		return commandError(diagnosticsName, "error", "internal", err, nil, req.jsonMode, stdout, stderr, exitInternal)
	}
	return presentDiagnostics(req, output, bundle, stdout, stderr)
}

func parseDiagnosticsArgs(args []string) (diagnosticsRequest, error) {
	var req diagnosticsRequest
	fs := newFlagSet(diagnosticsName)
	fs.StringVar(&req.output, "output", "", "write the report to the new `FILE` instead of stdout")
	fs.StringVar(&req.storeDir, "store-dir", defaultStoreDir, "run store `DIR`")
	fs.BoolVar(&req.jsonMode, "json", false, "emit one JSON document")
	return req, parseNoArgs(fs, args)
}

// namesAbsentStore reports whether output is where a store that does not exist
// yet would be: a file there would stop every later run from being stored.
func namesAbsentStore(output, storeDir string) bool {
	if _, err := os.Stat(storeDir); output == "" || !errors.Is(err, os.ErrNotExist) {
		return false
	}
	for len(storeDir) > 1 && os.IsPathSeparator(storeDir[len(storeDir)-1]) {
		storeDir = storeDir[:len(storeDir)-1]
	}
	dir, base, err := splitOutput(storeDir)
	if err != nil {
		return false
	}
	storeParent, storeErr := os.Stat(dir)
	outputParent, outputErr := os.Stat(filepath.Dir(output))
	return storeErr == nil && outputErr == nil && os.SameFile(storeParent, outputParent) && strings.EqualFold(base, filepath.Base(output))
}

// presentDiagnostics writes the report. The bytes are the same compact JSON in
// a file, on stdout and inside the --json envelope.
func presentDiagnostics(req diagnosticsRequest, output string, bundle []byte, stdout, stderr io.Writer) int {
	ok := cliDocument{Command: diagnosticsName, Status: "ok", Diagnostics: nonNilDiagnostics(nil)}
	if output != "" {
		write := func(f *os.File) error { return writeAndClose(f, append(bundle, '\n')) }
		if err := writeNewFile(output, write); err != nil {
			return commandError(diagnosticsName, "error", "internal", err, nil, req.jsonMode, stdout, stderr, exitInternal)
		}
		if _, err := fmt.Fprintf(stderr, "diagnostics written to %s\n", output); err != nil {
			return presentationError(err, stderr)
		}
		if req.jsonMode {
			return writeJSON(stdout, stderr, ok, exitOK)
		}
		return exitOK
	}
	if req.jsonMode {
		ok.DiagnosticsBundle = bundle
		return writeJSON(stdout, stderr, ok, exitOK)
	}
	if _, err := exactBytes(stdout).Write(append(bundle, '\n')); err != nil {
		return presentationError(err, stderr)
	}
	return exitOK
}

// writeNewFile creates path, owner-only, and never replaces an existing file or
// link. write fills and closes it; when it fails the file is removed.
func writeNewFile(path string, write func(*os.File) error) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("create diagnostics file: %w", err)
	}
	if err := write(f); err != nil {
		return errors.Join(fmt.Errorf("write diagnostics file %q: %w", path, err), removeIfPresent(path))
	}
	return nil
}

// storePort maps the read-only store inspection onto the report's input.
type storePort struct{ store store.Store }

func (p storePort) Inspect(ctx context.Context, recent int) (diagnostics.StoreFacts, error) {
	in, err := p.store.Inspect(ctx, recent)
	if err != nil {
		return diagnostics.StoreFacts{}, err
	}
	out := diagnostics.StoreFacts{
		Present: in.Present, Readable: in.Readable, Format: in.Format, TotalBytes: in.TotalBytes,
		StatusCounts: in.StatusCounts, MinSchema: in.MinSchema, MaxSchema: in.MaxSchema,
	}
	for _, r := range in.Recent {
		facts := diagnostics.RunFacts{RunID: r.RunID, Status: r.Status, GraphVersion: r.GraphVersion, StartedAt: r.StartedAt, FinishedAt: r.FinishedAt}
		if f := r.Finished; f != nil {
			facts.DurationMS, facts.FailureKind, facts.Reason = &f.DurationMS, f.FailureKind, f.Reason
		}
		out.Recent = append(out.Recent, facts)
	}
	return out, nil
}

// detectorPort maps the ADR-0025 report onto the report's input.
type detectorPort struct{ detector capability.Detector }

func (p detectorPort) Detect(ctx context.Context) diagnostics.Capabilities {
	r := p.detector.Detect(ctx)
	out := diagnostics.Capabilities{
		Version: r.Version, CheckedAt: &r.CheckedAt,
		Engine: diagnostics.Engine{Version: r.Engine.Version, OS: r.Engine.OS, Arch: r.Engine.Arch},
	}
	for _, t := range r.Tools {
		out.Tools = append(out.Tools, diagnostics.Tool{ID: t.ID, Kind: t.Kind, Status: string(t.Status), Version: t.Version, Reason: t.Reason})
	}
	return out
}

// selfCheckPort runs the `self-check` graph and reduces it to a reason code;
// the error text never leaves.
type selfCheckPort struct{}

func (selfCheckPort) SelfCheck(ctx context.Context) diagnostics.SelfCheck {
	return selfCheckResult(runSelfCheck(ctx))
}

func selfCheckResult(result run.Result, err error) diagnostics.SelfCheck {
	switch {
	case err != nil:
		return diagnostics.SelfCheck{Reason: diagnostics.SelfCheckInternal}
	case result.State != run.RunSucceeded:
		return diagnostics.SelfCheck{Reason: diagnostics.SelfCheckRunNotSucceeded}
	case verifyOneRetry(result.Events) != nil:
		return diagnostics.SelfCheck{Reason: diagnostics.SelfCheckRetryMissing}
	}
	return diagnostics.SelfCheck{Passed: true}
}
