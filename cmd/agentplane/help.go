package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"slices"
	"strings"
	"text/tabwriter"
)

// programName is the name help, hints and unknown-command messages show. It is
// kept here because a rename is planned.
const programName = "agentplane"

// helpRequest is the parse result of a help flag. It travels the usage error
// path, and usageError answers it with the help of flags.
type helpRequest struct{ flags *flag.FlagSet }

func (*helpRequest) Error() string { return flag.ErrHelp.Error() }

// newFlagSet returns a flag set named after its command that prints nothing
// itself.
func newFlagSet(name string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	return fs
}

// parseFlags is fs.Parse with a help flag turned into a helpRequest.
func parseFlags(fs *flag.FlagSet, args []string) error {
	err := fs.Parse(args)
	if errors.Is(err, flag.ErrHelp) {
		return &helpRequest{flags: fs}
	}
	return err
}

// parseOperand parses a command line whose first argument is an operand. A line
// that starts with a flag is still parsed, so that a help flag or an unknown
// flag is reported before the missing operand.
func parseOperand(fs *flag.FlagSet, args []string, missing string) (string, error) {
	if len(args) > 0 && args[0] != "" && args[0][0] != '-' {
		return args[0], parseFlags(fs, args[1:])
	}
	if err := parseFlags(fs, args); err != nil {
		return "", err
	}
	return "", errors.New(missing)
}

// parseNoArgs parses a command line that takes help flags only.
func parseNoArgs(fs *flag.FlagSet, args []string) error {
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("%s takes no arguments", fs.Name())
	}
	return nil
}

func isHelpFlag(arg string) bool {
	return arg == "-h" || arg == "--help" || arg == "-help"
}

// usageHint is the last line of a usage error of command.
func usageHint(command string) string {
	line := programName + " --help"
	if command != programName {
		line = programName + " " + command + " --help"
	}
	return fmt.Sprintf("Run %q for usage.", line)
}

// helpCommand is `help [COMMAND]` and `--help [COMMAND]`. Help of help itself,
// in any spelling, is the help of what follows it.
func helpCommand(topic []string, stdout, stderr io.Writer) int {
	if len(topic) > 0 && (topic[0] == "help" || isHelpFlag(topic[0])) {
		return helpCommand(topic[1:], stdout, stderr)
	}
	name := strings.Join(topic, " ")
	if name == "" {
		return writeHelp(programHelp(), stdout, stderr)
	}
	if group := commandGroup(name); len(group) > 0 {
		return writeHelp(groupHelp(name, group), stdout, stderr)
	}
	if c, ok := findCommand(name); ok {
		// The command registers its own flags and answers the help flag.
		return c.run(context.Background(), []string{"--help"}, stdout, stderr)
	}
	extendsCommand := func(c command) bool { return strings.HasPrefix(name, c.name+" ") }
	if slices.ContainsFunc(commandTable(), extendsCommand) {
		// A flag is named without its value.
		name, _, _ = strings.Cut(name, "=")
		return usageError(programName, fmt.Errorf("unknown help topic %q", name), wantsJSON(topic), stdout, stderr)
	}
	return unknownCommand(topic, wantsJSON(topic), stdout, stderr)
}

func writeHelp(text string, stdout, stderr io.Writer) int {
	if _, err := io.WriteString(stdout, text); err != nil {
		return presentationError(err, stderr)
	}
	return exitOK
}

func programHelp() string {
	rows := append(commandTable(), command{name: "help", summary: "Show help for a command (also -h, --help)"})
	return fmt.Sprintf("Usage: %[1]s <command> [flags]\n\nCommands:\n%[2]s\nRun \"%[1]s <command> --help\" for the flags of a command.\n", programName, commandList(rows))
}

func groupHelp(group string, rows []command) string {
	return fmt.Sprintf("Usage: %[1]s %[2]s <command> [flags]\n\nCommands:\n%[3]s\nRun \"%[1]s %[2]s <command> --help\" for the flags of a command.\n", programName, group, commandList(rows))
}

// commandList is one aligned line per command.
func commandList(rows []command) string {
	var text strings.Builder
	w := tabwriter.NewWriter(&text, 0, 0, 2, ' ', 0)
	for _, c := range rows {
		// Writing to a strings.Builder cannot fail.
		_, _ = fmt.Fprintf(w, "  %s\t%s\n", c.name, c.summary)
	}
	_ = w.Flush()
	return text.String()
}

// writeCommandHelp prints the help of the command flags is named after, with
// the flags as the command registered them.
func writeCommandHelp(flags *flag.FlagSet, stdout, stderr io.Writer) int {
	c, _ := findCommand(flags.Name())
	var text strings.Builder
	synopsis := strings.Join(strings.Fields(programName+" "+c.name+" "+c.operand), " ")
	fmt.Fprintf(&text, "Usage: %s [flags]\n\n%s.\n\nFlags:\n", synopsis, c.summary)
	flags.VisitAll(func(f *flag.Flag) { text.WriteString(flagHelp(f)) })
	text.WriteString("  -h, --help\n        Show this help.\n")
	return writeHelp(text.String(), stdout, stderr)
}

// flagHelp is the two lines of one flag. A word in back quotes in the usage
// text names the flag's value.
func flagHelp(f *flag.Flag) string {
	value, usage := flag.UnquoteUsage(f)
	name := "--" + f.Name
	if value != "" {
		name += " " + value
	}
	switch f.DefValue {
	case "", "false", "0s", "[]":
	default:
		usage += " (default " + f.DefValue + ")"
	}
	return fmt.Sprintf("  %s\n        %s\n", name, usage)
}
