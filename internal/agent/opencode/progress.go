package opencode

import (
	"bytes"
	"context"
	"encoding/json"
	"regexp"

	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/agent/cliproc"
	"github.com/Neuvelia/tarmind/internal/domain/events"
)

// maxCallIDLength bounds a tool call identifier projected into events.
const maxCallIDLength = 128

// headLimit bounds the prefix of an oversized record kept to classify it.
const headLimit = 4096

var toolNamePattern = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,64}$`)

// allowedTools are the only tool names a run may complete: the file tools the
// private config leaves on. Every other name, including Shell (`bash`),
// network fetches, the subagent tool, MCP tools and any name the adapter does
// not know, counts as denied: a call of one must end in an error status, or
// the run fails with opencode_config (the allowlist fails closed on unknown
// kinds).
// ASSUMED(spike): the built-in names of the file tools.
var allowedTools = map[string]bool{
	"read": true, "edit": true, "write": true, "multiedit": true, "patch": true,
	"glob": true, "grep": true, "list": true, "todowrite": true, "todoread": true,
}

// fileTools are the tool names whose successful completion is projected as a
// reported file change.
// ASSUMED(spike): `edit`, `write` and `multiedit` carry the target in
// state.input.filePath.
var fileTools = map[string]bool{"edit": true, "write": true, "multiedit": true}

// shellTool is the command-running tool, projected as a command. It is denied,
// so only a rejected call is ever projected.
const shellTool = "bash"

// modelErrors are the `error` record names that mean the provider or model is
// unknown or not authenticated (opencode_model). Only the name is read; the
// provider's message never is.
// ASSUMED(spike): the error names.
var modelErrors = map[string]bool{"ProviderModelNotFoundError": true, "ProviderAuthError": true}

const (
	statusRunning = "in_progress"
	statusDone    = "completed"
	statusFailed  = "failed"
)

// oversizedKind and oversizedTool read the type and the tool name from the
// kept prefix of an oversized record.
// ASSUMED(spike): `type` is the first key of every record and a tool record's
// `part.tool` precedes its `state`, so both lie in the first headLimit bytes.
var (
	oversizedKind = regexp.MustCompile(`^\s*\{\s*"type"\s*:\s*"([a-z_]{1,32})"`)
	oversizedTool = regexp.MustCompile(`"tool"\s*:\s*"([A-Za-z0-9_.:-]{1,64})"`)
)

// step accumulates the text of the current step after its last tool call; it
// becomes the result candidate when the step finishes.
type step struct {
	text     []byte
	overflow bool // the text exceeded maxRecord
	broken   bool // a text record of this step was skipped
}

func (s *step) reset() { *s = step{text: s.text[:0]} }

// progress is a bounded private JSON event (JSONL) parser. Provider records,
// tool inputs and outputs and stderr never leave it: it projects only a fixed
// set of public fields into normalized events and keeps the final text.
//
// ASSUMED(spike): the record shapes below, from the F1.2g plan and the public
// description of `opencode run --format json`, not from a run of the real CLI:
//
//	{"type":"step_start","timestamp":..,"sessionID":..,"part":{..}}
//	{"type":"text","timestamp":..,"sessionID":..,"part":{"type":"text","text":"<text>"}}
//	{"type":"reasoning",..}                                                         (ignored)
//	{"type":"tool_use",..,"part":{"type":"tool","callID":..,"tool":"edit","state":{"status":"completed"|"error","input":{"filePath":..},"output":..}}}
//	{"type":"step_finish",..,"part":{"type":"step-finish","reason":..,"tokens":{..},"cost":..}}
//	{"type":"error",..,"error":{"name":..,"data":{..}}}
//
// A tool call is one record, written when it completes. There is no result
// record: the result is the text of the last finished step after its last tool
// call (see step); any later text or tool record withdraws it.
//
// Every stdout line must be one unambiguous JSON object: an unparseable one
// fails closed, since it could hide a tool call. A record larger than maxRecord
// is skipped without being buffered, classified from its first headLimit bytes:
// reasoning and step records are dropped, a text record spoils its step, a tool
// record of an allowed tool is dropped and anything else fails closed.
type progress struct {
	workspaces   Workspaces
	root         string
	normalized   func(events.Type, events.Payload)
	cancel       context.CancelFunc
	pending      []byte
	head         []byte
	draining     bool
	flushed      bool
	started      bool
	current      step
	candidate    []byte
	failed       bool
	modelFailure bool
	err          error
}

func newProgress(workspaces Workspaces, root string, normalized func(events.Type, events.Payload), cancel context.CancelFunc) *progress {
	return &progress{workspaces: workspaces, root: root, normalized: normalized, cancel: cancel}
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
		p.head = append(p.head[:0], p.pending[:min(len(p.pending), headLimit)]...)
		p.pending = p.pending[:0]
		p.draining = true
	}
	if p.draining {
		if room := headLimit - len(p.head); room > 0 {
			p.head = append(p.head, line[:min(len(line), room)]...)
		}
		return
	}
	p.pending = append(p.pending, line...)
}

func (p *progress) endLine() {
	if p.draining {
		p.oversized(p.head)
	} else {
		p.record(p.pending)
	}
	// Reuse the buffers: record copies everything it keeps.
	p.pending = p.pending[:0]
	p.head = p.head[:0]
	p.draining = false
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

// flush handles an unterminated last record. It is idempotent.
func (p *progress) flush() {
	if p.flushed {
		return
	}
	p.flushed = true
	if p.err == nil && (len(p.pending) > 0 || p.draining) {
		p.endLine()
	}
	p.pending, p.head = nil, nil
}

// finish requires a valid result once the stream has ended.
func (p *progress) finish() (agent.AgentExecutionOutput, error) {
	p.flush()
	switch {
	case p.err != nil:
		return agent.AgentExecutionOutput{}, p.err
	case p.failed:
		return agent.AgentExecutionOutput{}, fail("result", "OpenCode reported an error; details withheld", nil)
	case p.candidate == nil:
		return agent.AgentExecutionOutput{}, fail("result", "missing, oversized or unfinished final message", nil)
	}
	return parseOutput(json.RawMessage(bytes.TrimSpace(p.candidate)))
}

func (p *progress) record(line []byte) {
	if len(bytes.TrimSpace(line)) == 0 {
		return
	}
	var record map[string]json.RawMessage
	if cliproc.UniqueJSON(line) != nil || json.Unmarshal(line, &record) != nil || record == nil {
		p.reject(fail("result", "unparseable record in the JSON event stream; details withheld", nil))
		return
	}
	switch text(record["type"]) {
	case "step_start":
		p.stepStarted()
	case "text":
		p.textPart(record["part"])
	case "tool_use":
		p.toolUse(record["part"])
	case "step_finish":
		p.stepFinished()
	case "error":
		p.errorRecord(record["error"])
	}
}

// oversized classifies a skipped record from its kept prefix and fails closed
// when it could be a tool call that is not allowed.
func (p *progress) oversized(head []byte) {
	match := oversizedKind.FindSubmatch(head)
	if match == nil {
		p.reject(fail("result", "an oversized record could not be classified; details withheld", nil))
		return
	}
	switch string(match[1]) {
	case "reasoning", "step_start":
	case "step_finish":
		p.current.reset()
	case "text":
		p.candidate = nil
		p.current.broken = true
	case "tool_use":
		p.oversizedToolUse(head)
	default:
		p.reject(fail("result", "an oversized record could not be classified; details withheld", nil))
	}
}

func (p *progress) oversizedToolUse(head []byte) {
	p.candidate = nil
	p.current.reset()
	tool := oversizedTool.FindSubmatch(head)
	if tool == nil || !allowedTools[string(tool[1])] {
		p.reject(fail("config", "an oversized tool record could not be shown to belong to an allowed tool; details withheld", nil))
	}
}

func (p *progress) stepStarted() {
	if !p.started {
		p.started = true
		p.emit(events.Status, events.StatusPayload{Code: "session_started"})
	}
	p.current.reset()
}

// stepFinished makes the step's text after its last tool call the result
// candidate. A step without such text keeps the earlier candidate.
func (p *progress) stepFinished() {
	if p.current.broken || p.current.overflow {
		p.candidate = nil
	} else if len(p.current.text) > 0 {
		p.candidate = append([]byte(nil), p.current.text...)
		p.emit(events.Status, events.StatusPayload{Code: "turn_completed"})
	}
	p.current.reset()
}

// textPart handles a text record: it is projected whole and withdraws an
// earlier candidate.
func (p *progress) textPart(raw json.RawMessage) {
	p.candidate = nil
	part := object(raw)
	value, present := part["text"]
	content := text(value)
	if present && (len(value) == 0 || value[0] != '"') {
		// Present but not a string: the step cannot give a trusted result.
		p.current.broken = true
		return
	}
	if content == "" {
		return
	}
	p.emit(events.TextDelta, events.TextDeltaPayload{Text: content})
	if len(p.current.text)+len(content) > maxRecord {
		p.current.overflow = true
		return
	}
	p.current.text = append(p.current.text, content...)
}

// errorRecord notes a reported failure. Only the error name is read.
func (p *progress) errorRecord(raw json.RawMessage) {
	if modelErrors[text(object(raw)["name"])] {
		p.modelFailure = true
		return
	}
	p.failed = true
}

// emit forwards one normalized event. Text is passed whole, as the Codex
// adapter does: the runtime redacts it and splits it into bounded events.
// Every other payload is validated first and skipped when invalid.
func (p *progress) emit(kind events.Type, payload events.Payload) {
	if p.normalized == nil {
		return
	}
	if kind == events.TextDelta || (events.Event{Type: kind, Payload: payload}).Validate() == nil {
		p.normalized(kind, payload)
	}
}

// object decodes a JSON object or returns nil.
func object(raw json.RawMessage) map[string]json.RawMessage {
	var value map[string]json.RawMessage
	if json.Unmarshal(raw, &value) != nil {
		return nil
	}
	return value
}

// text returns a JSON string value or "" for any other type.
func text(raw json.RawMessage) string {
	var v string
	if len(raw) == 0 || raw[0] != '"' || json.Unmarshal(raw, &v) != nil {
		return ""
	}
	return v
}
