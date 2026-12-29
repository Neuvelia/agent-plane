package main

import (
	"context"
	"errors"
	"fmt"
	"runtime"

	"github.com/Neuvelia/tarmind/internal/app/orphans"
	"github.com/Neuvelia/tarmind/internal/proctree"
)

// hostProcesses is the process table of this machine, over internal/proctree.
type hostProcesses struct{}

func (hostProcesses) Host() (orphans.Host, error) {
	host, err := proctree.ReadHost()
	return orphans.Host(host), err
}

func (hostProcesses) Process(pid int) (orphans.Process, error) {
	process, err := proctree.ReadProcess(pid)
	if errors.Is(err, proctree.ErrNoProcess) {
		err = fmt.Errorf("%w: %w", orphans.ErrNoProcess, err)
	}
	return observed(process), err
}

func (hostProcesses) Groups(ctx context.Context, pgids []int) (map[int]orphans.Group, error) {
	listed, err := proctree.ListGroups(ctx, pgids)
	groups := make(map[int]orphans.Group, len(listed))
	for pgid, group := range listed {
		members := make([]orphans.Process, 0, len(group.Members))
		for _, process := range group.Members {
			members = append(members, observed(process))
		}
		groups[pgid] = orphans.Group{Members: members, Err: group.Err}
	}
	return groups, err
}

func observed(p proctree.Process) orphans.Process {
	return orphans.Process{Identity: orphans.Identity(p.Identity), Group: p.Group, Live: p.Live}
}

// The platforms the reports treat differently: only linuxGOOS lists groups well
// enough to prove a death, and windowsGOOS writes no record.
const (
	linuxGOOS   = "linux"
	windowsGOOS = "windows"
)

// hostListing is what a group listing without a live member proves on goos.
// Only Linux promises it (proctree.GroupMembers).
func hostListing(goos string) orphans.Listing {
	if goos == linuxGOOS {
		return orphans.ListingProvesDeath
	}
	return orphans.ListingMayMissMembers
}

func hostClassifier(version int) orphans.Classifier {
	return orphans.Classifier{Table: hostProcesses{}, Listing: hostListing(runtime.GOOS), Version: version}
}
