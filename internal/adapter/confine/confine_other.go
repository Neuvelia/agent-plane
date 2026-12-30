//go:build !linux

package confine

import (
	"context"
	"errors"
	"os/exec"
)

var errUnsupported = errors.New("only Linux can limit what a command writes or reaches")

// Available reports that this platform has no such mechanism.
func Available() error { return errUnsupported }

// RunHelper does nothing: this platform has no helper.
func RunHelper() {}

// Start is never made on this platform.
type Start struct{}

// Confine always fails, so the command is never started unconfined.
func Confine(*exec.Cmd, Limits) (*Start, error) { return nil, errUnsupported }

// ConfineContext always fails, as Confine does.
func ConfineContext(context.Context, *exec.Cmd, Limits) (*Start, error) { return nil, errUnsupported }

// ProfileAvailable reports that this platform cannot hold a check.
func ProfileAvailable(context.Context, string, string) error { return errUnsupported }

// NetworkAvailable reports that this platform cannot take the network away.
func NetworkAvailable(context.Context) error { return errUnsupported }

// LocalhostAvailable reports that this platform gives no command a localhost of
// its own.
func LocalhostAvailable(context.Context) error { return errUnsupported }

// Localhost reports that no command got one.
func (*Start) Localhost() bool { return false }

// Await reports that nothing was confined.
func (*Start) Await() (confined bool, err error) { return false, errUnsupported }

// Close has nothing to release.
func (*Start) Close() error { return nil }
