package main

import (
	"errors"
	"fmt"
	"runtime"

	"agentplane/internal/app/orphans"
	"agentplane/internal/proctree"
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

func (hostProcesses) GroupMembers(pgid int) ([]orphans.Process, error) {
	listed, err := proctree.GroupMembers(pgid)
	members := make([]orphans.Process, 0, len(listed))
	for _, process := range listed {
		members = append(members, observed(process))
	}
	return members, err
}

func observed(p proctree.Process) orphans.Process {
	return orphans.Process{Identity: orphans.Identity(p.Identity), Group: p.Group, Live: p.Live}
}

// linuxGOOS names the one platform whose group listing can prove a death.
const linuxGOOS = "linux"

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
