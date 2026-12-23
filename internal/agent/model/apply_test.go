package model

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

func TestApplyWritesEditsAndNewFiles(t *testing.T) {
	root := tree(t, map[string]string{"a.go": "one\n", "d/same.go": "keep\n", "other": "x\n"})
	allowed := []string{"a.go", "d/same.go", "new/deep/b.txt", "empty"}
	reply := create("new/deep/b.txt", "hi\n") + edit("d/same.go", "keep\n", "keep\n") +
		edit("a.go", "one\n", "two\n") + create("empty", "")
	result, err := Apply(root, allowed, reply)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"a.go", "empty", "new/deep/b.txt"}; !reflect.DeepEqual(result.Changed, want) {
		t.Fatalf("changed = %v, want %v", result.Changed, want)
	}
	for path, want := range map[string]string{"a.go": "two\n", "new/deep/b.txt": "hi\n", "empty": "", "other": "x\n", "d/same.go": "keep\n"} {
		if got := read(t, root, path); got != want {
			t.Errorf("%s = %q, want %q", path, got, want)
		}
	}
	for path := range snapshot(t, root) {
		if strings.Contains(path, ".agentplane-edit-") {
			t.Errorf("temporary file left: %s", path)
		}
	}
}

func TestApplyWithNothingToChangeReportsAnEmptyList(t *testing.T) {
	root := tree(t, map[string]string{"a": "x\n"})
	result, err := Apply(root, []string{"a"}, edit("a", "x\n", "x\n"))
	if err != nil || result.Changed == nil || len(result.Changed) != 0 {
		t.Fatalf("result = %#v, %v", result, err)
	}
}

func TestApplyKeepsPermissionBits(t *testing.T) {
	if runtime.GOOS == goosWindows {
		t.Skip("Windows has no Unix permission bits")
	}
	root := tree(t, map[string]string{"run.sh": "x\n"})
	if err := os.Chmod(filepath.Join(root, "run.sh"), 0o751); err != nil {
		t.Fatal(err)
	}
	if _, err := Apply(root, []string{"run.sh"}, edit("run.sh", "x\n", "y\n")); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(root, "run.sh"))
	if err != nil || info.Mode().Perm() != 0o751 {
		t.Fatalf("mode = %v (%v), want 0751", info.Mode().Perm(), err)
	}
}

// workspaceStates names the cases that no other reply could have passed.
var workspaceStates = map[string]bool{
	"listed, on disk in another case": true, "parent is a file": true,
	"CRLF file": true, "non-UTF-8 file": true, "file too large": true,
}

// roadmap: F1.6b-AC3 (nothing written; the Check Result does not exist yet)
// Every rejected reply starts with a valid edit of "ok", which must not happen.
func TestRejectedReplyLeavesTheTreeUntouched(t *testing.T) {
	big := strings.Repeat("x\n", MaxFileBytes/2)
	files := map[string]string{
		"ok": "secret-content\n", "a": "secret-content\nsecret-content\n", "crlf": "a\r\nb\n",
		"latin1": "caf\xe9\n", "big": big + "y", "full": big, "Case": "c\n", "file": "f\n",
	}
	allowed := []string{"ok", "a", "crlf", "latin1", "big", "full", "case", "file", "missing", "file/child", "dir/x", "Dir/y", "n", "n/m"}
	valid := edit("ok", "secret-content\n", "changed\n")
	cases := []struct {
		name, reply string
		kind        Kind
		reason      string
		path        string
	}{
		{"not listed", edit("secret-path", "a\n", "b\n"), KindOutOfScope, reasonNotAllowed, ""},
		{"parent traversal", create("../secret-path", ""), KindOutOfScope, reasonNotAllowed, ""},
		{"absolute", create("/etc/secret-path", ""), KindOutOfScope, reasonNotAllowed, ""},
		{"other spelling of a listed path", edit("./a", "a\n", "b\n"), KindOutOfScope, reasonNotAllowed, ""},
		{"other case of a listed path", edit("A", "a\n", "b\n"), KindOutOfScope, reasonNotAllowed, ""},
		{"listed, on disk in another case", create("case", ""), KindOutOfScope, reasonNameAlias, "case"},
		{"parent is a file", create("file/child", ""), KindOutOfScope, reasonSymlink, "file/child"},
		{"parents differ in case", create("dir/x", "") + create("Dir/y", ""), KindFormat, reasonPathConflict, "Dir/y"},
		{"file and directory", create("n", "") + create("n/m", ""), KindFormat, reasonPathConflict, "n/m"},
		{"directory and file", create("n/m", "") + create("n", ""), KindFormat, reasonPathConflict, "n"},
		{"edit of a missing file", edit("missing", "a\n", "b\n"), KindFormat, reasonMissingFile, "missing"},
		{"file that exists", create("a", ""), KindFormat, reasonExistingFile, "a"},
		{"absent text", edit("a", "secret-search\n", "b\n"), KindFormat, reasonSearchAbsent, "a"},
		{"repeated text", edit("a", "secret-content\n", "b\n"), KindFormat, reasonSearchRepeated, "a"},
		{"CRLF file", edit("crlf", "b\n", "c\n"), KindFormat, reasonFileCRLF, "crlf"},
		{"non-UTF-8 file", edit("latin1", "x\n", "y\n"), KindFormat, reasonFileEncoding, "latin1"},
		{"file too large", edit("big", "y\n", "z\n"), KindFormat, reasonFileSize, "big"},
		{"unparsable", "secret-reply\n", KindFormat, reasonOutsideText, ""},
	}
	root := tree(t, files)
	before := snapshot(t, root)
	for _, c := range cases {
		_, err := Apply(root, allowed, valid+c.reply)
		rejection := rejected(t, err)
		if rejection.Kind != c.kind || rejection.Reason != c.reason || rejection.Path != c.path {
			t.Errorf("%s: %+v", c.name, *rejection)
		}
		if rejection.FromWorkspace() != workspaceStates[c.name] {
			t.Errorf("%s: FromWorkspace = %v", c.name, rejection.FromWorkspace())
		}
		for _, leak := range []string{"secret", root} {
			if strings.Contains(rejection.Error(), leak) {
				t.Errorf("%s: rejection leaks %q: %s", c.name, leak, rejection)
			}
		}
		if after := snapshot(t, root); !reflect.DeepEqual(after, before) {
			t.Fatalf("%s: the tree changed", c.name)
		}
	}
}

