package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"testing"
)

// Tests for the T1 artifact writer and reader (F3.5 acceptance criteria 10, 13
// and 14 of the spec's own numbering; the roadmap criteria F3.5-AC1/AC2 stay
// open until T6, so nothing here carries a roadmap tag).

func newArtifacts(t *testing.T, maxArtifact, maxRun int64) (Store, *Artifacts, string) {
	t.Helper()
	s := Store{Dir: t.TempDir()}
	run := seededRunID(1)
	if err := os.Mkdir(filepath.Join(s.Dir, run), dirMode); err != nil {
		t.Fatal(err)
	}
	a, err := s.OpenArtifacts(run)
	if err != nil {
		t.Fatal(err)
	}
	if maxArtifact > 0 {
		a.maxArtifact = maxArtifact
	}
	if maxRun > 0 {
		a.maxRun = maxRun
	}
	return s, a, run
}

func store1(t *testing.T, a *Artifacts, data string) ArtifactResult {
	t.Helper()
	st := a.Begin()
	if _, err := st.Write([]byte(data)); err != nil {
		t.Fatal(err)
	}
	res, err := st.Finish()
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func artifactDir(s Store, run string) string { return filepath.Join(s.Dir, run, artifactsDir) }

func dirNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	return names
}

func TestArtifactIsContentAddressedAndLeavesNoTemp(t *testing.T) {
	s, a, run := newArtifacts(t, 0, 0)
	res := store1(t, a, "hello log\n")
	sum := sha256.Sum256([]byte("hello log\n"))
	want := hex.EncodeToString(sum[:])
	if !res.Stored || res.SHA256 != want || res.ID != "sha256-"+want || res.Size != 10 || res.Truncated || res.Omitted != 0 {
		t.Fatalf("result %+v", res)
	}
	if got := dirNames(t, artifactDir(s, run)); len(got) != 1 || got[0] != want {
		t.Fatalf("directory holds %v, want only %s (no temp file)", got, want)
	}
	data, err := os.ReadFile(filepath.Join(artifactDir(s, run), want))
	if err != nil || string(data) != "hello log\n" {
		t.Fatalf("content %q %v", data, err)
	}
	if runtime.GOOS != "windows" { // modes are advisory on Windows (ADR-0027)
		for path, mode := range map[string]os.FileMode{artifactDir(s, run): 0o700, filepath.Join(artifactDir(s, run), want): 0o600} {
			if info, err := os.Stat(path); err != nil || info.Mode().Perm() != mode {
				t.Fatalf("%s mode %v %v, want %v", path, info.Mode().Perm(), err, mode)
			}
		}
	}
}

func TestIdenticalStreamsOfOneRunShareOneFileAndOneReservation(t *testing.T) {
	s, a, run := newArtifacts(t, 0, 120)
	first := store1(t, a, strings.Repeat("a", 60))
	second := store1(t, a, strings.Repeat("a", 60)) // reserves 60 more, released at the duplicate
	if first.ID != second.ID || !second.Stored || second.Truncated {
		t.Fatalf("duplicate not shared: %+v %+v", first, second)
	}
	if got := dirNames(t, artifactDir(s, run)); len(got) != 1 {
		t.Fatalf("want one file, got %v", got)
	}
	if a.reserved != 60 {
		t.Fatalf("reserved %d, want 60", a.reserved)
	}
	if other := store1(t, a, strings.Repeat("b", 60)); other.Truncated || other.Size != 60 {
		t.Fatalf("the released room must be usable: %+v", other)
	}
}

func TestEmptyStreamCreatesNoArtifactAndNoDirectory(t *testing.T) {
	s, a, run := newArtifacts(t, 0, 0)
	res, err := a.Begin().Finish()
	if err != nil || res.Stored || res.Truncated || res.Omitted != 0 {
		t.Fatalf("%+v %v", res, err)
	}
	if exists(t, artifactDir(s, run)) {
		t.Fatal("an empty stream must not create the artifacts directory")
	}
}

func TestStreamOverThePerArtifactCapKeepsExactlyTheCap(t *testing.T) {
	s, a, run := newArtifacts(t, 10, 0)
	st := a.Begin()
	for _, chunk := range []string{"0123456", "789abcdef", "ghi"} {
		if n, err := st.Write([]byte(chunk)); err != nil || n != len(chunk) {
			t.Fatalf("write must report the full chunk: %d %v", n, err)
		}
	}
	res, err := st.Finish()
	if err != nil || !res.Stored || res.Size != 10 || !res.Truncated || res.Omitted != 9 {
		t.Fatalf("%+v %v", res, err)
	}
	data, _ := os.ReadFile(filepath.Join(artifactDir(s, run), res.SHA256))
	if string(data) != "0123456789" {
		t.Fatalf("stored %q", data)
	}
}

