package copilot

import (
	"encoding/json"
	"regexp"
	"strings"

	"github.com/Neuvelia/tarmind/internal/agent/cliproc"
	"github.com/Neuvelia/tarmind/internal/domain/events"
)

// maxTrackedTools bounds the table of tool calls awaiting a completion.
const maxTrackedTools = 1024

// maxToolIDLength bounds a tool call identifier.
const maxToolIDLength = 128

var toolNamePattern = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,64}$`)

// allowedTools is the allowlist of tool kinds the adapter expects to run: the
// built-in file tools and the CLI's own bookkeeping tools, none of which runs
// a command or reaches the network. Every other tool name (the shell, web
// fetch, any MCP tool, any tool a later CLI version adds) is denied: a call of
// one counts as not run only when it ends in an explicit rejection.
// ASSUMED(spike): the built-in tool names. `create` and `edit` write files,
// `view`, `glob` and `grep` read them, and `report_intent`, `think` and
// `update_todo` only record the model's plan.
var allowedTools = map[string]bool{
	"view": true, "create": true, "edit": true, "glob": true, "grep": true,
	"report_intent": true, "think": true, "update_todo": true,
}

// fileTools are the allowed tools whose successful completion is projected as
// a reported file change.
// ASSUMED(spike): they carry the target in arguments.path.
var fileTools = map[string]bool{"create": true, "edit": true}

// shellTools are the command-running tools, projected as commands. They are
// denied (`--deny-tool shell`), so a projected command is only ever a rejected
// one or a permission failure.
// ASSUMED(spike): `bash` on Linux and macOS, `powershell` on Windows.
var shellTools = map[string]bool{"bash": true, "powershell": true}

// rejectedErrorCodes are the error codes of a tool.execution_complete that show
// a call was refused before it ran.
// ASSUMED(spike): a denied call completes with success false and one of these
// error.code values (compared lower-case). Any other completion, including a
// failure without a code or with a code such as an execution failure (a
// command that ran and failed), is not a rejection.
var rejectedErrorCodes = map[string]bool{"denied": true, "rejected": true, "permission_denied": true}

const (
	statusRunning = "in_progress"
	statusDone    = "completed"
	statusFailed  = "failed"
)

// toolUse is the only data kept between a start and its completion: the tool
// name and, for file tools, a confirmed workspace-relative path.
type toolUse struct{ name, path string }

// toolTable tracks started tool calls by id.
type toolTable struct {
	calls      map[string]toolUse
	dropped    bool // a record that may have been a tool start or completion was skipped
	unprovable bool // a skipped record may have started a tool call
}

// isDenied reports whether a tool kind is outside the allowlist.
func isDenied(name string) bool { return !allowedTools[name] }

func (t *toolTable) deniedPending() bool {
	for _, tool := range t.calls {
		if isDenied(tool.name) {
			return true
		}
	}
	return false
}

// toolID returns the validated tool call identifier of a tool record.
func toolID(data map[string]json.RawMessage) (string, bool) {
	id := text(data["toolCallId"])
	return id, id != "" && len(id) <= maxToolIDLength
}

// toolStarted handles a tool.execution_start record. Arguments are read only
// for the confirmed path of a file tool.
func (p *progress) toolStarted(data map[string]json.RawMessage) {
	id, ok := toolID(data)
	name := text(data["toolName"])
	if !ok || !toolNamePattern.MatchString(name) {
		p.dropToolStart(name)
		return
	}
	if _, seen := p.tools.calls[id]; seen {
		// A reused id would hide the first call's classification.
		p.dropToolStart(name)
		p.reject(fail("result", "duplicate tool call identifier; details withheld", nil))
		return
	}
	if len(p.tools.calls) >= maxTrackedTools {
		// A completion of an untracked call could not be classified, so a denied
		// tool could hide behind a full table: fail closed.
		p.reject(fail("result", "too many unfinished tool calls; details withheld", nil))
		return
	}
	tool := toolUse{name: name}
	if fileTools[name] {
		tool.path = p.reportedPath(data["arguments"])
	}
	p.tools.calls[id] = tool
	switch {
	case shellTools[name]:
		p.emit(events.CommandStarted, events.CommandPayload{CommandID: id, Status: statusRunning})
	case !fileTools[name]:
		p.emit(events.ToolCallStarted, events.ToolCallPayload{CallID: id, Name: name, Status: statusRunning})
	}
}

// dropToolStart handles a start that cannot be tracked. A denied tool (which
// includes a missing or malformed name) cannot be proven not to have run, so it
// is a permission failure; an allowed one makes the next untracked completion
// fail closed.
func (p *progress) dropToolStart(name string) {
	if isDenied(name) {
		p.reject(fail("permissions", "a tool outside the adapter's allowlist could not be tracked; details withheld", nil))
		return
	}
	p.tools.dropped = true
}

// toolFinished handles a tool.execution_complete record. A completion without a
// tracked start is ignored unless a start may have been dropped. A denied tool
// must end in an explicit rejection.
func (p *progress) toolFinished(data map[string]json.RawMessage) {
	id, ok := toolID(data)
	tool, tracked := p.tools.calls[id]
	if !ok || !tracked {
		if p.tools.dropped {
			p.reject(fail("permissions", "a tool completion could not be matched to a tracked call; details withheld", nil))
		}
		return
	}
	if isDenied(tool.name) && !callRejected(data) {
		// Only an explicit rejection proves the call never ran; a failure may be
		// a command that ran and failed.
		p.reject(fail("permissions", "a tool outside the adapter's allowlist ran; details withheld", nil))
		return
	}
	delete(p.tools.calls, id)
	status := statusFailed
	if string(data["success"]) == "true" {
		status = statusDone
	}
	switch {
	case shellTools[tool.name]:
		p.emit(events.CommandFinished, events.CommandPayload{CommandID: id, Status: status})
	case fileTools[tool.name]:
		p.fileChanged(tool, status)
	default:
		p.emit(events.ToolCallFinished, events.ToolCallPayload{CallID: id, Name: tool.name, Status: status})
	}
}

// callRejected reports whether a completion is an explicit rejection, the only
// shape that shows a denied tool did not run.
func callRejected(data map[string]json.RawMessage) bool {
	if string(data["success"]) != "false" {
		return false
	}
	failure := object(data["error"])
	return rejectedErrorCodes[strings.ToLower(text(failure["code"]))]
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
func (p *progress) reportedPath(rawArguments json.RawMessage) string {
	reported := text(object(rawArguments)["path"])
	if reported == "" {
		return ""
	}
	if rel, ok := cliproc.WorkspaceRelative(p.workspaces, p.root, reported); ok {
		return rel
	}
	return ""
}
