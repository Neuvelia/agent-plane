package cursor

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/testenv"
)

var testRoot = testenv.AbsPath("/ws")

func feed(p *progress, records ...string) {
	for _, r := range records {
		for i := 0; i < len(r); {
			n := min(i+997, len(r))
			_, _ = p.Write([]byte(r[i:n]))
			i = n
		}
		_, _ = p.Write([]byte("\n"))
	}
}

func newCollected() (*progress, *collector) {
	c := &collector{}
	return newProgress(testWorkspaces{}, testRoot, c.add, nil), c
}

// toolRecord is a tool_call record of kind (for example "write") with the given
// subtype and, when result is not empty, a result object.
func toolRecord(subtype, id, kind, path, result string) string {
	body := `"args":{"path":"` + path + `"}`
	if result != "" {
		body += `,"result":` + result
	}
	return `{"type":"tool_call","subtype":"` + subtype + `","call_id":"` + id + `","tool_call":{"` + kind + `ToolCall":{` + body + `}}}`
}

const okResult = `{"success":{"contents":"PRIVATE_OUTPUT"}}`

// roadmap: F1.2d-AC6
func TestPrivateRecordsNeverProjected(t *testing.T) {
	p, c := newCollected()
	feed(p,
		`{broken`,
		`{"type":"assistant","type":"evil"}`,
		`{"Type":"assistant","message":{"content":[{"type":"text","text":"PRIVATE_ALIAS"}]}}`,
		recInit, recUser, recReadTU, recReadTR,
		`{"type":"assistant","message":{"content":[{"type":"thinking","thinking":"PRIVATE_REASONING"}]}}`,
		`{"type":"assistant","message":{"content":"PRIVATE_STRING_CONTENT"}}`,
		`{"type":"stream_event","event":{"delta":{"text":"PRIVATE_DELTA"}}}`,
		`{"type":"tool_call","subtype":"started","call_id":"x","tool_call":{"bad name PRIVATE_NAME ToolCall":{}}}`,
		`{"type":"tool_call","subtype":"started","call_id":"two","tool_call":{"aToolCall":{},"bToolCall":{}}}`,
		`{"type":"tool_call","subtype":"started","call_id":"plain","tool_call":{"function":{"name":"PRIVATE_FUNCTION"}}}`,
		recText, recResult)
	if err := p.finish(); err != nil {
		t.Fatal(err)
	}
	want := []events.Type{events.Status, events.ToolCallStarted, events.ToolCallFinished, events.TextDelta, events.Status}
	if got := c.types(); !equalTypes(got, want) {
		t.Fatalf("events=%v", got)
	}
	assertNoPrivate(t, c.json(t))
}

func equalTypes(a, b []events.Type) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// A started call whose completion never arrives (lost after a reconnect) is not
// a failure: the call simply stays started and the run still succeeds.
func TestStartedCallWithoutCompletionIsNotAFailure(t *testing.T) {
	p, c := newCollected()
	feed(p, recInit, recReadTU, recText, recResult)
	if err := p.finish(); err != nil || p.result == nil {
		t.Fatalf("err=%v result=%+v", err, p.result)
	}
	want := []events.Type{events.Status, events.ToolCallStarted, events.TextDelta, events.Status}
	if got := c.types(); !equalTypes(got, want) {
		t.Fatalf("events=%v", got)
	}
}

func TestCompletionWithoutStartIsIgnored(t *testing.T) {
	p, c := newCollected()
	feed(p, recReadTR, recResult)
	if err := p.finish(); err != nil {
		t.Fatal(err)
	}
	if got := c.types(); !equalTypes(got, []events.Type{events.Status}) {
		t.Fatalf("events=%v", got)
	}
}

func TestFailedToolCompletionIsReportedAsFailed(t *testing.T) {
	p, c := newCollected()
	feed(p, toolRecord("started", "g", "grep", "x", ""), toolRecord("completed", "g", "grep", "x", `{"error":{"message":"PRIVATE_ERROR"}}`), recResult)
	if err := p.finish(); err != nil {
		t.Fatal(err)
	}
	done := c.got[1].Payload.(events.ToolCallPayload)
	if done.CallID != "g" || done.Name != "grep" || done.Status != "failed" {
		t.Fatalf("payload=%+v", done)
	}
	assertNoPrivate(t, c.json(t))
}

