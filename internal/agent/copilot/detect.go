package copilot

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"agentplane/internal/agent"
	"agentplane/internal/agent/cliproc"
)

const probeTimeout = 10 * time.Second

// versionPattern matches the first line of `copilot --version`.
// ASSUMED(spike): the first line is a single dotted version token such as
// "0.0.354" (later lines, such as a commit, are ignored); the real format is
// not known.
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

// Detect inspects the configured binary with bounded probes. A missing binary
// is reported as unavailable; an unusable one fails closed.
func (a Adapter) Detect(ctx context.Context) (agent.CapabilityReport, error) {
	supported := true
	r := agent.CapabilityReport{DisplayName: "GitHub Copilot CLI", CorrectionFeedback: &supported}
	present, err := a.binaryState()
	if err != nil || !present {
		return r, err
	}
	// Probes run exactly like Execute: a private HOME outside any workspace is
	// both the working directory and HOME, so nothing a probe writes can reach
	// the caller's directory or the real user configuration.
	home, err := newPrivateHome("")
	if err != nil {
		return r, err
	}
	match, err := a.probeCapabilities(ctx, home)
	// The probe environment carries no credentials, so a failed removal leaves
	// nothing sensitive behind and must not make detection fail.
	_ = removePrivate(home)
	if err != nil {
		return r, err
	}
	yes, no := true, false
	r.Available = true
	r.Version = &match[1]
	r.Cancellation = &yes
	r.Streaming = &yes
	r.Workspace = &yes
	r.UsageReporting = &no
	return r, nil
}

// probeCapabilities runs the version and help probes in home and returns the
// version match.
func (a Adapter) probeCapabilities(ctx context.Context, home string) ([]string, error) {
	out, err := a.probe(ctx, home, "--version")
	if err != nil {
		return nil, err
	}
	first, _, _ := strings.Cut(out, "\n")
	match := versionPattern.FindStringSubmatch(first)
	if match == nil {
		return nil, fail("detection", "Copilot CLI version response is unsupported", nil)
	}
	help, err := a.probe(ctx, home, "--help")
	if err != nil {
		return nil, err
	}
	return match, checkFlags(help)
}

// checkFlags fails closed when a required flag is missing. The MCP switch has
// its own message, because without it the built-in GitHub MCP server cannot be
// turned off (D3).
func checkFlags(help string) error {
	if !hasFlags(help, []string{mcpSwitch}) {
		return fail("unsupported_capability", "Copilot CLI cannot disable its built-in GitHub MCP server ("+mcpSwitch+"); refusing to run it", nil)
	}
	if !hasFlags(help, requiredFlags) {
		return fail("unsupported_capability", "Copilot CLI lacks required flags", nil)
	}
	return nil
}

// binaryState reports whether the configured binary exists. It fails closed on
// an unsupported platform, a relative path or a non-executable file.
func (a Adapter) binaryState() (bool, error) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		return false, fail("unsupported_platform", "process ownership requires Darwin or Linux", nil)
	}
	if !filepath.IsAbs(a.Binary) {
		return false, fail("detection", "configure an absolute --copilot-bin path", nil)
	}
	info, err := os.Stat(a.Binary)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil || !info.Mode().IsRegular() || info.Mode()&0111 == 0 {
		return false, fail("detection", "Copilot CLI binary must be an executable file", err)
	}
	return true, nil
}

// probe runs one bounded capability call in the private home with only the
// fixed adapter environment (no PATH, no ambient variables, no token).
func (a Adapter) probe(ctx context.Context, home string, args ...string) (string, error) {
	pctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	b := cliproc.NewLimitedBuffer(maxRecord)
	err := runProcess(pctx, cliproc.Spec{Binary: a.Binary, Args: args, Env: adapterEnvironment(home), Dir: home, Stdout: b, Policy: a.Termination})
	if err != nil || b.Overflow() {
		return "", fail("detection", "Copilot CLI capability probe failed or exceeded bounds; script-based installs (for example the npm package, #!/usr/bin/env node) cannot run with the minimal adapter environment, so configure a standalone binary", err)
	}
	return b.String(), nil
}

func hasFlags(help string, flags []string) bool {
	present := map[string]bool{}
	for _, word := range strings.Fields(help) {
		present[strings.Trim(word, ",")] = true
	}
	for _, flag := range flags {
		if !present[flag] {
			return false
		}
	}
	return true
}
