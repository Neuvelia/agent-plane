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
// required (F3.9f).
type checkConfiner struct{}

// Confine implements gate.Confiner.
func (checkConfiner) Confine(ctx context.Context, command *exec.Cmd, root string) (gate.ConfinedStart, error) {
	return checkHost.start(ctx, command, checkLimits(root))
}

// checkMachine is what confined checks ask of this machine.
type checkMachine struct {
	profile   func(ctx context.Context, home, directory string) error
	localhost func(context.Context) error
	start     func(context.Context, *exec.Cmd, confine.Limits) (gate.ConfinedStart, error)
}

// checkHost is the kernel. Tests replace it, as onServe, to prove what is wired
// to it also where no check can be confined.
var checkHost = checkMachine{profile: confine.ProfileAvailable, localhost: confine.LocalhostAvailable, start: startCheck}

func startCheck(ctx context.Context, command *exec.Cmd, limits confine.Limits) (gate.ConfinedStart, error) {
	start, err := confine.WithContext(ctx, command, limits)
	if err != nil {
		return nil, err // never a typed nil in the interface
	}
	return start, nil
}

// checkLimits is the fixed profile of a confined check (F3.9f requirement 2).
func checkLimits(root string) confine.Limits {
	return confine.Limits{
		Writes:      &confine.WriteLimit{Root: root, Directories: []string{"."}, BuildCache: true},
		Credentials: &confine.CredentialLimit{Home: os.Getenv("HOME")},
		Offline:     true,
		Localhost:   true,
	}
}

// PreflightCheckConfinement implements runtime.CheckConfiner. A cwd that does
// not exist yet is probed without a directory and held against the credential
// list when the check starts.
func (nodeExecutor) PreflightCheckConfinement(ctx context.Context, cwd string) (runtime.CheckConfinement, error) {
	root, err := hostprobe.Roots{}.Resolve(cwd)
	if err != nil {
		return runtime.CheckConfinement{}, errors.New("its cwd cannot be resolved")
	}
	directory := root
	if info, err := os.Stat(directory); err != nil || !info.IsDir() {
		directory = ""
	}
	if err := checkHost.profile(ctx, os.Getenv("HOME"), directory); err != nil {
		// A diagnostic is one line; the launcher joins a refusal and its exit.
		return runtime.CheckConfinement{}, errors.New(strings.ReplaceAll(missingElement(ctx, err).Error(), "\n", "; "))
	}
	return runtime.CheckConfinement{Root: root, Localhost: checkHost.localhost(ctx) == nil}, nil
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
