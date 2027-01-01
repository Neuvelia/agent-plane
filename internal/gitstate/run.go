// Package gitstate observes and runs Git commands under hardened settings.
package gitstate

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"time"

	"github.com/Neuvelia/tarmind/internal/gitlocate"
	"github.com/Neuvelia/tarmind/internal/proctree"
)

// RunClass classifies why a controlled Git invocation failed. It never carries
// Git's own diagnostics: stderr is discarded so repository-controlled text
// cannot reach events or terminals through an error message.
type RunClass string

// Run classes returned in RunError.Class.
const (
	RunExit        RunClass = "exit"         // Git ran and returned a non-zero status
	RunTimeout     RunClass = "timeout"      // the per-command time bound elapsed
	RunCancelled   RunClass = "cancelled"    // the caller's context ended
	RunOutputLimit RunClass = "output_limit" // stdout exceeded RunOptions.StdoutLimit
	RunStart       RunClass = "start"        // Git could not be started
)

// resolveGit is a seam so tests can substitute a fake git; production keeps
// gitlocate.ResolveGit.
var resolveGit = gitlocate.ResolveGit

type writeOnly struct{ w io.Writer }

func (w writeOnly) Write(p []byte) (int, error) { return w.w.Write(p) }

// unopenedFolder starts the warning of a folder Git cannot open. Environment
// sets LC_ALL=C, so the text is not translated.
const unopenedFolder = "warning: could not open directory '"

// warnings keeps no text: it remembers that something was written, and whether
// a line of it started with unopenedFolder.
type warnings struct {
	any, unopened bool
	line          []byte // the start of the current line, no longer than the prefix
}

func (w *warnings) Write(p []byte) (int, error) {
	w.any = w.any || len(p) > 0
	for _, b := range p {
		switch {
		case b == '\n':
			w.line = w.line[:0]
		case len(w.line) < len(unopenedFolder):
			w.line = append(w.line, b)
			w.unopened = w.unopened || string(w.line) == unopenedFolder
		}
	}
	return len(p), nil
}

// RunError is the only error type returned by Run.
type RunError struct {
	Class    RunClass
	ExitCode int // -1 unless Class is RunExit
	cause    error
}

func (e *RunError) Error() string {
	if e.Class == RunExit {
		return fmt.Sprintf("git failed with exit status %d", e.ExitCode)
	}
	return "git " + string(e.Class)
}
func (e *RunError) Unwrap() error { return e.cause }

// RunOptions bounds one invocation. Zero values select the defaults used for
// workspace inspection: five seconds and 16 MiB of stdout.
type RunOptions struct {
	Timeout     time.Duration
	StdoutLimit int
	// Recorder is told about the Git process tree, so that a later runner can
	// find one that outlived this one (ADR-0083). Only a caller of a command
	// that changes something sets it; nil records nothing.
	Recorder proctree.Recorder
	// extraEnv is added to Environment; it only ever narrows what Git may do.
	extraEnv []string
}

// OfflineOptions are the options of a read of untrusted repository state: Git
// fetches no missing object over any protocol and reads every object as it is
// stored, not through refs/replace.
func OfflineOptions() RunOptions {
	return RunOptions{extraEnv: []string{"GIT_ALLOW_PROTOCOL=none", "GIT_NO_LAZY_FETCH=1", "GIT_NO_REPLACE_OBJECTS=1"}}
}

// WithoutReplaceObjects returns the options of a command that reads every
// object as it is stored, not through refs/replace.
func (o RunOptions) WithoutReplaceObjects() RunOptions {
	o.extraEnv = append(slices.Clone(o.extraEnv), "GIT_NO_REPLACE_OBJECTS=1")
	return o
}

// WithoutGrafts returns the options of a command that reads the parents of a
// commit as the commit records them, not through a grafts file.
func (o RunOptions) WithoutGrafts() RunOptions {
	o.extraEnv = append(slices.Clone(o.extraEnv), "GIT_GRAFT_FILE="+os.DevNull)
	return o
}

// WithIndexFile returns the options of a command that reads and writes the
// index at path instead of the worktree's own, which it then never touches. It
// writes that index whole: a split index would add a shared part to the
// repository's metadata.
func (o RunOptions) WithIndexFile(path string) RunOptions {
	o.extraEnv = append(slices.Clone(o.extraEnv), "GIT_INDEX_FILE="+path,
		"GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=core.splitIndex", "GIT_CONFIG_VALUE_0=false")
	return o
}

// WithObjectDirectory returns the options of a command that writes new objects
// below path instead of into the repository. The alternates file of path names
// the object stores it reads from.
func (o RunOptions) WithObjectDirectory(path string) RunOptions {
	o.extraEnv = append(slices.Clone(o.extraEnv), "GIT_OBJECT_DIRECTORY="+path)
	return o
}

