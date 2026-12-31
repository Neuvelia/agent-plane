package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	goruntime "runtime"
	"slices"
	"strings"

	"github.com/Neuvelia/tarmind/internal/version"
)

// command is one row of the command table. Dispatch and help read the same
// rows, so a command cannot be run without being listed.
type command struct {
	// name is the words that select the command, for example "runs list".
	name    string
	operand string
	summary string
	run     func(ctx context.Context, args []string, stdout, stderr io.Writer) int
}

// commandTable lists every command in the order help shows them.
func commandTable() []command {
	return slices.Concat(graphCommands(), runCommands(), otherCommands())
}

func graphCommands() []command {
	return []command{
		{"graph validate", "PATH", "Check a graph file without running it", noContext(validateCommand)},
		{"graph permissions", "PATH", "Report what a graph requests and what this machine can enforce", permissionsCommand},
		{"graph import", "SOURCE", "Translate an agentctl v1 file into a graph", noContext(graphImportCommand)},
	}
}

func runCommands() []command {
	resume := func(ctx context.Context, args []string, stdout, stderr io.Writer) int {
		return resumeCommand(ctx, goruntime.GOOS, args, stdout, stderr)
	}
	worktrees := func(ctx context.Context, args []string, stdout, stderr io.Writer) int {
		return worktreesCommand(ctx, goruntime.GOOS, args, stdout, stderr)
	}
	return []command{
		{"run", "PATH", "Run a graph file", executeCommand},
		{"runs list", "", "List stored runs", storedRuns("list")},
		{"runs show", "RUN_ID", "Show the events of a stored run", storedRuns("show")},
		{"runs resume", "RUN_ID", "Continue an interrupted run", resume},
		{"runs orphans", "[RUN_ID]", "Report or stop processes a run left behind", orphansCommand},
		{"runs worktrees", "", "List or remove worktrees and refs that runs left", worktrees},
		{"runs prune", "", "Remove runs past the store's retention", runsPruneCommand},
		{"runs export", "RUN_ID", "Export a finished run as JSON or CSV", noContext(runsExportCommand)},
		{"runs artifact", "RUN_ID ARTIFACT_ID", "Write one stored artifact to a file", noContext(runsArtifactCommand)},
	}
}

func otherCommands() []command {
	return []command{
		{"serve", "", "Start the loopback API for local clients", serveCommand},
		{"adapters", "", "List the supported Agent adapters", noContext(adaptersCommand)},
		{"diagnostics", "", "Write a health report that is safe to share", diagnosticsCommand},
		{"self-check", "", "Check that the runner works on this machine", selfCheckCommand},
		{"version", "", "Print the version (also --version)", noContext(versionCommand)},
	}
}

func noContext(run func([]string, io.Writer, io.Writer) int) func(context.Context, []string, io.Writer, io.Writer) int {
	return func(_ context.Context, args []string, stdout, stderr io.Writer) int {
		return run(args, stdout, stderr)
	}
}

func storedRuns(sub string) func(context.Context, []string, io.Writer, io.Writer) int {
	return func(ctx context.Context, args []string, stdout, stderr io.Writer) int {
		return runsCommand(ctx, sub, args, stdout, stderr)
	}
}

func findCommand(name string) (command, bool) {
	for _, c := range commandTable() {
		if c.name == name {
			return c, true
		}
	}
	return command{}, false
}

// commandGroup returns the commands whose first word is group, for example
// every `runs` command.
func commandGroup(group string) []command {
	var rows []command
	for _, c := range commandTable() {
		if strings.HasPrefix(c.name, group+" ") {
			rows = append(rows, c)
		}
	}
	return rows
}

func runCommand(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		return missingCommand(stderr)
	}
	switch {
	case args[0] == "help", isHelpFlag(args[0]):
		return helpCommand(args[1:], stdout, stderr)
	case args[0] == "--version":
		return versionCommand(args[1:], stdout, stderr)
	}
	words := min(len(args), 2)
	for ; words > 0; words-- {
		// An argument that holds a space never joins into a command name.
		if c, ok := findCommand(strings.Join(args[:words], " ")); ok && !strings.Contains(args[0], " ") {
			return c.run(ctx, args[words:], stdout, stderr)
		}
	}
	return unmatchedCommand(args, stdout, stderr)
}

// unmatchedCommand handles a command line that selects no command: a group on
// its own or with a help flag, or an unknown word.
func unmatchedCommand(args []string, stdout, stderr io.Writer) int {
	group := commandGroup(args[0])
	switch {
	case len(group) > 0 && len(args) > 1 && isHelpFlag(args[1]):
		return writeHelp(groupHelp(args[0], group), stdout, stderr)
	case len(group) > 0 && len(args) == 1:
		return usageError(args[0], errors.New("a subcommand is required"), false, stdout, stderr)
	}
	return unknownCommand(args, wantsJSON(args), stdout, stderr)
}

// unknownCommand names what was not understood: the first word, or what follows
// a group. A flag is named without its value.
func unknownCommand(args []string, jsonMode bool, stdout, stderr io.Writer) int {
	name := args[0]
	if len(args) > 1 && len(commandGroup(name)) > 0 {
		name += " " + args[1]
		if strings.HasPrefix(args[1], "-") {
			name = args[1]
		}
	}
	kind := "command"
	if strings.HasPrefix(name, "-") {
		kind = "flag"
		name, _, _ = strings.Cut(name, "=")
	}
	return usageError(programName, fmt.Errorf("unknown %s %q", kind, name), jsonMode, stdout, stderr)
}

func missingCommand(stderr io.Writer) int {
	if _, err := io.WriteString(stderr, programHelp()); err != nil {
		return presentationError(err, stderr)
	}
	return exitUsage
}

func versionCommand(args []string, stdout, stderr io.Writer) int {
	if err := parseNoArgs(newFlagSet("version"), args); err != nil {
		return usageError("version", err, wantsJSON(args), stdout, stderr)
	}
	if _, err := io.WriteString(stdout, version.Report()); err != nil {
		return presentationError(err, stderr)
	}
	return exitOK
}
