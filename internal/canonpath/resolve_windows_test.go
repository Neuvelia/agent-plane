//go:build windows

package canonpath

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

// ADR-0082 section 2: every name of one directory has the same canonical path.
func TestResolveGivesEveryNameOfADirectoryOneForm(t *testing.T) {
	want := filepath.Join(mustResolve(t, t.TempDir()), "Mixed Case Directory")
	if err := os.Mkdir(want, 0o755); err != nil {
		t.Fatal(err)
	}
	junction := filepath.Join(filepath.Dir(want), "junction")
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", junction, want).CombinedOutput(); err != nil {
		t.Fatalf("mklink: %v: %s", err, out)
	}
	t.Cleanup(func() { _ = os.Remove(junction) }) // the link itself, never its target
	names := map[string]string{
		"canonical":       want,
		"lower case":      strings.ToLower(want),
		"upper case":      strings.ToUpper(want),
		"forward slashes": filepath.ToSlash(want),
		"extended prefix": `\\?\` + want,
		"junction":        junction,
	}
	if short := shortName(t, want); short != want {
		names["short name"] = short
	} else {
		t.Log("the volume has no 8.3 names")
	}
	for name, path := range names {
		if got := mustResolve(t, path); got != want {
			t.Errorf("%s: Resolve(%q) = %q, want %q", name, path, got, want)
		}
	}
	info, err := os.Lstat(junction)
	if err != nil || !IsLink(info.Mode()) {
		t.Fatalf("a junction is not a link: %v %v", info, err)
	}
}

func shortName(t *testing.T, path string) string {
	t.Helper()
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	buffer := make([]uint16, windows.MAX_LONG_PATH)
	n, err := windows.GetShortPathName(name, &buffer[0], uint32(len(buffer)))
	if err != nil {
		t.Fatal(err)
	}
	return windows.UTF16ToString(buffer[:n])
}

func TestResolveKeepsAShareAsANetworkPath(t *testing.T) {
	local := mustResolve(t, t.TempDir())
	share := `\\localhost\` + local[:1] + `$` + local[2:]
	got, err := Resolve(share)
	if err != nil {
		t.Skipf("the administrative share is not reachable: %v", err)
	}
	if !IsNetwork(got) {
		t.Fatalf("Resolve(%q) = %q, want a network path", share, got)
	}
}

func TestWithoutPrefixAcceptsOnlyDriveAndSharePaths(t *testing.T) {
	for final, want := range map[string]string{
		`\\?\C:\`:                `C:\`,
		`\\?\C:\a\b`:             `C:\a\b`,
		`\\?\UNC\server\share\a`: `\\server\share\a`,
	} {
		if got, err := withoutPrefix(final); err != nil || got != want {
			t.Errorf("withoutPrefix(%q) = %q, %v; want %q", final, got, err, want)
		}
	}
	for _, final := range []string{``, `C:\a`, `\\?\Volume{01234567-0000-0000-0000-000000000000}\a`, `\\.\NUL`} {
		if got, err := withoutPrefix(final); err == nil {
			t.Errorf("withoutPrefix(%q) = %q, want an error", final, got)
		}
	}
}
