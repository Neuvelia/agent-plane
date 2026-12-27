package orphans

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"
)

const (
	boot    = "boot-1"
	version = 1
	pid     = 100
	start   = 7
)

// fakeTable is a process table: pids not listed provably do not exist.
type fakeTable struct {
	host      Host
	hostErr   error
	processes map[int]Process
	procErr   error
	groups    map[int][]Process
	groupErr  error
}

func (f fakeTable) Host() (Host, error) { return f.host, f.hostErr }

func (f fakeTable) Process(id int) (Process, error) {
	if f.procErr != nil {
		return Process{}, f.procErr
	}
	if p, ok := f.processes[id]; ok {
		return p, nil
	}
	return Process{}, fmt.Errorf("process %d: %w", id, ErrNoProcess)
}

func (f fakeTable) Groups(_ context.Context, pgids []int) (map[int]Group, error) {
	answers := map[int]Group{}
	for _, pgid := range pgids {
		answers[pgid] = Group{Members: f.groups[pgid], Err: f.groupErr}
	}
	return answers, nil
}

func process(id int, startTime uint64, group int, live bool) Process {
	return Process{Identity: Identity{PID: id, Start: startTime}, Group: group, Live: live}
}

func machine() fakeTable {
	return fakeTable{host: Host{BootID: boot, PIDNamespace: 5}, processes: map[int]Process{}, groups: map[int][]Process{}}
}

// with puts a process and the members of its group on the machine.
func (f fakeTable) with(p Process, members ...Process) fakeTable {
	f.processes[p.PID] = p
	f.groups[p.PID] = members
	return f
}

func recordedRunner() *Runner {
	startTime := uint64(start)
	return &Runner{Version: version, PID: pid, Host: &Host{BootID: boot, PIDNamespace: 5}, StartTime: &startTime}
}

func classify(t *testing.T, table fakeTable, listing Listing, s Segment) SegmentReport {
	t.Helper()
	reports, err := Classifier{Table: table, Listing: listing, Version: version}.Classify(context.Background(), []Segment{s})
	if err != nil || len(reports) != 1 {
		t.Fatalf("%+v %v", reports, err)
	}
	return reports[0]
}

func TestRunnerStates(t *testing.T) {
	alive := func() fakeTable { return machine().with(process(pid, start, pid, true)) }
	otherBoot, otherNS, unreadableHost, unreadable := machine(), alive(), alive(), alive()
	otherBoot.host.BootID = "boot-2"
	otherNS.host.PIDNamespace = 6
	unreadableHost.hostErr = errors.New("hidepid")
	unreadable.procErr = errors.New("EPERM")
	edited := func(edit func(*Segment)) Segment {
		s := Segment{Runner: recordedRunner()}
		edit(&s)
		return s
	}
	plain := edited(func(*Segment) {})
	cases := map[string]struct {
		table   fakeTable
		segment Segment
		want    RunnerState
	}{
		"same process, live": {alive(), plain, RunnerAlive},
		// A zombie main thread with other threads running is Live (ADR-0059).
		"main thread exited only": {machine().with(process(pid, start, pid, true)), plain, RunnerAlive},
		"every thread a zombie":   {machine().with(process(pid, start, pid, false)), plain, RunnerOver},
		"pid does not exist":      {machine(), plain, RunnerOver},
		"pid reused":              {machine().with(process(pid, start+1, pid, true)), plain, RunnerOver},
		"closed":                  {alive(), edited(func(s *Segment) { s.Closed = true }), RunnerOver},
		"other boot":              {otherBoot, plain, RunnerOver},
		"other pid namespace":     {otherNS, plain, RunnerUnverifiable},
		"host unreadable":         {unreadableHost, plain, RunnerUnverifiable},
		"process unreadable":      {unreadable, plain, RunnerUnverifiable},
		"no runner line":          {alive(), edited(func(s *Segment) { s.Runner = nil }), RunnerUnverifiable},
		"unknown version":         {alive(), edited(func(s *Segment) { s.Runner.Version = 2 }), RunnerUnverifiable},
		"no host recorded":        {alive(), edited(func(s *Segment) { s.Runner.Host = nil }), RunnerUnverifiable},
		"no start time recorded":  {alive(), edited(func(s *Segment) { s.Runner.StartTime = nil }), RunnerUnverifiable},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if got := classify(t, tc.table, ListingProvesDeath, tc.segment).Runner; got != tc.want {
				t.Fatalf("runner %s, want %s", got, tc.want)
			}
		})
	}
}

type entryCase struct {
	table   fakeTable
	listing Listing
	edit    func(*Segment)
	want    EntryState
}

