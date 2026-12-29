package main

import (
	"os/exec"

	"github.com/Neuvelia/tarmind/internal/adapter/confine"
	"github.com/Neuvelia/tarmind/internal/adapter/hostprobe"
	"github.com/Neuvelia/tarmind/internal/shell"
)

// kernelConfiner gives the Shell launcher the kernel's write confinement and
// network isolation (F3.9b T8 and T9). It is composed here because adapters
// never import each other.
type kernelConfiner struct{}

// Confine implements shell.Confiner.
func (kernelConfiner) Confine(command *exec.Cmd, confinement shell.Confinement) (shell.ConfinedStart, error) {
	limits := confine.Limits{Offline: confinement.NoNetwork}
	if confinement.Writes {
		limits.Writes = &confine.WriteLimit{Root: confinement.Root, Directories: confinement.Directories}
	}
	start, err := confine.Confine(command, limits)
	if err != nil {
		return nil, err // never a typed nil in the interface
	}
	return start, nil
}

// hostFacts is the probe of this machine. Whether a command can be started
// without a network is found out by the mechanism that does it.
func hostFacts() hostprobe.Host {
	return hostprobe.Host{NetworkIsolation: confine.NetworkAvailable}
}
