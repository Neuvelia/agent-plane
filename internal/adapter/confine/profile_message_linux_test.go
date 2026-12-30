package confine

import (
	"os/exec"
	"strings"
	"testing"
)

// A refusal of the probe is said without the helper's exit status. A helper that
// ended for another reason keeps it.
//
// roadmap: F3.9f-AC4
func TestProbeRefusalIsSaidWithoutTheExitStatus(t *testing.T) {
	for script, wantStatus := range map[string]bool{
		"echo 'network: no namespaces' >&4; exit 125": false,
		"echo 'network: no namespaces' >&4; exit 1":   true,
	} {
		start := &Start{}
		if err := start.openPipes(); err != nil {
			t.Fatal(err)
		}
		command := exec.Command("/bin/sh", "-c", script)
		command.ExtraFiles = start.child
		err := runProbe(command, start)
		if err == nil || !strings.Contains(err.Error(), "no namespaces") || strings.Contains(err.Error(), "exit status") != wantStatus {
			t.Errorf("%s: %v", script, err)
		}
		if err := start.Close(); err != nil {
			t.Fatal(err)
		}
	}
}
