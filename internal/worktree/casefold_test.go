package worktree

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// insensitive and insensitiveFull stand for the answer of a volume, so the
// rules are tested on every system.
var (
	insensitive     = caseRules{fold: foldUpcase, advice: renameAdvice}
	insensitiveFull = caseRules{fold: foldFull, advice: renameAdvice}
)

func tree(paths ...string) string { return strings.Join(paths, "\x00") + "\x00" }

func TestCaseCollisionsNameBothPaths(t *testing.T) {
	cases := []struct {
		name, first, second string
		paths               []string
	}{
		{"files", "a.txt", "A.txt", []string{"a.txt", "b", "A.txt"}},
		{"directories", "Dir", "dir", []string{"Dir/a", "dir/b"}},
		{"nested directories", "x/Sub", "x/sub", []string{"x/Sub/a", "x/sub/b"}},
		{"a file and a directory", "Docs", "docs", []string{"Docs", "docs/a"}},
		{"a directory and a file", "docs", "DOCS", []string{"docs/a", "DOCS"}},
		{"not ASCII", "żółw", "ŻÓŁW", []string{"żółw", "ŻÓŁW"}},
		{"final sigma", "ς", "Σ", []string{"ς", "Σ"}},
		{"a byte that is not UTF-8", "x\xffa", "X\xffA", []string{"x\xffa", "X\xffA"}},
		{"letters beside such a byte", "ż\xff", "Ż\xff", []string{"ż\xff", "Ż\xff"}},
		{"a folder above such a name", "Dir", "dir", []string{"Dir/\xff", "dir/\xfe"}},
		{"a folder below such a name", "\xff/Dir", "\xff/dir", []string{"\xff/Dir/a", "\xff/dir/b"}},
		{"quoted", "a\n\u202e", "A\n\u202e", []string{"a\n\u202e", "A\n\u202e"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			for _, rules := range []caseRules{insensitive, insensitiveFull} {
				refusal := wantCode(t, checkCaseCollisions(tree(c.paths...), rules), CodeCaseCollision)
				want := strconv.Quote(c.first) + " and " + strconv.Quote(c.second)
				if !strings.Contains(refusal.Message, want) || !strings.HasSuffix(refusal.Message, renameAdvice) {
					t.Errorf("message %q does not hold %s and the advice", refusal.Message, want)
				}
			}
		})
	}
}

func TestCaseCollisionsFollowTheFoldingOfTheVolume(t *testing.T) {
	for _, pair := range [][2]string{{"straße", "STRASSE"}, {"ﬁle", "FILE"}, {"İ", "i\u0307"}, {"ẚ", "Aʾ"}} {
		paths := tree(pair[0], pair[1])
		wantCode(t, checkCaseCollisions(paths, insensitiveFull), CodeCaseCollision)
		if err := checkCaseCollisions(paths, insensitive); err != nil {
			t.Errorf("one character for one character must keep %q apart: %v", pair, err)
		}
	}
}

// Upper case joins dotless i with "i"; case folding keeps them apart.
func TestCaseCollisionsOfDotlessIFollowTheVolume(t *testing.T) {
	wantCode(t, checkCaseCollisions(tree("ı", "i"), insensitive), CodeCaseCollision)
	if err := checkCaseCollisions(tree("ı", "i"), insensitiveFull); err != nil {
		t.Fatal(err)
	}
}

func TestTreePathChecksRunInTheOrderOfTheADR(t *testing.T) {
	root := filepath.Join(string(filepath.Separator), "wt")
	long := strings.Repeat("n", 300)
	cases := []struct {
		paths    string
		maxUnits int
		want     Code
	}{
		{tree("aux.c", "a", "A", long), 259, CodeUnrepresentablePath},
		{tree("a", "A", long), 259, CodeCaseCollision},
		{tree("a", long), 259, CodePathTooLong},
		{tree("aux.c", "a", "A", long), 0, CodeCaseCollision},
		{tree("aux.c", long), 0, ""},
		{tree("a", "b"), 259, ""},
	}
	for i, c := range cases {
		err := checkTreePaths(c.paths, root, insensitive, c.maxUnits)
		if c.want == "" {
			if err != nil {
				t.Errorf("case %d: %v", i, err)
			}
			continue
		}
		wantCode(t, err, c.want)
	}
}

func TestCaseCollisionsAcceptDistinctPaths(t *testing.T) {
	paths := tree("a/one", "a/two", "ab/one", "b/a", "A-b", "i", "İ", "x\xff", "x\xfe", "x\uFFFD", "\xc5/a", "\xe5/a")
	for _, rules := range []caseRules{insensitive, {}} {
		if err := checkCaseCollisions(paths, rules); err != nil {
			t.Fatal(err)
		}
	}
	if err := checkCaseCollisions(tree("a", "A"), caseRules{}); err != nil {
		t.Fatalf("a case-sensitive volume holds both: %v", err)
	}
}

