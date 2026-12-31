//go:build linux || darwin

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/resume"
	"github.com/Neuvelia/tarmind/internal/store"
)

// F3.3 T8: interrupted runs resumed end to end. The run and the resume are both
// the command in a process of its own; a crash is kill -9 of that process while
// a node is held, and a counter file says how often each node executed.

// finishedChild is a command that ran in its own process until it ended.
type finishedChild struct {
	code int
	out  []string
}

// runChild runs the command with args in its own process to its end.
func runChild(t *testing.T, args ...string) finishedChild {
	t.Helper()
	child := startCrashChild(t, "TestCrashHelperProcess", "cli", false, args...)
	var done finishedChild
	guard := time.After(hangGuard)
	for {
		select {
		case line, ok := <-child.lines:
			if ok {
				done.out = append(done.out, line)
				continue
			}
			_ = child.cmd.Wait() // the exit code says how it ended
			done.code = child.cmd.ProcessState.ExitCode()
			return done
		case <-guard:
			t.Fatalf("the command did not end: %v", args)
		}
	}
}

// liveDocument is what a --json command reported about a run.
type liveDocument struct {
	Status      string           `json:"status"`
	RunID       string           `json:"run_id"`
	Nodes       []cliNode        `json:"nodes"`
	Outputs     []cliOutput      `json:"outputs"`
	Events      []map[string]any `json:"events"`
	ResumeCount int              `json:"resume_count"`
	Error       *cliError        `json:"error"`
}

func documentOf(t *testing.T, done finishedChild) liveDocument {
	t.Helper()
	var document liveDocument
	if err := json.Unmarshal([]byte(strings.Join(done.out, "\n")), &document); err != nil {
		t.Fatalf("code=%d stdout=%q: %v", done.code, done.out, err)
	}
	return document
}

// resumeChild is `runs resume --json` in a process of its own.
func resumeChild(t *testing.T, s store.Store, id string, extra ...string) (int, liveDocument) {
	t.Helper()
	done := runChild(t, append([]string{"runs", "resume", id, "--store-dir", s.Dir, "--json"}, extra...)...)
	return done.code, documentOf(t, done)
}

// shellNode is a node that counts its execution in work/id and then runs
// script. With inputs it reads them from the variables of their port names.
func shellNode(work, id, script string, inputs ...string) string {
	declared, env := "", ""
	if len(inputs) > 0 {
		var ports, names []string
		for _, port := range inputs {
			ports = append(ports, port+": {type: string, required: true}")
			names = append(names, port+": "+strings.ToUpper(port))
		}
		declared = "    inputs: {" + strings.Join(ports, ", ") + "}\n"
		env = ", input_env: {" + strings.Join(names, ", ") + "}"
	}
	counted := "echo ran >> " + filepath.Join(work, id) + "; " + script
	return "  " + id + ":\n    type: shell\n" + declared +
		"    config: {command: /bin/sh, args: [-c, " + strconv.Quote(counted) + "]" + env + "}\n" +
		"    outputs: {stdout: {type: string, required: true}}\n"
}

// executed requires each named node to have executed that often.
func executed(t *testing.T, work string, want map[string]int) {
	t.Helper()
	got := map[string]int{}
	for id := range want {
		data, err := os.ReadFile(filepath.Join(work, id))
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		got[id] = strings.Count(string(data), "ran")
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("executions = %v, want %v", got, want)
	}
}

// killedRun is a resumable run whose runner was killed, with no process left.
type killedRun struct {
	s        store.Store
	work, id string
}

// killWhileNodesRun starts the command with args, kills it once every held node
// runs and is in the process record, and stops what it left.
func killWhileNodesRun(t *testing.T, s store.Store, args []string, holds ...hold) string {
	t.Helper()
	runner := startCrashChild(t, "TestCrashHelperProcess", "cli", false, args...)
	var pids []int
	for _, h := range holds {
		pids = append(pids, h.await(t, nil))
	}
	id := onlyRunID(t, s.Dir)
	for _, pid := range pids {
		awaitRecorded(t, s, id, pid)
	}
	runner.kill()
	stopLeftovers(t, s, id)
	return id
}

// startKilled runs doc with --resumable and kills it while the held nodes run.
func startKilled(t *testing.T, work, doc string, holds ...hold) killedRun {
	t.Helper()
	s := store.Store{Dir: t.TempDir()}
	args := []string{"run", graphFile(t, doc), "--store-dir", s.Dir, "--resumable", "--max-concurrency", "4"}
	return killedRun{s: s, work: work, id: killWhileNodesRun(t, s, args, holds...)}
}

