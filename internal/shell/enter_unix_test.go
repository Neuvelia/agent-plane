//go:build unix

package shell

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

// A directory the user cannot enter is a start failure as without a policy,
// before any confined start is asked for: inside the step's own namespace the
// helper could enter it.
func TestDirectoryTheUserCannotEnterIsAStartFailure(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can enter every directory")
	}
	program, err := exec.LookPath("true") // /usr/bin on macOS
	if err != nil {
		t.Skip(err)
	}
	closed := t.TempDir()
	if err := os.Chmod(closed, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(closed, 0o700) })
	for policyName, policy := range map[string]LaunchPolicy{"network off": offline(), "paths.write": heldTo("out/")} {
		for directoryName, directory := range map[string]string{"own without permission": closed, "of another user": "/root"} {
			t.Run(policyName+", "+directoryName, func(t *testing.T) {
				if _, err := os.Stat(directory + "/."); !errors.Is(err, fs.ErrPermission) {
					t.Skip("this user can enter the directory, or it does not exist")
				}
				confiner := &fakeConfiner{}
				node := graph.NodeDefinition{Type: "shell", Config: graph.NodeConfig{"command": program, "cwd": directory}}
				_, err := (Executor{Confiner: confiner}).Run(context.Background(), Request{NodeID: "make", Node: node, Launch: policy})
				var failure *ExecutionError
				if !errors.As(err, &failure) || failure.Kind != FailureStart || !errors.Is(err, fs.ErrPermission) {
					t.Fatalf("err = %v, want a start failure", err)
				}
				if confiner.asked.NoNetwork || confiner.asked.Writes {
					t.Errorf("a confined start was asked for: %+v", confiner.asked)
				}
			})
		}
	}
}
