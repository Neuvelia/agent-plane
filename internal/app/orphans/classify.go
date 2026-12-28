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
	// Groups lists process groups from one reading of the process table. An
	// empty list without an error means that the kernel knows no such group; a
	// group missing from the answer cannot be read.
	Groups(ctx context.Context, pgids []int) (map[int]Group, error)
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
	// PID and Start are 0 for an entry without an identity.
	PID   int
	Start uint64
}

// host is one reading of the current host.
type reading struct {
	Host
	err error
}

// Classify reports every segment. It stops with ctx's error.
//
// The process groups are listed once, for all entries, and before the leaders
// are read.
func (c Classifier) Classify(ctx context.Context, segments []Segment) ([]SegmentReport, error) {
	current, err := c.Table.Host()
	here := reading{Host: current, err: err}
	groups := c.list(ctx, c.candidates(here, segments))
	reports := make([]SegmentReport, 0, len(segments))
	for _, segment := range segments {
		report := c.segment(here, segment)
		for _, entry := range segment.Entries {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if !entry.Settled {
				report.Entries = append(report.Entries, c.entry(ctx, here, segment, entry, groups))
			}
		}
		reports = append(reports, report)
	}
	if err := ctx.Err(); err != nil {
		return nil, err // the answers above may stem from a cancelled listing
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

// recorded is what the record alone decides about an entry; ok is false when the
// entry must be compared with the processes. The boot identity is compared
// before anything else; an entry without an identity needs no further look.
func (c Classifier) recorded(here reading, s Segment, e Entry) (state EntryState, ok bool) {
	switch {
	case !c.usable(s.Runner) || here.err != nil:
		return Unverifiable, true
	case s.Runner.Host.BootID != here.BootID:
		return OtherBoot, true
	case e.Identity == nil:
		return Unidentified, true
	case s.Runner.Host.PIDNamespace != here.PIDNamespace:
		return Unverifiable, true
	}
	return "", false
}

// candidates are the groups the entries have to be compared with.
func (c Classifier) candidates(here reading, segments []Segment) []int {
	var pgids []int
	for _, s := range segments {
		for _, e := range s.Entries {
			if _, ok := c.recorded(here, s, e); !ok && !e.Settled {
				pgids = append(pgids, e.Identity.PID)
			}
		}
	}
	return pgids
}

// list never fails: a group that cannot be listed reads unverifiable.
func (c Classifier) list(ctx context.Context, pgids []int) map[int]Group {
	if len(pgids) == 0 {
		return nil
	}
	groups, err := c.Table.Groups(ctx, pgids)
	if err != nil {
		return nil
	}
	return groups
}

// entry applies the entry table.
func (c Classifier) entry(ctx context.Context, here reading, s Segment, e Entry, groups map[int]Group) EntryReport {
	report := EntryReport{Number: e.Number, Kind: e.Kind, NodeID: e.NodeID}
	if e.Identity != nil {
		report.PID, report.Start = e.Identity.PID, e.Identity.Start
	}
	state, ok := c.recorded(here, s, e)
	if !ok {
		state = c.compare(ctx, *e.Identity, groups)
	}
	report.State = state
	return report
}

// compare looks the recorded process and its group up. The listing was made
// before the leader is read, so a leader that exited or appeared in between
// makes the two disagree; then both are read again, once.
func (c Classifier) compare(ctx context.Context, id Identity, groups map[int]Group) EntryState {
	group, listed := groups[id.PID]
	if state, settled := c.judge(id, group, listed); settled {
		return state
	}
	group, listed = c.list(ctx, []int{id.PID})[id.PID]
	if state, settled := c.judge(id, group, listed); settled {
		return state
	}
	return Unverifiable
}

// judge is not settled when a live leader was read that the listing does not
// show: only a listing that itself holds the recorded process leading its group
// confirms it.
func (c Classifier) judge(id Identity, group Group, listed bool) (state EntryState, settled bool) {
	leader, err := c.Table.Process(id.PID)
	switch {
	case errors.Is(err, ErrNoProcess):
		return c.groupState(group, listed, LeaderGone), true
	case err != nil:
		return Unverifiable, true
	case leader.Start != id.Start:
		return Gone, true // the pid was free again, so the old group had emptied
	case leader.Group != id.PID:
		return Unverifiable, true // it no longer leads its own group
	}
	return c.led(leader, group, listed)
}

// led judges the group of a recorded process that was just read as its leader.
func (c Classifier) led(leader Process, group Group, listed bool) (state EntryState, settled bool) {
	if !listed || group.Err != nil {
		return Unverifiable, true
	}
	holds := slices.ContainsFunc(group.Members, func(p Process) bool {
		return p.Identity == leader.Identity && p.Group == leader.Group
	})
	switch {
	case holds:
		return c.groupState(group, listed, Confirmed), true
	case leader.Live || anyLive(group.Members):
		return "", false
	}
	return c.groupState(group, listed, Confirmed), true
}

func anyLive(members []Process) bool {
	return slices.ContainsFunc(members, func(p Process) bool { return p.Live })
}

// groupState returns alive if the group has a live member.
func (c Classifier) groupState(group Group, listed bool, alive EntryState) EntryState {
	switch {
	case !listed || group.Err != nil:
		return Unverifiable
	case anyLive(group.Members):
		return alive
	case len(group.Members) == 0 || c.Listing == ListingProvesDeath:
		return Gone
	}
	return Unverifiable
}
