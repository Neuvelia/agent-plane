package opencode

import (
	"reflect"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/domain/events"
)

const testRoot = "/ws"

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

// requireStreamKind finishes the stream and requires an error of kind.
func requireStreamKind(t *testing.T, p *progress, kind agent.ErrorKind) {
	t.Helper()
	_, err := p.finish()
	requireKind(t, err, kind)
}

// roadmap: F1.2g-AC6
func TestPrivateRecordsNeverProjected(t *testing.T) {
	p, c := newCollected()
	feed(p,
		recStart, recReasoning, recReadTU,
		`{"type":"text","part":{"type":"text"}}`,
		`{"type":"Text","part":{"type":"text","text":"PRIVATE_ALIAS"}}`,
		`{"type":"step_finish","part":{"reason":"tool-calls","tokens":{"input":1}}}`,
		`{"type":"error","error":{"name":"PRIVATE_NAME","data":{"message":"PRIVATE_ERROR"}}}`,
		`{"type":"session","PRIVATE_FIELD":"PRIVATE_VALUE"}`,
		toolRecord("c_grep", "grep", "error", "/secret/PRIVATE_PATH"),
		recStart, recText, recAnswer, recResult)
	_, err := p.finish()
	requireKind(t, err, "opencode_result") // the error record fails the run
	want := []events.Type{events.Status, events.ToolCallStarted, events.ToolCallFinished, events.ToolCallStarted, events.ToolCallFinished, events.TextDelta, events.TextDelta, events.Status}
	if got := c.types(); !reflect.DeepEqual(got, want) {
		t.Fatalf("events=%v", got)
	}
	assertNoPrivate(t, c.json(t))
}

// A failed allowed tool is projected as failed without its contents.
func TestFailedToolIsReportedAsFailed(t *testing.T) {
	p, c := newCollected()
	feed(p, recStart, toolRecord("g", "grep", "error", "x"), recResult, recStart, recAnswer, recResult)
	if _, err := p.finish(); err != nil {
		t.Fatal(err)
	}
	done := c.got[2].Payload.(events.ToolCallPayload)
	if done.CallID != "g" || done.Name != "grep" || done.Status != "failed" {
		t.Fatalf("payload=%+v", done)
	}
	assertNoPrivate(t, c.json(t))
}

// A tool record with an invalid call id is classified but not projected.
func TestInvalidCallIDIsNotProjected(t *testing.T) {
	p, c := newCollected()
	feed(p, recStart, toolRecord(strings.Repeat("x", maxCallIDLength+1), "read", "completed", ""), recResult, recStart, recAnswer, recResult)
	if _, err := p.finish(); err != nil {
		t.Fatal(err)
	}
	if got := c.types(); !reflect.DeepEqual(got, []events.Type{events.Status, events.TextDelta, events.Status}) {
		t.Fatalf("events=%v", got)
	}
}

// roadmap: F1.2g-AC7
// An oversized optional record is skipped without buffering; the run still
// succeeds when the stream proves only allowed tools ran.
func TestOversizedOptionalRecordIsSkipped(t *testing.T) {
	big := strings.Repeat("y", maxRecord+10)
	for name, record := range map[string]string{
		"reasoning":   `{"type":"reasoning","part":{"type":"reasoning","text":"` + big + `"}}`,
		"read output": `{"type":"tool_use","part":{"type":"tool","callID":"r","tool":"read","state":{"status":"completed","output":"` + big + `"}}}`,
	} {
		t.Run(name, func(t *testing.T) {
			p, c := newCollected()
			feed(p, recStart, record, recResult, recStart, recAnswer, recResult)
			out, err := p.finish()
			if err != nil || out.Summary != "done" {
				t.Fatalf("out=%+v err=%v", out, err)
			}
			if len(p.pending) > 0 || cap(p.head) > 2*headLimit {
				t.Fatalf("oversized record was buffered: pending=%d head=%d", len(p.pending), cap(p.head))
			}
			assertNoPrivate(t, c.json(t))
		})
	}
}

// roadmap: F1.2g-AC7
// An oversized record that could hide a denied tool call, or that cannot be
// classified, fails closed; an oversized text record spoils the result.
func TestOversizedRecordThatCouldHideADeniedToolFailsClosed(t *testing.T) {
	big := strings.Repeat("y", maxRecord+10)
	cases := map[string]struct {
		record string
		kind   agent.ErrorKind
	}{
		"shell output":        {`{"type":"tool_use","part":{"type":"tool","callID":"s","tool":"bash","state":{"status":"completed","output":"` + big + `"}}}`, "opencode_config"},
		"unknown tool":        {`{"type":"tool_use","part":{"type":"tool","callID":"m","tool":"mcp_x","state":{"output":"` + big + `"}}}`, "opencode_config"},
		"tool name too late":  {`{"type":"tool_use","part":{"state":{"output":"` + big + `"},"tool":"read"}}`, "opencode_config"},
		"type not first":      {`{"part":{"tool":"read","output":"` + big + `"},"type":"tool_use"}`, "opencode_result"},
		"unknown record kind": {`{"type":"session_update","data":"` + big + `"}`, "opencode_result"},
		"final text":          {`{"type":"text","part":{"type":"text","text":"` + big + `"}}`, "opencode_result"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			p, _ := newCollected()
			if name == "final text" {
				feed(p, recStart, c.record, recResult)
			} else {
				feed(p, recStart, c.record, recResult, recStart, recAnswer, recResult)
			}
			requireStreamKind(t, p, c.kind)
		})
	}
}

// An oversized last line without a newline is classified as well.
func TestUnterminatedOversizedRecordIsClassified(t *testing.T) {
	p, _ := newCollected()
	feed(p, recStart, recAnswer, recResult)
	_, _ = p.Write([]byte(`{"type":"tool_use","part":{"tool":"bash","state":{"output":"` + strings.Repeat("y", maxRecord+10)))
	requireStreamKind(t, p, "opencode_config")
}

// roadmap: F1.2g-AC6
// A shell call that started and never completed fails closed (the allowlist
// treats any status other than error as run).
func TestStartedShellCallWithoutCompletionFailsClosed(t *testing.T) {
	for _, status := range []string{"pending", "running", ""} {
		p, _ := newCollected()
		feed(p, recStart, toolRecord("s", "bash", status, ""))
		requireStreamKind(t, p, "opencode_config")
	}
}

func TestModelErrorIsNoted(t *testing.T) {
	p, c := newCollected()
	feed(p, recModelError)
	if !p.modelFailure || p.failed || len(c.got) != 0 {
		t.Fatalf("model=%v failed=%v events=%v", p.modelFailure, p.failed, c.got)
	}
}
