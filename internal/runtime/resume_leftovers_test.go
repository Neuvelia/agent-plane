package runtime_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/adapter/system"
	"github.com/Neuvelia/tarmind/internal/adapter/yamlgraph"
	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/resume"
	"github.com/Neuvelia/tarmind/internal/gitstate"
	"github.com/Neuvelia/tarmind/internal/runtime"
)

// deniedThenInterrupted runs an Agent that writes outside its scope and keeps
// the log up to the red check of the first attempt, as if the process had died
// before the correction.
func deniedThenInterrupted(t *testing.T) (crashed, string) {
	t.Helper()
	dir := scopeRepo(t)
	adapter := newLoopAdapter()
	adapter.produce = func(context.Context, agent.AgentExecutionInput, int) (agent.AgentExecutionOutput, error) {
		if err := os.WriteFile(filepath.Join(dir, "outside.go"), []byte("forbidden"), 0o600); err != nil {
			return agent.AgentExecutionOutput{}, err
		}
		return agent.AgentExecutionOutput{RawMetadata: json.RawMessage(`{}`)}, nil
	}
	definition := scopeDefinition(dir, "deny")
	log, values := &failingLog{}, &valueShelf{}
	options := runtime.Options{GraphVersion: yamlgraph.Marshal, Clock: system.Clock{}, IDs: system.IDs{}, Persist: log.persist, AcceptedValues: values}
	if _, err := runtime.Run(context.Background(), definition, nil, compose(adapter), options); err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(log.accepted, func(e events.Event) bool { return e.Type == events.GateCheck })
	return crashed{definition: definition, log: log.accepted[:i+1], values: values}, dir
}

// A retry starts with a new baseline, so a file the abandoned node run wrote
// outside its scope would be in no check of the new one (F3.3-Q14).
func TestResumeRefusesARetryThatWouldHideARedScopeCheck(t *testing.T) {
	c, dir := deniedThenInterrupted(t)
	selection := resume.Selection{Retry: []string{"work"}}
	observed := func() resume.Facts { return observedFacts(t, c, selection) }
	_, err := resume.Build(c.log, observed(), selection)
	var refusal *resume.Refusal
	want := []resume.LeftoverPath{{NodeID: "work", Path: "outside.go"}}
	if !errors.As(err, &refusal) || refusal.Code != resume.CodeScopeViolation || !slices.Equal(refusal.Paths, want) {
		t.Fatalf("Build = %v, want %s for outside.go", err, resume.CodeScopeViolation)
	}
	// Staged and then restored only in the working tree, the change is still one.
	scopeGit(t, dir, "add", "outside.go")
	scopeGit(t, dir, "restore", "--source=HEAD", "--worktree", "--", "outside.go")
	if _, err := resume.Build(c.log, observed(), selection); !errors.As(err, &refusal) {
		t.Fatalf("Build with a staged change = %v", err)
	}
	scopeGit(t, dir, "restore", "--source=HEAD", "--staged", "--worktree", "--", "outside.go")
	if _, err := resume.Build(c.log, observed(), selection); err != nil {
		t.Fatalf("Build after the file was restored: %v", err)
	}
}

// An Agent that commits its forbidden file puts it into the baseline of the next
// node run. The retry has to be compared with the state before the first one.
func TestResumeNeverAcceptsAForbiddenFileThatALaterBaselineHolds(t *testing.T) {
	dir := scopeRepo(t)
	path := filepath.Join(dir, "outside.go")
	writing := func(content string, commit bool) runtime.Executor {
		adapter := newLoopAdapter()
		adapter.produce = func(_ context.Context, _ agent.AgentExecutionInput, call int) (agent.AgentExecutionOutput, error) {
			if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
				return agent.AgentExecutionOutput{}, err
			}
			if commit && call == 1 {
				scopeGit(t, dir, "add", "outside.go")
				scopeGit(t, dir, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-qm", "agent")
			}
			return agent.AgentExecutionOutput{RawMetadata: json.RawMessage(`{}`)}, nil
		}
		return compose(adapter)
	}
	definition := scopeDefinition(dir, "deny")
	values := &valueShelf{}
	untilRed := func(all []events.Event) []events.Event {
		return all[:slices.IndexFunc(all, func(e events.Event) bool { return e.Type == events.GateCheck })+1]
	}
	first := &failingLog{}
	if _, err := runtime.Run(context.Background(), definition, nil, writing("forbidden-1", true), baseOptions(first, values)); err != nil {
		t.Fatal(err)
	}
	c := crashed{definition: definition, log: untilRed(first.accepted), values: values}
	selection := resume.Selection{Retry: []string{"work"}}

	scopeGit(t, dir, "restore", "--source=HEAD~1", "--staged", "--worktree", "--", "outside.go")
	second := &failingLog{}
	retried := c.resumption(t, observedFacts(t, c, selection), selection)
	if _, err := runtime.Resume(context.Background(), definition, retried, writing("forbidden-2", false), baseOptions(second, values)); err != nil {
		t.Fatal(err)
	}
	c.log = slices.Concat(c.log, untilRed(second.accepted))

	// The second baseline holds forbidden-1: restoring from it is not enough.
	scopeGit(t, dir, "restore", "--source=HEAD", "--staged", "--worktree", "--", "outside.go")
	var refusal *resume.Refusal
	if _, err := resume.Build(c.log, observedFacts(t, c, selection), selection); !errors.As(err, &refusal) || refusal.Code != resume.CodeScopeViolation {
		t.Fatalf("Build with the file of the second baseline = %v, want %s", err, resume.CodeScopeViolation)
	}
	scopeGit(t, dir, "restore", "--source=HEAD~1", "--staged", "--worktree", "--", "outside.go")
	if _, err := resume.Build(c.log, observedFacts(t, c, selection), selection); err != nil {
		t.Fatalf("Build with the state before the first node run: %v", err)
	}
}

