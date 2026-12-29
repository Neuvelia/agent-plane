package main

import (
	"errors"
	"flag"
	"fmt"
	"path/filepath"

	"github.com/Neuvelia/tarmind/internal/agent"
)

// adapterFlags holds the explicit Agent adapter choice of `run`: a repeatable
// --adapter and one absolute binary flag per row of its adapter table (D7),
// plus the extra option flag of a row that has one (ADR-0057 D2).
type adapterFlags struct {
	ids     inputFlags
	bins    adapterBins
	options map[agent.AdapterID]string
	table   adapterTable
}

// register adds the flags of every row of table; validate, adapters and
// remedy then use the same table.
func (a *adapterFlags) register(fs *flag.FlagSet, table adapterTable) {
	a.table = table
	fs.Var(&a.ids, "adapter", "use the installed adapter `ID` ("+table.ids()+"); repeatable")
	a.bins = adapterBins{}
	a.options = map[agent.AdapterID]string{}
	for _, row := range table {
		id := row.id
		fs.Func(row.binFlag(), "`ABSOLUTE_PATH` to the "+row.display+" binary", func(value string) error {
			a.bins[id] = value
			return nil
		})
		if row.option != nil {
			fs.Func(row.option.flag, "`"+row.option.placeholder+"` for --adapter "+string(id), func(value string) error {
				a.options[id] = value
				return nil
			})
		}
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
		if err := a.validateOption(row); err != nil {
			return err
		}
	}
	return nil
}

// validateOption requires a valid option value for a selected row that has
// one and rejects the flag without its adapter.
func (a *adapterFlags) validateOption(row adapterRow) error {
	if row.option == nil {
		return nil
	}
	value, given := a.options[row.id]
	switch {
	case !a.selected(row.id) && given:
		return fmt.Errorf("--%s requires --adapter %s", row.option.flag, row.id)
	case !a.selected(row.id):
		return nil
	case value == "":
		return fmt.Errorf("use --adapter %s with --%s %s", row.id, row.option.flag, row.option.placeholder)
	}
	if err := row.option.validate(value); err != nil {
		return fmt.Errorf("--%s: %w", row.option.flag, err)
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
			adapters[row.id] = row.runAdapter(a.bins[row.id], a.options[row.id])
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
