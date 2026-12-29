package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/capability"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/store"
)

// restoredLaunch is the launch context of the manifest after every setting was
// checked like the matching flag of a new run (F3.3 FR4). The manifest is
// untrusted input.
type restoredLaunch struct {
	manifest   store.Manifest
	term       termination
	policyMode graph.PolicyMode
	isolation  isolationFlags
	adapters   adapterFlags
	redactions []string
	// redactNames are the variables whose values count as redacted.
	redactNames inputFlags
	// unsetRedact are recorded --redact-env names that are not set now. They
	// matter only to a resume that starts a node.
	unsetRedact []string
}

// restoreLaunch refuses a bad setting. It takes the --redact-env values that are
// set and only lists the others.
func restoreLaunch(ctx context.Context, manifest store.Manifest) (restoredLaunch, error) {
	launch := restoredLaunch{manifest: manifest, isolation: isolationFlags{root: manifest.WorktreeRoot, retain: manifest.RetainWorktrees}}
	var err error
	if launch.policyMode, err = parsePolicyMode(manifest.PolicyMode); err != nil {
		return launch, refusedSetting(err)
	}
	if launch.term, err = parseTermination(manifest.CancelGrace, escalation(ctx)); err != nil {
		return launch, refusedSetting(err)
	}
	launch.term.runTimeout = manifest.RunTimeout
	if _, err := launch.isolation.policy(); err != nil {
		return launch, refusedSetting(err)
	}
	table := adaptersFor(configBoundary(ctx), launch.term.policy())
	if launch.adapters, err = restoreAdapters(table, manifest.Adapters); err != nil {
		return launch, refusedSetting(err)
	}
	launch.redactions, launch.unsetRedact, err = restoreRedactions(manifest.RedactEnv)
	launch.redactNames = manifest.RedactEnv
	return launch, err
}

func refusedSetting(err error) error {
	return refused(fmt.Errorf("the launch manifest has a setting that a new run would not accept: %w", err))
}

// restoreAdapters rebuilds the --adapter choice and checks it like the flags.
func restoreAdapters(table adapterTable, stored []store.ManifestAdapter) (adapterFlags, error) {
	chosen := adapterFlags{table: table, bins: adapterBins{}, options: map[agent.AdapterID]string{}}
	for _, entry := range stored {
		id := agent.AdapterID(entry.ID)
		chosen.ids = append(chosen.ids, entry.ID)
		chosen.bins[id] = entry.Binary
		if entry.Option == "" {
			continue
		}
		if row, known := table.row(id); known && row.option == nil {
			return chosen, fmt.Errorf("--adapter %s has no option", id)
		}
		chosen.options[id] = entry.Option
	}
	return chosen, chosen.validate()
}

// restoreRedactions reads the recorded --redact-env names from the current
// environment and returns the values that are set and the names that are not.
// The names passed the syntax check of `run` when they were recorded, so a bad
// one is a bad manifest.
func restoreRedactions(names []string) (values, unset []string, err error) {
	seen := map[string]bool{}
	var set inputFlags
	for _, name := range names {
		if name == "" || strings.ContainsAny(name, "=\x00") || seen[name] {
			return nil, nil, refusedSetting(errors.New("redact_env holds an invalid or repeated variable name"))
		}
		seen[name] = true
		if _, present := os.LookupEnv(name); present {
			set = append(set, name)
		} else {
			unset = append(unset, name)
		}
	}
	if values, err = redactionsFromEnv(set); err != nil {
		return nil, nil, &resumeUsageError{err: err, code: redactionInvalidCode}
	}
	return values, unset, nil
}

// enterWorkspace makes dir the working directory and PWD of this one-shot
// command until leave is called. Relative paths of the graph, of node cwds,
// workspaces and commands, start from the working directory in every executor,
// the scanner and the policy checks; changing it once keeps them all as `run`
// had them, where passing a base directory to each would silently run whatever
// one of them missed in the caller's directory. entered is false when dir is not
// a directory that can be entered.
func enterWorkspace(dir string) (leave func(), entered bool) {
	before, beforeErr := os.Getwd()
	pwd, hadPWD := os.LookupEnv("PWD")
	if os.Chdir(dir) != nil {
		return func() {}, false
	}
	_ = os.Setenv("PWD", dir)
	return func() {
		if beforeErr == nil {
			_ = os.Chdir(before)
		}
		if hadPWD {
			_ = os.Setenv("PWD", pwd)
		} else {
			_ = os.Unsetenv("PWD")
		}
	}, true
}

// selectByBinary makes a binary flag of `runs resume` choose its adapter, so
// that --adapter need not be repeated, and checks the result like `run`.
func (a *adapterFlags) selectByBinary() error {
	for _, row := range a.table {
		if a.bins[row.id] != "" && !a.selected(row.id) {
			a.ids = append(a.ids, string(row.id))
		}
	}
	return a.validate()
}

// requireAdapterFlags refuses, before any process starts, a resume whose
// remaining Agent nodes use an adapter that no flag of this command names.
func requireAdapterFlags(starting *graph.Definition, chosen adapterFlags) error {
	var flags []string
	for _, id := range sortedAdapters(nodesByAdapter(starting)) {
		if row, known := chosen.table.row(id); known && !chosen.selected(id) {
			flags = append(flags, "--"+row.binFlag()+" ABSOLUTE_PATH"+row.optionUsage())
		}
	}
	if len(flags) == 0 {
		return nil
	}
	return refused(fmt.Errorf("the resume starts Agent nodes, and a resume starts only the binaries its own flags name; repeat the command and add: %s", strings.Join(flags, " ")))
}

// warnings announces each adapter that runs another binary than the run
// recorded. The recorded path comes from the manifest and is only shown.
func (h *commandHost) warnings() []cliWarning {
	var warnings []cliWarning
	for _, row := range h.given.table {
		id := row.id
		was, now := h.recorded.bins[id], h.given.bins[id]
		if !h.given.selected(id) || !h.recorded.selected(id) || was == now {
			continue
		}
		warnings = append(warnings, cliWarning{Code: warnAdapterBinaryChanged, PIDs: []int{},
			Text: fmt.Sprintf("adapter %s runs %s, the run recorded %s", id, terminalSafe(now), terminalSafe(was))})
	}
	return warnings
}

// checkAdapterBinaries refuses a resume whose remaining Agent nodes name a
// chosen adapter that is not usable (F3.3 FR4). `run` would find out
// only when the node executes, which here is after run_resumed.
func checkAdapterBinaries(ctx context.Context, starting *graph.Definition, chosen adapterFlags) error {
	adapters := chosen.adapters()
	for _, id := range sortedAdapters(nodesByAdapter(starting)) {
		if adapters[id] == nil {
			continue // not selected: the preflight and the node report it, as for `run`
		}
		tool := capability.CheckAgent(ctx, capability.Agent{ID: string(id), Adapter: adapters[id]})
		if tool.Status != capability.StatusAvailable {
			return refused(fmt.Errorf("the binary of adapter %s is not usable (%s %s): %s", id, tool.Status, tool.Reason, chosen.remedy(id)))
		}
	}
	return nil
}
