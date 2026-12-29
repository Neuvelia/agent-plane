package grok

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"

	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/agent/cliproc"
	"github.com/Neuvelia/tarmind/internal/domain/events"
)

// maxTrackedTools bounds the table of tool calls awaiting a result.
const maxTrackedTools = 1024

// maxToolIDLength bounds a tool call identifier.
const maxToolIDLength = 128

// fileTools are the allowed tools whose successful result is projected as a
// reported file change; the value is the input field that carries the path.
// ASSUMED(spike): tool_use inputs name the path in these fields.
var fileTools = map[string]string{"Edit": "file_path", "Write": "file_path"}

const (
	statusRunning = "in_progress"
	statusDone    = "completed"
	statusFailed  = "failed"
)

// turnLimitSubtype is the result subtype of a run stopped by --max-turns.
// ASSUMED(spike): the CLI reports it like this instead of a distinct exit code.
const turnLimitSubtype = "error_max_turns"

// toolUse is the only data kept between a tool_use block and its result: the
// tool name and, for file tools, a confirmed workspace-relative path.
type toolUse struct{ name, path string }

// progress is a bounded private stream-json (JSONL) parser. Provider records,
// reasoning, tool inputs/results and stderr never leave it: it projects only a
// fixed set of public fields into normalized events and keeps the validated
// final result.
//
// ASSUMED(spike): the record shapes below, taken from the F1.2e plan, which
// expects Grok Build's headless stream to match Claude Code's:
//
//	{"type":"system","subtype":"init",...}
//	{"type":"assistant","message":{"id":..,"content":[{"type":"text","text":..},
//	    {"type":"thinking",..},{"type":"tool_use","id":..,"name":..,"input":{..}}]}}
//	{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":..,"is_error":false,"content":..}]}}
//	{"type":"result","subtype":"success"|"error_max_turns"|..,"is_error":false,"structured_output":{..}}
//
// Tools: only the allowlist of `--tools` may appear. A tool_use of any other
// name (Bash, a web tool, an MCP tool, an unreadable name) means the allowlist
// was not honoured: grok_permissions, at once, cancelling the child. The stream
// cannot tell a rejected call from one that ran and failed, so the request alone
// fails the run.
//
// A record larger than maxRecord is skipped without being buffered. Because a
// skipped record can never become the result, an oversized `result` leaves no
// result and fails closed in finish. An oversized user record (a large tool
// result) is harmless. Any other skipped or unparseable record may have hidden
// a tool_use: the next tool_result that matches no tracked call fails at once,
// and the run fails as grok_permissions at the end in any case, since nothing
// proves only allowed tools ran. Any record after a valid result is rejected as
// ambiguous.
type progress struct {
	workspaces Workspaces
	root       string
	normalized func(events.Type, events.Payload)
	cancel     context.CancelFunc
	pending    []byte
	draining   bool
	flushed    bool
	dropped    bool // a record that may have held a tool_use was skipped
	tools      map[string]toolUse
	result     *agent.AgentExecutionOutput
	err        error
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
		// Only the head of the line is inspected: the record is not buffered.
		user := isUserRecordHead(append(p.pending[:min(len(p.pending), len(userRecordHead)+8)], line[:min(len(line), len(userRecordHead)+8)]...))
		p.pending = p.pending[:0]
		p.draining = true
		if user && p.result == nil {
			return
		}
		p.skipped("oversized record after the final result is ambiguous")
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

// userRecordHead starts an oversized record that cannot hold a tool_use: tool
// calls live in assistant records, tool results (typically a large Read) in
// user records.
// ASSUMED(spike): the CLI writes `type` as the first key, without spaces.
const userRecordHead = `{"type":"user"`

// isUserRecordHead reports whether head, the first bytes of a record, starts a
// user record.
func isUserRecordHead(head []byte) bool {
	return bytes.HasPrefix(bytes.TrimLeft(head, " \t\r"), []byte(userRecordHead))
}

// skipped handles a record that cannot be used (oversized and not a user
// record, unparseable, or not one unambiguous JSON object). After a valid
// result it is ambiguous and is rejected; before it, it may have hidden a
// tool_use of a tool outside the allowlist, which finish refuses.
func (p *progress) skipped(afterResult string) {
	if p.result != nil {
		p.reject(fail("result", afterResult, nil))
		return
	}
	p.dropped = true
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

// flush reads an unterminated last record. It is idempotent.
func (p *progress) flush() {
	if p.flushed {
		return
	}
	p.flushed = true
	if len(p.pending) > 0 && !p.draining && p.err == nil {
		p.record(p.pending)
	}
	p.pending = nil
}

// finish requires a valid result once the stream has ended.
func (p *progress) finish() error {
	p.flush()
	if p.err != nil {
		return p.err
	}
	if p.result == nil {
		// A skipped record may have been the result; the run fails either way.
		return fail("result", "missing, malformed or oversized final result record", nil)
	}
	if p.dropped {
		// Nothing proves the skipped record held only allowed tools.
		return fail("permissions", "a skipped record may have hidden a tool call outside the allowlist; details withheld", nil)
	}
	return nil
}

func (p *progress) record(line []byte) {
	if len(bytes.TrimSpace(line)) == 0 {
		return
	}
	var record map[string]json.RawMessage
	if cliproc.UniqueJSON(line) != nil || json.Unmarshal(line, &record) != nil || record == nil {
		p.skipped("unparseable record after the final result is ambiguous")
		return
	}
	if p.result != nil {
		p.reject(fail("result", "record after the final result is ambiguous", nil))
		return
	}
	p.dispatch(record)
}

// dispatch routes one parsed record by its type; unknown types are private.
func (p *progress) dispatch(record map[string]json.RawMessage) {
	switch text(record["type"]) {
	case "system":
		if text(record["subtype"]) == "init" {
			p.emit(events.Status, events.StatusPayload{Code: "session_started"})
		}
	case "assistant":
		p.assistant(record["message"])
	case "user":
		p.user(record["message"])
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
		switch text(block["type"]) {
		case "text":
			if public := text(block["text"]); public != "" {
				p.emit(events.TextDelta, events.TextDeltaPayload{SourceID: text(message["id"]), Text: public})
			}
		case "tool_use":
			p.toolStarted(block)
		}
		// thinking and every other block type are private and skipped.
	}
}

func (p *progress) user(raw json.RawMessage) {
	_, blocks := messageBlocks(raw)
	for _, block := range blocks {
		if text(block["type"]) == "tool_result" {
			p.toolFinished(block)
		}
	}
}

// toolStarted handles a tool_use block. Inputs are read only for the
// confirmed path of a file tool.
func (p *progress) toolStarted(block map[string]json.RawMessage) {
	id, name := text(block["id"]), text(block["name"])
	if !slices.Contains(allowedTools, name) {
		p.reject(fail("permissions", "a tool outside the file-tools allowlist was requested; details withheld", nil))
		return
	}
	if id == "" || len(id) > maxToolIDLength {
		// An allowed tool that cannot be tracked is only not projected.
		return
	}
	if _, seen := p.tools[id]; seen {
		p.reject(fail("result", "duplicate tool call identifier; details withheld", nil))
		return
	}
	if len(p.tools) >= maxTrackedTools {
		// An untracked call's result could not be matched, so fail closed.
		p.reject(fail("result", "too many unfinished tool calls; details withheld", nil))
		return
	}
	tool := toolUse{name: name}
	if field, ok := fileTools[name]; ok {
		tool.path = p.reportedPath(block["input"], field)
	} else {
		p.emit(events.ToolCallStarted, events.ToolCallPayload{CallID: id, Name: name, Status: statusRunning})
	}
	p.tools[id] = tool
}

// toolFinished handles a tool_result block. A result that matches no tracked
// call is ignored, unless a record that may have held its tool_use was dropped:
// then it could belong to a tool outside the allowlist, and fails closed.
func (p *progress) toolFinished(block map[string]json.RawMessage) {
	id := text(block["tool_use_id"])
	tool, ok := p.tools[id]
	if !ok {
		if p.dropped {
			p.reject(fail("permissions", "a tool result could not be matched to a tracked call; details withheld", nil))
		}
		return
	}
	delete(p.tools, id)
	status := statusDone
	if flagSet(block["is_error"]) {
		status = statusFailed
	}
	if _, isFile := fileTools[tool.name]; isFile {
		p.fileChanged(tool, status)
		return
	}
	p.emit(events.ToolCallFinished, events.ToolCallPayload{CallID: id, Name: tool.name, Status: status})
}

// fileChanged projects a successful file-tool result. The action is always
// "update" because the real kind is not reliably known; Git evidence decides.
func (p *progress) fileChanged(tool toolUse, status string) {
	if status == statusDone && tool.path != "" {
		p.emit(events.FileChanged, events.FileChangedPayload{Path: tool.path, Action: "update", Provenance: "reported"})
	}
}

// reportedPath extracts the tool's target path and keeps it only when it is
// confirmed to lie inside the workspace.
func (p *progress) reportedPath(rawInput json.RawMessage, field string) string {
	var input map[string]json.RawMessage
	if json.Unmarshal(rawInput, &input) != nil {
		return ""
	}
	reported := text(input[field])
	if reported == "" {
		return ""
	}
	rel, ok := cliproc.WorkspaceRelative(p.workspaces, p.root, reported)
	if !ok {
		return ""
	}
	return rel
}

// finalResult records the single successful result. The turn-limit subtype is
// its own code; any other failure subtype, an error flag, a duplicate or an
// invalid structured output fails the invocation with grok_result. The
// provider's message is never read.
func (p *progress) finalResult(record map[string]json.RawMessage) {
	subtype := text(record["subtype"])
	switch {
	case subtype == turnLimitSubtype:
		p.reject(fail("turn_limit", "Grok Build reached its turn limit; details withheld", nil))
		return
	case subtype != "success" || flagSet(record["is_error"]):
		p.reject(fail("result", "Grok Build reported execution failure; details withheld", nil))
		return
	}
	out, err := parseOutput(record["structured_output"])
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
