package proctree

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// releasedWhileRead makes the first read of dir/stat return a line with the
// group -1. Before that read ends, next changes what a second read finds. A
// FIFO orders this: opening it for writing waits for the reader, and the reader
// waits for the writer to close it.
func releasedWhileRead(t *testing.T, dir string, next func(stat string) error) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	stat := filepath.Join(dir, "stat")
	if err := syscall.Mkfifo(stat, 0o600); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- answerReleased(stat, next) }()
	t.Cleanup(func() {
		// Lets the writer go when the test never read the line.
		if reader, err := os.OpenFile(stat, os.O_RDONLY|syscall.O_NONBLOCK, 0); err == nil {
			defer reader.Close()
		}
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
}

func answerReleased(stat string, next func(stat string) error) error {
	writer, err := os.OpenFile(stat, os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	defer writer.Close()
	if err := next(stat); err != nil {
		return err
	}
	_, err = writer.WriteString(fakeStat("true", -1, "7"))
	return err
}

func TestAStrangerReleasedWhileItIsReadDoesNotFailTheListing(t *testing.T) {
	root := t.TempDir()
	writeStats(t, root, map[string]string{"10": fakeStat("sleep", 10, "5")})
	releasedWhileRead(t, filepath.Join(root, "11"), os.Remove)
	members, err := groupStats(root, 10)
	if err != nil || len(members) != 1 || members[0].pid != 10 {
		t.Fatalf("members %+v, err %v; want the live group alone", members, err)
	}
}

// An exec by another than the main thread releases the old main thread, and the
// id then names the new one: the member is alive and must not be missed.
func TestAMemberWhoseMainThreadWasReplacedWhileItIsReadIsListed(t *testing.T) {
	root := t.TempDir()
	releasedWhileRead(t, filepath.Join(root, "11"), func(stat string) error {
		replacement := filepath.Join(root, "replacement")
		if err := os.WriteFile(replacement, []byte(fakeStat("sh", 10, "7")), 0o600); err != nil {
			return err
		}
		return os.Rename(replacement, stat)
	})
	members, err := groupStats(root, 10)
	if err != nil || len(members) != 1 || members[0].pid != 11 {
		t.Fatalf("members %+v, err %v; want process 11", members, err)
	}
}

func TestALineThatNeverGetsAGroupFailsTheListing(t *testing.T) {
	for name, line := range map[string]string{
		"always released": fakeStat("odd", -1, "7"),
		"cut off":         "11 (odd) S 1",
		"no number":       "11 (odd) S 1 x 1",
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			writeStats(t, root, map[string]string{"10": fakeStat("sleep", 10, "5"), "11": line})
			members, err := groupStats(root, 10)
			if err == nil {
				t.Fatal("an unreadable process group went unreported")
			}
			if len(members) != 1 || members[0].pid != 10 {
				t.Fatalf("members %+v; want the readable one kept", members)
			}
		})
	}
}
