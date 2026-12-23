package orphans

import (
	"context"
	"errors"
	"slices"
)

// ProcessTable is the machine a record is compared with.
type ProcessTable interface {
	// Host fails when the boot identity or the pid namespace cannot be read.
	Host() (Host, error)
	// Process returns ErrNoProcess only when pid provably does not exist; any
	// other error means "cannot be read".
	Process(pid int) (Process, error)
	// GroupMembers lists a process group. An empty list without an error means
	// that the kernel knows no such group.
	GroupMembers(pgid int) ([]Process, error)
}

// Listing says what a non-empty group list without a live member proves on this
// platform.
type Listing int

const (
	// ListingMayMissMembers is macOS: a member forked during the listing may be
	// missing, so such a list proves nothing.
	ListingMayMissMembers Listing = iota
	// ListingProvesDeath is Linux: such a list proves the group has no live member.
	ListingProvesDeath
)

// RunnerState says whether the runner of a segment still exists.
type RunnerState string

// The runner states of ADR-0083 decision 3.
const (
	RunnerAlive        RunnerState = "alive"
	RunnerOver         RunnerState = "over"
	RunnerUnverifiable RunnerState = "unverifiable"
)

// EntryState says what is known about a recorded process.
type EntryState string

// The entry states of ADR-0083 decision 3.
const (
	Confirmed    EntryState = "confirmed"
	LeaderGone   EntryState = "leader_gone"
	Gone         EntryState = "gone"
	OtherBoot    EntryState = "other_boot"
	Unidentified EntryState = "unidentified"
	Unverifiable EntryState = "unverifiable"
)

// Classifier compares segments with a process table.
type Classifier struct {
	Table   ProcessTable
	Listing Listing
	// Version is the record format version this build understands.
	Version int
}

// SegmentReport is the classification of one segment.
type SegmentReport struct {
	Runner RunnerState
	// RunnerPID is 0 when the runner line is missing.
	RunnerPID int
	Complete  bool
	// ThisBoot is true only if the segment provably belongs to the current boot.
	ThisBoot bool
	// Entries holds the entries that are not settled, gone ones included.
	Entries []EntryReport
}

// EntryReport is the classification of one recorded process.
type EntryReport struct {
	Number uint64
	Kind   Kind
	NodeID string
	State  EntryState
	// PID is 0 for an entry without an identity.
	PID int
}

// host is one reading of the current host.
type reading struct {
	Host
	err error
}

// Classify reports every segment. It stops with ctx's error.
func (c Classifier) Classify(ctx context.Context, segments []Segment) ([]SegmentReport, error) {
	current, err := c.Table.Host()
	here := reading{Host: current, err: err}
	reports := make([]SegmentReport, 0, len(segments))
	for _, segment := range segments {
		report := c.segment(here, segment)
		for _, entry := range segment.Entries {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if !entry.Settled {
				report.Entries = append(report.Entries, c.entry(here, segment, entry))
			}
		}
		reports = append(reports, report)
	}
	return reports, nil
}

func (c Classifier) segment(here reading, s Segment) SegmentReport {
	report := SegmentReport{Runner: c.runner(here, s), Complete: s.Complete}
	if s.Runner != nil {
		report.RunnerPID = s.Runner.PID
		report.ThisBoot = here.err == nil && s.Runner.Host != nil && s.Runner.Host.BootID == here.BootID
	}
	return report
}

// usable says whether a segment can be compared with a machine at all.
func (c Classifier) usable(r *Runner) bool {
	return r != nil && r.Version == c.Version && r.Host != nil && r.StartTime != nil
}

// runner applies the runner table: closed and another boot first, then the pid
// namespace, then the process itself.
func (c Classifier) runner(here reading, s Segment) RunnerState {
	switch {
	case !c.usable(s.Runner):
		return RunnerUnverifiable
	case s.Closed:
		return RunnerOver
	case here.err != nil:
		return RunnerUnverifiable
	case s.Runner.Host.BootID != here.BootID:
		return RunnerOver
	case s.Runner.Host.PIDNamespace != here.PIDNamespace:
		return RunnerUnverifiable
	}
	process, err := c.Table.Process(s.Runner.PID)
	switch {
	case errors.Is(err, ErrNoProcess):
		return RunnerOver
	case err != nil:
		return RunnerUnverifiable
	case process.Start != *s.Runner.StartTime || !process.Live:
		return RunnerOver
	}
	return RunnerAlive
}

// entry applies the entry table. The boot identity is compared before anything
// else; an entry without an identity needs no further comparison.
func (c Classifier) entry(here reading, s Segment, e Entry) EntryReport {
	report := EntryReport{Number: e.Number, Kind: e.Kind, NodeID: e.NodeID}
	if e.Identity != nil {
		report.PID = e.Identity.PID
	}
	switch {
	case !c.usable(s.Runner) || here.err != nil:
		report.State = Unverifiable
	case s.Runner.Host.BootID != here.BootID:
		report.State = OtherBoot
	case e.Identity == nil:
		report.State = Unidentified
	case s.Runner.Host.PIDNamespace != here.PIDNamespace:
		report.State = Unverifiable
	default:
		report.State = c.compare(*e.Identity)
	}
	return report
}

// compare looks the recorded process and its group up.
func (c Classifier) compare(id Identity) EntryState {
	leader, err := c.Table.Process(id.PID)
	switch {
	case errors.Is(err, ErrNoProcess):
		return c.group(id.PID, LeaderGone)
	case err != nil:
		return Unverifiable
	case leader.Start != id.Start:
		return Gone // the pid was free again, so the old group had emptied
	case leader.Group != id.PID:
		return Unverifiable // it no longer leads its own group
	}
	return c.group(id.PID, Confirmed)
}

// group returns alive if the group has a live member.
func (c Classifier) group(pgid int, alive EntryState) EntryState {
	members, err := c.Table.GroupMembers(pgid)
	switch {
	case err != nil:
		return Unverifiable
	case slices.ContainsFunc(members, func(p Process) bool { return p.Live }):
		return alive
	case len(members) == 0 || c.Listing == ListingProvesDeath:
		return Gone
	}
	return Unverifiable
}
