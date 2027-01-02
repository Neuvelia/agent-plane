package runtime_test

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/Neuvelia/tarmind/internal/app/permissions"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/resume"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/domain/secrets"
	"github.com/Neuvelia/tarmind/internal/runtime"
	"github.com/Neuvelia/tarmind/internal/testenv"
)

// The permission inputs of the approval level (F3.9d T5): facts recorded in
// policy_evaluated and policy_violation of the covered node runs. The held
// mechanisms are fakes, since no build holds network yet.

// heldOptions is a runner whose mechanisms hold every Shell permission.
func heldOptions(mode graph.PolicyMode) runtime.Options {
	options := baseOptions(&failingLog{}, &valueShelf{})
	options.Policy = runtime.PolicyOptions{
		Mode: mode, Paths: linkedRoots{},
		Prober:     fakeFacts{permissions.Facts{GitEvidence: true, Landlock: true, UserNamespaces: true}},
		Mechanisms: permissions.Mechanisms{ShellWriteConfinement: true, ShellNetworkIsolation: true},
		WorkTrees:  everyWorkTree{},
	}
	options.WorkspaceScanner = writeScanner() // audit mode reads the written files
	return options
}

// linkedRoots follows symbolic links, as the host adapter does.
type linkedRoots struct{}

func (linkedRoots) Resolve(path string) (string, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(absolute); err == nil {
		return resolved, nil
	}
	return absolute, nil
}

var heldPolicy = map[string]any{"network": "off", "paths": map[string]any{"write": []any{"out/**"}}}

// producerThenHuman is make (shell in dir, with policy) -> approve (human).
func producerThenHuman(dir string, policy map[string]any) *graph.Definition {
	config := graph.NodeConfig{"command": "/bin/true", "cwd": dir, "policy": policy}
	text := map[string]graph.PortDefinition{"text": {Type: graph.ValueTypeString, Required: true}}
	d := loopDefinition(1)
	d.Edges = []graph.EdgeDefinition{{From: "make.outputs.text", To: "approve.inputs.text"}}
	d.Nodes = map[string]graph.NodeDefinition{
		"make": {Type: "shell", Config: config, Outputs: text},
		"approve": {Type: "human", Config: graph.NodeConfig{"prompt": "ship it?"}, Inputs: text,
			Outputs: map[string]graph.PortDefinition{"decision": {Type: graph.ValueTypeString, Required: true}}},
	}
	return d
}

// launchingComposition takes the launcher rules a held paths.write needs.
type launchingComposition struct{ composition }

func (launchingComposition) EnforcesLaunch(string) bool { return true }

// evidencedShell fabricates node_evidence with an empty change list. A real
// Shell node records none and therefore never reads L1; the fake lets a real
// run show that only the permissions then separate a producer from L1, which
// no Agent run can while Agent network cannot be held. before runs first.
func evidencedShell(before func()) launchingComposition {
	c := compose(newLoopAdapter())
	c.hook = func(context.Context, string, graph.NodeDefinition, map[string]graph.Value, runtime.ExecutionObservation) (map[string]graph.Value, *events.NodeEvidencePayload, error) {
		if before != nil {
			before()
		}
		return map[string]graph.Value{"text": graph.NewStringValue("made")}, &events.NodeEvidencePayload{ChangedFiles: []events.ChangedFile{}}, nil
	}
	return launchingComposition{c}
}

func approvalLevel(t *testing.T, d *graph.Definition, e runtime.Executor, options runtime.Options) *events.BlastRadius {
	t.Helper()
	var asked run.ApprovalRequest
	options.Decisions = approvalRecorder{request: &asked}
	result, err := runtime.Run(context.Background(), d, nil, e, options)
	if err != nil {
		t.Fatal(err)
	}
	if asked.BlastRadius == nil {
		t.Fatalf("no approval was asked: %+v", result.Failure)
	}
	return asked.BlastRadius
}

func requireLevel(t *testing.T, got *events.BlastRadius, level events.BlastRadiusLevel, reasons ...events.BlastRadiusReason) {
	t.Helper()
	if want := (&events.BlastRadius{Level: level, Reasons: reasons}); !reflect.DeepEqual(got, want) {
		t.Fatalf("blast_radius = %+v, want %+v", got, want)
	}
}

