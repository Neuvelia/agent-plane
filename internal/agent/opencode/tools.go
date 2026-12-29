package opencode

import (
	"encoding/json"

	"github.com/Neuvelia/tarmind/internal/agent/cliproc"
	"github.com/Neuvelia/tarmind/internal/domain/events"
)

// toolCall is the public part of a tool record: never its input or output,
// except the confirmed path of a file tool.
type toolCall struct {
	id, name, status string
}

// toolUse handles a tool record. A tool outside allowedTools counts as not run
// only when its status is "error"; any other status (completed, or a call left
// pending or running) means a denied tool ran or the private config was not
// honoured, and fails the run with opencode_config.
// ASSUMED(spike): a call the config denies is written with status "error"; a
// command that ran and failed still completes with status "completed".
func (p *progress) toolUse(raw json.RawMessage) {
	p.candidate = nil
	p.current.reset()
	part := object(raw)
	state := object(part["state"])
	call := toolCall{id: text(part["callID"]), name: text(part["tool"]), status: text(state["status"])}
	if !toolNamePattern.MatchString(call.name) {
		p.reject(fail("config", "a tool record could not be classified; details withheld", nil))
		return
	}
	if !allowedTools[call.name] && call.status != "error" {
		p.reject(fail("config", "a tool the private config denies ran or was left unfinished; details withheld", nil))
		return
	}
	if call.id == "" || len(call.id) > maxCallIDLength {
		return
	}
	p.project(call, state)
}

// project emits the started and finished events of one completed call.
func (p *progress) project(call toolCall, state map[string]json.RawMessage) {
	status := statusFailed
	if call.status == "completed" {
		status = statusDone
	}
	switch {
	case call.name == shellTool:
		p.emit(events.CommandStarted, events.CommandPayload{CommandID: call.id, Status: statusRunning})
		p.emit(events.CommandFinished, events.CommandPayload{CommandID: call.id, Status: status})
	case fileTools[call.name]:
		if status == statusDone {
			p.fileChanged(state["input"])
		}
	default:
		p.emit(events.ToolCallStarted, events.ToolCallPayload{CallID: call.id, Name: call.name, Status: statusRunning})
		p.emit(events.ToolCallFinished, events.ToolCallPayload{CallID: call.id, Name: call.name, Status: status})
	}
}

// fileChanged projects a successful file-tool completion when its path is
// confirmed to lie inside the workspace. The action is always "update" because
// the real kind is not reliably known; Git evidence decides.
func (p *progress) fileChanged(rawInput json.RawMessage) {
	reported := text(object(rawInput)["filePath"])
	if reported == "" {
		return
	}
	if rel, ok := cliproc.WorkspaceRelative(p.workspaces, p.root, reported); ok {
		p.emit(events.FileChanged, events.FileChangedPayload{Path: rel, Action: "update", Provenance: "reported"})
	}
}
