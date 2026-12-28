package testenv

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// recorder captures how a guard ends a test instead of ending this one.
type recorder struct {
	testing.TB
	fatal, skip int
}

func (r *recorder) Helper()               {}
func (r *recorder) Fatalf(string, ...any) { r.fatal++ }
func (r *recorder) Skipf(string, ...any)  { r.skip++ }

func TestRequireExecutableFailsOnLinuxAndMacOSAndSkipsElsewhere(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "absent-tool")
	cases := []struct {
		goos        string
		fatal, skip int
	}{{"linux", 1, 0}, {"darwin", 1, 0}, {"windows", 0, 1}, {"freebsd", 0, 1}}
	for _, c := range cases {
		r := &recorder{TB: t}
		requireExecutable(r, c.goos, missing, missing)
		if r.fatal != c.fatal || r.skip != c.skip {
			t.Errorf("%s: fatal %d skip %d, want fatal %d skip %d", c.goos, r.fatal, r.skip, c.fatal, c.skip)
		}
	}
	// An existing regular file passes everywhere.
	present := filepath.Join(t.TempDir(), "tool")
	writeFile(t, present)
	for _, goos := range []string{"linux", "darwin", "windows"} {
		r := &recorder{TB: t}
		requireExecutable(r, goos, present)
		if r.fatal != 0 || r.skip != 0 {
			t.Errorf("%s: present file rejected", goos)
		}
	}
}

func writeFile(t *testing.T, path string) {
	t.Helper()
	if err := os.WriteFile(path, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestAbsPathIsAbsoluteAndIdentityOnUnix(t *testing.T) {
	got := AbsPath("/ws")
	if !filepath.IsAbs(got) {
		t.Errorf("AbsPath(/ws) = %q, want an absolute path", got)
	}
	if runtime.GOOS != "windows" && got != "/ws" {
		t.Errorf("AbsPath(/ws) = %q, want /ws unchanged", got)
	}
	if strings.Contains(got, `\`) {
		t.Errorf("AbsPath(/ws) = %q, want forward slashes only", got)
	}
}

func TestRequireNonRootUserSkipsOnlyForUserZero(t *testing.T) {
	for _, c := range []struct{ euid, skip int }{{0, 1}, {1000, 0}} {
		r := &recorder{TB: t}
		requireNonRootUser(r, c.euid, "reason")
		if r.skip != c.skip || r.fatal != 0 {
			t.Fatalf("euid %d: skip %d fatal %d, want skip %d", c.euid, r.skip, r.fatal, c.skip)
		}
	}
}
