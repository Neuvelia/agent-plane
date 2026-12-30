package gate

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"

	"github.com/Neuvelia/tarmind/internal/domain/graph"
	rt "github.com/Neuvelia/tarmind/internal/runtime"
)

// Confiner makes a check command that has not started start held to the fixed
// profile of confinement: required (F3.9f, ADR-0068): no network but a
// localhost of its own, writes below root and a private temporary directory
// only, and the credential list unreadable. It fails when that cannot be done
// for what exists now. ctx bounds what it asks the system before the start.
type Confiner interface {
	Confine(ctx context.Context, command *exec.Cmd, root string) (ConfinedStart, error)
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

// limitedStart is the confinement of one run of a test command. The zero value
// is a command that asks for none.
type limitedStart struct {
	start  ConfinedStart
	closed bool
	// confined and err are Await's answer; awaited says there is one.
	awaited, confined bool
	err               error
}

// confine prepares command when the check asks for confinement: required. root
// is the directory preflight resolved, or empty for the command's own.
func (e Executor) confine(ctx context.Context, command *exec.Cmd, c config, root string) (*limitedStart, error) {
	if c.Confinement != graph.ConfinementRequired {
		return &limitedStart{}, nil
	}
	if command.Err != nil { // a command that is not found is its own start failure
		return nil, notStartedError{error: fmt.Errorf("start test command: %w", command.Err)}
	}
	if e.Confiner == nil {
		return nil, unconfinedError{"this runner cannot confine a command"}
	}
	if root == "" {
		root = command.Dir
	}
	start, err := e.Confiner.Confine(ctx, command, root)
	if err != nil {
		return nil, unconfinedError{err.Error()}
	}
	return &limitedStart{start: start}, nil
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
// that process is the helper, so the mechanism is what failed.
func (l *limitedStart) startFailure(err error) error {
	var notStarted notStartedError
	if l.start != nil && errors.As(err, &notStarted) {
		return unconfinedError{notStarted.Error()}
	}
	return err
}

// failure is nil when the command ran as asked.
func (l *limitedStart) failure() error {
	switch {
	case l.start == nil || l.awaited && l.confined && l.err == nil:
		return nil
	case l.confined:
		return notStartedError{error: fmt.Errorf("start test command: %w", l.err)}
	case l.err != nil:
		return unconfinedError{l.err.Error()}
	}
	return unconfinedError{"the confinement helper gave no answer"}
}

// inForce ends the reason of a check under limits with them. The text is the
// same for every run of a check on one machine.
func (l *limitedStart) inForce() string {
	if l.start == nil {
		return ""
	}
	const limits = "; confinement: network, writes, credentials; localhost: "
	const noLocalhost = limits + "unavailable"
	if l.start.Localhost() {
		return limits + "private"
	}
	return noLocalhost
}

// close removes the temporary directory, once. One that cannot be removed does
// not change what the command did, so it is told in the check's stderr.
func (l *limitedStart) close(stderr io.Writer) {
	if l.start == nil || l.closed {
		return
	}
	l.closed = true
	if err := l.start.Close(); err != nil {
		_, _ = fmt.Fprintf(stderr, "tarmind: %v\n", err)
	}
}
