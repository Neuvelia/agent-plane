package opencode

import (
	"context"
	"regexp"

	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/agent/cliproc"
)

// versionPattern matches `opencode --version`.
// ASSUMED(spike): the output is a single dotted version token such as "1.0.150"
// (possibly with a pre-release suffix); the real format is not known.
var versionPattern = regexp.MustCompile(`^v?([0-9]+(?:\.[0-9]+)+\S*)\s*$`)

// helpArgs is the probe that lists the flags of the `run` subcommand.
// ASSUMED(spike): `opencode run --help` prints the run flags without a TTY and
// exits 0.
var helpArgs = []string{"run", "--help"}

// requiredFlags must all appear in `opencode run --help`. Detection checks
// flag names only, never record shapes, so protocol drift is caught at run time
// by the required result. A missing flag fails closed
// (opencode_unsupported_capability).
// ASSUMED(spike): both names exist in `run --help` of the supported CLI.
var requiredFlags = []string{"--format", "--model"}

// probeRemedy follows the shared probe-failure text.
const probeRemedy = "script-based installs (for example shims using #!/usr/bin/env node) cannot run with the minimal adapter environment, so configure a standalone binary"

// Detect inspects the configured binary with the shared bounded probes
// (cliproc.Detector). A missing binary is reported as unavailable; an
// unusable one fails closed. It does not need a model: the model is checked
// by Execute.
func (a Adapter) Detect(ctx context.Context) (agent.CapabilityReport, error) {
	return cliproc.Detector{
		Binary:      a.Binary,
		Policy:      a.Termination,
		Name:        "OpenCode",
		DisplayName: "OpenCode",
		BinaryFlag:  "--opencode-bin",
		Fail:        fail,
		Run:         runProcess,
		NewHome:     newPrivateHome,
		RemoveHome:  removePrivate,
		Environment: probeEnvironment,
		Version:     versionPattern,
		HelpArgs:    helpArgs,
		FlagChecks: []cliproc.FlagCheck{
			{Flags: requiredFlags, Message: "OpenCode lacks required flags of `opencode run`"},
		},
		Remedy: probeRemedy,
		// No JSON Schema is passed; the prompt asks for the answer's shape.
		StructuredOutput: new(false),
	}.Detect(ctx)
}
