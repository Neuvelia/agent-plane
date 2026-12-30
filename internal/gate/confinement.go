package gate

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	rt "github.com/Neuvelia/tarmind/internal/runtime"
)

// Confiner makes a check command that has not started start held to limits: the
// fixed profile of confinement: required (F3.9f, ADR-0068), what the node's
// policy takes away in enforce mode, or both. It fails when that cannot be done
// for what exists now. ctx bounds what it asks the system before the start.
type Confiner interface {
	Confine(ctx context.Context, command *exec.Cmd, limits Limits) (ConfinedStart, error)
}

// Limits are what one run of a check is held to.
type Limits struct {
	// Cwd is the check's directory as preflight resolved it, or the command's
	// own where preflight resolved none.
	Cwd string
	// Writes, when set, limits writing to it and to a private temporary
	// directory.
	Writes *WriteLimit
	// Credentials makes the credential list unreadable.
	Credentials bool
	// NoNetwork leaves the command without a network. It gets a localhost of its
	// own where the system allows that.
	NoNetwork bool
}

// WriteLimit names Directories below Root, slash-separated and relative ("." is
// Root itself). An empty list leaves the temporary directory only.
type WriteLimit struct {
	Root        string
	Directories []string
}

var errNoConfiner = errors.New("this runner cannot confine a command")

// checkLimits joins what the check asks for itself with what the node's policy
// asks: each holds, so writes are the directories that lie in both sets.
func checkLimits(c config, rules rt.LaunchRules, cwd string) (Limits, error) {
	required := c.Confinement == graph.ConfinementRequired
	limits := Limits{Cwd: cwd, Credentials: required, NoNetwork: required || rules.Network == graph.ToggleOff}
	if required {
		limits.Writes = &WriteLimit{Root: cwd, Directories: []string{"."}}
	}
	if !rules.Writes.Declared {
		return limits, nil
	}
	allowed, err := policyDirectories(rules.Writes)
	if err != nil {
		return Limits{}, err
	}
	writes := &WriteLimit{Root: rules.WritesRoot, Directories: allowed}
	if required {
		writes.Directories = within(writes.Root, allowed, cwd)
	}
	limits.Writes = writes
	return limits, nil
}

// policyDirectories are the directories the paths.write patterns name. The
// kernel grants a directory, so a pattern that names one file is refused.
func policyDirectories(writes graph.PathSet) ([]string, error) {
	directories := make([]string, 0, len(writes.Rules))
	for _, rule := range writes.Rules {
		directory, isDirectory := strings.CutSuffix(rule, "/")
		if !isDirectory {
			return nil, errors.New("only directories can be granted")
		}
		directories = append(directories, directory)
	}
	return directories, nil
}

// within returns what lies both below one of directories of root and below
// only, relative to root. Both paths are resolved ones; the launcher follows no
// link below root and refuses a command whose directory is not only.
func within(root string, directories []string, only string) []string {
	both := []string{}
	for _, directory := range directories {
		granted := filepath.Join(root, filepath.FromSlash(directory))
		switch {
		case below(only, granted):
			both = append(both, directory)
		case below(granted, only):
			if relative, err := filepath.Rel(root, only); err == nil {
				both = append(both, filepath.ToSlash(relative))
			}
		}
	}
	return both
}

// below reports whether path is directory or lies under it.
func below(directory, path string) bool {
	relative, err := filepath.Rel(directory, path)
	return err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator))
}

// ConfinedStart is one confined start.
type ConfinedStart interface {
	// Await is called once after the process started and returns when the
	// command runs confined or did not run. An error with confined true means
	// that the confined command could not be executed; with false, that nothing
	// was confined. Ending the process ends the wait.
	Await() (confined bool, err error)
	// Localhost reports, after Await, that the command got a localhost of its
	// own.
	Localhost() bool
	// Close releases the start and removes its temporary directory. It is called
	// after the process ended, or instead of starting it.
	Close() error
}

// unconfinedError is a check that could not be confined: its command did not
// run, so it is no verdict, no retry and no broken check of a baseline. It wraps
// nothing, so that no start failure of the command is read out of it.
type unconfinedError struct{ reason string }

func (e unconfinedError) Error() string {
	return "the check could not be confined, so its command did not run: " + e.reason
}
func (unconfinedError) DiagnosticCode() string { return rt.CodeConfinementFailed }

// refusedError is a check that the node's policy holds and that could not be
// held: its command did not run, and the runtime blocks the node. It wraps
// nothing, as unconfinedError.
type refusedError struct {
	permission string
	reason     string
}

func (e refusedError) Error() string {
	return fmt.Sprintf("execution policy refused the launch (%s, %s); the command was not started: %s", e.permission, events.PolicyReasonEnforcementUnavailable, e.reason)
}

// PolicyViolation implements runtime.LaunchViolation.
func (e refusedError) PolicyViolation() events.PolicyViolationPayload {
	return events.PolicyViolationPayload{Permission: e.permission, Reason: events.PolicyReasonEnforcementUnavailable, Evidence: []string{}}
}

