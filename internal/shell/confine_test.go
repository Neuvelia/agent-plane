package shell

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"reflect"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/scope"
)

// fakeConfiner starts the command as it is and reports what it is told to.
type fakeConfiner struct {
	refuse, await error
	unapplied     bool
	helper        string // replaces the program that is started
	directories   []string
	closed        int
}

func (f *fakeConfiner) Confine(command *exec.Cmd, _ string, directories []string) (ConfinedStart, error) {
	f.directories = directories
	if f.helper != "" {
		command.Path = f.helper
	}
	if f.refuse != nil {
		return nil, f.refuse
	}
	return f, nil
}

func (f *fakeConfiner) Await() (bool, error) { return !f.unapplied, f.await }
func (f *fakeConfiner) Close() error         { f.closed++; return nil }

func heldTo(rules ...string) LaunchPolicy {
	return LaunchPolicy{Writes: graph.PathSet{Declared: true, Rules: scope.Rules(rules)}}
}

func runHeld(t *testing.T, executor Executor, policy LaunchPolicy) error {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	node := graph.NodeDefinition{Type: "shell", Config: graph.NodeConfig{"command": self, "args": []any{"-test.run=^$"}}}
	_, err = executor.Run(context.Background(), Request{NodeID: "make", Node: node, Launch: policy})
	return err
}

func requireUnconfinedRefusal(t *testing.T, err error) {
	t.Helper()
	var failure *ExecutionError
	var refusal *LaunchRefusal
	if !errors.As(err, &failure) || failure.Kind != FailurePolicy || !errors.As(err, &refusal) {
		t.Fatalf("err = %v, want a policy refusal", err)
	}
	if refusal.Permission != events.PolicyPermissionPathsWrite || refusal.Reason != events.PolicyReasonEnforcementUnavailable {
		t.Fatalf("refusal = %+v", refusal)
	}
}

func TestHeldWritesStartTheCommandConfined(t *testing.T) {
	confiner := &fakeConfiner{}
	if err := runHeld(t, Executor{Confiner: confiner}, heldTo("./", "out/")); err != nil {
		t.Fatal(err)
	}
	if want := []string{".", "out"}; !reflect.DeepEqual(confiner.directories, want) || confiner.closed != 1 {
		t.Fatalf("directories %v, closed %d", confiner.directories, confiner.closed)
	}
}

func TestUndeclaredWritesAreNotConfined(t *testing.T) {
	confiner := &fakeConfiner{refuse: errors.New("must not be asked")}
	if err := runHeld(t, Executor{Confiner: confiner}, LaunchPolicy{}); err != nil {
		t.Fatal(err)
	}
}

// Fail closed: whatever keeps the command from being confined refuses it.
func TestUnconfinedLaunchIsRefused(t *testing.T) {
	cases := map[string]struct {
		executor Executor
		policy   LaunchPolicy
	}{
		"no confiner":         {Executor{}, heldTo("out/")},
		"a single file":       {Executor{Confiner: &fakeConfiner{}}, heldTo("out/a.txt")},
		"mechanism missing":   {Executor{Confiner: &fakeConfiner{refuse: errors.New("no Landlock")}}, heldTo("out/")},
		"helper not confined": {Executor{Confiner: &fakeConfiner{unapplied: true, await: errors.New("not applied")}}, heldTo("out/")},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) { requireUnconfinedRefusal(t, runHeld(t, tc.executor, tc.policy)) })
	}
}

func TestConfinedCommandThatCannotBeExecutedIsAStartFailure(t *testing.T) {
	confiner := &fakeConfiner{await: os.ErrPermission}
	err := runHeld(t, Executor{Confiner: confiner}, heldTo("out/"))
	var failure *ExecutionError
	if !errors.As(err, &failure) || failure.Kind != FailureStart || confiner.closed != 1 {
		t.Fatalf("err = %v, closed %d", err, confiner.closed)
	}
}

// A cwd that is missing is the node's ordinary start failure, not a lost
// mechanism.
func TestMissingDirectoryIsAStartFailureNotARefusal(t *testing.T) {
	node := graph.NodeDefinition{Type: "shell", Config: graph.NodeConfig{"command": "/bin/true", "cwd": t.TempDir() + "/missing"}}
	_, err := (Executor{Confiner: &fakeConfiner{}}).Run(context.Background(), Request{NodeID: "make", Node: node, Launch: heldTo("out/")})
	var failure *ExecutionError
	if !errors.As(err, &failure) || failure.Kind == FailurePolicy {
		t.Fatalf("err = %v, want no policy refusal", err)
	}
}

// The process that is started is the helper: when that fails, the mechanism is
// lost and the node is refused, not the node's command missing.
func TestHelperThatCannotBeStartedIsARefusal(t *testing.T) {
	confiner := &fakeConfiner{helper: t.TempDir() + "/no-helper"}
	requireUnconfinedRefusal(t, runHeld(t, Executor{Confiner: confiner}, heldTo("out/")))
	if confiner.closed != 1 {
		t.Fatalf("closed %d", confiner.closed)
	}
}

func TestMissingCommandOfAHeldNodeStaysAStartFailure(t *testing.T) {
	confiner := &fakeConfiner{}
	node := graph.NodeDefinition{Type: "shell", Config: graph.NodeConfig{"command": t.TempDir() + "/no-command"}}
	_, err := (Executor{Confiner: confiner}).Run(context.Background(), Request{NodeID: "make", Node: node, Launch: heldTo("out/")})
	var failure *ExecutionError
	if !errors.As(err, &failure) || failure.Kind != FailureStart {
		t.Fatalf("err = %v, want a start failure", err)
	}
}
