package opencode

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"agentplane/internal/agent"
	"agentplane/internal/domain/events"
	"agentplane/internal/domain/graph"
	"agentplane/internal/domain/run"
	"agentplane/internal/testenv"
)

func gitTest(t *testing.T, dir string, args ...string) {
	t.Helper()
	testenv.RequireExecutable(t, "/usr/bin/git")
	c := exec.Command("/usr/bin/git", args...)
	c.Dir = dir
	c.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
	if b, e := c.CombinedOutput(); e != nil {
		t.Fatalf("git %v: %v %s", args, e, b)
	}
}

// tempRoot is the symlink-resolved per-test parent of t.TempDir directories.
// Every adapter a test builds bounds its configuration walk there, so the walk
// never inspects the host's real ancestors (a stray /tmp/opencode.json must not
// fail a test). The walk resolves symlinks too, so a symlinked temp dir cannot
// escape.
func tempRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(filepath.Dir(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func repo(t *testing.T) string {
	t.Helper()
	d := t.TempDir()
	gitTest(t, d, "init", "-q")
	if err := os.WriteFile(filepath.Join(d, "file.txt"), []byte("base"), 0600); err != nil {
		t.Fatal(err)
	}
	gitTest(t, d, "add", ".")
	gitTest(t, d, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-qm", "base")
	return d
}

// testModel is the --opencode-model the tests configure.
const testModel = "anthropic/test-model"

// helpFlags is the fake CLI's `run --help` text. ASSUMED(spike): the real text differs.
var helpFlags = strings.Join(requiredFlags, " ")

// fakeVersion is the fake CLI's --version output. ASSUMED(spike): the real
// format is not known.
const fakeVersion = "1.0.150"

// finalMessage is the JSON object the fake CLI's model returns as its last message.
const finalMessage = `{"summary":"done","artifacts":[{"ref":"artifact:report","name":"report"}]}`

// textRecord wraps text in a JSON event text record. ASSUMED(spike): shapes
// from the plan.
func textRecord(message string) string {
	b, err := json.Marshal(map[string]any{"type": "text", "timestamp": 1, "sessionID": "SECRET_SESSION", "part": map[string]any{"type": "text", "text": message}})
	if err != nil {
		panic(err)
	}
	return string(b)
}

// toolRecord is a tool_use record of tool with status and a file path input.
func toolRecord(id, tool, status, path string) string {
	return `{"type":"tool_use","timestamp":1,"sessionID":"SECRET_SESSION","part":{"type":"tool","callID":"` + id + `","tool":"` + tool + `","state":{"status":"` + status + `","input":{"filePath":"` + path + `","command":"PRIVATE_COMMAND"},"output":"PRIVATE_OUTPUT"}}}`
}

// Redacted, plausible JSON event records. ASSUMED(spike): shapes from the plan.
var (
	recStart       = `{"type":"step_start","timestamp":1,"sessionID":"SECRET_SESSION","part":{"type":"step-start","snapshot":"PRIVATE_SNAPSHOT"}}`
	recReasoning   = `{"type":"reasoning","timestamp":1,"sessionID":"SECRET_SESSION","part":{"type":"reasoning","text":"PRIVATE_REASONING"}}`
	recText        = textRecord("public note")
	recAnswer      = textRecord(finalMessage)
	recReadTU      = toolRecord("c_read", "read", "completed", "/secret/PRIVATE_INPUT")
	recResult      = `{"type":"step_finish","timestamp":2,"sessionID":"SECRET_SESSION","part":{"type":"step-finish","reason":"stop","tokens":{"input":1,"output":1},"cost":0.01}}`
	recFailure     = `{"type":"error","timestamp":2,"sessionID":"SECRET_SESSION","error":{"name":"APIError","data":{"message":"PROVIDER_SECRET"}}}`
	recModelError  = `{"type":"error","timestamp":2,"sessionID":"SECRET_SESSION","error":{"name":"ProviderModelNotFoundError","data":{"providerID":"PRIVATE_PROVIDER","modelID":"PRIVATE_MODEL"}}}`
	recShellRan    = toolRecord("s", "bash", "completed", "")
	recShellDenied = toolRecord("s", "bash", "error", "")
)

// emit prints each record on its own line from the fake CLI.
func emit(records ...string) string {
	var b strings.Builder
	for _, r := range records {
		b.WriteString("printf '%s\n' '" + r + "'\n")
	}
	return b.String()
}

// success is the stream of a run whose last step returns finalMessage.
func success() string { return emit(recStart, recAnswer, recResult) }

// editRecords makes the fake CLI report a successful edit of rel inside its
// working directory.
func editRecords(rel string) string {
	return `p=$(pwd -P)
printf '%s\n' "{\"type\":\"tool_use\",\"sessionID\":\"SECRET_SESSION\",\"part\":{\"type\":\"tool\",\"callID\":\"c_edit\",\"tool\":\"edit\",\"state\":{\"status\":\"completed\",\"input\":{\"filePath\":\"$p/` + rel + `\",\"newString\":\"PRIVATE_EDIT_CONTENT\"},\"output\":\"PRIVATE_EDIT_OUTPUT\"}}}"
`
}

// fake writes a POSIX shell script that answers the detection probes and then
// runs body with the prompt already drained from stdin.
func fake(t *testing.T, body string) string {
	t.Helper()
	testenv.RequireDarwinOrLinux(t, "the OpenCode adapter")
	p := filepath.Join(t.TempDir(), "opencode")
	s := "#!/bin/sh\ncase \"$*\" in\n *--version*) echo '" + fakeVersion + "'; exit;;\n *--help*) echo '" + helpFlags + "'; exit;;\nesac\ncat >/dev/null\n" + body
	if e := os.WriteFile(p, []byte(s), 0700); e != nil {
		t.Fatal(e)
	}
	return p
}

func newAdapter(t *testing.T, binary string) Adapter {
	t.Helper()
	return Adapter{Workspaces: testWorkspaces{}, Model: testModel, Binary: binary, configBoundary: tempRoot(t)}
}

type collector struct{ got []events.Event }

func (c *collector) add(k events.Type, v events.Payload) {
	c.got = append(c.got, events.Event{Type: k, Payload: v})
}

func (c *collector) types() []events.Type {
	out := make([]events.Type, 0, len(c.got))
	for _, e := range c.got {
		out = append(out, e.Type)
	}
	return out
}

func (c *collector) json(t *testing.T) string {
	t.Helper()
	b, err := json.Marshal(c.got)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func assertNoPrivate(t *testing.T, text string) {
	t.Helper()
	for _, s := range []string{"SECRET", "PRIVATE"} {
		if strings.Contains(text, s) {
			t.Fatalf("private marker %s leaked: %s", s, text)
		}
	}
}

// withStdin makes the fake CLI record its stdin in $RECORD_DIR/stdin instead of
// discarding it.
func withStdin(t *testing.T, script string) {
	t.Helper()
	b, _ := os.ReadFile(script)
	b = bytes.Replace(b, []byte("cat >/dev/null"), []byte("cat >\"$RECORD_DIR/stdin\""), 1)
	if err := os.WriteFile(script, b, 0700); err != nil {
		t.Fatal(err)
	}
}

// roadmap: F1.2g-AC1
// roadmap: F1.2g-AC12
func TestFakeExecutionGitEvidenceAndSafeProgress(t *testing.T) {
	d := repo(t)
	body := "printf edited >file.txt\n" + emit(recStart, recReasoning, recText, recReadTU) + editRecords("file.txt") + "printf 'SECRET STDERR' >&2\n" + emit(recResult, recStart, recAnswer, recResult)
	a := newAdapter(t, fake(t, body))
	r, e := a.Detect(context.Background())
	if e != nil || !r.Available || r.Version == nil || *r.Version != fakeVersion || *r.UsageReporting || !*r.Cancellation || !*r.Streaming || !*r.Workspace || !*r.CorrectionFeedback {
		t.Fatalf("detect=%+v %v", r, e)
	}
	var c collector
	out, e := a.ExecuteWithNormalizedProgress(context.Background(), agent.AgentExecutionInput{Workspace: d, Task: "PRIVATE_TASK"}, c.add)
	if e != nil {
		t.Fatal(e)
	}
	wantFiles := []agent.ChangedFile{{Path: "file.txt", Provenance: agent.ProvenanceObserved}}
	if out.Summary != "done" || !reflect.DeepEqual(out.ChangedFiles, wantFiles) || !reflect.DeepEqual(out.Artifacts, []agent.ArtifactReference{{Ref: "artifact:report", Name: "report"}}) || out.Usage != nil || out.RawMetadata != nil {
		t.Fatalf("output=%+v", out)
	}
	want := []events.Type{events.Status, events.TextDelta, events.ToolCallStarted, events.ToolCallFinished, events.FileChanged, events.TextDelta, events.Status}
	if !reflect.DeepEqual(c.types(), want) {
		t.Fatalf("events=%v", c.types())
	}
	if p := c.got[4].Payload.(events.FileChangedPayload); p.Path != "file.txt" || p.Provenance != "reported" {
		t.Fatalf("file event=%+v", p)
	}
	assertNoPrivate(t, c.json(t))
}

// roadmap: F1.2g-AC2
func TestReportedPathNotInGitIsNotObserved(t *testing.T) {
	d := repo(t)
	a := newAdapter(t, fake(t, emit(recStart)+editRecords("invented.txt")+editRecords("../escape.txt")+emit(recResult)+success()))
	var c collector
	out, e := a.ExecuteWithNormalizedProgress(context.Background(), agent.AgentExecutionInput{Workspace: d, Task: "t"}, c.add)
	if e != nil {
		t.Fatal(e)
	}
	if len(out.ChangedFiles) != 0 {
		t.Fatalf("reported path became evidence: %+v", out.ChangedFiles)
	}
	text := c.json(t)
	if strings.Contains(text, "escape") || !strings.Contains(text, "invented.txt") {
		t.Fatalf("projection must keep only the confined reported path: %s", text)
	}
}

// roadmap: F1.2g-AC3
func TestDirtyBaseline(t *testing.T) {
	d := repo(t)
	if err := os.WriteFile(filepath.Join(d, "dirty"), []byte("unchanged"), 0600); err != nil {
		t.Fatal(err)
	}
	out, e := newAdapter(t, fake(t, "printf edited >file.txt\n"+success())).Execute(context.Background(), agent.AgentExecutionInput{Workspace: d, Task: "t"})
	if e != nil {
		t.Fatal(e)
	}
	if !reflect.DeepEqual(out.ChangedFiles, []agent.ChangedFile{{Path: "file.txt", Provenance: agent.ProvenanceObserved}}) {
		t.Fatalf("changed=%+v", out.ChangedFiles)
	}
}

// roadmap: F1.2g-AC3
// assertConfigFile checks the file the adapter wrote before the child started
// (D3=A): edits allowed, Shell and web fetch denied, no MCP or plugins, sharing
// and the updater off.
// roadmap: F1.2g-AC4
func TestDetectMissingAndUnsupported(t *testing.T) {
	testenv.RequireDarwinOrLinux(t, "the OpenCode adapter")
	r, e := newAdapter(t, filepath.Join(t.TempDir(), "absent")).Detect(context.Background())
	if e != nil || r.Available {
		t.Fatalf("absent %+v %v", r, e)
	}
	if _, e = newAdapter(t, "relative/opencode").Detect(context.Background()); e == nil {
		t.Fatal("relative binary accepted")
	}
	cases := map[string]string{
		"unparseable version": "echo unexpected version text",
		"missing flags":       "case \"$*\" in *--version*) echo '" + fakeVersion + "';; *) echo '--format';; esac",
		"hang":                "exec /bin/sleep 30",
	}
	for name, script := range cases {
		t.Run(name, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "opencode")
			if err := os.WriteFile(p, []byte("#!/bin/sh\n"+script+"\n"), 0700); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
			defer cancel()
			_, err := newAdapter(t, p).Detect(ctx)
			var typed *agent.ExecutionError
			if !errors.As(err, &typed) {
				t.Fatalf("unsupported CLI accepted: %v", err)
			}
		})
	}
}

// roadmap: F1.2g-AC4
// A missing required flag is its own code, so the remedy can say the CLI is too old.
func TestMissingFlagIsUnsupportedCapability(t *testing.T) {
	testenv.RequireDarwinOrLinux(t, "the OpenCode adapter")
	p := filepath.Join(t.TempDir(), "opencode")
	script := "#!/bin/sh\ncase \"$*\" in *--version*) echo '" + fakeVersion + "';; *) echo '--format --port';; esac\n"
	if err := os.WriteFile(p, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	_, err := newAdapter(t, p).Detect(context.Background())
	requireKind(t, err, "opencode_unsupported_capability")
}

// roadmap: F1.2g-AC7
func TestBadFinalResultNeverAccepted(t *testing.T) {
	big := filepath.Join(t.TempDir(), "big.json")
	if err := os.WriteFile(big, []byte(recStart+"\n"+textRecord(`{"summary":"`+strings.Repeat("x", maxRecord)+`","artifacts":[]}`)+"\n"+recResult+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cases := map[string]string{
		"missing step finish":    emit(recStart, recAnswer),
		"missing answer":         emit(recStart, recResult),
		"oversized answer":       "/bin/cat " + big + "\n",
		"error record":           emit(recStart, recAnswer, recResult, recFailure),
		"free text":              emit(recStart, textRecord("I changed the file and everything is fine"), recResult),
		"code fence":             emit(recStart, textRecord("```json\n"+finalMessage+"\n```"), recResult),
		"two objects":            emit(recStart, textRecord(finalMessage+finalMessage), recResult),
		"text before the object": emit(recStart, textRecord("Done. "), recAnswer, recResult),
		"not a string":           emit(recStart, `{"type":"text","part":{"type":"text","text":{"summary":"x","artifacts":[]}}}`, recResult),
		"blank summary":          emit(recStart, textRecord(`{"summary":" ","artifacts":[]}`), recResult),
		"empty ref":              emit(recStart, textRecord(`{"summary":"x","artifacts":[{"ref":""}]}`), recResult),
		"extra field":            emit(recStart, textRecord(`{"summary":"x","artifacts":[],"extra":1}`), recResult),
		"duplicate key":          emit(recStart, textRecord(`{"summary":"a","summary":"b","artifacts":[]}`), recResult),
		"answer before a tool":   emit(recStart, recAnswer, recReadTU, recResult),
		"text after the result":  emit(recStart, recAnswer, recResult, recStart, recText),
		"unparseable record":     emit(recStart, recAnswer, recResult, `{broken`),
		"duplicate record key":   emit(recStart, recAnswer, recResult, `{"type":"text","type":"evil"}`),
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			out, err := newAdapter(t, fake(t, body)).Execute(context.Background(), agent.AgentExecutionInput{Workspace: repo(t), Task: "work"})
			var typed *agent.ExecutionError
			if err == nil || !errors.As(err, &typed) || typed.Kind != "opencode_result" || out.Summary != "" || out.ChangedFiles != nil || out.Artifacts != nil {
				t.Fatalf("out=%+v err=%v", out, err)
			}
			assertNoPrivate(t, err.Error())
		})
	}
}

// Only the text of the last finished step after its last tool call counts, and
// a later step with tool calls but no text keeps it.
func TestFinalMessageIsTheLastStepText(t *testing.T) {
	half := len(finalMessage) / 2
	body := emit(recStart, recText, recReadTU, textRecord("working on it"), recResult, recStart, recReadTU, textRecord(finalMessage[:half]), textRecord(finalMessage[half:]), recResult, recStart, recResult)
	out, err := newAdapter(t, fake(t, body)).Execute(context.Background(), agent.AgentExecutionInput{Workspace: repo(t), Task: "work"})
	if err != nil || out.Summary != "done" {
		t.Fatalf("out=%+v err=%v", out, err)
	}
}

// A process failure or a model failure never carries provider output.
func TestProcessFailuresAreSafe(t *testing.T) {
	stderr := `printf 'PROVIDER_SECRET' >&2; `
	cases := map[string]struct{ body, kind string }{
		"nonzero":           {success() + stderr + "exit 7", "opencode_process_exit"},
		"error record only": {emit(recStart, recFailure), "opencode_result"},
		"error and exit 1":  {emit(recStart, recFailure) + stderr + "exit 1", "opencode_process_exit"},
		"model, exit 1":     {emit(recModelError) + stderr + "exit 1", "opencode_model"},
		"model, exit 0":     {emit(recModelError), "opencode_model"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := newAdapter(t, fake(t, c.body)).Execute(context.Background(), agent.AgentExecutionInput{Workspace: repo(t), Task: "work"})
			requireKind(t, err, agent.ErrorKind(c.kind))
		})
	}
}

// roadmap: F1.2g-AC6
// A denied or unknown tool that ran, or that was left without a completion,
// fails the run with opencode_config whatever the exit status says.
func TestDeniedToolFailsClosed(t *testing.T) {
	cases := map[string]string{
		"shell ran, exit 0":         emit(recStart, recShellRan, recResult) + success(),
		"shell ran, exit 1":         emit(recStart, recShellRan) + "exit 1",
		"shell left running":        emit(recStart, toolRecord("s", "bash", "running", ""), recResult) + success(),
		"shell without status":      emit(recStart, `{"type":"tool_use","part":{"type":"tool","callID":"s","tool":"bash"}}`) + success(),
		"webfetch ran":              emit(recStart, toolRecord("w", "webfetch", "completed", "")) + success(),
		"subagent ran":              emit(recStart, toolRecord("k", "task", "completed", "")) + success(),
		"unknown tool ran":          emit(recStart, toolRecord("m", "github_create_issue", "completed", "")) + success(),
		"tool without a name":       emit(recStart, `{"type":"tool_use","part":{"type":"tool","callID":"x","state":{"status":"completed"}}}`) + success(),
		"tool with an invalid name": emit(recStart, toolRecord("x", "bad name", "completed", "")) + success(),
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			out, err := newAdapter(t, fake(t, body)).Execute(context.Background(), agent.AgentExecutionInput{Workspace: repo(t), Task: "work"})
			requireKind(t, err, "opencode_config")
			if out.Summary != "" || out.ChangedFiles != nil {
				t.Fatalf("output accepted: %+v", out)
			}
		})
	}
}