// open releases every hold twice: a node that wrongly runs again ends at once
// instead of hanging the test.
func open(t *testing.T, holds ...hold) {
	t.Helper()
	for _, h := range holds {
		h.open(t)
		h.open(t)
	}
}

// chainDoc is a -> b -> c -> d -> e, where d is held and e also reads a. Each
// node prints what it read followed by its own name.
func chainDoc(work string, h hold) string {
	step := func(id string) string { return shellNode(work, id, `printf '%s>`+id+`' "$IN"`, "in") }
	return "schema_version: 0\nid: resume-chain\ninputs: {}\nnodes:\n" +
		shellNode(work, "a", "printf a") + step("b") + step("c") +
		shellNode(work, "d", h.script()+`; printf '%s>d' "$IN"`, "in") +
		shellNode(work, "e", `printf '%s+%s>e' "$IN" "$FIRST"`, "in", "first") +
		"edges:\n  - {from: a.outputs.stdout, to: b.inputs.in}\n  - {from: b.outputs.stdout, to: c.inputs.in}\n" +
		"  - {from: c.outputs.stdout, to: d.inputs.in}\n  - {from: d.outputs.stdout, to: e.inputs.in}\n" +
		"  - {from: a.outputs.stdout, to: e.inputs.first}\noutputs: {last: {from: e.outputs.stdout}}\n"
}

// a, b and c are a chain, so each ran in a batch of its own that had ended, and
// been recorded, before d started. That matters: a node that finished beside one
// still running has no recorded end (TestNodesThatEndedBesideARunningOneAreUncertain).
//
// roadmap: F3.3-AC1
func TestResumeDoesNotRerunSucceededNodes(t *testing.T) {
	t.Parallel()
	work, h := t.TempDir(), newHold(t)
	run := startKilled(t, work, chainDoc(work, h), h)
	executed(t, work, map[string]int{"a": 1, "b": 1, "c": 1, "d": 1, "e": 0})
	open(t, h)

	code, document := resumeChild(t, run.s, run.id, "--retry", "d")
	if code != exitOK || document.Status != "succeeded" || len(document.Outputs) != 1 {
		t.Fatalf("code=%d %+v", code, document)
	}
	executed(t, work, map[string]int{"a": 1, "b": 1, "c": 1, "d": 2, "e": 1})
	// d read the kept value of c, and e the output of d and the kept value of a.
	if got := document.Outputs[0].Value; got != "a>b>c>d+a>e" {
		t.Fatalf("output %q", got)
	}
}

// awaitEnded returns once the process record says that the process of each node
// has ended. The runner writes it, so it is read again on a ticker.
func awaitEnded(t *testing.T, s store.Store, id string, nodes ...string) {
	t.Helper()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	guard := time.After(hangGuard)
	for {
		segments, err := s.ReadProcesses(id)
		if err == nil && !slices.ContainsFunc(nodes, func(node string) bool { return !hasEnded(segments, node) }) {
			return
		}
		select {
		case <-ticker.C:
		case <-guard:
			t.Fatalf("the processes of %v have not all ended: %v", nodes, err)
		}
	}
}

func hasEnded(segments []store.ProcessSegment, node string) bool {
	return slices.ContainsFunc(segments, func(g store.ProcessSegment) bool {
		return slices.ContainsFunc(g.Entries, func(e store.ProcessEntry) bool { return e.NodeID == node && e.Identity != nil && e.Ended })
	})
}

// This pins today's limit (F3.3 spec, "Known limit"): results are recorded when
// the whole batch of nodes running together ends. a, b and c have ended while d
// still runs, yet the log has no end for them: they are uncertain with d, and
// nothing runs again without --retry.
func TestNodesThatEndedBesideARunningOneAreUncertain(t *testing.T) {
	t.Parallel()
	work, h := t.TempDir(), newHold(t)
	doc := "schema_version: 0\nid: resume-batch\ninputs: {}\nnodes:\n" +
		shellNode(work, "a", "printf a") + shellNode(work, "b", "printf b") + shellNode(work, "c", "printf c") +
		shellNode(work, "d", h.script()+"; printf d") + "edges: []\noutputs: {}\n"
	s := store.Store{Dir: t.TempDir()}
	runner := startCrashChild(t, "TestCrashHelperProcess", "cli", false, "run", graphFile(t, doc), "--store-dir", s.Dir, "--resumable", "--max-concurrency", "4")
	pid := h.await(t, nil)
	id := onlyRunID(t, s.Dir)
	awaitRecorded(t, s, id, pid)
	awaitEnded(t, s, id, "a", "b", "c")
	runner.kill()
	stopLeftovers(t, s, id)
	open(t, h)
	before := logBytes(t, s, id)

	code, document := resumeChild(t, s, id)
	if code != exitRun || document.Error == nil || document.Error.Code != resume.CodeUncertainNodes ||
		!slices.Equal(document.Error.Nodes, []string{"a", "b", "c", "d"}) {
		t.Fatalf("code=%d %+v", code, document.Error)
	}
	executed(t, work, map[string]int{"a": 1, "b": 1, "c": 1, "d": 1})
	if after := logBytes(t, s, id); after != before {
		t.Fatalf("a refusal changed the log:\n%s", after)
	}
}

