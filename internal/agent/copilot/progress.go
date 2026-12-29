package copilot

import (
	"bytes"
	"context"
	"encoding/json"
	"regexp"
	"strings"

	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/agent/cliproc"
	"github.com/Neuvelia/tarmind/internal/domain/events"
)

// progress is a bounded private JSONL parser. Provider records, tool arguments
// and results and stderr never leave it: it projects only a fixed set of public
// fields into normalized events and keeps the validated final result.
//
// ASSUMED(spike): the record shapes below follow the session events of the
// Copilot SDK, not a run of the real CLI with --output-format json:
//
//	{"type":"session.start","data":{"sessionId":..,"selectedModel":..}}
//	{"type":"user.message","data":{"content":"<task echo>"}}                       (ignored)
//	{"type":"assistant.reasoning","data":{"content":..}}                           (ignored)
//	{"type":"assistant.message_delta","data":{"deltaContent":..}}                  (ignored)
//	{"type":"assistant.message","data":{"content":"<text>","toolRequests":[..]}}
//	{"type":"tool.execution_start","data":{"toolCallId":..,"toolName":..,"arguments":{..}}}
//	{"type":"tool.execution_complete","data":{"toolCallId":..,"success":true,"result":..,"error":{"code":..}}}
//	{"type":"assistant.usage","data":{..}}                                         (ignored)
//	{"type":"session.error","data":{"errorType":..,"message":..}}
//	{"type":"session.idle","data":{}}                                              (terminal)
//
// Every assistant.message is a complete message, so the final assistant message
// is simply the last one; deltas are not needed and are never read. Tool
// records, a user message and session.start end the candidate, so only a
// message after the last tool call can be the result. session.idle is the
// terminal record: the result is parsed there.
//
// A record larger than maxRecord is skipped without being buffered; only its
// first bytes are read to learn its type. A skipped record could have been a
// later assistant message, so it spoils the current candidate until another
// assistant message replaces it; an oversized session.idle leaves no terminal
// record and fails closed in finish. A skipped record that may have started a
// tool call (its type is tool.execution_start or cannot be read) fails the run
// closed with copilot_permissions at the end of the stream, because nothing
// then shows that only allowed tools ran. An unparseable or duplicate-key
// record has no readable type and is treated so. Any skipped record after the
// terminal record is rejected as ambiguous.
type progress struct {
	workspaces Workspaces
	root       string
	normalized func(events.Type, events.Payload)
	cancel     context.CancelFunc
	pending    []byte
	draining   bool
	flushed    bool
	tools      toolTable
	final      message
	terminal   bool // session.idle was read
	result     *agent.AgentExecutionOutput
	failed     bool // session.error was read
	err        error
}

// message is the candidate final assistant message.
type message struct {
	text   string
	set    bool // an assistant message (or a record that may have been one) is the latest
	broken bool // the latest such record was skipped or its content was not a string
}

func (m *message) reset() { *m = message{} }

// spoil marks the candidate unusable: a record that may have replaced it was
// lost or malformed.
func (m *message) spoil() { *m = message{set: true, broken: true} }

func newProgress(workspaces Workspaces, root string, normalized func(events.Type, events.Payload), cancel context.CancelFunc) *progress {
	return &progress{workspaces: workspaces, root: root, normalized: normalized, cancel: cancel, tools: toolTable{calls: map[string]toolUse{}}}
}

// Write splits the stream into lines. It always reports the full length so the
// child is never stopped by a slow or rejecting parser.
func (p *progress) Write(data []byte) (int, error) {
	n := len(data)
	for len(data) > 0 && p.err == nil {
		line, rest, found := bytes.Cut(data, []byte{'\n'})
		p.accumulate(line)
		if !found {
			break
		}
		p.endLine()
		data = rest
	}
	return n, nil
}

func (p *progress) accumulate(line []byte) {
	if !p.draining && len(p.pending)+len(line) > maxRecord {
		head := recordHead(p.pending, line)
		p.pending = p.pending[:0]
		p.draining = true
		p.skipped("oversized record after the terminal record is ambiguous", leadingType(head))
	}
	if !p.draining {
		p.pending = append(p.pending, line...)
	}
}

