//go:build linux || darwin

package main

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"agentplane/internal/api"
	"agentplane/internal/domain/events"
	"agentplane/internal/domain/resume"
	"agentplane/internal/store"
)

// F3.3 T9 over real processes.

// resumeFanDoc is w, then two independent human nodes and a held node, then a
// node that reads both decisions.
func resumeFanDoc(work, held string) string {
	ask := func(id string) string {
		return "  " + id + ":\n    type: human\n    inputs: {build: {type: string, required: true}}\n    config: {prompt: \"ship " + id + "?\", context_inputs: [build]}\n    outputs: {decision: {type: string, required: true}}\n"
	}
	doc := "schema_version: 0\nid: served-resume\ninputs: {}\nnodes:\n" +
		"  w:\n    type: shell\n    config: {command: /bin/sh, args: [-c, \"echo ran >> " + work + "/w; printf build-7\"]}\n    outputs: {stdout: {type: string, required: true}}\n" +
		ask("ask-a") + ask("ask-b") +
		"  done:\n    type: shell\n    inputs: {a: {type: string, required: true}, b: {type: string, required: true}}\n    config: {command: /bin/sh, args: [-c, \"echo $A $B >> " + work + "/done\"], input_env: {a: A, b: B}}\n"
	edges := "edges:\n  - {from: w.outputs.stdout, to: ask-a.inputs.build}\n  - {from: w.outputs.stdout, to: ask-b.inputs.build}\n  - {from: ask-a.outputs.decision, to: done.inputs.a}\n  - {from: ask-b.outputs.decision, to: done.inputs.b}\n"
	if held != "" {
		doc += "  held:\n    type: shell\n    inputs: {build: {type: string, required: true}}\n    config: " + held + "\n"
		edges += "  - {from: w.outputs.stdout, to: held.inputs.build}\n"
	}
	return doc + edges + "outputs: {}\n"
}

// serveChild is `serve --resumable` in a process of its own.
func serveChild(t *testing.T, dir string, extra ...string) (*crashChild, *servedAPI) {
	t.Helper()
	args := append([]string{"serve", "--store-dir", dir, "--resumable"}, extra...)
	child := startCrashChild(t, "TestCrashHelperProcess", "cli", false, args...)
	var info struct {
		Port  int    `json:"port"`
		Token string `json:"token"`
	}
	if err := json.Unmarshal([]byte(child.next(t)), &info); err != nil {
		t.Fatal(err)
	}
	return child, &servedAPI{base: "http://127.0.0.1:" + itoa(info.Port), token: info.Token}
}

// eventStream is an open GET /runs/{id}/events.
type eventStream struct {
	lines *bufio.Scanner
	seen  []events.Event
	ended bool
}

func openStream(t *testing.T, s *servedAPI, id string) *eventStream {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), hangGuard)
	t.Cleanup(cancel)
	request, _ := http.NewRequestWithContext(ctx, http.MethodGet, s.base+"/runs/"+id+"/events", nil)
	request.Header.Set("Authorization", "Bearer "+s.token)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = response.Body.Close() })
	if response.StatusCode != http.StatusOK {
		t.Fatalf("status %d", response.StatusCode)
	}
	lines := bufio.NewScanner(response.Body)
	lines.Buffer(make([]byte, 0, 64*1024), 4<<20)
	return &eventStream{lines: lines}
}

// until reads the stream up to the first event for which found is true, or to
// its end when found is nil.
func (s *eventStream) until(t *testing.T, found func(events.Event) bool) {
	t.Helper()
	for s.lines.Scan() {
		line := s.lines.Text()
		s.ended = s.ended || line == "event: end"
		if !strings.HasPrefix(line, `data: {"`) {
			continue
		}
		var e events.Event
		if err := json.Unmarshal([]byte(line[len("data: "):]), &e); err != nil {
			t.Fatal(err)
		}
		s.seen = append(s.seen, e)
		if found != nil && found(e) {
			return
		}
	}
	if found != nil || !s.ended {
		t.Fatalf("the stream ended early after %d events: %v", len(s.seen), s.lines.Err())
	}
}

func (s *eventStream) sequences() []uint64 {
	var out []uint64
	for _, e := range s.seen {
		out = append(out, e.Sequence)
	}
	return out
}

func eventOf(kind events.Type, node string) func(events.Event) bool {
	return func(e events.Event) bool { return e.Type == kind && e.NodeID == node }
}