// roadmap: F1.2d-AC7
func TestOversizedOptionalRecordIsSkipped(t *testing.T) {
	p, c := newCollected()
	huge := `{"type":"tool_call","subtype":"completed","call_id":"c_read","tool_call":{"readToolCall":{"result":{"success":{"content":"` + strings.Repeat("x", maxRecord+50) + `"}}}}}`
	feed(p, recInit, recReadTU, huge, recText, recResult)
	if err := p.finish(); err != nil {
		t.Fatal(err)
	}
	if p.result == nil || p.result.Summary != "done" || len(p.pending) != 0 {
		t.Fatalf("result=%+v pending=%d", p.result, len(p.pending))
	}
	// The skipped completion leaves the call started; later records still project.
	want := []events.Type{events.Status, events.ToolCallStarted, events.TextDelta, events.Status}
	if got := c.types(); !equalTypes(got, want) {
		t.Fatalf("events=%v", got)
	}
}

func TestOversizedRecordAfterResultIsRejected(t *testing.T) {
	p, _ := newCollected()
	feed(p, recResult, strings.Repeat("x", maxRecord+1))
	if err := p.finish(); err == nil {
		t.Fatal("ambiguous oversized record after result accepted")
	}
}

func TestUnparseableRecordAfterResultIsRejected(t *testing.T) {
	for name, record := range map[string]string{
		"broken json":   `{broken`,
		"duplicate key": `{"type":"assistant","type":"evil"}`,
		"not an object": `[1,2]`,
	} {
		t.Run(name, func(t *testing.T) {
			p, _ := newCollected()
			feed(p, recResult, record)
			err := p.finish()
			var typed *agent.ExecutionError
			if err == nil || !asExecution(err, &typed) || typed.Kind != "cursor_result" {
				t.Fatalf("ambiguous record after result accepted: %v", err)
			}
		})
	}
}

