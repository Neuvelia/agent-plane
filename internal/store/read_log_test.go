package store

import (
	"io"
	"os"
	"strings"
	"testing"
)

const tornLine = `{"event_schema_version":22,"type":"node_rea`

// interleavedLog runs change right before its read number at.
type interleavedLog struct {
	*os.File
	reads, at int
	change    func()
}

func (l *interleavedLog) ReadAt(p []byte, off int64) (int, error) {
	l.reads++
	if l.reads == l.at {
		l.change()
	}
	return l.File.ReadAt(p, off)
}

// resumeRun removes the torn line and appends run_resumed in its place.
func resumeRun(t *testing.T, s Store) {
	t.Helper()
	r, err := s.Reopen(runA)
	if err != nil {
		t.Fatal(err)
	}
	w, err := r.Proceed()
	if err != nil {
		t.Fatal(err)
	}
	appendAll(t, w, resumed(runA, 3))
	closeWriter(t, w)
}

// scanDuringResume reads the log of an interrupted run with a torn line while a
// resume happens before read number at. done is false when there was no such read.
func scanDuringResume(t *testing.T, torn string, at int) (rec Record, done bool) {
	t.Helper()
	s, path := interrupted(t)
	appendBytes(t, path, torn)
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	log := &interleavedLog{File: f, at: at, change: func() { resumeRun(t, s) }}
	reader, err := readableLog(log, info.Size())
	if err != nil {
		t.Fatal(err)
	}
	rec.Summary.RunID = runA
	if _, err := scanLog(&rec, reader, false); err != nil {
		t.Fatalf("resume before read %d: %v", at, err)
	}
	return rec, log.reads >= at
}

func TestAResumeDuringAReadIsNotCorruption(t *testing.T) {
	for name, torn := range map[string]string{
		"short": tornLine,
		// longer than a chunk, so the end is found in several reads
		"long": tornLine + strings.Repeat("x", 3*logChunk),
	} {
		t.Run(name, func(t *testing.T) {
			at := 1
			for ; ; at++ {
				rec, done := scanDuringResume(t, torn, at)
				if !done {
					break
				}
				if got := len(rec.Events); got != 2 && (got != 3 || rec.Summary.ResumeCount != 1) {
					t.Errorf("resume before read %d: %d events, %d resumes", at, got, rec.Summary.ResumeCount)
				}
			}
			if at < 3 {
				t.Fatalf("only %d reads were interleaved", at-1)
			}
		})
	}
}

func TestARunReopenedAfterTheFirstProbeIsRunning(t *testing.T) {
	s, path := interrupted(t)
	appendBytes(t, path, tornLine)
	files, err := openRunFiles(strings.TrimSuffix(path, eventsFile))
	if err != nil || files.live {
		t.Fatalf("live %v: %v", files.live, err)
	}
	defer files.log.Close()
	appendAll(t, proceed(t, s), resumed(runA, 3))
	if _, err := files.snapshotLog(); err != nil || !files.live {
		t.Fatalf("live %v: %v", files.live, err)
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