func pendingApprovals(t *testing.T, s *servedAPI) []api.PendingApproval {
	t.Helper()
	status, body := s.call(t, "GET", "/approvals", "")
	var reply struct {
		Approvals []api.PendingApproval `json:"approvals"`
	}
	if err := json.Unmarshal([]byte(body), &reply); err != nil || status != http.StatusOK {
		t.Fatalf("%d %s", status, body)
	}
	return reply.Approvals
}

func waitPending(t *testing.T, hub *api.Hub, count int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), hangGuard)
	defer cancel()
	if err := hub.WaitPending(ctx, count); err != nil {
		t.Fatal(err)
	}
}

// crashedServe is a run that `serve --resumable` executed until it was killed
// while both human nodes waited, and while held ran when it is given.
func crashedServe(t *testing.T, held *hold) (store.Store, string, string) {
	t.Helper()
	work, dir := t.TempDir(), t.TempDir()
	config := ""
	if held != nil {
		config = held.shell()
	}
	child, served := serveChild(t, dir, "--max-concurrency", "4")
	status, body := served.call(t, "POST", "/runs", `{"graph_path":`+quote(graphFile(t, resumeFanDoc(work, config)))+`}`)
	var started struct {
		RunID string `json:"run_id"`
	}
	if err := json.Unmarshal([]byte(body), &started); err != nil || status != http.StatusAccepted {
		t.Fatalf("%d %s", status, body)
	}
	stream := openStream(t, served, started.RunID)
	asked := 0
	stream.until(t, func(e events.Event) bool {
		if e.Type == events.ApprovalRequested {
			asked++
		}
		return asked == 2
	})
	s := store.Store{Dir: dir}
	if held != nil {
		pid := held.await(t, nil)
		awaitRecorded(t, s, started.RunID, pid)
	}
	child.kill()
	return s, work, started.RunID
}

func nodeRunOf(t *testing.T, s store.Store, id, node string) events.NodeRunID {
	t.Helper()
	for _, e := range recordedOf(t, s, id, events.ApprovalRequested) {
		if e.NodeID == node {
			return e.NodeRunID
		}
	}
	t.Fatalf("%s asked nothing", node)
	return ""
}

// A `serve --resumable` that was killed is resumed by the next one: the body
// decides one waiting node, /decisions the other, and a client that connects
// during the resume gets the whole log once.
func TestResumeAPIAfterACrashOfServe(t *testing.T) {
	h := newHold(t)
	s, work, id := crashedServe(t, &h)
	served := serveStore(t, s, "--max-concurrency", "4")
	orphan := requireSameRefusal(t, s, served, id, "orphan", []string{"--retry", "held"})
	if orphan.Error.Code != string(resume.CodeOrphanAlive) || len(orphan.PIDs) != 1 || !strings.Contains(orphan.Error.Message, "--terminate") {
		t.Fatalf("%s", orphan.body)
	}
	if code, out, errout := cli(t, "runs", "orphans", id, "--terminate", "--store-dir", s.Dir); code != exitOK {
		t.Fatalf("code=%d %s %s", code, out, errout)
	}
	if uncertain := postResume(t, served, id, `{}`); uncertain.Error.Code != string(resume.CodeUncertainNodes) ||
		!strings.Contains(uncertain.Error.Message, `name each of them in "retry"`) {
		t.Fatalf("%s", uncertain.body)
	}
	early := openStream(t, served, id)
	early.until(t, nil)
	askB := nodeRunOf(t, s, id, "ask-b")

	answer := postResume(t, served, id, `{"retry":["held"],"approve":["ask-a"]}`)
	if answer.status != http.StatusAccepted || answer.RunID != id {
		t.Fatalf("%d %s", answer.status, answer.body)
	}
	during := openStream(t, served, id)
	h.await(t, nil)
	waitPending(t, served.hub, 1)
	pending := pendingApprovals(t, served)
	if len(pending) != 1 || pending[0].NodeRunID != askB || pending[0].Prompt != "ship ask-b?" || len(pending[0].Context) != 1 {
		t.Fatalf("%+v", pending)
	}
	if again := postResume(t, served, id, `{}`); again.status != http.StatusConflict || again.Error.Code != string(resume.CodeLocked) {
		t.Fatalf("%d %s", again.status, again.body)
	}
	during.until(t, eventOf(events.ApprovalDecided, "ask-a"))
	status, body := served.call(t, "POST", "/runs/"+id+"/decisions/"+string(askB), `{"decision":"approved","comment":"yes"}`)
	if status != http.StatusOK {
		t.Fatalf("%d %s", status, body)
	}
	h.open(t)
	during.until(t, nil)

	want := storedSequences(t, s, id)
	if !slices.Equal(during.sequences(), want) || !slices.Equal(sseSequences(t, served, id), want) {
		t.Fatalf("during %v, stored %v", during.sequences(), want)
	}
	if got := early.sequences(); !slices.Equal(got, want[:len(got)]) {
		t.Fatalf("early %v is not a prefix of %v", got, want)
	}
	requireDecisions(t, s, id, work)
}

