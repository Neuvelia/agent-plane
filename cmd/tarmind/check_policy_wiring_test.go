package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/adapter/confine"
	"github.com/Neuvelia/tarmind/internal/app/permissions"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/gate"
	"github.com/Neuvelia/tarmind/internal/runtime"
)

// F3.9f T4: what the composition root wires for the policy entry, proven with
// stand-ins for the machine, so that it also runs where the kernel offers
// neither Landlock nor namespaces.

func resolvedTempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

// The build says that it holds the check, so a Shell loop with a test_command
// check is no longer refused for paths.write and network: off.
//
// roadmap: F3.9f-AC7
func TestBuildReportsAShellLoopWithACheckAsHeld(t *testing.T) {
	definition := &graph.Definition{ID: "g", Nodes: map[string]graph.NodeDefinition{"w": {Type: "shell",
		Config: graph.NodeConfig{"policy": map[string]any{"paths": map[string]any{"write": []string{"./"}}, "network": "off"}},
		Loop:   &graph.LoopDefinition{Gate: graph.LoopGateDefinition{Config: graph.NodeConfig{"kind": "test_command"}}}}}}
	report, err := permissions.BuildForRunner(definition, graph.PolicyModeEnforce, permissions.Machine{
		Facts: permissions.Facts{Landlock: true, UserNamespaces: true}, Mechanisms: builtMechanisms()})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range report.Nodes[0].Permissions {
		if (p.Name == events.PolicyPermissionPathsWrite || p.Name == events.PolicyPermissionNetwork) && !p.Applied {
			t.Errorf("%+v, want applied", p)
		}
	}
}

// roadmap: F3.9f-AC7
func TestCheckLimitsReachTheLauncher(t *testing.T) {
	t.Setenv("HOME", "/home/someone")
	writes := &gate.WriteLimit{Root: "/w", Directories: []string{"out"}}
	for name, c := range map[string]struct {
		given gate.Limits
		want  confine.Limits
	}{
		"network": {gate.Limits{Cwd: "/w", NoNetwork: true}, confine.Limits{Offline: true, Localhost: true}},
		"writes of the node's cwd": {gate.Limits{Cwd: "/w", Writes: writes},
			confine.Limits{Writes: &confine.WriteLimit{Root: "/w", Directories: []string{"out"}, BuildCache: true}}},
		"writes of another cwd, required": {gate.Limits{Cwd: "/w/a", Writes: writes, Credentials: true, NoNetwork: true},
			confine.Limits{Offline: true, Localhost: true, Credentials: &confine.CredentialLimit{Home: "/home/someone"},
				Writes: &confine.WriteLimit{Root: "/w", Cwd: "/w/a", Directories: []string{"out"}, BuildCache: true}}},
	} {
		if got := checkLimits(c.given); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %+v (writes %+v)", name, got, got.Writes)
		}
	}
}

// The policy reaches the Gate and the Gate has a confiner: the check runs
// without a network or, where this machine cannot do that, not at all.
//
// roadmap: F3.9f-AC7, F3.9f-AC8
func TestComposedGateHoldsTheCheckOrDoesNotStartIt(t *testing.T) {
	cwd := resolvedTempDir(t)
	node := graph.NodeDefinition{Type: "gate",
		Inputs: map[string]graph.PortDefinition{"candidate": {Type: graph.ValueTypeString, Required: true}},
		Config: graph.NodeConfig{"check_id": "tests", "kind": "test_command", "input": "candidate", "cwd": cwd,
			"command": os.Args[0], "args": []string{"-test.run=^$"}, "side_effects": "none"}}
	var reason string
	observation := runtime.ExecutionObservation{LoopGate: true,
		Launch: runtime.LaunchRestrictions{Enforce: runtime.LaunchRules{Network: graph.ToggleOff}},
		Check:  func(p events.GateCheckPayload) { reason = p.Reason }}
	_, _, err := nodeExecutor{}.ExecuteNodeObserved(context.Background(), "w", node, map[string]graph.Value{"candidate": graph.NewStringValue("x")}, observation)
	var refused runtime.LaunchViolation
	switch {
	case err == nil && strings.Contains(reason, "; confinement: network; localhost: "):
	case errors.As(err, &refused) && !strings.Contains(err.Error(), "this runner cannot confine"):
	default:
		t.Fatalf("err = %v, reason %q", err, reason)
	}
}

// A check under a policy alone is not probed for the whole profile: a runner
// without a usable HOME can still be asked about it. A required one is.
//
// roadmap: F3.9f-AC4, F3.9f-AC7
func TestPreflightProbesTheWholeProfileForARequiredCheckOnly(t *testing.T) {
	t.Setenv("HOME", "")
	dir := resolvedTempDir(t)
	link := filepath.Join(resolvedTempDir(t), "link")
	if err := os.Symlink(dir, link); err != nil {
		t.Skip("no symbolic links here")
	}
	answer, err := nodeExecutor{}.PreflightCheckConfinement(context.Background(), runtime.CheckAsk{Cwd: link})
	if err != nil || answer.Root != dir || !answer.Localhost {
		t.Errorf("policy: %+v, %v, want %s", answer, err, dir)
	}
	if answer, err := (nodeExecutor{}).PreflightCheckConfinement(context.Background(), runtime.CheckAsk{Cwd: link, Required: true, NoNetwork: true}); err == nil {
		t.Errorf("required without HOME: %+v", answer)
	}
}

// Preflight asks the machine about what the check needs and no more.
//
// roadmap: F3.9f-AC7, F3.9f-AC9
func TestPreflightAsksWhatTheCheckNeeds(t *testing.T) {
	dir := resolvedTempDir(t)
	missing := errors.New("missing")
	host := checkHost
	t.Cleanup(func() { checkHost = host })
	for name, c := range map[string]struct {
		ask       runtime.CheckAsk
		asked     []string
		localhost bool
		refused   bool
	}{
		"writes only":    {ask: runtime.CheckAsk{Cwd: dir}, localhost: true},
		"network off":    {ask: runtime.CheckAsk{Cwd: dir, NoNetwork: true}, asked: []string{"localhost"}},
		"required check": {ask: runtime.CheckAsk{Cwd: dir, Required: true, NoNetwork: true}, asked: []string{"profile " + dir}, refused: true},
	} {
		var asked []string
		checkHost.profile = func(_ context.Context, _, directory string) error {
			asked = append(asked, "profile "+directory)
			return missing
		}
		checkHost.localhost = func(context.Context) error { asked = append(asked, "localhost"); return missing }
		answer, err := nodeExecutor{}.PreflightCheckConfinement(context.Background(), c.ask)
		if !slices.Equal(asked, c.asked) || (err != nil) != c.refused || answer.Localhost != c.localhost {
			t.Errorf("%s: asked %v, %+v, %v", name, asked, answer, err)
		}
	}
}
