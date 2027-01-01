package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The tests never write to the real /dev or /proc: as root, a missing guard
// would replace the links of the machine. Commands get a link of the test.

// redirected is an open file and the /proc path of its descriptor, which is
// what /dev/stdout leads to when a shell redirects stdout to a file.
func redirected(t *testing.T) (file, descriptor string) {
	t.Helper()
	f, err := os.Create(filepath.Join(t.TempDir(), "redirected"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	return f.Name(), fmt.Sprintf("/proc/self/fd/%d", f.Fd())
}

// roadmap: F3.7b-AC5
func TestOutputLinkToADescriptorIsRefused(t *testing.T) {
	dir, id, _ := finishedArtifact(t, binaryContent)
	for name, prepare := range map[string]func(t *testing.T, descriptor, output string){
		"link": func(t *testing.T, descriptor, output string) { symlink(t, descriptor, output) },
		"link to a link": func(t *testing.T, descriptor, output string) {
			symlink(t, descriptor, filepath.Join(filepath.Dir(output), "middle"))
			symlink(t, "middle", output)
		},
	} {
		for command, args := range outputCommands(id) {
			t.Run(name+"/"+command, func(t *testing.T) {
				file, descriptor := redirected(t)
				output := outputPath(t)
				prepare(t, descriptor, output)
				before := storeState(t, filepath.Dir(output))
				code, stdout, stderr := cli(t, append(args, "--store-dir", dir, "--output", output)...)
				if code != exitInternal || stdout != "" || !strings.Contains(stderr, errSystemOutput.Error()) {
					t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
				}
				if after := storeState(t, filepath.Dir(output)); after != before {
					t.Fatalf("the link changed:\n%s\nwas:\n%s", after, before)
				}
				assertContent(t, file, "")
			})
		}
	}
}

// roadmap: F3.7b-AC5
// The check only reads, so it can be asked about the real folders.
func TestRefuseSystemOutput(t *testing.T) {
	dir := t.TempDir()
	symlink(t, "/proc/self/fd", filepath.Join(dir, "folder"))
	symlink(t, filepath.Join(dir, "plain"), filepath.Join(dir, "link"))
	symlink(t, "loop", filepath.Join(dir, "loop"))
	for path, want := range map[string]error{
		"/dev/stdout":                     errSystemOutput,
		"/dev/absent":                     errSystemOutput,
		"/proc/self/fd/1":                 errSystemOutput,
		filepath.Join(dir, "folder", "1"): errSystemOutput,
		filepath.Join(dir, "plain"):       nil,
		filepath.Join(dir, "link"):        nil,
		filepath.Join(dir, "loop"):        nil,
		filepath.Join(dir, "absent", "x"): nil,
		"/devices":                        nil,
	} {
		if err := refuseSystemOutput(path); !errors.Is(err, want) {
			t.Errorf("%s: %v, want %v", path, err, want)
		}
	}
}