// twoRunning is a run killed while the nodes zeta and alpha, declared in that
// order, both ran and had appended their line.
func twoRunning(t *testing.T) (killedRun, []hold) {
	t.Helper()
	work := t.TempDir()
	holds := []hold{newHold(t), newHold(t)}
	doc := "schema_version: 0\nid: resume-uncertain\ninputs: {}\nnodes:\n" +
		shellNode(work, "zeta", holds[0].script()+"; printf z") +
		shellNode(work, "alpha", holds[1].script()+"; printf a") + "edges: []\noutputs: {}\n"
	return startKilled(t, work, doc, holds...), holds
}

func requireInterrupted(t *testing.T, s store.Store, id string) {
	t.Helper()
	record, err := s.Read(id)
	if err != nil || record.Summary.Status != store.StatusInterrupted {
		t.Fatalf("%+v %v", record.Summary, err)
	}
}

// roadmap: F3.3-AC2
func TestResumeDoesNotReplayUncertainShellNode(t *testing.T) {
	t.Parallel()
	run, holds := twoRunning(t)
	open(t, holds...)
	before := logBytes(t, run.s, run.id)
	for name, c := range map[string]struct {
		args  []string
		nodes []string
	}{
		"no retry":       {nil, []string{"alpha", "zeta"}},
		"only one retry": {[]string{"--retry", "alpha"}, []string{"zeta"}},
	} {
		t.Run(name, func(t *testing.T) {
			code, document := resumeChild(t, run.s, run.id, c.args...)
			if code != exitRun || document.Error == nil || document.Error.Code != resume.CodeUncertainNodes ||
				!slices.Equal(document.Error.Nodes, c.nodes) {
				t.Fatalf("code=%d %+v", code, document.Error)
			}
			executed(t, run.work, map[string]int{"alpha": 1, "zeta": 1})
			if after := logBytes(t, run.s, run.id); after != before {
				t.Fatalf("a refusal changed the log:\n%s", after)
			}
			requireInterrupted(t, run.s, run.id)
		})
	}
}

// roadmap: F3.3-AC2
func TestResumeRetryRunsUncertainNodeAgain(t *testing.T) {
	t.Parallel()
	run, holds := twoRunning(t)
	open(t, holds...)
	if code, _ := resumeChild(t, run.s, run.id); code != exitRun {
		t.Fatalf("code=%d, want a refusal first", code)
	}
	code, document := resumeChild(t, run.s, run.id, "--retry", "alpha", "--retry", "zeta")
	if code != exitOK || document.Status != "succeeded" {
		t.Fatalf("code=%d %+v", code, document)
	}
	executed(t, run.work, map[string]int{"alpha": 2, "zeta": 2})
}

// firstMerge is the commit that integrated the first unit.
func firstMerge(t *testing.T, f isolatedRun, id string) string {
	t.Helper()
	merges := strings.Fields(isolationGit(t, f.source, "rev-list", "--first-parent", "--reverse", f.base+".."+f.ref(id)))
	if len(merges) == 0 {
		t.Fatal("nothing is integrated")
	}
	return merges[0]
}

// sourceState is the checkout a run was started from, as Git sees it.
func sourceState(t *testing.T, f isolatedRun) string {
	t.Helper()
	return isolationGit(t, f.source, "rev-parse", "HEAD") + "\n" +
		isolationGit(t, f.source, "symbolic-ref", "HEAD") + "\n" +
		isolationGit(t, f.source, "status", "--porcelain", "--untracked-files=all", "--ignored")
}

// unitRef is the ref of the unit of node and the commit it names.
func unitRef(t *testing.T, f isolatedRun, id, node string) (string, string) {
	t.Helper()
	found := strings.Fields(isolationGit(t, f.source, "for-each-ref", "--format=%(refname) %(objectname)", "refs/tarmind/"+id+"/units/"+node+"-*"))
	if len(found) != 2 {
		t.Fatalf("unit refs of %s: %v", node, found)
	}
	return found[0], found[1]
}

