package worktree

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/domain/scope"
)

// What an integration would deliver, and the refusal of a unit that leaves its
// rules (F3.9a T7).

func TestDeliveredListsTheChangesWithoutTouchingTheIndexOrTheObjects(t *testing.T) {
	f := newFixture(t)
	h, err := f.mgr.Create(context.Background(), f.pre, runID, nodeA)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(h.Path(), "a.txt"), "A\n") // same size as the base
	writeFile(t, filepath.Join(h.Path(), "new", "n.txt"), "new\n")
	if err := os.Rename(filepath.Join(h.Path(), "b.txt"), filepath.Join(h.Path(), "c.txt")); err != nil {
		t.Fatal(err)
	}
	// Rewritten with the same content, at another time: not a change.
	writeFile(t, filepath.Join(h.Path(), "shared.txt"), "one\ntwo\nthree\n")
	earlier := time.Now().Add(-time.Hour)
	if err := os.Chtimes(filepath.Join(h.Path(), "shared.txt"), earlier, earlier); err != nil {
		t.Fatal(err)
	}
	index := filepath.Join(h.metadata, "index")
	before, info := readFile(t, index), stat(t, index)
	objects := gitIn(t, f.src, "count-objects")

	got, err := f.mgr.Delivered(context.Background(), h)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"a.txt", "b.txt", "c.txt", "new/n.txt"}; !slices.Equal(got, want) {
		t.Fatalf("delivered = %q, want %q", got, want)
	}
	if after := stat(t, index); readFile(t, index) != before || !after.ModTime().Equal(info.ModTime()) {
		t.Fatal("the worktree's index was written")
	}
	if after := gitIn(t, f.src, "count-objects"); after != objects {
		t.Fatalf("objects were written: %s, then %s", objects, after)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func stat(t *testing.T, path string) os.FileInfo {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info
}

func TestDeliveredRunsNoFilterDriver(t *testing.T) {
	f := newFixture(t)
	h, err := f.mgr.Create(context.Background(), f.pre, runID, nodeA)
	if err != nil {
		t.Fatal(err)
	}
	gitIn(t, f.src, "config", "filter.x.clean", "cat")
	writeFile(t, filepath.Join(h.Path(), "a.txt"), "changed\n")
	_, err = f.mgr.Delivered(context.Background(), h)
	wantCode(t, err, CodeFilterDriver)
}

func TestDeliveredRefusesAReplacedPointer(t *testing.T) {
	f := newFixture(t)
	h, err := f.mgr.Create(context.Background(), f.pre, runID, nodeA)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(h.Path(), ".git"), "gitdir: "+filepath.Join(f.src, ".git")+"\n")
	_, err = f.mgr.Delivered(context.Background(), h)
	wantCode(t, err, CodeReplaced)
}

func rulesOf(t *testing.T, patterns ...string) *scope.Rules {
	t.Helper()
	rules, err := scope.NormalizePolicy(patterns)
	if err != nil {
		t.Fatal(err)
	}
	return &rules
}

// requireRefused checks that the integration wrote nothing.
func requireRefused(t *testing.T, f fixture, result IntegrateResult, err error, tip string, paths ...string) {
	t.Helper()
	if err != nil || result.Conflict || !slices.Equal(result.OutOfScope, paths) || result.TipCommit != tip {
		t.Fatalf("result = %+v err = %v, want %q refused at %s", result, err, paths, tip)
	}
	if got := gitIn(t, f.src, "for-each-ref", "--format=%(objectname)", tipRef(t)); got != "" && got != tip {
		t.Fatalf("the tip ref moved to %s", got)
	}
}

func TestIntegrateRefusesAUnitOutsideItsRules(t *testing.T) {
	f := newFixture(t)
	unit := unitFrom(t, f, nodeA, "one", func(d string) {
		writeFile(t, filepath.Join(d, "src", "in.txt"), "in\n")
		writeFile(t, filepath.Join(d, "a.txt"), "changed\n")
	})
	for name, rules := range map[string]*scope.Rules{"narrow": rulesOf(t, "src/**"), "no writes": rulesOf(t)} {
		t.Run(name, func(t *testing.T) {
			result, err := f.mgr.Integrate(context.Background(), f.pre, tipRef(t), "", Unit{Commit: unit, Rules: rules})
			want := []string{"a.txt"}
			if len(*rules) == 0 {
				want = []string{"a.txt", "src/in.txt"}
			}
			requireRefused(t, f, result, err, f.pre.BaseSHA, want...)
			if got := gitIn(t, f.src, "for-each-ref", tipRef(t)); got != "" {
				t.Fatalf("the tip ref exists: %s", got)
			}
		})
	}
	result, err := f.mgr.Integrate(context.Background(), f.pre, tipRef(t), "", Unit{Commit: unit, Rules: rulesOf(t, "src/**", "a.txt")})
	if err != nil || len(result.OutOfScope) != 0 || result.ChangedPaths != 2 {
		t.Fatalf("result = %+v err = %v", result, err)
	}
}

