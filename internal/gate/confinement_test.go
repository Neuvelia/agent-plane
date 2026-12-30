package gate

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	rt "github.com/Neuvelia/tarmind/internal/runtime"
)

// fakeConfiner stands for the kernel mechanism: the command runs as it is, and
// the answers are what the test sets.
type fakeConfiner struct {
	refuse    error // Confine fails with it
	breakPath bool  // the process that would be the helper does not start
	confined  bool
	await     error
	localhost bool
	// hang makes Await return only when the started process ends.
	hang   bool
	roots  []string
	asked  []Limits
	closed int
	// stuck makes Close fail, as for a directory it cannot remove.
	stuck bool
	// given sees the context of each Confine.
	given  func(context.Context)
	reader *os.File
	writer *os.File
}

func (f *fakeConfiner) Confine(ctx context.Context, command *exec.Cmd, limits Limits) (ConfinedStart, error) {
	f.roots, f.asked = append(f.roots, limits.Cwd), append(f.asked, limits)
	if f.given != nil {
		f.given(ctx)
	}
	if f.refuse != nil {
		return nil, f.refuse
	}
	if f.breakPath {
		command.Path = command.Dir + "/no-helper"
	}
	if f.hang {
		var err error
		if f.reader, f.writer, err = os.Pipe(); err != nil {
			return nil, err
		}
		command.ExtraFiles = []*os.File{f.writer}
	}
	return f, nil
}

func (f *fakeConfiner) Await() (bool, error) {
	if f.hang {
		_ = f.writer.Close()
		_, _ = io.ReadAll(f.reader)
		return false, errors.New("the confinement helper ended without an answer")
	}
	return f.confined, f.await
}
func (f *fakeConfiner) Localhost() bool { return f.localhost }
func (f *fakeConfiner) Close() error {
	f.closed++
	if f.reader != nil {
		_ = f.reader.Close()
		_ = f.writer.Close()
	}
	if f.stuck {
		return errors.New("remove the scratch directory: unlinkat /tmp/tarmind-node-123/scratch: directory not empty")
	}
	return nil
}

func confinedNode(t *testing.T, mode string) graph.NodeDefinition {
	t.Helper()
	n := testCommandNode(t, mode)
	n.Config["confinement"] = graph.ConfinementRequired
	return n
}

// unconfined proves that err is the fixed code of a check that could not be
// confined, and nothing that a baseline would call a broken check.
func requireUnconfined(t *testing.T, check events.GateCheckPayload, err error) {
	t.Helper()
	var coded interface{ DiagnosticCode() string }
	var broken interface{ CheckStartFailure() bool }
	if !errors.As(err, &coded) || coded.DiagnosticCode() != rt.CodeConfinementFailed {
		t.Fatalf("err = %v, want %s", err, rt.CodeConfinementFailed)
	}
	if errors.As(err, &broken) || check.Verdict != "" {
		t.Fatalf("err = %v, check %+v: no verdict and no start failure of the command", err, check)
	}
}

// roadmap: F3.9f-AC8
func TestCheckThatCannotBeConfinedGivesNoVerdict(t *testing.T) {
	cases := map[string]*fakeConfiner{
		"no confiner":              nil,
		"limits cannot be applied": {refuse: errors.New("no Landlock")},
		"helper does not start":    {breakPath: true},
		"helper refuses":           {await: errors.New("the confinement helper refused: network: up")},
		"helper gives nothing":     {},
	}
	for name, confiner := range cases {
		t.Run(name, func(t *testing.T) {
			e := Executor{}
			if confiner != nil {
				e.Confiner = confiner
			}
			check, err := runTestCommand(t, e, confinedNode(t, "pass"), rt.ExecutionObservation{LoopGate: true})
			requireUnconfined(t, check, err)
			if confiner != nil && confiner.refuse == nil && confiner.closed != 1 {
				t.Errorf("closed %d times", confiner.closed)
			}
		})
	}
}

