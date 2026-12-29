package gemini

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

// maxToolIDLength bounds a tool call identifier.
const maxToolIDLength = 128

var toolNamePattern = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,64}$`)

// fileTools are the tool names whose successful completion is projected as a
// reported file change.
// ASSUMED(spike): `write_file` and `replace` carry the target in
// parameters.file_path (older versions: absolute_path).
var fileTools = map[string]bool{"write_file": true, "replace": true}

// pathKeys are the parameter names that may carry a file tool's target.
var pathKeys = []string{"file_path", "absolute_path"}

// shellTool is the command-running tool, projected as a command.
const shellTool = "run_shell_command"

// allowedSet holds the tool names the private settings allow (allowedTools).
// Every other name is denied: the check fails closed, so a tool the settings
// were assumed to hide (a renamed built-in, an MCP or extension tool, a name
// this package has never seen) cannot run unnoticed. A call of a denied tool
// that did not end in an explicit rejection means the settings were not
// honoured, which is gemini_permissions. A call that never received a result
// counts the same, because nothing shows it did not run.
var allowedSet = func() map[string]bool {
	set := make(map[string]bool, len(allowedTools))
	for _, name := range allowedTools {
		set[name] = true
	}
	return set
}()

// rejectedErrorTypes are the tool_result error types that show a call was
// refused before it ran.
// ASSUMED(spike): a call to an excluded or unregistered tool completes with
// status "error" and one of these error.type values (compared lower-case). Any
// other completion, including an "error" without a type or with a type such as
// an execution failure (a command that ran and failed), is not a rejection.
var rejectedErrorTypes = map[string]bool{"tool_not_registered": true, "policy_violation": true, "permission_denied": true}

const (
	statusRunning = "in_progress"
	statusDone    = "completed"
	statusFailed  = "failed"
)

// toolUse is the only data kept between a tool_use and its tool_result: the tool
// name and, for file tools, a confirmed workspace-relative path.
type toolUse struct{ name, path string }

// message accumulates the assistant message that may be the final result. The
// stream has no result text: the final assistant message is the concatenation of
// the assistant `message` chunks since the last tool call.
type message struct {
	text     []byte
	open     bool // a message is in progress; the next delta chunk continues it
	overflow bool // the text exceeded maxRecord
	broken   bool // a record inside the message was skipped
}

func (m *message) reset() { *m = message{text: m.text[:0]} }

// progress is a bounded private stream-json (JSONL) parser. Provider records,
// tool parameters and outputs and stderr never leave it: it projects only a
// fixed set of public fields into normalized events and keeps the validated
// final result.
//
// ASSUMED(spike): the record shapes below, from the F1.2c plan and the public
// headless-mode description, not from a run of the real CLI:
//
//	{"type":"init","session_id":..,"model":..}
//	{"type":"message","role":"user","content":"<task echo>"}                     (ignored)
//	{"type":"message","role":"assistant","content":"<text>","delta":true}
//	{"type":"tool_use","tool_name":"write_file","tool_id":..,"parameters":{"file_path":..}}
//	{"type":"tool_result","tool_id":..,"status":"success"|"error","output":..,"error":{"type":..}}
//	{"type":"error","severity":..,"message":..}                                  (ignored)
//	{"type":"result","status":"success"|"error","stats":{..}}
//
// The result record carries no text, so the final assistant message is rebuilt
// from the assistant chunks that follow the last tool call (see message). A
// non-delta assistant message is a complete message of its own.
//
// A record larger than maxRecord is skipped without being buffered. A skipped
// record cannot be the result, so an oversized `result` leaves no result and
// fails closed in finish; an oversized record after a valid result is rejected
// as ambiguous, as is an unparseable or duplicate-key record. A skipped record
// could also have been a tool_use of a denied tool whose result was skipped too
// or never sent, so finish accepts a result only when every oversized record
// can be the tool_result of a distinct tracked call that is still open
// (oversized <= open calls); otherwise the run fails with gemini_permissions.
// That fails a legitimate run with, for example, an oversized write_file call
// or an oversized assistant chunk between tool calls (fail closed). An
// unparseable record is not counted: a non-JSON line is more likely CLI noise,
// and a tool_use the CLI sent unparseable is a residual gap (spec, ADR-0054). A record skipped
// in the middle of an assistant message makes that message unusable as the
// result; a record skipped between messages (typically a huge tool_result)
// cannot be told apart from one that started a message and is not tracked.
type progress struct {
	workspaces Workspaces
	root       string
	normalized func(events.Type, events.Payload)
	cancel     context.CancelFunc
	pending    []byte
	draining   bool
	flushed    bool
	dropped    bool // a record that may have been a tool_use was dropped
	deferred   bool // a denied call was pending when the run was cancelled
	oversized  int  // records skipped for size before the result
	tools      map[string]toolUse
	final      message
	result     *agent.AgentExecutionOutput
	failed     bool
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
		p.pending = p.pending[:0]
		p.draining = true
		if p.result == nil {
			p.oversized++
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

// skipped handles a record that cannot be used (oversized, unparseable or not
// one unambiguous JSON object). After a valid result it is ambiguous and is
// rejected; inside an assistant message it spoils that message.
func (p *progress) skipped(afterResult string) {
	if p.result != nil {
		p.reject(fail("result", afterResult, nil))
		return
	}
	p.dropped = true
	if p.final.open {
		p.final.broken = true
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
		p.deferred = p.deniedPending()
		return
	}
	if p.err == nil && p.deniedPending() {
		p.reject(fail("permissions", "a tool denied by the private settings file has no explicit rejection; details withheld", nil))
	}
}

func (p *progress) deniedPending() bool {
	for _, tool := range p.tools {
		if isDenied(tool.name) {
			return true
		}
	}
	return false
}

// finish requires a valid result once the stream has ended.
func (p *progress) finish() error {
	p.flush(false)
	if p.err == nil && p.deferred {
		p.reject(fail("permissions", "a tool denied by the private settings file has no explicit rejection; details withheld", nil))
	}
	if p.err == nil && p.result != nil && p.oversized > len(p.tools) {
		p.reject(fail("permissions", "an oversized record could have hidden a tool call outside the private settings; details withheld", nil))
	}
	switch {
	case p.err != nil:
		return p.err
	case p.failed:
		return fail("result", "Gemini CLI reported execution failure; details withheld", nil)
	case p.result == nil:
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
		p.skipped("unparseable record after the final result is ambiguous")
		return
	}
	kind := text(record["type"])
	if p.result != nil && kind != "error" {
		p.reject(fail("result", "record after the final result is ambiguous", nil))
		return
	}
	p.dispatch(kind, record)
}

func (p *progress) dispatch(kind string, record map[string]json.RawMessage) {
	switch kind {
	case "init":
		p.final.reset()
		p.emit(events.Status, events.StatusPayload{Code: "session_started"})
	case "message":
		p.message(record)
	case "tool_use":
		p.toolStarted(record)
	case "tool_result":
		p.toolFinished(record)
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

// message handles a user or assistant message record. A user message is the
// task echo: it only ends the current assistant message.
func (p *progress) message(record map[string]json.RawMessage) {
	switch text(record["role"]) {
	case "user":
		p.final.reset()
	case "assistant":
		content := text(record["content"])
		if content == "" {
			if raw := record["content"]; len(raw) > 0 && raw[0] != '"' {
				// Present but not a string: the message cannot be trusted.
				p.final.open, p.final.broken = true, true
			}
			return
		}
		p.emit(events.TextDelta, events.TextDeltaPayload{Text: content})
		p.accumulateMessage(content, flagSet(record["delta"]))
	}
}

// accumulateMessage appends content to the assistant message in progress: a
// delta chunk continues an open message, anything else starts a new one.
func (p *progress) accumulateMessage(content string, delta bool) {
	if !delta || !p.final.open {
		p.final.reset()
		p.final.open = true
	}
	if p.final.broken || p.final.overflow {
		return
	}
	if len(p.final.text)+len(content) > maxRecord {
		p.final.overflow = true
		return
	}
	p.final.text = append(p.final.text, content...)
}

// toolID returns the validated tool call identifier of a tool_use or tool_result.
func toolID(record map[string]json.RawMessage) (string, bool) {
	id := text(record["tool_id"])
	return id, id != "" && len(id) <= maxToolIDLength
}

// toolStarted handles a tool_use record. Parameters are read only for the
// confirmed path of a file tool.
func (p *progress) toolStarted(record map[string]json.RawMessage) {
	p.final.reset()
	id, ok := toolID(record)
	name := text(record["tool_name"])
	if !ok || !toolNamePattern.MatchString(name) {
		p.dropToolUse(name)
		return
	}
	if _, seen := p.tools[id]; seen {
		// A reused id would hide the first call's classification.
		p.dropToolUse(name)
		p.reject(fail("result", "duplicate tool call identifier; details withheld", nil))
		return
	}
	if len(p.tools) >= maxTrackedTools {
		// A completion of an untracked call could not be classified, so a denied
		// tool could hide behind a full table: fail closed.
		p.reject(fail("result", "too many unfinished tool calls; details withheld", nil))
		return
	}
	tool := toolUse{name: name}
	if fileTools[name] {
		tool.path = p.reportedPath(record["parameters"])
	}
	p.tools[id] = tool
	switch {
	case name == shellTool:
		p.emit(events.CommandStarted, events.CommandPayload{CommandID: id, Status: statusRunning})
	case !fileTools[name]:
		p.emit(events.ToolCallStarted, events.ToolCallPayload{CallID: id, Name: name, Status: statusRunning})
	}
}

// dropToolUse handles a tool_use that cannot be tracked. A denied tool cannot be
// proven not to have run, so it is a permission failure; any other tool makes
// the next untracked tool_result fail closed.
func (p *progress) dropToolUse(name string) {
	if isDenied(name) {
		p.reject(fail("permissions", "a tool denied by the private settings file could not be tracked; details withheld", nil))
		return
	}
	p.dropped = true
}

// toolFinished handles a tool_result record. A result without a tracked start is
// ignored. A denied tool must end in an explicit rejection.
func (p *progress) toolFinished(record map[string]json.RawMessage) {
	p.final.reset()
	id, ok := toolID(record)
	tool, tracked := p.tools[id]
	if !ok || !tracked {
		if p.dropped {
			p.reject(fail("permissions", "a tool result could not be matched to a tracked call; details withheld", nil))
		}
		return
	}
	if isDenied(tool.name) && !callRejected(record) {
		// Only an explicit rejection proves the call never ran; an error may be a
		// command that ran and failed.
		p.reject(fail("permissions", "a tool denied by the private settings file ran; details withheld", nil))
		return
	}
	delete(p.tools, id)
	status := statusFailed
	if text(record["status"]) == "success" {
		status = statusDone
	}
	switch {
	case tool.name == shellTool:
		p.emit(events.CommandFinished, events.CommandPayload{CommandID: id, Status: status})
	case fileTools[tool.name]:
		p.fileChanged(tool, status)
	default:
		p.emit(events.ToolCallFinished, events.ToolCallPayload{CallID: id, Name: tool.name, Status: status})
	}
}

// isDenied reports whether a tool name is outside the private settings'
// allowlist. An empty or malformed name is denied too.
func isDenied(name string) bool {
	return !allowedSet[name]
}

// callRejected reports whether a tool_result is an explicit rejection, the only
// shape that shows a denied tool did not run.
func callRejected(record map[string]json.RawMessage) bool {
	if text(record["status"]) != "error" {
		return false
	}
	var failure map[string]json.RawMessage
	if json.Unmarshal(record["error"], &failure) != nil {
		return false
	}
	return rejectedErrorTypes[strings.ToLower(text(failure["type"]))]
}

// fileChanged projects a successful file-tool completion. The action is always
// "update" because the real kind is not reliably known; Git evidence decides.
func (p *progress) fileChanged(tool toolUse, status string) {
	if status == statusDone && tool.path != "" {
		p.emit(events.FileChanged, events.FileChangedPayload{Path: tool.path, Action: "update", Provenance: "reported"})
	}
}

// reportedPath extracts the tool's target path from its parameters and keeps it
// only when it is confirmed to lie inside the workspace.
func (p *progress) reportedPath(rawParameters json.RawMessage) string {
	var parameters map[string]json.RawMessage
	if json.Unmarshal(rawParameters, &parameters) != nil {
		return ""
	}
	for _, key := range pathKeys {
		reported := text(parameters[key])
		if reported == "" {
			continue
		}
		if rel, ok := cliproc.WorkspaceRelative(p.workspaces, p.root, reported); ok {
			return rel
		}
		return ""
	}
	return ""
}

// finalResult records the single successful result. A duplicate or an invalid
// final message fails the invocation with a safe code and cancels the child. A
// failure status is only noted: the exit status that follows tells an input
// error and the turn limit from a general failure, so the child is not
// cancelled. The provider's own error text is never read.
func (p *progress) finalResult(record map[string]json.RawMessage) {
	if p.result != nil || p.failed {
		p.reject(fail("result", "duplicate final result record", nil))
		return
	}
	if text(record["status"]) != "success" {
		p.failed = true
		return
	}
	if p.final.broken || p.final.overflow || len(p.final.text) == 0 {
		p.reject(fail("result", "the final assistant message is missing, oversized or incomplete", nil))
		return
	}
	out, err := parseOutput(json.RawMessage(strings.TrimSpace(string(p.final.text))))
	if err != nil {
		p.reject(err)
		return
	}
	p.result = &out
	p.emit(events.Status, events.StatusPayload{Code: "turn_completed"})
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
