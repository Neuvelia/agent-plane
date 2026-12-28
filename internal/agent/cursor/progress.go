package cursor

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

// maxTrackedTools bounds the table of tool calls awaiting a result.
const maxTrackedTools = 1024

var toolNamePattern = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,64}$`)

// fileTools are the tool kinds whose successful completion is projected as a
// reported file change. The kind is the key of the tool_call record without its
// "ToolCall" suffix.
// ASSUMED(spike): `writeToolCall` and `editToolCall` carry the target in
// args.path.
var fileTools = map[string]bool{"write": true, "edit": true}

// allowedTools are the tool kinds the private permission file is expected to
// let run: the file tools its `Read(**)` and `Write(**)` rules cover. Every
// other kind (`shell`, `mcp`, or one this adapter does not know) is denied, an
// allowlist rather than a denylist so that an unknown command-running kind
// fails closed. A denied call is cursor_permissions unless it completes with an
// explicit rejection: a completion with any other result (including `error`
// and `failure`, which may be a command that ran and failed), and a call that
// started and never completed, both count as executed.
// ASSUMED(spike): the exact kind names (record keys `<kind>ToolCall`) of the
// Cursor file tools, and that a denied call completes with a result holding
// `rejected`. A real file tool missing here fails runs closed until the spike
// adds it; never add a kind that can run commands or reach the network.
var allowedTools = map[string]bool{
	"read": true, "write": true, "edit": true, "delete": true,
	"grep": true, "glob": true, "ls": true,
}

// denied reports whether a tool kind is outside the permission file's allow
// list.
func denied(name string) bool { return !allowedTools[name] }

// failedResultKeys mark a tool result that did not succeed.
// ASSUMED(spike): a tool call result is an object with one of these keys on
// failure and `success` otherwise.
var failedResultKeys = []string{"error", "rejected", "failure"}

const toolCallSuffix = "ToolCall"

const (
	statusRunning = "in_progress"
	statusDone    = "completed"
	statusFailed  = "failed"
)

// toolUse is the only data kept between a started tool_call and its completion:
// the tool kind and, for file tools, a confirmed workspace-relative path.
type toolUse struct{ name, path string }

// progress is a bounded private stream-json (JSONL) parser. Provider records,
// tool arguments and results and stderr never leave it: it projects only a
// fixed set of public fields into normalized events and keeps the validated
// final result.
//
// ASSUMED(spike): the record shapes below, from the F1.2d plan and forum
// reports, not from a run of the real CLI:
//
//	{"type":"system","subtype":"init",...}
//	{"type":"user","message":{...}}                       (echo of the task; ignored)
//	{"type":"assistant","message":{"content":[{"type":"text","text":..}]}}
//	{"type":"tool_call","subtype":"started","call_id":..,"tool_call":{"writeToolCall":{"args":{"path":..}}}}
//	{"type":"tool_call","subtype":"completed","call_id":..,"tool_call":{"writeToolCall":{"args":{..},"result":{"success":{..}}}}}
//	{"type":"result","subtype":"success","is_error":false,"result":"<final assistant message>"}
//
// Known quirks to confirm: the result record is missing when a run fails, and a
// completed record can be lost after a reconnect (the call then stays started,
// which is not a failure for an allowed kind; a denied kind left started fails
// closed with cursor_permissions, since only a rejection proves it did not run).
//
// A record larger than maxRecord is skipped without being buffered. Because a
// skipped record can never be the result, an oversized `result` leaves no
// result and fails closed in finish; an oversized record after a valid result
// is rejected as ambiguous, as is an unparseable or duplicate-key record.
type progress struct {
	workspaces Workspaces
	root       string
	normalized func(events.Type, events.Payload)
	cancel     context.CancelFunc
	pending    []byte
	draining   bool
	tools      map[string]toolUse
	// dropped is set once a tool record could not be tracked (invalid id,
	// full table or oversized): a later completion without a tracked start is
	// then ambiguous.
	dropped bool
	result  *agent.AgentExecutionOutput
	err     error
}

func newProgress(workspaces Workspaces, root string, normalized func(events.Type, events.Payload), cancel context.CancelFunc) *progress {
	return &progress{workspaces: workspaces, root: root, normalized: normalized, cancel: cancel, tools: map[string]toolUse{}}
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
		p.pending = p.pending[:0]
		p.draining = true
		p.skipOversized()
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

func (p *progress) skipOversized() {
	p.dropped = true
	if p.result != nil {
		p.reject(fail("result", "oversized record after the final result is ambiguous", nil))
	}
}

// unparseable skips a record that is not one unambiguous JSON object. After a
// valid result it is as ambiguous as an oversized record and is rejected.
func (p *progress) unparseable() {
	if p.result != nil {
		p.reject(fail("result", "unparseable record after the final result is ambiguous", nil))
	}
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

// finish flushes an unterminated last record and requires a valid result.
func (p *progress) finish() error {
	if len(p.pending) > 0 && !p.draining && p.err == nil {
		p.record(p.pending)
	}
	p.pending = nil
	if p.err != nil {
		return p.err
	}
	if p.deniedPending() {
		return fail("permissions", "a denied tool call started and never completed with a rejection; details withheld", nil)
	}
	if p.result == nil {
		return fail("result", "missing or oversized final result record (the CLI omits it when a run fails)", nil)
	}
	return nil
}

func (p *progress) record(line []byte) {
	if len(bytes.TrimSpace(line)) == 0 {
		return
	}
	var record map[string]json.RawMessage
	if cliproc.UniqueJSON(line) != nil || json.Unmarshal(line, &record) != nil || record == nil {
		p.unparseable()
		return
	}
	switch text(record["type"]) {
	case "system":
		if text(record["subtype"]) == "init" {
			p.emit(events.Status, events.StatusPayload{Code: "session_started"})
		}
	case "assistant":
		p.assistant(record["message"])
	case "tool_call":
		p.toolCall(record)
	case "result":
		p.finalResult(record)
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

func (p *progress) assistant(raw json.RawMessage) {
	message, blocks := messageBlocks(raw)
	for _, block := range blocks {
		if text(block["type"]) != "text" {
			continue
		}
		if public := text(block["text"]); public != "" {
			p.emit(events.TextDelta, events.TextDeltaPayload{SourceID: text(message["id"]), Text: public})
		}
	}
}

// toolCall handles one started or completed tool_call record. Arguments and
// results are read only for the confirmed path and the success flag. A record
// that cannot be tracked is never ignored silently: a denied kind fails the
// run, any other kind marks the stream as having dropped a tool record.
func (p *progress) toolCall(record map[string]json.RawMessage) {
	id := text(record["call_id"])
	name, call, ok := toolCallBody(record["tool_call"])
	if !ok {
		return
	}
	subtype := text(record["subtype"])
	if id == "" || len(id) > 128 {
		p.untrackable(name, subtype, call)
		return
	}
	switch subtype {
	case "started":
		p.toolStarted(id, name, call)
	case "completed":
		p.toolFinished(id, name, call)
	}
}

// untrackable handles a tool record without a usable call id. A denied kind
// fails unless it is an explicit rejection; anything else is remembered as
// dropped.
func (p *progress) untrackable(name, subtype string, call map[string]json.RawMessage) {
	switch {
	case denied(name) && (subtype != "completed" || !callRejected(call["result"])):
		p.reject(fail("permissions", "a denied tool record without a usable call id; details withheld", nil))
	case subtype == "started" || subtype == "completed":
		p.dropped = true
	}
}

// deniedPending reports whether a denied-kind call is still started. Only an
// explicit rejection proves a denied call did not run, so one left unfinished
// fails closed whether or not a record was dropped.
func (p *progress) deniedPending() bool {
	for _, tool := range p.tools {
		if denied(tool.name) {
			return true
		}
	}
	return false
}

// toolCallBody returns the tool kind and body of a tool_call object, which
// must hold exactly one `<kind>ToolCall` entry.
func toolCallBody(raw json.RawMessage) (string, map[string]json.RawMessage, bool) {
	var entries map[string]json.RawMessage
	if json.Unmarshal(raw, &entries) != nil || len(entries) != 1 {
		return "", nil, false
	}
	for key, value := range entries {
		name := strings.TrimSuffix(key, toolCallSuffix)
		if name == key || !toolNamePattern.MatchString(name) {
			return "", nil, false
		}
		// A body that is not an object stays a (nil) body so a denied kind
		// cannot hide behind a malformed record.
		var body map[string]json.RawMessage
		_ = json.Unmarshal(value, &body)
		return name, body, true
	}
	return "", nil, false
}

// duplicateStart rejects a second started record for a tracked call id: a
// denied kind is a permission failure, anything else is ambiguous.
func (p *progress) duplicateStart(name string) {
	if denied(name) {
		p.reject(fail("permissions", "a denied tool call id was reused; details withheld", nil))
		return
	}
	p.reject(fail("result", "duplicate tool call id is ambiguous", nil))
}

func (p *progress) toolStarted(id, name string, call map[string]json.RawMessage) {
	if _, seen := p.tools[id]; seen {
		p.duplicateStart(name)
		return
	}
	if len(p.tools) >= maxTrackedTools {
		p.untrackable(name, "started", call)
		return
	}
	tool := toolUse{name: name}
	if fileTools[name] {
		tool.path = p.reportedPath(call["args"])
	}
	p.tools[id] = tool
	switch {
	case name == "shell":
		p.emit(events.CommandStarted, events.CommandPayload{CommandID: id, Status: statusRunning})
	case !fileTools[name]:
		p.emit(events.ToolCallStarted, events.ToolCallPayload{CallID: id, Name: name, Status: statusRunning})
	}
}

func (p *progress) toolFinished(id, name string, call map[string]json.RawMessage) {
	status := statusDone
	if callFailed(call["result"]) {
		status = statusFailed
	}
	if denied(name) && !callRejected(call["result"]) {
		// Only an explicit rejection proves the call never ran; a failure or
		// error may be a command that ran and failed.
		p.reject(fail("permissions", "a tool denied by the private permission file ran; details withheld", nil))
		return
	}
	tool, ok := p.tools[id]
	if !ok {
		if p.dropped {
			p.reject(fail("result", "tool completion without a tracked start after a dropped record is ambiguous", nil))
		}
		return
	}
	delete(p.tools, id)
	if tool.path == "" && fileTools[name] {
		tool.path = p.reportedPath(call["args"])
	}
	switch {
	case name == "shell":
		p.emit(events.CommandFinished, events.CommandPayload{CommandID: id, Status: status})
	case fileTools[name]:
		p.fileChanged(tool, status)
	default:
		p.emit(events.ToolCallFinished, events.ToolCallPayload{CallID: id, Name: name, Status: status})
	}
}

// callRejected reports whether a tool result is an explicit rejection, the only
// shape that shows a denied tool did not run.
// ASSUMED(spike): a denied call completes with a result holding `rejected`.
func callRejected(raw json.RawMessage) bool {
	var result map[string]json.RawMessage
	if json.Unmarshal(raw, &result) != nil {
		return false
	}
	_, ok := result["rejected"]
	return ok
}

// callFailed reports whether a tool result marks a failure. An absent or
// unreadable result is not a failure here; the denied-tool check treats it as
// executed.
func callFailed(raw json.RawMessage) bool {
	var result map[string]json.RawMessage
	if json.Unmarshal(raw, &result) != nil {
		return false
	}
	for _, key := range failedResultKeys {
		if _, ok := result[key]; ok {
			return true
		}
	}
	return false
}

// fileChanged projects a successful file-tool completion. The action is always
// "update" because the real kind is not reliably known; Git evidence decides.
func (p *progress) fileChanged(tool toolUse, status string) {
	if status == statusDone && tool.path != "" {
		p.emit(events.FileChanged, events.FileChangedPayload{Path: tool.path, Action: "update", Provenance: "reported"})
	}
}

// reportedPath extracts the tool's target path from its arguments and keeps it
// only when it is confirmed to lie inside the workspace.
func (p *progress) reportedPath(rawArgs json.RawMessage) string {
	var args map[string]json.RawMessage
	if json.Unmarshal(rawArgs, &args) != nil {
		return ""
	}
	reported := text(args["path"])
	if reported == "" {
		return ""
	}
	rel, ok := cliproc.WorkspaceRelative(p.workspaces, p.root, reported)
	if !ok {
		return ""
	}
	return rel
}

// finalResult records the single successful result. A failure subtype, an
// error flag, a duplicate or an invalid final message fails the invocation with
// a safe code; the provider's own error text is never read. The final assistant
// message is the `result` string and must be exactly one JSON object.
func (p *progress) finalResult(record map[string]json.RawMessage) {
	if p.result != nil {
		p.reject(fail("result", "duplicate final result record", nil))
		return
	}
	if text(record["subtype"]) != "success" || flagSet(record["is_error"]) {
		p.reject(fail("result", "Cursor CLI reported execution failure; details withheld", nil))
		return
	}
	out, err := parseOutput(json.RawMessage(strings.TrimSpace(text(record["result"]))))
	if err != nil {
		p.reject(err)
		return
	}
	p.result = &out
	p.emit(events.Status, events.StatusPayload{Code: "turn_completed"})
}

// messageBlocks returns the message object and its content blocks; a string
// content or any other shape yields no blocks.
func messageBlocks(raw json.RawMessage) (map[string]json.RawMessage, []map[string]json.RawMessage) {
	var message map[string]json.RawMessage
	if json.Unmarshal(raw, &message) != nil {
		return nil, nil
	}
	var blocks []map[string]json.RawMessage
	if json.Unmarshal(message["content"], &blocks) != nil {
		return message, nil
	}
	return message, blocks
}

// text returns a JSON string value or "" for any other type.
func text(raw json.RawMessage) string {
	var v string
	if len(raw) == 0 || raw[0] != '"' || json.Unmarshal(raw, &v) != nil {
		return ""
	}
	return v
}

// flagSet is true for JSON true; absent or false is false. Any non-boolean
// value is treated as set so ambiguity fails closed.
func flagSet(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return false
	}
	var v bool
	return json.Unmarshal(raw, &v) != nil || v
}
