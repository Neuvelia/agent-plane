package grok

import (
	"context"
	"regexp"
	"strings"

	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/agent/cliproc"
)

// versionPattern matches `grok --version`.
// ASSUMED(spike): the output is a dotted version, optionally preceded by the
// program name and a "v" ("1.0.92", "grok 1.0.92", "grok-build v1.0.92"); the
// real format is not known.
var versionPattern = regexp.MustCompile(`^(?:grok[A-Za-z-]*\s+(?:version\s+)?)?v?([0-9]+\.[0-9]+\.[0-9]+[0-9A-Za-z.+-]*)\s*$`)

// requiredFlags must all appear in `grok --help`. Detection checks flag names
// only, never record shapes, so protocol drift is caught at run time by the
// required structured result. A missing flag fails closed
// (grok_unsupported_capability). `--no-telemetry` is required because the
// adapter must be able to turn telemetry off (ADR-0055 D4): a CLI without the
// switch is not run.
// ASSUMED(spike): every name below exists in `--help` of the supported CLI;
// the values (`dontAsk`, `workspace`) are not probed.
var requiredFlags = []string{
	"-p", "--output-format", "--json-schema", "--permission-mode", "--sandbox",
	"--max-turns", "--tools", "--no-telemetry",
}

// probeRemedy follows the shared probe-failure text.
const probeRemedy = "script-based installs (for example shims using #!/usr/bin/env node) cannot run with the minimal adapter environment, so configure a standalone binary"

// Detect inspects the configured binary with the shared bounded probes
// (cliproc.Detector). A missing binary is reported as unavailable; an
// unusable one fails closed.
func (a Adapter) Detect(ctx context.Context) (agent.CapabilityReport, error) {
	return cliproc.Detector{
		Binary:      a.Binary,
		Policy:      a.Termination,
		Name:        "Grok Build",
		DisplayName: "Grok Build CLI",
		BinaryFlag:  "--grok-bin",
		Fail:        fail,
		Run:         runProcess,
		NewHome:     newPrivateHome,
		RemoveHome:  removePrivate,
		Environment: adapterEnvironment,
		Version:     versionPattern,
		VersionText: strings.TrimSpace,
		FlagChecks: []cliproc.FlagCheck{
			{Flags: requiredFlags, Message: "Grok Build lacks required flags (including the telemetry switch)"},
		},
		Remedy: probeRemedy,
	}.Detect(ctx)
}
