package shell

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strconv"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

// Launcher checks (F3.9 requirement 12, F3.9a T5). The configured command is
// resolved once to an absolute path, the launcher checks that path and the
// child is started from that same path in every mode. The lookup uses the
// runner's PATH: a PATH entry in the node's env never changes which binary is
// checked or launched (owner decision 2026-12-22 on #407).

// FailurePolicy means the node's execution policy refused the launch; the
// process was never started. The cause is a *LaunchRefusal.
const FailurePolicy FailureKind = "policy"

// LaunchPolicy is the launcher part of a node's effective execution policy
// that this node run enforces. The zero value enforces nothing. Only a run
// that applies the shell or commands permission (enforce mode, state
// prevented) sets it; the runtime then fails a refused node as policy_blocked
// (F3.9a T6a).
type LaunchPolicy struct {
	Shell    graph.Toggle
	Commands graph.CommandSet
	// Writes, when declared, holds the command to these directories
	// (Executor.Confiner); every rule names a directory.
	Writes graph.PathSet
	// WritesRoot is the node's cwd as preflight resolved it: Writes starts there.
	WritesRoot string
	// Network, when off, starts the command without any network interface
	// (Executor.Confiner).
	Network graph.Toggle
	// Mechanism, when set, is asked just before launch whether the enforcement
	// the preflight counted on is still available (spec A5). Nil means the
	// checks need nothing beyond this launcher.
	Mechanism Enforcement
}

// Enforcement is the mechanism a restricted launch depends on. Available
// returns an error when it can no longer enforce, and the launch then fails
// closed: the process is never started unconfined.
type Enforcement interface {
	Available(ctx context.Context) error
}

// LaunchRefusal is why a restricted launch was refused. Permission and Reason
// use the policy_violation vocabulary (events.PolicyPermission*,
// events.PolicyReason*). The text never quotes the command.
type LaunchRefusal struct {
	Permission string
	Reason     string
	// Path is the resolved absolute path a commands refusal checked; it is
	// empty when the launch was refused before the command was resolved.
	Path string
	// Cause is the mechanism's error for enforcement_unavailable, else nil.
	Cause error
}

// PolicyViolation reports the refusal as a policy_violation fact with the
// checked path, if any, as its evidence. The outcome is left empty: the
// runtime decides whether the refusal blocked the node or was only recorded.
func (r *LaunchRefusal) PolicyViolation() events.PolicyViolationPayload {
	evidence := []string{}
	if r.Path != "" {
		evidence = append(evidence, r.Path)
	}
	return events.PolicyViolationPayload{Permission: r.Permission, Reason: r.Reason, Evidence: evidence}
}

func (r *LaunchRefusal) Error() string {
	text := fmt.Sprintf("execution policy refused the launch (%s, %s); the command was not started", r.Permission, r.Reason)
	if r.Cause != nil {
		text += ": " + r.Cause.Error()
	}
	return text
}

func (r *LaunchRefusal) Unwrap() error { return r.Cause }

// restricts reports whether the policy refuses anything at launch.
func (p LaunchPolicy) restricts() bool {
	return p.Shell == graph.ToggleOff || p.Commands.Declared
}

// firstPermission names the permission a mechanism failure is reported under.
func (p LaunchPolicy) firstPermission() string {
	if p.Shell == graph.ToggleOff {
		return events.PolicyPermissionShell
	}
	return events.PolicyPermissionCommands
}

// admitProcess runs the checks that do not need the resolved command: the
// mechanism is still available (fail closed) and shell is not off.
func (p LaunchPolicy) admitProcess(ctx context.Context) error {
	if !p.restricts() {
		return nil
	}
	if p.Mechanism != nil {
		if err := p.Mechanism.Available(ctx); err != nil {
			return &LaunchRefusal{Permission: p.firstPermission(), Reason: events.PolicyReasonEnforcementUnavailable, Cause: err}
		}
	}
	if p.Shell == graph.ToggleOff {
		return &LaunchRefusal{Permission: events.PolicyPermissionShell, Reason: events.PolicyReasonLaunchRefused}
	}
	return nil
}

// admitCommand checks the resolved absolute path against the commands
// allowlist. A declared empty allowlist allows no command.
func (p LaunchPolicy) admitCommand(path string) error {
	if !p.Commands.Declared || allowlisted(path, p.Commands.Names) {
		return nil
	}
	return &LaunchRefusal{Permission: events.PolicyPermissionCommands, Reason: events.PolicyReasonLaunchRefused, Path: path}
}

// LaunchAudit holds launcher restrictions a node run only records (audit
// mode, F3.9 requirement 11): the launch they would refuse still starts, and
// Record receives each refusal before the process starts: shell before the
// command is resolved, commands after. The zero value records nothing.
type LaunchAudit struct {
	Shell    graph.Toggle
	Commands graph.CommandSet
	Record   func(*LaunchRefusal)
}

