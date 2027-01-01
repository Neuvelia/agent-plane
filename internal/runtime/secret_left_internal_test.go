package runtime

import (
	"context"
	"errors"
	"testing"

	"github.com/Neuvelia/tarmind/internal/adapter/system"
	"github.com/Neuvelia/tarmind/internal/app/trace"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/domain/secrets"
)

// countingSearch counts the searches; Begin is not used.
type countingSearch struct{ searches int }

func (*countingSearch) Begin(context.Context, string) (ScanWindow, error) {
	return nil, errors.New("unused")
}

func (c *countingSearch) SearchWorkTree(context.Context, string, secrets.RunStart, []secrets.ScanTarget) (secrets.ScanReport, error) {
	c.searches++
	return secrets.ScanReport{}, nil
}

// grantedMachine is a machine with one Shell node that holds a secret.
func grantedMachine(scanner WorkspaceScanner) *runMachine {
	definition := &graph.Definition{Nodes: map[string]graph.NodeDefinition{"a": {Type: nodeTypeShell}}}
	env := secrets.NewEnv([]secrets.Binding{{Variable: "TOKEN", Secret: "token", Value: secrets.NewValue("tk-made-up-value")}})
	return &runMachine{definition: definition, grants: map[string]secrets.Env{"a": env}, scanner: scanner, clock: system.Clock{}}
}

type lostValues struct{ AcceptedValues }

// loseLog makes m a machine whose log cannot be written.
func loseLog(t *testing.T, m *runMachine) {
	t.Helper()
	m.acceptedValues = lostValues{}
	m.emitter = trace.NewCollector(system.Clock{}, "r", "g", "v")
	m.emitter.SetPersist(func(events.Event) error { return errors.New("closed") })
	_, _ = m.emitter.Append(events.Event{Type: events.RunStarted, Payload: events.RunStartedPayload{NodeCount: 1}})
	if !m.logLost() {
		t.Fatal("the log was not lost")
	}
}

// An isolated node gets a fresh worktree, so the shared folder says nothing
// about it.
//
// roadmap: F3.8-AC11
func TestSearchLeftSkipsAnIsolatedNode(t *testing.T) {
	for name, isolated := range map[string]bool{"shared": false, "isolated": true} {
		t.Run(name, func(t *testing.T) {
			scanner := &countingSearch{}
			m := grantedMachine(scanner)
			r := resumedRun{definition: m.definition, options: Options{WorkspaceScanner: scanner, Clock: system.Clock{}}}
			r.Log, r.Plan.Retried = make([]events.Event, 1), []string{"a"}
			left, err := r.searchLeft(context.Background(), runPreparation{grants: m.grants, isolation: isolationPlan{nodes: map[string]bool{"a": isolated}}})
			if err != nil || (scanner.searches == 0) != isolated || (len(left) == 0) != isolated {
				t.Fatalf("err %v, %d searches, left %v", err, scanner.searches, left)
			}
		})
	}
}

// The processes of the search belong to the owner of the preflight, so a
// stopping server ends them.
//
// roadmap: F3.8-AC11
func TestSearchLeftRunsUnderTheOwnerOfThePreflight(t *testing.T) {
	scanner := &countingSearch{}
	m := grantedMachine(scanner)
	stopped := func(ctx context.Context) (context.Context, func(), bool) { return ctx, func() {}, false }
	r := resumedRun{definition: m.definition, options: Options{WorkspaceScanner: scanner, Clock: system.Clock{}, OwnPreflight: stopped}}
	r.Log, r.Plan.Retried = make([]events.Event, 1), []string{"a"}
	if _, err := r.searchLeft(context.Background(), runPreparation{grants: m.grants}); !errors.Is(err, context.Canceled) || scanner.searches != 0 {
		t.Fatalf("err %v, %d searches", err, scanner.searches)
	}
}

// Nothing is read or recorded for a run whose log is lost.
//
// roadmap: F3.8-AC11
func TestLookAgainDoesNothingWithALostLog(t *testing.T) {
	m := grantedMachine(&countingSearch{})
	loseLog(t, m)
	m.policy = map[string]events.PolicyEvaluatedPayload{"a": {Mode: events.PolicyModeEnforce}}
	// Reading a session without a window would block the node.
	m.takeLeft(map[string]leftBehind{"a": {window: &scanSession{}}})
	m.lookAgain(context.Background())
	if m.scans.left["a"].blocks() {
		t.Fatal("the window was read")
	}
	m.scans.left["a"] = scanObservation{err: errLeftUnread}
	if m.blockedByLeft("a") {
		t.Fatal("a node was blocked")
	}
}

// A window that the coordinator closes unread still records what the search
// before the retry found.
//
// roadmap: F3.8-AC11
func TestClosingAnUnreadWindowKeepsWhatTheSearchFound(t *testing.T) {
	m := grantedMachine(&countingSearch{})
	m.emitter = trace.NewCollector(system.Clock{}, "r", "g", "v")
	m.nodes = map[string]*run.NodeResult{"a": {NodeID: "a", NodeRunID: "n"}}
	m.policy = map[string]events.PolicyEvaluatedPayload{"a": {Mode: events.PolicyModeAudit}}
	redaction, err := newRedactionSet(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	m.redaction = redaction
	found := scanObservation{report: secrets.ScanReport{Findings: []secrets.ScanFinding{{Path: ".env", Secret: "token"}}}}
	m.scans.store("a", scanSession{permissions: []string{events.PolicyPermissionSecrets}, left: &found})
	m.closeUnscannedWindow(context.Background(), "a")
	red := false
	for _, e := range m.emitter.Snapshot() {
		if check, ok := e.Payload.(events.GateCheckPayload); ok {
			red = red || check.Verdict == events.CheckRed
		}
	}
	if !red {
		t.Fatal("the finding was not recorded")
	}
}
