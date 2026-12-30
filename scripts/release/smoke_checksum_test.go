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
)

// roadmap: REL1-AC12
func TestSmokeRequiresHostChecksum(t *testing.T) {
	host := target{runtime.GOOS, runtime.GOARCH}
	index := slices.Index(targets, host)
	if index < 0 {
		t.Skip("no release archive")
	}
	directory := t.TempDir()
	writeSmokeSet(t, directory, []byte("not an archive"))
	full := string(read(t, filepath.Join(directory, "SHA256SUMS")))
	line := strings.SplitAfter(full, "\n")[index]
	filename := host.archiveName(testVersion) + ".tar.gz"
	for name, manifest := range map[string]string{
		"missing":   strings.Replace(full, line, "", 1),
		"malformed": full + "junk\n",
		"unsafe":    strings.Replace(full, filename, "./"+filename, 1),
		"duplicate": full + line,
		"wrong":     strings.Replace(full, line, strings.Repeat("0", 64)+line[64:], 1),
		"nul":       strings.Replace(full, line, line[:1]+"\x00"+line[1:], 1),
	} {
		t.Run(name, func(t *testing.T) {
			if err := os.WriteFile(filepath.Join(directory, "SHA256SUMS"), []byte(manifest), 0o644); err != nil {
				t.Fatal(err)
			}
			output, err := exec.Command("bash", "smoke.sh", directory, testTag, "commit").CombinedOutput()
			if err == nil || !strings.Contains(string(output), "smoke: invalid SHA256SUMS") {
				t.Fatalf("expected manifest refusal before tar, got %v: %s", err, output)
			}
		})
	}
}

// writeSmokeSet supplies all targets even when only the host archive is opened.
func writeSmokeSet(t *testing.T, directory string, content []byte) {
	t.Helper()
	var manifest strings.Builder
	for _, platform := range targets {
		filename := platform.archiveName(testVersion) + ".tar.gz"
		path := filepath.Join(directory, filename)
		if err := os.WriteFile(path, content, 0o644); err != nil {
			t.Fatal(err)
		}
		sum, _, err := checksum(path)
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&manifest, "%s  %s\n", sum, filename)
	}
	if err := os.WriteFile(filepath.Join(directory, "SHA256SUMS"), []byte(manifest.String()), 0o644); err != nil {
		t.Fatal(err)
	}
}

// roadmap: REL1-AC12
func TestSmokeRejectsMissingPlatformChecksum(t *testing.T) {
	host := target{runtime.GOOS, runtime.GOARCH}
	if !slices.Contains(targets, host) {
		t.Skip("no release archive")
	}
	directory := t.TempDir()
	writeSmokeSet(t, directory, []byte("not an archive"))
	path := filepath.Join(directory, "SHA256SUMS")
	lines := strings.SplitAfter(string(read(t, path)), "\n")
	for index, platform := range targets {
		if platform == host {
			continue
		}
		manifest := strings.Join(lines[:index], "") + strings.Join(lines[index+1:], "")
		if err := os.WriteFile(path, []byte(manifest), 0o644); err != nil {
			t.Fatal(err)
		}
		output, err := exec.Command("bash", "smoke.sh", directory, testTag, "commit").CombinedOutput()
		if err == nil || !strings.Contains(string(output), "smoke: invalid SHA256SUMS") {
			t.Fatalf("missing %v: expected refusal before tar, got %v: %s", platform, err, output)
		}
	}
}
