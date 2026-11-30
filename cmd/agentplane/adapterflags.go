package main

import (
	"errors"
	"flag"
	"fmt"
	"path/filepath"

	"agentplane/internal/agent"
)

// adapterFlags holds the explicit Agent adapter choice of `run`: a repeatable
// --adapter and one absolute binary flag per row of its adapter table (D7).
type adapterFlags struct {
	ids   inputFlags
	bins  adapterBins
	table adapterTable
}

// register adds the flags of every row of table; validate, adapters and
// remedy then use the same table.
func (a *adapterFlags) register(fs *flag.FlagSet, table adapterTable) {
	a.table = table
	fs.Var(&a.ids, "adapter", "explicit installed adapter ("+table.ids()+"); repeatable")
	a.bins = adapterBins{}
	for _, row := range table {
		id := row.id
		fs.Func(row.binFlag(), "absolute "+row.display+" CLI binary path", func(value string) error {
			a.bins[id] = value
			return nil
		})
	}
}

func (a *adapterFlags) selected(id agent.AdapterID) bool {
	for _, value := range a.ids {
		if agent.AdapterID(value) == id {
			return true
		}
	}
	return false
}

// validate rejects an unknown or repeated adapter, a missing or relative binary
// for a selected adapter and a binary flag without its adapter.
func (a *adapterFlags) validate() error {
	seen := map[string]bool{}
	for _, value := range a.ids {
		if _, known := a.table.row(agent.AdapterID(value)); !known {
			return errors.New("--adapter must be " + a.table.choices())
		}
		if seen[value] {
			return fmt.Errorf("--adapter %s was given more than once", value)
		}
		seen[value] = true
	}
	for _, row := range a.table {
		if err := a.validateBinary(row.id, row.binFlag(), a.bins[row.id]); err != nil {
			return err
		}
	}
	return nil
}

func (a *adapterFlags) validateBinary(id agent.AdapterID, flagName, value string) error {
	switch {
	case a.selected(id) && !filepath.IsAbs(value):
		return fmt.Errorf("use --adapter %s with --%s ABSOLUTE_PATH", id, flagName)
	case !a.selected(id) && value != "":
		return fmt.Errorf("--%s requires --adapter %s", flagName, id)
	}
	return nil
}

// adapters builds the explicit per-run adapter map, nil when none was chosen.
func (a *adapterFlags) adapters() map[agent.AdapterID]agent.AgentAdapter {
	if len(a.ids) == 0 {
		return nil
	}
	adapters := map[agent.AdapterID]agent.AgentAdapter{}
	for _, row := range a.table {
		if a.selected(row.id) {
			adapters[row.id] = row.adapter(a.bins[row.id])
		}
	}
	return adapters
}

// remedy names the next step for an unavailable adapter: for one this run
// registered, check the binary its flag named; for any other, the flags that
// register it (an Agent graph may mix adapters).
func (a *adapterFlags) remedy(id agent.AdapterID) string {
	if a.selected(id) {
		return a.table.registeredRemedy(id)
	}
	return a.table.cliRemedy(id)
}
