package diagnostics

import (
	"regexp"
	"slices"
	"time"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/run"
)

// unknown replaces a value outside its closed set or format where the field is
// always present.
const unknown = "unknown"

// A Go pseudo-version after a prerelease uses .0. before the timestamp.
// An ordinary prerelease must carry its own number (F3.11 requirement 2).
const (
	prereleaseLabel  = `(alpha|beta|rc)`
	prereleaseNumber = `(\.[0-9]{1,6})`
	pseudoVersion    = `(0\.|` + prereleaseLabel + prereleaseNumber + `?\.0\.)?[0-9]{14}-[0-9a-f]{12}`
)

var (
	runIDPattern        = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	graphVersionPattern = regexp.MustCompile(`^sha256-v0:[0-9a-f]{64}$`)
	platformPattern     = regexp.MustCompile(`^[a-z0-9]{1,16}$`)
	// buildVersionPattern admits three numbers, the pre-release labels of this
	// project and the pseudo-versions of the Go command. The version is stamped at
	// link time, so any other suffix could be a branch or host name.
	buildVersionPattern = regexp.MustCompile(`^v?[0-9]{1,6}(\.[0-9]{1,6}){2}` +
		`(-(dev|` + prereleaseLabel + prereleaseNumber + `|` + pseudoVersion + `))?(\+dirty)?$`)
	goVersionPattern = regexp.MustCompile(`^go[0-9]{1,3}(\.[0-9]{1,3}){0,2}((rc|beta)[0-9]{1,3})?`)
	// toolVersionPattern keeps only the leading numbers of a version a tool
	// printed: a suffix can be any text, such as a host name.
	toolVersionPattern = regexp.MustCompile(`^[0-9]{1,6}(\.[0-9]{1,6}){0,2}`)
	toolIDPattern      = regexp.MustCompile(`^[a-z][a-z_-]{0,31}$`)
)

// The closed sets of the capability report (ADR-0025). A test of the
// composition root fails when capability.Statuses or capability.Reasons gains a
// value missing here; the kinds have no list there.
var (
	toolKinds    = []string{"tool", "agent_adapter", "agent_cli"}
	toolStatuses = []string{"available", "missing", "not_configured", "unsupported_platform", "unsupported_version", "detected_no_adapter", "error"}
	toolReasons  = []string{
		"", "no_binary_configured", "not_executable", "probe_failed", "probe_timeout", "output_too_large",
		"unrecognized_version", "missing_required_flags", "platform_not_supported", "developer_tools_missing", "found_on_path",
		"no_write_limit", "no_network_limit", "no_credential_limit", "localhost_unavailable",
	}
	selfCheckReasons = []string{SelfCheckRunNotSucceeded, SelfCheckRetryMissing, SelfCheckInternal}
)

func oneOf(set []string, value, otherwise string) string {
	if i := slices.Index(set, value); i >= 0 {
		return set[i]
	}
	return otherwise
}

// matching is the part of value the pattern accepts, or unknown.
func matching(pattern *regexp.Regexp, value string) string {
	if found := pattern.FindString(value); found != "" {
		return found
	}
	return unknown
}

// utc is t in UTC, or nil for a zero time and for a year JSON cannot carry.
func utc(t time.Time) *time.Time {
	t = t.UTC()
	if t.IsZero() || t.Year() < 1 || t.Year() > 9999 {
		return nil
	}
	return &t
}

func checkRuntime(r Runtime) Runtime {
	return Runtime{Version: matching(buildVersionPattern, r.Version), GoVersion: matching(goVersionPattern, r.GoVersion)}
}

func checkCapabilities(in Capabilities) Capabilities {
	out := Capabilities{
		Version: in.Version,
		Engine: Engine{
			Version: matching(buildVersionPattern, in.Engine.Version),
			OS:      matching(platformPattern, in.Engine.OS),
			Arch:    matching(platformPattern, in.Engine.Arch),
		},
		Tools: []Tool{},
	}
	if in.CheckedAt != nil {
		out.CheckedAt = utc(*in.CheckedAt)
	}
	for _, t := range in.Tools {
		out.Tools = append(out.Tools, Tool{
			ID:      matching(toolIDPattern, t.ID),
			Kind:    oneOf(toolKinds, t.Kind, unknown),
			Status:  oneOf(toolStatuses, t.Status, unknown),
			Version: toolVersionPattern.FindString(t.Version),
			Reason:  oneOf(toolReasons, t.Reason, ""),
		})
	}
	return out
}

func checkSelfCheck(in SelfCheck) SelfCheck {
	if in.Passed {
		return SelfCheck{Passed: true}
	}
	return SelfCheck{Reason: oneOf(selfCheckReasons, in.Reason, SelfCheckInternal)}
}

func storeHealth(f StoreFacts) Store {
	if !f.Present {
		return Store{}
	}
	out := Store{Present: true, Readable: &f.Readable}
	if !f.Readable {
		return out
	}
	health := &Health{StoreFormat: f.Format, TotalBytes: f.TotalBytes, RecentRuns: []Run{}}
	for status, n := range f.StatusCounts {
		*health.RunsByStatus.counter(status) += n
	}
	health.InterruptedRuns = health.RunsByStatus.Interrupted
	health.UnreadableRuns = health.RunsByStatus.Corrupt + health.RunsByStatus.Unsupported
	if f.MaxSchema > 0 {
		health.EventSchemas = &SchemaVersions{Min: f.MinSchema, Max: f.MaxSchema}
	}
	for _, r := range f.Recent[:min(len(f.Recent), RecentRuns)] {
		// A run ID that is not a UUID is not a run the store wrote.
		if runIDPattern.MatchString(r.RunID) {
			health.RecentRuns = append(health.RecentRuns, checkRun(r))
		}
	}
	out.Health = health
	return out
}

func (c *StatusCounts) counter(status string) *int {
	switch status {
	case "running":
		return &c.Running
	case "interrupted":
		return &c.Interrupted
	case string(run.RunSucceeded):
		return &c.Succeeded
	case string(run.RunFailed):
		return &c.Failed
	case string(run.RunCancelled):
		return &c.Cancelled
	case "corrupt":
		return &c.Corrupt
	case "unsupported":
		return &c.Unsupported
	}
	return &c.Unknown
}

var runStatuses = []string{
	"running", "interrupted", string(run.RunSucceeded), string(run.RunFailed), string(run.RunCancelled), "corrupt", "unsupported",
}

func checkRun(r RunFacts) Run {
	out := Run{RunID: r.RunID, Status: oneOf(runStatuses, r.Status, unknown), StartedAt: utc(r.StartedAt)}
	if r.FinishedAt != nil {
		out.FinishedAt = utc(*r.FinishedAt)
	}
	if r.DurationMS != nil && *r.DurationMS >= 0 {
		out.DurationMS = r.DurationMS
	}
	if graphVersionPattern.MatchString(r.GraphVersion) {
		out.GraphVersion = r.GraphVersion
	}
	if run.FailureKind(r.FailureKind).Known() {
		out.FailureKind = r.FailureKind
	}
	if events.ValidReason(r.Reason) {
		out.Reason = r.Reason
	}
	return out
}