func observedFacts(t *testing.T, c crashed, selection resume.Selection) resume.Facts {
	t.Helper()
	facts := c.facts()
	entries, err := resume.RetryLeftovers(c.log, c.definition, selection.Retry)
	if err != nil {
		t.Fatal(err)
	}
	if facts.Leftovers, err = gitstate.ObserveRetryLeftovers(context.Background(), c.definition, entries); err != nil {
		t.Fatal(err)
	}
	return facts
}

// scopedThenHuman is an Agent limited to src/ followed by its approval.
func scopedThenHuman() *graph.Definition {
	definition := radiusGraph()
	work := definition.Nodes["work"]
	work.Type, work.Config = "agent", graph.NodeConfig{"allowed_paths": []string{"src/"}}
	definition.Nodes["work"] = work
	return definition
}

func evidenceExecutor(paths ...string) composition {
	return composition{hook: func(context.Context, string, graph.NodeDefinition, map[string]graph.Value, runtime.ExecutionObservation) (map[string]graph.Value, *events.NodeEvidencePayload, error) {
		evidence := &events.NodeEvidencePayload{AdapterID: "fake", AdapterVersion: "1", ChangedFiles: []events.ChangedFile{}}
		for _, path := range paths {
			evidence.ChangedFiles = append(evidence.ChangedFiles, events.ChangedFile{Path: path, Provenance: "observed"})
		}
		return map[string]graph.Value{"value": graph.NewStringValue("done")}, evidence, nil
	}}
}

// The approval asked after a retry names what the abandoned node run changed
// outside the scope, as the uninterrupted run would (F3.3-Q14).
func TestResumeInheritsAnAbandonedScopeViolationIntoTheBlastRadius(t *testing.T) {
	definition := scopedThenHuman()
	log, values := &failingLog{}, &valueShelf{}
	options := baseOptions(log, values)
	options.Decisions = approveAll{}
	if _, err := runtime.Run(context.Background(), definition, nil, evidenceExecutor("outside.go"), options); err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(log.accepted, func(e events.Event) bool { return e.Type == events.NodeEvidence })
	c := crashed{definition: definition, log: log.accepted[:i+1], values: values}
	resumed := &failingLog{}
	options = baseOptions(resumed, values)
	options.Decisions = approveAll{}
	if _, err := runtime.Resume(context.Background(), definition, c.retry(t, "work"), evidenceExecutor(), options); err != nil {
		t.Fatal(err)
	}
	want := events.BlastRadiusReason{Code: events.BlastRadiusScopeViolation, NodeID: "work", Path: "outside.go"}
	if got := approvalRadius(t, resumed.accepted); got.Level != events.BlastRadiusL3 || !slices.Contains(got.Reasons, want) {
		t.Fatalf("blast radius after the retry = %+v, live = %+v", got, approvalRadius(t, log.accepted))
	}
}

// An Agent without a loop that was killed while it ran recorded no changes, so
// the approval after the retry says that facts are missing (F3.3-Q14).
func TestResumeMissesTheFactsOfAnAgentWithoutALoopThatWasCutOff(t *testing.T) {
	definition := scopedThenHuman()
	log, values := &failingLog{}, &valueShelf{}
	options := baseOptions(log, values)
	options.Decisions = approveAll{}
	if _, err := runtime.Run(context.Background(), definition, nil, evidenceExecutor("src/a.go"), options); err != nil {
		t.Fatal(err)
	}
	missing := events.BlastRadiusReason{Code: events.BlastRadiusFactsMissing, NodeID: "work"}
	if live := approvalRadius(t, log.accepted); slices.Contains(live.Reasons, missing) {
		t.Fatalf("blast radius of the uninterrupted run = %+v", live)
	}
	i := slices.IndexFunc(log.accepted, func(e events.Event) bool { return e.Type == events.NodeStarted && e.NodeID == "work" })
	c := crashed{definition: definition, log: log.accepted[:i+1], values: values}
	resumed := &failingLog{}
	options = baseOptions(resumed, values)
	options.Decisions = approveAll{}
	if _, err := runtime.Resume(context.Background(), definition, c.retry(t, "work"), evidenceExecutor("src/a.go"), options); err != nil {
		t.Fatal(err)
	}
	if got := approvalRadius(t, resumed.accepted); !slices.Contains(got.Reasons, missing) {
		t.Fatalf("blast radius after the retry = %+v", got)
	}
}

