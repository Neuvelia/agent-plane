package cursor

import (
	"context"
	"regexp"

	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/agent/cliproc"
)

// versionPattern matches `cursor-agent --version`.
// ASSUMED(spike): the output is a single dotted version token such as a date
// version ("2025.10.02-abcdef"); the real format is not known.
var versionPattern = regexp.MustCompile(`^([0-9]+(?:\.[0-9]+)+\S*)\s*$`)

// requiredFlags must all appear in `cursor-agent --help`. Detection checks flag
// names only, never record shapes, so protocol drift is caught at run time by
// the required result. A missing flag fails closed (cursor_unsupported_capability).
// ASSUMED(spike): every name below exists in `--help` of the supported CLI, and
// `-p` (the argv form) is the short alias of `--print`; `-p` itself is not probed.
var requiredFlags = []string{"--print", "--output-format", "--force", "--trust", "--sandbox"}

// probeRemedy follows the shared probe-failure text.
// ASSUMED(spike): whether the installed CLI is a script whose interpreter
// needs PATH (spike checklist item 18).
const probeRemedy = "the probe runs without PATH, so a script-based install whose interpreter is found through PATH (for example #!/usr/bin/env node) may fail here: point --cursor-agent-bin at a standalone binary if so"

// Detect inspects the configured binary with the shared bounded probes
// (cliproc.Detector). A missing binary is reported as unavailable; an
// unusable one fails closed.
func (a Adapter) Detect(ctx context.Context) (agent.CapabilityReport, error) {
	return cliproc.Detector{
		Binary:      a.Binary,
		Policy:      a.Termination,
		Name:        "Cursor CLI",
		DisplayName: "Cursor CLI",
		BinaryFlag:  "--cursor-agent-bin",
		Fail:        fail,
		Run:         runProcess,
		NewHome:     newPrivateHome,
		RemoveHome:  removePrivate,
		Environment: adapterEnvironment,
		Version:     versionPattern,
		FlagChecks: []cliproc.FlagCheck{
			{Flags: requiredFlags, Message: "Cursor CLI lacks required flags"},
		},
		Remedy: probeRemedy,
		// No JSON Schema is passed; the prompt asks for the answer's shape.
		StructuredOutput: new(false),
	}.Detect(ctx)
}
