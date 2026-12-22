package store

import (
	"errors"
	"testing"
	"time"
)

var errBusy = errors.New("injected sharing violation")

// refusingFS answers the first `refusals` renames with err, then succeeds.
type refusingFS struct {
	osFS
	refusals int
	err      error
	renames  int
}

func (f *refusingFS) Rename(string, string) error {
	f.renames++
	if f.renames <= f.refusals {
		return f.err
	}
	return nil
}

func TestReplaceSnapshotRetriesOnlyTransientFailuresAndIsBounded(t *testing.T) {
	permanent := errors.New("injected disk failure")
	for name, tc := range map[string]struct {
		refusals    int
		err         error
		wantErr     error
		wantRenames int
		wantWait    time.Duration
	}{
		"succeeds after three refusals":   {refusals: 3, err: errBusy, wantRenames: 4, wantWait: 6 * time.Millisecond},
		"succeeds on the last attempt":    {refusals: replaceAttempts - 1, err: errBusy, wantRenames: replaceAttempts, wantWait: 1225 * time.Millisecond},
		"gives up after the last attempt": {refusals: replaceAttempts, err: errBusy, wantErr: errBusy, wantRenames: replaceAttempts, wantWait: 1225 * time.Millisecond},
		"returns a permanent error":       {refusals: 1, err: permanent, wantErr: permanent, wantRenames: 1},
	} {
		t.Run(name, func(t *testing.T) {
			fs := &refusingFS{refusals: tc.refusals, err: tc.err}
			var waited time.Duration
			err := replaceSnapshot(fs, "temp", "target", replaceRetry{
				transient: func(err error) bool { return errors.Is(err, errBusy) },
				sleep:     func(d time.Duration) { waited += d },
			})
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("error %v, want %v", err, tc.wantErr)
			}
			if fs.renames != tc.wantRenames || waited != tc.wantWait {
				t.Fatalf("%d renames and %v of backoff, want %d and %v", fs.renames, waited, tc.wantRenames, tc.wantWait)
			}
		})
	}
}