// A command that is missing or cannot be executed stays the start failure of
// F1.4b.
//
// roadmap: F3.9f-AC8
func TestCommandThatIsNotThereStaysAStartFailure(t *testing.T) {
	missing := confinedNode(t, "pass")
	missing.Config["command"] = "tarmind-no-such-command"
	for name, c := range map[string]struct {
		node     graph.NodeDefinition
		confiner *fakeConfiner
	}{
		"not on PATH":        {missing, &fakeConfiner{refuse: errors.New("not asked")}},
		"cannot be executed": {confinedNode(t, "pass"), &fakeConfiner{confined: true, await: errors.New("exec: permission denied")}},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := runTestCommand(t, Executor{Confiner: c.confiner}, c.node, rt.ExecutionObservation{LoopGate: true})
			var broken interface{ CheckStartFailure() bool }
			if !errors.As(err, &broken) {
				t.Fatalf("err = %v, want a start failure", err)
			}
		})
	}
}

// roadmap: F3.9f-AC9
func TestReasonOfAConfinedCheckNamesItsLimits(t *testing.T) {
	for _, c := range []struct {
		mode, verdict, localhost string
		private                  bool
	}{{"pass", "green", "private", true}, {"fail", "red", "unavailable", false}} {
		confiner := &fakeConfiner{confined: true, localhost: c.private}
		check, err := runTestCommand(t, Executor{Confiner: confiner}, confinedNode(t, c.mode), rt.ExecutionObservation{LoopGate: true})
		if (err != nil) != (c.verdict == "red") || string(check.Verdict) != c.verdict {
			t.Fatalf("%s: verdict %s, err %v", c.mode, check.Verdict, err)
		}
		want := "; declared side_effects: workspace_writes; confinement: network, writes, credentials; localhost: " + c.localhost
		if !strings.HasSuffix(check.Reason, want) {
			t.Errorf("reason %q does not end %q", check.Reason, want)
		}
		if confiner.closed != 1 {
			t.Errorf("closed %d times", confiner.closed)
		}
	}
}

// roadmap: F3.9f-AC6
func TestCheckWithoutConfinementAsksForNone(t *testing.T) {
	for name, value := range map[string]any{"absent": nil, "none": graph.ConfinementNone} {
		n := testCommandNode(t, "pass")
		if value != nil {
			n.Config["confinement"] = value
		}
		confiner := &fakeConfiner{refuse: errors.New("asked")}
		check, err := runTestCommand(t, Executor{Confiner: confiner}, n, rt.ExecutionObservation{LoopGate: true})
		if err != nil || len(confiner.roots) != 0 || check.Reason != "command exited 0; declared side_effects: workspace_writes" {
			t.Errorf("%s: err %v, asked %d times, reason %q", name, err, len(confiner.roots), check.Reason)
		}
	}
}

func TestConfinementIsHeldToTheDirectoryPreflightResolved(t *testing.T) {
	n := confinedNode(t, "pass")
	for given, want := range map[string]string{"": n.Config["cwd"].(string), "/resolved": "/resolved"} {
		confiner := &fakeConfiner{confined: true}
		if _, err := runTestCommand(t, Executor{Confiner: confiner}, n, rt.ExecutionObservation{LoopGate: true, CheckRoot: given}); err != nil {
			t.Fatal(err)
		}
		if len(confiner.roots) != 1 || confiner.roots[0] != want {
			t.Errorf("roots %v, want %q", confiner.roots, want)
		}
	}
}

// The wait for the helper ends with the check's time limit, and with a cancel.
//
// roadmap: F3.9f-AC11
func TestWaitForTheHelperEndsWithTheCheck(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake hands the child a descriptor")
	}
	t.Run("time limit", func(t *testing.T) {
		confiner := &fakeConfiner{hang: true}
		_, err := runTestCommand(t, Executor{Confiner: confiner, TestBound: 200 * time.Millisecond}, confinedNode(t, "hang"), rt.ExecutionObservation{LoopGate: true})
		if !errors.Is(err, context.DeadlineExceeded) || confiner.closed != 1 {
			t.Fatalf("err = %v, closed %d times", err, confiner.closed)
		}
	})
	t.Run("cancel", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		started := make(chan struct{})
		confiner := &fakeConfiner{hang: true}
		go func() { <-started; cancel() }()
		_, err := Executor{Confiner: &signalling{confiner, started}}.testCommand(ctx, configOf(t, confinedNode(t, "hang")), rt.ExecutionObservation{LoopGate: true})
		if !errors.Is(err, context.Canceled) || confiner.closed != 1 {
			t.Fatalf("err = %v, closed %d times", err, confiner.closed)
		}
	})
}

