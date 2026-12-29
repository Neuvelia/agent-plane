package main

import (
	"context"
	"errors"
	"io"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/store"
	"github.com/Neuvelia/tarmind/internal/testenv"
)

// hangingUpPersister cancels the command when the node starts, as a hangup
// does, and answers the append of run_finished with finish.
type hangingUpPersister struct {
	hangUp context.CancelFunc
	finish error
}

func (p hangingUpPersister) Append(event events.Event) error {
	switch event.Type {
	case events.NodeStarted:
		p.hangUp()
	case events.RunFinished:
		return p.finish
	}
	return nil
}

func (hangingUpPersister) Close() error { return nil }

// terminalOutput is an output that fails once its terminal has hung up.
type terminalOutput struct{ hungUp context.Context }

func (o terminalOutput) Write(p []byte) (int, error) {
	if o.hungUp.Err() != nil {
		return 0, errors.New("terminal closed")
	}
	return len(p), nil
}

// The exit code says interrupted whether or not the output survived the hangup,
// but a run whose end was not stored exits 1 in both cases.
// roadmap: F3.4-AC1
func TestInterruptedRunExitCode(t *testing.T) {
	testenv.RequireExecutable(t, "/bin/sh")
	path := graphFile(t, `schema_version: 0
id: hangup
inputs: {}
nodes:
  work:
    type: shell
    config: {command: /bin/sh, args: [-c, exec sleep 600]}
    outputs: {}
edges: []
outputs: {}
`)
	stores := map[string]struct {
		finish error
		want   int
	}{
		"stored":        {nil, exitInterrupted},
		"store failure": {errors.New("disk full"), exitInternal},
	}
	for storeName, stored := range stores {
		for mode, flags := range map[string][]string{"text": nil, "watch": {"--watch"}, "json": {"--json"}} {
			for _, dead := range []bool{false, true} {
				name := storeName + "/" + mode + "/live output"
				if dead {
					name = storeName + "/" + mode + "/dead output"
				}
				t.Run(name, func(t *testing.T) {
					ctx, cancel := context.WithCancel(context.Background())
					defer cancel()
					old := openPersister
					openPersister = func(store.Store, []byte) persister { return hangingUpPersister{cancel, stored.finish} }
					t.Cleanup(func() { openPersister = old })
					output := io.Discard
					if dead {
						output = terminalOutput{ctx}
					}
					args := append([]string{"run", path, "--store-dir", t.TempDir()}, flags...)
					if code := runCommand(ctx, args, output, output); code != stored.want {
						t.Fatalf("exit %d, want %d", code, stored.want)
					}
					if ctx.Err() == nil {
						t.Fatal("the node never started")
					}
				})
			}
		}
	}
}

// A command interrupted before it appended anything exits 130 even when it
// cannot say so; another failure that cannot be written stays 1.
// roadmap: F3.4-AC1
func TestFailureThatCannotBeWritten(t *testing.T) {
	for name, jsonMode := range map[string]bool{"text": false, "json": true} {
		t.Run(name, func(t *testing.T) {
			output := runOutput{command: resumeName, jsonMode: jsonMode, stdout: failingOutput{}, stderr: failingOutput{}}
			if code := output.fail(startFailure(&interruptedError{err: context.Canceled})); code != exitInterrupted {
				t.Errorf("interrupted: exit %d, want %d", code, exitInterrupted)
			}
			if code := output.fail(runFailure{exit: exitRun, problem: &cliError{Message: "refused"}}); code != exitInternal {
				t.Errorf("refused: exit %d, want %d", code, exitInternal)
			}
		})
	}
}