func TestResultSizeIsBounded(t *testing.T) {
	root := tree(t, map[string]string{"a": "x\n" + strings.Repeat("y", MaxFileBytes-3) + "\n"})
	before := snapshot(t, root)
	_, err := Apply(root, []string{"a"}, edit("a", "x\n", "xx\n"))
	if rejection := rejected(t, err); rejection.Reason != reasonResultSize || rejection.FromWorkspace() {
		t.Fatal(rejection)
	}
	if !reflect.DeepEqual(snapshot(t, root), before) {
		t.Fatal("the tree changed")
	}
	if _, err := Apply(root, []string{"a"}, edit("a", "x\n", "z\n")); err != nil {
		t.Fatalf("a file at the limit: %v", err)
	}
}

func TestRejectionNamesBlockAndLine(t *testing.T) {
	root := tree(t, map[string]string{"a": "x\n", "b": "y\n"})
	_, err := Apply(root, []string{"a", "b"}, edit("a", "x\n", "z\n")+edit("b", "y\n", "z\n", "nope\n", "z\n"))
	want := Rejection{Kind: KindFormat, Reason: reasonSearchAbsent, Block: 2, Line: 14, Path: "b"}
	if got := rejected(t, err); *got != want {
		t.Fatalf("%+v, want %+v", *got, want)
	}
}

func TestKindFollowsTheDocumentedOrder(t *testing.T) {
	root := tree(t, map[string]string{"a": "x\n", "Case": "c\n"})
	allowed := []string{"a", "case", "n", "n/m"}
	bad := edit("a", "nope\n", "y\n")
	cases := []struct {
		name, reply, reason string
	}{
		{"grammar before scope", create("unlisted", "") + "text\n", reasonOutsideText},
		{"scope before collisions", create("n", "") + create("n/m", "") + create("unlisted", ""), reasonNotAllowed},
		{"collisions before the file system", create("case", "") + create("n", "") + create("n/m", ""), reasonPathConflict},
		{"file system before contents", bad + create("case", ""), reasonNameAlias},
		{"first block first", bad + create("case2", ""), reasonNotAllowed},
	}
	for _, c := range cases {
		_, err := Apply(root, allowed, c.reply)
		if got := rejected(t, err); got.Reason != c.reason {
			t.Errorf("%s: %v", c.name, got)
		}
	}
}

func TestCallerErrorsAreNotRejections(t *testing.T) {
	root := tree(t, map[string]string{"d/a": "x\n"})
	cases := map[string]struct {
		dir     string
		allowed string
	}{
		"relative workspace": {".", "a"},
		"missing workspace":  {filepath.Join(root, "none"), "a"},
		"file workspace":     {filepath.Join(root, "d", "a"), "a"},
		"directory":          {root, "d"},
		"directory rule":     {root, "d/"},
	}
	for _, bad := range []string{
		"", ".", "./a", "a/./b", "../a", "a/../b", "/a", "a//b", `a\b`, "C:/a", "a:b", "a\x00b", "a\nb", "a\x7fb",
		"a?b", "a*", `a"b`, "a<b", "a|b", "a.", "a /b", ".git/config", "d/.GIT/hooks/x", "NUL", "con.txt", "d/Lpt1.go",
		"COM¹", "aux .txt", "conin$", strings.Repeat("p", MaxPathBytes+1),
	} {
		cases["rule "+bad] = struct{ dir, allowed string }{root, bad}
	}
	for name, c := range cases {
		_, err := Apply(c.dir, []string{c.allowed}, create("z", ""))
		var rejection *Rejection
		if errors.As(err, &rejection) || err == nil {
			t.Errorf("%q: error = %v, want an operational error", name, err)
		}
	}
	for _, fine := range []string{"a", ".gitignore", ".github/x.yml", "console.go", "com10", "nulls/x", "[id].tsx", "zażółć.txt"} {
		if err := checkAllowedPath(fine); err != nil {
			t.Errorf("rejected %q: %v", fine, err)
		}
	}
}
