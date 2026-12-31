//go:build !windows

package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/api"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	enginert "github.com/Neuvelia/tarmind/internal/runtime"
	"github.com/Neuvelia/tarmind/internal/store"
)

// spyJobs records what one run hands to its jobs.
type spyJobs struct {
	mu          sync.Mutex
	root        string
	kept, ended []string
}

func (s *spyJobs) under(root string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.root = root
}

func (s *spyJobs) keep(directory string, _ ownedTree) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.kept = append(s.kept, directory)
}

func (s *spyJobs) End(_ context.Context, directory string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ended = append(s.ended, directory)
	return nil
}

// requireWired fails unless the executors gave the jobs a tree of a worktree and
// the worktree manager asked them to end it. Only the node runs in "sub": the
// manager's own Git processes run at the root of a worktree.
func (s *spyJobs) requireWired(t *testing.T) {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.ended) == 0 {
		t.Fatal("no removal asked the jobs")
	}
	for _, directory := range s.ended {
		if s.root == "" || !below(s.root, directory) || !slices.Contains(s.kept, filepath.Join(directory, "sub")) {
			t.Fatalf("root %q, ended %q, kept %q", s.root, s.ended, s.kept)
		}
	}
}

func spied() (*spyJobs, jobsSource) {
	spy := &spyJobs{}
	return spy, func() runJobs { return spy }
}

// wiredRepo is a committed repository with the directory "sub".
func wiredRepo(t *testing.T) string {
	t.Helper()
	dir := jobRepo(t)
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sub", "keep.txt"), []byte("keep\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	wsGit(t, dir, "add", ".")
	wsGit(t, dir, "commit", "-qm", "sub")
	return dir
}

// wiredGraph is one isolated loop Shell that runs script in "sub" of source.
func wiredGraph(t *testing.T, source, script string) string {
	t.Helper()
	source = filepath.Join(source, "sub")
	node := strings.ReplaceAll(shellIsolationNode("work", source, script), "GATE_CWD", quote(source))
	return writeGraph(t, "schema_version: 0\nid: wired\nunits: [work]\ninputs: {}\nnodes:\n"+node+"edges: []\noutputs: {}\n")
}

// resumeServed retries node work of run id over the route and waits for its end.
func resumeServed(t *testing.T, runStore store.Store, config serveRunOptions, id string) {
	t.Helper()
	released := make(chan struct{})
	resumes := serveResumer{store: runStore, config: config, goos: runtime.GOOS, hooks: resumeHooks{released: func() { close(released) }}}
	server := &api.Server{Token: hookedToken, Store: runStore, Hub: api.NewHub(), Resume: resumes.resume}
	listening := httptest.NewServer(server.Handler())
	defer listening.Close()
	status, body := hookedCall(context.Background(), t, "POST", listening.URL+"/runs/"+id+"/resume", `{"retry":["work"]}`)
	if status != http.StatusAccepted {
		t.Fatalf("%d %s", status, body)
	}
	awaitSignal(t, released)
}

// `run` and `runs resume` compose their executors in runOutput.start.
//
// roadmap: F3.1-AC9
func TestRunHandsItsJobsToExecutorsAndWorktrees(t *testing.T) {
	t.Parallel()
	def, err := readDefinition(wiredGraph(t, wiredRepo(t), "echo x >made.txt"))
	if err != nil {
		t.Fatal(err)
	}
	spy, source := spied()
	composition := runComposition{def: def, concurrency: 1, isolation: isolationFlags{root: filepath.Join(t.TempDir(), "wt"), retain: "never"}}
	out := runOutput{command: "run", jsonMode: true, stdout: io.Discard, stderr: io.Discard, jobs: source}
	opts, _, err := composition.options(out)
	if err != nil {
		t.Fatal(err)
	}
	done := out.start(context.Background(), runJob{
		options: opts,
		executor: func(record processRecorders) enginert.Executor {
			return composeExecutor(def, &adapterFlags{}, composition.term.policy(), record)
		},
		start: func(ctx context.Context, executor enginert.Executor, opts enginert.Options) (run.Result, error) {
			return enginert.Run(ctx, def, nil, executor, opts)
		},
	})
	if done.err != nil || done.result.State != run.RunSucceeded {
		t.Fatalf("%v %v", done.result.State, done.err)
	}
	spy.requireWired(t)
}

// A served run and its served resume each get their own jobs.
//
// roadmap: F3.1-AC9
func TestServedRunAndResumeHandTheirJobsToExecutorsAndWorktrees(t *testing.T) {
	t.Parallel()
	ready := filepath.Join(t.TempDir(), "ready")
	graphPath := wiredGraph(t, wiredRepo(t), "test -f "+strconv.Quote(ready)+" && echo x >made.txt")
	dir := t.TempDir()
	runStore := store.Store{Dir: dir}
	spy, source := spied()
	config := serveRunOptions{concurrency: 1, policyMode: graph.PolicyModeAudit, resumable: io.Discard, jobs: source, term: termination{grace: time.Second},
		isolation: isolationFlags{root: filepath.Join(t.TempDir(), "wt"), retain: "never"}}
	persist := func(events.Event) error { return nil }
	if err := starter(runStore, config)(context.Background(), api.StartRequest{GraphPath: graphPath}, persist, nil); err != nil {
		t.Fatal(err)
	}
	spy.requireWired(t)

	if err := os.WriteFile(ready, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	resumed, again := spied()
	config.jobs = again
	id, _ := onlyRun(t, dir)
	cutLog(t, runStore, id, events.NodeStarted, "work") // the runner died here
	resumeServed(t, runStore, config, id)
	resumed.requireWired(t)
}
