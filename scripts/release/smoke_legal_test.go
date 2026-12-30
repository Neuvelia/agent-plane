package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// roadmap: REL1-AC12
func TestSmokeRejectsChangedLegalText(t *testing.T) {
	host := target{runtime.GOOS, runtime.GOARCH}
	if !slices.Contains(targets, host) {
		t.Skip("no release archive")
	}
	for _, changed := range legalFiles {
		t.Run(changed, func(t *testing.T) {
			directory := t.TempDir()
			writeLegalFixture(t, directory, changed)
			output, err := exec.Command("bash", "smoke.sh", directory, testTag, "commit").CombinedOutput()
			if err == nil || !strings.Contains(string(output), "smoke: "+changed+" differs from the release checkout") {
				t.Fatalf("expected refusal before execution, got %v: %s", err, output)
			}
		})
	}
}

// Keep every checksum valid to isolate the legal text check.
func writeLegalFixture(t *testing.T, directory, changed string) {
	t.Helper()
	wrong := filepath.Join(t.TempDir(), "wrong")
	if err := os.WriteFile(wrong, []byte("altered"), 0o644); err != nil {
		t.Fatal(err)
	}
	files := []archiveFile{{"tarmind", wrong, executableMode}}
	for _, file := range legalFiles {
		path := filepath.Join("..", "..", file)
		if file == changed {
			path = wrong
		}
		files = append(files, archiveFile{file, path, regularFileMode})
	}
	files = append(files, archiveFile{"README", wrong, regularFileMode})
	var manifest strings.Builder
	for _, platform := range targets {
		name := platform.archiveName(testVersion)
		path := filepath.Join(directory, name+".tar.gz")
		if err := writeArchive(path, name, time.Unix(commitEpoch, 0), files); err != nil {
			t.Fatal(err)
		}
		sum, _, err := checksum(path)
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&manifest, "%s  %s.tar.gz\n", sum, name)
	}
	if err := os.WriteFile(filepath.Join(directory, "SHA256SUMS"), []byte(manifest.String()), 0o644); err != nil {
		t.Fatal(err)
	}
}
