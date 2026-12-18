package runexport

import (
	"encoding/csv"
	"io"
	"strconv"
)

// CSVHeader is the fixed column order of the CSV export. Columns are
// append-only; any other change bumps SchemaVersion (ADR-0075 decision 5).
var CSVHeader = []string{
	"run_id", "node_id", "node_type", "attempt", "status", "verdict", "reason_code",
	"duration_ms", "human_decision", "usage_input_tokens", "usage_output_tokens",
	"usage_cost", "usage_currency",
}

// WriteCSV writes the header and one row per attempt: UTF-8 without BOM,
// RFC 4180 quoting through encoding/csv and "\n" line endings. An empty cell
// means unknown, never 0. reason_code, the only free-text column, is guarded
// against spreadsheet formula injection.
func WriteCSV(w io.Writer, run Run) error {
	cw := csv.NewWriter(w)
	if err := cw.Write(CSVHeader); err != nil {
		return err
	}
	for _, n := range run.Nodes {
		for _, a := range n.Attempts {
			if err := cw.Write(csvRow(run.RunID, n, a)); err != nil {
				return err
			}
		}
	}
	cw.Flush()
	return cw.Error()
}

func csvRow(runID string, n Node, a Attempt) []string {
	var u Usage
	if a.Usage != nil {
		u = *a.Usage
	}
	return []string{
		runID, n.NodeID, n.NodeType, strconv.Itoa(a.Number), a.Status, a.Verdict(),
		guardFormula(n.ReasonCode(a)), intCell(a.DurationMS), a.HumanDecision,
		intCell(u.InputTokens), intCell(u.OutputTokens), strCell(u.ProviderCost), strCell(u.Currency),
	}
}

func intCell(v *int64) string {
	if v == nil {
		return ""
	}
	return strconv.FormatInt(*v, 10)
}

func strCell(v *string) string {
	if v == nil {
		return ""
	}
	return *v
}

// guardFormula prefixes a single quote to a cell that a spreadsheet could
// read as a formula: it starts with =, +, -, @, tab or carriage return.
func guardFormula(s string) string {
	if s == "" {
		return s
	}
	switch s[0] {
	case '=', '+', '-', '@', '\t', '\r':
		// Keep the cell within MaxReasonCodeBytes including the quote.
		return "'" + cutUTF8(s, MaxReasonCodeBytes-1)
	}
	return s
}
