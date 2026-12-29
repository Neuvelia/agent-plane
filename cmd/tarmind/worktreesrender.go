package main

import (
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/Neuvelia/tarmind/internal/app/cleanup"
)

// renderWorktrees writes one line per item. Paths, refs and node IDs are
// quoted: they come from the repository and the log.
func renderWorktrees(w io.Writer, report cliWorktrees, removing bool) error {
	var text strings.Builder
	fmt.Fprintf(&text, "repository %s\n", strconv.Quote(report.Repository))
	if len(report.Items) == 0 {
		text.WriteString("Nothing to report: the repository has no worktree or ref of a run.\n")
	}
	counts := map[cleanup.State]int{}
	for _, item := range report.Items {
		counts[item.State]++
		writeWorktreeItem(&text, item)
	}
	if !removing && counts[cleanup.Removable]+counts[cleanup.Unintegrated] > 0 {
		fmt.Fprintf(&text, "Nothing was removed: %d removable, %d unintegrated. --remove removes the removable ones; --include-unintegrated adds the others.\n",
			counts[cleanup.Removable], counts[cleanup.Unintegrated])
	}
	if removing {
		fmt.Fprintf(&text, "%d removed, %d failed\n", counts[cleanup.Removed], counts[cleanup.Failed])
	}
	_, err := io.WriteString(w, text.String())
	return err
}

func writeWorktreeItem(text *strings.Builder, item cliWorktreeItem) {
	name := item.Path
	if item.Kind == kindRef {
		name = item.Ref
	}
	fmt.Fprintf(text, "%-12s %-8s %s\n", item.State, item.Kind, strconv.Quote(name))
	text.WriteString("    ")
	if item.RunID != "" {
		fmt.Fprintf(text, "run %s (%s", item.RunID, item.RunState)
		if item.RunStatus != "" {
			fmt.Fprintf(text, ", %s", item.RunStatus)
		}
		text.WriteString(")")
		if item.NodeID != "" {
			fmt.Fprintf(text, " node %s", strconv.Quote(item.NodeID))
		}
		text.WriteString(": ")
	}
	fmt.Fprintf(text, "%s: %s\n", item.Reason, item.Detail)
}