// signalling says when Await began.
type signalling struct {
	*fakeConfiner
	awaiting chan struct{}
}

func (s *signalling) Confine(ctx context.Context, command *exec.Cmd, limits Limits) (ConfinedStart, error) {
	_, err := s.fakeConfiner.Confine(ctx, command, limits)
	return s, err
}
func (s *signalling) Await() (bool, error) {
	close(s.awaiting)
	return s.fakeConfiner.Await()
}

func configOf(t *testing.T, n graph.NodeDefinition) config {
	t.Helper()
	c, err := parse(n)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestConfinementKeyAcceptsOnlyItsValuesOnATestCommand(t *testing.T) {
	for _, value := range []any{"", "off", "Required", true, nil} {
		n := testCommandNode(t, "pass")
		n.Config["confinement"] = value
		if err := (Executor{}).ValidateNodeConfig("w", n); err == nil {
			t.Errorf("%#v accepted", value)
		}
	}
	for kind, n := range gateBases(t.TempDir()) {
		if kind == KindTestCommand {
			continue
		}
		n.Config["confinement"] = graph.ConfinementRequired
		if err := (Executor{}).ValidateNodeConfig("w", n); err == nil || !strings.Contains(err.Error(), "confinement") {
			t.Errorf("%s: err = %v", kind, err)
		}
	}
}

// What is asked of the system before the start ends with the check's time limit
// and with a cancel.
//
// roadmap: F3.9f-AC11
func TestConfinerGetsTheContextOfTheCheck(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var limit time.Time
	var after error
	confiner := &fakeConfiner{refuse: errors.New("seen enough"), given: func(given context.Context) {
		limit, _ = given.Deadline()
		cancel()
		after = given.Err()
	}}
	_, err := Executor{Confiner: confiner, TestBound: time.Hour}.testCommand(ctx, configOf(t, confinedNode(t, "pass")), rt.ExecutionObservation{LoopGate: true})
	if err == nil || limit.IsZero() || time.Until(limit) > time.Hour {
		t.Fatalf("time limit %v, err %v", limit, err)
	}
	if !errors.Is(after, context.Canceled) {
		t.Errorf("after the cancel the confiner's context says %v", after)
	}
}

// A private directory that stays is said in fixed words, never with its path and
// never as output of the check.
func TestDirectoryThatStaysIsNoEvidenceOfTheCheck(t *testing.T) {
	var reasons []string
	for range 2 {
		confiner := &fakeConfiner{confined: true, localhost: true, stuck: true}
		check, err := runTestCommand(t, Executor{Confiner: confiner}, confinedNode(t, "fail"), rt.ExecutionObservation{LoopGate: true})
		if err == nil || check.Verdict != events.CheckRed || confiner.closed != 1 {
			t.Fatalf("err %v, %+v, closed %d times", err, check, confiner.closed)
		}
		for _, e := range check.Evidence {
			if output := string(e.Stdout) + string(e.Stderr); strings.Contains(output, "tarmind") {
				t.Errorf("evidence holds %q", output)
			}
		}
		reasons = append(reasons, check.Reason)
	}
	if reasons[0] != reasons[1] || !strings.HasSuffix(reasons[0], "localhost: private"+rt.CheckCleanupNote) || strings.Contains(reasons[0], "tarmind-node") {
		t.Fatalf("reasons %q", reasons)
	}
}

// A check without a verdict says it too, and keeps what its error is.
func TestDirectoryThatStaysIsSaidWithoutAVerdictToo(t *testing.T) {
	confiner := &fakeConfiner{stuck: true}
	check, err := runTestCommand(t, Executor{Confiner: confiner}, confinedNode(t, "pass"), rt.ExecutionObservation{LoopGate: true})
	requireUnconfined(t, check, err)
	if !strings.HasSuffix(err.Error(), rt.CheckCleanupNote) || strings.Contains(err.Error(), "tarmind-node") {
		t.Fatalf("err = %v", err)
	}
}