func reasonFor(code events.BlastRadiusCode, node string) events.BlastRadiusReason {
	return events.BlastRadiusReason{Code: code, NodeID: node}
}

// roadmap: F3.9d-AC1
func TestOnlyHeldPermissionsLetAProducerReachL1(t *testing.T) {
	unknown := reasonFor(events.BlastRadiusPermissionUnknown, "make")
	cases := map[string]struct {
		mode   graph.PolicyMode
		policy map[string]any
		level  events.BlastRadiusLevel
		reason events.BlastRadiusReason
	}{
		"both held":            {graph.PolicyModeEnforce, heldPolicy, events.BlastRadiusL1, reasonFor(events.BlastRadiusReadOnly, "make")},
		"audit applies none":   {graph.PolicyModeAudit, heldPolicy, events.BlastRadiusL2, unknown},
		"network undeclared":   {graph.PolicyModeEnforce, map[string]any{"paths": heldPolicy["paths"]}, events.BlastRadiusL2, unknown},
		"paths undeclared":     {graph.PolicyModeEnforce, map[string]any{"network": "off"}, events.BlastRadiusL2, unknown},
		"network declared on":  {graph.PolicyModeEnforce, map[string]any{"network": "on", "paths": heldPolicy["paths"]}, events.BlastRadiusL3, reasonFor(events.BlastRadiusPermissionDeclared, "make")},
		"a run without policy": {graph.PolicyModeEnforce, nil, events.BlastRadiusL2, unknown},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			d := producerThenHuman(t.TempDir(), tc.policy)
			if tc.policy == nil {
				delete(d.Nodes["make"].Config, "policy")
			}
			requireLevel(t, approvalLevel(t, d, evidencedShell(nil), heldOptions(tc.mode)), tc.level, tc.reason)
		})
	}
}

// The level of a writer whose paths.write pattern leaves its root.
// roadmap: F3.9d-AC1
func TestWritesOutsideTheWorkspaceReadL3(t *testing.T) {
	d := producerThenHuman(escapingDirectory(t), heldPolicy)
	requireLevel(t, approvalLevel(t, d, evidencedShell(nil), heldOptions(graph.PolicyModeAudit)),
		events.BlastRadiusL3, reasonFor(events.BlastRadiusPermissionDeclared, "make"))
}

