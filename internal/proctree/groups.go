//go:build linux || darwin

package proctree

import (
	"context"
	"slices"
)

// ListGroups answers GroupMembers for many groups with one reading of the
// process table, so that the cost does not grow with groups times processes.
// Every asked group is in the result. The error says that the reading failed as
// a whole, or that ctx ended.
//
// A group the reading does not settle is asked again alone: see answerGroups.
func ListGroups(ctx context.Context, pgids []int) (map[int]Group, error) {
	wanted := make(map[int]bool, len(pgids))
	for _, pgid := range pgids {
		if err := checkGroup(pgid); err != nil {
			return nil, err
		}
		wanted[pgid] = true
	}
	listing, err := readGroups(wanted)
	if err != nil {
		return nil, err
	}
	listing.gone, listing.alone = confirmNoGroup, GroupMembers
	return listing.answerGroups(ctx, pgids)
}

// groupListing is one reading of the process table.
type groupListing struct {
	members map[int][]Process
	// final says that a list without a live member is all GroupMembers would
	// answer: proof on Linux, never proof on macOS.
	final bool
	// gone and alone are confirmNoGroup and GroupMembers, replaced in tests.
	gone  func(pgid int) error
	alone func(pgid int) ([]Process, error)
}

// answerGroups takes from the listing what it settles: a list with a live
// member, a list without one if that is final, and the absence of a group the
// kernel confirms. Anything else is asked again alone.
func (l groupListing) answerGroups(ctx context.Context, pgids []int) (map[int]Group, error) {
	answers := make(map[int]Group, len(pgids))
	for _, pgid := range pgids {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if _, done := answers[pgid]; !done {
			answers[pgid] = l.answer(pgid)
		}
	}
	return answers, nil
}

func (l groupListing) answer(pgid int) Group {
	members := l.members[pgid]
	switch {
	case len(members) == 0:
		if l.gone(pgid) == nil {
			return Group{}
		}
	case l.final || anyLive(members):
		return Group{Members: members}
	}
	members, err := l.alone(pgid)
	return Group{Members: members, Err: err}
}

func anyLive(members []Process) bool {
	return slices.ContainsFunc(members, func(p Process) bool { return p.Live })
}
