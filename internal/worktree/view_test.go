package worktree

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

// unitFrom snapshots a unit whose worktree starts at base (empty: the base
// commit of the run) after write changed its files.
func viewUnit(t *testing.T, f fixture, node, base string, write func(dir string)) ViewUnit {
	t.Helper()
	src := f.pre
	if base != "" {
		src.BaseSHA = base
	}
	h, err := f.mgr.Create(context.Background(), src, "run", "nr-"+node)
	if err != nil {
		t.Fatalf("create %s: %v", node, err)
	}
	write(h.Path())
	snapshot, err := f.mgr.Snapshot(context.Background(), h, unitRef(t, node))
	if err != nil {
		t.Fatalf("snapshot %s: %v", node, err)
	}
	return ViewUnit{Commit: snapshot.Commit, Base: base}
}

func writes(t *testing.T, name, content string) func(string) {
	return func(dir string) { writeFile(t, filepath.Join(dir, name), content) }
}

func viewRef(t *testing.T, node string) string {
	t.Helper()
	ref, err := ViewRef("run", node)
	if err != nil {
		t.Fatal(err)
	}
	return ref
}

func refExists(t *testing.T, f fixture, ref string) bool {
	t.Helper()
	return gitIn(t, f.src, "for-each-ref", ref) != ""
}

// roadmap: F3.1b-AC3
func TestBuildViewMergesEachUnitAgainstItsOwnBase(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	a := viewUnit(t, f, "a", "", writes(t, "shared.txt", "one\nA\nthree\n"))
	viewOfD, err := f.mgr.BuildView(ctx, f.pre, viewRef(t, "d"), []ViewUnit{a})
	if err != nil {
		t.Fatal(err)
	}
	d := viewUnit(t, f, "d", viewOfD.Commit, writes(t, "shared.txt", "one\nD\nthree\n"))
	view, err := f.mgr.BuildView(ctx, f.pre, viewRef(t, "n"), []ViewUnit{a, d})
	if err != nil || view.Conflict != nil {
		t.Fatalf("view of n: %v %+v", err, view.Conflict)
	}
	if got := gitIn(t, f.src, "show", view.Commit+":shared.txt"); got != "one\nD\nthree" {
		t.Fatalf("shared.txt in the view: %q", got)
	}
	if got := gitIn(t, f.src, "rev-parse", viewRef(t, "n")); got != view.Commit {
		t.Fatalf("view ref at %s", got)
	}
	if refExists(t, f, tipRef(t)) {
		t.Fatal("building a view moved the integration ref")
	}
	// With the run base as D's merge base the same line is changed on both sides.
	d.Base = ""
	wrong, err := f.mgr.BuildView(ctx, f.pre, viewRef(t, "wrong"), []ViewUnit{a, d})
	if err != nil || wrong.Conflict == nil {
		t.Fatalf("expected a conflict against the run base: %v", err)
	}
}

// roadmap: F3.1b-AC4
func TestIntegrateUsesTheBaseOfTheUnit(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	a := viewUnit(t, f, "a", "", writes(t, "shared.txt", "one\nA\nthree\n"))
	first, err := f.mgr.Integrate(ctx, f.pre, tipRef(t), "", Unit{Commit: a.Commit})
	if err != nil || first.Conflict {
		t.Fatalf("integrate a: %v", err)
	}
	view, err := f.mgr.BuildView(ctx, f.pre, viewRef(t, "d"), []ViewUnit{a})
	if err != nil {
		t.Fatal(err)
	}
	d := viewUnit(t, f, "d", view.Commit, writes(t, "shared.txt", "one\nD\nthree\n"))
	second, err := f.mgr.Integrate(ctx, f.pre, tipRef(t), first.TipCommit, Unit{Commit: d.Commit, Base: d.Base})
	if err != nil || second.Conflict {
		t.Fatalf("integrate d: %v %+v", err, second.ConflictPaths)
	}
	if got := gitIn(t, f.src, "show", second.TipCommit+":shared.txt"); got != "one\nD\nthree" {
		t.Fatalf("shared.txt at the tip: %q", got)
	}
	if second.ChangedPaths != 1 {
		t.Fatalf("changed paths %d", second.ChangedPaths)
	}
}

// Paths that only an upstream unit changed are not the consumer's writes.
func TestIntegrateChecksTheRulesAgainstTheBaseOfTheUnit(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	a := viewUnit(t, f, "a", "", writes(t, "a.txt", "A\n"))
	first, err := f.mgr.Integrate(ctx, f.pre, tipRef(t), "", Unit{Commit: a.Commit})
	if err != nil {
		t.Fatal(err)
	}
	view, err := f.mgr.BuildView(ctx, f.pre, viewRef(t, "d"), []ViewUnit{a})
	if err != nil {
		t.Fatal(err)
	}
	d := viewUnit(t, f, "d", view.Commit, writes(t, "b.txt", "D\n"))
	rules := rulesOf(t, "b.txt")
	second, err := f.mgr.Integrate(ctx, f.pre, tipRef(t), first.TipCommit, Unit{Commit: d.Commit, Base: d.Base, Rules: rules})
	if err != nil || len(second.OutOfScope) != 0 || second.Conflict {
		t.Fatalf("integrate d: %v %+v", err, second.OutOfScope)
	}
}