func TestBlankLineAfterResultIsHarmless(t *testing.T) {
	p, _ := newCollected()
	feed(p, recResult, "", "  ")
	if err := p.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestOversizedResultFailsClosed(t *testing.T) {
	p, _ := newCollected()
	feed(p, resultRecord(`{"summary":"`+strings.Repeat("x", maxRecord)+`","artifacts":[]}`))
	err := p.finish()
	var typed *agent.ExecutionError
	if err == nil || !asExecution(err, &typed) || typed.Kind != "cursor_result" || p.result != nil {
		t.Fatalf("err=%v result=%+v", err, p.result)
	}
}

func asExecution(err error, target **agent.ExecutionError) bool {
	typed, ok := err.(*agent.ExecutionError) //nolint:errorlint // fail returns this exact type
	*target = typed
	return ok
}

func TestUnterminatedFinalResultIsRead(t *testing.T) {
	p, _ := newCollected()
	_, _ = p.Write([]byte(recResult))
	if err := p.finish(); err != nil || p.result == nil {
		t.Fatalf("err=%v result=%+v", err, p.result)
	}
}

func TestFailureResultCancelsAndNeverLeaksMessage(t *testing.T) {
	cancelled := false
	p := newProgress(testWorkspaces{}, testRoot, nil, func() { cancelled = true })
	feed(p, recFailure)
	err := p.finish()
	if err == nil || !cancelled {
		t.Fatalf("err=%v cancelled=%v", err, cancelled)
	}
	assertNoPrivate(t, err.Error())
}

func TestFileChangedOnlyForConfirmedSuccessfulPaths(t *testing.T) {
	p, c := newCollected()
	call := func(id, kind, path, result string) []string {
		return []string{toolRecord("started", id, kind, path, ""), toolRecord("completed", id, kind, path, result)}
	}
	var records []string
	for _, r := range [][]string{
		call("a", "write", testRoot+"/a.go", okResult),
		call("b", "write", "b.go", okResult),
		call("c", "write", testRoot+"/c.go", `{"error":{}}`),
		call("d", "write", testenv.AbsPath("/etc/passwd"), okResult),
		call("e", "write", testRoot+"/.git/config", okResult),
		call("f", "edit", testRoot+"/n.go", okResult),
		call("g", "write", testRoot+"/rejected.go", `{"rejected":{}}`),
	} {
		records = append(records, r...)
	}
	feed(p, records...)
	var paths []string
	for _, e := range c.got {
		if v, ok := e.Payload.(events.FileChangedPayload); ok {
			paths = append(paths, v.Path)
		}
	}
	if strings.Join(paths, ",") != "a.go,b.go,n.go" {
		t.Fatalf("paths=%v", paths)
	}
}

// The path may appear only on the completed record.
func TestPathFromCompletionIsUsedWhenStartLacksIt(t *testing.T) {
	p, c := newCollected()
	feed(p,
		`{"type":"tool_call","subtype":"started","call_id":"w","tool_call":{"writeToolCall":{"args":{}}}}`,
		toolRecord("completed", "w", "write", testRoot+"/late.go", okResult))
	if len(c.got) != 1 || c.got[0].Payload.(events.FileChangedPayload).Path != "late.go" {
		t.Fatalf("events=%v", c.types())
	}
}

// roadmap: F1.2d-AC6
// A denied tool that completed without failing means the permission file was
// not honoured: the run fails with cursor_permissions and cancels the child.
func TestExecutedDeniedToolIsAPermissionsFailure(t *testing.T) {
	for name, records := range map[string][]string{
		"shell success":       {toolRecord("started", "s", "shell", "x", ""), toolRecord("completed", "s", "shell", "x", okResult)},
		"shell no result":     {toolRecord("started", "s", "shell", "x", ""), toolRecord("completed", "s", "shell", "x", "")},
		"shell error":         {toolRecord("started", "s", "shell", "x", ""), toolRecord("completed", "s", "shell", "x", `{"error":{"message":"PRIVATE"}}`)},
		"shell failure":       {toolRecord("started", "s", "shell", "x", ""), toolRecord("completed", "s", "shell", "x", `{"failure":{"exitCode":1}}`)},
		"mcp error":           {toolRecord("completed", "m", "mcp", "x", `{"error":{}}`)},
		"mcp failure":         {toolRecord("completed", "m", "mcp", "x", `{"failure":{}}`)},
		"shell unknown shape": {toolRecord("completed", "s", "shell", "x", `{"other":{}}`)},
		"mcp success":         {toolRecord("completed", "m", "mcp", "x", okResult)},
		"mcp completed alone": {toolRecord("completed", "m", "mcp", "x", `{"success":{}}`)},
	} {
		t.Run(name, func(t *testing.T) {
			cancelled := false
			p := newProgress(testWorkspaces{}, testRoot, nil, func() { cancelled = true })
			feed(p, append(records, recResult)...)
			err := p.finish()
			var typed *agent.ExecutionError
			if err == nil || !asExecution(err, &typed) || typed.Kind != "cursor_permissions" || !cancelled {
				t.Fatalf("err=%v cancelled=%v", err, cancelled)
			}
			assertNoPrivate(t, err.Error())
		})
	}
}

// A denied tool that was rejected is the permission file working: shell is
// projected as a failed command, not as a failure of the run.
func TestRejectedDeniedToolIsNotAFailure(t *testing.T) {
	p, c := newCollected()
	feed(p, toolRecord("started", "s", "shell", "PRIVATE_COMMAND", ""), toolRecord("completed", "s", "shell", "PRIVATE_COMMAND", `{"rejected":{"reason":"PRIVATE"}}`),
		toolRecord("started", "m", "mcp", "x", ""), toolRecord("completed", "m", "mcp", "x", `{"rejected":{}}`), recResult)
	if err := p.finish(); err != nil {
		t.Fatal(err)
	}
	want := []events.Type{events.CommandStarted, events.CommandFinished, events.ToolCallStarted, events.ToolCallFinished, events.Status}
	if got := c.types(); !equalTypes(got, want) {
		t.Fatalf("events=%v", got)
	}
	cmd := c.got[1].Payload.(events.CommandPayload)
	if cmd.CommandID != "s" || cmd.Status != "failed" || cmd.ExitCode != nil {
		t.Fatalf("command=%+v", cmd)
	}
	assertNoPrivate(t, c.json(t))
}

func TestToolTableIsBounded(t *testing.T) {
	p, _ := newCollected()
	for i := range maxTrackedTools + 10 {
		id := strings.Repeat("i", 3) + string(rune('A'+i%26)) + strings.Repeat("z", i/26)
		feed(p, toolRecord("started", id, "read", "x", ""))
	}
	if len(p.tools) > maxTrackedTools {
		t.Fatalf("tools=%d", len(p.tools))
	}
}

func TestExecuteWithoutObserverStillValidatesResult(t *testing.T) {
	out, err := Adapter{configBoundary: tempRoot(t), Workspaces: testWorkspaces{}, Binary: fake(t, emit(recInit, recText, recResult))}.Execute(context.Background(), agent.AgentExecutionInput{Workspace: repo(t), Task: "t"})
	if err != nil || out.Summary != "done" {
		t.Fatalf("out=%+v err=%v", out, err)
	}
}

// Long assistant text reaches the runtime whole (it redacts and splits text
// into bounded events), instead of being dropped by a size check here.
func TestLongAssistantTextIsForwardedWhole(t *testing.T) {
	p, c := newCollected()
	long := strings.Repeat("a", events.MaxProgressContent*3)
	feed(p, `{"type":"assistant","message":{"content":[{"type":"text","text":"`+long+`"}]}}`, recResult)
	if err := p.finish(); err != nil {
		t.Fatal(err)
	}
	if len(c.got) == 0 || c.got[0].Type != events.TextDelta || c.got[0].Payload.(events.TextDeltaPayload).Text != long {
		t.Fatalf("events=%v", c.types())
	}
}

// finishKind runs records through a progress parser and returns the kind of
// the error finish reports.
func finishKind(t *testing.T, records ...string) agent.ErrorKind {
	t.Helper()
	cancelled := false
	p := newProgress(testWorkspaces{}, testRoot, nil, func() { cancelled = true })
	feed(p, records...)
	err := p.finish()
	var typed *agent.ExecutionError
	if err == nil || !asExecution(err, &typed) {
		t.Fatalf("stream accepted: err=%v", err)
	}
	_ = cancelled // a failure found only at finish needs no cancellation: the child has ended
	assertNoPrivate(t, err.Error())
	return typed.Kind
}

// roadmap: F1.2d-AC6
// A denied tool started record must never be dropped without being noticed:
// the matching completion then has no tracked start, so a denied tool that ran
// would pass silently.
func TestDroppedDeniedStartRecordsFailClosed(t *testing.T) {
	long := strings.Repeat("i", 200)
	huge := strings.Repeat("x", maxRecord+10)
	oversizedStart := `{"type":"tool_call","subtype":"started","call_id":"s","tool_call":{"shellToolCall":{"args":{"command":"` + huge + `"}}}}`
	noID := `{"type":"tool_call","subtype":"started","tool_call":{"shellToolCall":{"args":{}}}}`
	cases := map[string]struct {
		records []string
		want    agent.ErrorKind
	}{
		"duplicate denied id":                         {[]string{toolRecord("started", "s", "shell", "x", ""), toolRecord("started", "s", "shell", "x", ""), toolRecord("completed", "s", "shell", "x", okResult), recResult}, "cursor_permissions"},
		"overlong denied id":                          {[]string{toolRecord("started", long, "shell", "x", ""), toolRecord("completed", long, "shell", "x", okResult), recResult}, "cursor_permissions"},
		"missing denied id":                           {[]string{noID, toolRecord("completed", "s", "shell", "x", okResult), recResult}, "cursor_permissions"},
		"oversized denied start":                      {[]string{oversizedStart, toolRecord("completed", "s", "shell", "x", okResult), recResult}, "cursor_permissions"},
		"oversized denied completion":                 {[]string{toolRecord("started", "s", "shell", "x", ""), `{"type":"tool_call","subtype":"completed","call_id":"s","tool_call":{"shellToolCall":{"result":{"success":{"o":"` + huge + `"}}}}}`, recResult}, "cursor_permissions"},
		"duplicate other id":                          {[]string{toolRecord("started", "r", "read", "x", ""), toolRecord("started", "r", "read", "x", ""), recResult}, "cursor_result"},
		"overlong other id then untracked completion": {[]string{toolRecord("started", long, "read", "x", ""), toolRecord("completed", "late", "read", "x", okResult), recResult}, "cursor_result"},
		"oversized record then untracked completion":  {[]string{`{"type":"user","message":"` + huge + `"}`, toolRecord("completed", "late", "grep", "x", okResult), recResult}, "cursor_result"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if got := finishKind(t, c.records...); got != c.want {
				t.Fatalf("kind=%s want %s", got, c.want)
			}
		})
	}
}

