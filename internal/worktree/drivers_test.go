package worktree

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// canaryCommand returns a driver command that leaves a marker, and the marker.
func canaryCommand(t *testing.T) (command, marker string) {
	t.Helper()
	marker = filepath.Join(t.TempDir(), "marker")
	return "touch '" + filepath.ToSlash(marker) + "'; cat", marker
}

func wantNoMarker(t *testing.T, marker string) {
	t.Helper()
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("a configured driver command ran")
	}
}

func configureFilter(t *testing.T, src, name, command string) {
	t.Helper()
	appendTo(t, filepath.Join(src, ".git", "config"), "[filter \""+name+"\"]\n\tclean = \""+command+"\"\n\tsmudge = \""+command+"\"\n")
	appendTo(t, filepath.Join(src, ".git", "info", "attributes"), "* filter=\""+name+"\"\n")
}

func TestPreflightRefusesAFilterDriverWithASpaceInItsName(t *testing.T) {
	src := newSource(t)
	appendTo(t, filepath.Join(src, ".git", "config"), "[filter \"two words\"]\n\tclean = cat\n")
	_, err := Preflight(context.Background(), src, filepath.Join(filepath.Dir(src), "wt"))
	wantCode(t, err, CodeFilterDriver)
}

// A filter driver configured after Preflight runs in none of the later steps.
func TestCreateRunsNoFilterDriverConfiguredAfterPreflight(t *testing.T) {
	f := newFixture(t)
	command, marker := canaryCommand(t)
	configureFilter(t, f.src, "late", command)
	_, err := f.mgr.Create(context.Background(), f.pre, "run", "node")
	wantCode(t, err, CodeFilterDriver)
	wantNoMarker(t, marker)
}

// A conditional include can apply to the new worktree and not to the source.
func TestCreateRunsNoFilterDriverOfTheNewWorktreeOnly(t *testing.T) {
	f := newFixture(t)
	command, marker := canaryCommand(t)
	extra := filepath.Join(f.src, ".git", "extra")
	appendTo(t, extra, "[filter \"late\"]\n\tsmudge = \""+command+"\"\n")
	appendTo(t, filepath.Join(f.src, ".git", "config"), "[includeIf \"gitdir:**/worktrees/**\"]\n\tpath = extra\n")
	appendTo(t, filepath.Join(f.src, ".git", "info", "attributes"), "* filter=late\n")
	_, err := f.mgr.Create(context.Background(), f.pre, "run", "node")
	wantCode(t, err, CodeFilterDriver)
	wantNoMarker(t, marker)
	if _, err := os.Lstat(filepath.Join(f.root, directoryName("run", "node"))); !os.IsNotExist(err) {
		t.Fatalf("the empty worktree was left behind: %v", err)
	}
}

func TestSnapshotRunsNoFilterDriverConfiguredAfterCreate(t *testing.T) {
	f := newFixture(t)
	h, err := f.mgr.Create(context.Background(), f.pre, "run", "node")
	if err != nil {
		t.Fatal(err)
	}
	command, marker := canaryCommand(t)
	configureFilter(t, f.src, "late", command)
	writeFile(t, filepath.Join(h.Path(), "new.txt"), "new\n")
	_, err = f.mgr.Snapshot(context.Background(), h, unitRef(t, "node"))
	wantCode(t, err, CodeFilterDriver)
	wantNoMarker(t, marker)
	if _, err := os.Stat(filepath.Join(h.Path(), "new.txt")); err != nil {
		t.Fatalf("the unit's work was lost: %v", err)
	}
}

// twoUnits snapshots two units that change the same file differently.
func twoUnits(t *testing.T, f fixture) (first, second string) {
	t.Helper()
	var commits []string
	for node, content := range map[string]string{"a": "first\ntwo\nthree\n", "b": "one\ntwo\nlast\n"} {
		h, err := f.mgr.Create(context.Background(), f.pre, "run", node)
		if err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(h.Path(), "shared.txt"), content)
		unit, err := f.mgr.Snapshot(context.Background(), h, unitRef(t, node))
		if err != nil {
			t.Fatal(err)
		}
		commits = append(commits, unit.Commit)
	}
	return commits[0], commits[1]
}

func TestIntegrateRunsNoDriverConfiguredAfterCreate(t *testing.T) {
	for name, tc := range map[string]struct{ config, attribute string }{
		"merge driver":                   {"[merge \"late\"]\n\tdriver = \"%s\"\n", "* merge=late\n"},
		"filter driver with renormalize": {"[merge]\n\trenormalize = true\n[filter \"late\"]\n\tclean = \"%s\"\n\tsmudge = \"%s\"\n", "* filter=late\n"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			first, second := twoUnits(t, f)
			merged, err := f.mgr.Integrate(context.Background(), f.pre, tipRef(t), "", Unit{Commit: first})
			if err != nil {
				t.Fatal(err)
			}
			command, marker := canaryCommand(t)
			appendTo(t, filepath.Join(f.src, ".git", "config"), strings.ReplaceAll(tc.config, "%s", command))
			appendTo(t, filepath.Join(f.src, ".git", "info", "attributes"), tc.attribute)
			_, err = f.mgr.Integrate(context.Background(), f.pre, tipRef(t), merged.TipCommit, Unit{Commit: second})
			wantCode(t, err, CodeFilterDriver)
			wantNoMarker(t, marker)
			if got := gitIn(t, f.src, "rev-parse", tipRef(t)); got != merged.TipCommit {
				t.Fatalf("the integration ref moved to %s", got)
			}
		})
	}
}

func TestPreflightRefusesAMergeDriver(t *testing.T) {
	src := newSource(t)
	appendTo(t, filepath.Join(src, ".git", "config"), "[merge \"own\"]\n\tdriver = true\n")
	_, err := Preflight(context.Background(), src, filepath.Join(filepath.Dir(src), "wt"))
	wantCode(t, err, CodeFilterDriver)
}