func (p *progress) endLine() {
	if !p.draining {
		p.record(p.pending)
	}
	// Reuse the buffer: record copies everything it keeps.
	p.pending = p.pending[:0]
	p.draining = false
}

// skipped handles a record that cannot be used (oversized, unparseable or not
// one unambiguous JSON object); kind is its type when it is known from the
// record's leading bytes, else "". After the terminal record it is ambiguous
// and is rejected. Before it, it spoils the candidate final message and makes
// the next unmatched tool completion fail closed. A skipped record that may
// have started a tool call (a tool.execution_start, or a record of unknown
// type) leaves no proof that only allowed tools ran, so the run fails closed
// with copilot_permissions when the stream ends.
func (p *progress) skipped(afterTerminal, kind string) {
	if p.terminal {
		p.reject(fail("result", afterTerminal, nil))
		return
	}
	p.tools.dropped = true
	if kind == "" || kind == "tool.execution_start" {
		p.tools.unprovable = true
	}
	p.final.spoil()
}

func (p *progress) reject(err error) {
	if p.err != nil {
		return
	}
	p.err = err
	if p.cancel != nil {
		p.cancel()
	}
}

// flush handles an unterminated last record and then requires every denied tool
// call to have ended in an explicit rejection. It is idempotent.
func (p *progress) flush(cancelled bool) {
	if p.flushed {
		return
	}
	p.flushed = true
	if len(p.pending) > 0 && !p.draining && p.err == nil {
		p.record(p.pending)
	}
	p.pending = nil
	if cancelled {
		// A call still pending because the run was cancelled must not mask the
		// cancellation; finish still refuses it if the run is read as complete.
		return
	}
	if p.err == nil {
		p.requireAllowedTools()
	}
}

// requireAllowedTools fails when the stream ended without proof that only
// allowed tools ran: a denied call never ended in an explicit rejection, or a
// skipped record may have started one.
func (p *progress) requireAllowedTools() {
	switch {
	case p.tools.deniedPending():
		p.reject(errDeniedPending())
	case p.tools.unprovable:
		p.reject(fail("permissions", "a skipped record may have started a tool call outside the adapter's allowlist; details withheld", nil))
	}
}

func errDeniedPending() error {
	return fail("permissions", "a tool denied by the adapter's flags has no explicit rejection; details withheld", nil)
}

// finish requires a valid result once the stream has ended.
func (p *progress) finish() error {
	p.flush(false)
	if p.err == nil {
		p.requireAllowedTools()
	}
	switch {
	case p.err != nil:
		return p.err
	case p.failed:
		return fail("result", "Copilot CLI reported a session error; details withheld", nil)
	case p.result == nil:
		return fail("result", "missing or oversized terminal record (session.idle) or final message", nil)
	}
	return nil
}

// trailerTypes may follow the terminal record without making it ambiguous.
// ASSUMED(spike): usage and shutdown records can arrive after session.idle.
var trailerTypes = map[string]bool{"assistant.usage": true, "session.shutdown": true}

func (p *progress) record(line []byte) {
	if len(bytes.TrimSpace(line)) == 0 {
		return
	}
	// A map, not a struct: field names must match exactly ("Type" is not "type").
	var record map[string]json.RawMessage
	if cliproc.UniqueJSON(line) != nil || json.Unmarshal(line, &record) != nil || record == nil {
		p.skipped("unparseable record after the terminal record is ambiguous", "")
		return
	}
	kind := text(record["type"])
	if p.terminal && !trailerTypes[kind] {
		p.reject(fail("result", "record after the terminal record is ambiguous", nil))
		return
	}
	p.dispatch(kind, object(record["data"]))
}

