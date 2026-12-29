//go:build !linux

package confine

import (
	"errors"
	"os/exec"
)

var errUnsupported = errors.New("only Linux can limit where a command writes")

// Available reports that this platform has no such mechanism.
func Available() error { return errUnsupported }

// RunHelper does nothing: this platform has no helper.
func RunHelper() {}

// Start is never made on this platform.
type Start struct{}

// Confine always fails, so the command is never started unconfined.
func Confine(*exec.Cmd, string, []string) (*Start, error) { return nil, errUnsupported }

// Await reports that nothing was confined.
func (*Start) Await() (confined bool, err error) { return false, errUnsupported }

// Close has nothing to release.
func (*Start) Close() error { return nil }
