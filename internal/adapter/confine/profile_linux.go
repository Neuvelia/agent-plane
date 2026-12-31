package confine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

// ProfileAvailable reports whether a command in directory can be held to the
// whole profile of a confined check: no network, writes in granted directories
// only and the credential list of home unreadable. It does what a launch does,
// with the system's shell doing nothing as the command, since a system can
// accept the limits and still refuse the exec. It writes nothing below directory. directory is resolved
// and holds no symbolic link; an empty one stands for no particular directory.
// The binary's main must call RunHelper.
func ProfileAvailable(ctx context.Context, home, directory string) (err error) {
	if directory == "" {
		private, err := makeBase()
		if err != nil {
			return err
		}
		defer func() { err = errors.Join(err, os.Remove(private)) }()
		if directory, err = filepath.EvalSymlinks(private); err != nil {
			return errNoScratch
		}
	}
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	command := exec.CommandContext(ctx, probeShell, "-c", ":")
	command.Dir, command.Env, command.WaitDelay = directory, []string{}, time.Second
	limits := Limits{Writes: &WriteLimit{Root: directory, Directories: []string{"."}}, Credentials: &CredentialLimit{Home: home}, Offline: true}
	if err := Available(); err != nil {
		return err
	}
	start := &Start{probe: true}
	defer func() { err = errors.Join(err, start.Close()) }()
	if err := start.prepare(ctx, command, limits); err != nil {
		return err
	}
	return runProbe(command, start)
}

// probeShell is the command of the profile probe.
const probeShell = "/bin/sh"

// runProbe starts a prepared probe and returns the helper's answer.
func runProbe(command *exec.Cmd, start *Start) error {
	if err := command.Start(); err != nil {
		return fmt.Errorf("start the confinement helper: %w", err)
	}
	confined, answer := start.Await()
	ended := command.Wait()
	if confined && answer != nil {
		answer = fmt.Errorf("a confined command cannot be started: %w", answer)
	}
	var exit *exec.ExitError
	if answer != nil && errors.As(ended, &exit) && exit.ExitCode() == helperFailed {
		return answer // the refusal says what failed; the status adds nothing
	}
	return errors.Join(answer, ended)
}