// Kill during the second of two isolated units: the first unit's commit and its
// integration stay, the second is integrated once, and no worktree is left.
func TestResumeKeepsTheIntegratedUnitAndDiscardsTheAbandonedWorktree(t *testing.T) {
	f := newIsolatedRun(t)
	source := sourceState(t, f)
	writeText(t, filepath.Join(f.marks, "die-b"), "")
	crash(t, nil, f.runArgs()...)
	id := onlyRunID(t, f.dir)
	ref, unit := unitRef(t, f, id, "a")
	merge := firstMerge(t, f, id)
	if left := f.worktrees(t); len(left) != 1 {
		t.Fatalf("worktrees of the killed run: %v, want the one of b", left)
	}

	code, document := resumeChild(t, f.store(), id, "--retry", "b")
	if code != exitOK || document.Status != "succeeded" {
		t.Fatalf("code=%d %+v", code, document)
	}
	f.tree(t, id) // one integration per unit
	if got := isolationGit(t, f.source, "rev-parse", ref); got != unit || firstMerge(t, f, id) != merge {
		t.Fatalf("the integrated unit a changed: unit %s -> %s, merge %s -> %s", unit, got, merge, firstMerge(t, f, id))
	}
	if left := f.worktrees(t); len(left) != 0 {
		t.Fatalf("worktrees left: %v", left)
	}
	if list := isolationGit(t, f.source, "worktree", "list", "--porcelain"); strings.Count(list, "worktree ") != 1 {
		t.Fatalf("registered worktrees: %s", list)
	}
	if got := sourceState(t, f); got != source {
		t.Fatalf("the source workspace changed:\n%s\n%s", source, got)
	}
}

// valuesDoc is say -> join, with a graph input read by both. Neither sentinel is
// in the text of the graph. join is held.
func valuesDoc(work string, h hold) string {
	say := shellNode(work, "say", `printf '%s-%s' output-sentinel 93ab`)
	join := shellNode(work, "join", h.script()+`; printf '%s|%s' "$SAID" "$JOB"`, "said", "job")
	return "schema_version: 0\nid: resume-values\ninputs: {job: {type: string}}\nnodes:\n" + say + join +
		"graph_input_bindings: [{from: inputs.job, to: join.inputs.job}]\n" +
		"edges:\n  - {from: say.outputs.stdout, to: join.inputs.said}\noutputs: {}\n"
}

// F3.3 criterion 6 for a resumed run: the values it rehydrated and the ones it
// accepted are in private files and nowhere in the log.
func TestResumedRunKeepsValuesOutOfTheLog(t *testing.T) {
	t.Parallel()
	work, h := t.TempDir(), newHold(t)
	s := store.Store{Dir: t.TempDir()}
	args := []string{"run", graphFile(t, valuesDoc(work, h)), "--store-dir", s.Dir, "--resumable", "--input", "job=" + inputSentinel}
	id := killWhileNodesRun(t, s, args, h)
	open(t, h)
	code, document := resumeChild(t, s, id, "--retry", "join")
	if code != exitOK || document.Status != "succeeded" {
		t.Fatalf("code=%d %+v", code, document)
	}
	log := logBytes(t, s, id)
	if strings.Contains(log, inputSentinel) || strings.Contains(log, outputSentinel) || !strings.Contains(log, `"run_resumed"`) {
		t.Fatalf("the log of the resumed run: %s", log)
	}
	stored := valueRefOf(t, storedEvents(t, s, id), "join")["stdout"]
	requireStoredText(t, s, id, stored, outputSentinel+"|"+inputSentinel)
	requirePrivateFiles(t, filepath.Join(s.Dir, id))
}

func storedEvents(t *testing.T, s store.Store, id string) []events.Event {
	t.Helper()
	record, err := s.Read(id)
	if err != nil {
		t.Fatal(err)
	}
	return record.Events
}

// requirePrivateFiles requires mode 0600 of the manifest and of every value
// file of a run directory: the input and the two outputs.
func requirePrivateFiles(t *testing.T, run string) {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(run, "values", "*"))
	if err != nil || len(files) != 3 {
		t.Fatalf("value files %v %v", files, err)
	}
	for _, path := range append(files, filepath.Join(run, "resume.json")) {
		if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
			t.Errorf("%s: %v %v", path, info, err)
		}
	}
}
