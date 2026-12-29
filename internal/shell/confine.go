package shell

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/Neuvelia/tarmind/internal/domain/events"
)

// Write confinement (F3.9 requirement 13, F3.9b T8). The launcher asks the
// kernel mechanism for a confined start and never starts the command without
// it when the policy holds the node to its paths.write.

// WriteConfiner makes a command that has not started start confined: it and its
// descendants can write only below the given directories of root, slash-separated
// and relative ("." is root itself), and in a scratch directory of their own.
// root is the command's directory as preflight resolved it; Confine fails when
// the command's directory is another one by now.
type WriteConfiner interface {
	Confine(command *exec.Cmd, root string, directories []string) (ConfinedStart, error)
}

// ConfinedStart is one confined start.
type ConfinedStart interface {
	// Await is called once after the process started and returns when the
	// command runs confined or did not run. An error with confined true means
	// that the confined command could not be executed; with false, that nothing
	// was confined. Ending the process ends the wait.
	Await() (confined bool, err error)
	// Close releases the start and removes its scratch directory. It is called
	// after the process ended, or instead of starting it.
	Close() error
}

var errNoConfiner = errors.New("this runner cannot limit where a command writes")

// confineWrites prepares command for the policy's paths.write. It returns nil
// when the policy does not hold the node to one. A directory the command could
// not start in is a start failure, as without a policy; anything else that
// keeps the command from being confined is a refusal.
func (e Executor) confineWrites(command *exec.Cmd, policy LaunchPolicy) (ConfinedStart, *ExecutionError) {
	if !policy.Writes.Declared {
		return nil, nil
	}
	if command.Dir != "" {
		if _, err := os.Stat(command.Dir); err != nil {
			return nil, &ExecutionError{Kind: FailureStart, Cause: err}
		}
	}
	start, err := e.confinedStart(command, policy)
	if err != nil {
		return nil, &ExecutionError{Kind: FailurePolicy, Cause: unconfined(err)}
	}
	return start, nil
}

func (e Executor) confinedStart(command *exec.Cmd, policy LaunchPolicy) (ConfinedStart, error) {
	if e.Confiner == nil {
		return nil, errNoConfiner
	}
	directories := make([]string, 0, len(policy.Writes.Rules))
	for _, rule := range policy.Writes.Rules {
		directory, isDirectory := strings.CutSuffix(rule, "/")
		if !isDirectory {
			return nil, errors.New("only directories can be granted")
		}
		directories = append(directories, directory)
	}
	return e.Confiner.Confine(command, policy.WritesRoot, directories)
}

// unconfined is the refusal of a launch that could not be confined.
func unconfined(cause error) *LaunchRefusal {
	return &LaunchRefusal{Permission: events.PolicyPermissionPathsWrite, Reason: events.PolicyReasonEnforcementUnavailable, Cause: cause}
}

// startFailure classifies a process that could not be started. With a confined
// start that process is the helper, not the node's command, so the mechanism is
// what failed; a command that does not exist was found out before.
func startFailure(start ConfinedStart, cause error) *ExecutionError {
	if start == nil {
		return &ExecutionError{Kind: FailureStart, Cause: cause}
	}
	return &ExecutionError{Kind: FailurePolicy, Cause: unconfined(cause)}
}

// awaitConfined waits until the started process runs the command confined. A nil
// start has nothing to wait for.
func awaitConfined(start ConfinedStart) *ExecutionError {
	if start == nil {
		return nil
	}
	switch confined, err := start.Await(); {
	case err == nil:
		return nil
	case confined:
		return &ExecutionError{Kind: FailureStart, Cause: err}
	default:
		return &ExecutionError{Kind: FailurePolicy, Cause: unconfined(err)}
	}
}

// closeConfined releases start. A scratch directory that cannot be removed does
// not change what the command did, so it is told on the node's stderr log.
func closeConfined(start ConfinedStart, stderr *logWriter) {
	if start == nil {
		return
	}
	if err := start.Close(); err != nil {
		_, _ = fmt.Fprintf(stderr, "tarmind: %v\n", err)
	}
}