// roadmap: F1.2d-AC6
// A denied call that started and never completed with a rejection may have run,
// even with no dropped record and a valid result: cursor_permissions.
func TestUnfinishedDeniedCallFailsClosed(t *testing.T) {
	for _, kind := range []string{"shell", "mcp", "unknownFuture"} {
		t.Run(kind, func(t *testing.T) {
			if got := finishKind(t, toolRecord("started", "s", kind, "x", ""), recResult); got != "cursor_permissions" {
				t.Fatalf("kind=%s", got)
			}
		})
	}
}

// roadmap: F1.2d-AC6
// The same through the adapter: a started shell call without a completion and
// a valid final result accepts no outputs.
func TestUnfinishedShellCallThroughAdapterAcceptsNothing(t *testing.T) {
	out, err := executeFake(t, repo(t), emit(toolRecord("started", "s", "shell", "x", ""), recResult))
	requireKind(t, err, "cursor_permissions")
	if out.Summary != "" || out.ChangedFiles != nil || out.Artifacts != nil {
		t.Fatalf("output accepted: %+v", out)
	}
}

// roadmap: F1.2d-AC6
// Denied-tool detection is an allowlist: a tool kind outside the expected file
// tools is treated as denied, so an unknown kind that completed is
// cursor_permissions, while an explicit rejection of it is not a failure.
func TestUnknownToolKindIsDenied(t *testing.T) {
	if got := finishKind(t, toolRecord("started", "u", "semSearch", "x", ""), toolRecord("completed", "u", "semSearch", "x", okResult), recResult); got != "cursor_permissions" {
		t.Fatalf("kind=%s", got)
	}
	p, _ := newCollected()
	feed(p, toolRecord("started", "u", "semSearch", "x", ""), toolRecord("completed", "u", "semSearch", "x", `{"rejected":{}}`), recResult)
	if err := p.finish(); err != nil {
		t.Fatalf("rejected unknown kind failed the run: %v", err)
	}
}