// What the agent committed is compared with the base commit, not with its own.
func TestDeliveredListsCommittedChanges(t *testing.T) {
	f := newFixture(t)
	h, err := f.mgr.Create(context.Background(), f.pre, runID, nodeA)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(h.Path(), "a.txt"), "committed\n")
	gitIn(t, h.Path(), "commit", "-q", "-a", "-m", "agent")
	got, err := f.mgr.Delivered(context.Background(), h)
	if err != nil || !slices.Equal(got, []string{"a.txt"}) {
		t.Fatalf("delivered = %q %v", got, err)
	}
}

// A unit that leaves its rules is refused, not reported as a conflict.
func TestIntegrateRefusesAConflictingUnitOutsideItsRules(t *testing.T) {
	f := newFixture(t)
	first := unitFrom(t, f, nodeA, "one", func(d string) { writeFile(t, filepath.Join(d, "shared.txt"), "A\n") })
	second := unitFrom(t, f, nodeB, "two", func(d string) { writeFile(t, filepath.Join(d, "shared.txt"), "B\n") })
	merged, err := f.mgr.Integrate(context.Background(), f.pre, tipRef(t), "", Unit{Commit: first})
	if err != nil {
		t.Fatal(err)
	}
	result, err := f.mgr.Integrate(context.Background(), f.pre, tipRef(t), merged.TipCommit, Unit{Commit: second, Rules: rulesOf(t, "src/**")})
	requireRefused(t, f, result, err, merged.TipCommit, "shared.txt")
}

// A merge follows a rename that an earlier unit made, so it can put this
// unit's change outside its rules although the unit itself stayed inside them.
func TestIntegrateRefusesAChangeThatAMergeMovesOutsideTheRules(t *testing.T) {
	cases := map[string]struct {
		config []string
		first  func(t *testing.T, dir string)
		second func(t *testing.T, dir string)
		moved  string
	}{
		"file renamed": {
			first:  func(t *testing.T, dir string) { move(t, dir, "src/one.txt", "lib/one.txt") },
			second: func(t *testing.T, dir string) { writeFile(t, filepath.Join(dir, "src", "one.txt"), lines+"more\n") },
			moved:  "lib/one.txt",
		},
		"directory renamed": {
			config: []string{"config", "merge.directoryRenames", "true"},
			first: func(t *testing.T, dir string) {
				move(t, dir, "src/one.txt", "lib/one.txt")
				move(t, dir, "src/two.txt", "lib/two.txt")
			},
			second: func(t *testing.T, dir string) { writeFile(t, filepath.Join(dir, "src", "new.txt"), "new\n") },
			moved:  "lib/new.txt",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			f := renameFixture(t)
			if tc.config != nil {
				gitIn(t, f.src, tc.config...)
			}
			first := unitFrom(t, f, nodeA, "one", func(d string) { tc.first(t, d) })
			second := unitFrom(t, f, nodeB, "two", func(d string) { tc.second(t, d) })
			merged, err := f.mgr.Integrate(context.Background(), f.pre, tipRef(t), "", Unit{Commit: first})
			if err != nil || merged.Conflict {
				t.Fatalf("first: %+v %v", merged, err)
			}
			result, err := f.mgr.Integrate(context.Background(), f.pre, tipRef(t), merged.TipCommit, Unit{Commit: second, Rules: rulesOf(t, "src/**")})
			requireRefused(t, f, result, err, merged.TipCommit, tc.moved)
			if gitIn(t, f.src, "rev-parse", tipRef(t)) != merged.TipCommit {
				t.Fatal("the tip ref moved")
			}
			free, err := f.mgr.Integrate(context.Background(), f.pre, tipRef(t), merged.TipCommit, Unit{Commit: second})
			if err != nil || free.Conflict || len(free.OutOfScope) != 0 {
				t.Fatalf("without rules the unit integrates: %+v %v", free, err)
			}
		})
	}
}

var lines = strings.Repeat("a line that stays\n", 8)

func renameFixture(t *testing.T) fixture {
	t.Helper()
	f := newFixture(t)
	writeFile(t, filepath.Join(f.src, "src", "one.txt"), lines)
	writeFile(t, filepath.Join(f.src, "src", "two.txt"), "second\n"+lines)
	gitIn(t, f.src, "add", ".")
	gitIn(t, f.src, "commit", "-q", "-m", "src")
	pre, err := Preflight(context.Background(), f.src, f.root)
	if err != nil {
		t.Fatal(err)
	}
	f.pre = pre
	return f
}

func move(t *testing.T, dir, from, to string) {
	t.Helper()
	writeFile(t, filepath.Join(dir, to), readFile(t, filepath.Join(dir, from)))
	if err := os.Remove(filepath.Join(dir, from)); err != nil {
		t.Fatal(err)
	}
}

// A rename the unit committed is held to the rules by both of its names: the
// old one is a deletion.
func TestIntegrateRefusesACommittedRenameIntoItsRules(t *testing.T) {
	f := newFixture(t)
	unit := unitFrom(t, f, nodeA, "one", func(d string) {
		if err := os.MkdirAll(filepath.Join(d, "src"), 0o755); err != nil {
			t.Fatal(err)
		}
		gitIn(t, d, "mv", "a.txt", "src/a.txt")
		gitIn(t, d, "commit", "-qm", "move")
	})
	result, err := f.mgr.Integrate(context.Background(), f.pre, tipRef(t), "", Unit{Commit: unit, Rules: rulesOf(t, "src/**")})
	requireRefused(t, f, result, err, f.pre.BaseSHA, "a.txt")
}
