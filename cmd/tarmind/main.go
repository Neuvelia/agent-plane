package main

import (
	"os"
	"os/signal"
	"syscall"

	"github.com/Neuvelia/tarmind/internal/adapter/confine"
)

func main() {
	confine.RunHelper() // a confined launch of this binary never reaches the CLI
	os.Exit(runMain())
}

func runMain() int {
	// Let writes to closed stdout/stderr pipes return EPIPE so the CLI can
	// report its documented output-error status and cancel active work.
	signal.Ignore(syscall.SIGPIPE)
	// The first SIGINT, SIGTERM or SIGHUP cancels with the typed cause "interrupt"
	// (ADR-0028); a second SIGINT/SIGTERM escalates to a hard kill and a third
	// ends the process (signals.go).
	signals, reset, stop := notifyInterrupts()
	defer stop()
	ctx, cancel := interruptContext(signals, reset)
	defer cancel(nil)
	stdout := forDisplay(os.Stdout, isTerminal(os.Stdout))
	stderr := forDisplay(os.Stderr, isTerminal(os.Stderr))
	return runCommand(ctx, os.Args[1:], stdout, stderr)
}