// requireDecisions checks the run of crashedServe after its resume.
func requireDecisions(t *testing.T, s store.Store, id, work string) {
	t.Helper()
	comments := []string{}
	for _, decided := range decisionsOf(t, s, id) {
		comments = append(comments, decided.Comment)
	}
	if !slices.Equal(comments, []string{decidedByRequest, "yes"}) {
		t.Fatalf("comments %v", comments)
	}
	record, err := s.Read(id)
	if err != nil || record.Summary.Status != "succeeded" || record.Summary.ResumeCount != 1 {
		t.Fatalf("%+v %v", record.Summary, err)
	}
	if fileText(t, filepath.Join(work, "w")) != "ran\n" || fileText(t, filepath.Join(work, "done")) != "approved approved\n" {
		t.Fatalf("w %q done %q", fileText(t, filepath.Join(work, "w")), fileText(t, filepath.Join(work, "done")))
	}
}

// The concurrency of a resumed run is at most that of `serve`: with a limit of
// one, the second waiting node is asked only after the first has its decision.
func TestResumeAPIKeepsTheConcurrencyOfServe(t *testing.T) {
	s, _, id := crashedServe(t, nil)
	served := serveStore(t, s, "--max-concurrency", "1")
	if answer := postResume(t, served, id, `{"reject":["ask-b"]}`); answer.status != http.StatusAccepted {
		t.Fatalf("%d %s", answer.status, answer.body)
	}
	waitPending(t, served.hub, 1)
	status, body := served.call(t, "POST", "/runs/"+id+"/decisions/"+string(nodeRunOf(t, s, id, "ask-a")), `{"decision":"approved"}`)
	if status != http.StatusOK {
		t.Fatalf("%d %s", status, body)
	}
	awaitServedEnd(t, served, id)
	var order []string
	for _, e := range recordedOf(t, s, id, events.ApprovalDecided) {
		order = append(order, e.NodeID)
	}
	if !slices.Equal(order, []string{"ask-a", "ask-b"}) {
		t.Fatalf("decided %v", order)
	}
}

// A resumed run is cancelled and stopped like a started one.
func TestResumeAPICancelAndShutdown(t *testing.T) {
	for name, c := range map[string]struct {
		stop   func(t *testing.T, served *servedAPI, id string)
		reason string
	}{
		"cancel": {reason: "user_cancel", stop: func(t *testing.T, served *servedAPI, id string) {
			if status, body := served.call(t, "POST", "/runs/"+id+"/cancel", ""); status != http.StatusAccepted {
				t.Fatalf("%d %s", status, body)
			}
			awaitServedEnd(t, served, id)
		}},
		"shutdown": {reason: "interrupt", stop: func(t *testing.T, served *servedAPI, _ string) {
			served.closeStdin()
			select {
			case code := <-served.exit:
				if code != exitOK {
					t.Fatalf("serve exit %d", code)
				}
			case <-time.After(hangGuard):
				t.Fatal("serve did not stop")
			}
		}},
	} {
		t.Run(name, func(t *testing.T) {
			s, _, id := crashedServe(t, nil)
			served := serveStore(t, s, "--max-concurrency", "4")
			if answer := postResume(t, served, id, ``+"{}"); answer.status != http.StatusAccepted {
				t.Fatalf("%d %s", answer.status, answer.body)
			}
			waitPending(t, served.hub, 2)
			c.stop(t, served, id)
			record, err := s.Read(id)
			if err != nil || record.Summary.Status != "cancelled" {
				t.Fatalf("%+v %v", record.Summary, err)
			}
			last := record.Events[len(record.Events)-1].Payload.(events.RunFinishedPayload)
			if last.Reason != c.reason {
				t.Fatalf("reason %q", last.Reason)
			}
		})
	}
}

