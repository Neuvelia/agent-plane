package gate

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	rt "github.com/Neuvelia/tarmind/internal/runtime"
)

// F3.9f, T4: the node's enforced policy holds its test_command Gate.

func writeRules(root string, rules ...string) rt.LaunchRules {
	return rt.LaunchRules{Writes: graph.PathSet{Declared: true, Rules: rules}, WritesRoot: root}
}

// A policy never loosens required, and required never loosens a policy.
//
// roadmap: F3.9f-AC7
func TestLimitsOfARequiredCheckUnderAPolicyAreTheNarrowerOnes(t *testing.T) {
	network := rt.LaunchRules{Network: graph.ToggleOff}
	for name, c := range map[string]struct {
		required bool
		rules    rt.LaunchRules
		cwd      string
		want     Limits
	}{
		"required alone": {true, rt.LaunchRules{}, "/w/a", Limits{Cwd: "/w/a", Credentials: true, NoNetwork: true, Writes: &WriteLimit{Root: "/w/a", Directories: []string{"."}}}},
		"network alone":  {false, network, "/w", Limits{Cwd: "/w", NoNetwork: true}},
		"writes alone": {false, writeRules("/w", "out/"), "/elsewhere",
			Limits{Cwd: "/elsewhere", Writes: &WriteLimit{Root: "/w", Directories: []string{"out"}}}},
		"writes below the check's cwd": {true, writeRules("/w", "a/out/", "b/"), "/w/a",
			Limits{Cwd: "/w/a", Credentials: true, NoNetwork: true, Writes: &WriteLimit{Root: "/w", Directories: []string{"a/out"}}}},
		"the check's cwd below a pattern": {true, writeRules("/w", "a/"), "/w/a/deep",
			Limits{Cwd: "/w/a/deep", Credentials: true, NoNetwork: true, Writes: &WriteLimit{Root: "/w", Directories: []string{"a/deep"}}}},
		"the whole of the node's cwd": {true, writeRules("/w", "./"), "/w/a",
			Limits{Cwd: "/w/a", Credentials: true, NoNetwork: true, Writes: &WriteLimit{Root: "/w", Directories: []string{"a"}}}},
		"nothing in both": {true, writeRules("/w", "a/"), "/w/ab",
			Limits{Cwd: "/w/ab", Credentials: true, NoNetwork: true, Writes: &WriteLimit{Root: "/w", Directories: []string{}}}},
		"a check's cwd outside the node's": {true, writeRules("/w/node", "./"), "/w/check",
			Limits{Cwd: "/w/check", Credentials: true, NoNetwork: true, Writes: &WriteLimit{Root: "/w/node", Directories: []string{}}}},
	} {
		asked := config{}
		if c.required {
			asked.Confinement = graph.ConfinementRequired
		}
		got, err := checkLimits(asked, c.rules, c.cwd)
		if err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %+v (writes %+v), %v", name, got, got.Writes, err)
		}
	}
}

func enforced(rules rt.LaunchRules) rt.ExecutionObservation {
	return rt.ExecutionObservation{LoopGate: true, Launch: rt.LaunchRestrictions{Enforce: rules}}
}

// roadmap: F3.9f-AC7
func TestReasonOfACheckUnderAPolicyNamesWhatWasHeld(t *testing.T) {
	for name, c := range map[string]struct {
		rules rt.LaunchRules
		want  string
	}{
		"writes":  {writeRules("/w", "out/"), "; confinement: writes"},
		"network": {rt.LaunchRules{Network: graph.ToggleOff}, "; confinement: network; localhost: private"},
		"both":    {rt.LaunchRules{Network: graph.ToggleOff, Writes: graph.PathSet{Declared: true}, WritesRoot: "/w"}, "; confinement: network, writes; localhost: private"},
	} {
		n := testCommandNode(t, "pass")
		e := Executor{Confiner: &fakeConfiner{confined: true, localhost: true}, Launcher: allowingLauncher{}}
		check, err := runTestCommand(t, e, n, enforced(c.rules))
		if err != nil || !strings.HasSuffix(check.Reason, "side_effects: workspace_writes"+c.want) {
			t.Errorf("%s: %v, reason %q", name, err, check.Reason)
		}
	}
}