func TestRunCapRefusesLaterArtifactsWithoutAnyFile(t *testing.T) {
	s, a, run := newArtifacts(t, 0, 10)
	first := store1(t, a, "0123456")
	over := a.Begin()
	if _, err := over.Write([]byte("abcdefgh")); err != nil { // room for 3 of 8
		t.Fatal(err)
	}
	partial, err := over.Finish()
	if err != nil || !partial.Stored || partial.Size != 3 || !partial.Truncated || partial.Omitted != 5 {
		t.Fatalf("partial %+v %v", partial, err)
	}
	none := a.Begin()
	if _, err := none.Write([]byte("zzz")); err != nil {
		t.Fatal(err)
	}
	res, err := none.Finish()
	if err != nil || res.Stored || res.ID != "" || !res.Truncated || res.Omitted != 3 {
		t.Fatalf("no-room %+v %v", res, err)
	}
	if got := dirNames(t, artifactDir(s, run)); len(got) != 2 {
		t.Fatalf("want 2 files (%s and the partial), got %v", first.SHA256, got)
	}
}

func TestAbortedStreamLeavesNothingAndReturnsItsReservation(t *testing.T) {
	s, a, run := newArtifacts(t, 0, 10)
	st := a.Begin()
	if _, err := st.Write([]byte("0123456789")); err != nil {
		t.Fatal(err)
	}
	st.Abort()
	if got := dirNames(t, artifactDir(s, run)); len(got) != 0 {
		t.Fatalf("temp file left: %v", got)
	}
	if res := store1(t, a, "0123456789"); !res.Stored || res.Truncated {
		t.Fatalf("reservation not returned: %+v", res)
	}
}

func TestWriteFailureDiscardsTheTempFileAndIsReported(t *testing.T) {
	s, a, run := newArtifacts(t, 0, 0)
	st := a.Begin()
	if _, err := st.Write([]byte("abc")); err != nil {
		t.Fatal(err)
	}
	st.file.Close() // the buffered flush at Finish now fails
	res, err := st.Finish()
	if err == nil || res.Stored || !res.Truncated || res.Omitted != 3 {
		t.Fatalf("%+v %v", res, err)
	}
	if got := dirNames(t, artifactDir(s, run)); len(got) != 0 {
		t.Fatalf("temp file left: %v", got)
	}
	if a.reserved != 0 {
		t.Fatalf("reserved %d after failure", a.reserved)
	}
}

func TestFailedDirectorySyncAfterRenameRemovesTheFileAndReportsIt(t *testing.T) {
	s, a, run := newArtifacts(t, 0, 0)
	syncErr := errors.New("injected directory sync failure")
	a.syncDir = func(path string) error {
		if path == artifactDir(s, run) {
			return syncErr
		}
		return nil
	}
	st := a.Begin()
	if _, err := st.Write([]byte("abc")); err != nil {
		t.Fatal(err)
	}
	res, err := st.Finish()
	if !errors.Is(err, syncErr) || res.Stored || !res.Truncated || res.Omitted != 3 {
		t.Fatalf("%+v %v", res, err)
	}
	if got := dirNames(t, artifactDir(s, run)); len(got) != 0 {
		t.Fatalf("a file whose rename was not made durable is left: %v", got)
	}
	if a.reserved != 0 {
		t.Fatalf("reserved %d after failure", a.reserved)
	}
}

func TestFailedRunDirectorySyncFailsTheFirstWrite(t *testing.T) {
	s, a, run := newArtifacts(t, 0, 0)
	syncErr := errors.New("injected directory sync failure")
	a.syncDir = func(path string) error {
		if path == filepath.Join(s.Dir, run) {
			return syncErr
		}
		return nil
	}
	st := a.Begin()
	if _, err := st.Write([]byte("abc")); !errors.Is(err, syncErr) {
		t.Fatalf("write error %v, want the sync failure", err)
	}
	if _, err := st.Finish(); !errors.Is(err, syncErr) || a.reserved != 0 {
		t.Fatalf("finish %v, reserved %d", err, a.reserved)
	}
}