// observeProcess records a shell: off refusal; it never stops the launch.
func (a LaunchAudit) observeProcess() {
	if a.Record != nil && a.Shell == graph.ToggleOff {
		a.Record(&LaunchRefusal{Permission: events.PolicyPermissionShell, Reason: events.PolicyReasonLaunchRefused})
	}
}

// observeCommand records a commands refusal of the resolved path; it never
// stops the launch.
func (a LaunchAudit) observeCommand(path string) {
	if a.Record == nil {
		return
	}
	var refusal *LaunchRefusal
	if errors.As((LaunchPolicy{Commands: a.Commands}).admitCommand(path), &refusal) {
		a.Record(refusal)
	}
}

// allowlisted compares the canonical form of path with the canonical form of
// each entry (canonicalCommandPath, per platform). A bare entry is resolved
// through the same runner PATH lookup as the command, so a local file that
// only shares the name does not match. An entry or path that cannot be
// resolved, or has a refused form, matches nothing.
func allowlisted(path string, entries []string) bool {
	launched, err := canonicalCommandPath(path)
	if err != nil {
		return false
	}
	for _, entry := range entries {
		resolved, err := lookPathAbsolute(entry)
		if err != nil {
			continue
		}
		allowed, err := canonicalCommandPath(resolved)
		if err == nil && sameCommandPath(launched, allowed) {
			return true
		}
	}
	return false
}

// ResolveLaunch applies the launcher checks to a command another runner starts
// (a loop's test_command Gate) and returns the absolute path to start. A
// refusal wraps a *LaunchRefusal.
func ResolveLaunch(ctx context.Context, command, cwd string, policy LaunchPolicy, audit LaunchAudit) (string, error) {
	path, err := launchPath(ctx, config{command: command, cwd: cwd}, policy, audit)
	if err != nil {
		return "", err.Cause
	}
	return path, nil
}

// launchPath applies the launcher checks and returns the absolute path to
// start. A refusal is FailurePolicy; a command that cannot be resolved is
// FailureStart, as when exec.Cmd.Start could not find it. Audited rules only
// record what they would refuse.
func launchPath(ctx context.Context, cfg config, policy LaunchPolicy, audit LaunchAudit) (string, *ExecutionError) {
	if err := policy.admitProcess(ctx); err != nil {
		return "", &ExecutionError{Kind: FailurePolicy, Cause: err}
	}
	audit.observeProcess()
	path, err := resolveCommand(cfg.command, cfg.cwd)
	if err != nil {
		return "", &ExecutionError{Kind: FailureStart, Cause: err}
	}
	if err := policy.admitCommand(path); err != nil {
		return "", &ExecutionError{Kind: FailurePolicy, Cause: err}
	}
	audit.observeCommand(path)
	return path, nil
}

var errCommandNotAbsolute = errors.New("command did not resolve to an absolute path")

// resolveCommand resolves the configured command once, as exec.Command and
// exec.Cmd.Start did before T5: a bare name through the runner's PATH, a name
// with a separator against cwd (itself relative to the runner directory).
func resolveCommand(command, cwd string) (string, error) {
	if filepath.Base(command) == command || filepath.IsAbs(command) {
		return lookPathAbsolute(command)
	}
	path, err := commandUnderCwd(cwd, command)
	if err != nil {
		return "", err
	}
	return lookPathAbsolute(path)
}

// lookPathAbsolute is exec.LookPath that also refuses a relative result, so a
// relative PATH entry can never decide the launched binary.
func lookPathAbsolute(name string) (string, error) {
	path, err := exec.LookPath(name)
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(path) {
		return "", errCommandNotAbsolute
	}
	return path, nil
}

// environment holds the child variables built before launch: mapped inputs and
// granted secrets.
type environment struct {
	input   []string
	granted []string
}

// newCommand builds the child that starts the resolved absolute path (F3.9
// requirement 12) with argv[0] still the configured command, and an explicit
// environment: configured values, mapped inputs, the granted secrets, then the
// loop attempt number.
func newCommand(path string, cfg config, attempt int, env environment) *exec.Cmd {
	cmd := exec.Command(path, cfg.args...)
	cmd.Args[0] = cfg.command
	cmd.Dir = cfg.cwd
	cmd.Env = append(buildEnvironment(cfg), env.input...)
	cmd.Env = append(cmd.Env, env.granted...)
	if attempt > 0 {
		cmd.Env = append(cmd.Env, AttemptEnv+"="+strconv.Itoa(attempt))
	}
	return cmd
}
