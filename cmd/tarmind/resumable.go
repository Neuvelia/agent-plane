package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/runtime"
	"github.com/Neuvelia/tarmind/internal/store"
)

// resumableNotice states, once per run or server start, what --resumable stores
// (F3.3 "Security", ADR-0070 decision 4).
const resumableNotice = "tarmind: --resumable stores complete graph input and accepted output values in the run store without redaction, --redact-env and secret-reference values included\n"

// errResumableWithoutStore refuses the flag where the values have nowhere to live.
var errResumableWithoutStore = errors.New("--resumable requires --store-dir")

// launchSettings are the flags of `run` or `serve` that a resume must restore
// and the event log does not hold (F3.3 FR4).
type launchSettings struct {
	graphPath     string
	redactEnv     inputFlags
	term          termination
	adapters      []store.ManifestAdapter
	isolation     isolationFlags
	recordValues  bool
	recordDiffs   bool
	keepShellLogs bool
	// keepCheckOutput is --keep-check-output (F3.5a).
	keepCheckOutput bool
	policyMode      graph.PolicyMode
}

// manifest resolves the paths against the working directory, which is also what
// relative paths of the graph start from.
func (s launchSettings) manifest() (store.Manifest, error) {
	workspace, err := os.Getwd()
	if err != nil {
		return store.Manifest{}, fmt.Errorf("resolve working directory: %w", err)
	}
	graphPath, err := filepath.Abs(s.graphPath)
	if err != nil {
		return store.Manifest{}, fmt.Errorf("resolve graph path: %w", err)
	}
	return store.Manifest{
		GraphPath:       graphPath,
		WorkspacePath:   workspace,
		RedactEnv:       append([]string{}, s.redactEnv...),
		RunTimeout:      s.term.runTimeout,
		CancelGrace:     s.term.grace,
		Adapters:        s.adapters,
		WorktreeRoot:    s.isolation.root,
		RetainWorktrees: s.isolation.retain,
		RecordValues:    s.recordValues,
		RecordDiffs:     s.recordDiffs,
		KeepShellLogs:   s.keepShellLogs,
		KeepCheckOutput: s.keepCheckOutput,
		PolicyMode:      string(s.policyMode),
	}, nil
}

// manifest lists the adapters selected with --adapter.
func (a *adapterFlags) manifest() []store.ManifestAdapter {
	return manifestAdapters(a.bins, a.options, a.selected)
}

// manifest lists the adapters serve registered for execution.
func (s serveAdapters) manifest() []store.ManifestAdapter {
	return manifestAdapters(s.bins, s.options, func(id agent.AdapterID) bool { return s.built[id] != nil })
}

func manifestAdapters(bins adapterBins, options map[agent.AdapterID]string, selected func(agent.AdapterID) bool) []store.ManifestAdapter {
	adapters := []store.ManifestAdapter{}
	for id, binary := range bins {
		if selected(id) {
			adapters = append(adapters, store.ManifestAdapter{ID: string(id), Binary: binary, Option: options[id]})
		}
	}
	slices.SortFunc(adapters, func(a, b store.ManifestAdapter) int { return strings.Compare(a.ID, b.ID) })
	return adapters
}

func (config serveRunOptions) launchSettings(graphPath string) launchSettings {
	return launchSettings{graphPath: graphPath, redactEnv: config.redactEnv, term: config.term, adapters: config.agents.manifest(), isolation: config.isolation, recordValues: config.recordValues, recordDiffs: config.recordDiffs, keepShellLogs: config.keepShellLogs != nil, keepCheckOutput: config.keepCheckOutput != nil, policyMode: config.policyMode}
}

// resumableRun is what the store keeps of a resumable run besides its log.
type resumableRun struct {
	graph    []byte
	manifest store.Manifest
	inputs   map[string]graph.Value
}

// resumablePersister is the store's write side of a resumable run.
type resumablePersister interface {
	persister
	runtime.AcceptedValues
}

// newResumablePersister is a seam like openPersister.
var newResumablePersister = func(s store.Store, launch resumableRun) resumablePersister {
	return s.NewResumableWriter(launch.graph, launch.manifest, launch.inputs)
}

// openResumable returns the run's writer and makes opts keep accepted values
// through it.
func openResumable(s store.Store, launch resumableRun, opts *runtime.Options, warnings io.Writer) persister {
	writer := newResumablePersister(s, launch)
	opts.AcceptedValues = warningValues{values: writer, warnings: warnings}
	return writer
}

// warningValues reports a value that could not be stored: the event log only
// lacks its value_ref, which does not say why.
type warningValues struct {
	values   runtime.AcceptedValues
	warnings io.Writer
}

// KeepValue implements runtime.AcceptedValues.
func (v warningValues) KeepValue(value graph.Value) (string, error) {
	hash, err := v.values.KeepValue(value)
	if err != nil {
		_, _ = fmt.Fprintf(v.warnings, "warning: an accepted value was not stored, so a resume of this run may be refused, or may only end the run as failed: %v\n", err)
	}
	return hash, err
}

// announceResumable prints the notice once when the flag is on.
func announceResumable(enabled bool, stderr io.Writer) {
	if enabled {
		_, _ = io.WriteString(stderr, resumableNotice)
	}
}

// resumableWarnings returns stderr, which serve has made safe for concurrent
// use, or nil when the flag is off.
func resumableWarnings(enabled bool, stderr io.Writer) io.Writer {
	if !enabled {
		return nil
	}
	return stderr
}