func TestOrphanTempFilesAreNeverListed(t *testing.T) {
	s, a, run := newArtifacts(t, 0, 0)
	res := store1(t, a, "kept")
	dir := artifactDir(s, run)
	for _, name := range []string{".tmp-deadbeef", strings.Repeat("f", 64), "notes.txt"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("orphan"), fileMode); err != nil {
			t.Fatal(err)
		}
	}
	ids, err := s.ListArtifactFiles(run)
	// the 64-hex "ffff..." file is a well-formed content address, so it is listed
	// (a finalized file without an event is announced by no event, which is the caller's filter).
	want := []string{res.ID, "sha256-" + strings.Repeat("f", 64)}
	sort.Strings(want)
	sort.Strings(ids)
	if err != nil || strings.Join(ids, ",") != strings.Join(want, ",") {
		t.Fatalf("listed %v %v, want %v", ids, err, want)
	}
	if ids, err := s.ListArtifactFiles(seededRunID(9)); err != nil || ids != nil {
		t.Fatalf("a run without artifacts lists %v %v", ids, err)
	}
}

func TestConcurrentStreamsOfOneRunAreSafe(t *testing.T) {
	s, a, run := newArtifacts(t, 0, 0)
	const workers = 16
	start := make(chan struct{})
	var wg sync.WaitGroup
	results := make([]ArtifactResult, workers)
	for i := range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			st := a.Begin()
			// half the workers write identical bytes, half distinct ones
			body := strings.Repeat("x", 4096)
			if i%2 == 1 {
				body = strings.Repeat(string(rune('a'+i)), 4096)
			}
			for off := 0; off < len(body); off += 512 {
				if _, err := st.Write([]byte(body[off : off+512])); err != nil {
					t.Error(err)
				}
			}
			res, err := st.Finish()
			if err != nil {
				t.Error(err)
			}
			results[i] = res
		}()
	}
	close(start)
	wg.Wait()
	distinct := map[string]bool{}
	for _, r := range results {
		distinct[r.ID] = true
	}
	if got := dirNames(t, artifactDir(s, run)); len(got) != len(distinct) {
		t.Fatalf("%d files for %d distinct streams: %v", len(got), len(distinct), got)
	}
	if want := int64(len(distinct)) * 4096; a.reserved != want {
		t.Fatalf("reserved %d, want %d", a.reserved, want)
	}
}

func TestCreateTempRefusesASymlinkedArtifactsDirectory(t *testing.T) {
	s, a, run := newArtifacts(t, 0, 0)
	elsewhere := t.TempDir()
	if err := os.Symlink(elsewhere, artifactDir(s, run)); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	st := a.Begin()
	if _, err := st.Write([]byte("x")); err == nil {
		t.Fatal("write through a symlinked artifacts directory must fail")
	}
	if got := dirNames(t, elsewhere); len(got) != 0 {
		t.Fatalf("wrote through the symlink: %v", got)
	}
}

func TestOpenArtifactReportsAvailableMissingAndCorrupt(t *testing.T) {
	s, a, run := newArtifacts(t, 0, 0)
	res := store1(t, a, "the whole log")
	f, state, err := s.OpenArtifact(run, res.ID, res.Size)
	if err != nil || state != ArtifactAvailable || f == nil {
		t.Fatalf("%v %v", state, err)
	}
	if data, _ := io.ReadAll(f); string(data) != "the whole log" {
		t.Fatalf("handle not at start: %q", data)
	}
	f.Close()
	if st, err := s.ArtifactStateOf(run, res.ID, res.Size); err != nil || st != ArtifactAvailable {
		t.Fatalf("listing state %v %v", st, err)
	}
	path := filepath.Join(artifactDir(s, run), res.SHA256)

	// one changed byte: same size, hash differs -> corrupt, no handle
	if err := os.WriteFile(path, []byte("the whole lag"), fileMode); err != nil {
		t.Fatal(err)
	}
	if f, state, err := s.OpenArtifact(run, res.ID, res.Size); err != nil || state != ArtifactCorrupt || f != nil {
		t.Fatalf("changed byte: %v %v %v", f, state, err)
	}
	if st, _ := s.ArtifactStateOf(run, res.ID, res.Size); st != ArtifactAvailable {
		t.Fatalf("a changed byte is only caught by the hash, listing says %v", st)
	}

	// appended byte: size differs -> corrupt in the listing too
	if err := os.WriteFile(path, []byte("the whole log!"), fileMode); err != nil {
		t.Fatal(err)
	}
	if st, _ := s.ArtifactStateOf(run, res.ID, res.Size); st != ArtifactCorrupt {
		t.Fatalf("appended byte: listing says %v", st)
	}
	if _, state, _ := s.OpenArtifact(run, res.ID, res.Size); state != ArtifactCorrupt {
		t.Fatalf("appended byte: open says %v", state)
	}

	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if f, state, err := s.OpenArtifact(run, res.ID, res.Size); err != nil || state != ArtifactMissing || f != nil {
		t.Fatalf("deleted: %v %v %v", f, state, err)
	}
	if st, err := s.ArtifactStateOf(run, res.ID, res.Size); err != nil || st != ArtifactMissing {
		t.Fatalf("deleted listing: %v %v", st, err)
	}
	if err := os.RemoveAll(artifactDir(s, run)); err != nil {
		t.Fatal(err)
	}
	if _, state, err := s.OpenArtifact(run, res.ID, res.Size); err != nil || state != ArtifactMissing {
		t.Fatalf("no directory: %v %v", state, err)
	}
}

