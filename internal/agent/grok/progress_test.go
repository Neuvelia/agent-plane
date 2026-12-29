package grok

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

// toolUse and toolResult build one-block assistant/user records.
func toolUseRecord(id, name, path string) string {
	return `{"type":"assistant","message":{"content":[{"type":"tool_use","id":"` + id + `","name":"` + name + `","input":{"file_path":"` + path + `","content":"PRIVATE_CONTENT"}}]}}`
}

func toolResultRecord(id string, isError bool) string {
	return `{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"` + id + `","is_error":` + strconv.FormatBool(isError) + `,"content":"PRIVATE_OUTPUT"}]}}`
}

const (
	recBashTU = `{"type":"assistant","message":{"content":[{"type":"tool_use","id":"b1","name":"Bash","input":{"command":"PRIVATE_COMMAND"}}]}}`
	recBashTR = `{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"b1","is_error":false,"content":"PRIVATE_OUTPUT"}]}}`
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

// roadmap: F1.2e-AC6
func TestPrivateRecordsNeverProjected(t *testing.T) {
	p, c := newCollected()
	feed(p,
		`{"Type":"assistant","message":{"content":[{"type":"text","text":"PRIVATE_ALIAS"}]}}`,
		recInit, recThink, recReadTU, recReadTR,
		`{"type":"user","message":{"content":"PRIVATE_TASK_ECHO"}}`,
		`{"type":"stream_event","event":{"delta":{"text":"PRIVATE_DELTA"}}}`,
		`{"type":"rate_limit_event","message":"PRIVATE_LIMIT"}`,
		`{"type":"assistant","message":{"content":[{"type":"redacted_thinking","data":"PRIVATE_REASONING"}]}}`,
		`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Grep","input":{"pattern":"PRIVATE_NOID"}}]}}`,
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

// roadmap: F1.2e-AC6
// A tool outside the allowlist fails the run at once with grok_permissions and
// cancels the child, whether or not it ever completes.
func TestToolOutsideTheAllowlistIsAPermissionsFailure(t *testing.T) {
	for name, records := range map[string][]string{
		"bash ran":             {recBashTU, recBashTR},
		"bash, no completion":  {recBashTU},
		"bash rejected":        {recBashTU, strings.Replace(recBashTR, `"is_error":false`, `"is_error":true`, 1)},
		"web fetch":            {toolUseRecord("w", "WebFetch", "x")},
		"mcp tool":             {toolUseRecord("m", "mcp__server__tool", "x")},
		"multi edit":           {toolUseRecord("e", "MultiEdit", testRoot+"/a.go")},
		"unreadable name":      {`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"x","name":"bad name PRIVATE_NAME","input":{}}]}}`},
		"missing name":         {`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"x","input":{}}]}}`},
		"after allowed tools":  {recReadTU, recReadTR, recBashTU},
		"bash without an id":   {strings.Replace(recBashTU, `"id":"b1",`, "", 1)},
		"second block of many": {`{"type":"assistant","message":{"content":[{"type":"text","text":"x"},{"type":"tool_use","id":"b2","name":"Bash","input":{}}]}}`},
	} {
		t.Run(name, func(t *testing.T) {
			cancelled := false
			p := newProgress(testWorkspaces{}, testRoot, nil, func() { cancelled = true })
			feed(p, append(records, recResult)...)
			requireStreamKind(t, p, "grok_permissions")
			if !cancelled {
				t.Fatal("the child was not cancelled")
			}
			if p.result != nil {
				t.Fatal("a result was accepted after the permission failure")
			}
		})
	}
}

// roadmap: F1.2e-AC6
// A tool call hidden in a skipped record cannot be proven to be an allowed
// one: an unmatched result fails at once, and a run that otherwise succeeded
// fails at the end anyway. Without a result, grok_result is reported instead.
func TestSkippedRecordCannotHideATool(t *testing.T) {
	hugeBash := `{"type":"assistant","message":{"content":[{"type":"tool_use","id":"b1","name":"Bash","input":{"command":"` + strings.Repeat("x", maxRecord+10) + `"}}]}}`
	for name, records := range map[string][]string{
		"oversized, with result":    {hugeBash, recBashTR, recResult},
		"oversized, no result":      {hugeBash, recResult},
		"unparseable, no result":    {`{broken PRIVATE`, recResult},
		"duplicate key":             {`{"type":"assistant","type":"evil"}`, recResult},
		"not an object":             {`[1,2]`, recResult},
		"oversized assistant write": {`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"w","name":"Write","input":{"file_path":"` + testRoot + `/a","content":"` + strings.Repeat("x", maxRecord) + `"}}]}}`, toolResultRecord("w", false), recResult},
	} {
		t.Run(name, func(t *testing.T) {
			p, _ := newCollected()
			feed(p, records...)
			requireStreamKind(t, p, "grok_permissions")
		})
	}
}

// roadmap: F1.2e-AC7
// An oversized user record (a large tool result) is skipped without failing
// the run; later records still project.
func TestOversizedOptionalRecordIsSkipped(t *testing.T) {
	p, c := newCollected()
	huge := `{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"tu_read","content":"` + strings.Repeat("x", maxRecord+50) + `"}]}}`
	feed(p, recInit, recReadTU, huge, recText, recResult)
	if err := p.finish(); err != nil {
		t.Fatal(err)
	}
	if p.result == nil || p.result.Summary != "done" || len(p.pending) != 0 {
		t.Fatalf("result=%+v pending=%d", p.result, len(p.pending))
	}
	want := []events.Type{events.Status, events.ToolCallStarted, events.TextDelta, events.Status}
	if got := c.types(); !equalTypes(got, want) {
		t.Fatalf("events=%v", got)
	}
}

func TestOversizedRecordAfterResultIsRejected(t *testing.T) {
	for name, record := range map[string]string{
		"assistant": strings.Repeat("x", maxRecord+1),
		"user":      `{"type":"user","message":{"content":"` + strings.Repeat("x", maxRecord) + `"}}`,
	} {
		t.Run(name, func(t *testing.T) {
			p, _ := newCollected()
			feed(p, recResult, record)
			requireStreamKind(t, p, "grok_result")
		})
	}
}

// Nothing may follow a valid result.
func TestRecordsAfterTheResultAreRejected(t *testing.T) {
	for name, record := range map[string]string{"text": recText, "tool use": recReadTU, "init": recInit, "broken": `{broken`} {
		t.Run(name, func(t *testing.T) {
			p, _ := newCollected()
			feed(p, recResult, record)
			requireStreamKind(t, p, "grok_result")
		})
	}
	p, _ := newCollected()
	feed(p, recResult, "", "  ")
	if err := p.finish(); err != nil {
		t.Fatalf("blank lines after the result: %v", err)
	}
}

func TestSkippedRecordWithoutResultIsAResultFailure(t *testing.T) {
	p, _ := newCollected()
	feed(p, recInit, recBashTU[:20]+strings.Repeat("x", maxRecord))
	requireStreamKind(t, p, "grok_result")
}

func TestUnterminatedFinalResultIsRead(t *testing.T) {
	p, _ := newCollected()
	feed(p, recText)
	_, _ = p.Write([]byte(recResult))
	if err := p.finish(); err != nil || p.result == nil {
		t.Fatalf("err=%v result=%+v", err, p.result)
	}
}

func TestTurnLimitAndFailureResults(t *testing.T) {
	for kind, record := range map[agent.ErrorKind]string{"grok_turn_limit": recLimit, "grok_result": recFailure} {
		t.Run(string(kind), func(t *testing.T) {
			cancelled := false
			p := newProgress(testWorkspaces{}, testRoot, nil, func() { cancelled = true })
			feed(p, record)
			requireStreamKind(t, p, kind)
			if !cancelled {
				t.Fatal("the child was not cancelled")
			}
		})
	}
}

func TestFileChangedOnlyForConfirmedSuccessfulPaths(t *testing.T) {
	p, c := newCollected()
	var records []string
	for _, r := range [][]string{
		{toolUseRecord("a", "Write", testRoot+"/a.go"), toolResultRecord("a", false)},
		{toolUseRecord("b", "Edit", "b.go"), toolResultRecord("b", false)},
		{toolUseRecord("c", "Write", testRoot+"/c.go"), toolResultRecord("c", true)},
		{toolUseRecord("d", "Write", testenv.AbsPath("/etc/passwd")), toolResultRecord("d", false)},
		{toolUseRecord("e", "Edit", testRoot+"/.git/config"), toolResultRecord("e", false)},
		{toolUseRecord("f", "Read", testRoot+"/read.go"), toolResultRecord("f", false)},
		{toolUseRecord("g", "Write", testRoot+"/../ws2/x.go"), toolResultRecord("g", false)},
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
	if strings.Join(paths, ",") != "a.go,b.go" {
		t.Fatalf("paths=%v", paths)
	}
}

func TestFailedToolResultIsReportedAsFailed(t *testing.T) {
	p, c := newCollected()
	feed(p, toolUseRecord("g", "Grep", "x"), toolResultRecord("g", true), recResult)
	if err := p.finish(); err != nil {
		t.Fatal(err)
	}
	done := c.got[1].Payload.(events.ToolCallPayload)
	if done.CallID != "g" || done.Name != "Grep" || done.Status != "failed" {
		t.Fatalf("payload=%+v", done)
	}
	assertNoPrivate(t, c.json(t))
}

// An allowed call without a result is not a failure; a result without a
// tracked start is ignored when nothing was skipped.
func TestUnmatchedAllowedCallsAreHarmless(t *testing.T) {
	p, c := newCollected()
	feed(p, recReadTU, toolResultRecord("unknown", false), recResult)
	if err := p.finish(); err != nil {
		t.Fatal(err)
	}
	if got := c.types(); !equalTypes(got, []events.Type{events.ToolCallStarted, events.Status}) {
		t.Fatalf("events=%v", got)
	}
}

func TestDuplicateToolIDFailsClosed(t *testing.T) {
	p, _ := newCollected()
	feed(p, toolUseRecord("d", "Read", "x"), toolUseRecord("d", "Read", "y"), recResult)
	requireStreamKind(t, p, "grok_result")
}

// The table of pending calls is bounded, and a full table fails closed.
func TestToolTableIsBoundedAndFailsClosed(t *testing.T) {
	p, _ := newCollected()
	for i := range maxTrackedTools + 10 {
		feed(p, toolUseRecord("id"+strconv.Itoa(i), "Read", "x"))
	}
	if len(p.tools) > maxTrackedTools {
		t.Fatalf("tools=%d", len(p.tools))
	}
	requireStreamKind(t, p, "grok_result")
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
