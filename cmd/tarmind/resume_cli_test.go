package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/resume"
	"github.com/Neuvelia/tarmind/internal/store"
	"github.com/Neuvelia/tarmind/internal/testenv"
)

// F3.3 T4b-2: `runs resume` through the command. A crash is a log cut after a
// chosen event; killed processes are in resume_cli_unix_test.go.

// resumeDocument is the part of the --json document these tests read.
type resumeDocument struct {
	Command  string        `json:"command"`
	Status   string        `json:"status"`
	RunID    string        `json:"run_id"`
	Warnings *[]cliWarning `json:"warnings"`
	// Isolation is workspace_isolation as printed.
	Isolation json.RawMessage `json:"workspace_isolation"`
	Error     *cliError       `json:"error"`
	Outputs   []struct {
		Value any `json:"value"`
	} `json:"outputs"`
	Events []struct {
		Type string `json:"type"`
	} `json:"events"`
}

func resumeCLI(t *testing.T, s store.Store, id string, extra ...string) (int, string, string) {
	t.Helper()
	return cli(t, append([]string{"runs", "resume", id, "--store-dir", s.Dir}, extra...)...)
}

func resumeJSON(t *testing.T, s store.Store, id string, extra ...string) (int, resumeDocument, string) {
	t.Helper()
	code, out, errout := resumeCLI(t, s, id, append(extra, "--json")...)
	var document resumeDocument
	if err := json.Unmarshal([]byte(out), &document); err != nil {
		t.Fatalf("code=%d stdout=%q stderr=%q: %v", code, out, errout, err)
	}
	return code, document, errout
}

func warningNames(document resumeDocument) (names []resume.WarningCode) {
	for _, w := range *document.Warnings {
		names = append(names, w.Code)
	}
	return names
}

func appendTorn(t *testing.T, path, text string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.WriteString(text)
	if err = errors.Join(err, f.Close()); err != nil {
		t.Fatal(err)
	}
}

// recordedFlags is what the operator of a run with Agent nodes types again:
// the binary of each adapter the run was started with.
func recordedFlags(t *testing.T, s store.Store, id string) []string {
	t.Helper()
	manifest, err := s.ReadManifest(id)
	if err != nil {
		t.Fatal(err)
	}
	var flags []string
	for _, adapter := range manifest.Adapters {
		flags = append(flags, "--"+adapter.ID+"-bin", adapter.Binary)
	}
	return flags
}

// cutRun is resumeDoc cut while b was running.
func cutRun(t *testing.T) (store.Store, string, string) {
	t.Helper()
	s, work, id := resumableStored(t, "", exitOK)
	cutLog(t, s, id, events.NodeStarted, "b")
	return s, work, id
}

