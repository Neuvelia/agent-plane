package cliproc_test

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/agent/cliproc"
)

// failure is the error the test Fail constructor returns, so a test can read
// the code an adapter would have prefixed.
type failure struct{ code, message string }

func (f *failure) Error() string { return f.code + ": " + f.message }

func recordFail(code, message string, _ error) error { return &failure{code: code, message: message} }

func requireCode(t *testing.T, err error, code string) {
	t.Helper()
	var got *failure
	if !errors.As(err, &got) || got.code != code {
		t.Fatalf("err=%v, want code %q", err, code)
	}
}

// guardWorkspaces is a Workspaces port whose guard and confinement the test
// chooses.
type guardWorkspaces struct {
	guard    agent.GitGuard
	guardErr error
	confined bool
}

func (guardWorkspaces) Canonical(_ context.Context, workspace string) (string, error) {
	return workspace, nil
}

func (guardWorkspaces) Begin(context.Context, string) (cliproc.Observation, error) {
	return nil, errors.New("not used")
}

func (w guardWorkspaces) GitGuard(context.Context, string) (agent.GitGuard, error) {
	return w.guard, w.guardErr
}

func (w guardWorkspaces) Confined(string, string) bool { return w.confined }

type nilPointerGuard struct{}

func (*nilPointerGuard) Verify(context.Context) error { return nil }

func TestGitEvidenceWithoutWorkspacesFailsWithWorkspaceCode(t *testing.T) {
	_, err := cliproc.GitEvidence{Fail: recordFail}.Canonical(context.Background(), "/w")
	requireCode(t, err, "workspace")
}

func TestGitEvidenceNilGuardFailsClosedWithGitCode(t *testing.T) {
	var typedNil *nilPointerGuard
	for name, guard := range map[string]agent.GitGuard{"untyped": nil, "typed": typedNil} {
		evidence := cliproc.GitEvidence{Workspaces: guardWorkspaces{guard: guard}, Fail: recordFail}
		if _, err := evidence.Guard(context.Background(), "/w"); err == nil {
			t.Fatalf("%s nil guard was accepted", name)
		} else {
			requireCode(t, err, "git")
		}
	}
}

func TestGitEvidenceGuardErrorFailsWithGitCode(t *testing.T) {
	evidence := cliproc.GitEvidence{Workspaces: guardWorkspaces{guardErr: errors.New("boom")}, Fail: recordFail}
	_, err := evidence.Guard(context.Background(), "/w")
	requireCode(t, err, "git")
}

func TestWorkspaceRelativeAcceptsOnlyConfinedPathsInsideTheRoot(t *testing.T) {
	root := filepath.Join(t.TempDir(), "w")
	cases := []struct {
		name, reported string
		workspaces     cliproc.Workspaces
		want           string
		ok             bool
	}{
		{"relative", "a/b.txt", guardWorkspaces{confined: true}, "a/b.txt", true},
		{"absolute inside", filepath.Join(root, "c.txt"), guardWorkspaces{confined: true}, "c.txt", true},
		{"escape", "../x.txt", guardWorkspaces{confined: true}, "", false},
		{"root itself", ".", guardWorkspaces{confined: true}, "", false},
		{"not confined", "a.txt", guardWorkspaces{}, "", false},
		{"no port", "a.txt", nil, "", false},
	}
	for _, c := range cases {
		got, ok := cliproc.WorkspaceRelative(c.workspaces, root, c.reported)
		if got != c.want || ok != c.ok {
			t.Errorf("%s: got %q %v, want %q %v", c.name, got, ok, c.want, c.ok)
		}
	}
}
