package main

import (
	"errors"
	"flag"
	"fmt"
	"path/filepath"

	"github.com/Neuvelia/tarmind/internal/agent"
)

// serveAdapters is the Agent adapter set `serve` was started with (ADR-0060
// decisions 1 and 2): one --<id>-bin per table row, plus the option flag of a
// row that has one. It is read from the command line once and never changes
// during the process; no request can add, remove or alter an adapter.
type serveAdapters struct {
	table   adapterTable
	bins    adapterBins
	options map[agent.AdapterID]string
	// built holds the adapters registered for execution, by build.
	built map[agent.AdapterID]agent.AgentAdapter
}

// registerServeAdapterFlags adds the binary and option flags of every row of
// table; validate and build then use the same table. serve takes no --adapter
// flag: naming a binary is the opt-in.
func registerServeAdapterFlags(fs *flag.FlagSet, table adapterTable) *serveAdapters {
	s := &serveAdapters{table: table, bins: adapterBins{}, options: map[agent.AdapterID]string{}}
	for _, row := range table {
		id := row.id
		fs.Func(row.binFlag(), "`ABSOLUTE_PATH` to the "+row.display+" binary; registers the adapter and feeds capability detection", func(value string) error {
			s.bins[id] = value
			return nil
		})
		if row.option != nil {
			fs.Func(row.option.flag, "`"+row.option.placeholder+"` for --"+row.binFlag(), func(value string) error {
				s.options[id] = value
				return nil
			})
		}
	}
	return s
}

// validate rejects a relative binary path, an option without its binary and a
// malformed option, each naming its flag.
func (s *serveAdapters) validate() error {
	for _, row := range s.table {
		if value := s.bins[row.id]; value != "" && !filepath.IsAbs(value) {
			return errors.New("--" + row.binFlag() + " must be an absolute path")
		}
		if err := s.validateOption(row); err != nil {
			return err
		}
	}
	return nil
}

func (s *serveAdapters) validateOption(row adapterRow) error {
	if row.option == nil {
		return nil
	}
	value, given := s.options[row.id]
	switch {
	case !given:
		return nil
	case s.bins[row.id] == "":
		return fmt.Errorf("--%s requires --%s", row.option.flag, row.binFlag())
	}
	if err := row.option.validate(value); err != nil {
		return fmt.Errorf("--%s: %w", row.option.flag, err)
	}
	return nil
}

// build registers every row that has its binary and, when it has an option,
// the option too, through the constructor `run` uses (shared Git guard,
// production configuration walk). A binary without its option only feeds
// detection.
func (s *serveAdapters) build() {
	s.built = map[agent.AdapterID]agent.AgentAdapter{}
	for _, row := range s.table {
		binary := s.bins[row.id]
		if binary == "" || (row.option != nil && s.options[row.id] == "") {
			continue
		}
		s.built[row.id] = row.runAdapter(binary, s.options[row.id])
	}
}

// remedy is the next step for an adapter that cannot run: for a registered
// one, check its binary; for one `serve` was started without, ADR-0060
// decision 5.
func (s serveAdapters) remedy(id agent.AdapterID) string {
	if _, registered := s.built[id]; registered {
		return s.table.registeredRemedy(id)
	}
	row, ok := s.table.row(id)
	if ok && row.option != nil && s.bins[id] != "" {
		return "the engine was started without --" + row.option.flag + " " + row.option.placeholder + "; in the desktop, set the " + row.display + " model in Settings, Agents"
	}
	return s.table.serveRemedy(id)
}

// displayName is the row's display name, else the adapter id.
func (s serveAdapters) displayName(id agent.AdapterID) string {
	if row, ok := s.table.row(id); ok {
		return row.display
	}
	return string(id)
}
