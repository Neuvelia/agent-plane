package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"

	"github.com/Neuvelia/tarmind/internal/adapter/confine"
	"github.com/Neuvelia/tarmind/internal/adapter/hostprobe"
	"github.com/Neuvelia/tarmind/internal/capability"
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
	return checkHost.start(ctx, command, checkLimits(limits))
}

// checkMachine is what confined checks ask of this machine.
type checkMachine struct {
	profile   func(ctx context.Context, home, directory string) error
	writes    func() error
	network   func(context.Context) error
	localhost func(context.Context) error
	start     func(context.Context, *exec.Cmd, confine.Limits) (gate.ConfinedStart, error)
}

// checkHost is the kernel. Tests replace it, as onServe, to prove what is wired
// to it also where no check can be confined.
var checkHost = checkMachine{
	profile: confine.ProfileAvailable, writes: confine.Available, network: confine.NetworkAvailable,
	localhost: confine.LocalhostAvailable, start: startCheck,
}

func startCheck(ctx context.Context, command *exec.Cmd, limits confine.Limits) (gate.ConfinedStart, error) {
	start, err := confine.WithContext(ctx, command, limits)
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

// PreflightCheckConfinement implements runtime.CheckConfiner. It resolves the
// check's cwd and asks what the check needs: the whole profile for
// confinement: required, a localhost for a check that loses its network. A cwd
// that does not exist yet is probed without a directory and held against the
// credential list when the check starts.
func (e nodeExecutor) PreflightCheckConfinement(ctx context.Context, ask runtime.CheckAsk) (runtime.CheckConfinement, error) {
	root, err := hostprobe.Roots{}.Resolve(ask.Cwd)
	if err != nil {
		return runtime.CheckConfinement{}, errors.New("its cwd cannot be resolved")
	}
	if ask.Required {
		if err := probeProfile(ctx, root); err != nil {
			return runtime.CheckConfinement{}, err
		}
	}
	localhost := !ask.NoNetwork || e.askLocalhost(ctx) == nil
	return runtime.CheckConfinement{Root: root, Localhost: localhost}, nil
}

// askLocalhost asks this machine about a localhost, or takes the answer the
// executor was given to share.
func (e nodeExecutor) askLocalhost(ctx context.Context) error {
	if e.localhost != nil {
		return e.localhost(ctx)
	}
	return checkHost.localhost(ctx)
}

// localhostOnce asks about a localhost at its first call and repeats that
// answer. A localhost is a fact of the machine, so one preview asks once.
func localhostOnce() func(context.Context) error {
	var once sync.Once
	var answer error
	return func(ctx context.Context) error {
		once.Do(func() { answer = checkHost.localhost(ctx) })
		return answer
	}
}

// probeProfile asks whether a check in root can be held to the whole profile.
// Preflight and the capability report both ask here, so that they agree.
func probeProfile(ctx context.Context, root string) error {
	directory := root
	if info, err := os.Stat(directory); err != nil || !info.IsDir() {
		directory = ""
	}
	if err := checkHost.profile(ctx, os.Getenv("HOME"), directory); err != nil {
		return missingElement(ctx, err)
	}
	return nil
}

// lackingElement is the element of the profile this machine lacks: its reason
// code in the capability report and the text of the refusal.
type lackingElement struct {
	reason string
	cause  error
}

// Error is one line, as a diagnostic is; the launcher joins a refusal and its
// exit.
func (l lackingElement) Error() string {
	return strings.ReplaceAll(l.cause.Error(), "\n", "; ")
}

// missingElement names the element of the profile this machine lacks.
func missingElement(ctx context.Context, err error) error {
	var credentials interface{ Credentials() bool }
	if errors.As(err, &credentials) {
		return lackingElement{capability.ReasonNoCredentialLimit, fmt.Errorf("the credential list cannot be made unreadable: %w", err)}
	}
	if writes := checkHost.writes(); writes != nil {
		return lackingElement{capability.ReasonNoWriteLimit, fmt.Errorf("writes cannot be limited: %w", writes)}
	}
	if network := checkHost.network(ctx); network != nil {
		return lackingElement{capability.ReasonNoNetworkLimit, fmt.Errorf("the network cannot be taken away: %w", network)}
	}
	return lackingElement{capability.ReasonProbeFailed, err}
}

// confinedChecksProbe is the check_confinement row of the capability report: it
// asks what preflight asks of a check whose directory is not known.
func confinedChecksProbe(ctx context.Context) capability.Confinement {
	if err := probeProfile(ctx, ""); err != nil {
		var lacking lackingElement
		if errors.As(err, &lacking) {
			return capability.Confinement{Missing: lacking.reason}
		}
		return capability.Confinement{Missing: capability.ReasonProbeFailed}
	}
	return capability.Confinement{Proven: true, Localhost: checkHost.localhost(ctx) == nil}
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
