package shell

import (
	"errors"
	"fmt"
	"os/exec"
	"strings"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

// Write confinement (F3.9 requirement 13, F3.9b T8). The launcher asks the
// kernel mechanism for a confined start and never starts the command without
// it when the policy holds the node to its paths.write.

// WriteConfiner makes a command that has not started start confined: it and its
// descendants can write only below the given directories of root, slash-separated
// and relative ("." is root itself), and in a scratch directory of their own.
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
// when the policy does not hold the node to one, and a refusal when it does and
// the command could not be confined.
func (e Executor) confineWrites(command *exec.Cmd, cfg config, writes graph.PathSet) (ConfinedStart, error) {
	if !writes.Declared {
		return nil, nil
	}
	if e.Confiner == nil {
		return nil, unconfined(errNoConfiner)
	}
	directories := make([]string, 0, len(writes.Rules))
	for _, rule := range writes.Rules {
		directory, isDirectory := strings.CutSuffix(rule, "/")
		if !isDirectory {
			return nil, unconfined(errors.New("only directories can be granted"))
		}
		directories = append(directories, directory)
	}
	start, err := e.Confiner.Confine(command, cfg.cwd, directories)
	if err != nil {
		return nil, unconfined(err)
	}
	return start, nil
}

// unconfined is the refusal of a launch that could not be confined.
func unconfined(cause error) *LaunchRefusal {
	return &LaunchRefusal{Permission: events.PolicyPermissionPathsWrite, Reason: events.PolicyReasonEnforcementUnavailable, Cause: cause}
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