// Of two resumes at once exactly one runs.
func TestResumeAPIConcurrentResumes(t *testing.T) {
	s, _, id := crashedServe(t, nil)
	served := serveStore(t, s, "--max-concurrency", "4")
	answers := make(chan resumeAnswer, 6)
	for range cap(answers) {
		go func() { answers <- postResume(t, served, id, `{}`) }()
	}
	accepted := 0
	for range cap(answers) {
		switch answer := <-answers; {
		case answer.status == http.StatusAccepted:
			accepted++
		case answer.status != http.StatusConflict || answer.Error.Code != string(resume.CodeLocked):
			t.Errorf("%d %s", answer.status, answer.body)
		}
	}
	if accepted != 1 {
		t.Fatalf("accepted %d", accepted)
	}
	waitPending(t, served.hub, 2)
	if got := len(recordedOf(t, s, id, events.RunResumed)); got != 1 {
		t.Fatalf("run_resumed %d times", got)
	}
}

// A server that lost the log of a run itself resumes it under the same ID and
// serves the whole stored log, without the failure of the first part.
func TestResumeAPIAfterThisServerLostTheLog(t *testing.T) {
	work, dir := t.TempDir(), t.TempDir()
	graph := "schema_version: 0\nid: lost-here\ninputs: {}\nnodes:\n" +
		"  a:\n    type: shell\n    config: {command: /bin/sh, args: [-c, \"echo ran >> " + work + "/a; printf x\"]}\n    outputs: {stdout: {type: string, required: true}}\n" +
		"  b:\n    type: shell\n    inputs: {in: {type: string, required: true}}\n    config: {command: /bin/sh, args: [-c, \"echo ran >> " + work + "/b\"], input_env: {in: IN}}\n" +
		"edges:\n  - {from: a.outputs.stdout, to: b.inputs.in}\noutputs: {}\n"
	restore := newResumablePersister
	failed := failResumableLogAt(t, "b", events.NodeStarted, nil)
	served := startServe(t, "--store-dir", dir, "--resumable")
	status, body := served.call(t, "POST", "/runs", `{"graph_path":`+quote(graphFile(t, graph))+`}`)
	if status != http.StatusAccepted {
		t.Fatalf("%d %s", status, body)
	}
	awaitSignal(t, failed)
	id := onlyRunID(t, dir)
	awaitServedEnd(t, served, id)
	lost := openStream(t, served, id)
	for lost.lines.Scan() { // ends with the error event
	}
	newResumablePersister = restore
	s := store.Store{Dir: dir}
	answer := postResume(t, served, id, `{}`)
	if answer.status != http.StatusAccepted {
		t.Fatalf("%d %s", answer.status, answer.body)
	}
	requireStream(t, served, s, id)
	status, run := served.call(t, "GET", "/runs/"+id, "")
	if status != http.StatusOK || !strings.Contains(run, `"status":"succeeded"`) || strings.Contains(run, "could not be stored") {
		t.Fatalf("%d %s", status, run)
	}
	if fileText(t, filepath.Join(work, "a")) != "ran\n" || fileText(t, filepath.Join(work, "b")) != "ran\n" {
		t.Fatal("a node ran the wrong number of times")
	}
}

// A runner that still executes the run is named like by the command.
func TestResumeAPINextToALiveRunner(t *testing.T) {
	dir, h := t.TempDir(), newHold(t)
	graph := "schema_version: 0\nid: lost-log\ninputs: {}\nnodes:\n  a:\n    type: shell\n    config: " + h.shell() +
		"\n  b:\n    type: shell\n    config: {command: /bin/sh, args: [-c, \"true\"]}\nedges: []\noutputs: {}\n"
	failed := failResumableLogAt(t, "b", events.NodeStarted, nil)
	running := startRun(t, "run", graphFile(t, graph), "--store-dir", dir, "--resumable", "--max-concurrency", "2")
	h.await(t, running.done)
	id := onlyRunID(t, dir)
	awaitSignal(t, failed)
	s := store.Store{Dir: dir}
	answer := requireSameRefusal(t, s, serveStore(t, s), id, "runner", []string{"--retry", "a"})
	if answer.Error.Code != string(resume.CodeRunnerAlive) || !slices.Equal(answer.PIDs, []int{os.Getpid()}) ||
		!strings.Contains(answer.Error.Message, "pid "+strconv.Itoa(os.Getpid())) {
		t.Fatalf("%s", answer.body)
	}
	h.open(t)
	running.wait(t)
}

// The refusals that need processes, files outside the run or a Git workspace,
// route against command.
func TestResumeAPIMatchesCLIRefusalsOverRealRuns(t *testing.T) {
	t.Run("scope violation", refusalOfAScopeViolation)
	t.Run("graph holds a secret", refusalOfAGraphHoldingASecret)
	t.Run("secret provider", refusalOfAnUnresolvedSecret)
	t.Run("unredacted environment ref", refusalOfAnUnredactedEnvironment)
	t.Run("isolated nodes", refusalOfIsolatedNodes)
}

