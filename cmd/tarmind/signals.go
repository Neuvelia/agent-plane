package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/Neuvelia/tarmind/internal/domain/run"
)

// escalationKey is the context key of the channel main closes on the second
// interrupt. Commands read it into proctree.Policy.Escalate so a hard kill
// skips the rest of the grace (F3.4 task 2, ADR-0028).
type escalationKey struct{}

// escalation is the second-interrupt channel ctx carries; nil means none, and a
// nil channel never fires.
func escalation(ctx context.Context) <-chan struct{} {
	escalate, _ := ctx.Value(escalationKey{}).(<-chan struct{})
	return escalate
}

// interruptContext returns the context of one CLI process and counts signals
// on signals: the first cancels it with the typed cause "interrupt" and starts
// the graceful shutdown, the second closes the channel behind escalation(ctx)
// and calls reset, which restores the default signal behaviour so a third
// signal ends the process. The counting goroutine ends after the second signal.
func interruptContext(signals <-chan os.Signal, reset func()) (context.Context, context.CancelCauseFunc) {
	ctx, cancel := context.WithCancelCause(context.Background())
	escalate := make(chan struct{})
	go countSignals(signals, func() { cancel(run.CancelCause{Reason: run.CancelInterrupt}) }, func() {
		close(escalate)
		reset()
	})
	return context.WithValue(ctx, escalationKey{}, (<-chan struct{})(escalate)), cancel
}

// countSignals calls first on the first signal and second on the next one,
// then returns.
func countSignals(signals <-chan os.Signal, first, second func()) {
	if _, ok := <-signals; !ok {
		return
	}
	first()
	if _, ok := <-signals; !ok {
		return
	}
	second()
}

// notifyInterrupts registers SIGINT and SIGTERM and returns the channel, the
// reset that restores their default behaviour, and the stop that unregisters.
func notifyInterrupts() (signals chan os.Signal, reset, stop func()) {
	signals = make(chan os.Signal, 2)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	return signals,
		func() { signal.Reset(os.Interrupt, syscall.SIGTERM) },
		func() { signal.Stop(signals) }
}
