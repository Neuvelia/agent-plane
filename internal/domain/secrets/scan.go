package secrets

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"maps"
	"slices"
)

// Workspace scan vocabulary (F3.8 requirement 13, ADR-0029). The domain owns
// only the typed facts and the pure matching rule; reading files is an adapter
// concern (internal/adapter/secretscan), and deciding what the facts mean for a
// run is the runtime's.

// ErrUnobservable means a scan cannot be performed or has no evidence of which
// files changed (no Git evidence, unsupported platform). It is a fact about the
// observation, not a finding: callers record "unobserved", never "clean".
var ErrUnobservable = errors.New("no workspace change evidence")

// ErrInvalidScanTarget marks a scan target with an illegal name or no value.
// The error never carries the value.
var ErrInvalidScanTarget = errors.New("scan target needs a valid secret name and a non-empty value")

// Default scan bounds (F3.8 requirement 13). Files counts the first paths in
// sorted order, not files successfully opened.
const (
	MaxScanFiles      = 256
	MaxScanFileBytes  = 8 << 20
	MaxScanTotalBytes = 32 << 20
)

// ScanLimits bounds one scan. A path or byte that exceeds a limit is reported
// as a ScanGap; it is never skipped silently.
type ScanLimits struct {
	Files      int
	FileBytes  int64
	TotalBytes int64
}

// ErrInvalidScanLimits marks a negative limit. Zero is valid and makes every
// path or byte a gap.
var ErrInvalidScanLimits = errors.New("scan limits must not be negative")

// Validate rejects negative limits, which a scanner could not honour safely.
func (l ScanLimits) Validate() error {
	if l.Files < 0 || l.FileBytes < 0 || l.TotalBytes < 0 {
		return ErrInvalidScanLimits
	}
	return nil
}

// DefaultScanLimits returns the limits the specification names.
func DefaultScanLimits() ScanLimits {
	return ScanLimits{Files: MaxScanFiles, FileBytes: MaxScanFileBytes, TotalBytes: MaxScanTotalBytes}
}

// ScanTarget is one granted secret to look for: its declared name and its raw
// value. It formats as ScanTarget(<name>) under every fmt verb and refuses JSON
// and text marshaling, like Value. Only Value().Reveal() reads the plaintext.
type ScanTarget struct {
	name  string
	value Value
}

// NewScanTarget validates name with ValidName and requires a non-empty value.
func NewScanTarget(name string, value Value) (ScanTarget, error) {
	if !ValidName(name) || value.Reveal() == "" {
		return ScanTarget{}, ErrInvalidScanTarget
	}
	return ScanTarget{name: name, value: value}, nil
}

// Name returns the declared secret name; it is safe to record.
func (t ScanTarget) Name() string { return t.name }

// Value returns the opaque value. It exists for scanners: reading its plaintext
// is the one sanctioned use of Reveal outside child-process hand-off.
func (t ScanTarget) Value() Value { return t.value }

// String implements fmt.Stringer and never reveals the value.
func (t ScanTarget) String() string { return fmt.Sprintf("ScanTarget(%s)", t.name) }

// GoString implements fmt.GoStringer and never reveals the value.
func (t ScanTarget) GoString() string { return t.String() }

// Format implements fmt.Formatter so that no verb prints the value.
func (t ScanTarget) Format(f fmt.State, _ rune) { _, _ = f.Write([]byte(t.String())) }

// MarshalJSON always fails: a scan target must never enter an event or payload.
func (ScanTarget) MarshalJSON() ([]byte, error) { return nil, errValueNotSerializable }

// MarshalText always fails for the same reason as MarshalJSON.
func (ScanTarget) MarshalText() ([]byte, error) { return nil, errValueNotSerializable }

