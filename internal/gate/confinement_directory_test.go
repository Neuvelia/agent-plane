//go:build unix

package gate

import (
	"errors"
	"os"
	"testing"
)

// A directory the runner's user cannot enter is a start failure of the command,
// not something for the confinement helper, which could enter it.
//
// roadmap: F3.9f-AC8
func TestCheckInADirectoryTheUserCannotEnterDoesNotStart(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root enters every directory")
	}
	n := testCommandNode(t, "pass")
	cwd := n.Config["cwd"].(string)
	if err := os.Chmod(cwd, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(cwd, 0o700) })
	confiner := &fakeConfiner{confined: true}
	_, err := runTestCommand(t, Executor{Confiner: confiner, Launcher: allowingLauncher{}}, n, enforced(writeRules(cwd, "./")))
	var broken interface{ CheckStartFailure() bool }
	if !errors.As(err, &broken) || len(confiner.asked) != 0 {
		t.Fatalf("err = %v, asked %d times", err, len(confiner.asked))
	}
}
