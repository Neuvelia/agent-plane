package confine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"time"
)

// probeTimeout bounds the probe's child, also on a loaded machine.
const probeTimeout = 10 * time.Second

// NetworkAvailable reports whether this machine lets the runner start a command
// without a network. It does what a launch does, up to the command: it starts
// the helper in new namespaces, which proves that it has no network and no
// capability, and ends. A kernel version or a setting does not tell that,
// because a distribution can restrict the namespaces in more than one way. The
// binary's main must call RunHelper.
func NetworkAvailable(ctx context.Context) error {
	return probeNetwork(ctx, probeTimeout, selfExecutable, helperName, helperProtocol)
}

// probeNetwork starts argv of executable as the probe's helper and ends it
// after bound at the latest.
func probeNetwork(ctx context.Context, bound time.Duration, executable string, argv ...string) (err error) {
	ctx, cancel := context.WithTimeout(ctx, bound)
	defer cancel()
	request, err := json.Marshal(launch{Offline: true, Probe: true})
	if err != nil {
		return err
	}
	start := &Start{request: request}
	defer func() { err = errors.Join(err, start.Close()) }()
	if err := start.openPipes(); err != nil {
		return err
	}
	command := exec.CommandContext(ctx, executable)
	command.Args, command.Env = argv, []string{}
	command.ExtraFiles, command.SysProcAttr = start.child, inOwnNamespaces(nil)
	command.WaitDelay = time.Second
	if err := command.Start(); err != nil {
		return fmt.Errorf("start a process in its own namespaces: %w", err)
	}
	_, answer := start.Await()
	return errors.Join(answer, command.Wait())
}