// Match returns, sorted and without duplicates, the names of the targets whose
// raw value occurs in data. The comparison is byte-exact and has no encoded form
// (v0 scans raw values only). A value with surrounding white space is searched
// without it when that leaves at least MinFormLength bytes, as Forms does.
func Match(data []byte, targets []ScanTarget) []string {
	var names []string
	for _, target := range targets {
		sought := []byte(target.value.Reveal())
		if len(sought) == 0 {
			continue // the zero ScanTarget would otherwise match everything
		}
		if trimmed := bytes.TrimSpace(sought); len(trimmed) >= MinFormLength {
			sought = trimmed // data that holds the whole value holds this too
		}
		if bytes.Contains(data, sought) {
			names = append(names, target.name)
		}
	}
	slices.Sort(names)
	return slices.Compact(names)
}

// ScanFinding names a path whose content contains a granted secret and the
// secret's declared name. It carries no value and no matched bytes.
type ScanFinding struct {
	Path   string
	Secret string
}

// ScanGapReason is the closed vocabulary of reasons a path was not fully
// examined.
type ScanGapReason string

// Scan gap reasons.
const (
	GapFileTooLarge       ScanGapReason = "file_too_large"
	GapFileLimitReached   ScanGapReason = "file_limit_reached"
	GapTotalBudgetReached ScanGapReason = "total_budget_exhausted"
	GapNotRegularFile     ScanGapReason = "not_regular_file"
	GapUnreadable         ScanGapReason = "unreadable"
	// What the search before a retry does not read (ADR-0029, amendment
	// 2026-12-31): content that only Git holds.
	GapRunStartUnknown  ScanGapReason = "run_start_commit_unknown"
	GapCommittedContent ScanGapReason = "commits_since_run_start_not_searched"
	GapStagedContent    ScanGapReason = "staged_content_not_searched"
	GapListingWarned    ScanGapReason = "git_warned_while_listing"
)

// RunStart is the commit that HEAD of the repository of the graph named when
// the run started, as run_started records it: RepoID identifies that work tree.
// The zero value is a commit nothing recorded.
type RunStart struct{ RepoID, Commit string }

// ScanGap counts the paths left unexamined for one reason. A report with gaps is
// incomplete, which is different from clean.
type ScanGap struct {
	Reason ScanGapReason
	Count  uint64
}

// ScanReport is the outcome of one scan: findings sorted by path then secret
// name, gaps sorted by reason, and the number of paths whose content was
// examined. Changed lists, sorted, the workspace-relative paths the window saw
// change; the execution policy checks them against a node's paths.write (F3.9a
// T6b). It holds no secret value.
type ScanReport struct {
	Findings []ScanFinding
	Gaps     []ScanGap
	Examined uint64
	Changed  []string
	// Unread names files that GapUnreadable and GapNotRegularFile count, a
	// path that holds a value withheld. It serves the message of a block; no
	// event carries it.
	Unread []string
}

// Merge is one report of two observations: the findings of both once, sorted,
// the gaps counted together and the examined paths added. Changed is left out.
func Merge(a, b ScanReport) ScanReport {
	findings := slices.Concat(a.Findings, b.Findings)
	slices.SortFunc(findings, func(x, y ScanFinding) int {
		return cmp.Or(cmp.Compare(x.Path, y.Path), cmp.Compare(x.Secret, y.Secret))
	})
	counts := map[ScanGapReason]uint64{}
	for _, gap := range slices.Concat(a.Gaps, b.Gaps) {
		counts[gap.Reason] += gap.Count
	}
	var gaps []ScanGap
	for _, reason := range slices.Sorted(maps.Keys(counts)) {
		gaps = append(gaps, ScanGap{Reason: reason, Count: counts[reason]})
	}
	return ScanReport{Findings: slices.Compact(findings), Gaps: gaps, Examined: a.Examined + b.Examined,
		Unread: slices.Concat(a.Unread, b.Unread)}
}

// WithheldPath stands for a finding's path when the path itself holds a granted
// value.
const WithheldPath = "(file name withheld)"