// RunResult carries the output of a Git process that actually ran. ExitCode is
// meaningful even when Run also returns an error (for example `merge-tree`
// exits 1 and prints the conflicting paths).
type RunResult struct {
	Stdout   []byte
	ExitCode int
	// Warned reports that Git wrote to stderr, and Unopened that it said there
	// that it could not open a folder. The text is not kept.
	Warned, Unopened bool
}

// Run is the single hardened way this repository starts Git: the git
// found on PATH (ResolveGit), structured argv, a minimal fixed environment (no system or global config, no
// inherited GIT_* variables), hooks and fsmonitor disabled, bounded time and
// stdout, stderr discarded, no remote contacted. Callers pass any `-c key=value` they need (for
// example a commit identity) as leading arguments. It does not make the
// repository's own local configuration trustworthy; callers that create
// checkouts must additionally refuse repositories that configure filter
// drivers.
//
// Line-ending settings set with WithLineEndings are passed with -c.
func Run(ctx context.Context, dir string, opts RunOptions, args ...string) (RunResult, error) {
	return run(ctx, dir, opts, Environment, append(lineEndingsFrom(ctx).config(), args...)...)
}

func run(ctx context.Context, dir string, opts RunOptions, environment func(gitPath string) []string, args ...string) (RunResult, error) {
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	limit := opts.StdoutLimit
	if limit <= 0 {
		limit = 16 << 20
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	gitPath, err := resolveGit()
	if err != nil {
		return RunResult{ExitCode: -1}, &RunError{Class: RunStart, ExitCode: -1, cause: err}
	}
	argv := append(fixedConfig(gitPath), args...)
	cmd := exec.Command(gitPath, argv...)
	cmd.Dir = dir
	cmd.Env = append(environment(gitPath), opts.extraEnv...)
	var out limitedBuffer
	out.limit = limit
	// limitedBuffer embeds bytes.Buffer, whose promoted ReadFrom would let
	// io.Copy bypass the limit; expose only Write to the process.
	cmd.Stdout = writeOnly{&out}
	var diagnostics warnings
	cmd.Stderr = &diagnostics
	cmd.WaitDelay = time.Second
	err, termErr := runOwned(ctx, cmd, opts.Recorder)
	result := RunResult{Stdout: out.Bytes(), ExitCode: -1, Warned: diagnostics.any, Unopened: diagnostics.unopened}
	if cmd.ProcessState != nil {
		result.ExitCode = cmd.ProcessState.ExitCode()
	}
	if out.overflow {
		return result, &RunError{Class: RunOutputLimit, ExitCode: -1, cause: err}
	}
	if err == nil {
		return result, nil
	}
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return result, &RunError{Class: RunTimeout, ExitCode: -1, cause: errors.Join(err, ctx.Err(), termErr)}
	case ctx.Err() != nil:
		return result, &RunError{Class: RunCancelled, ExitCode: -1, cause: errors.Join(err, ctx.Err(), termErr)}
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return result, &RunError{Class: RunExit, ExitCode: exit.ExitCode(), cause: err}
	}
	return result, &RunError{Class: RunStart, ExitCode: -1, cause: err}
}

// fixedConfig is the configuration every invocation gets.
// safe.bareRepository=explicit keeps Git from treating a folder that merely
// holds Git files as a repository; only a .git directory or file is discovered,
// so linked worktrees and submodules work. Without
// core.longpaths Git for Windows fails on a path over MAX_PATH, or leaves an
// untracked one out of its listing and still exits 0; other systems ignore the
// key, so it is passed on Windows only.
func fixedConfig(gitPath string) []string {
	config := []string{"-c", "core.fsmonitor=false", "-c", "core.hooksPath=" + noGitDir(gitPath), "-c", "safe.bareRepository=explicit"}
	if runtime.GOOS == windowsOS {
		config = append(config, "-c", "core.longpaths=true")
	}
	return config
}

type termination struct {
	requested bool
	err       error
}

// runOwned runs cmd as a process tree this call owns. When ctx ends first the
// whole tree is terminated; a leader that exits on its own has descendants it
// left in the group swept, so no Git helper outlives Run. termErr reports a
// tree that could not be emptied. recorder, which may be nil, never changes
// either answer.
func runOwned(ctx context.Context, cmd *exec.Cmd, recorder proctree.Recorder) (err, termErr error) {
	if err := ctx.Err(); err != nil {
		return err, nil
	}
	tree, err := proctree.StartRecorded(cmd, nil, recorder)
	if err != nil {
		return err, nil
	}
	// The grace is cut short only when the context's owner says so (a stopping
	// server).
	policy := proctree.Policy{}.Under(ctx)
	exited := make(chan struct{})
	stopped := make(chan termination, 1)
	go func() {
		var c termination
		select {
		case <-ctx.Done():
			c.requested = true
			_, c.err = tree.Terminate(context.Background(), policy)
		case <-exited:
		}
		stopped <- c
	}()
	err = tree.Wait()
	close(exited)
	c := <-stopped
	if !c.requested {
		_, c.err = tree.Terminate(context.Background(), policy)
	}
	tree.Settle()
	return err, c.err
}