func entryCases() map[string]entryCase {
	leader := process(pid, start, pid, true)
	zombie := process(pid, start, pid, false)
	member := process(pid+1, start+1, pid, true)
	deadMember := process(pid+1, start+1, pid, false)
	lone := func(members ...Process) fakeTable {
		f := machine()
		f.groups[pid] = members
		return f
	}
	otherBoot, otherNS, unreadableHost := machine().with(leader, leader), machine().with(leader, leader), machine()
	otherBoot.host.BootID = "boot-2"
	otherNS.host.PIDNamespace = 6
	unreadableHost.hostErr = errors.New("hidepid")
	unreadableProcess, unreadableGroup := machine().with(leader, leader), machine().with(leader, leader)
	unreadableProcess.procErr = errors.New("EPERM")
	unreadableGroup.groupErr = errors.New("hidepid")
	noIdentity := func(s *Segment) { s.Entries[0].Identity = nil }
	linux, mac := ListingProvesDeath, ListingMayMissMembers
	return map[string]entryCase{
		"leader and group alive":           {machine().with(leader, leader), linux, nil, Confirmed},
		"zombie leader, live member":       {machine().with(zombie, zombie, member), linux, nil, Confirmed},
		"leader gone, live member":         {lone(member), linux, nil, LeaderGone},
		"reused group number":              {lone(member), mac, nil, LeaderGone},
		"no such group":                    {machine(), linux, nil, Gone},
		"no such group on macOS":           {machine(), mac, nil, Gone},
		"only zombies on Linux":            {machine().with(zombie, zombie, deadMember), linux, nil, Gone},
		"only zombies on macOS":            {machine().with(zombie, zombie, deadMember), mac, nil, Unverifiable},
		"leader gone, zombies on macOS":    {lone(deadMember), mac, nil, Unverifiable},
		"reused pid":                       {machine().with(process(pid, start+9, pid, true), leader), linux, nil, Gone},
		"reused pid on macOS":              {machine().with(process(pid, start+9, pid, true)), mac, nil, Gone},
		"moved to another group":           {machine().with(process(pid, start, pid+5, true)), linux, nil, Unverifiable},
		"other boot":                       {otherBoot, linux, nil, OtherBoot},
		"other boot, never identified":     {otherBoot, linux, noIdentity, OtherBoot},
		"never identified":                 {machine(), linux, noIdentity, Unidentified},
		"other pid namespace":              {otherNS, linux, nil, Unverifiable},
		"host unreadable":                  {unreadableHost, linux, nil, Unverifiable},
		"process unreadable":               {unreadableProcess, linux, nil, Unverifiable},
		"group unreadable":                 {unreadableGroup, linux, nil, Unverifiable},
		"no runner line":                   {machine().with(leader, leader), linux, func(s *Segment) { s.Runner = nil }, Unverifiable},
		"unknown version":                  {machine().with(leader, leader), linux, func(s *Segment) { s.Runner.Version = 2 }, Unverifiable},
		"runner without a start time":      {machine().with(leader, leader), linux, func(s *Segment) { s.Runner.StartTime = nil }, Unverifiable},
		"runner without a host":            {machine().with(leader, leader), linux, func(s *Segment) { s.Runner.Host = nil }, Unverifiable},
		"closed runner does not settle it": {machine().with(leader, leader), linux, func(s *Segment) { s.Closed = true }, Confirmed},
	}
}

func TestEntryStates(t *testing.T) {
	for name, tc := range entryCases() {
		t.Run(name, func(t *testing.T) {
			s := Segment{Runner: recordedRunner(), Entries: []Entry{{Number: 1, Kind: "shell", NodeID: "a", Identity: &Identity{PID: pid, Start: start}}}}
			if tc.edit != nil {
				tc.edit(&s)
			}
			got := classify(t, tc.table, tc.listing, s).Entries
			if len(got) != 1 || got[0].State != tc.want {
				t.Fatalf("entries %+v, want %s", got, tc.want)
			}
		})
	}
}

func TestSettledEntriesAreNotClassified(t *testing.T) {
	s := Segment{Runner: recordedRunner(), Entries: []Entry{{Number: 1, Settled: true}}}
	if got := classify(t, machine(), ListingProvesDeath, s).Entries; len(got) != 0 {
		t.Fatalf("%+v", got)
	}
}

func TestClassifyStopsWhenCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	s := Segment{Runner: recordedRunner(), Entries: []Entry{{Number: 1}}}
	if _, err := (Classifier{Table: machine(), Version: version}).Classify(ctx, []Segment{s}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestTallyCountsOrphansUnprovenAndIncompleteRuns(t *testing.T) {
	entries := func(states ...EntryState) (out []EntryReport) {
		for _, state := range states {
			out = append(out, EntryReport{State: state})
		}
		return out
	}
	var tally Tally
	tally.Add([]SegmentReport{{Runner: RunnerOver, Complete: true, ThisBoot: true, Entries: entries(Confirmed, LeaderGone, Unidentified, Gone, OtherBoot, Unverifiable)}})
	tally.Add([]SegmentReport{{Runner: RunnerOver, ThisBoot: true}, {Runner: RunnerOver, ThisBoot: true}})
	tally.Add([]SegmentReport{{Runner: RunnerOver}}) // incomplete, of another boot
	tally.Add([]SegmentReport{{Runner: RunnerAlive, ThisBoot: true, Entries: entries(Confirmed)}})
	if want := (Tally{Confirmed: 1, Unproven: 2, Incomplete: 1}); tally != want {
		t.Fatalf("%+v, want %+v", tally, want)
	}
}

// scriptedTable answers each leader read and each listing from a script, and
// repeats its last step.
type scriptedTable struct {
	fakeTable
	leaders  []error // nil: the recorded leader is there
	listings [][]Process
	listed   *[][]int
	reads    *int
}

// Process answers for the runner outside the script.
func (s scriptedTable) Process(id int) (Process, error) {
	if id == pid {
		return Process{}, ErrNoProcess
	}
	err := s.leaders[min(*s.reads, len(s.leaders)-1)]
	*s.reads++
	if err != nil {
		return Process{}, err
	}
	return process(id, start, id, true), nil
}

func (s scriptedTable) Groups(_ context.Context, pgids []int) (map[int]Group, error) {
	members := s.listings[min(len(*s.listed), len(s.listings)-1)]
	*s.listed = append(*s.listed, pgids)
	answers := map[int]Group{}
	for _, pgid := range pgids {
		answers[pgid] = Group{Members: members}
	}
	return answers, nil
}

// A leader that exits between the two readings must not be confirmed by the
// child that is left in its group.
func TestConfirmedNeedsTheLeaderInTheListingItself(t *testing.T) {
	const id = pid + 100
	leader, child := process(id, start, id, true), process(id+1, start+1, id, true)
	cases := map[string]struct {
		leaders  []error
		listings [][]Process
		want     EntryState
	}{
		"exited in between": {[]error{nil, ErrNoProcess}, [][]Process{{child}}, LeaderGone},
		"appears on retry":  {[]error{nil}, [][]Process{{child}, {leader, child}}, Confirmed},
		"never listed":      {[]error{nil}, [][]Process{{child}}, Unverifiable},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			table := scriptedTable{fakeTable: machine(), leaders: tc.leaders, listings: tc.listings, listed: new([][]int), reads: new(int)}
			s := Segment{Runner: recordedRunner(), Entries: []Entry{{Number: 1, Identity: &Identity{PID: id, Start: start}}}}
			reports, err := Classifier{Table: table, Listing: ListingProvesDeath, Version: version}.Classify(context.Background(), []Segment{s})
			if err != nil || reports[0].Entries[0].State != tc.want {
				t.Fatalf("%+v %v, want %s", reports, err, tc.want)
			}
		})
	}
}

func TestProcessGroupsAreListedOnceForAllEntries(t *testing.T) {
	table := scriptedTable{fakeTable: machine(), leaders: []error{ErrNoProcess}, listings: [][]Process{nil}, listed: new([][]int), reads: new(int)}
	entry := func(id int) Entry { return Entry{Identity: &Identity{PID: id, Start: start}} }
	segments := []Segment{
		{Runner: recordedRunner(), Entries: []Entry{entry(200), entry(201), {Settled: true, Identity: &Identity{PID: 202}}, {}}},
		{Runner: recordedRunner(), Entries: []Entry{entry(203)}},
	}
	if _, err := (Classifier{Table: table, Version: version}).Classify(context.Background(), segments); err != nil {
		t.Fatal(err)
	}
	if want := [][]int{{200, 201, 203}}; !reflect.DeepEqual(*table.listed, want) {
		t.Fatalf("listings %v, want %v", *table.listed, want)
	}
}

func TestAnUnreadableHostProvesNoBoot(t *testing.T) {
	table := machine()
	table.hostErr = errors.New("unreadable") // the value beside an error is not used
	if classify(t, table, ListingProvesDeath, Segment{Runner: recordedRunner()}).ThisBoot {
		t.Fatal("a segment cannot be of this boot when the boot is unknown")
	}
}
