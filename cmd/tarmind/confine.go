package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"

	"github.com/Neuvelia/tarmind/internal/adapter/confine"
	"github.com/Neuvelia/tarmind/internal/adapter/hostprobe"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/gate"
	"github.com/Neuvelia/tarmind/internal/runtime"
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

// checkConfiner gives a test_command Gate the confinement of confinement:
// required and of the node's enforced policy (F3.9f).
type checkConfiner struct{}

// Confine implements gate.Confiner.
func (checkConfiner) Confine(ctx context.Context, command *exec.Cmd, limits gate.Limits) (gate.ConfinedStart, error) {
	start, err := confine.WithContext(ctx, command, checkLimits(limits))
	if err != nil {
		return nil, err // never a typed nil in the interface
	}
	return start, nil
}

// checkLimits maps what a check is held to onto the launcher (F3.9f
// requirements 2, 5 and 6).
func checkLimits(limits gate.Limits) confine.Limits {
	held := confine.Limits{Offline: limits.NoNetwork, Localhost: limits.NoNetwork}
	if writes := limits.Writes; writes != nil {
		held.Writes = &confine.WriteLimit{Root: writes.Root, Directories: writes.Directories, BuildCache: true}
		if writes.Root != limits.Cwd {
			held.Writes.Cwd = limits.Cwd
		}
	}
	if limits.Credentials {
		held.Credentials = &confine.CredentialLimit{Home: os.Getenv("HOME")}
	}
	return held
}

// PreflightCheckConfinement implements runtime.CheckConfiner.
func (nodeExecutor) PreflightCheckConfinement(ctx context.Context, ask runtime.CheckAsk) (runtime.CheckConfinement, error) {
	return answerCheck(ctx, ask, checkProbes{profile: probeProfile, localhost: confine.LocalhostAvailable})
}

// checkProbes is what preflight asks this machine about a check.
type checkProbes struct {
	profile   func(ctx context.Context, root string) error
	localhost func(ctx context.Context) error
}

// answerCheck resolves the check's cwd and asks what the check needs: the whole
// profile for confinement: required, a localhost for a check that loses its
// network. A cwd that does not exist yet is probed without a directory and held
// against the credential list when the check starts.
func answerCheck(ctx context.Context, ask runtime.CheckAsk, probes checkProbes) (runtime.CheckConfinement, error) {
	root, err := hostprobe.Roots{}.Resolve(ask.Cwd)
	if err != nil {
		return runtime.CheckConfinement{}, errors.New("its cwd cannot be resolved")
	}
	if ask.Required {
		if err := probes.profile(ctx, root); err != nil {
			return runtime.CheckConfinement{}, err
		}
	}
	localhost := !ask.NoNetwork || probes.localhost(ctx) == nil
	return runtime.CheckConfinement{Root: root, Localhost: localhost}, nil
}

// probeProfile asks whether a check in root can be held to the whole profile.
func probeProfile(ctx context.Context, root string) error {
	directory := root
	if info, err := os.Stat(directory); err != nil || !info.IsDir() {
		directory = ""
	}
	if err := confine.ProfileAvailable(ctx, os.Getenv("HOME"), directory); err != nil {
		// A diagnostic is one line; the launcher joins a refusal and its exit.
		return errors.New(strings.ReplaceAll(missingElement(ctx, err).Error(), "\n", "; "))
	}
	return nil
}

// missingElement names the element of the profile this machine lacks.
func missingElement(ctx context.Context, err error) error {
	var credentials interface{ Credentials() bool }
	if errors.As(err, &credentials) {
		return fmt.Errorf("the credential list cannot be made unreadable: %w", err)
	}
	if writes := confine.Available(); writes != nil {
		return fmt.Errorf("writes cannot be limited: %w", writes)
	}
	if network := confine.NetworkAvailable(ctx); network != nil {
		return fmt.Errorf("the network cannot be taken away: %w", network)
	}
	return err
}

// serveWarnings writes the preflight warnings of a served run to the server's
// stderr; nil discards them.
func serveWarnings(w io.Writer) func([]graph.Diagnostic) error {
	if w == nil {
		return nil
	}
	return func(warnings []graph.Diagnostic) error {
		_ = renderDiagnostics(w, warnings) // a closed stderr stops no run
		return nil
	}
}

// hostFacts is the probe of this machine. Whether a command can be started
// without a network is found out by the mechanism that does it.
func hostFacts() hostprobe.Host {
	return hostprobe.Host{NetworkIsolation: confine.NetworkAvailable}
}
