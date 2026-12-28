package worktree

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

// Integrate builds only on the commit its caller last recorded for the ref.
func TestIntegrateRefusesATipItDidNotRecord(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	h, err := f.mgr.Create(ctx, f.pre, "run", "node")
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(h.Path(), "new.txt"), "new\n")
	unit, err := f.mgr.Snapshot(ctx, h, unitRef(t, "node"))
	if err != nil {
		t.Fatal(err)
	}
	other := gitIn(t, f.src, "commit-tree", f.pre.BaseSHA+"^{tree}", "-p", f.pre.BaseSHA, "-m", "other")
	gitIn(t, f.src, "update-ref", tipRef(t), other)

	for name, recorded := range map[string]string{"no ref expected": "", "another commit expected": f.pre.BaseSHA} {
		_, err = f.mgr.Integrate(ctx, f.pre, tipRef(t), recorded, Unit{Commit: unit.Commit})
		if refused := wantCode(t, err, CodeIntegrate); !strings.Contains(refused.Message, "last recorded") {
			t.Fatalf("%s: not refused for the tip: %s", name, refused.Message)
		}
		if got := gitIn(t, f.src, "rev-parse", tipRef(t)); got != other {
			t.Fatalf("%s: the ref moved to %s", name, got)
		}
	}
	gitIn(t, f.src, "update-ref", "-d", tipRef(t))
	_, err = f.mgr.Integrate(ctx, f.pre, tipRef(t), other, Unit{Commit: unit.Commit})
	wantCode(t, err, CodeIntegrate) // a recorded ref that is gone
}