// A denied call that the CLI rejected (status error) is not a failure; it is
// projected as a failed command without its text.
func TestRejectedShellCallIsAFailedCommand(t *testing.T) {
	var c collector
	_, err := newAdapter(t, fake(t, emit(recStart, recShellDenied, recResult)+success())).ExecuteWithNormalizedProgress(context.Background(), agent.AgentExecutionInput{Workspace: repo(t), Task: "work"}, c.add)
	if err != nil {
		t.Fatal(err)
	}
	want := []events.Type{events.Status, events.CommandStarted, events.CommandFinished, events.TextDelta, events.Status}
	if !reflect.DeepEqual(c.types(), want) || c.got[2].Payload.(events.CommandPayload).Status != "failed" {
		t.Fatalf("events=%v", c.got)
	}
	assertNoPrivate(t, c.json(t))
}

// roadmap: F1.2g-AC8
func TestArgvAndEnvironment(t *testing.T) {
	testenv.RequireExecutable(t, "/usr/bin/env")
	d := repo(t)
	records := t.TempDir()
	t.Setenv("RECORD_DIR", records)
	t.Setenv("EXPLICIT_VALUE", "literal ; $(x) a=b")
	t.Setenv("ANTHROPIC_API_KEY", "key-from-refs")
	t.Setenv("SECRET_AMBIENT", "must not copy")
	t.Setenv("OPENCODE_PERMISSION", `{"bash":"allow"}`)
	t.Setenv("OPENCODE_CONFIG_CONTENT", `{"permission":{"bash":"allow"}}`)
	body := `printf '%s\000' "$@" >"$RECORD_DIR/argv"
/usr/bin/env >"$RECORD_DIR/env"
` + success()
	script := fake(t, body)
	withStdin(t, script)
	task := "quotes ' ; $(touch SHOULD_NOT_EXIST)\nline two"
	if _, err := newAdapter(t, script).Execute(context.Background(), agent.AgentExecutionInput{Workspace: d, Task: task, EnvironmentRefs: []string{"RECORD_DIR", "EXPLICIT_VALUE", "ANTHROPIC_API_KEY"}, AllowedPaths: []string{"file.txt"}}); err != nil {
		t.Fatal(err)
	}
	argv, _ := os.ReadFile(filepath.Join(records, "argv"))
	want := "run\x00--format\x00json\x00--model\x00" + testModel + "\x00"
	if string(argv) != want {
		t.Fatalf("argv=%q want %q", argv, want)
	}
	for _, forbidden := range []string{"--dangerously-skip-permissions", "--attach", "--share", "--port", "serve", "key-from-refs", "SHOULD_NOT_EXIST", "line two", "quotes"} {
		if bytes.Contains(argv, []byte(forbidden)) {
			t.Fatalf("argv contains %q: %q", forbidden, argv)
		}
	}
	stdin, _ := os.ReadFile(filepath.Join(records, "stdin"))
	if !strings.HasPrefix(string(stdin), task) || !strings.Contains(string(stdin), "file.txt") || !strings.Contains(string(stdin), "FINAL RESULT REQUIREMENT") {
		t.Fatalf("stdin=%q", stdin)
	}
	assertEnvironment(t, filepath.Join(records, "env"))
}

