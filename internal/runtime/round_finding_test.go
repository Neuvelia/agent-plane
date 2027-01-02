package runtime_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/app/permissions"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/resume"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/gitstate"
	"github.com/Neuvelia/tarmind/internal/runtime"
)

// Rules that look at more than one node keep their answer when results are
// recorded one by one (ADR-0106 decision 3, plan T4).

// actingExecutor calls act before each Shell command.
type actingExecutor struct {
	recordingExecutor
	act func(id string)
}

func (e *actingExecutor) ExecuteNodeObserved(ctx context.Context, id string, n graph.NodeDefinition, in map[string]graph.Value, o runtime.ExecutionObservation) (map[string]graph.Value, *events.NodeEvidencePayload, error) {
	e.act(id)
	return e.recordingExecutor.ExecuteNodeObserved(ctx, id, n, in, o)
}

// runGranted runs Shell nodes of one enforced work tree, which all hold a secret
// when granted names them.
func runGranted(t *testing.T, log *failingLog, definition *graph.Definition, workspace runtime.WorkspaceScanner, act func(id string)) run.Result {
	t.Helper()
	options := deliveryOptions(tokenResolver{}, nil)
	options.Persist, options.WorkspaceScanner, options.MaxConcurrency = log.persist, workspace, 2
	options.AcceptedValues = &valueShelf{}
	options.Policy = runtime.PolicyOptions{Prober: fakeFacts{permissions.Facts{GitEvidence: true}}, WorkTrees: everyWorkTree{}, Paths: absoluteRoots{}}
	result, err := runtime.Run(context.Background(), definition, nil, &actingExecutor{act: act}, options)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

const enforced = "{mode: enforce, defaults: {network: on}}"

// The block of a is in the log while z works. After a crash the run can only be
// finished as failed.
//
// roadmap: F3.9-AC9, F3.3-AC2
func TestPolicyBlockIsDurableWhileASiblingRuns(t *testing.T) {
	definition := workspaceGraph(t, enforced, grantedNode("a")+"  z:\n    type: shell\n    config: {command: /bin/true}\n")
	log := &failingLog{}
	result := runGranted(t, log, definition, &fakeScanner{report: leakReport("leak.txt")}, func(id string) {
		if id == "z" {
			log.await(t, events.NodeFinished, "a")
		}
	})
	requireBlocked(t, result, log.accepted, "a", events.PolicyPermissionSecrets, events.PolicyReasonSecretInWorkspace)
	c := crashed{definition: definition, log: log.accepted[:indexIn(t, log.accepted, events.NodeFinished, "a")+1], values: &valueShelf{}}
	if log.count(events.NodeFinished, "z") != 1 || slices.Contains(endedIn(c.log), "z") {
		t.Fatalf("z ended before the block was recorded: %v", kinds(log.accepted))
	}
	plan, err := resume.Build(c.log, c.facts(), resume.Selection{Retry: []string{"z"}})
	if err != nil || len(plan.Retried) != 0 || len(plan.Settled) != 1 || plan.Settled[0].NodeID != "a" {
		t.Fatalf("%v: %+v", err, plan)
	}
}

// A window belongs to the worker, so what it sees of a neighbour does not depend
// on when results are recorded.
//
// roadmap: F3.9-AC9
func TestScanWindowSeesTheSameNeighborChanges(t *testing.T) {
	for name, c := range map[string]struct {
		act  func(log *failingLog, workspace *sharedWorkspace, other <-chan struct{}) func(id string)
		want map[string]run.NodeState
	}{
		"the writer is recorded first": {
			func(log *failingLog, workspace *sharedWorkspace, open <-chan struct{}) func(id string) {
				return func(id string) {
					if id == "writer" {
						<-open
						workspace.write("leak.txt")
						return
					}
					log.await(t, events.NodeFinished, "writer")
				}
			},
			map[string]run.NodeState{"neighbor": run.NodeFailed, "writer": run.NodeFailed},
		},
		"the neighbor is recorded before the write": {
			func(log *failingLog, workspace *sharedWorkspace, _ <-chan struct{}) func(id string) {
				return func(id string) {
					if id == "writer" {
						log.await(t, events.NodeFinished, "neighbor")
						workspace.write("leak.txt")
					}
				}
			},
			map[string]run.NodeState{"neighbor": run.NodeSucceeded, "writer": run.NodeFailed},
		},
	} {
		t.Run(name, func(t *testing.T) {
			log, workspace, open := &failingLog{}, &sharedWorkspace{}, make(chan struct{})
			act := c.act(log, workspace, open)
			result := runGranted(t, log, workspaceGraph(t, enforced, grantedNode("neighbor")+grantedNode("writer")), workspace, func(id string) {
				if id == "neighbor" {
					close(open) // its window is open
				}
				act(id)
			})
			for id, want := range c.want {
				if node := nodeByID(t, result, id); node.State != want {
					t.Errorf("%s is %s (%+v), want %s", id, node.State, node.Failure, want)
				}
			}
		})
	}
}

// Integrate refuses a while b still works. Only the values of a are withdrawn.
//
// roadmap: F3.9-AC1
func TestRefusedIntegrationWithdrawsOnlyItsNode(t *testing.T) {
	d := unitGraph(writtenRepo(t), []string{"a", "b"}, "a", "b")
	writeOnly(d, "a", "src/**")
	log, workspaces := &failingLog{}, newGitWorkspaces(t)
	adapter, _ := editAdapter(t, func(t *testing.T, in agent.AgentExecutionInput, _ int) bool {
		if in.Task == "b" {
			log.await(t, events.NodeFinished, "a")
			isoWrite(t, in.Workspace, "b.txt", "b\n")
		}
		return true
	})
	checks := 0 // only a is checked, by its one worker
	late := deliveredSeam{gitWorkspaces: workspaces, delivered: func(ctx context.Context, w runtime.Workspace) ([]string, error) {
		seen, err := workspaces.Delivered(ctx, w)
		if checks++; checks == 2 {
			isoWrite(t, w.Path(), "late.txt", "late\n")
		}
		return seen, err
	}}
	options := containedOptions(late, graph.PolicyModeEnforce)
	options.Persist, options.AcceptedValues = log.persist, &valueShelf{}
	result := runContained(t, d, compose(adapter), options)
	requireContainedBlock(t, result, "a", "late.txt")
	b := nodeByID(t, result, "b")
	if b.State != run.NodeSucceeded || len(b.Outputs) != 1 || len(nodeByID(t, result, "a").Outputs) != 0 {
		t.Fatalf("a %+v, b %+v", nodeByID(t, result, "a"), b)
	}
	if got := isoGit(t, d.Nodes["b"].Config["workspace"].(string), "diff", "--name-only", result.Isolation.BaseSHA, result.Isolation.IntegratedRef); got != "b.txt" {
		t.Fatalf("integrated %q", got)
	}
}

// s rewrote shared.go and was accepted after b had left it behind a red check.
// The log now holds that order, so a resume that retries b names the path as
// accepted work of s.
//
// roadmap: F3.3-AC2
func TestLeftoversProtectASiblingAcceptedAfterTheRedCheck(t *testing.T) {
	dir := scopeRepo(t)
	definition, log, values := scopeDefinition(dir, "deny"), &failingLog{}, &valueShelf{}
	definition.Nodes["s"] = graph.NodeDefinition{Type: "shell", Config: graph.NodeConfig{"cwd": dir}}
	adapter := newLoopAdapter()
	adapter.produce = func(_ context.Context, _ agent.AgentExecutionInput, _ int) (agent.AgentExecutionOutput, error) {
		err := writeIn(dir, map[string]string{"shared.go": "left by b"})
		return agent.AgentExecutionOutput{RawMetadata: json.RawMessage(`{}`)}, err
	}
	agents, executor := compose(adapter), compose(adapter)
	executor.hook = func(ctx context.Context, id string, n graph.NodeDefinition, in map[string]graph.Value, o runtime.ExecutionObservation) (map[string]graph.Value, *events.NodeEvidencePayload, error) {
		if id != "s" {
			return agents.ExecuteNodeObserved(ctx, id, n, in, o)
		}
		log.await(t, events.AttemptFinished, "work")
		changed := []events.ChangedFile{{Path: "shared.go", Provenance: "observed"}}
		return nil, &events.NodeEvidencePayload{AdapterID: "fake", AdapterVersion: "1", ChangedFiles: changed}, writeIn(dir, map[string]string{"shared.go": "accepted of s"})
	}
	if _, err := runtime.Run(context.Background(), definition, nil, executor, baseOptions(log, values)); err != nil {
		t.Fatal(err)
	}
	c := crashed{definition: definition, log: log.accepted[:indexIn(t, log.accepted, events.NodeFinished, "s")+1], values: values}
	refusal := scopeRefusal(t, c, resume.Selection{Retry: []string{"work"}})
	want := []resume.LeftoverPath{{NodeID: "work", Path: "shared.go", AcceptedBy: "s"}}
	if !slices.Equal(refusal.Paths, want) {
		t.Fatalf("paths = %+v, want %+v", refusal.Paths, want)
	}
}

// h waits beside an Agent that changes files outside its scope. The Agent is
// not upstream of h, so its facts never reach the request, recorded or not.
//
// roadmap: F3.9d-AC3
func TestBlastRadiusIgnoresNodesOfTheSameBatch(t *testing.T) {
	d := scopedThenHuman()
	d.Edges, d.Outputs = []graph.EdgeDefinition{}, map[string]graph.OutputDefinition{}
	for id, n := range d.Nodes {
		n.Inputs = nil
		if n.Type == "human" {
			n.Config = graph.NodeConfig{"prompt": "ship it?"}
		}
		d.Nodes[id] = n
	}
	for range 20 { // the request and the end of the Agent race
		log := &failingLog{}
		options := baseOptions(log, &valueShelf{})
		options.Decisions = decide(func(context.Context, run.ApprovalRequest) (run.Decision, error) {
			log.await(t, events.NodeFinished, "work")
			return run.Decision{Approve: true}, nil
		})
		if result, err := runtime.Run(context.Background(), d, nil, evidenceExecutor("outside.go"), options); err != nil || result.State != run.RunSucceeded {
			t.Fatalf("%v %+v", err, result.Failure)
		}
		if got := approvalRadius(t, log.accepted); got.Level != events.BlastRadiusL1 || len(got.Reasons) != 0 {
			t.Fatalf("blast radius = %+v", got)
		}
	}
}

// The Git guard of a working Agent, and one over the source checkout, see no
// change when the coordinator integrates a sibling meanwhile.
//
// roadmap: F3.1-AC1
func TestGitGuardIgnoresTheIntegrationOfASibling(t *testing.T) {
	src := isoRepo(t)
	d, log, guarded := unitGraph(src, []string{"a", "b"}, "a", "b"), &failingLog{}, make(chan struct{})
	adapter := newLoopAdapter()
	adapter.produce = func(ctx context.Context, in agent.AgentExecutionInput, _ int) (agent.AgentExecutionOutput, error) {
		ok := agent.AgentExecutionOutput{RawMetadata: []byte(`{"ok":true}`)}
		if in.Task == "a" {
			<-guarded
			isoWrite(t, in.Workspace, "a.txt", "a\n")
			return ok, nil
		}
		defer func() {
			select {
			case <-guarded:
			default:
				close(guarded) // a must not wait for a failed guard
			}
		}()
		var guards []*gitstate.Guard
		for _, root := range []string{in.Workspace, src} {
			guard, err := gitstate.NewGuard(ctx, root, gitstate.GitControlPaths)
			if err != nil {
				return ok, err
			}
			guards = append(guards, guard)
		}
		close(guarded)
		log.await(t, events.WorkspaceIntegrated, "a")
		log.await(t, events.NodeFinished, "a")
		for i, guard := range guards {
			if err := guard.Verify(ctx); err != nil {
				t.Errorf("guard %d of %s: %v", i, filepath.Base(in.Workspace), err)
			}
		}
		return ok, nil
	}
	options := gitOptions(newGitWorkspaces(t), "")
	options.Persist = log.persist
	result, err := runtime.Run(context.Background(), d, nil, compose(adapter), options)
	if err != nil || result.State != run.RunSucceeded {
		t.Fatalf("%v %s %+v", err, result.State, result.Failure)
	}
}
