package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"text/tabwriter"

	"agentplane/internal/agent"
)

// adaptersDocument is the `agentplane adapters --json` output (ADR-0062
// decision 2): the adapter table as names only, in table order.
type adaptersDocument struct {
	Version  int             `json:"version"`
	Adapters []adaptersEntry `json:"adapters"`
}

type adaptersEntry struct {
	ID          agent.AdapterID `json:"id"`
	Display     string          `json:"display"`
	BinFlag     string          `json:"bin_flag"`
	Option      *adaptersOption `json:"option"`
	ProviderEnv []string        `json:"provider_env"`
}

type adaptersOption struct {
	Flag        string `json:"flag"`
	Placeholder string `json:"placeholder"`
}

// document lists table as names only; every slice is non-nil so the JSON
// has no null list.
func (t adapterTable) document() adaptersDocument {
	doc := adaptersDocument{Version: 1, Adapters: make([]adaptersEntry, 0, len(t))}
	for _, row := range t {
		entry := adaptersEntry{ID: row.id, Display: row.display, BinFlag: row.binFlag(), ProviderEnv: append([]string{}, row.providerEnv...)}
		if row.option != nil {
			entry.Option = &adaptersOption{Flag: row.option.flag, Placeholder: row.option.placeholder}
		}
		doc.Adapters = append(doc.Adapters, entry)
	}
	return doc
}

// adaptersCommand prints the adapter table. It runs no adapter, reads no
// environment value and writes nothing but its output. Without --json it
// prints an aligned table of ids and display names only.
func adaptersCommand(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("adapters", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	jsonMode := fs.Bool("json", false, "emit the adapter table as one JSON document")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		return usageError("adapters", err, wantsJSON(args), stdout, stderr)
	}
	table := installedAdapters()
	if *jsonMode {
		if err := writeAdapterDocument(stdout, table); err != nil {
			return presentationError(err, stderr)
		}
		return exitOK
	}
	if err := writeAdapterTable(stdout, table); err != nil {
		return presentationError(err, stderr)
	}
	return exitOK
}

// writeAdapterDocument prints table as one JSON document, byte-exact also on a
// terminal.
func writeAdapterDocument(out io.Writer, table adapterTable) error {
	return json.NewEncoder(exactBytes(out)).Encode(table.document())
}

// writeAdapterTable prints one aligned line per row: id and display name.
func writeAdapterTable(out io.Writer, table adapterTable) error {
	w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	for _, row := range table {
		if _, err := fmt.Fprintf(w, "%s\t%s\n", row.id, row.display); err != nil {
			return err
		}
	}
	return w.Flush()
}