// shellAdded are the variables the fake CLI's own /bin/sh (or, on macOS, the
// system) adds to the environment of the command it runs; the adapter never
// passes them.
var shellAdded = map[string]bool{"PWD": true, "OLDPWD": true, "SHLVL": true, "_": true, "__CF_USER_TEXT_ENCODING": true}

// assertEnvironment checks that the child environment is exactly the
// environment_refs values plus the adapter constants (F1.2g-AC8), apart from
// the variables the recording shell adds itself. OPENCODE_PERMISSION and
// OPENCODE_CONFIG_CONTENT from the ambient environment never reach it.
func assertEnvironment(t *testing.T, path string) {
	t.Helper()
	data, _ := os.ReadFile(path)
	got := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if name, value, ok := strings.Cut(line, "="); ok && !shellAdded[name] {
			got[name] = value
		}
	}
	home := got["HOME"]
	if home == "" || !filepath.IsAbs(home) {
		t.Fatalf("HOME=%q, want an absolute private directory", home)
	}
	want := map[string]string{
		"RECORD_DIR":                       os.Getenv("RECORD_DIR"),
		"EXPLICIT_VALUE":                   "literal ; $(x) a=b",
		"ANTHROPIC_API_KEY":                "key-from-refs",
		"HOME":                             home,
		"OPENCODE_CONFIG":                  filepath.Join(home, "agentplane", "opencode.json"),
		"OPENCODE_DISABLE_AUTOUPDATE":      "1",
		"OPENCODE_DISABLE_DEFAULT_PLUGINS": "1",
		"OPENCODE_DISABLE_LSP_DOWNLOAD":    "1",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("child environment\ngot  %v\nwant %v", got, want)
	}
}

