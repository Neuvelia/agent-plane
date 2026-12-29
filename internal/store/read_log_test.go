package store

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
)

const tornLine = `{"event_schema_version":22,"type":"node_rea`

// interleavedLog runs each change right before the access with its number.
type interleavedLog struct {
	*os.File
	accesses int
	changes  map[int]func()
}

func (l *interleavedLog) step() {
	l.accesses++
	if change := l.changes[l.accesses]; change != nil {
		change()
	}
}

func (l *interleavedLog) ReadAt(p []byte, off int64) (int, error) {
	l.step()
	return l.File.ReadAt(p, off)
}

func (l *interleavedLog) Stat() (os.FileInfo, error) {
	l.step()
	return l.File.Stat()
}

// resumeRun removes the torn line and finishes the run. The new lines reach
// past the torn one, so a reader that kept its place would land inside them.
func resumeRun(t *testing.T, s Store, torn int) {
	t.Helper()
	w := proceed(t, s)
	first := resumed(runA, 3)
	payload := first.Payload.(events.RunResumedPayload)
	payload.Kept = []string{strings.Repeat("k", torn+logChunk)}
	first.Payload = payload
	appendAll(t, w, first, finished(runA, 4, "succeeded", reopenAt))
	closeWriter(t, w)
}

// readDuringResume reads an interrupted run with a torn line while it is resumed
// and finished before access number at. done is false when there was no such access.
func readDuringResume(t *testing.T, torn string, at int) (rec Record, done bool) {
	t.Helper()
	s, path := interrupted(t)
	appendBytes(t, path, torn)
	files, err := openRunFiles(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	defer files.log.Close()
	log := &interleavedLog{File: files.log.(*os.File), changes: map[int]func(){at: func() { resumeRun(t, s, len(torn)) }}}
	files.log = log
	if rec, err = files.record(runA); err != nil {
		t.Fatalf("resume before access %d: %v", at, err)
	}
	return rec, log.accesses >= at
}

// A read sees the run either before the resume or after its end.
func TestAResumeDuringAReadIsSeenWholeOrNotAtAll(t *testing.T) {
	for name, torn := range map[string]string{
		"short": tornLine,
		// longer than a chunk, so the end is found in several reads
		"long": tornLine + strings.Repeat("x", 3*logChunk),
	} {
		t.Run(name, func(t *testing.T) {
			seen := map[string]int{}
			for at := 1; ; at++ {
				rec, done := readDuringResume(t, torn, at)
				if !done {
					break
				}
				got := rec.Summary
				seen[got.Status]++
				before := got.Status == StatusInterrupted && got.EventCount == 2 && got.InterruptedAtSequence == 2 && got.Truncated
				after := got.Status == "succeeded" && got.EventCount == 4 && got.ResumeCount == 1 && !got.Truncated
				if !before && !after {
					t.Errorf("resume before access %d: %+v", at, got)
				}
			}
			if seen[StatusInterrupted] == 0 || seen["succeeded"] == 0 {
				t.Errorf("statuses seen: %v", seen)
			}
		})
	}
}

// The resume appends before the size is taken and is over before the lock is
// probed again, so neither probe sees it.
func TestARunThatFinishesDuringAReadIsNotInterrupted(t *testing.T) {
	s, path := interrupted(t)
	files, err := openRunFiles(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	defer files.log.Close()
	var w *Writer
	files.log = &interleavedLog{File: files.log.(*os.File), changes: map[int]func(){
		1: func() { w = proceed(t, s); appendAll(t, w, resumed(runA, 3)) },
		2: func() { appendAll(t, w, finished(runA, 4, "succeeded", reopenAt)); closeWriter(t, w) },
	}}
	if rec, err := files.record(runA); err != nil || rec.Summary.Status != "succeeded" || rec.Summary.EventCount != 4 {
		t.Fatalf("%+v: %v", rec.Summary, err)
	}
}

func TestARunReopenedAfterTheFirstProbeIsRunning(t *testing.T) {
	s, path := interrupted(t)
	appendBytes(t, path, tornLine)
	files, err := openRunFiles(filepath.Dir(path))
	if err != nil || files.live {
		t.Fatalf("live %v: %v", files.live, err)
	}
	defer files.log.Close()
	appendAll(t, proceed(t, s), resumed(runA, 3))
	if rec, err := files.record(runA); err != nil || rec.Summary.Status != StatusRunning || rec.Summary.EventCount != 3 {
		t.Fatalf("%+v: %v", rec.Summary, err)
	}
}

func TestReadableLogKeepsEveryByte(t *testing.T) {
	line := strings.Repeat("a", logChunk-1) + "\n"
	for _, text := range []string{"", "x", "\n", "a\nb", line, line + "b", "b" + line, line + line, strings.Repeat("c", 2*logChunk+1)} {
		reader, err := readableLog(strings.NewReader(text), int64(len(text)))
		if err != nil {
			t.Fatal(err)
		}
		if got, err := io.ReadAll(reader); err != nil || string(got) != text {
			t.Errorf("%d bytes read as %d (%v)", len(text), len(got), err)
		}
	}
}
