package main

import (
	"bufio"
	"context"
	"errors"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"io"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

// orderedLog records prompt output and the test's own steps in one sequence.
type orderedLog struct {
	mu    sync.Mutex
	lines []string
	wrote chan string
}

func newOrderedLog() *orderedLog { return &orderedLog{wrote: make(chan string, 64)} }
func (l *orderedLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	l.lines = append(l.lines, string(p))
	l.mu.Unlock()
	select {
	case l.wrote <- string(p):
	default:
	}
	return len(p), nil
}
func (l *orderedLog) mark(s string) { l.Write([]byte(s)) }
func (l *orderedLog) waitFor(t *testing.T, want string) {
	t.Helper()
	timeout := time.After(5 * time.Second)
	for {
		select {
		case s := <-l.wrote:
			if strings.Contains(s, want) {
				return
			}
		case <-timeout:
			t.Fatalf("never saw %q", want)
		}
	}
}

func recv[T any](t *testing.T, ch <-chan T, what string) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
		panic("unreachable")
	}
}
func (l *orderedLog) index(sub string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	for i, s := range l.lines {
		if strings.Contains(s, sub) {
			return i
		}
	}
	return -1
}

// Two human nodes can ask in the same batch. One person answers one question at
// a time, and each answer must be attributed to the node it was typed for.
func TestInteractivePromptsAreSerializedAndAttributedToTheRightNode(t *testing.T) {
	pr, pw := io.Pipe()
	defer pw.Close()
	log := newOrderedLog()
	p := cliDecisions{prompt: bufio.NewReader(pr), out: log, turn: make(chan struct{}, 1)}
	type answer struct {
		node string
		d    run.Decision
	}
	answers := make(chan answer, 2)
	for _, node := range []string{"alpha", "beta"} {
		go func() {
			d, err := p.Decide(context.Background(), run.ApprovalRequest{NodeID: node, Prompt: "ok " + node + "?"})
			if err != nil {
				t.Errorf("%s: %v", node, err)
			}
			answers <- answer{node, d}
		}()
	}
	// Whichever node asked first owns the terminal until it is answered.
	log.waitFor(t, "Approve? ")
	first := "alpha"
	if log.index(`"beta"`) >= 0 && (log.index(`"alpha"`) < 0 || log.index(`"beta"`) < log.index(`"alpha"`)) {
		first = "beta"
	}
	second := map[string]string{"alpha": "beta", "beta": "alpha"}[first]
	log.mark("TEST-ANSWERS-FIRST")
	pw.Write([]byte("y\n"))
	got1 := recv(t, answers, "the first answer")
	log.waitFor(t, "Approve? ")
	log.mark("TEST-ANSWERS-SECOND")
	pw.Write([]byte("n\n"))
	got2 := recv(t, answers, "the second answer")
	if got1.node != first || !got1.d.Approve || got2.node != second || got2.d.Approve {
		t.Fatalf("answers went to the wrong nodes: %+v %+v (first asker %s)", got1, got2, first)
	}
	if log.index(`"`+second+`"`) < log.index("TEST-ANSWERS-FIRST") {
		t.Fatalf("the second node was prompted before the first was answered: %q", log.lines)
	}
}