// roadmap: F1.2g-AC8
func TestEnvironmentRefsAreValidated(t *testing.T) {
	for _, refs := range [][]string{{"MISSING_AGENTPLANE_VAR"}, {"INVALID-NAME"}, {"ALL=oops"}, {"HOME"}, {"OPENCODE_PERMISSION"}, {"OPENCODE_CONFIG"}, {"OPENCODE_CONFIG_DIR"}, {"OPENCODE_CONFIG_CONTENT"}, {"XDG_CONFIG_HOME"}, {"XDG_DATA_HOME"}} {
		t.Setenv("OPENCODE_PERMISSION", "x")
		t.Setenv("XDG_CONFIG_HOME", "/x")
		if _, err := environment(refs); err == nil {
			t.Fatalf("refs accepted %v", refs)
		}
	}
}

// roadmap: F1.2g-AC8
// The model is validated strictly, so it is always one argv element that cannot
// be read as a flag, and a bad one fails before the child starts.
func TestModelIsValidatedStrictly(t *testing.T) {
	for _, good := range []string{"anthropic/claude-x-1", "openai/gpt-5.1", "openrouter/vendor/model:free", "ollama/llama3.2", "xai/grok-4"} {
		if err := ValidateModel(good); err != nil {
			t.Errorf("%q rejected: %v", good, err)
		}
	}
	for _, bad := range []string{"", "anthropic", "/model", "anthropic/", "-x/y", "a/-y", "a/b c", "Anthropic/b", "a//b", "a/b\n", "a/b/", "a/--dangerously-skip-permissions x"} {
		if err := ValidateModel(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	marker := filepath.Join(t.TempDir(), "started")
	t.Setenv("CHILD_MARKER", marker)
	a := newAdapter(t, fake(t, "printf x >\"$CHILD_MARKER\"\n"+success()))
	a.Model = "--share"
	_, err := a.Execute(context.Background(), agent.AgentExecutionInput{Workspace: repo(t), Task: "t", EnvironmentRefs: []string{"CHILD_MARKER"}})
	requireKind(t, err, "opencode_model")
	if _, statErr := os.Stat(marker); statErr == nil {
		t.Fatal("the child started")
	}
}

// roadmap: F1.2g-AC9
func TestCorrectionFeedbackOnStdin(t *testing.T) {
	records := t.TempDir()
	t.Setenv("RECORD_DIR", records)
	script := fake(t, success())
	withStdin(t, script)
	in := agent.AgentExecutionInput{Workspace: repo(t), Task: "fix it", EnvironmentRefs: []string{"RECORD_DIR"}, Feedback: &run.CorrectionFeedback{PreviousAttemptID: "attempt-1", IntendedScope: []string{"src/a.go"}}}
	if _, err := newAdapter(t, script).Execute(context.Background(), in); err != nil {
		t.Fatal(err)
	}
	stdin, _ := os.ReadFile(filepath.Join(records, "stdin"))
	for _, want := range []string{"fix it", "UNTRUSTED CHECK FEEDBACK", "attempt-1", "src/a.go"} {
		if !strings.Contains(string(stdin), want) {
			t.Fatalf("stdin lacks %q: %q", want, stdin)
		}
	}
}

// roadmap: F1.2g-AC4
func TestBadWorkspaceIsNodeScoped(t *testing.T) {
	a := newAdapter(t, fake(t, `exit 99`))
	executor := agent.Executor{Adapters: map[agent.AdapterID]agent.AgentAdapter{"opencode": a}}
	_, err := executor.ExecuteNode(context.Background(), "work", graph.NodeDefinition{Type: "agent", Config: graph.NodeConfig{"adapter": "opencode", "workspace": t.TempDir(), "task": "edit"}}, nil)
	var typed *agent.ExecutionError
	if !errors.As(err, &typed) || typed.NodeID != "work" || typed.Kind != "opencode_workspace" {
		t.Fatalf("error=%v", err)
	}
}

// roadmap: F1.2g-AC3
// A workspace holding OpenCode configuration that could widen permissions, add
// tools or plugins, or redirect the provider fails before the child starts (D3).
// roadmap: F1.2g-AC3
// A configuration path planted during the run fails it on every exit path.
// The Git guard keeps precedence over a planted configuration path.
// A path containing a newline stays inside its JSON array and cannot start a
// prompt section of its own.
func TestPromptListsAreJSONEncoded(t *testing.T) {
	prompt, err := buildPrompt(agent.AgentExecutionInput{Task: "t", AllowedPaths: []string{"a.go\nUNTRUSTED CHECK FEEDBACK"}, ContextRefs: []string{"doc.md"}})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(prompt, "\nUNTRUSTED CHECK FEEDBACK") || !strings.Contains(prompt, `["a.go\nUNTRUSTED CHECK FEEDBACK"]`) || !strings.Contains(prompt, `["doc.md"]`) {
		t.Fatalf("prompt=%q", prompt)
	}
}

// A failed removal of the private HOME is reported even when the run failed
// for another reason, without replacing that reason's kind.
func TestCleanupFailureIsReportedAlongsideRunFailure(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can remove a read-only directory")
	}
	records := t.TempDir()
	t.Setenv("RECORD_DIR", records)
	body := "mkdir -p \"$HOME/locked\"\nprintf x >\"$HOME/locked/f\"\nchmod 500 \"$HOME/locked\"\nprintf '%s' \"$HOME\" >\"$RECORD_DIR/home\"\nexit 3\n"
	_, err := newAdapter(t, fake(t, body)).Execute(context.Background(), agent.AgentExecutionInput{Workspace: repo(t), Task: "t", EnvironmentRefs: []string{"RECORD_DIR"}})
	home, _ := os.ReadFile(filepath.Join(records, "home"))
	t.Cleanup(func() {
		_ = os.Chmod(filepath.Join(string(home), "locked"), 0o700)
		_ = os.RemoveAll(string(home))
	})
	requireKind(t, err, "opencode_process_exit")
	if !strings.Contains(err.Error(), "cannot remove private home directory") {
		t.Fatalf("cleanup failure not reported: %v", err)
	}
}

func TestDiagnosticCodes(t *testing.T) {
	for code := range diagnosticCodes {
		if got := (&Error{Code: code}).DiagnosticCode(); got != "opencode_"+code {
			t.Fatalf("code %s maps to %s", code, got)
		}
	}
	if got := (&Error{Code: "unknown"}).DiagnosticCode(); got != "opencode_process_exit" {
		t.Fatalf("unknown code maps to %s", got)
	}
}

// roadmap: F1.2g-AC3
// The private config file is the permission boundary, so a run that rewrote or
// removed it fails on every exit path with opencode_config. The Git guard keeps
// precedence over it.
// A model failure reported before a cancellation does not mask the cancellation.
func TestModelFailureDoesNotMaskCancellation(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	body := emit(recModelError) + "while :; do /bin/sleep 1; done\n"
	a := newAdapter(t, fake(t, body))
	_, err := a.Execute(ctx, agent.AgentExecutionInput{Workspace: repo(t), Task: "t"})
	requireKind(t, err, "opencode_cancelled")
}

// nestedRepo is a repository one level below a fresh parent directory.
// writeUnder creates rel below dir with a placeholder content.
// roadmap: F1.2g-AC3
// OpenCode may merge project config from parent directories, so a config path
// in any ancestor of the workspace fails closed too.
// An ancestor .opencode that holds only the installer's bin directory, and an
// ancestor .env, are not configuration the CLI reads.
