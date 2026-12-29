package runtime_test

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/runtime"
	"github.com/Neuvelia/tarmind/internal/testenv"
)

// A producer mounts a throwaway directory in its worktree. Its result stays what
// it was, the files behind the mount survive the cleanup and the user learns why
// the worktree is still there. Every policy that removes is covered.
func TestIsolatedWorktreeWithAMountIsKept(t *testing.T) {
	testenv.RequireBindMounts(t)
	for name, tc := range map[string]struct {
		policy   runtime.RetainPolicy
		accepted bool
		state    run.State
	}{
		"accepted, default policy": {runtime.RetainFailed, true, run.RunSucceeded},
		"rejected, policy never":   {runtime.RetainNever, false, run.RunFailed},
	} {
		t.Run(name, func(t *testing.T) {
			src := preciousSource(t)
			behind := t.TempDir()
			isoWrite(t, behind, "f", "keep me\n")
			var target string // written by the only attempt, read after the run
			producer, _ := editAdapter(t, func(t *testing.T, in agent.AgentExecutionInput, _ int) bool {
				target = filepath.Join(in.Workspace, "sub", "dir")
				testenv.BindMount(t, behind, target)
				return tc.accepted
			})
			result := runWith(t, isolatedLoop(src), compose(producer), gitOptions(newGitWorkspaces(t), tc.policy))
			if got := isoRead(t, behind, "f"); got != "keep me\n" {
				t.Errorf("the file behind the mount = %q", got)
			}
			if result.State != tc.state {
				t.Fatalf("state %s, want %s (failure %+v)", result.State, tc.state, result.Failure)
			}
			requireKeptForMount(t, result, target)
		})
	}
}

func requireKeptForMount(t *testing.T, result run.Result, target string) {
	t.Helper()
	released := eventsOf(result, events.WorkspaceReleased)[0].Payload.(events.WorkspaceReleasedPayload)
	if released.Action != events.WorkspaceRetained || released.Reason != events.ReleaseCleanupError || released.CleanupError != "mount_check_failed" {
		t.Fatalf("released %+v", released)
	}
	if _, err := os.Stat(filepath.Join(released.Path, "a.txt")); err != nil {
		t.Fatalf("the worktree was not kept: %v", err)
	}
	retained := result.Isolation.Retained
	if len(retained) != 1 || !strings.Contains(retained[0].CleanupAdvice, strconv.Quote(target)) {
		t.Fatalf("retained %+v does not name the mount", retained)
	}
}

// A mount over the worktree root hides its .git file, so it ends the node as a
// replaced root (#425); the cleanup still names the mount.
func TestIsolatedWorktreeUnderAMountFailsAndIsKept(t *testing.T) {
	testenv.RequireBindMounts(t)
	src := preciousSource(t)
	behind := t.TempDir()
	isoWrite(t, behind, "f", "keep me\n")
	var target string // written by the only attempt, read after the run
	producer, _ := editAdapter(t, func(t *testing.T, in agent.AgentExecutionInput, _ int) bool {
		target = in.Workspace
		testenv.BindMount(t, behind, target)
		return true
	})
	result := runWith(t, isolatedLoop(src), compose(producer), gitOptions(newGitWorkspaces(t), runtime.RetainNever))
	if got := isoRead(t, behind, "f"); got != "keep me\n" {
		t.Errorf("the file behind the mount = %q", got)
	}
	if result.Failure == nil || !strings.Contains(result.Failure.Err.Error(), "no longer leads to its directory") {
		t.Fatalf("failure %+v", result.Failure)
	}
	if kept := result.Isolation.Retained; len(kept) != 1 || !strings.Contains(kept[0].CleanupAdvice, strconv.Quote(target)) {
		t.Fatalf("retained %+v does not name the mount", kept)
	}
}
