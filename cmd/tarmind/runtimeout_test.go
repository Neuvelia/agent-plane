package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"os/signal"
	"regexp"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/domain/events"
)

// waitIgnoringTerm is the helper child that survives the graceful request, so
// the tree is force-killed after the grace.
func waitIgnoringTerm() {
	signal.Ignore(syscall.SIGTERM)
	_, _ = os.Stderr.WriteString("child-ready\n")
	for {
		time.Sleep(time.Hour)
	}
}

func TestRunTimeoutFlagRejectsNonPositiveAndMalformedValues(t *testing.T) {
	path := graphFile(t, oneNode)
	for _, value := range []string{"0s", "-5s", "0", "soon", ""} {
		for _, mode := range []string{"--json", "--watch"} {
			var out, errout bytes.Buffer
			code := runCommand(context.Background(), []string{"run", path, mode, "--run-timeout", value}, &out, &errout)
			if code != exitUsage {
				t.Errorf("--run-timeout %q %s: exit %d, want %d (stderr %q)", value, mode, code, exitUsage, errout.String())
			}
			if mode == "--watch" && !strings.Contains(errout.String(), "run-timeout") {
				t.Errorf("--run-timeout %q: error does not name the flag: %q", value, errout.String())
			}
		}
	}
}

func TestRunTimeoutFlagFeedsTheTimeLimits(t *testing.T) {
	var flagValue runTimeoutFlag
	if err := flagValue.Set("90s"); err != nil {
		t.Fatal(err)
	}
	term, err := parseRunTermination(5*time.Second, &flagValue, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := term.limits().RunTimeoutCap; got != 90*time.Second {
		t.Fatalf("RunTimeoutCap = %s, want 1m30s", got)
	}
	unset, err := parseRunTermination(5*time.Second, &runTimeoutFlag{}, nil)
	if err != nil || unset.limits().RunTimeoutCap != 0 {
		t.Fatalf("an unset flag must not cap the run: %+v, %v", unset.limits(), err)
	}
}

// A kill is shown with the time from the cancel request to the kill; a graceful
// exit, an already-exited tree and a kill of an earlier attempt are not.
func TestHumanOutputShowsForcedAfterOnlyForForcedKills(t *testing.T) {
	terminated := func(method string, elapsed int64) events.Event {
		return events.Event{Type: events.ProcessTerminated, NodeID: "work", Payload: events.ProcessTerminatedPayload{Method: method, GraceMS: 5000, ElapsedMS: elapsed}}
	}
	cancelled := events.Event{Type: events.NodeTerminated, NodeID: "work", Payload: events.NodeTerminatedPayload{Status: "cancelled", Reason: "run_timeout"}}
	tests := []struct {
		name   string
		events []events.Event
		want   string
	}{
		{"forced", []events.Event{terminated(events.ProcessForced, 5042), cancelled}, "work cancelled (run_timeout), forced after 5.0s\n"},
		{"forced after a short grace", []events.Event{terminated(events.ProcessForced, 300), cancelled}, "work cancelled (run_timeout), forced after 0.3s\n"},
		{"graceful", []events.Event{terminated(events.ProcessGraceful, 40), cancelled}, "work cancelled (run_timeout)\n"},
		{"already exited", []events.Event{terminated(events.ProcessAlreadyExited, 0), cancelled}, "work cancelled (run_timeout)\n"},
		{"no process record", []events.Event{cancelled}, "work cancelled (run_timeout)\n"},
		{"earlier attempt was killed", []events.Event{terminated(events.ProcessForced, 5042), {Type: events.AttemptStarted, NodeID: "work", Payload: events.AttemptStartedPayload{Number: 2, MaxAttempts: 3}}, cancelled}, "work attempt 2/3 started: \nwork cancelled (run_timeout)\n"},
		{"failed node timeout", []events.Event{terminated(events.ProcessForced, 2100), {Type: events.NodeFinished, NodeID: "work", Payload: events.NodeFinishedPayload{Status: "failed", Reason: "node_timeout"}}}, "work failed (node_timeout), forced after 2.1s\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out, errOut bytes.Buffer
			renderer := newEventRenderer(&out, &errOut, false)
			for _, event := range tt.events {
				if err := renderer.Event(event); err != nil {
					t.Fatal(err)
				}
			}
			if got := errOut.String(); got != tt.want {
				t.Fatalf("output = %q, want %q", got, tt.want)
			}
		})
	}
}

func runWatchWith(t *testing.T, graph string, args ...string) (int, string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	var stderr bytes.Buffer
	command := exec.CommandContext(ctx, builtCLI(t), append([]string{"run", graphFile(t, graph), "--watch"}, args...)...)
	command.Stderr = &stderr
	return exitCodeOf(t, command.Run()), stderr.String()
}

// --run-timeout shortens a longer graph limit and sets one when there is none;
// a longer flag leaves the graph's limit in force. A child that ignores the
// graceful request is shown as forced, one that exits on it is not.
//
// roadmap: F3.4-AC2
func TestBuiltBinaryRunTimeoutFlagShortensAndShowsForcedKill(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("the helper children are terminated with Unix process-tree semantics")
	}
	withLimit := func(graph, limit string) string {
		return strings.Replace(graph, "inputs: {}\n", "inputs: {}\nlimits: {run_timeout_seconds: "+limit+"}\n", 1)
	}
	waiting := strings.Replace(oneNode, `"echo"]`, `"wait"]`, 1)
	stubborn := strings.Replace(oneNode, `"echo"]`, `"ignore-term-wait"]`, 1)
	forced := regexp.MustCompile(`work cancelled \(run_timeout\), forced after \d+\.\ds`)

	t.Run("no graph limit", func(t *testing.T) {
		code, stderr := runWatchWith(t, waiting, "--run-timeout", "2s")
		if code != exitRunTimeout || !strings.Contains(stderr, "Run cancelled (run_timeout)") || forced.MatchString(stderr) {
			t.Fatalf("exit %d, stderr %q", code, stderr)
		}
	})
	t.Run("flag shorter than the graph limit", func(t *testing.T) {
		code, stderr := runWatchWith(t, withLimit(waiting, "3600"), "--run-timeout", "2s")
		if code != exitRunTimeout || !strings.Contains(stderr, "Run cancelled (run_timeout)") {
			t.Fatalf("exit %d, stderr %q", code, stderr)
		}
	})
	t.Run("flag longer than the graph limit", func(t *testing.T) {
		code, stderr := runWatchWith(t, withLimit(waiting, "2"), "--run-timeout", "1h")
		if code != exitRunTimeout || !strings.Contains(stderr, "Run cancelled (run_timeout)") {
			t.Fatalf("exit %d, stderr %q", code, stderr)
		}
	})
	t.Run("a child that ignores the graceful request is forced", func(t *testing.T) {
		code, stderr := runWatchWith(t, stubborn, "--run-timeout", "2s", "--cancel-grace", "300ms")
		if code != exitRunTimeout || !forced.MatchString(stderr) {
			t.Fatalf("exit %d, stderr %q", code, stderr)
		}
	})
}