// escapingDirectory has an "out" entry that is a symbolic link leaving it.
func escapingDirectory(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.Symlink(t.TempDir(), filepath.Join(dir, "out")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	return dir
}

// A Shell node records no node_evidence; its recorded out-of-scope write is
// still a violation, not only a missing fact.
// roadmap: F3.9d-AC7
func TestShellStrayWriteWithoutEvidenceReadsL3(t *testing.T) {
	dir := writtenRepo(t)
	c := compose(newLoopAdapter())
	c.hook = func(context.Context, string, graph.NodeDefinition, map[string]graph.Value, runtime.ExecutionObservation) (map[string]graph.Value, *events.NodeEvidencePayload, error) {
		isoWrite(t, dir, "stray.txt", "x\n")
		return map[string]graph.Value{"text": graph.NewStringValue("made")}, nil, nil
	}
	options := heldOptions(graph.PolicyModeAudit)
	options.WorkspaceScanner = gitScanner{}
	options.Policy.Mechanisms = permissions.Mechanisms{}
	requireLevel(t, approvalLevel(t, producerThenHuman(dir, heldPolicy), c, options), events.BlastRadiusL3,
		events.BlastRadiusReason{Code: events.BlastRadiusScopeViolation, NodeID: "make", Path: "stray.txt"})
}

// humanAfter adds a Human node that waits for the writer "a".
func humanAfter(d *graph.Definition) *graph.Definition {
	d.Nodes["approve"] = graph.NodeDefinition{Type: "human", Config: graph.NodeConfig{"prompt": "ship it?"},
		Inputs:  map[string]graph.PortDefinition{"seen": {Type: graph.ValueTypeJSON, Required: true}},
		Outputs: map[string]graph.PortDefinition{"decision": {Type: graph.ValueTypeString, Required: true}}}
	d.Edges = append(d.Edges, graph.EdgeDefinition{From: "a.outputs.raw_metadata", To: "approve.inputs.seen"})
	return d
}

// The violation counts although allowed_paths allows the path, whether the
// Agent or its loop Gate wrote it, in a real Git worktree.
// roadmap: F3.9d-AC7
func TestRecordedStrayWriteOfAnAgentReadsL3(t *testing.T) {
	for name, byGate := range map[string]bool{"the agent wrote": false, "the loop Gate wrote": true} {
		t.Run(name, func(t *testing.T) {
			if byGate {
				testenv.RequireExecutable(t, "/bin/sh")
			}
			d, a := oneWriter(t, writtenRepo(t), func(t *testing.T, dir string) {
				if !byGate {
					isoWrite(t, dir, "stray.txt", "x\n")
				}
			})
			d.Nodes["a"].Config["allowed_paths"] = []string{"stray.txt"}
			if byGate {
				d.Nodes["a"] = withTestCommand(d.Nodes["a"], d.Nodes["a"].Config["workspace"].(string), `echo x >stray.txt`)
			}
			options := containedOptions(newGitWorkspaces(t), graph.PolicyModeAudit)
			options.WorkspaceScanner = gitScanner{}
			requireLevel(t, approvalLevel(t, humanAfter(d), compose(a), options), events.BlastRadiusL3,
				events.BlastRadiusReason{Code: events.BlastRadiusScopeViolation, NodeID: "a", Path: "stray.txt"})
		})
	}
}

// A paths.write window that could not be read is a missing fact.
// roadmap: F3.9d-AC1
func TestUnreadPathsWriteScanIsAMissingFact(t *testing.T) {
	a := attempts(observedFile("src/in.txt"))
	d, _ := oneWriter(t, writtenRepo(t), func(*testing.T, string) {})
	delete(d.Nodes["a"].Config, "isolation")
	d.Nodes["a"].Config["allowed_paths"] = []string{"src/"}
	options := containedOptions(newGitWorkspaces(t), graph.PolicyModeAudit)
	options.WorkspaceScanner = &fakeScanner{beginErr: secrets.ErrUnobservable}
	requireLevel(t, approvalLevel(t, humanAfter(d), compose(a), options), events.BlastRadiusL2,
		reasonFor(events.BlastRadiusFactsMissing, "a"))
}

// resumedLevel runs d under options to its end, keeps the log up to the first
// event of kind for make, and resumes it under second.
func resumedLevel(t *testing.T, d *graph.Definition, e runtime.Executor, first runtime.Options, kind events.Type, second runtime.Options) *events.BlastRadius {
	t.Helper()
	log, values := &failingLog{}, &valueShelf{}
	first.Persist, first.AcceptedValues = log.persist, values
	first.Decisions = approvalRecorder{request: &run.ApprovalRequest{}}
	if _, err := runtime.Run(context.Background(), d, nil, e, first); err != nil {
		t.Fatal(err)
	}
	c := crashed{definition: d, log: log.accepted, values: values}.until(t, kind, "make")
	var asked run.ApprovalRequest
	second.Persist, second.AcceptedValues = (&failingLog{}).persist, values
	second.Decisions = approvalRecorder{request: &asked}
	selection := resume.Selection{}
	if kind != events.NodeFinished {
		selection.Retry = []string{"make"}
	}
	if _, err := runtime.Resume(context.Background(), d, c.resumption(t, c.facts(), selection), e, second); err != nil {
		t.Fatal(err)
	}
	if asked.BlastRadius == nil {
		t.Fatal("the resume asked no approval")
	}
	return asked.BlastRadius
}

// A kept node keeps what its own run recorded: audit held nothing, although
// the resume enforces.
// roadmap: F3.9d-AC7
func TestResumedRunReadsTheRecordedPermissionsOfAKeptNode(t *testing.T) {
	d := producerThenHuman(t.TempDir(), heldPolicy)
	got := resumedLevel(t, d, evidencedShell(nil), heldOptions(graph.PolicyModeAudit), events.NodeFinished, heldOptions(graph.PolicyModeEnforce))
	requireLevel(t, got, events.BlastRadiusL2, reasonFor(events.BlastRadiusPermissionUnknown, "make"))
}

// The link that let a kept or abandoned run write outside is gone at resume;
// the record still says it could.
// roadmap: F3.9d-AC7
func TestResumedRunKeepsAWriteRootThatEscaped(t *testing.T) {
	for name, cut := range map[string]events.Type{"kept": events.NodeFinished, "abandoned": events.NodeEvidence} {
		t.Run(name, func(t *testing.T) {
			dir := escapingDirectory(t)
			d := producerThenHuman(dir, heldPolicy)
			second := heldOptions(graph.PolicyModeEnforce)
			second.Policy.Paths = absoluteRoots{} // the link no longer leads out
			got := resumedLevel(t, d, evidencedShell(nil), heldOptions(graph.PolicyModeAudit), cut, second)
			requireLevel(t, got, events.BlastRadiusL3, reasonFor(events.BlastRadiusPermissionDeclared, "make"))
		})
	}
}

// An abandoned run that held nothing keeps a later, held run from L1: with
// evidence recorded, and cut before its policy record.
// roadmap: F3.9d-AC7
func TestAbandonedRunWithoutHeldPermissionsKeepsTheNodeFromL1(t *testing.T) {
	unknown := reasonFor(events.BlastRadiusPermissionUnknown, "make")
	missing := reasonFor(events.BlastRadiusFactsMissing, "make")
	cases := map[string]struct {
		cut     events.Type
		reasons []events.BlastRadiusReason
	}{
		"after its evidence":       {events.NodeEvidence, []events.BlastRadiusReason{unknown}},
		"before its policy record": {events.NodeStarted, []events.BlastRadiusReason{missing, unknown}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			d := producerThenHuman(t.TempDir(), heldPolicy)
			got := resumedLevel(t, d, evidencedShell(nil), heldOptions(graph.PolicyModeAudit), tc.cut, heldOptions(graph.PolicyModeEnforce))
			requireLevel(t, got, events.BlastRadiusL2, tc.reasons...)
		})
	}
}

