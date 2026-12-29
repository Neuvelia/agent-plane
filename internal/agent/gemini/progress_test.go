package gemini

import (
	"context"
	"strconv"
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

// toolUseRecord is a tool_use record whose only parameter is file_path.
func toolUseRecord(id, name, path string) string {
	return `{"type":"tool_use","tool_name":"` + name + `","tool_id":"` + id + `","parameters":{"file_path":"` + path + `","content":"PRIVATE_CONTENT"}}`
}

// toolResultRecord is a tool_result record; extra is appended as raw fields.
func toolResultRecord(id, status, extra string) string {
	return `{"type":"tool_result","tool_id":"` + id + `","status":"` + status + `","output":"PRIVATE_OUTPUT"` + extra + `}`
}

const (
	recShellTU       = `{"type":"tool_use","tool_name":"run_shell_command","tool_id":"s","parameters":{"command":"PRIVATE_COMMAND"}}`
	recShellTR       = `{"type":"tool_result","tool_id":"s","status":"success","output":"PRIVATE_OUTPUT"}`
	recShellRejected = `{"type":"tool_result","tool_id":"s","status":"error","error":{"type":"tool_not_registered","message":"PRIVATE_REASON"}}`
)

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

func asExecution(err error, target **agent.ExecutionError) bool {
	typed, ok := err.(*agent.ExecutionError) //nolint:errorlint // fail returns this exact type
	*target = typed
	return ok
}

// requireStreamKind finishes the stream and requires an error of kind.
func requireStreamKind(t *testing.T, p *progress, kind agent.ErrorKind) {
	t.Helper()
	err := p.finish()
	var typed *agent.ExecutionError
	if err == nil || !asExecution(err, &typed) || typed.Kind != kind {
		t.Fatalf("err=%v, want kind %s", err, kind)
	}
	assertNoPrivate(t, err.Error())
}

// roadmap: F1.2c-AC6
func TestPrivateRecordsNeverProjected(t *testing.T) {
	p, c := newCollected()
	feed(p,
		`{broken`,
		`{"type":"message","type":"evil"}`,
		`{"Type":"message","role":"assistant","content":"PRIVATE_ALIAS"}`,
		recInit, recUser, recReadTU, recReadTR,
		`{"type":"thought","subject":"PRIVATE_REASONING","description":"PRIVATE_REASONING"}`,
		`{"type":"message","role":"assistant","content":["PRIVATE_ARRAY"],"delta":true}`,
		`{"type":"message","role":"system","content":"PRIVATE_SYSTEM"}`,
		`{"type":"error","severity":"warning","message":"PRIVATE_WARNING"}`,
		`{"type":"stream_event","event":{"delta":{"text":"PRIVATE_DELTA"}}}`,
		`{"type":"tool_use","tool_name":"read_file","parameters":{"file_path":"PRIVATE_NOID"}}`,
		recText, recAnswer, recResult)
	if err := p.finish(); err != nil {
		t.Fatal(err)
	}
	want := []events.Type{events.Status, events.ToolCallStarted, events.ToolCallFinished, events.TextDelta, events.TextDelta, events.Status}
	if got := c.types(); !equalTypes(got, want) {
		t.Fatalf("events=%v", got)
	}
	assertNoPrivate(t, c.json(t))
}

// A tool_use whose tool_result never arrives is not a failure for an ordinary
// tool: the call simply stays started and the run still succeeds.
func TestStartedCallWithoutResultIsNotAFailure(t *testing.T) {
	p, c := newCollected()
	feed(p, recInit, recReadTU, recText, recAnswer, recResult)
	if err := p.finish(); err != nil || p.result == nil {
		t.Fatalf("err=%v result=%+v", err, p.result)
	}
	want := []events.Type{events.Status, events.ToolCallStarted, events.TextDelta, events.TextDelta, events.Status}
	if got := c.types(); !equalTypes(got, want) {
		t.Fatalf("events=%v", got)
	}
}

func TestResultWithoutStartIsIgnored(t *testing.T) {
	p, c := newCollected()
	feed(p, recReadTR, recAnswer, recResult)
	if err := p.finish(); err != nil {
		t.Fatal(err)
	}
	if got := c.types(); !equalTypes(got, []events.Type{events.TextDelta, events.Status}) {
		t.Fatalf("events=%v", got)
	}
}

func TestFailedToolResultIsReportedAsFailed(t *testing.T) {
	p, c := newCollected()
	feed(p, toolUseRecord("g", "grep_search", "x"), toolResultRecord("g", "error", `,"error":{"type":"execution_failed","message":"PRIVATE_ERROR"}`), recAnswer, recResult)
	if err := p.finish(); err != nil {
		t.Fatal(err)
	}
	done := c.got[1].Payload.(events.ToolCallPayload)
	if done.CallID != "g" || done.Name != "grep_search" || done.Status != "failed" {
		t.Fatalf("payload=%+v", done)
	}
	assertNoPrivate(t, c.json(t))
}

// roadmap: F1.2c-AC7
func TestOversizedOptionalRecordIsSkipped(t *testing.T) {
	p, c := newCollected()
	huge := `{"type":"tool_result","tool_id":"c_read","status":"success","output":"` + strings.Repeat("x", maxRecord+50) + `"}`
	feed(p, recInit, recReadTU, huge, recAnswer, recResult)
	if err := p.finish(); err != nil {
		t.Fatal(err)
	}
	if p.result == nil || p.result.Summary != "done" || len(p.pending) != 0 {
		t.Fatalf("result=%+v pending=%d", p.result, len(p.pending))
	}
	// The skipped result leaves the call started; later records still project.
	want := []events.Type{events.Status, events.ToolCallStarted, events.TextDelta, events.Status}
	if got := c.types(); !equalTypes(got, want) {
		t.Fatalf("events=%v", got)
	}
}

func TestOversizedRecordAfterResultIsRejected(t *testing.T) {
	p, _ := newCollected()
	feed(p, recAnswer, recResult, strings.Repeat("x", maxRecord+1))
	requireStreamKind(t, p, "gemini_result")
}

func TestUnparseableRecordAfterResultIsRejected(t *testing.T) {
	for name, record := range map[string]string{
		"broken json":   `{broken`,
		"duplicate key": `{"type":"message","type":"evil"}`,
		"not an object": `[1,2]`,
	} {
		t.Run(name, func(t *testing.T) {
			p, _ := newCollected()
			feed(p, recAnswer, recResult, record)
			requireStreamKind(t, p, "gemini_result")
		})
	}
}

func TestBlankLineAfterResultIsHarmless(t *testing.T) {
	p, _ := newCollected()
	feed(p, recAnswer, recResult, "", "  ")
	if err := p.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestOversizedFinalMessageFailsClosed(t *testing.T) {
	big := `{"summary":"` + strings.Repeat("x", maxRecord) + `","artifacts":[]}`
	t.Run("one record", func(t *testing.T) {
		p, _ := newCollected()
		feed(p, answerRecord(big), recResult)
		requireStreamKind(t, p, "gemini_result")
	})
	t.Run("many chunks", func(t *testing.T) {
		p, _ := newCollected()
		for i := 0; i < len(big); i += maxRecord / 4 {
			feed(p, deltaRecord(big[i:min(i+maxRecord/4, len(big))]))
		}
		feed(p, recResult)
		requireStreamKind(t, p, "gemini_result")
		if p.result != nil {
			t.Fatal("oversized message accepted")
		}
	})
}

// A record skipped inside the final message makes the message unusable, even
// when the remaining chunks happen to form valid JSON.
func TestSkippedChunkInsideTheFinalMessageFailsClosed(t *testing.T) {
	p, _ := newCollected()
	huge := `{"type":"message","role":"assistant","content":"` + strings.Repeat(" ", maxRecord+10) + `","delta":true}`
	feed(p, deltaRecord(finalMessage[:10]), huge, deltaRecord(finalMessage[10:]), recResult)
	requireStreamKind(t, p, "gemini_result")
	if p.result != nil {
		t.Fatal("damaged message accepted")
	}
}

func TestUnterminatedFinalResultIsRead(t *testing.T) {
	p, _ := newCollected()
	feed(p, recAnswer)
	_, _ = p.Write([]byte(recResult))
	if err := p.finish(); err != nil || p.result == nil {
		t.Fatalf("err=%v result=%+v", err, p.result)
	}
}

// A failure result is noted without cancelling the child: its exit status tells
// the turn limit and input errors apart, and the provider message never leaks.
func TestFailureResultIsNotedAndNeverLeaksMessage(t *testing.T) {
	cancelled := false
	p := newProgress(testWorkspaces{}, testRoot, nil, func() { cancelled = true })
	feed(p, recAnswer, recFailure)
	requireStreamKind(t, p, "gemini_result")
	if cancelled {
		t.Fatal("a failure result must not cancel the child")
	}
}

// Message boundaries: a user message, an init record and every tool record end
// the assistant message in progress.
func TestFinalMessageBoundaries(t *testing.T) {
	half := len(finalMessage) / 2
	for name, boundary := range map[string]string{"user": recUser, "init": recInit, "tool_use": recReadTU, "tool_result": recReadTR} {
		t.Run(name, func(t *testing.T) {
			p, _ := newCollected()
			feed(p, deltaRecord(finalMessage[:half]), boundary, deltaRecord(finalMessage[half:]), recResult)
			requireStreamKind(t, p, "gemini_result")
		})
	}
	t.Run("a complete message replaces the previous one", func(t *testing.T) {
		p, _ := newCollected()
		feed(p, deltaRecord("Done."), answerRecord(finalMessage), recResult)
		if err := p.finish(); err != nil || p.result == nil {
			t.Fatalf("err=%v", err)
		}
	})
	t.Run("chunks join", func(t *testing.T) {
		p, _ := newCollected()
		feed(p, deltaRecord(finalMessage[:half]), deltaRecord(finalMessage[half:]), "\n", recResult)
		if err := p.finish(); err != nil || p.result == nil || p.result.Summary != "done" {
			t.Fatalf("err=%v", err)
		}
	})
}

func TestFileChangedOnlyForConfirmedSuccessfulPaths(t *testing.T) {
	p, c := newCollected()
	call := func(id, name, path, status, extra string) []string {
		return []string{toolUseRecord(id, name, path), toolResultRecord(id, status, extra)}
	}
	var records []string
	for _, r := range [][]string{
		call("a", "write_file", testRoot+"/a.go", "success", ""),
		call("b", "write_file", "b.go", "success", ""),
		call("c", "write_file", testRoot+"/c.go", "error", `,"error":{"type":"execution_failed"}`),
		call("d", "write_file", testenv.AbsPath("/etc/passwd"), "success", ""),
		call("e", "write_file", testRoot+"/.git/config", "success", ""),
		call("f", "replace", testRoot+"/n.go", "success", ""),
		call("g", "write_file", testRoot+"/unknown-status.go", "", ""),
		call("h", "read_file", testRoot+"/read.go", "success", ""),
		{`{"type":"tool_use","tool_name":"write_file","tool_id":"i","parameters":{"absolute_path":"` + testRoot + `/legacy.go"}}`, toolResultRecord("i", "success", "")},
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
	if strings.Join(paths, ",") != "a.go,b.go,n.go,legacy.go" {
		t.Fatalf("paths=%v", paths)
	}
}

// roadmap: F1.2c-AC6
// A denied tool that did not end in an explicit rejection means the settings
// were not honoured: the run fails with gemini_permissions and cancels the child.
func TestExecutedDeniedToolIsAPermissionsFailure(t *testing.T) {
	for name, records := range map[string][]string{
		"shell success":          {recShellTU, recShellTR},
		"shell no status":        {recShellTU, `{"type":"tool_result","tool_id":"s"}`},
		"shell untyped error":    {recShellTU, `{"type":"tool_result","tool_id":"s","status":"error","error":{"message":"PRIVATE"}}`},
		"shell execution error":  {recShellTU, `{"type":"tool_result","tool_id":"s","status":"error","error":{"type":"execution_failed","message":"PRIVATE"}}`},
		"shell error no object":  {recShellTU, `{"type":"tool_result","tool_id":"s","status":"error","error":"tool_not_registered"}`},
		"rejection type but ok":  {recShellTU, `{"type":"tool_result","tool_id":"s","status":"success","error":{"type":"tool_not_registered"}}`},
		"mcp prefix":             {toolUseRecord("m", "mcp_server_tool", "x"), toolResultRecord("m", "success", "")},
		"mcp double underscore":  {toolUseRecord("m", "server__tool", "x"), toolResultRecord("m", "success", "")},
		"mcp error":              {toolUseRecord("m", "server__tool", "x"), toolResultRecord("m", "error", "")},
		"web fetch":              {toolUseRecord("w", "web_fetch", "x"), toolResultRecord("w", "success", "")},
		"web search":             {toolUseRecord("w", "google_web_search", "x"), toolResultRecord("w", "success", "")},
		"save memory":            {toolUseRecord("w", "save_memory", "x"), toolResultRecord("w", "success", "")},
		"unknown tool":           {toolUseRecord("u", "foo_exec", "x"), toolResultRecord("u", "success", "")},
		"unknown tool error":     {toolUseRecord("u", "foo_exec", "x"), toolResultRecord("u", "error", `,"error":{"type":"execution_failed"}`)},
		"invalid name":           {`{"type":"tool_use","tool_name":"bad name PRIVATE_NAME","tool_id":"x","parameters":{}}`},
		"missing name":           {`{"type":"tool_use","tool_id":"x","parameters":{}}`},
		"result before the rest": {recShellTU, recShellTR, recReadTU, recReadTR},
		"duplicate id":           {toolUseRecord("d", "read_file", "x"), strings.Replace(recShellTU, `"tool_id":"s"`, `"tool_id":"d"`, 1), toolResultRecord("d", "success", "")},
		"long id":                {strings.Replace(recShellTU, `"tool_id":"s"`, `"tool_id":"`+strings.Repeat("i", 200)+`"`, 1), strings.Replace(recShellTR, `"tool_id":"s"`, `"tool_id":"`+strings.Repeat("i", 200)+`"`, 1)},
		"missing id":             {strings.Replace(recShellTU, `"tool_id":"s",`, "", 1), strings.Replace(recShellTR, `"tool_id":"s",`, "", 1)},
		"oversized tool record":  {`{"type":"tool_use","tool_name":"run_shell_command","tool_id":"s","parameters":{"command":"` + strings.Repeat("x", maxRecord+10) + `"}}`, recShellTR},
	} {
		t.Run(name, func(t *testing.T) {
			cancelled := false
			p := newProgress(testWorkspaces{}, testRoot, nil, func() { cancelled = true })
			feed(p, append(records, recAnswer, recResult)...)
			requireStreamKind(t, p, "gemini_permissions")
			if !cancelled {
				t.Fatal("the child was not cancelled")
			}
		})
	}
}

// roadmap: F1.2c-AC6
// The allowlist decides: a tool name the settings do not allow is denied even
// when this package has never heard of it, and an explicit rejection of it is
// still the settings working.
func TestUnknownToolIsDeniedUnlessRejected(t *testing.T) {
	p, _ := newCollected()
	feed(p, toolUseRecord("u", "foo_exec", "x"), recAnswer, recResult)
	requireStreamKind(t, p, "gemini_permissions")
	p, _ = newCollected()
	feed(p, toolUseRecord("u", "foo_exec", "x"), toolResultRecord("u", "error", `,"error":{"type":"tool_not_registered"}`), recAnswer, recResult)
	if err := p.finish(); err != nil {
		t.Fatal(err)
	}
}

// roadmap: F1.2c-AC6
// An oversized record could have been the tool_use of a denied tool whose
// result was skipped too or never sent. A result is accepted only when every
// oversized record can be the tool_result of a distinct call still open.
func TestOversizedRecordsThatMayHideAToolCallFailClosed(t *testing.T) {
	hugeShell := `{"type":"tool_use","tool_name":"run_shell_command","tool_id":"h","parameters":{"command":"` + strings.Repeat("x", maxRecord+10) + `"}}`
	hugeResult := `{"type":"tool_result","tool_id":"h","status":"success","output":"` + strings.Repeat("x", maxRecord+10) + `"}`
	hugeRead := `{"type":"tool_result","tool_id":"c_read","status":"success","output":"` + strings.Repeat("x", maxRecord+10) + `"}`
	for name, records := range map[string][]string{
		"tool_use without a result":     {hugeShell},
		"tool_use and result both huge": {hugeShell, hugeResult},
		"more huge records than calls":  {recReadTU, hugeRead, hugeShell},
		"huge write_file call":          {`{"type":"tool_use","tool_name":"write_file","tool_id":"w","parameters":{"file_path":"` + testRoot + `/a","content":"` + strings.Repeat("x", maxRecord+10) + `"}}`},
	} {
		t.Run(name, func(t *testing.T) {
			p, _ := newCollected()
			feed(p, append(records, recAnswer, recResult)...)
			requireStreamKind(t, p, "gemini_permissions")
		})
	}
}

// roadmap: F1.2c-AC6
// A denied call that never received a result is not proof that it did not run.
func TestDeniedToolWithoutResultIsAPermissionsFailure(t *testing.T) {
	p, _ := newCollected()
	feed(p, recShellTU, recAnswer, recResult)
	requireStreamKind(t, p, "gemini_permissions")
}

// A denied tool that was explicitly rejected is the settings working: shell is
// projected as a failed command, not as a failure of the run.
func TestRejectedDeniedToolIsNotAFailure(t *testing.T) {
	p, c := newCollected()
	feed(p, recShellTU, recShellRejected,
		toolUseRecord("m", "server__tool", "x"), `{"type":"tool_result","tool_id":"m","status":"error","error":{"type":"POLICY_VIOLATION"}}`, recAnswer, recResult)
	if err := p.finish(); err != nil {
		t.Fatal(err)
	}
	want := []events.Type{events.CommandStarted, events.CommandFinished, events.ToolCallStarted, events.ToolCallFinished, events.TextDelta, events.Status}
	if got := c.types(); !equalTypes(got, want) {
		t.Fatalf("events=%v", got)
	}
	cmd := c.got[1].Payload.(events.CommandPayload)
	if cmd.CommandID != "s" || cmd.Status != "failed" || cmd.ExitCode != nil {
		t.Fatalf("command=%+v", cmd)
	}
	assertNoPrivate(t, c.json(t))
}

// The table of pending calls is bounded, and a full table fails closed: a call
// that cannot be tracked could be a denied tool whose result is never classified.
func TestToolTableIsBoundedAndFailsClosed(t *testing.T) {
	p, _ := newCollected()
	for i := range maxTrackedTools + 10 {
		feed(p, toolUseRecord("id"+strconv.Itoa(i), "read_file", "x"))
	}
	if len(p.tools) > maxTrackedTools {
		t.Fatalf("tools=%d", len(p.tools))
	}
	requireStreamKind(t, p, "gemini_result")
}

func TestExecuteWithoutObserverStillValidatesResult(t *testing.T) {
	out, err := Adapter{Workspaces: testWorkspaces{}, configBoundary: tempRoot(t), Binary: fake(t, emit(recInit, recText, recAnswer, recResult))}.Execute(context.Background(), agent.AgentExecutionInput{Workspace: repo(t), Task: "t"})
	if err != nil || out.Summary != "done" {
		t.Fatalf("out=%+v err=%v", out, err)
	}
}

// Long assistant text reaches the runtime whole (it redacts and splits text
// into bounded events), instead of being dropped by a size check here.
func TestLongAssistantTextIsForwardedWhole(t *testing.T) {
	p, c := newCollected()
	long := strings.Repeat("a", events.MaxProgressContent*3)
	feed(p, answerRecord(long), recAnswer, recResult)
	if err := p.finish(); err != nil {
		t.Fatal(err)
	}
	if len(c.got) == 0 || c.got[0].Type != events.TextDelta || c.got[0].Payload.(events.TextDeltaPayload).Text != long {
		t.Fatalf("events=%v", c.types())
	}
}

func TestDuplicateToolIDFailsClosed(t *testing.T) {
	p, _ := newCollected()
	feed(p, toolUseRecord("d", "read_file", "x"), toolUseRecord("d", "read_file", "y"), recAnswer, recResult)
	requireStreamKind(t, p, "gemini_result")
}

// Nothing but an error record may follow a valid result.
func TestRecordsAfterTheResultAreRejected(t *testing.T) {
	for name, record := range map[string]string{"message": recText, "tool use": recReadTU, "init": recInit} {
		t.Run(name, func(t *testing.T) {
			p, _ := newCollected()
			feed(p, recAnswer, recResult, record)
			requireStreamKind(t, p, "gemini_result")
		})
	}
	p, _ := newCollected()
	feed(p, recAnswer, recResult, `{"type":"error","severity":"warning","message":"PRIVATE"}`)
	if err := p.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestNonStringChunkSpoilsTheFinalMessage(t *testing.T) {
	p, _ := newCollected()
	feed(p, deltaRecord(finalMessage[:10]), `{"type":"message","role":"assistant","content":["x"],"delta":true}`, deltaRecord(finalMessage[10:]), recResult)
	requireStreamKind(t, p, "gemini_result")
}
