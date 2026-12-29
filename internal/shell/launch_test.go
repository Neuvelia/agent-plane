package shell

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

// launchNode is a helper node that creates marker when, and only when, its
// process starts.
func launchNode(t *testing.T) (graph.NodeDefinition, string) {
	t.Helper()
	marker := filepath.Join(t.TempDir(), "started")
	return helperNode("touch", marker), marker
}

// runLaunch runs node with the given launcher policy.
func runLaunch(node graph.NodeDefinition, policy LaunchPolicy) error {
	_, err := (Executor{}).Run(context.Background(), Request{NodeID: "worker", Node: node, Launch: policy})
	return err
}

// requireRefused asserts a FailurePolicy whose refusal names permission and
// reason, and that the process never started.
func requireRefused(t *testing.T, err error, marker, permission, reason string) {
	t.Helper()
	var executionErr *ExecutionError
	var refusal *LaunchRefusal
	if !errors.As(err, &executionErr) || executionErr.Kind != FailurePolicy || executionErr.Result.ExitCode != -1 {
		t.Fatalf("err = %v, want a policy failure with no exit code", err)
	}
	if !errors.As(err, &refusal) || refusal.Permission != permission || refusal.Reason != reason {
		t.Fatalf("refusal = %#v, want %s/%s", refusal, permission, reason)
	}
	if _, statErr := os.Stat(marker); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("the process started (marker stat: %v)", statErr)
	}
}

func requireStarted(t *testing.T, err error, marker string) {
	t.Helper()
	if err != nil {
		t.Fatalf("launch failed: %v", err)
	}
	if _, statErr := os.Stat(marker); statErr != nil {
		t.Fatalf("the process did not start: %v", statErr)
	}
}

func TestShellOffNeverStartsProcess(t *testing.T) {
	node, marker := launchNode(t)
	err := runLaunch(node, LaunchPolicy{Shell: graph.ToggleOff})
	requireRefused(t, err, marker, events.PolicyPermissionShell, events.PolicyReasonLaunchRefused)
}

func TestCommandOutsideAllowlistNeverStarts(t *testing.T) {
	for name, allowlist := range map[string][]string{
		"other name":          {"tarmind-no-such-tool"},
		"other absolute path": {filepath.Join(t.TempDir(), "tool")},
		"empty allowlist":     {},
	} {
		t.Run(name, func(t *testing.T) {
			node, marker := launchNode(t)
			err := runLaunch(node, LaunchPolicy{Commands: graph.CommandSet{Declared: true, Names: allowlist}})
			requireRefused(t, err, marker, events.PolicyPermissionCommands, events.PolicyReasonLaunchRefused)
		})
	}
}

func TestCommandInAllowlistStarts(t *testing.T) {
	t.Run("absolute path", func(t *testing.T) {
		node, marker := launchNode(t)
		err := runLaunch(node, LaunchPolicy{Shell: graph.ToggleOn, Commands: graph.CommandSet{Declared: true, Names: []string{os.Args[0]}}})
		requireStarted(t, err, marker)
	})
	t.Run("name resolved through the runner PATH", func(t *testing.T) {
		t.Setenv("PATH", filepath.Dir(os.Args[0]))
		node, marker := launchNode(t)
		err := runLaunch(node, LaunchPolicy{Commands: graph.CommandSet{Declared: true, Names: []string{filepath.Base(os.Args[0])}}})
		requireStarted(t, err, marker)
	})
}

// fakeEnforcement is a mechanism that preflight counted on; err says whether
// it is still available at launch.
type fakeEnforcement struct{ err error }

func (f fakeEnforcement) Available(context.Context) error { return f.err }

func TestLaunchFailsClosedWhenEnforcementDisappears(t *testing.T) {
	gone := errors.New("mechanism gone")
	allowed := graph.CommandSet{Declared: true, Names: []string{os.Args[0]}}
	node, marker := launchNode(t)
	err := runLaunch(node, LaunchPolicy{Commands: allowed, Mechanism: fakeEnforcement{err: gone}})
	requireRefused(t, err, marker, events.PolicyPermissionCommands, events.PolicyReasonEnforcementUnavailable)
	if !errors.Is(err, gone) {
		t.Fatalf("err = %v, want the mechanism's cause", err)
	}
	err = runLaunch(node, LaunchPolicy{Commands: allowed, Mechanism: fakeEnforcement{}})
	requireStarted(t, err, marker)
}

func TestShellOffIsRefusedBeforeACommandIsResolved(t *testing.T) {
	node := graph.NodeDefinition{Type: "shell", Config: graph.NodeConfig{"command": "tarmind-no-such-tool"}}
	var refusal *LaunchRefusal
	if err := runLaunch(node, LaunchPolicy{Shell: graph.ToggleOff}); !errors.As(err, &refusal) {
		t.Fatalf("err = %v, want a launch refusal", err)
	}
}

func TestUnrestrictedLaunchStartsByAbsolutePath(t *testing.T) {
	node, marker := launchNode(t)
	requireStarted(t, runLaunch(node, LaunchPolicy{Shell: graph.ToggleOn}), marker)
}

func TestRefusalNeverQuotesTheCommand(t *testing.T) {
	node := helperNode("touch", filepath.Join(t.TempDir(), "started"))
	err := runLaunch(node, LaunchPolicy{Commands: graph.CommandSet{Declared: true}})
	if err == nil || strings.Contains(err.Error(), filepath.Base(os.Args[0])) {
		t.Fatalf("err = %v, want a refusal that does not name the command", err)
	}
}

func TestWindowsPathFormsAreRefused(t *testing.T) {
	for path, want := range map[string]error{
		`C:\tools\go.exe`:              nil,
		`c:/tools/go.exe`:              nil,
		`\\server\share\go.exe`:        errPathUNC,
		`//server/share/go.exe`:        errPathUNC,
		`\/server\share\go.exe`:        errPathUNC,
		`\\?\C:\tools\go.exe`:          errPathUNC,
		`\\.\C:\tools\go.exe`:          errPathUNC,
		`\??\C:\tools\go.exe`:          errPathDevice,
		`C:\tools\go.exe:stream`:       errPathStream,
		`C:\tools\go.exe::$DATA`:       errPathStream,
		`C:tools\go.exe`:               errPathDriveRelative,
		`C:`:                           errPathDriveRelative,
		`C:\tools\go.exe:stream:$DATA`: errPathStream,
	} {
		if got := windowsPathFormError(path); !errors.Is(got, want) {
			t.Errorf("windowsPathFormError(%q) = %v, want %v", path, got, want)
		}
	}
}
