//go:build darwin

package proctree

import (
	"testing"
	"time"
)

// The start time is documented as microseconds since the epoch. The slack only
// absorbs rounding between the two clocks.
func TestStartTimeIsWallClockMicroseconds(t *testing.T) {
	const slack = time.Second
	before := time.Now().Add(-slack)
	_, r := startHelper(t, "hold")
	pid := readReadyPID(t, r)
	after := time.Now().Add(slack)
	started := time.UnixMicro(int64(mustRead(t, pid).Start))
	if started.Before(before) || started.After(after) {
		t.Fatalf("start time %s is not between %s and %s", started, before, after)
	}
}
