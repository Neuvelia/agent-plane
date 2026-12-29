package store

import (
	"errors"
	"os"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

// Nothing changes before the first event: a torn line stays through KeepValue,
// a refused first event and a Close, and goes with the run_resumed.
func TestDeferredWriterChangesNothingBeforeRunResumed(t *testing.T) {
	for name, refused := range map[string]bool{"closed without an append": false, "first event refused": true} {
		t.Run(name, func(t *testing.T) {
			s, path := interrupted(t)
			appendBytes(t, path, `{"torn`)
			before := readBytes(t, path)
			w := reopen(t, s).DeferredWriter()
			if _, err := w.KeepValue(graph.NewStringValue("x")); err == nil {
				t.Fatal("KeepValue before the first event succeeded")
			}
			if refused {
				err := w.Append(ready(runA, 3))
				if err == nil {
					t.Fatal("a first event that is not run_resumed was accepted")
				}
				assertLockFree(t, s)
				if again := w.Append(resumed(runA, 3)); !errors.Is(again, err) {
					t.Fatalf("the refusal must latch: %v", again)
				}
			}
			if err := w.Close(); err != nil {
				t.Fatal(err)
			}
			if readBytes(t, path) != before {
				t.Fatal("the log changed")
			}
			assertLockFree(t, s)
		})
	}
}

func TestDeferredWriterProceedsOnTheFirstEvent(t *testing.T) {
	s, path := interrupted(t)
	whole := readBytes(t, path)
	appendBytes(t, path, `{"torn`)
	w := reopen(t, s).DeferredWriter()
	for _, err := range []error{w.Append(resumed(runA, 3)), w.Append(ready(runA, 4)), w.Close()} {
		if err != nil {
			t.Fatal(err)
		}
	}
	got := readBytes(t, path)
	if len(got) <= len(whole) || got[:len(whole)] != whole || got[len(whole)] != '{' || got[len(got)-1] != '\n' {
		t.Fatalf("log = %q", got)
	}
	record, err := s.Read(runA)
	if err != nil || record.Summary.Truncated || len(record.Events) != 4 {
		t.Fatalf("%+v %v", record.Summary, err)
	}
}

// An unreadable manifest answer fails the resume before the torn line goes.
func TestProceedFailsBeforeTruncatingWhenTheManifestCannotBeLookedFor(t *testing.T) {
	s, path := interrupted(t)
	appendBytes(t, path, `{"torn`)
	before := readBytes(t, path)
	denied := errors.New("denied")
	s.statManifest = func(string) (os.FileInfo, error) { return nil, denied }
	if w, err := reopen(t, s).Proceed(); !errors.Is(err, denied) {
		t.Fatalf("Proceed = %v, %v", w, err)
	}
	if readBytes(t, path) != before {
		t.Fatal("the log changed")
	}
	assertLockFree(t, s)
}