// commitTree makes a commit that holds the given files without checking them
// out, so it can hold names one directory of this system could not.
func commitTree(t *testing.T, src string, paths ...string) string {
	t.Helper()
	blob := gitIn(t, src, "rev-parse", "HEAD:a.txt")
	blobs := make(map[string]string, len(paths))
	for _, path := range paths {
		blobs[path] = blob
	}
	return commitBlobs(t, src, blobs)
}

// commitBlobs is commitTree with a blob for each path.
func commitBlobs(t *testing.T, src string, blobs map[string]string) string {
	t.Helper()
	entries := make([]string, 0, len(blobs))
	for path, blob := range blobs {
		entries = append(entries, "100644 "+blob+"\t"+path)
	}
	index := filepath.Join(t.TempDir(), "index")
	run := func(input string, args ...string) string {
		command := gitCommand(t, src, append([]string{"-c", "core.ignorecase=false"}, args...)...)
		command.Env = append(command.Env, "GIT_INDEX_FILE="+index)
		command.Stdin = strings.NewReader(input)
		out, err := command.Output()
		if err != nil {
			t.Fatalf("git %v: %v", args, err)
		}
		return strings.TrimSpace(string(out))
	}
	run(strings.Join(entries, "\n")+"\n", "update-index", "--add", "--index-info")
	return gitIn(t, src, "commit-tree", run("", "write-tree"), "-m", "cases")
}

// answering is a volume answer for one directory only; every other directory,
// the source included, gets the opposite one.
func answering(dir string, rules, others caseRules) func(string) (caseRules, error) {
	return func(asked string) (caseRules, error) {
		if asked == dir {
			return rules, nil
		}
		return others, nil
	}
}

func listing(t *testing.T, dir string) []string {
	t.Helper()
	var names []string
	err := filepath.WalkDir(dir, func(path string, _ fs.DirEntry, err error) error {
		names = append(names, path)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return names
}

// The answer that counts is the one of the worktree root, here of its deepest
// existing ancestor, whatever the source and its core.ignorecase say.
func TestPreflightAsksTheVolumeOfTheWorktreeRoot(t *testing.T) {
	src := newSource(t)
	base := commitTree(t, src, "Dir/a", "dir/b")
	parent := canonical(t, t.TempDir())
	root := filepath.Join(parent, "missing", "wt")
	check := func(ask func(string) (caseRules, error)) error {
		_, err := preflight(t.Context(), src, root, baseRules{baseSHA: base, unusable: rejectUnusableSource("HEAD"), caseRules: ask})
		return err
	}
	for _, ignoreCase := range []string{"false", "true"} {
		gitIn(t, src, "config", "core.ignorecase", ignoreCase)
		wantCode(t, check(answering(parent, insensitive, caseRules{})), CodeCaseCollision)
		if err := check(answering(parent, caseRules{}, insensitive)); err != nil {
			t.Fatalf("a case-sensitive root must accept the tree: %v", err)
		}
	}
	if got := listing(t, parent); !slices.Equal(got, []string{parent}) {
		t.Fatalf("preflight wrote below the root's ancestor: %q", got)
	}
}

func TestPreflightReportsACollisionBeforeDirtyStatus(t *testing.T) {
	src := newSource(t)
	base := commitTree(t, src, "a.txt", "A.txt")
	writeFile(t, filepath.Join(src, "a.txt"), "changed\n")
	root := filepath.Join(filepath.Dir(src), "wt")
	rules := baseRules{baseSHA: base, unusable: rejectUnusableSource("HEAD"), caseRules: answering(canonical(t, filepath.Dir(src)), insensitive, caseRules{})}
	_, err := preflight(t.Context(), src, root, rules)
	wantCode(t, err, CodeCaseCollision)
	rules.caseRules = answering(canonical(t, filepath.Dir(src)), caseRules{}, caseRules{})
	_, err = preflight(t.Context(), src, root, rules)
	wantCode(t, err, CodeDirtyTracked)
}

func TestPreflightRefusesAVolumeThatDoesNotAnswer(t *testing.T) {
	src := newSource(t)
	root := filepath.Join(filepath.Dir(src), "wt")
	failure := errors.New("no answer")
	_, err := preflight(t.Context(), src, root, baseRules{
		unusable:  rejectUnusableSource("HEAD"),
		caseRules: func(string) (caseRules, error) { return caseRules{}, failure },
	})
	refusal := wantCode(t, err, CodeWorktreeRoot)
	if !errors.Is(err, failure) || !strings.Contains(refusal.Message, "--worktree-root") {
		t.Fatalf("lost the cause or the advice: %v", err)
	}
	if _, statErr := os.Stat(root); !os.IsNotExist(statErr) {
		t.Fatalf("preflight must not create the root: %v", statErr)
	}
}