func logBytes(t *testing.T, s store.Store, id string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(s.Dir, id, "events.jsonl"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return string(data)
}

func editManifest(t *testing.T, s store.Store, id string, edit func(map[string]any)) {
	t.Helper()
	path := filepath.Join(s.Dir, id, "resume.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	manifest := map[string]any{}
	if err := json.Unmarshal(data, &manifest); err != nil {
		t.Fatal(err)
	}
	edit(manifest)
	if data, err = json.Marshal(manifest); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func rewrite(t *testing.T, path string, change func(string) string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(change(string(data))), 0o600); err != nil {
		t.Fatal(err)
	}
}

// valueFileOf is the value file of the output of node a.
func valueFileOf(t *testing.T, s store.Store, id string) string {
	t.Helper()
	record, err := s.Read(id)
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Join(s.Dir, id, "values", valueRefOf(t, record.Events, "a")["stdout"]+".json")
}

func TestRunsResumeRunsOnlyWhatIsLeft(t *testing.T) {
	s, work, id := cutRun(t)
	code, out, errout := resumeCLI(t, s, id, "--retry", "b")
	if code != exitOK || !strings.Contains(out, "[d stdout] j>a>b>d") || !strings.Contains(errout, "warning: no_record: ") || !strings.Contains(errout, "d succeeded") {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, out, errout)
	}
	if got := counts(t, work); !reflect.DeepEqual(got, map[string]int{"a": 1, "b": 2, "c": 1, "d": 2}) {
		t.Fatalf("executions = %v", got)
	}
}

func TestRunsResumeJSONOutput(t *testing.T) {
	s, _, id := cutRun(t)
	code, refused, _ := resumeJSON(t, s, id)
	if code != exitRun || refused.Command != "runs resume" || refused.Status != "error" || refused.RunID != id ||
		refused.Error == nil || refused.Error.Code != resume.CodeUncertainNodes || !slices.Equal(refused.Error.Nodes, []string{"b"}) ||
		!strings.Contains(refused.Error.Message, "add: --retry b") {
		t.Fatalf("code=%d %+v %+v", code, refused, refused.Error)
	}
	code, done, errout := resumeJSON(t, s, id, "--retry", "b")
	// The output of a reached b, and the output of b reached d.
	if code != exitOK || done.Command != "runs resume" || done.Status != "succeeded" || done.RunID != id || done.Error != nil ||
		len(done.Outputs) != 1 || done.Outputs[0].Value != "j>a>b>d" || done.Events[0].Type != string(events.RunResumed) {
		t.Fatalf("code=%d %+v", code, done)
	}
	if !slices.Equal(warningNames(done), []resume.WarningCode{resume.WarnNoRecord}) || !strings.Contains(errout, "warning: no_record: ") {
		t.Fatalf("warnings %+v, stderr %q", done.Warnings, errout)
	}
}

func TestRunsResumeWatchShowsEveryEventOnce(t *testing.T) {
	s, _, id := cutRun(t)
	code, _, errout := resumeCLI(t, s, id, "--retry", "b", "--watch")
	if code != exitOK || strings.Count(errout, "b running") != 1 || strings.Count(errout, "d succeeded") != 1 || strings.Contains(errout, "a running") {
		t.Fatalf("code=%d stderr=%q", code, errout)
	}
}

// graphOf is the path of the graph file of a run of resumableStored.
func graphOf(work string) string { return filepath.Join(work, "graph.yaml") }

type refusalCase struct {
	name    string
	setup   func(t *testing.T, s store.Store, work, id string)
	args    []string
	exit    int
	code    resume.Code
	message string
}

func manifestSetting(key string, value any) func(*testing.T, store.Store, string, string) {
	return func(t *testing.T, s store.Store, _, id string) {
		editManifest(t, s, id, func(m map[string]any) { m[key] = value })
	}
}

func removeValue(t *testing.T, s store.Store, _, id string) {
	if err := os.Remove(valueFileOf(t, s, id)); err != nil {
		t.Fatal(err)
	}
}

var retryB = []string{"--retry", "b"}

var refusalCases = []refusalCase{
	{name: "locked", args: retryB, exit: exitRun, code: resume.CodeLocked, setup: func(t *testing.T, s store.Store, _, id string) {
		held, err := s.Reopen(id)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = held.Close() })
	}},
	{name: "graph changed", args: retryB, exit: exitRun, code: resume.CodeGraphChanged, setup: func(t *testing.T, _ store.Store, work, _ string) {
		rewrite(t, graphOf(work), func(doc string) string { return strings.Replace(doc, "printf c\"", "printf C\"", 1) })
	}},
	{name: "graph missing", args: retryB, exit: exitRun, code: resume.CodeGraphChanged, setup: func(t *testing.T, _ store.Store, work, _ string) {
		if err := os.Remove(graphOf(work)); err != nil {
			t.Fatal(err)
		}
	}},
	{name: "no manifest", args: retryB, exit: exitRun, code: resume.CodeValuesMissing, setup: func(t *testing.T, s store.Store, _, id string) {
		if err := os.Remove(filepath.Join(s.Dir, id, "resume.json")); err != nil {
			t.Fatal(err)
		}
	}},
	{name: "value missing", args: retryB, exit: exitRun, code: resume.CodeValuesMissing, message: "a.outputs.stdout", setup: removeValue},
	{name: "value corrupt", args: retryB, exit: exitRun, code: resume.CodeValueCorrupt, message: "a.outputs.stdout", setup: func(t *testing.T, s store.Store, _, id string) {
		rewrite(t, valueFileOf(t, s, id), func(text string) string { return text + " " })
	}},
	{name: "workspace missing", args: retryB, exit: exitRun, code: resume.CodeWorkspaceMissing, setup: func(t *testing.T, s store.Store, work, id string) {
		manifestSetting("workspace_path", filepath.Join(work, "gone"))(t, s, work, id)
	}},
	{name: "uncertain", exit: exitRun, code: resume.CodeUncertainNodes, message: "--retry b"},
	{name: "flag that does not apply", args: []string{"--retry", "a"}, exit: exitUsage, message: "is not uncertain"},
	{name: "approve a shell node", args: []string{"--retry", "b", "--approve", "d"}, exit: exitUsage, message: "not a human node"},
	{name: "manifest version", args: retryB, exit: exitRun, message: "unsupported resume manifest version 9", setup: manifestSetting("format_version", 9)},
	{name: "manifest encoding", args: retryB, exit: exitRun, message: "UTF-8", setup: func(t *testing.T, s store.Store, work, id string) {
		manifestSetting("worktree_root", filepath.Join(work, "private-root"))(t, s, work, id)
		rewrite(t, filepath.Join(s.Dir, id, "resume.json"), func(document string) string {
			return strings.Replace(document, "private-root", "private-\xff", 1)
		})
	}},
	{name: "manifest field", args: retryB, exit: exitRun, message: "decode resume manifest", setup: manifestSetting("extra", true)},
	{name: "policy mode", args: retryB, exit: exitRun, message: "--policy-mode", setup: manifestSetting("policy_mode", "off")},
	{name: "retention", args: retryB, exit: exitRun, message: "--retain-worktrees", setup: manifestSetting("retain_worktrees", "sometimes")},
	{name: "worktree root", args: retryB, exit: exitRun, message: "--worktree-root", setup: manifestSetting("worktree_root", "relative")},
	{name: "cancel grace", args: retryB, exit: exitRun, message: "--cancel-grace", setup: manifestSetting("cancel_grace_ns", int64(1)<<62)},
	{name: "redact name", args: retryB, exit: exitRun, message: "redact_env", setup: manifestSetting("redact_env", []string{"A=B"})},
	{name: "redact unset", args: retryB, exit: exitUsage, message: "AP_RESUME_UNSET", setup: manifestSetting("redact_env", []string{"AP_RESUME_UNSET"})},
	{name: "event schema", args: retryB, exit: exitRun, message: "schema", setup: func(t *testing.T, s store.Store, _, id string) {
		rewrite(t, filepath.Join(s.Dir, id, "events.jsonl"), func(log string) string {
			return strings.Replace(log, `"event_schema_version":`, `"event_schema_version":9`, 1)
		})
	}},
	{name: "corrupt log", args: retryB, exit: exitRun, message: "corrupt", setup: func(t *testing.T, s store.Store, _, id string) {
		rewrite(t, filepath.Join(s.Dir, id, "events.jsonl"), func(log string) string { return strings.Replace(log, "\n", "\nnot json\n", 1) })
	}},
}

