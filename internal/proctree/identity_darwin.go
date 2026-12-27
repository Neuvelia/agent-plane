//go:build darwin

package proctree

import (
	"errors"
	"fmt"

	"golang.org/x/sys/unix"
)

// procZombie is SZOMB of <sys/proc.h>: the process exited as a whole.
const procZombie = 5

// ReadHost reads the boot identity. kern.boottime is not one: it moves when the
// clock is adjusted (ADR-0083 decision 3).
func ReadHost() (Host, error) {
	boot, err := unix.Sysctl("kern.bootsessionuuid")
	if err != nil {
		return Host{}, fmt.Errorf("reading the boot identity: %w", err)
	}
	if boot == "" {
		return Host{}, errors.New("reading the boot identity: empty value")
	}
	return Host{BootID: boot}, nil
}

// ReadProcess observes the process pid. It returns ErrNoProcess when there is
// none, and another error when it cannot be read.
func ReadProcess(pid int) (Process, error) {
	if err := checkPID(pid); err != nil {
		return Process{}, err
	}
	// The slice form tells "no such process" (empty) from a failed call.
	infos, err := unix.SysctlKinfoProcSlice("kern.proc.pid", pid)
	if err != nil {
		return Process{}, fmt.Errorf("reading process %d: %w", pid, err)
	}
	if len(infos) == 0 {
		return Process{}, confirmNoProcess(pid)
	}
	process, err := processOf(&infos[0])
	if err != nil {
		return Process{}, err
	}
	if process.PID != pid {
		return Process{}, fmt.Errorf("reading process %d: the kernel answered for %d", pid, process.PID)
	}
	return process, nil
}

// GroupMembers lists the members of the process group pgid, zombies included.
// It fails rather than return a list that may lack a member it could not read.
//
// The kernel lists first and reads each process later, so a member forked
// meanwhile may be missing. Unlike on Linux, a list without a live member is
// therefore not proof that the group has none.
func GroupMembers(pgid int) ([]Process, error) {
	if err := checkGroup(pgid); err != nil {
		return nil, err
	}
	infos, err := unix.SysctlKinfoProcSlice("kern.proc.pgrp", pgid)
	if err != nil {
		return nil, fmt.Errorf("listing process group %d: %w", pgid, err)
	}
	if len(infos) == 0 {
		return nil, confirmNoGroup(pgid)
	}
	members := make([]Process, 0, len(infos))
	for i := range infos {
		member, err := processOf(&infos[i])
		if err != nil {
			return nil, err
		}
		members = append(members, member)
	}
	return members, nil
}

// readGroups lists every process once. A process that cannot be read fails the
// listing only if it belongs to a wanted group. As with GroupMembers, a list
// without a live member is no proof; final says only that asking again gives no
// better one.
func readGroups(wanted map[int]bool) (groupListing, error) {
	infos, err := unix.SysctlKinfoProcSlice("kern.proc.all")
	if err != nil {
		return groupListing{}, fmt.Errorf("listing processes: %w", err)
	}
	groups := map[int][]Process{}
	for i := range infos {
		if !wanted[int(infos[i].Eproc.Pgid)] {
			continue
		}
		member, err := processOf(&infos[i])
		if err != nil {
			return groupListing{}, err
		}
		groups[member.Group] = append(groups[member.Group], member)
	}
	return groupListing{members: groups, final: true}, nil
}

func processOf(info *unix.KinfoProc) (Process, error) {
	pid, start := int(info.Proc.P_pid), info.Proc.P_starttime
	if start.Sec <= 0 {
		return Process{}, fmt.Errorf("process %d: no start time", pid)
	}
	return Process{
		Identity: Identity{PID: pid, Start: uint64(start.Sec)*1_000_000 + uint64(start.Usec)},
		Group:    int(info.Eproc.Pgid),
		Live:     info.Proc.P_stat != procZombie,
	}, nil
}
