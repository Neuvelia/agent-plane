package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/store"
)

const unknownRunID = "11111111-2222-4333-8444-555555555555"

// runIDCommands are the `runs` commands that take a run ID.
func runIDCommands() map[string][]string {
	commands := map[string][]string{
		"show":              {"runs", "show", unknownRunID},
		"show --json":       {"runs", "show", unknownRunID, "--json"},
		"export":            {"runs", "export", unknownRunID, "--format", "json"},
		"orphans":           {"runs", "orphans", unknownRunID},
		"orphans --json":    {"runs", "orphans", unknownRunID, "--json"},
		"orphans terminate": {"runs", "orphans", unknownRunID, "--terminate"},
	}
	if runtime.GOOS != windowsGOOS { // refused there before the store is read
		commands["resume"] = []string{"runs", "resume", unknownRunID}
		commands["resume --json"] = []string{"runs", "resume", unknownRunID, "--json"}
	}
	return commands
}

// commandMessage is the error text of a command: stderr, or the document.
func commandMessage(t *testing.T, args []string, stdout, stderr string) string {
	t.Helper()
	if !wantsJSON(args) {
		return stderr
	}
	var document cliDocument
	if err := json.Unmarshal([]byte(stdout), &document); err != nil || document.Error == nil {
		t.Fatalf("no error document (%v): %s", err, stdout)
	}
	return document.Error.Message
}

func TestAnUnknownRunNamesTheStoreAndTheRemedy(t *testing.T) {
	empty := t.TempDir()
	missing := filepath.Join(empty, "missing")
	for name, command := range runIDCommands() {
		for _, dir := range []string{empty, missing} {
			t.Run(name+" "+filepath.Base(dir), func(t *testing.T) {
				args := append(append([]string{}, command...), "--store-dir", dir)
				code, stdout, stderr := cli(t, args...)
				message := commandMessage(t, args, stdout, stderr)
				if code != exitRun {
					t.Fatalf("exit %d: %s", code, message)
				}
				for _, want := range []string{"run " + unknownRunID + ": no such run in the store " + dir + ";", "`tarmind runs list`", "--store-dir"} {
					if !strings.Contains(message, want) {
						t.Errorf("%q lacks %q", message, want)
					}
				}
				if strings.Contains(message, "graph.yaml") {
					t.Errorf("%q names an internal file", message)
				}
			})
		}
	}
	if _, err := os.Stat(missing); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("a command created the store: %v", err)
	}
}

func TestAnUnknownRunInTheDefaultStoreNamesItsAbsolutePath(t *testing.T) {
	t.Chdir(t.TempDir())
	want, err := filepath.Abs(defaultStoreDir)
	if err != nil {
		t.Fatal(err)
	}
	if code, _, stderr := cli(t, "runs", "show", unknownRunID); code != exitRun || !strings.Contains(stderr, want) {
		t.Fatalf("exit %d: %q lacks %q", code, stderr, want)
	}
}

func TestADamagedRunIsNotReportedAsUnknown(t *testing.T) {
	commands := runIDCommands()
	for _, name := range []string{"show", "show --json", "export", "resume"} {
		command, offered := commands[name]
		if !offered {
			continue
		}
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.Mkdir(filepath.Join(dir, unknownRunID), 0o700); err != nil {
				t.Fatal(err)
			}
			args := append(append([]string{}, command...), "--store-dir", dir)
			code, stdout, stderr := cli(t, args...)
			message := commandMessage(t, args, stdout, stderr)
			if code != exitRun || strings.Contains(message, "no such run") || !strings.Contains(message, "read graph snapshot") {
				t.Fatalf("exit %d: %s", code, message)
			}
		})
	}
}

func TestRunsListWarnsAboutANamedStoreThatDoesNotExist(t *testing.T) {
	empty := t.TempDir()
	missing := filepath.Join(empty, "missing")
	for _, mode := range [][]string{nil, {"--json"}} {
		list := func(dir string) (int, string, string) {
			return cli(t, append([]string{"runs", "list", "--store-dir", dir}, mode...)...)
		}
		wantCode, wantOut, quiet := list(empty)
		code, stdout, stderr := list(missing)
		if quiet != "" || wantCode != exitOK {
			t.Fatalf("empty store: exit %d, stderr %q", wantCode, quiet)
		}
		if code != wantCode || stdout != wantOut {
			t.Fatalf("exit %d, stdout %q; an empty store gives %d, %q", code, stdout, wantCode, wantOut)
		}
		if !strings.Contains(stderr, "the store directory "+missing+" does not exist") {
			t.Fatalf("stderr %q", stderr)
		}
	}
	if _, err := os.Stat(missing); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("listing created the store: %v", err)
	}
}

func TestRunsListSaysThatAnEmptyStoreDirIsEmpty(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	for _, mode := range [][]string{nil, {"--json"}} {
		wantCode, wantOut, _ := cli(t, append([]string{"runs", "list"}, mode...)...)
		code, stdout, stderr := cli(t, append([]string{"runs", "list", "--store-dir", ""}, mode...)...)
		if code != exitOK || code != wantCode || stdout != wantOut {
			t.Fatalf("exit %d, stdout %q", code, stdout)
		}
		if !strings.Contains(stderr, "--store-dir is empty") || strings.Contains(stderr, "does not exist") || strings.Contains(stderr, dir) {
			t.Fatalf("stderr %q", stderr)
		}
	}
}

func TestRunsListIsQuietBeforeTheFirstRun(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	if code, stdout, stderr := cli(t, "runs", "list"); code != exitOK || stdout != "" || stderr != "" {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatalf("listing created %v (%v)", entries, err)
	}
}

func TestStoreMessagesShowControlCharactersOfTheDirectory(t *testing.T) {
	const dir = "missing\x1b[2J\nstore"
	var stderr bytes.Buffer
	warnMissingStore(dir, forDisplay(&stderr, true))
	unknown := explainUnknownRun(store.ErrNoRun, unknownRunID, dir).Error()
	for _, text := range []string{strings.TrimSuffix(stderr.String(), "\n"), unknown} {
		if strings.ContainsAny(text, "\x1b\n") || !strings.Contains(text, `missing\x1b[2J\nstore`) {
			t.Errorf("%q", text)
		}
	}
}

func TestExplainUnknownRunLeavesOtherErrorsAlone(t *testing.T) {
	other := errors.New("other")
	if got := explainUnknownRun(other, unknownRunID, "store"); got.Error() != other.Error() {
		t.Errorf("got %v", got)
	}
	if got := explainUnknownRun(store.ErrRunNotFound, "not-a-run", "store"); got.Error() != store.ErrRunNotFound.Error() {
		t.Errorf("got %v", got)
	}
}
