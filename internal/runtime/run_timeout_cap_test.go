package runtime

import (
	"context"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/adapter/system"
	"github.com/Neuvelia/tarmind/internal/adapter/yamlgraph"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/run"
)

func limitsDefinition(seconds *int) *graph.Definition {
	def := definition(map[string]graph.NodeDefinition{"a": {Type: "shell"}})
	if seconds != nil {
		def.Limits = &graph.LimitsDefinition{RunTimeoutSeconds: seconds}
	}
	return def
}

// The cap only shortens: the effective limit is the shorter of the graph's
// limit and the cap, and a cap alone sets one (F3.4 Q5).
//
// roadmap: F3.4-AC2
func TestRunTimeoutCapOnlyShortens(t *testing.T) {
	tests := []struct {
		name   string
		graph  *int
		cap    time.Duration
		want   time.Duration
		wantOK bool
	}{
		{"no limit at all", nil, 0, 0, false},
		{"graph limit only", intp(30), 0, 30 * time.Second, true},
		{"cap alone sets the limit", nil, 5 * time.Second, 5 * time.Second, true},
		{"cap shorter than the graph limit wins", intp(30), 5 * time.Second, 5 * time.Second, true},
		{"cap longer than the graph limit loses", intp(30), time.Hour, 30 * time.Second, true},
		{"cap equal to the graph limit", intp(30), 30 * time.Second, 30 * time.Second, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := TimeLimits{RunTimeoutCap: tt.cap}.runTimeout(limitsDefinition(tt.graph))
			if got != tt.want || ok != tt.wantOK {
				t.Fatalf("runTimeout = %s, %t; want %s, %t", got, ok, tt.want, tt.wantOK)
			}
		})
	}
}

func runWithCap(t *testing.T, seconds *int, limits TimeLimits) run.Result {
	t.Helper()
	return runWithCapUnder(t, context.Background(), seconds, limits)
}

func runWithCapUnder(t *testing.T, ctx context.Context, seconds *int, limits TimeLimits) run.Result {
	t.Helper()
	result, err := Run(ctx, limitsDefinition(seconds), nil, executorFunc(waitForCtx), Options{GraphVersion: yamlgraph.Marshal, Clock: system.Clock{}, IDs: system.IDs{}, TimeLimits: limits})
	if err != nil {
		t.Fatal(err)
	}
	return result
}

// A cap that shortens the run ends it exactly like a graph limit: cancelled
// with reason run_timeout, so the override is visible in the recorded reason.
//
// roadmap: F3.4-AC2
func TestRunTimeoutCapEndsTheRunWithRunTimeoutReason(t *testing.T) {
	for name, seconds := range map[string]*int{"without a graph limit": nil, "shorter than the graph limit": intp(3600)} {
		t.Run(name, func(t *testing.T) {
			result := runWithCap(t, seconds, TimeLimits{RunTimeoutCap: 30 * time.Millisecond, AbandonBound: time.Second})
			if result.State != run.RunCancelled || result.Reason != run.CancelRunTimeout {
				t.Fatalf("run = %v reason %q", result.State, result.Reason)
			}
		})
	}
}

// A cap longer than the graph limit leaves the graph's limit in force. The
// caller's context carries a backstop with a different typed reason, so a cap
// that wrongly extended the limit ends the run with interrupt, not run_timeout,
// instead of the test asserting on wall-clock time.
//
// roadmap: F3.4-AC2
func TestRunTimeoutCapDoesNotExtendTheGraphLimit(t *testing.T) {
	backstop, cancel := context.WithTimeoutCause(context.Background(), 30*time.Second, run.CancelCause{Reason: run.CancelInterrupt})
	defer cancel()
	result := runWithCapUnder(t, backstop, intp(1), TimeLimits{SecondUnit: 20 * time.Millisecond, RunTimeoutCap: time.Hour, AbandonBound: time.Second})
	if result.State != run.RunCancelled || result.Reason != run.CancelRunTimeout {
		t.Fatalf("run = %v reason %q; the graph limit did not end the run", result.State, result.Reason)
	}
}
