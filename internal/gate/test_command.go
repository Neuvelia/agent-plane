package gate

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	rt "github.com/Neuvelia/tarmind/internal/runtime"
)

// testCommandBound limits one test command run when Executor.TestBound is zero.
const testCommandBound = 10 * time.Minute

// Declared side-effect policies of a test_command Gate (ADR-0042). They are the
// authors statement, recorded in the Check Result reason; the Gate neither
// enforces nor verifies them.
const (
	SideEffectsNone      = "none"
	SideEffectsWorkspace = "workspace_writes"
)

// Launcher checks a command against a run's launcher rules and returns the
// absolute path to start. A refusal implements runtime.LaunchViolation.
type Launcher interface {
	Launch(ctx context.Context, command, cwd string, restrictions rt.LaunchRestrictions) (string, error)
}

var errNoLauncher = errors.New("test_command is restricted by the node's policy and this runner has no launcher check")

// commandPath is what exec starts: the configured command, or under launcher
// rules the path the launcher checked. A refusal stays a refusal; a command
// that cannot be resolved is a check that could not start.
func (e Executor) commandPath(ctx context.Context, c config, restrictions rt.LaunchRestrictions) (string, error) {
	if restrictions.Empty() {
		return c.Command, nil
	}
	if e.Launcher == nil {
		return "", errNoLauncher
	}
	path, err := e.Launcher.Launch(ctx, c.Command, c.Cwd, restrictions)
	var refusal rt.LaunchViolation
	if err != nil && !errors.As(err, &refusal) {
		return "", notStartedError{error: fmt.Errorf("start test command: %w", err)}
	}
	return path, err
}

// ErrTestCommandStandalone is returned when a test_command Gate is run outside
// a loop's embedded Gate. Graph validation rejects that graph
// (E_GATE_KIND_LOOP_ONLY); the executor refuses too, so a caller that skips
// validation still cannot run author code as a standalone, "read-only" Gate.
var ErrTestCommandStandalone = errors.New("a test_command Gate runs only as a loop's embedded Gate")

// reservedAttemptEnv mirrors the Shell node's reserved variable name.
const reservedAttemptEnv = "TARMIND_ATTEMPT"

// validateTestCommand checks the static configuration of a test_command Gate.
// Bound inputs only order the check after the candidate: they never reach the
// command, its arguments, its environment or its cwd.
func validateTestCommand(c config, n graph.NodeDefinition) error {
	if c.Command == "" || strings.ContainsRune(c.Command, 0) {
		return errors.New("test_command requires a nonempty command")
	}
	if !filepath.IsAbs(c.Cwd) || filepath.Clean(c.Cwd) != c.Cwd {
		return errors.New("test_command requires a canonical absolute cwd")
	}
	if c.SideEffects != SideEffectsNone && c.SideEffects != SideEffectsWorkspace {
		return fmt.Errorf("test_command side_effects must be %s or %s", SideEffectsNone, SideEffectsWorkspace)
	}
	if err := validateConfinement(c, n); err != nil {
		return err
	}
	if err := validateTestEnv(c); err != nil {
		return err
	}
	return validateTestInput(c, n)
}

// validateConfinement accepts an absent confinement key, none and required.
func validateConfinement(c config, n graph.NodeDefinition) error {
	_, present := n.Config[graph.GateConfinementKey]
	if present && c.Confinement != graph.ConfinementNone && c.Confinement != graph.ConfinementRequired {
		return fmt.Errorf("test_command confinement must be %s or %s", graph.ConfinementNone, graph.ConfinementRequired)
	}
	return nil
}

func validateTestInput(c config, n graph.NodeDefinition) error {
	candidate, ok := n.Inputs[c.Input]
	if c.Input == "" || !ok || !candidate.Required || (candidate.Type != graph.ValueTypeString && candidate.Type != graph.ValueTypeJSON) {
		return fmt.Errorf("test_command %s must be a required string or JSON port", inputText("input", c.Input))
	}
	return nil
}

func validateTestEnv(c config) error {
	for i, name := range c.EnvAllowlist {
		if err := checkEnvName("env_allowlist", fmt.Sprintf("env_allowlist[%d]", i), name); err != nil {
			return err
		}
	}
	for i, name := range sortedKeys(c.Env) {
		if err := checkEnvName("env", fmt.Sprintf("env entry %d", i), name); err != nil {
			return err
		}
		if strings.ContainsRune(c.Env[name], 0) {
			return fmt.Errorf("%s contains a NUL byte", envText(i, name))
		}
	}
	return nil
}