// A refused resume leaves the log byte-identical, a torn final line included,
// and starts nothing (F3.3 FR2).
//
// roadmap: F3.3-AC2
func TestResumeRefusalsLeaveLogByteIdentical(t *testing.T) {
	t.Parallel()
	for _, c := range refusalCases {
		t.Run(c.name, func(t *testing.T) {
			s, work, id := cutRun(t)
			appendTorn(t, filepath.Join(s.Dir, id, "events.jsonl"), `{"schema_ver`)
			if c.setup != nil {
				c.setup(t, s, work, id)
			}
			requireCommandRefused(t, s, id, c)
			if got := counts(t, work); !reflect.DeepEqual(got, map[string]int{"a": 1, "b": 1, "c": 1, "d": 1}) {
				t.Fatalf("executions = %v", got)
			}
		})
	}
}

func requireCommandRefused(t *testing.T, s store.Store, id string, c refusalCase) {
	t.Helper()
	before := logBytes(t, s, id)
	code, document, errout := resumeJSON(t, s, id, c.args...)
	if code != c.exit || document.Error == nil || document.Error.Code != c.code || !strings.Contains(document.Error.Message, c.message) {
		t.Fatalf("code=%d error=%+v stderr=%q", code, document.Error, errout)
	}
	textCode, out, text := resumeCLI(t, s, id, c.args...)
	if textCode != c.exit || out != "" || !strings.Contains(text, string(c.code)) || !strings.Contains(text, c.message) {
		t.Fatalf("code=%d stdout=%q stderr=%q", textCode, out, text)
	}
	if after := logBytes(t, s, id); after != before {
		t.Fatalf("a refusal changed the log:\n%q", after)
	}
}

