package copilot

import (
	"context"
	"slices"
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

// startRecord is a tool.execution_start record whose only argument is path.
func startRecord(id, name, path string) string {
	return `{"type":"tool.execution_start","data":{"toolCallId":"` + id + `","toolName":"` + name + `","arguments":{"path":"` + path + `","file_text":"PRIVATE_CONTENT"}}}`
}

// completeRecord is a tool.execution_complete record; extra is appended as raw
// fields of data.
func completeRecord(id, success, extra string) string {
	return `{"type":"tool.execution_complete","data":{"toolCallId":"` + id + `","success":` + success + `,"result":{"content":"PRIVATE_OUTPUT"}` + extra + `}}`
}

const (
	recShellTU       = `{"type":"tool.execution_start","data":{"toolCallId":"s","toolName":"bash","arguments":{"command":"PRIVATE_COMMAND"}}}`
	recShellTR       = `{"type":"tool.execution_complete","data":{"toolCallId":"s","success":true,"result":{"content":"PRIVATE_OUTPUT"}}}`
	recShellRejected = `{"type":"tool.execution_complete","data":{"toolCallId":"s","success":false,"error":{"code":"denied","message":"PRIVATE_REASON"}}}`
)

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

// roadmap: F1.2f-AC6
func TestPrivateRecordsNeverProjected(t *testing.T) {
	p, c := newCollected()
	feed(p,
		`{"Type":"assistant.message","data":{"content":"PRIVATE_ALIAS"}}`,
		recInit, recUser, recReadTU, recReadTR,
		`{"type":"assistant.reasoning","data":{"content":"PRIVATE_REASONING"}}`,
		`{"type":"assistant.reasoning_delta","data":{"deltaContent":"PRIVATE_REASONING"}}`,
		`{"type":"assistant.message_delta","data":{"deltaContent":"PRIVATE_DELTA"}}`,
		`{"type":"assistant.usage","data":{"model":"PRIVATE_MODEL","inputTokens":1}}`,
		`{"type":"session.info","data":{"message":"PRIVATE_INFO"}}`,
		`{"type":"assistant.turn_start","data":{"turnId":"PRIVATE_TURN"}}`,
		`{"type":"assistant.message","data":{"content":"","toolRequests":[{"name":"view","arguments":{"path":"PRIVATE_REQUEST"}}]}}`,
		recText, recAnswer, recResult)
	if err := p.finish(); err != nil {
		t.Fatal(err)
	}
	want := []events.Type{events.Status, events.ToolCallStarted, events.ToolCallFinished, events.TextDelta, events.TextDelta, events.Status}
	if got := c.types(); !slices.Equal(got, want) {
		t.Fatalf("events=%v", got)
	}
	assertNoPrivate(t, c.json(t))
}

// An allowed tool call whose completion never arrives is not a failure: the
// call simply stays started and the run still succeeds.
func TestStartedAllowedCallWithoutCompletionIsNotAFailure(t *testing.T) {
	p, c := newCollected()
	feed(p, recInit, recReadTU, recText, recAnswer, recResult)
	if err := p.finish(); err != nil || p.result == nil {
		t.Fatalf("err=%v result=%+v", err, p.result)
	}
	want := []events.Type{events.Status, events.ToolCallStarted, events.TextDelta, events.TextDelta, events.Status}
	if got := c.types(); !slices.Equal(got, want) {
		t.Fatalf("events=%v", got)
	}
}

func TestCompletionWithoutStartIsIgnored(t *testing.T) {
	p, c := newCollected()
	feed(p, recReadTR, recAnswer, recResult)
	if err := p.finish(); err != nil {
		t.Fatal(err)
	}
	if got := c.types(); !slices.Equal(got, []events.Type{events.TextDelta, events.Status}) {
		t.Fatalf("events=%v", got)
	}
}

func TestFailedToolCompletionIsReportedAsFailed(t *testing.T) {
	p, c := newCollected()
	feed(p, startRecord("g", "grep", "x"), completeRecord("g", "false", `,"error":{"code":"execution_failed","message":"PRIVATE_ERROR"}`), recAnswer, recResult)
	if err := p.finish(); err != nil {
		t.Fatal(err)
	}
	done := c.got[1].Payload.(events.ToolCallPayload)
	if done.CallID != "g" || done.Name != "grep" || done.Status != "failed" {
		t.Fatalf("payload=%+v", done)
	}
	assertNoPrivate(t, c.json(t))
}

// roadmap: F1.2f-AC7
// An oversized completion of an allowed call is skipped without buffering; the
// run still succeeds because the record's type shows it started no tool.
func TestOversizedOptionalRecordIsSkipped(t *testing.T) {
	p, c := newCollected()
	huge := `{"type":"tool.execution_complete","data":{"toolCallId":"c_read","success":true,"result":{"content":"` + strings.Repeat("x", maxRecord+50) + `"}}}`
	feed(p, recInit, recReadTU, huge, recAnswer, recResult)
	if err := p.finish(); err != nil {
		t.Fatal(err)
	}
	if p.result == nil || p.result.Summary != "done" || len(p.pending) != 0 {
		t.Fatalf("result=%+v pending=%d", p.result, len(p.pending))
	}
	// The skipped completion leaves the call started; later records still project.
	want := []events.Type{events.Status, events.ToolCallStarted, events.TextDelta, events.Status}
	if got := c.types(); !slices.Equal(got, want) {
		t.Fatalf("events=%v", got)
	}
}

// roadmap: F1.2f-AC6
// A skipped record that may have started a tool call leaves no proof that only
// allowed tools ran, so the run fails closed at the end of the stream.
func TestSkippedRecordThatMayStartAToolFailsClosed(t *testing.T) {
	cases := map[string]string{
		"oversized tool start":   `{"type":"tool.execution_start","data":{"toolCallId":"v","toolName":"view","arguments":{"path":"` + strings.Repeat("x", maxRecord+10) + `"}}}`,
		"oversized, type later":  `{"data":{"content":"` + strings.Repeat("x", maxRecord+10) + `"},"type":"assistant.usage"}`,
		"unparseable":            `{broken`,
		"duplicate key":          `{"type":"assistant.message","type":"tool.execution_start"}`,
		"not an object":          `[1,2]`,
		"oversized, nested type": `{"data":{"type":"assistant.usage","x":"` + strings.Repeat("x", maxRecord+10) + `"}}`,
	}
	for name, record := range cases {
		t.Run(name, func(t *testing.T) {
			p, _ := newCollected()
			feed(p, recInit, record, recAnswer, recResult)
			requireStreamKind(t, p, "copilot_permissions")
		})
	}
}

func TestOversizedRecordAfterTerminalIsRejected(t *testing.T) {
	p, _ := newCollected()
	feed(p, recAnswer, recResult, strings.Repeat("x", maxRecord+1))
	requireStreamKind(t, p, "copilot_result")
}

func TestUnparseableRecordAfterTerminalIsRejected(t *testing.T) {
	for name, record := range map[string]string{
		"broken json":   `{broken`,
		"duplicate key": `{"type":"assistant.message","type":"evil"}`,
		"not an object": `[1,2]`,
	} {
		t.Run(name, func(t *testing.T) {
			p, _ := newCollected()
			feed(p, recAnswer, recResult, record)
			requireStreamKind(t, p, "copilot_result")
		})
	}
}

func TestBlankLinesAndTrailerAfterTerminalAreHarmless(t *testing.T) {
	p, _ := newCollected()
	feed(p, recAnswer, recResult, "", "  ", `{"type":"assistant.usage","data":{"inputTokens":1}}`, `{"type":"session.shutdown","data":{}}`)
	if err := p.finish(); err != nil {
		t.Fatal(err)
	}
}

// A skipped record spoils the candidate final message, because it may have been
// a later assistant message.
func TestSkippedRecordSpoilsTheFinalMessage(t *testing.T) {
	p, _ := newCollected()
	huge := `{"type":"assistant.message","data":{"content":"` + strings.Repeat(" ", maxRecord+10) + `"}}`
	feed(p, recAnswer, huge, recResult)
	requireStreamKind(t, p, "copilot_result")
	if p.result != nil {
		t.Fatal("spoiled message accepted")
	}
}

func TestUnterminatedTerminalRecordIsRead(t *testing.T) {
	p, _ := newCollected()
	feed(p, recAnswer)
	_, _ = p.Write([]byte(recResult))
	if err := p.finish(); err != nil || p.result == nil {
		t.Fatalf("err=%v result=%+v", err, p.result)
	}
}

// A session error is noted without cancelling the child, so the exit status is
// still read, and the provider message never leaks.
func TestSessionErrorIsNotedAndNeverLeaksMessage(t *testing.T) {
	cancelled := false
	p := newProgress(testWorkspaces{}, testRoot, nil, func() { cancelled = true })
	feed(p, recAnswer, recFailure, recResult)
	requireStreamKind(t, p, "copilot_result")
	if cancelled {
		t.Fatal("a session error must not cancel the child")
	}
}

// Message boundaries: a user message, session.start and every tool record end
// the candidate final message.
func TestFinalMessageBoundaries(t *testing.T) {
	for name, boundary := range map[string]string{"user": recUser, "start": recInit, "tool start": recReadTU, "tool complete": recReadTR} {
		t.Run(name, func(t *testing.T) {
			p, _ := newCollected()
			feed(p, recAnswer, boundary, recResult)
			requireStreamKind(t, p, "copilot_result")
		})
	}
}

func TestFileChangedOnlyForConfirmedSuccessfulPaths(t *testing.T) {
	p, c := newCollected()
	call := func(id, name, path, success, extra string) []string {
		return []string{startRecord(id, name, path), completeRecord(id, success, extra)}
	}
	var records []string
	for _, r := range [][]string{
		call("a", "create", testRoot+"/a.go", "true", ""),
		call("b", "edit", "b.go", "true", ""),
		call("c", "edit", testRoot+"/c.go", "false", `,"error":{"code":"execution_failed"}`),
		call("d", "create", testenv.AbsPath("/etc/passwd"), "true", ""),
		call("e", "edit", testRoot+"/.git/config", "true", ""),
		call("f", "edit", testRoot+"/n.go", "true", ""),
		call("g", "edit", testRoot+"/no-status.go", "null", ""),
		call("h", "view", testRoot+"/read.go", "true", ""),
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

// roadmap: F1.2f-AC6
// A tool outside the allowlist that did not end in an explicit rejection means
// the flags were not honoured: the run fails with copilot_permissions and
// cancels the child.
func TestExecutedDeniedToolIsAPermissionsFailure(t *testing.T) {
	for name, records := range map[string][]string{
		"shell success":          {recShellTU, recShellTR},
		"shell no status":        {recShellTU, `{"type":"tool.execution_complete","data":{"toolCallId":"s"}}`},
		"shell uncoded failure":  {recShellTU, `{"type":"tool.execution_complete","data":{"toolCallId":"s","success":false,"error":{"message":"PRIVATE"}}}`},
		"shell execution error":  {recShellTU, `{"type":"tool.execution_complete","data":{"toolCallId":"s","success":false,"error":{"code":"execution_failed","message":"PRIVATE"}}}`},
		"shell error no object":  {recShellTU, `{"type":"tool.execution_complete","data":{"toolCallId":"s","success":false,"error":"denied"}}`},
		"rejection code but ok":  {recShellTU, `{"type":"tool.execution_complete","data":{"toolCallId":"s","success":true,"error":{"code":"denied"}}}`},
		"powershell":             {startRecord("w", "powershell", "x"), completeRecord("w", "true", "")},
		"async shell read":       {startRecord("w", "read_bash", "x"), completeRecord("w", "true", "")},
		"github mcp":             {startRecord("m", "github-mcp-server-get_issue", "x"), completeRecord("m", "true", "")},
		"mcp failure":            {startRecord("m", "server-tool", "x"), completeRecord("m", "false", "")},
		"web fetch":              {startRecord("w", "web_fetch", "x"), completeRecord("w", "true", "")},
		"unknown future tool":    {startRecord("w", "task", "x"), completeRecord("w", "true", "")},
		"result before the rest": {recShellTU, recShellTR, recReadTU, recReadTR},
		"duplicate id":           {startRecord("d", "view", "x"), strings.Replace(recShellTU, `"toolCallId":"s"`, `"toolCallId":"d"`, 1), completeRecord("d", "true", "")},
		"long id":                {strings.Replace(recShellTU, `"toolCallId":"s"`, `"toolCallId":"`+strings.Repeat("i", 200)+`"`, 1)},
		"missing id":             {strings.Replace(recShellTU, `"toolCallId":"s",`, "", 1)},
		"missing name":           {`{"type":"tool.execution_start","data":{"toolCallId":"n","arguments":{}}}`},
		"bad name":               {startRecord("n", "bad name PRIVATE", "x")},
	} {
		t.Run(name, func(t *testing.T) {
			cancelled := false
			p := newProgress(testWorkspaces{}, testRoot, nil, func() { cancelled = true })
			feed(p, append(records, recAnswer, recResult)...)
			requireStreamKind(t, p, "copilot_permissions")
			if !cancelled {
				t.Fatal("the child was not cancelled")
			}
		})
	}
}

// roadmap: F1.2f-AC6
// A denied call that never received a completion is not proof that it did not
// run, whether or not any record was dropped.
func TestDeniedToolWithoutCompletionIsAPermissionsFailure(t *testing.T) {
	for name, start := range map[string]string{"shell": recShellTU, "mcp": startRecord("m", "github-mcp-server-push", "x"), "unknown": startRecord("u", "task", "x")} {
		t.Run(name, func(t *testing.T) {
			p, _ := newCollected()
			feed(p, start, recAnswer, recResult)
			requireStreamKind(t, p, "copilot_permissions")
		})
	}
}

// A denied tool that was explicitly rejected is the flags working: shell is
// projected as a failed command, not as a failure of the run.
func TestRejectedDeniedToolIsNotAFailure(t *testing.T) {
	p, c := newCollected()
	feed(p, recShellTU, recShellRejected,
		startRecord("m", "github-mcp-server-push", "x"), `{"type":"tool.execution_complete","data":{"toolCallId":"m","success":false,"error":{"code":"PERMISSION_DENIED"}}}`, recAnswer, recResult)
	if err := p.finish(); err != nil {
		t.Fatal(err)
	}
	want := []events.Type{events.CommandStarted, events.CommandFinished, events.ToolCallStarted, events.ToolCallFinished, events.TextDelta, events.Status}
	if got := c.types(); !slices.Equal(got, want) {
		t.Fatalf("events=%v", got)
	}
	cmd := c.got[1].Payload.(events.CommandPayload)
	if cmd.CommandID != "s" || cmd.Status != "failed" || cmd.ExitCode != nil {
		t.Fatalf("command=%+v", cmd)
	}
	assertNoPrivate(t, c.json(t))
}

// The table of pending calls is bounded, and a full table fails closed: a call
// that cannot be tracked could be a denied tool whose completion is never classified.
func TestToolTableIsBoundedAndFailsClosed(t *testing.T) {
	p, _ := newCollected()
	for i := range maxTrackedTools + 10 {
		feed(p, startRecord("id"+strconv.Itoa(i), "view", "x"))
	}
	if len(p.tools.calls) > maxTrackedTools {
		t.Fatalf("tools=%d", len(p.tools.calls))
	}
	requireStreamKind(t, p, "copilot_result")
}

func TestExecuteWithoutObserverStillValidatesResult(t *testing.T) {
	out, err := Adapter{configBoundary: tempRoot(t), Workspaces: testWorkspaces{}, Binary: fake(t, emit(recInit, recText, recAnswer, recResult))}.Execute(context.Background(), agent.AgentExecutionInput{Workspace: repo(t), Task: "t"})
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
	feed(p, startRecord("d", "view", "x"), startRecord("d", "view", "y"), recAnswer, recResult)
	requireStreamKind(t, p, "copilot_result")
}

// Nothing but a trailer record may follow the terminal record.
func TestRecordsAfterTheTerminalAreRejected(t *testing.T) {
	for name, record := range map[string]string{"message": recText, "tool start": recReadTU, "start": recInit, "session error": recFailure} {
		t.Run(name, func(t *testing.T) {
			p, _ := newCollected()
			feed(p, recAnswer, recResult, record)
			requireStreamKind(t, p, "copilot_result")
		})
	}
}
