package claudecode

import (
	"context"
	"regexp"

	"agentplane/internal/agent"
	"agentplane/internal/agent/cliproc"
)

// versionPattern matches `claude --version`.
// ASSUMED(spike): the output is exactly "<semver> (Claude Code)"; the plan
// recorded it against 2.1.332 only.
var versionPattern = regexp.MustCompile(`^([0-9]+\.[0-9]+\.[0-9]+\S*) \(Claude Code\)\s*$`)

// requiredFlags must all appear in `claude --help`. Detection checks flag
// names only, never record shapes, so protocol drift is caught at run time by
// the required structured result.
// ASSUMED(spike): every name below exists in `claude --help` of the supported CLI.
var requiredFlags = []string{
	"--print", "--output-format", "--verbose", "--input-format", "--json-schema",
	"--no-session-persistence", "--permission-mode", "--permission-prompts", "--tools",
	"--strict-mcp-config", "--disable-slash-commands", "--bare",
}

// probeRemedy follows the shared probe-failure text.
const probeRemedy = "script-based installs (for example npm shims using #!/usr/bin/env node) cannot run with the minimal adapter environment, so configure a standalone binary"

// Detect inspects the configured binary with the shared bounded probes
// (cliproc.Detector). A missing binary is reported as unavailable; an
// unusable one fails closed.
func (a Adapter) Detect(ctx context.Context) (agent.CapabilityReport, error) {
	return cliproc.Detector{
		Binary:      a.Binary,
		Policy:      a.Termination,
		Name:        "Claude Code",
		DisplayName: "Claude Code CLI",
		BinaryFlag:  "--claude-bin",
		Fail:        fail,
		Run:         runProcess,
		NewHome:     newPrivateHome,
		RemoveHome:  removePrivate,
		Environment: adapterEnvironment,
		Version:     versionPattern,
		FlagChecks: []cliproc.FlagCheck{
			{Flags: requiredFlags, Message: "Claude Code lacks required flags"},
		},
		Remedy: probeRemedy,
	}.Detect(ctx)
}
