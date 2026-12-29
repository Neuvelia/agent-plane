package gitstate

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	domainrun "github.com/Neuvelia/tarmind/internal/domain/run"
)

func observedChange(err error) bool {
	var changed *domainrun.GitControlChange
	return errors.As(err, &changed)
}

// Every change that the guard observes is typed, whichever part of the check
// reports it.
//
// roadmap: F3.4-AC2
func TestObservedChangeIsTyped(t *testing.T) {
	for name, script := range map[string]string{
		"hook":                    "printf x >.git/hooks/pre-commit\n",
		"nested repository":       "mkdir -p sub/.git\n",
		"redirected":              "mkdir hooks; /usr/bin/git config core.hooksPath \"$PWD/hooks\"\n",
		"config that Git refuses": "printf '[broken' >>.git/config\n",
		"beyond the budget":       "/usr/bin/head -c 70000000 /dev/zero >.git/info/bulk\n",
	} {
		t.Run(name, func(t *testing.T) {
			root := guardRepo(t)
			err := guardAround(t, root, script)
			requireGuardError(t, root, err)
			if !observedChange(err) {
				t.Fatalf("no change in %#v", err)
			}
		})
	}
}

// A guard that cannot look says nothing about a change, unless it saw one anyway.
//
// roadmap: F3.4-AC2
func TestUnresolvedLocationsAreNoChange(t *testing.T) {
	for name, planted := range map[string]bool{"untouched": false, "planted hook": true} {
		t.Run(name, func(t *testing.T) {
			root, broken := guardRepo(t), errors.New("git was stopped")
			calls := 0
			guard, err := NewGuard(context.Background(), root, func(ctx context.Context, root string) (ControlPaths, error) {
				if calls++; calls > 1 {
					return ControlPaths{}, broken
				}
				return GitControlPaths(ctx, root)
			})
			if err != nil {
				t.Fatal(err)
			}
			if planted {
				if err := os.WriteFile(filepath.Join(root, ".git", "hooks", "pre-commit"), []byte("x"), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			err = guard.Verify(context.Background())
			requireGuardError(t, root, err)
			if observedChange(err) != planted || !errors.Is(err, broken) {
				t.Fatalf("error %#v", err)
			}
		})
	}
}