// roadmap: F3.1b-AC11
func TestBuildViewConflictWritesNoRef(t *testing.T) {
	f := newFixture(t)
	a := viewUnit(t, f, "a", "", writes(t, "shared.txt", "one\nA\nthree\n"))
	b := viewUnit(t, f, "b", "", writes(t, "shared.txt", "one\nB\nthree\n"))
	view, err := f.mgr.BuildView(context.Background(), f.pre, viewRef(t, "n"), []ViewUnit{a, b})
	if err != nil {
		t.Fatal(err)
	}
	c := view.Conflict
	if c == nil || view.Commit != "" || c.Unit != 1 || c.TipCommit == "" || strings.Join(c.Paths, ",") != "shared.txt" {
		t.Fatalf("result %+v %+v", view, c)
	}
	if refExists(t, f, viewRef(t, "n")) {
		t.Fatal("a conflict created the view ref")
	}
}

// roadmap: F3.1b-AC10
func TestBuildViewTreeIsDeterministic(t *testing.T) {
	f := newFixture(t)
	a := viewUnit(t, f, "a", "", writes(t, "a.txt", "A\n"))
	b := viewUnit(t, f, "b", "", writes(t, "b.txt", "B\n"))
	trees := map[string]bool{}
	for i := range 20 {
		view, err := f.mgr.BuildView(context.Background(), f.pre, viewRef(t, "n"+string(rune('a'+i))), []ViewUnit{a, b})
		if err != nil {
			t.Fatal(err)
		}
		trees[gitIn(t, f.src, "rev-parse", view.Commit+"^{tree}")] = true
	}
	if len(trees) != 1 {
		t.Fatalf("%d different trees", len(trees))
	}
}

func TestBuildViewNeverOverwritesARefAndRefusesBadInput(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	a := viewUnit(t, f, "a", "", writes(t, "a.txt", "A\n"))
	ref := viewRef(t, "n")
	gitIn(t, f.src, "update-ref", ref, f.pre.BaseSHA)
	_, err := f.mgr.BuildView(ctx, f.pre, ref, []ViewUnit{a})
	wantCode(t, err, CodeIntegrate)
	if got := gitIn(t, f.src, "rev-parse", ref); got != f.pre.BaseSHA {
		t.Fatal("an existing view ref was moved")
	}
	for _, call := range []func() error{
		func() error { _, err := f.mgr.BuildView(ctx, f.pre, tipRef(t), []ViewUnit{a}); return err },
		func() error { _, err := f.mgr.BuildView(ctx, f.pre, "refs/heads/x", []ViewUnit{a}); return err },
		func() error { _, err := f.mgr.BuildView(ctx, f.pre, viewRef(t, "e"), nil); return err },
		func() error {
			_, err := f.mgr.BuildView(ctx, f.pre, viewRef(t, "e"), []ViewUnit{{Commit: "abc"}})
			return err
		},
	} {
		wantCode(t, call(), CodeInvalidInput)
	}
}

func TestBuildViewCancelledWritesNoRef(t *testing.T) {
	f := newFixture(t)
	a := viewUnit(t, f, "a", "", writes(t, "a.txt", "A\n"))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := f.mgr.BuildView(ctx, f.pre, viewRef(t, "n"), []ViewUnit{a}); err == nil {
		t.Fatal("expected an error")
	}
	if refExists(t, f, viewRef(t, "n")) {
		t.Fatal("a cancelled build created the ref")
	}
}

// roadmap: F3.1b-AC11
func TestBuildViewRefusesAMergeDriver(t *testing.T) {
	f := newFixture(t)
	a := viewUnit(t, f, "a", "", writes(t, "a.txt", "A\n"))
	gitIn(t, f.src, "config", "merge.custom.driver", "true")
	_, err := f.mgr.BuildView(context.Background(), f.pre, viewRef(t, "n"), []ViewUnit{a})
	wantCode(t, err, CodeFilterDriver)
	if refExists(t, f, viewRef(t, "n")) {
		t.Fatal("a refused build created the ref")
	}
}

// Git counts a symbolic ref to a missing branch as absent and would write the
// view over it.
func TestBuildViewRefusesASymbolicRef(t *testing.T) {
	f := newFixture(t)
	a := viewUnit(t, f, "a", "", writes(t, "a.txt", "A\n"))
	ref := viewRef(t, "n")
	gitIn(t, f.src, "symbolic-ref", ref, "refs/heads/missing")
	_, err := f.mgr.BuildView(context.Background(), f.pre, ref, []ViewUnit{a})
	wantCode(t, err, CodeIntegrate)
	if got := gitIn(t, f.src, "symbolic-ref", ref); got != "refs/heads/missing" {
		t.Fatalf("the symbolic ref is now %q", got)
	}
}