// checkEnvName checks one name of field. A refused name is never quoted: the
// error says position instead.
func checkEnvName(field, position, name string) error {
	if name == "" || strings.ContainsAny(name, "=\x00") {
		return fmt.Errorf("%s is not a valid environment name", position)
	}
	if strings.EqualFold(name, reservedAttemptEnv) {
		return fmt.Errorf("%s %s is reserved for the runtime", field, reservedAttemptEnv)
	}
	return nil
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// testEnvironment is the child's whole environment: nothing is inherited except
// the named allowlist entries that are present, then explicit values, which win.
func testEnvironment(c config) []string {
	values := map[string]string{}
	for _, name := range c.EnvAllowlist {
		if value, ok := os.LookupEnv(name); ok {
			values[name] = value
		}
	}
	for name, value := range c.Env {
		for existing := range values {
			if strings.EqualFold(existing, name) {
				delete(values, existing)
			}
		}
		values[name] = value
	}
	environment := make([]string, 0, len(values))
	for _, name := range sortedKeys(values) {
		environment = append(environment, name+"="+values[name])
	}
	return environment
}

// testCommand runs the configured command and maps its exit status: 0 is
// green, any other exit is red with bounded, redacted evidence. A start
// failure, signal death, cancellation or timeout is an operational error and
// never a verdict, so a broken or hung runner cannot masquerade as a failing
// test (ADR-0042).
func (e Executor) testCommand(ctx context.Context, c config, o rt.ExecutionObservation) (events.GateCheckPayload, error) {
	var p events.GateCheckPayload
	info, err := os.Stat(c.Cwd)
	if err != nil || !info.IsDir() {
		return p, notStartedError{error: errors.New("test_command cwd must be an existing directory"), missingCwd: true}
	}
	path, err := e.commandPath(ctx, c, o.Launch)
	if err != nil {
		return p, err
	}
	capture := o.NewCheckCapture
	if capture == nil {
		capture = rt.NewCheckCapture
	}
	stdout, stderr := capture(), capture()
	if o.KeepCheckOutput != nil {
		o.KeepCheckOutput(stdout, stderr)
	}
	bounded, cancel := context.WithTimeout(ctx, e.testBound())
	defer cancel()
	cmd := newTestCommand(path, c)
	cmd.Stdout, cmd.Stderr = stdout, stderr
	limits, err := e.confine(bounded, cmd, c, o)
	if err != nil {
		return p, err
	}
	defer limits.close()
	exit, err := e.runTestProcess(ctx, bounded, cmd, limits)
	limits.close() // before the reason ends: a failed removal is told there
	if err != nil {
		return p, limits.noted(err)
	}
	p = testResult(c, exit, stdout, stderr)
	p.Reason += limits.inForce()
	return p, nil
}

func (e Executor) testBound() time.Duration {
	if e.TestBound <= 0 {
		return testCommandBound
	}
	return e.TestBound
}

// newTestCommand is the configured command, not started.
func newTestCommand(path string, c config) *exec.Cmd {
	cmd := exec.Command(path, c.Args...)
	cmd.Args[0] = c.Command
	cmd.Dir = c.Cwd
	cmd.Env = testEnvironment(c)
	cmd.WaitDelay = time.Second
	return cmd
}

// runTestProcess runs cmd to its end under bounded, the check's time limit
// within ctx, and returns its exit status.
func (e Executor) runTestProcess(ctx, bounded context.Context, cmd *exec.Cmd, limits *limitedStart) (int, error) {
	own := e.ownership()
	own.started = limits.await
	waitErr, err := runOwned(bounded, cmd, own, "test command")
	if err = limits.startFailure(err); err != nil {
		if ctx.Err() == nil && errors.Is(bounded.Err(), context.DeadlineExceeded) {
			return 0, fmt.Errorf("test command exceeded %s: %w", e.testBound(), errors.Join(context.DeadlineExceeded, err))
		}
		return 0, err
	}
	if err := limits.failure(); err != nil {
		return 0, err
	}
	return testExit(waitErr)
}

// testResult is the Check Result of a command that exited with exit.
func testResult(c config, exit int, stdout, stderr *rt.CheckCapture) events.GateCheckPayload {
	out, outOmitted := stdout.Finish()
	errs, errOmitted := stderr.Finish()
	p := events.GateCheckPayload{CheckID: c.CheckID, Kind: events.CheckKind(c.Kind), Verdict: "green",
		Reason:   fmt.Sprintf("command exited 0; declared side_effects: %s", c.SideEffects),
		Evidence: []events.GateEvidence{{Source: events.EvidenceSource(c.Kind), ExitCode: &exit, Stdout: out, Stderr: errs, StdoutOmitted: outOmitted, StderrOmitted: errOmitted}}}
	if exit != 0 {
		p.Verdict = "red"
		p.Reason = fmt.Sprintf("command exited %d; declared side_effects: %s", exit, c.SideEffects)
	}
	return p
}

// testExit returns the exit status of a leader that exited by itself. A process
// without an exit status (killed by a signal) is an operational error.
func testExit(waitErr error) (int, error) {
	if waitErr == nil {
		return 0, nil
	}
	var exit *exec.ExitError
	if errors.As(waitErr, &exit) && exit.ExitCode() > 0 {
		return exit.ExitCode(), nil
	}
	err := fmt.Errorf("test command did not report an exit status: %w", waitErr)
	if exit != nil {
		return 0, signalledError{err} // a leader that ended without an exit status
	}
	return 0, err
}

// signalledError reports a test command that a signal ended. A loop's baseline
// names it in the trace (F1.4c).
type signalledError struct{ error }

func (e signalledError) Unwrap() error      { return e.error }
func (signalledError) CheckSignalled() bool { return true }