func TestRunsResumeRefusesAFinishedAndAnUnknownRun(t *testing.T) {
	s, _, id := resumableStored(t, "", exitOK)
	requireCommandRefused(t, s, id, refusalCase{exit: exitRun, code: resume.CodeTerminal})
	requireCommandRefused(t, s, "00000000-0000-4000-8000-000000000000", refusalCase{exit: exitRun, message: "no such run"})
}

func TestRunsResumeRefusesARunStoredWithoutResumable(t *testing.T) {
	testenv.RequireDarwinOrLinux(t, "the graph uses /usr/bin/printf")
	dir := t.TempDir()
	if code, _, errout := cli(t, "run", sentinelGraph(t), "--store-dir", dir, "--input", "job=x"); code != exitOK {
		t.Fatalf("code=%d %s", code, errout)
	}
	s := store.Store{Dir: dir}
	id, _ := onlyRun(t, dir)
	cutLog(t, s, id, events.NodeStarted, "say")
	requireCommandRefused(t, s, id, refusalCase{exit: exitRun, code: resume.CodeValuesMissing, message: "--resumable", args: []string{"--retry", "say"}})
}

func TestCorruptValueFileIsNeverRecomputed(t *testing.T) {
	s, work, id := cutRun(t)
	path := valueFileOf(t, s, id)
	rewrite(t, path, func(string) string { return "{}" })
	for range 2 {
		requireCommandRefused(t, s, id, refusalCase{args: retryB, exit: exitRun, code: resume.CodeValueCorrupt})
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "{}" || counts(t, work)["a"] != 1 {
		t.Fatalf("value file %q %v", data, err)
	}
}

// Exit codes of a resumed run are those of `run` for the same graph.
func TestRunsResumeExitCodesMatchRun(t *testing.T) {
	t.Parallel()
	testenv.RequireDarwinOrLinux(t, "the graphs use /bin/sh")
	for name, c := range map[string]struct {
		script string
		flags  []string
		want   int
	}{
		"succeeded": {script: "true", want: exitOK},
		"failed":    {script: "exit 3", want: exitRun},
		"timed out": {script: "exec sleep 60", flags: []string{"--run-timeout", "300ms"}, want: exitRunTimeout},
	} {
		t.Run(name, func(t *testing.T) {
			path := graphFile(t, "schema_version: 0\nid: codes\ninputs: {}\nnodes:\n  w:\n    type: shell\n    config: {command: /bin/sh, args: [-c, "+strconv.Quote(c.script)+"]}\nedges: []\noutputs: {}\n")
			dir := t.TempDir()
			ran, _, errout := cli(t, append([]string{"run", path, "--store-dir", dir, "--resumable"}, c.flags...)...)
			id, _ := onlyRun(t, dir)
			s := store.Store{Dir: dir}
			cutLog(t, s, id, events.NodeStarted, "w")
			resumed, _, text := resumeCLI(t, s, id, "--retry", "w")
			if ran != c.want || resumed != c.want {
				t.Fatalf("run=%d %s resume=%d %s", ran, errout, resumed, text)
			}
		})
	}
}