func TestOpenArtifactRefusesSymlinksAndBadIDs(t *testing.T) {
	s, a, run := newArtifacts(t, 0, 0)
	res := store1(t, a, "secret elsewhere")
	path := filepath.Join(artifactDir(s, run), res.SHA256)
	target := filepath.Join(t.TempDir(), "copy")
	if err := os.Rename(path, target); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if f, _, err := s.OpenArtifact(run, res.ID, res.Size); !errors.Is(err, ErrArtifactUnsafe) || f != nil {
		t.Fatalf("symlinked file: %v %v", f, err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(artifactDir(s, run)); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Dir(target), artifactDir(s, run)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.OpenArtifact(run, res.ID, res.Size); !errors.Is(err, ErrArtifactUnsafe) {
		t.Fatalf("symlinked directory: %v", err)
	}
	for _, id := range []string{"", "../x", "sha256-ABC", res.SHA256, "sha256-" + strings.Repeat("g", 64)} {
		if _, _, err := s.OpenArtifact(run, id, 1); err == nil {
			t.Fatalf("id %q accepted", id)
		}
	}
	if _, _, err := s.OpenArtifact("../x", res.ID, 1); err == nil {
		t.Fatal("bad run id accepted")
	}
}

func TestOpenArtifactChecksTheHashBeforeReturningAnyHandle(t *testing.T) {
	s, a, run := newArtifacts(t, 0, 0)
	res := store1(t, a, "abc")
	// an artifact file whose name is a valid address of other bytes
	fake := ArtifactID(strings.Repeat("0", 64))
	if err := os.WriteFile(filepath.Join(artifactDir(s, run), strings.Repeat("0", 64)), []byte("abc"), fileMode); err != nil {
		t.Fatal(err)
	}
	if f, state, err := s.OpenArtifact(run, fake, res.Size); err != nil || state != ArtifactCorrupt || f != nil {
		t.Fatalf("%v %v %v", f, state, err)
	}
}

func TestPruneRemovesArtifactsWithTheirRunAndCountsTheirBytes(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	old := finishedAgo(t, s, 1, 30)
	recent := finishedAgo(t, s, 2, 1)
	before, err := directoryBytes(filepath.Join(s.Dir, old))
	if err != nil {
		t.Fatal(err)
	}
	for _, run := range []string{old, recent} {
		a, err := s.OpenArtifacts(run)
		if err != nil {
			t.Fatal(err)
		}
		store1(t, a, strings.Repeat(run[:1], 5000))
	}
	after, err := directoryBytes(filepath.Join(s.Dir, old))
	if err != nil || after-before != 5000 {
		t.Fatalf("directoryBytes must count the artifact exactly: %d -> %d %v", before, after, err)
	}
	oldDir := filepath.Join(s.Dir, old)
	recentBytes, err := directoryBytes(filepath.Join(s.Dir, recent))
	if err != nil {
		t.Fatal(err)
	}
	// budget fits one run with its artifact but not two: the oldest goes
	setRetention(t, s, Retention{MaxTotalBytes: recentBytes + 100})
	plan, err := s.PlanPrune(context.Background(), pruneNow)
	if err != nil || len(plan.Remove) != 1 || plan.Remove[0] != old {
		t.Fatalf("plan %v %v: artifact bytes must count toward max_total_bytes", plan, err)
	}
	res, err := s.Prune(context.Background(), plan)
	if err != nil || len(res.Removed) != 1 {
		t.Fatalf("%+v %v", res, err)
	}
	if exists(t, oldDir) || !exists(t, filepath.Join(s.Dir, recent, artifactsDir)) {
		t.Fatal("prune must remove the old run with its artifacts and keep the recent one")
	}
}

func TestPruneNeverRemovesTheArtifactsOfAnUnfinishedRun(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	run := seededRunID(1)
	write(t, s, run, started(run, daysAgo(900))) // interrupted: no terminal event
	a, err := s.OpenArtifacts(run)
	if err != nil {
		t.Fatal(err)
	}
	res := store1(t, a, "partial log")
	setRetention(t, s, Retention{MaxAgeDays: 1, MaxTotalBytes: 1})
	plan, _ := s.PlanPrune(context.Background(), pruneNow)
	if len(plan.Remove) != 0 {
		t.Fatalf("planned %v", plan.Remove)
	}
	if !exists(t, filepath.Join(artifactDir(s, run), res.SHA256)) {
		t.Fatal("artifact of an unfinished run disappeared")
	}
}

func TestAbortAfterFinishKeepsTheReservation(t *testing.T) {
	_, a, _ := newArtifacts(t, 0, 120)
	st := a.Begin()
	if _, err := st.Write([]byte(strings.Repeat("a", 60))); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Finish(); err != nil {
		t.Fatal(err)
	}
	st.Abort()
	st.Abort()
	if a.reserved != 60 {
		t.Fatalf("reserved %d after Abort following Finish, want 60", a.reserved)
	}
	dup := a.Begin() // the duplicate path released its own reservation already
	if _, err := dup.Write([]byte(strings.Repeat("a", 60))); err != nil {
		t.Fatal(err)
	}
	if _, err := dup.Finish(); err != nil {
		t.Fatal(err)
	}
	dup.Abort()
	if a.reserved != 60 {
		t.Fatalf("reserved %d after a duplicate, want 60", a.reserved)
	}
}

func TestClosedStreamRejectsWriteAndFinish(t *testing.T) {
	s, a, run := newArtifacts(t, 0, 0)
	st := a.Begin()
	if _, err := st.Write([]byte("abc")); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Finish(); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Write([]byte("more")); !errors.Is(err, errStreamClosed) {
		t.Fatalf("write after Finish: %v", err)
	}
	if _, err := st.Finish(); !errors.Is(err, errStreamClosed) {
		t.Fatalf("second Finish: %v", err)
	}
	if got := dirNames(t, artifactDir(s, run)); len(got) != 1 {
		t.Fatalf("a closed stream left files: %v", got)
	}
}

func TestOpenArtifactDetectsAFileSwappedBetweenLstatAndOpen(t *testing.T) {
	s, a, run := newArtifacts(t, 0, 0)
	res := store1(t, a, "original bytes")
	path := filepath.Join(artifactDir(s, run), res.SHA256)
	s.afterLstat = func() {
		swap := path + ".swap"
		if err := os.WriteFile(swap, []byte("original bytes"), fileMode); err != nil {
			t.Error(err)
			return
		}
		_ = os.Remove(path)
		if err := os.Rename(swap, path); err != nil {
			t.Error(err)
		}
	}
	if f, _, err := s.OpenArtifact(run, res.ID, res.Size); !errors.Is(err, ErrArtifactUnsafe) || f != nil {
		t.Fatalf("swapped file: %v %v", f, err)
	}
}

func TestConcurrentStreamsNeverExceedTheRunCap(t *testing.T) {
	s, a, run := newArtifacts(t, 0, 20000)
	const workers = 16
	start := make(chan struct{})
	var wg sync.WaitGroup
	results := make([]ArtifactResult, workers)
	for i := range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			st := a.Begin()
			body := strings.Repeat(string(rune('a'+i)), 4096)
			for off := 0; off < len(body); off += 512 {
				if _, err := st.Write([]byte(body[off : off+512])); err != nil {
					t.Error(err)
				}
			}
			res, err := st.Finish()
			if err != nil {
				t.Error(err)
			}
			results[i] = res
		}()
	}
	close(start)
	wg.Wait()
	var sum int64
	unique := map[string]bool{}
	for _, r := range results {
		if r.Stored && !unique[r.ID] {
			unique[r.ID] = true
			sum += r.Size
		}
	}
	var onDisk int64
	for _, name := range dirNames(t, artifactDir(s, run)) {
		if strings.HasPrefix(name, artifactTempStart) {
			t.Fatalf("temp file left: %s", name)
		}
		info, err := os.Stat(filepath.Join(artifactDir(s, run), name))
		if err != nil {
			t.Fatal(err)
		}
		onDisk += info.Size()
	}
	if sum > 20000 || sum != onDisk || sum != a.reserved {
		t.Fatalf("stored %d, on disk %d, reserved %d, cap 20000", sum, onDisk, a.reserved)
	}
}
