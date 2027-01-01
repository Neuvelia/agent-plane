package cliproc

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/proctree"
)

// probeTimeout bounds each capability probe (#273).
const probeTimeout = 10 * time.Second

// probeOutputLimit bounds the captured stdout of one probe; more fails closed.
const probeOutputLimit = 1 << 20

// FlagCheck is one fail-closed group of flags that must all appear in the help
// output. Message is the safe text of the unsupported_capability failure.
type FlagCheck struct {
	Flags   []string
	Message string
}

// Detector is the shared capability detection of a CLI adapter (#273). The
// adapter supplies only its provider-specific data; the mechanism (absolute
// executable binary, Darwin/Linux gate, bounded --version and help probes in a
// private HOME with only the fixed probe environment, failing closed on a
// missing flag) is the same for every CLI adapter.
type Detector struct {
	// Binary is the configured CLI path; it must be absolute.
	Binary string
	// Policy tunes how a probe's process tree is stopped.
	Policy proctree.Policy
	// Name names the CLI in failure messages ("Claude Code").
	Name string
	// DisplayName is the capability report's display name ("Claude Code CLI").
	DisplayName string
	// BinaryFlag is the CLI option that configures Binary ("--claude-bin").
	BinaryFlag string
	// Fail builds the adapter's typed error from a code suffix.
	Fail Fail
	// Run launches one probe; adapters pass their runProcess.
	Run func(context.Context, Spec) error
	// NewHome creates the private HOME (with an empty workspace) and RemoveHome
	// deletes it; both map their failures through the adapter.
	NewHome    func(workspace string) (string, error)
	RemoveHome func(home string) error
	// Environment is the complete probe environment for a private HOME.
	Environment func(home string) []string
	// Version must match the --version output and capture the version first.
	Version *regexp.Regexp
	// VersionText selects the text Version is matched against; nil uses the
	// whole output.
	VersionText func(output string) string
	// HelpArgs is the help probe's argv; nil means "--help".
	HelpArgs []string
	// FlagChecks run in order on the help output; the first failing one wins.
	FlagChecks []FlagCheck
	// Remedy follows "<Name> capability probe failed or exceeded bounds; ".
	Remedy string
	// StructuredOutput is the adapter's claim of that capability (ADR-0109); nil
	// is unknown.
	StructuredOutput *bool
}

// Detect inspects the configured binary with bounded probes. A missing binary
// is reported as unavailable; an unusable one fails closed.
func (d Detector) Detect(ctx context.Context) (agent.CapabilityReport, error) {
	supported := true
	r := agent.CapabilityReport{DisplayName: d.DisplayName, CorrectionFeedback: &supported}
	present, err := d.binaryState()
	if err != nil || !present {
		return r, err
	}
	// Probes run like Execute: a private HOME outside any workspace is both the
	// working directory and HOME, so nothing a probe writes can reach the
	// caller's directory or the real user configuration.
	home, err := d.NewHome("")
	if err != nil {
		return r, err
	}
	version, err := d.probeCapabilities(ctx, home)
	// The probe environment carries no credentials, so a failed removal leaves
	// nothing sensitive behind and must not make detection fail.
	_ = d.RemoveHome(home)
	if err != nil {
		return r, err
	}
	yes, no := true, false
	r.Available = true
	r.Version = &version
	r.Cancellation = &yes
	r.Workspace = &yes
	r.UsageReporting = &no
	r.StructuredOutput = d.StructuredOutput
	return r, nil
}

// binaryState reports whether the configured binary exists. It fails closed on
// an unsupported platform, a relative path or a non-executable file.
func (d Detector) binaryState() (bool, error) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		return false, d.Fail("unsupported_platform", "process ownership requires Darwin or Linux", nil)
	}
	if !filepath.IsAbs(d.Binary) {
		return false, d.Fail("detection", "configure an absolute "+d.BinaryFlag+" path", nil)
	}
	info, err := os.Stat(d.Binary)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil || !info.Mode().IsRegular() || info.Mode()&0111 == 0 {
		return false, d.Fail("detection", d.Name+" binary must be an executable file", err)
	}
	return true, nil
}

// probeCapabilities runs the version and help probes in home and returns the
// captured version.
func (d Detector) probeCapabilities(ctx context.Context, home string) (string, error) {
	out, err := d.probe(ctx, home, "--version")
	if err != nil {
		return "", err
	}
	if d.VersionText != nil {
		out = d.VersionText(out)
	}
	match := d.Version.FindStringSubmatch(out)
	if match == nil {
		return "", d.Fail("detection", d.Name+" version response is unsupported", nil)
	}
	helpArgs := d.HelpArgs
	if helpArgs == nil {
		helpArgs = []string{"--help"}
	}
	help, err := d.probe(ctx, home, helpArgs...)
	if err != nil {
		return "", err
	}
	return match[1], d.checkFlags(help)
}

// checkFlags fails closed with the first FlagCheck whose flags are not all
// present in help.
func (d Detector) checkFlags(help string) error {
	present := map[string]bool{}
	for _, word := range strings.Fields(help) {
		present[strings.Trim(word, ",")] = true
	}
	for _, check := range d.FlagChecks {
		for _, flag := range check.Flags {
			if !present[flag] {
				return d.Fail("unsupported_capability", check.Message, nil)
			}
		}
	}
	return nil
}

// probe runs one bounded capability call in the private home with only the
// fixed probe environment (no PATH, no ambient variables).
func (d Detector) probe(ctx context.Context, home string, args ...string) (string, error) {
	probeCtx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	out := NewLimitedBuffer(probeOutputLimit)
	err := d.Run(probeCtx, Spec{Binary: d.Binary, Args: args, Env: d.Environment(home), Dir: home, Stdout: out, Policy: d.Policy})
	if err != nil || out.Overflow() {
		return "", d.Fail("detection", d.Name+" capability probe failed or exceeded bounds; "+d.Remedy, err)
	}
	return out.String(), nil
}