func (p *progress) dispatch(kind string, data map[string]json.RawMessage) {
	switch kind {
	case "session.start":
		p.final.reset()
		p.emit(events.Status, events.StatusPayload{Code: "session_started"})
	case "user.message":
		p.final.reset()
	case "assistant.message":
		p.message(data)
	case "tool.execution_start":
		p.final.reset()
		p.toolStarted(data)
	case "tool.execution_complete":
		p.final.reset()
		p.toolFinished(data)
	case "session.error":
		// Noted, not cancelled: the process exit that follows is read first.
		// The provider's error text is never read.
		p.failed = true
	case "session.idle":
		p.finalResult()
	}
}

// emit forwards one normalized event. Text is passed whole, as the Codex
// adapter does: the runtime redacts it and splits it into bounded events, so
// validating its size here would drop every long assistant message. Every other
// payload is validated first and skipped when invalid.
func (p *progress) emit(kind events.Type, payload events.Payload) {
	if p.normalized == nil {
		return
	}
	if kind == events.TextDelta || (events.Event{Type: kind, Payload: payload}).Validate() == nil {
		p.normalized(kind, payload)
	}
}

// message handles a complete assistant message, which becomes the candidate
// final message. A message without text (only tool requests) clears it; a
// content that is present but not a string spoils it.
func (p *progress) message(data map[string]json.RawMessage) {
	raw := data["content"]
	content := text(raw)
	if content == "" {
		if len(raw) > 0 && raw[0] != '"' && string(raw) != "null" {
			p.final.spoil()
			return
		}
		p.final.reset()
		return
	}
	p.emit(events.TextDelta, events.TextDeltaPayload{Text: content})
	p.final = message{text: content, set: true}
}

// finalResult handles session.idle: it records the single successful result.
// A duplicate terminal record or an invalid final message fails the invocation
// with a safe code and cancels the child. After a session.error it only marks
// the end of the stream; finish reports the failure.
func (p *progress) finalResult() {
	if p.terminal {
		p.reject(fail("result", "duplicate terminal record", nil))
		return
	}
	p.terminal = true
	if p.failed {
		return
	}
	if !p.final.set || p.final.broken || p.final.text == "" {
		p.reject(fail("result", "the final assistant message is missing, oversized or incomplete", nil))
		return
	}
	out, err := parseOutput(json.RawMessage(strings.TrimSpace(p.final.text)))
	if err != nil {
		p.reject(err)
		return
	}
	p.result = &out
	p.emit(events.Status, events.StatusPayload{Code: "turn_completed"})
}

// maxHead bounds the leading bytes of an oversized record that are kept to
// read its type.
const maxHead = 256

// leadingTypePattern reads the type of a record whose first key is "type".
var leadingTypePattern = regexp.MustCompile(`^\s*\{\s*"type"\s*:\s*"([a-z_.]{1,64})"`)

// recordHead returns the first maxHead bytes of a record split between the
// pending buffer and the current line, without retaining either.
func recordHead(pending, line []byte) []byte {
	head := make([]byte, 0, maxHead)
	head = append(head, pending[:min(len(pending), maxHead)]...)
	return append(head, line[:min(len(line), maxHead-len(head))]...)
}

// leadingType returns the type of a record when it is the record's first key,
// or "" when it cannot be read from the leading bytes.
// ASSUMED(spike): the CLI writes "type" as the first key of every record.
func leadingType(head []byte) string {
	match := leadingTypePattern.FindSubmatch(head)
	if match == nil {
		return ""
	}
	return string(match[1])
}

// object decodes a record's data field; anything but a JSON object yields an
// empty map, so every field reads as absent.
func object(raw json.RawMessage) map[string]json.RawMessage {
	var fields map[string]json.RawMessage
	if len(raw) == 0 || json.Unmarshal(raw, &fields) != nil || fields == nil {
		return map[string]json.RawMessage{}
	}
	return fields
}

// text returns a JSON string value or "" for any other type.
func text(raw json.RawMessage) string {
	var v string
	if len(raw) == 0 || raw[0] != '"' || json.Unmarshal(raw, &v) != nil {
		return ""
	}
	return v
}
