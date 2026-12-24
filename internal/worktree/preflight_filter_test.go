package worktree

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A filter driver runs a command the repository names, so Preflight refuses one
// before any Git call that would run it: also a driver with an empty name, and
// before `status`, which runs the clean filter of a file whose stat data changed.
func TestPreflightRunsNoFilterDriver(t *testing.T) {
	for name, driver := range map[string]string{"an empty name": "", "a named driver": "secretdriver"} {
		t.Run(name, func(t *testing.T) {
			src := newSource(t)
			canary := filepath.Join(t.TempDir(), "canary")
			command := "touch '" + filepath.ToSlash(canary) + "'; cat"
			appendTo(t, filepath.Join(src, ".git", "config"), "[filter \""+driver+"\"]\n\tclean = \""+command+"\"\n\tsmudge = \""+command+"\"\n")
			appendTo(t, filepath.Join(src, ".git", "info", "attributes"), "* filter="+driver+"\n")
			later := time.Now().Add(time.Hour)
			if err := os.Chtimes(filepath.Join(src, "a.txt"), later, later); err != nil {
				t.Fatal(err)
			}
			_, err := Preflight(context.Background(), src, filepath.Join(filepath.Dir(src), "wt"))
			wantCode(t, err, CodeFilterDriver)
			if _, statErr := os.Stat(canary); !os.IsNotExist(statErr) {
				t.Fatal("preflight ran the filter driver")
			}
		})
	}
}

func appendTo(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	file, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.WriteString(text); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
}
