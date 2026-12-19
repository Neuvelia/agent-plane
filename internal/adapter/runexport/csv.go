package runexport

import (
	"encoding/csv"
	"io"
	"strconv"
	"strings"
)

// csvHeader returns the fixed column order of the CSV export. Columns are
// append-only; any other change bumps SchemaVersion (ADR-0075 decision 5).
// v1 has 12 columns and no currency: a cost's currency is read with the JSON
// export (owner decision F3.7-Q2, ADR-0075 decision 3 amendment).
func csvHeader() []string {
	return []string{
		"run_id", "node_id", "node_type", "attempt", "status", "verdict", "reason_code",
		"duration_ms", "human_decision", "usage_input_tokens", "usage_output_tokens",
		"usage_cost",
	}
}

// WriteCSV writes the header and one row per attempt: UTF-8 without BOM,
// RFC 4180 quoting through encoding/csv and "\n" line endings. An empty cell
// means unknown, never 0. Every cell is guarded against spreadsheet formula
// injection: reason_code is free text, and the other cells come from an event
// log and a graph snapshot that are read as untrusted data.
func WriteCSV(w io.Writer, run Run) error {
	cw := csv.NewWriter(w)
	if err := cw.Write(csvHeader()); err != nil {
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
	reason := n.ReasonCode(a)
	if startsFormula(reason) {
		// Keep the guarded cell within MaxReasonCodeBytes including the quote.
		reason = cutUTF8(reason, MaxReasonCodeBytes-1)
	}
	row := []string{
		runID, n.NodeID, n.NodeType, strconv.Itoa(a.Number), a.Status, a.Verdict(),
		reason, intCell(a.DurationMS), a.HumanDecision,
		intCell(u.InputTokens), intCell(u.OutputTokens), strCell(u.ProviderCost),
	}
	for i, cell := range row {
		row[i] = guardFormula(cell)
	}
	return row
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
// read as a formula.
func guardFormula(s string) string {
	if startsFormula(s) {
		return "'" + s
	}
	return s
}

// startsFormula reports whether s starts with =, +, -, @, tab or carriage
// return (OWASP CSV injection).
func startsFormula(s string) bool {
	return s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0]))
}