// Every expected file tool runs and completes without a permissions failure.
func TestAllowedFileToolsAreNotDenied(t *testing.T) {
	for kind := range allowedTools {
		p, _ := newCollected()
		feed(p, toolRecord("started", "a", kind, testRoot+"/a.go", ""), toolRecord("completed", "a", kind, testRoot+"/a.go", okResult), recResult)
		if err := p.finish(); err != nil {
			t.Fatalf("%s: %v", kind, err)
		}
	}
}

// Without a dropped record an untracked completion of an ordinary tool stays
// harmless (its start may be lost after a reconnect).
func TestUntrackedOrdinaryCompletionWithoutDropIsIgnored(t *testing.T) {
	p, _ := newCollected()
	feed(p, toolRecord("completed", "late", "read", "x", okResult), recResult)
	if err := p.finish(); err != nil {
		t.Fatal(err)
	}
}

// The same shape through the adapter accepts no outputs.
func TestOversizedDeniedToolRecordThroughAdapterAcceptsNothing(t *testing.T) {
	big := filepath.Join(t.TempDir(), "big.json")
	record := `{"type":"tool_call","subtype":"started","call_id":"s","tool_call":{"shellToolCall":{"args":{"command":"` + strings.Repeat("x", maxRecord+10) + `"}}}}` + "\n"
	if err := os.WriteFile(big, []byte(record), 0o600); err != nil {
		t.Fatal(err)
	}
	body := "/bin/cat " + big + "\n" + emit(toolRecord("completed", "s", "shell", "x", okResult), recResult)
	out, err := executeFake(t, repo(t), body)
	requireKind(t, err, "cursor_permissions")
	if out.Summary != "" || out.ChangedFiles != nil || out.Artifacts != nil {
		t.Fatalf("output accepted: %+v", out)
	}
}