// A node that an earlier resume retried stays kept, and what its abandoned node
// run changed still counts in a later one (F3.3-Q14).
func TestResumeInheritsIntoAKeptNodeThatAnEarlierResumeRetried(t *testing.T) {
	definition := scopedThenHuman()
	log, values := &failingLog{}, &valueShelf{}
	options := baseOptions(log, values)
	options.Decisions = approveAll{}
	if _, err := runtime.Run(context.Background(), definition, nil, evidenceExecutor("outside.go"), options); err != nil {
		t.Fatal(err)
	}
	cut := func(all []events.Event, kind events.Type) []events.Event {
		return all[:slices.IndexFunc(all, func(e events.Event) bool { return e.Type == kind && e.NodeID == "work" })+1]
	}
	first := crashed{definition: definition, log: cut(log.accepted, events.NodeEvidence), values: values}
	second := &failingLog{}
	options = baseOptions(second, values)
	options.Decisions = approveAll{}
	if _, err := runtime.Resume(context.Background(), definition, first.retry(t, "work"), evidenceExecutor(), options); err != nil {
		t.Fatal(err)
	}
	all := slices.Concat(first.log, second.accepted)
	again := crashed{definition: definition, log: cut(all, events.NodeFinished), values: values}
	third := &failingLog{}
	options = baseOptions(third, values)
	options.Decisions = approveAll{}
	if _, err := runtime.Resume(context.Background(), definition, again.retry(t), evidenceExecutor(), options); err != nil {
		t.Fatal(err)
	}
	want := events.BlastRadiusReason{Code: events.BlastRadiusScopeViolation, NodeID: "work", Path: "outside.go"}
	if got := approvalRadius(t, third.accepted); got.Level != events.BlastRadiusL3 || !slices.Contains(got.Reasons, want) {
		t.Fatalf("blast radius in the second resume = %+v", got)
	}
}

// The commands in the refusal have to clear the path, also one that the
// interrupted run marked skip-worktree. They are run as the text gives them.
func TestScopeRefusalAdviceClearsASkipWorktreePath(t *testing.T) {
	for name, path := range map[string]string{"in the baseline": "outside.go", "not in the baseline": "added.go"} {
		t.Run(name, func(t *testing.T) {
			c, dir := deniedThenInterrupted(t)
			scopeGit(t, dir, "restore", "--source=HEAD", "--worktree", "--", "outside.go")
			if err := os.WriteFile(filepath.Join(dir, path), []byte("forbidden"), 0o600); err != nil {
				t.Fatal(err)
			}
			if path == "added.go" {
				scopeGit(t, dir, "add", path)
			}
			scopeGit(t, dir, "update-index", "--skip-worktree", path)
			c.log = namingPath(c.log, path)
			selection := resume.Selection{Retry: []string{"work"}}
			_, err := resume.Build(c.log, observedFacts(t, c, selection), selection)
			var refusal *resume.Refusal
			if !errors.As(err, &refusal) {
				t.Fatalf("Build = %v, want a refusal", err)
			}
			commands := advised(refusal.Detail)
			command := commands["restore"]
			if path == "added.go" {
				command = commands["rm"]
				if err := os.Remove(filepath.Join(dir, path)); err != nil {
					t.Fatal(err)
				}
			}
			replace := strings.NewReplacer("<commit>", "HEAD", "<path>", path)
			scopeGit(t, dir, strings.Fields(replace.Replace(command))...)
			if _, err := resume.Build(c.log, observedFacts(t, c, selection), selection); err != nil {
				t.Fatalf("Build after `git %s`: %v", command, err)
			}
		})
	}
}

// namingPath makes the last scope check of the log name path alone.
func namingPath(log []events.Event, path string) []events.Event {
	log = slices.Clone(log)
	check := log[len(log)-1].Payload.(events.GateCheckPayload)
	check.Evidence = slices.Clone(check.Evidence)
	for i := range check.Evidence {
		check.Evidence[i].Path = path
	}
	log[len(log)-1].Payload = check
	return log
}

// advised returns the arguments of the git commands of a text, by subcommand.
func advised(text string) map[string]string {
	commands := map[string]string{}
	for _, match := range regexp.MustCompile("`git ([^`]*)`").FindAllStringSubmatch(text, -1) {
		for _, subcommand := range []string{"restore", "rm"} {
			if strings.Contains(match[1], " "+subcommand+" ") {
				commands[subcommand] = match[1]
			}
		}
	}
	return commands
}
