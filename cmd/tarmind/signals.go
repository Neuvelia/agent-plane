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
// on signals: the first cancels it with the typed cause "interrupt", which says
// whether it was a hangup (ADR-0091), and starts the graceful shutdown, the
// second closes the channel behind escalation(ctx) and calls reset, which
// restores the default signal behaviour so a third signal ends the process. The
// first is the one the Go runtime hands over first, which for signals that arrive
// together need not be the one that was sent first. A SIGHUP cancels like the other two but never
// escalates: one closing terminal can deliver it twice (the shell and the
// kernel), which must not skip the grace. The counting goroutine ends after the
// second counted signal.
func interruptContext(signals <-chan os.Signal, reset func()) (context.Context, context.CancelCauseFunc) {
	ctx, cancel := context.WithCancelCause(context.Background())
	escalate := make(chan struct{})
	go countSignals(signals, func(sig os.Signal) {
		cancel(run.CancelCause{Reason: run.CancelInterrupt, Hangup: sig == syscall.SIGHUP})
	}, func() {
		close(escalate)
		reset()
	})
	return context.WithValue(ctx, escalationKey{}, (<-chan struct{})(escalate)), cancel
}

// countSignals calls first on the first signal and second on the next one that
// is not a SIGHUP, then returns.
func countSignals(signals <-chan os.Signal, first func(os.Signal), second func()) {
	sig, ok := <-signals
	if !ok {
		return
	}
	first(sig)
	for sig := range signals {
		if sig != syscall.SIGHUP {
			second()
			return
		}
	}
}

// notifyInterrupts registers SIGINT, SIGTERM and SIGHUP and returns the
// channel, the reset that restores the default behaviour of SIGINT and SIGTERM,
// and the stop that unregisters. A SIGHUP that was ignored when the process
// started (nohup) is not registered, so it stays ignored here and in child
// processes. SIGHUP is never reset: a closing terminal can send it again during
// the shutdown. SIGQUIT keeps the Go runtime's stack dump. Windows never raises
// SIGHUP.
func notifyInterrupts() (signals chan os.Signal, reset, stop func()) {
	signals = make(chan os.Signal, 4)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	if !signal.Ignored(syscall.SIGHUP) {
		signal.Notify(signals, syscall.SIGHUP)
	}
	return signals,
		func() { signal.Reset(os.Interrupt, syscall.SIGTERM) },
		func() { signal.Stop(signals) }
}
