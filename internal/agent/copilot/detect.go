package copilot

import (
	"context"
	"regexp"
	"strings"

	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/agent/cliproc"
)

// versionPattern matches the first line of `copilot --version`: a single dotted
// version token such as "0.0.354" (later lines are ignored).
// ASSUMED(spike): the form is assumed. The real copilot 1.0.129 prints a
// sentence, "GitHub Copilot CLI 1.0.129." (static part of
// docs/validation/F1.2f-copilot-cli-spike.md), and is therefore refused.
// Accepting that form waits until the points that static part lists as open are
// decided (ADR-0056, amendment 2026-12-29).
var versionPattern = regexp.MustCompile(`^([0-9]+(?:\.[0-9]+)+\S*)\s*$`)

// mcpSwitch is the flag that turns the built-in GitHub MCP server off. Owner
// decision D3 (option A, assumed pending confirmation): without it the CLI
// could act on GitHub with the token, so its absence fails detection closed
// with its own message.
const mcpSwitch = "--disable-builtin-mcps"

// requiredFlags must all appear in `copilot --help`. Detection checks flag
// names only, never record shapes, so protocol drift is caught at run time by
// the required result. A missing flag fails closed (copilot_unsupported_capability).
// ASSUMED(spike): every name below exists in `--help` of the supported CLI, and
// `-p` (the argv form) is the short alias of `--prompt`; `-p` itself is not
// probed, and neither are the `json` value of `--output-format` nor the
// `write`/`shell` permission patterns.
var requiredFlags = []string{"--prompt", "--output-format", "--allow-tool", "--deny-tool", mcpSwitch, "--disallow-temp-dir", "--no-auto-update"}

// probeRemedy follows the shared probe-failure text.
const probeRemedy = "script-based installs (for example the npm package, #!/usr/bin/env node) cannot run with the minimal adapter environment, so configure a standalone binary"

// Detect inspects the configured binary with the shared bounded probes
// (cliproc.Detector). A missing binary is reported as unavailable; an
// unusable one fails closed.
func (a Adapter) Detect(ctx context.Context) (agent.CapabilityReport, error) {
	return cliproc.Detector{
		Binary:      a.Binary,
		Policy:      a.Termination,
		Name:        "Copilot CLI",
		DisplayName: "GitHub Copilot CLI",
		BinaryFlag:  "--copilot-bin",
		Fail:        fail,
		Run:         runProcess,
		NewHome:     newPrivateHome,
		RemoveHome:  removePrivate,
		Environment: adapterEnvironment,
		Version:     versionPattern,
		VersionText: firstLine,
		FlagChecks: []cliproc.FlagCheck{
			{Flags: []string{mcpSwitch}, Message: "Copilot CLI cannot disable its built-in GitHub MCP server (" + mcpSwitch + "); refusing to run it"},
			{Flags: requiredFlags, Message: "Copilot CLI lacks required flags"},
		},
		Remedy: probeRemedy,
		// No JSON Schema is passed; the prompt asks for the answer's shape.
		StructuredOutput: new(false),
	}.Detect(ctx)
}

// firstLine is the first line of the --version output; later lines (such as
// a commit) are ignored.
func firstLine(output string) string {
	first, _, _ := strings.Cut(output, "\n")
	return first
}
