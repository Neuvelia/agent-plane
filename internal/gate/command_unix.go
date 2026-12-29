//go:build darwin || linux

package gate

import (
	"context"
	"os"
	"os/exec"
	"time"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	rt "github.com/Neuvelia/tarmind/internal/runtime"
)

// compareFiles runs the trusted read-only diff over the two preopened files
// and returns its bounded evidence; the exit code is diff's comparison result.
func (e Executor) compareFiles(ctx context.Context, c config, left, right *os.File, o rt.ExecutionObservation) (events.GateEvidence, error) {
	capture := o.NewCheckCapture
	if capture == nil {
		capture = rt.NewCheckCapture
	}
	stdout, stderr := capture(), capture()
	cmd := e.diffCommand(c.Cwd, left, right)
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	exit, err := runDiffTree(ctx, cmd, e.ownership())
	out, no := stdout.Finish()
	errs, ne := stderr.Finish()
	if err != nil {
		return events.GateEvidence{}, err
	}
	return events.GateEvidence{Source: "command", ExitCode: &exit, Stdout: out, Stderr: errs, StdoutOmitted: no, StderrOmitted: ne}, nil
}

// diffCommand builds the only process this Gate starts: fixed operands and
// preopened descriptors, a controlled environment, and no context, because
// proctree owns termination of the whole tree.
func (e Executor) diffCommand(cwd string, left, right *os.File) *exec.Cmd {
	binary := "/usr/bin/diff"
	if e.diffPath != "" {
		binary = e.diffPath
	}
	cmd := exec.Command(binary, "/dev/fd/3", "/dev/fd/4")
	cmd.Dir = cwd
	cmd.Env = []string{"LC_ALL=C"}
	cmd.ExtraFiles = []*os.File{left, right}
	cmd.WaitDelay = time.Second
	return cmd
}