// limitedStart is the confinement of one run of a test command. The zero value
// is a command under no limit.
type limitedStart struct {
	start  ConfinedStart
	closed bool
	// limits are those of the start; rules are the node's enforced policy.
	limits Limits
	rules  rt.LaunchRules
	// leftBehind says that Close could not remove the private directory.
	leftBehind bool
	// confined and err are Await's answer; awaited says there is one.
	awaited, confined bool
	err               error
}

// confine prepares command when the check asks for confinement: required or the
// node's enforced policy limits its writes or its network. o.CheckRoot is the
// directory preflight resolved, or empty for the command's own.
func (e Executor) confine(ctx context.Context, command *exec.Cmd, c config, o rt.ExecutionObservation) (*limitedStart, error) {
	l := &limitedStart{rules: o.Launch.Enforce}
	if c.Confinement != graph.ConfinementRequired && !l.rules.Confines() {
		return l, nil
	}
	if command.Err != nil { // a command that is not found is its own start failure
		return nil, notStartedError{error: fmt.Errorf("start test command: %w", command.Err)}
	}
	// The helper, inside its namespace, could enter a directory the runner's
	// user cannot: asked as that user, this stays a start failure.
	if _, err := os.Stat(command.Dir + string(filepath.Separator) + "."); err != nil {
		return nil, notStartedError{error: fmt.Errorf("start test command: %w", pathCause(err))}
	}
	if e.Confiner == nil {
		return nil, l.unconfined(errNoConfiner)
	}
	cwd := o.CheckRoot
	if cwd == "" {
		cwd = command.Dir
	}
	limits, err := checkLimits(c, l.rules, cwd)
	if err != nil {
		return nil, l.unconfined(err)
	}
	start, err := e.Confiner.Confine(ctx, command, limits)
	if err != nil {
		return nil, l.unconfined(err)
	}
	l.start, l.limits = start, limits
	return l, nil
}

// unconfined is the error of a check that could not be confined. When the
// node's policy asked, it is the policy's refusal, also for a check that asked
// too; the permission is the one a Shell node's own command would report.
func (l *limitedStart) unconfined(cause error) error {
	if !l.rules.Confines() {
		return unconfinedError{cause.Error()}
	}
	permission := events.PolicyPermissionPathsWrite
	var network interface{ Network() bool }
	lost := errors.As(cause, &network) && network.Network()
	// required takes the network too, so it is named only when the policy asks.
	if l.rules.Network == graph.ToggleOff && (lost || !l.rules.Writes.Declared) {
		permission = events.PolicyPermissionNetwork
	}
	return refusedError{permission: permission, reason: cause.Error()}
}

// await takes the helper's answer once the process runs.
func (l *limitedStart) await() {
	if l.start == nil {
		return
	}
	l.confined, l.err = l.start.Await()
	l.awaited = true
}

// startFailure says what a failed start of the process means: with confinement
// that process is the helper, so the mechanism is what failed. A start without
// network asks for new namespaces, so that is what it is reported under.
func (l *limitedStart) startFailure(err error) error {
	var notStarted notStartedError
	if l.start == nil || !errors.As(err, &notStarted) {
		return err
	}
	if l.rules.Network == graph.ToggleOff {
		return l.unconfined(networkFailure{notStarted})
	}
	return l.unconfined(notStarted)
}

// networkFailure marks a failed start of a command that was to lose its
// network.
type networkFailure struct{ error }

func (networkFailure) Network() bool { return true }

// failure is nil when the command ran as asked.
func (l *limitedStart) failure() error {
	switch {
	case l.start == nil || l.awaited && l.confined && l.err == nil:
		return nil
	case l.confined:
		return notStartedError{error: fmt.Errorf("start test command: %w", l.err)}
	case l.err != nil:
		return l.unconfined(l.err)
	}
	return l.unconfined(errors.New("the confinement helper gave no answer"))
}

// inForce ends the reason of a check under limits with them, and says, once
// closed, that the private directory is still there.
func (l *limitedStart) inForce() string {
	if l.start == nil {
		return ""
	}
	held := []string{}
	if l.limits.NoNetwork {
		held = append(held, "network")
	}
	if l.limits.Writes != nil {
		held = append(held, "writes")
	}
	if l.limits.Credentials {
		held = append(held, "credentials")
	}
	text := "; confinement: " + strings.Join(held, ", ")
	switch {
	case !l.limits.NoNetwork:
		return text + l.cleanupNote()
	case l.start.Localhost():
		return text + "; localhost: private" + l.cleanupNote()
	}
	return text + "; localhost: unavailable" + l.cleanupNote()
}

func (l *limitedStart) cleanupNote() string {
	if l.leftBehind {
		return rt.CheckCleanupNote
	}
	return ""
}

// noted adds to the error of a check that gave no verdict that the private
// directory is still there. The error keeps what it wraps.
func (l *limitedStart) noted(err error) error {
	if !l.leftBehind {
		return err
	}
	return fmt.Errorf("%w%s", err, l.cleanupNote())
}

// close removes the private directory, once. A failure changes no verdict. Its
// text names a path that differs in every start, so only the fact is kept.
func (l *limitedStart) close() {
	if l.start == nil || l.closed {
		return
	}
	l.closed = true
	l.leftBehind = l.start.Close() != nil
}