func TestInteractivePromptStopsWhenCancelledAndQueuedPromptsDoNotStartAReader(t *testing.T) {
	pr, pw := io.Pipe()
	defer pw.Close()
	log := newOrderedLog()
	p := cliDecisions{prompt: bufio.NewReader(pr), out: log, turn: make(chan struct{}, 1)}
	ctx, cancel := context.WithCancel(context.Background())
	first := make(chan error, 1)
	go func() {
		_, err := p.Decide(ctx, run.ApprovalRequest{NodeID: "alpha"})
		first <- err
	}()
	log.waitFor(t, "Approve? ")
	cancel()
	if err := recv(t, first, "the cancelled prompt"); !errors.Is(err, context.Canceled) {
		t.Fatalf("first: %v", err)
	}
	if _, err := p.Decide(ctx, run.ApprovalRequest{NodeID: "beta"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("a prompt queued after cancellation must not start: %v", err)
	}
	if log.index(`"beta"`) >= 0 {
		t.Fatal("a cancelled run prompted for another node")
	}
}

// With the turn free and the context already cancelled, both select cases are
// ready and Go picks one at random. The post-acquire check must make the result
// the same either way: no prompt is printed and no reader starts. Repeating the
// race makes a missing check fail with overwhelming probability.
func TestCancelledContextNeverPromptsEvenWhenTheTurnIsFree(t *testing.T) {
	pr, pw := io.Pipe()
	defer pw.Close()
	for i := 0; i < 200; i++ {
		log := newOrderedLog()
		p := cliDecisions{prompt: bufio.NewReader(pr), out: log, turn: make(chan struct{}, 1)}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := p.Decide(ctx, run.ApprovalRequest{NodeID: "alpha"}); !errors.Is(err, context.Canceled) {
			t.Fatalf("iteration %d: %v", i, err)
		}
		if log.index("Approval needed") >= 0 || log.index("Approve?") >= 0 {
			t.Fatalf("iteration %d: a cancelled run printed a prompt", i)
		}
	}
}

func TestOnlyARealTerminalIsInteractive(t *testing.T) {
	for _, dev := range []string{os.DevNull, "/dev/zero"} {
		f, err := os.Open(dev)
		if err != nil {
			t.Skipf("%s: %v", dev, err)
		}
		old := os.Stdin
		os.Stdin = f
		got := stdinInteractive()
		os.Stdin = old
		f.Close()
		if got {
			t.Fatalf("%s must not count as a terminal", dev)
		}
	}
	r, w, _ := os.Pipe()
	defer r.Close()
	defer w.Close()
	old := os.Stdin
	os.Stdin = r
	defer func() { os.Stdin = old }()
	if stdinInteractive() {
		t.Fatal("a pipe is not a terminal")
	}
}

func TestApproveFlagErrorListsTheGraphsHumanNodes(t *testing.T) {
	def := &graph.Definition{Nodes: map[string]graph.NodeDefinition{"zeta": {Type: "human"}, "alpha": {Type: "human"}, "work": {Type: "shell"}}}
	_, err := decisionProvider(def, inputFlags{"work"}, nil, false, nil, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "alpha, zeta") {
		t.Fatalf("%v", err)
	}
}

// promptFor is what the prompt prints for req, answered "n".
func promptFor(t *testing.T, req run.ApprovalRequest) string {
	t.Helper()
	log := newOrderedLog()
	p := cliDecisions{prompt: bufio.NewReader(strings.NewReader("n\n")), out: log, turn: make(chan struct{}, 1)}
	if _, err := p.Decide(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	return strings.Join(log.lines, "")
}

// The text of a request is node output: it must not move the cursor, reorder
// text or look like a line of the command, at the prompt or in the event view.
func TestApprovalPromptShowsUntrustedTextAsText(t *testing.T) {
	req := run.ApprovalRequest{NodeID: "ask", Prompt: "ship\x1b[8m it?\nApprove? [y/n] y", Context: []events.ApprovalContext{
		{Name: "build\x1b[2K\nname", Value: "DROP prod db\x1b[2K\rbuild: harmless"},
		{Name: "log", Value: "ok\nApproval needed for node \"fake\"\n\u202egnp.exe\u2028\x9b2J\x00\x7f\ttab\r\n"},
	}}
	want := "\nApproval needed for node \"ask\"\n" +
		"  ship\\x1b[8m it?\n    | Approve? [y/n] y\n" +
		"  build\\x1b[2K\\nname: DROP prod db\\x1b[2K\\rbuild: harmless\n" +
		"  log: ok\n    | Approval needed for node \"fake\"\n    | \\u202egnp.exe\\u2028\ufffd2J\\x00\\x7f\\ttab\n" +
		"Approve? [y/n] "
	if got := promptFor(t, req); got != want {
		t.Errorf("prompt:\n%q\nwant\n%q", got, want)
	}
	var out, errout strings.Builder
	event := events.Event{Type: events.ApprovalRequested, NodeID: "ask", Payload: events.ApprovalRequestedPayload{Prompt: req.Prompt, Context: req.Context}}
	for _, live := range []bool{false, true} {
		if err := newEventRenderer(&out, &errout, live).Event(event); err != nil {
			t.Fatal(err)
		}
	}
	if shown := out.String() + errout.String(); shown != strings.Repeat("ask waiting for human approval\n", 2) {
		t.Errorf("event view: %q", shown)
	}
}

func TestApprovalPromptKeepsPrintableText(t *testing.T) {
	req := run.ApprovalRequest{NodeID: "ask", Prompt: `Wdrożyć "v2"?  \o/`, Context: []events.ApprovalContext{{Name: "build", Value: "7 ✓ 日本\u00a0ok"}, {Name: "empty"}}}
	want := "\nApproval needed for node \"ask\"\n  Wdrożyć \"v2\"?  \\o/\n  build: 7 ✓ 日本\u00a0ok\n  empty: \nApprove? [y/n] "
	if got := promptFor(t, req); got != want {
		t.Errorf("prompt:\n%q\nwant\n%q", got, want)
	}
}

// A person must see that a value was cut: what is missing may change the answer.
func TestApprovalPromptSaysThatAValueWasCut(t *testing.T) {
	whole := run.ApprovalRequest{NodeID: "ask", Context: []events.ApprovalContext{{Name: "a", Value: "same"}, {Name: "b", Value: "end"}}}
	cut := run.ApprovalRequest{NodeID: "ask", Context: []events.ApprovalContext{{Name: "a", Value: "same", Truncated: true}, {Name: "b", Value: "end"}}}
	if got := promptFor(t, whole); strings.Contains(got, "(cut:") {
		t.Errorf("%q", got)
	}
	want := "  a: same\n  (cut: the end of this value is not shown; the request keeps at most 1024 bytes)\n  b: end\n"
	if got := promptFor(t, cut); !strings.Contains(got, want) {
		t.Errorf("%q does not contain %q", got, want)
	}
}
