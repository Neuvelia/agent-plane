package store

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/testenv"
)

// A resumed run opens its artifacts again and gets only what is left of the run
// budget: every stored artifact counts, and nothing else does (F3.3 T6).
func TestReopenedRunCountsStoredArtifactBytes(t *testing.T) {
	s, first, run := newArtifacts(t, 0, 0)
	stored := store1(t, first, "0123456789")
	store1(t, first, "abcde")
	dir := artifactDir(s, run)
	// What a killed writer or someone else left does not count.
	for _, name := range []string{artifactTempStart + "0011", "notes.txt"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(strings.Repeat("x", 100)), fileMode); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, strings.Repeat("a", 64)), dirMode); err != nil {
		t.Fatal(err)
	}
	reopened, err := s.OpenArtifacts(run)
	if err != nil {
		t.Fatal(err)
	}
	if reopened.reserved != 15 {
		t.Fatalf("counted %d bytes, want 15", reopened.reserved)
	}
	reopened.maxRun = 18
	if got := store1(t, reopened, "new bytes"); got.Size != 3 || got.Omitted != 6 {
		t.Fatalf("got %+v, want the 3 bytes left of the budget", got)
	}
	if state, err := s.ArtifactStateOf(run, stored.ID, stored.Size); err != nil || state != ArtifactAvailable {
		t.Fatalf("an artifact of the first process: %v %v", state, err)
	}
}

// A directory that cannot be read is not an empty one.
func TestUnreadableArtifactDirectoryIsNotZeroBytes(t *testing.T) {
	testenv.RequireUnixPermissions(t)
	testenv.RequireNonRootUser(t, "the test denies reading a directory with mode 0")
	s, a, run := newArtifacts(t, 0, 0)
	store1(t, a, "kept")
	dir := artifactDir(s, run)
	if err := os.Chmod(dir, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, dirMode) })
	if _, err := s.OpenArtifacts(run); err == nil {
		t.Fatal("an unreadable directory counted as empty")
	}
}
