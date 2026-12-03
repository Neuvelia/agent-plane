package cliproc

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestPrivateDirCreatesSubdirsAndNamesVariables(t *testing.T) {
	vars := DirVars{{Name: "HOME"}, {Name: "XDG_CONFIG_HOME", Sub: ".config"}, {Name: "TOOL_DIR", Sub: "tool/state"}}
	dir, err := NewPrivateDir("cliproc-test-", t.TempDir(), vars)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		for _, sub := range []string{"", ".config", "tool/state"} {
			info, err := os.Stat(filepath.Join(dir, filepath.FromSlash(sub)))
			if err != nil || !info.IsDir() || sub != "" && info.Mode().Perm() != 0700 {
				t.Fatalf("%q: %v %v", sub, info, err)
			}
		}
	}
	env := strings.Join(vars.Environment(dir), "\n")
	for _, want := range []string{"HOME=" + dir, "XDG_CONFIG_HOME=" + filepath.Join(dir, ".config"), "TOOL_DIR=" + filepath.Join(dir, "tool", "state")} {
		if !strings.Contains(env, want) {
			t.Fatalf("environment %q lacks %q", env, want)
		}
	}
	if err := RemovePrivateDir(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("directory survived removal: %v", err)
	}
}

func TestPrivateDirInsideTheWorkspaceIsRejected(t *testing.T) {
	// Pointing TMPDIR at the workspace puts the new directory inside it.
	workspace, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", workspace)
	t.Setenv("TMP", workspace)
	t.Setenv("TEMP", workspace)
	_, err = NewPrivateDir("cliproc-test-", workspace, nil)
	var typed *PrivateDirError
	if !errors.As(err, &typed) || typed.Stage != StageEnvironment {
		t.Fatalf("error=%v", err)
	}
	entries, _ := os.ReadDir(workspace)
	if len(entries) != 0 {
		t.Fatalf("rejected directory was left behind: %v", entries)
	}
}

// A Sub that leaves the private directory is refused before anything is created.
func TestPrivateDirRejectsANonLocalSub(t *testing.T) {
	for _, sub := range []string{"..", "../escape", "/abs", "a/../../b"} {
		_, err := NewPrivateDir("cliproc-test-", t.TempDir(), DirVars{{Name: "X", Sub: sub}})
		var typed *PrivateDirError
		if !errors.As(err, &typed) || typed.Stage != StageEnvironment {
			t.Fatalf("Sub %q: error=%v", sub, err)
		}
	}
}
