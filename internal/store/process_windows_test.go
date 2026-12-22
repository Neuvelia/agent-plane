//go:build windows

package store

import (
	"bytes"
	"errors"
	"os"
	"testing"
	"time"
)

func TestWindowsRunHasNoProcessRecord(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	var stderr bytes.Buffer
	w := s.NewRecordingWriter(nil, &stderr)
	if err := w.Append(started(runA, time.Now().UTC())); err != nil {
		t.Fatal(err)
	}
	recorder := w.Processes().Recorder(ProcessShell, "a")
	if entry := recorder.Starting(); entry != nil {
		t.Fatalf("%#v", entry)
	}
	recorder.Track(func() bool { t.Error("asked"); return true })()
	if _, err := s.ReadProcesses(runA); !errors.Is(err, os.ErrNotExist) || stderr.Len() != 0 {
		t.Fatalf("err %v, stderr %q", err, stderr.String())
	}
	closeWriter(t, w)
}
