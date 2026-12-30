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
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" || runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64" {
		t.Skip("no release archive")
	}
	directory := t.TempDir()
	host := target{os: runtime.GOOS, arch: runtime.GOARCH}.archiveName(testVersion) + ".tar.gz"
	other := "tarmind-" + string(testVersion) + "-linux-arm64.tar.gz"
	if host == other {
		other = "tarmind-" + string(testVersion) + "-darwin-amd64.tar.gz"
	}
	content := []byte("not an archive")
	for _, name := range []string{host, other} {
		if err := os.WriteFile(filepath.Join(directory, name), content, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	sum, _, err := checksum(filepath.Join(directory, host))
	if err != nil {
		t.Fatal(err)
	}
	line := fmt.Sprintf("%s  %s\n", sum, host)
	for name, manifest := range map[string]string{
		"missing":   strings.ReplaceAll(line, host, other),
		"malformed": line + "junk\n",
		"unsafe":    line + strings.ReplaceAll(line, host, "./"+other),
		"duplicate": line + line,
		"wrong":     strings.Repeat("0", 64) + line[64:],
		"nul":       line[:1] + "\x00" + line[1:],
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
