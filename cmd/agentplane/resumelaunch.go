package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"agentplane/internal/agent"
	"agentplane/internal/capability"
	"agentplane/internal/domain/graph"
	"agentplane/internal/store"
)

// restoredLaunch is the launch context of the manifest after every setting was
// checked like the matching flag of a new run (F3.3 FR4). The manifest is
// untrusted input.
type restoredLaunch struct {
	manifest   store.Manifest
	term       termination
	policyMode graph.PolicyMode
	isolation  isolationFlags
	table      adapterTable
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
	launch.table = adaptersFor(configBoundary(ctx), launch.term.policy())
	if launch.adapters, err = restoreAdapters(launch.table, manifest.Adapters); err != nil {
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

// checkAdapterBinaries refuses a resume whose remaining Agent nodes name a
// recorded adapter that is no longer usable (F3.3 FR4). `run` would find out
// only when the node executes, which here is after run_resumed.
func checkAdapterBinaries(ctx context.Context, starting *graph.Definition, chosen adapterFlags) error {
	adapters := chosen.adapters()
	for _, id := range sortedAdapters(nodesByAdapter(starting)) {
		if adapters[id] == nil {
			continue // not selected: the preflight and the node report it, as for `run`
		}
		tool := capability.CheckAgent(ctx, capability.Agent{ID: string(id), Adapter: adapters[id]})
		if tool.Status != capability.StatusAvailable {
			return refused(fmt.Errorf("the recorded binary of adapter %s is not usable (%s %s): %s", id, tool.Status, tool.Reason, chosen.remedy(id)))
		}
	}
	return nil
}