// Abandoned runs that recorded a stray write or an unread scan: the resume's
// own run is clean.
// roadmap: F3.9d-AC7, F3.9d-AC8
func TestAbandonedRunViolationsRaiseTheResumedLevel(t *testing.T) {
	cases := map[string]struct {
		scanner runtime.WorkspaceScanner
		level   events.BlastRadiusLevel
		reasons []events.BlastRadiusReason
	}{
		"stray write": {writeScanner("stray.txt"), events.BlastRadiusL3,
			[]events.BlastRadiusReason{{Code: events.BlastRadiusScopeViolation, NodeID: "make", Path: "stray.txt"}, reasonFor(events.BlastRadiusPermissionUnknown, "make")}},
		"unread scan": {&fakeScanner{beginErr: secrets.ErrUnobservable}, events.BlastRadiusL2,
			[]events.BlastRadiusReason{reasonFor(events.BlastRadiusFactsMissing, "make"), reasonFor(events.BlastRadiusPermissionUnknown, "make")}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			d := producerThenHuman(t.TempDir(), heldPolicy)
			first := heldOptions(graph.PolicyModeAudit)
			first.Policy.Mechanisms, first.WorkspaceScanner = permissions.Mechanisms{}, tc.scanner
			got := resumedLevel(t, d, evidencedShell(nil), first, events.NodeEvidence, heldOptions(graph.PolicyModeEnforce))
			requireLevel(t, got, tc.level, tc.reasons...)
		})
	}
}

// An accepted overstatement: a build without the integration check (a CLI
// before #494 too) records an isolated Agent's paths.write as unenforceable,
// which the record cannot tell from a root that could not hold it.
// roadmap: F3.9d-AC1
func TestIsolatedAgentOfABuildWithoutTheIntegrationCheckOverstatesToL3(t *testing.T) {
	d, a := oneWriter(t, writtenRepo(t), func(*testing.T, string) {})
	options := containedOptions(newGitWorkspaces(t), graph.PolicyModeAudit)
	options.Policy.Mechanisms = permissions.Mechanisms{}
	options.WorkspaceScanner = gitScanner{}
	requireLevel(t, approvalLevel(t, humanAfter(d), compose(a), options), events.BlastRadiusL3,
		reasonFor(events.BlastRadiusPermissionDeclared, "a"))
}