// A private directory that stays is told also after limits that keep the
// network.
//
// roadmap: F3.9f-AC7
func TestReasonOfACheckUnderAPolicySaysThatItsDirectoryStayed(t *testing.T) {
	e := Executor{Confiner: &fakeConfiner{confined: true, stuck: true}, Launcher: allowingLauncher{}}
	check, err := runTestCommand(t, e, testCommandNode(t, "pass"), enforced(writeRules("/w", "out/")))
	if err != nil || !strings.HasSuffix(check.Reason, "; confinement: writes"+rt.CheckCleanupNote) {
		t.Errorf("%v, reason %q", err, check.Reason)
	}
}

// refusal proves that err is the policy's refusal of one permission, with no
// verdict and no start failure of the command.
func refusal(t *testing.T, check events.GateCheckPayload, err error, permission string) {
	t.Helper()
	var violation rt.LaunchViolation
	var broken interface{ CheckStartFailure() bool }
	if !errors.As(err, &violation) || errors.As(err, &broken) || check.Verdict != "" {
		t.Fatalf("err = %v, check %+v, want a refusal", err, check)
	}
	got := violation.PolicyViolation()
	if got.Permission != permission || got.Reason != events.PolicyReasonEnforcementUnavailable {
		t.Fatalf("violation = %+v, want %s", got, permission)
	}
}

// roadmap: F3.9f-AC8
func TestCheckThePolicyCannotHoldIsRefused(t *testing.T) {
	writes, network := events.PolicyPermissionPathsWrite, events.PolicyPermissionNetwork
	offline := rt.LaunchRules{Network: graph.ToggleOff}
	both := writeRules("/w", "out/")
	both.Network = graph.ToggleOff
	for name, c := range map[string]struct {
		rules      rt.LaunchRules
		confiner   *fakeConfiner
		required   bool
		permission string
	}{
		"no confiner":                   {writeRules("/w", "out/"), nil, false, writes},
		"no confiner, network":          {offline, nil, false, network},
		"a pattern of one file":         {writeRules("/w", "notes"), &fakeConfiner{confined: true}, false, writes},
		"limits cannot be applied":      {writeRules("/w", "out/"), &fakeConfiner{refuse: errors.New("no Landlock")}, false, writes},
		"the network is what failed":    {both, &fakeConfiner{await: networkFailure{errors.New("up")}}, false, network},
		"helper does not start":         {both, &fakeConfiner{breakPath: true}, false, network},
		"helper does not start, files":  {writeRules("/w", "out/"), &fakeConfiner{breakPath: true}, false, writes},
		"helper gives nothing":          {writeRules("/w", "out/"), &fakeConfiner{}, false, writes},
		"required asks too":             {writeRules("/w", "out/"), &fakeConfiner{await: errors.New("credentials: no")}, true, writes},
		"the network required asks for": {writeRules("/w", "out/"), &fakeConfiner{await: networkFailure{errors.New("up")}}, true, writes},
	} {
		t.Run(name, func(t *testing.T) {
			n := testCommandNode(t, "pass")
			if c.required {
				n = confinedNode(t, "pass")
			}
			e := Executor{Launcher: allowingLauncher{}}
			if c.confiner != nil {
				e.Confiner = c.confiner
			}
			check, err := runTestCommand(t, e, n, enforced(c.rules))
			refusal(t, check, err, c.permission)
		})
	}
}

// Audit mode confines nothing: recorded rules ask no limit.
//
// roadmap: F3.9f-AC7
func TestRecordedRulesHoldNothing(t *testing.T) {
	confiner := &fakeConfiner{refuse: errors.New("asked")}
	observation := rt.ExecutionObservation{LoopGate: true, Launch: rt.LaunchRestrictions{Record: writeRules("/w", "out/")}}
	check, err := runTestCommand(t, Executor{Confiner: confiner, Launcher: allowingLauncher{}}, testCommandNode(t, "pass"), observation)
	if err != nil || len(confiner.asked) != 0 || check.Reason != "command exited 0; declared side_effects: workspace_writes" {
		t.Errorf("err %v, asked %d times, reason %q", err, len(confiner.asked), check.Reason)
	}
}

// allowingLauncher passes every command, as a policy without shell and commands
// rules does.
type allowingLauncher struct{}

func (allowingLauncher) Launch(_ context.Context, command, _ string, _ rt.LaunchRestrictions) (string, error) {
	return command, nil
}