func refusalOfAScopeViolation(t *testing.T) {
	s, _, id := scopeCrash(t, "outside.go")
	answer := requireSameRefusal(t, s, serveStore(t, s), id, "scope", []string{"--retry", "work"})
	if answer.Error.Code != string(resume.CodeScopeViolation) || len(answer.Paths) != 1 || answer.Paths[0].Path != "outside.go" {
		t.Fatalf("%s", answer.body)
	}
}

func refusalOfAGraphHoldingASecret(t *testing.T) {
	s, _, id := cutRun(t)
	t.Setenv("AP_IN_GRAPH", "resume-runtime")
	editManifest(t, s, id, func(m map[string]any) { m["redact_env"] = []string{"AP_IN_GRAPH"} })
	server := serveStore(t, s)
	before := logBytes(t, s, id)
	code, _, errout := resumeCLI(t, s, id, "--retry", "b")
	answer := postResume(t, server, id, `{"retry":["b"]}`)
	if code != exitGraph || answer.status != http.StatusUnprocessableEntity || !strings.Contains(errout, answer.Error.Message) ||
		strings.Contains(answer.body, "resume-runtime") || logBytes(t, s, id) != before {
		t.Fatalf("code=%d %q; %d %s", code, errout, answer.status, answer.body)
	}
}

func refusalOfAnUnresolvedSecret(t *testing.T) {
	t.Setenv(deliveryEnvName, deliveryValue)
	dir := t.TempDir()
	path := writeGraph(t, secretGraphText(dumpEnvNode("a", "GH_TOKEN: tok", filepath.Join(t.TempDir(), "dump"))))
	if code, _, errout := cli(t, "run", path, "--store-dir", dir, "--resumable"); code != exitOK {
		t.Fatalf("code=%d %s", code, errout)
	}
	s := store.Store{Dir: dir}
	id, _ := onlyRun(t, dir)
	cutLog(t, s, id, events.NodeStarted, "a")
	server := serveStore(t, s)
	unsetEnv(t, deliveryEnvName)
	before := logBytes(t, s, id)
	code, document, _ := resumeJSON(t, s, id, "--retry", "a")
	answer := postResume(t, server, id, `{"retry":["a"]}`)
	if code != exitGraph || document.Status != "invalid" || answer.status != http.StatusUnprocessableEntity ||
		!strings.Contains(answer.body, `"diagnostics":[{`) || !strings.Contains(answer.body, "secret_unresolved") ||
		strings.Contains(answer.body, deliveryValue) || logBytes(t, s, id) != before {
		t.Fatalf("code=%d %+v; %d %s", code, document, answer.status, answer.body)
	}
}

func refusalOfAnUnredactedEnvironment(t *testing.T) {
	s, id := agentRefRun(t)
	cutLog(t, s, id, events.NodeStarted, "agent")
	editManifest(t, s, id, func(m map[string]any) { m["redact_env"] = []string{} })
	server := serveStore(t, s)
	before := logBytes(t, s, id)
	answer := postResume(t, server, id, `{"retry":["agent"]}`)
	if answer.status != http.StatusConflict || answer.Error.Code != agentEnvironmentNotRedactedCode ||
		strings.Contains(answer.body, "ref-value-5512") || logBytes(t, s, id) != before {
		t.Fatalf("%d %s", answer.status, answer.body)
	}
}

func refusalOfIsolatedNodes(t *testing.T) {
	f := newShellIsolationFixture(t)
	node := shellIsolationNode("iso", "", "echo made > made.txt")
	path := graphFile(t, "schema_version: 0\nid: isolated-resume\nunits: [iso]\ninputs: {}\nnodes:\n"+strings.ReplaceAll(node, "GATE_CWD", quote(f.source))+"edges: []\noutputs: {}\n")
	dir := t.TempDir()
	changeDir(t, f.source)
	if code, _, errout := cli(t, "run", path, "--store-dir", dir, "--resumable", "--worktree-root", f.root); code != exitOK {
		t.Fatalf("code=%d %s", code, errout)
	}
	s := store.Store{Dir: dir}
	id, _ := onlyRun(t, dir)
	cutLog(t, s, id, events.NodeStarted, "iso")
	answer := requireSameRefusal(t, s, serveStore(t, s), id, "isolated", []string{"--retry", "iso"})
	if answer.Error.Code != resumeUnsupportedCode || !slices.Equal(answer.Nodes, []string{"iso"}) {
		t.Fatalf("%s", answer.body)
	}
}
