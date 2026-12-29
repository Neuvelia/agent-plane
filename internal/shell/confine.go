package shell

import (
	"errors"
	"fmt"
	"os/exec"
	"strings"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

// Kernel confinement (F3.9 requirements 13 and 14, F3.9b T8 and T9). The
// launcher asks the kernel mechanism for a confined start and never starts the
// command without it when the policy holds the node to its paths.write or takes
// its network away.

// Confiner makes a command that has not started start confined: it and its
// descendants are held to the Confinement. Confine fails when that cannot be
// done for what exists now.
type Confiner interface {
	Confine(command *exec.Cmd, confinement Confinement) (ConfinedStart, error)
}

// Confinement is what one start is held to.
type Confinement struct {
	// Writes, when true, limits writing to Directories of Root and to a scratch
	// directory of the command's own. The directories are slash-separated and
	// relative ("." is Root itself). Root is the command's directory as preflight
	// resolved it; Confine fails when the command's directory is another one by
	// now.
	Writes      bool
	Root        string
	Directories []string
	// NoNetwork leaves the command without any network interface.
	NoNetwork bool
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

var errNoConfiner = errors.New("this runner cannot confine a command")

// confine prepares command for the policy's paths.write and network. It returns
// nil when the policy asks for neither. A directory the user cannot enter is a
// start failure, as without a policy; anything else that keeps the command from
// being confined is a refusal.
func (e Executor) confine(command *exec.Cmd, policy LaunchPolicy) (ConfinedStart, *ExecutionError) {
	if !policy.Writes.Declared && policy.Network != graph.ToggleOff {
		return nil, nil
	}
	if err := checkDirectory(command.Dir); err != nil {
		return nil, &ExecutionError{Kind: FailureStart, Cause: err}
	}
	start, err := e.confinedStart(command, policy)
	if err != nil {
		return nil, &ExecutionError{Kind: FailurePolicy, Cause: unconfined(policy.confinedPermission(), err)}
	}
	return start, nil
}

func (e Executor) confinedStart(command *exec.Cmd, policy LaunchPolicy) (ConfinedStart, error) {
	if e.Confiner == nil {
		return nil, errNoConfiner
	}
	confinement := Confinement{Writes: policy.Writes.Declared, Root: policy.WritesRoot, NoNetwork: policy.Network == graph.ToggleOff}
	for _, rule := range policy.Writes.Rules {
		directory, isDirectory := strings.CutSuffix(rule, "/")
		if !isDirectory {
			return nil, errors.New("only directories can be granted")
		}
		confinement.Directories = append(confinement.Directories, directory)
	}
	return e.Confiner.Confine(command, confinement)
}

// confinedPermission names the permission a failure to confine is reported
// under.
func (p LaunchPolicy) confinedPermission() string {
	if p.Writes.Declared {
		return events.PolicyPermissionPathsWrite
	}
	return events.PolicyPermissionNetwork
}

// unconfined is the refusal of a launch that could not be confined. A cause
// that says the network limit is what failed decides the permission.
func unconfined(permission string, cause error) *LaunchRefusal {
	var network interface{ Network() bool }
	if errors.As(cause, &network) && network.Network() {
		permission = events.PolicyPermissionNetwork
	}
	return &LaunchRefusal{Permission: permission, Reason: events.PolicyReasonEnforcementUnavailable, Cause: cause}
}

// startFailure classifies a process that could not be started. With a confined
// start that process is the helper, not the node's command, so the mechanism is
// what failed; a command that does not exist was found out before. A start
// without network asks the kernel for new namespaces, so that is what a failed
// start is reported under.
func startFailure(start ConfinedStart, policy LaunchPolicy, cause error) *ExecutionError {
	if start == nil {
		return &ExecutionError{Kind: FailureStart, Cause: cause}
	}
	permission := policy.confinedPermission()
	if policy.Network == graph.ToggleOff {
		permission = events.PolicyPermissionNetwork
	}
	return &ExecutionError{Kind: FailurePolicy, Cause: unconfined(permission, cause)}
}

// awaitConfined waits until the started process runs the command confined. A nil
// start has nothing to wait for.
func awaitConfined(start ConfinedStart, policy LaunchPolicy) *ExecutionError {
	if start == nil {
		return nil
	}
	switch confined, err := start.Await(); {
	case err == nil:
		return nil
	case confined:
		return &ExecutionError{Kind: FailureStart, Cause: err}
	default:
		return &ExecutionError{Kind: FailurePolicy, Cause: unconfined(policy.confinedPermission(), err)}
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
