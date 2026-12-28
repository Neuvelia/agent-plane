package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// helpTopics are every command and group that has help; "" is the program.
func helpTopics() []string {
	topics := []string{"", "graph", "runs"}
	for _, c := range commandTable() {
		topics = append(topics, c.name)
	}
	return topics
}

func helpText(t *testing.T, topic string) string {
	t.Helper()
	code, stdout, stderr := invoke(t, context.Background(), append([]string{"help"}, strings.Fields(topic)...)...)
	if code != exitOK || stderr != "" {
		t.Fatalf("help %q: exit=%d stderr=%q", topic, code, stderr)
	}
	return stdout
}

// Run with -update only when a change of the help text is intended.
func TestGoldenHelp(t *testing.T) {
	for _, topic := range helpTopics() {
		name := strings.ReplaceAll(topic, " ", "-")
		if topic == "" {
			name = "program"
		}
		path := filepath.Join("testdata", "help", name+".txt")
		got := helpText(t, topic)
		if *updateGolden {
			if err := os.WriteFile(path, []byte(got), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		want, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if got != strings.ReplaceAll(string(want), "\r\n", "\n") {
			t.Errorf("help %q differs from %s:\n%s", topic, path, got)
		}
	}
}

func TestEveryHelpSpellingPrintsTheSameText(t *testing.T) {
	for _, topic := range helpTopics() {
		want := helpText(t, topic)
		words := strings.Fields(topic)
		for _, args := range [][]string{
			append(slices.Clone(words), "--help"),
			append(slices.Clone(words), "-h"),
			append([]string{"--help"}, words...),
			append([]string{"-h"}, words...),
		} {
			code, stdout, stderr := invoke(t, context.Background(), args...)
			if code != exitOK || stdout != want || stderr != "" {
				t.Errorf("%q: exit=%d stderr=%q stdout=%q", args, code, stderr, stdout)
			}
		}
	}
}

func TestHelpFlagWinsAfterOtherArguments(t *testing.T) {
	for _, args := range [][]string{
		{"run", "missing.yaml", "--help"},
		{"run", "--json", "--help"},
		{"serve", "--store-dir", "x", "-h"},
		{"graph", "import", "--json", "--help"},
		{"runs", "show", "some-id", "--help"},
	} {
		code, stdout, stderr := invoke(t, context.Background(), args...)
		if code != exitOK || !strings.HasPrefix(stdout, "Usage: agentplane ") || stderr != "" {
			t.Errorf("%q: exit=%d stdout=%q stderr=%q", args, code, stdout, stderr)
		}
	}
}

// roadmap: F0.7-AC3
func TestEveryCommandIsListedByItsParent(t *testing.T) {
	program := helpText(t, "")
	for _, c := range commandTable() {
		if !strings.Contains(program, "\n  "+c.name+" ") {
			t.Errorf("program help lacks %q", c.name)
		}
		if group, _, grouped := strings.Cut(c.name, " "); grouped && !strings.Contains(helpText(t, group), "\n  "+c.name+" ") {
			t.Errorf("help of %q lacks %q", group, c.name)
		}
		if c.summary == "" {
			t.Errorf("%q has no summary", c.name)
		}
	}
}

// roadmap: F0.7-AC3
func TestEveryFlagHasADescription(t *testing.T) {
	for _, c := range commandTable() {
		lines := strings.Split(helpText(t, c.name), "\n")
		for i, line := range lines {
			if !strings.HasPrefix(line, "  -") {
				continue
			}
			description := strings.TrimSpace(lines[i+1])
			if description == "" || strings.HasPrefix(description, "(default") {
				t.Errorf("%q: flag %q has no description", c.name, line)
			}
		}
	}
}

// Help must not create a store, a file or anything else where it runs.
func TestHelpHasNoSideEffects(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	for _, name := range []string{"HOME", "XDG_CACHE_HOME", "TMPDIR"} {
		t.Setenv(name, dir)
	}
	t.Setenv("PATH", "")
	for _, topic := range helpTopics() {
		helpText(t, topic)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("help wrote %v", entries)
	}
}

func TestVersionAliases(t *testing.T) {
	_, want, _ := invoke(t, context.Background(), "version")
	code, stdout, stderr := invoke(t, context.Background(), "--version")
	if code != exitOK || stdout != want || stderr != "" || want == "" {
		t.Fatalf("exit=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
}

// roadmap: F0.7-AC3
func TestCommandLineMistakesAreNamedAndHintAtHelp(t *testing.T) {
	for _, test := range []struct {
		args    []string
		message string
		hint    string
	}{
		{[]string{"bogus"}, `unknown command "bogus"`, "agentplane --help"},
		{[]string{"--bogus=secret"}, `unknown flag "--bogus"`, "agentplane --help"},
		{[]string{"runs", "bogus"}, `unknown command "runs bogus"`, "agentplane --help"},
		{[]string{"help", "bogus"}, `unknown command "bogus"`, "agentplane --help"},
		{[]string{"graph validate"}, `unknown command "graph validate"`, "agentplane --help"},
		{[]string{"runs", "--bogus"}, `unknown flag "--bogus"`, "agentplane --help"},
		{[]string{"help", "run", "extra"}, `unknown help topic "run extra"`, "agentplane --help"},
		{[]string{"help", "graph", "import", "x"}, `unknown help topic "graph import x"`, "agentplane --help"},
		{[]string{"help", "runs", "show", "--bogus=secret"}, `unknown help topic "runs show --bogus"`, "agentplane --help"},
		{[]string{"help", "graph", "bogus"}, `unknown command "graph bogus"`, "agentplane --help"},
		{[]string{"help", "--help", "--bogus"}, `unknown flag "--bogus"`, "agentplane --help"},
		{[]string{"runs"}, "a subcommand is required", "agentplane runs --help"},
		{[]string{"run", "--bogus", "x"}, "-bogus", "agentplane run --help"},
		{[]string{"run", "x.yaml", "--bogus"}, "-bogus", "agentplane run --help"},
		{[]string{"run"}, "run requires a graph file path first", "agentplane run --help"},
		{[]string{"runs", "show", "--bogus"}, "-bogus", "agentplane runs show --help"},
		{[]string{"serve", "--bogus"}, "-bogus", "agentplane serve --help"},
		{[]string{"self-check", "x"}, "takes no arguments", "agentplane self-check --help"},
		{[]string{"version", "x"}, "takes no arguments", "agentplane version --help"},
	} {
		code, stdout, stderr := invoke(t, context.Background(), test.args...)
		hint := `Run "` + test.hint + `" for usage.` + "\n"
		if code != exitUsage || stdout != "" || !strings.Contains(stderr, test.message) || !strings.HasSuffix(stderr, hint) {
			t.Errorf("%q: exit=%d stdout=%q stderr=%q", test.args, code, stdout, stderr)
		}
	}
}

// `help` is a listed command, so it answers for itself in every spelling.
func TestHelpOfHelpIsTheProgramHelp(t *testing.T) {
	want := helpText(t, "")
	for _, first := range []string{"help", "--help", "-h"} {
		for _, second := range []string{"help", "--help", "-h"} {
			code, stdout, stderr := invoke(t, context.Background(), first, second)
			if code != exitOK || stdout != want || stderr != "" {
				t.Errorf("%s %s: exit=%d stdout=%q stderr=%q", first, second, code, stdout, stderr)
			}
		}
	}
}

// A usage error with --json is one JSON document on stdout, also for the
// commands that have no --json flag themselves.
func TestVersionAndHelpUsageErrorsKeepTheJSONDocument(t *testing.T) {
	for _, test := range []struct {
		args    []string
		command string
		message string
	}{
		{[]string{"version", "--json"}, "version", "-json"},
		{[]string{"--version", "--json"}, "version", "-json"},
		{[]string{"help", "--json"}, programName, `unknown flag "--json"`},
		{[]string{"--help", "--json"}, programName, `unknown flag "--json"`},
		{[]string{"help", "--help", "--json"}, programName, `unknown flag "--json"`},
		{[]string{"help", "bogus", "--json"}, programName, `unknown command "bogus"`},
		{[]string{"help", "run", "--json"}, programName, `unknown help topic "run --json"`},
	} {
		code, stdout, stderr := invoke(t, context.Background(), test.args...)
		var document cliDocument
		if err := json.Unmarshal([]byte(stdout), &document); err != nil {
			t.Errorf("%q: stdout=%q stderr=%q: %v", test.args, stdout, stderr, err)
			continue
		}
		if code != exitUsage || stderr != "" || document.Command != test.command || document.Status != "error" ||
			document.Error == nil || document.Error.Kind != "usage" || !strings.Contains(document.Error.Message, test.message) {
			t.Errorf("%q: exit=%d stdout=%q stderr=%q", test.args, code, stdout, stderr)
		}
	}
}

func TestNoCommandPrintsTheCommandsToStderr(t *testing.T) {
	code, stdout, stderr := invoke(t, context.Background())
	if code != exitUsage || stdout != "" || stderr != helpText(t, "") {
		t.Fatalf("exit=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
}

// The README CLI reference must name the flags each command registers.
func TestReadmeCLIReferenceMatchesHelp(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	_, section, _ := strings.Cut(strings.ReplaceAll(string(data), "\r\n", "\n"), "## CLI runner\n\n```text\n")
	reference, _, _ := strings.Cut(section, "```")
	flagName := regexp.MustCompile(`--(<id>-)?[a-z][a-z-]*`)
	helpFlag := regexp.MustCompile(`(?m)^  (--[a-z][a-z-]*)`)
	adapterBin := regexp.MustCompile(`^--[a-z-]+-bin$`)
	for _, c := range commandTable() {
		var documented, registered []string
		for _, line := range strings.Split(reference, "\n") {
			if line == "agentplane "+c.name || strings.HasPrefix(line, "agentplane "+c.name+" ") {
				documented = append(documented, flagName.FindAllString(line, -1)...)
				documented = append(documented, "listed")
			}
		}
		if len(documented) == 0 {
			t.Errorf("README lacks %q", c.name)
			continue
		}
		for _, match := range helpFlag.FindAllStringSubmatch(helpText(t, c.name), -1) {
			name := match[1]
			if adapterBin.MatchString(name) {
				name = "--<id>-bin"
			}
			registered = append(registered, name)
		}
		registered = append(registered, "listed")
		slices.Sort(documented)
		slices.Sort(registered)
		if !slices.Equal(slices.Compact(documented), slices.Compact(registered)) {
			t.Errorf("README %q names %v, help has %v", c.name, documented, registered)
		}
	}
}
