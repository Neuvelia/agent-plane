package gemini

import (
	"context"
	"regexp"

	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/agent/cliproc"
)

// versionPattern matches `gemini --version`.
// ASSUMED(spike): the output is a single dotted version token such as "0.20.0"
// or "0.21.0-nightly.20251201"; the real format is not known.
var versionPattern = regexp.MustCompile(`^([0-9]+(?:\.[0-9]+)+\S*)\s*$`)

// requiredFlags must all appear in `gemini --help`. Detection checks flag
// names only, never record shapes, so protocol drift is caught at run time by
// the required result. A missing flag fails closed (gemini_unsupported_capability).
// ASSUMED(spike): every name below exists in `--help` of the supported CLI, and
// `-p` (the argv form) is the short alias of `--prompt`; `-p` itself is not
// probed, and neither is the `auto_edit` value of `--approval-mode`.
var requiredFlags = []string{"--prompt", "--output-format", "--approval-mode", "--extensions"}

// probeRemedy follows the shared probe-failure text.
const probeRemedy = "script-based installs (for example shims using #!/usr/bin/env node) cannot run with the minimal adapter environment, so configure a standalone binary"

// Detect inspects the configured binary with the shared bounded probes
// (cliproc.Detector). A missing binary is reported as unavailable; an
// unusable one fails closed.
func (a Adapter) Detect(ctx context.Context) (agent.CapabilityReport, error) {
	return cliproc.Detector{
		Binary:      a.Binary,
		Policy:      a.Termination,
		Name:        "Gemini CLI",
		DisplayName: "Gemini CLI",
		BinaryFlag:  "--gemini-bin",
		Fail:        fail,
		Run:         runProcess,
		NewHome:     newPrivateHome,
		RemoveHome:  removePrivate,
		Environment: probeEnvironment,
		Version:     versionPattern,
		FlagChecks: []cliproc.FlagCheck{
			{Flags: requiredFlags, Message: "Gemini CLI lacks required flags"},
		},
		Remedy: probeRemedy,
		// No JSON Schema is passed; the prompt asks for the answer's shape.
		StructuredOutput: new(false),
	}.Detect(ctx)
}
