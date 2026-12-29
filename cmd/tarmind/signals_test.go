package main

import (
	"context"
	"os"
	"syscall"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/domain/run"
)

func closedWithin(t *testing.T, ch <-chan struct{}) bool {
	t.Helper()
	select {
	case <-ch:
		return true
	case <-time.After(5 * time.Second):
		return false
	}
}

// notClosed proves a negative, which no channel can signal, so it waits a
// short bounded window. A wrong close would come from the counting goroutine
// right after the cancel the test has already observed, so a regression shows
// up well inside 50 ms; a slow machine can only make the test miss a
// regression, never fail a correct implementation.
func notClosed(ch <-chan struct{}) bool {
	select {
	case <-ch:
		return false
	case <-time.After(50 * time.Millisecond):
		return true
	}
}

// The first signal cancels with the typed cause "interrupt" and nothing more;
// the second escalates and restores the default signal behaviour; a closed
// channel ends the counter without either (F3.4 task 2, ADR-0028).
// roadmap: F3.4-AC1, F3.4-AC2
func TestInterruptContextCountsSignals(t *testing.T) {
	signals := make(chan os.Signal, 2)
	reset := make(chan struct{})
	ctx, cancel := interruptContext(signals, func() { close(reset) })
	defer cancel(nil)
	escalate := escalation(ctx)
	if escalate == nil {
		t.Fatal("the context must carry the escalation channel")
	}

	signals <- syscall.SIGTERM
	if !closedWithin(t, ctx.Done()) {
		t.Fatal("the first signal must cancel the context")
	}
	if run.IsHangup(context.Cause(ctx)) {
		t.Fatal("SIGTERM is no hangup")
	}
	if reason, ok := run.ReasonOf(context.Cause(ctx)); !ok || reason != run.CancelInterrupt {
		t.Fatalf("cause = %v, want typed interrupt", context.Cause(ctx))
	}
	if !notClosed(escalate) || !notClosed(reset) {
		t.Fatal("the first signal must not escalate or reset")
	}

	signals <- os.Interrupt
	if !closedWithin(t, escalate) {
		t.Fatal("the second signal must close the escalation channel")
	}
	if !closedWithin(t, reset) {
		t.Fatal("the second signal must restore the default signal behaviour")
	}
}

// A closing terminal can send SIGHUP twice, so only SIGINT and SIGTERM
// escalate after the first signal (#509).
// roadmap: F3.4-AC1
func TestRepeatedHangupDoesNotEscalate(t *testing.T) {
	signals := make(chan os.Signal, 4)
	reset := make(chan struct{})
	ctx, cancel := interruptContext(signals, func() { close(reset) })
	defer cancel(nil)

	signals <- syscall.SIGHUP
	if !closedWithin(t, ctx.Done()) {
		t.Fatal("a hangup must cancel the context")
	}
	if !run.IsHangup(context.Cause(ctx)) {
		t.Fatal("the cause must name the hangup")
	}
	if reason, ok := run.ReasonOf(context.Cause(ctx)); !ok || reason != run.CancelInterrupt {
		t.Fatalf("cause = %v, want typed interrupt", context.Cause(ctx))
	}
	signals <- syscall.SIGHUP
	signals <- syscall.SIGHUP
	if !notClosed(escalation(ctx)) || !notClosed(reset) {
		t.Fatal("a repeated hangup must not escalate")
	}

	signals <- syscall.SIGTERM
	if !closedWithin(t, escalation(ctx)) || !closedWithin(t, reset) {
		t.Fatal("SIGTERM after a hangup must escalate")
	}
}

func TestInterruptContextWithoutSignalsStaysLive(t *testing.T) {
	signals := make(chan os.Signal)
	ctx, cancel := interruptContext(signals, func() { t.Error("unexpected reset") })
	close(signals)
	defer cancel(nil)
	if ctx.Err() != nil || !notClosed(escalation(ctx)) {
		t.Fatal("a closed signal channel must not cancel or escalate")
	}
}

func TestEscalationIsNilWithoutAMainContext(t *testing.T) {
	if escalation(context.Background()) != nil {
		t.Fatal("a plain context has no escalation channel")
	}
}
