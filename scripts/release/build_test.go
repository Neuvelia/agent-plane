package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"debug/buildinfo"
	"debug/elf"
	"debug/macho"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

const (
	testTag     = "v0.1.0-alpha.1"
	testVersion = version("0.1.0-alpha.1")
	commitEpoch = 1700000000
	commitDate  = "2023-11-14T22:13:20Z"
)

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	date := fmt.Sprintf("%d +0530", commitEpoch)
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_DATE="+date, "GIT_COMMITTER_DATE="+date)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, output)
	}
	return strings.TrimSpace(string(output))
}

// checkout commits the sources that a release needs in a new repository, always
// as the same commit, and returns its directory and commit ID.
func checkout(t *testing.T, name string) (dir, commit string) {
	t.Helper()
	for _, variable := range []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE"} { // set inside a Git hook
		if value, found := os.LookupEnv(variable); found {
			_ = os.Unsetenv(variable)
			t.Cleanup(func() { _ = os.Setenv(variable, value) })
		}
	}
	t.Setenv("SOURCE_DATE_EPOCH", "")
	root := filepath.Join("..", "..")
	dir = filepath.Join(t.TempDir(), name)
	for _, directory := range []string{"cmd", "internal", "scripts"} {
		if err := os.CopyFS(filepath.Join(dir, directory), os.DirFS(filepath.Join(root, directory))); err != nil {
			t.Fatal(err)
		}
	}
	for _, file := range append([]string{"go.mod", "go.sum"}, legalFiles...) {
		content, err := os.ReadFile(filepath.Join(root, file))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, file), content, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git(t, dir, "init", "-q")
	git(t, dir, "config", "core.autocrlf", "false")
	git(t, dir, "add", "-A")
	git(t, dir, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "-c", "commit.gpgsign=false", "commit", "-qm", "release")
	return dir, git(t, dir, "rev-parse", "HEAD")
}

type member struct {
	mode    int64
	content []byte
}

// readArchive returns the members by name and fails for an owner, time or order
// that would differ on another machine.
func readArchive(t *testing.T, path string) map[string]member {
	t.Helper()
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	compressed, err := gzip.NewReader(file)
	if err != nil {
		t.Fatal(err)
	}
	if !compressed.ModTime.IsZero() || compressed.Name != "" {
		t.Errorf("the gzip header holds time %v and name %q", compressed.ModTime, compressed.Name)
	}
	members := map[string]member{}
	for archive := tar.NewReader(compressed); ; {
		header, err := archive.Next()
		if errors.Is(err, io.EOF) {
			return members
		}
		if err != nil {
			t.Fatal(err)
		}
		if header.Uid != 0 || header.Gid != 0 || header.Uname != "" || header.Gname != "" || !header.ModTime.Equal(time.Unix(commitEpoch, 0)) {
			t.Errorf("%s: owner %d:%d (%q, %q), time %v", header.Name, header.Uid, header.Gid, header.Uname, header.Gname, header.ModTime)
		}
		content, err := io.ReadAll(archive)
		if err != nil {
			t.Fatal(err)
		}
		members[header.Name] = member{mode: header.Mode, content: content}
	}
}

// roadmap: REL1-AC12
// roadmap: REL1-AC13
func TestReleaseBuild(t *testing.T) {
	first, commit := checkout(t, "first")
	dist := filepath.Join(t.TempDir(), "dist")
	var report bytes.Buffer
	if err := build(&report, first, testVersion, dist); err != nil {
		t.Fatal(err)
	}

	t.Run("one archive per platform and checksums for all", func(t *testing.T) { checkFiles(t, dist, report.String()) })
	for _, platform := range targets {
		t.Run(platform.os+"-"+platform.arch, func(t *testing.T) { checkArchive(t, first, dist, platform) })
	}
	t.Run("the same bytes from another directory and environment", func(t *testing.T) {
		second, _ := checkout(t, filepath.Join("elsewhere", "second"))
		git(t, second, "tag", "v9.9.9") // the go command would stamp this version
		t.Setenv("GOFLAGS", "-tags=other")
		t.Setenv("GOAMD64", "v3")
		t.Setenv("CGO_ENABLED", "1")
		again := filepath.Join(t.TempDir(), "again")
		if err := build(io.Discard, second, testVersion, again); err != nil {
			t.Fatal(err)
		}
		compareDirectories(t, dist, again)
	})
	t.Run("smoke", func(t *testing.T) { runSmoke(t, first, dist, commit) })
}

func checkFiles(t *testing.T, dist, report string) {
	want := []string{
		"SHA256SUMS",
		"tarmind-0.1.0-alpha.1-darwin-amd64.tar.gz",
		"tarmind-0.1.0-alpha.1-darwin-arm64.tar.gz",
		"tarmind-0.1.0-alpha.1-linux-amd64.tar.gz",
		"tarmind-0.1.0-alpha.1-linux-arm64.tar.gz",
	}
	entries, err := os.ReadDir(dist)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	if !slices.Equal(names, want) {
		t.Fatalf("files = %q, want %q", names, want)
	}
	var sums strings.Builder
	for _, name := range want[1:] {
		content := read(t, filepath.Join(dist, name))
		fmt.Fprintf(&sums, "%x  %s\n", sha256.Sum256(content), name)
		if line := fmt.Sprintf("%s %d bytes sha256:%x\n", name, len(content), sha256.Sum256(content)); !strings.Contains(report, line) {
			t.Errorf("the report lacks %q", line)
		}
	}
	if got := string(read(t, filepath.Join(dist, "SHA256SUMS"))); got != sums.String() {
		t.Errorf("SHA256SUMS = %q, want %q", got, sums.String())
	}
}

func checkArchive(t *testing.T, source, dist string, platform target) {
	name := platform.archiveName(testVersion)
	members := readArchive(t, filepath.Join(dist, name+".tar.gz"))
	modes := map[string]int64{
		name + "/": 0o755, name + "/tarmind": 0o755, name + "/README": 0o644,
		name + "/LICENSE": 0o644, name + "/NOTICE": 0o644, name + "/THIRD_PARTY_NOTICES": 0o644,
	}
	for path, mode := range modes {
		if got, found := members[path]; !found || got.mode != mode {
			t.Errorf("%s: found = %t, mode %o, want %o", path, found, got.mode, mode)
		}
	}
	if len(members) != len(modes) {
		t.Errorf("the archive has %d members, want %d", len(members), len(modes))
	}
	for _, legal := range legalFiles {
		if !bytes.Equal(members[name+"/"+legal].content, read(t, filepath.Join(source, legal))) {
			t.Errorf("%s differs from the repository", legal)
		}
	}
	readme := string(members[name+"/README"].content)
	for _, text := range []string{string(testVersion), "not a sandbox", "--resumable", "isolation: worktree", "source-available, not open source"} {
		if !strings.Contains(readme, text) {
			t.Errorf("README lacks %q", text)
		}
	}
	if gatekeeper := strings.Contains(readme, "quarantine"); gatekeeper != (platform.os == "darwin") {
		t.Errorf("README explains Gatekeeper: %t", gatekeeper)
	}
	checkBinary(t, members[name+"/tarmind"].content, platform)
}

func checkBinary(t *testing.T, content []byte, platform target) {
	info, err := buildinfo.Read(bytes.NewReader(content))
	if err != nil {
		t.Fatal(err)
	}
	settings := map[string]string{}
	for _, setting := range info.Settings {
		settings[setting.Key] = setting.Value
	}
	if settings["GOOS"] != platform.os || settings["GOARCH"] != platform.arch || settings["CGO_ENABLED"] != "0" || settings["-trimpath"] != "true" {
		t.Errorf("built with %v", settings)
	}
	if platform.os == "darwin" {
		if _, err := macho.NewFile(bytes.NewReader(content)); err != nil {
			t.Errorf("not a macOS binary: %v", err)
		}
		return
	}
	binary, err := elf.NewFile(bytes.NewReader(content))
	if err != nil {
		t.Fatalf("not a Linux binary: %v", err)
	}
	for _, segment := range binary.Progs {
		if segment.Type == elf.PT_INTERP || segment.Type == elf.PT_DYNAMIC {
			t.Errorf("not static: it has a %v segment", segment.Type)
		}
	}
}

func compareDirectories(t *testing.T, first, second string) {
	entries, err := os.ReadDir(first)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if !bytes.Equal(read(t, filepath.Join(first, entry.Name())), read(t, filepath.Join(second, entry.Name()))) {
			t.Errorf("%s differs between two builds of the same commit", entry.Name())
		}
	}
}

// runSmoke runs the script that release.yml runs on every platform, and shows
// that it notices a wrong checksum, version, commit or date.
func runSmoke(t *testing.T, source, dist, commit string) {
	if !slices.Contains(targets, target{runtime.GOOS, runtime.GOARCH}) {
		t.Skipf("no archive for %s/%s", runtime.GOOS, runtime.GOARCH)
	}
	smoke := func(dist, tag, commit string) (string, error) {
		output, err := exec.Command("bash", filepath.Join(source, "scripts", "release", "smoke.sh"), dist, tag, commit).CombinedOutput()
		return string(output), err
	}
	output, err := smoke(dist, testTag, commit)
	if err != nil {
		t.Fatalf("smoke: %v: %s", err, output)
	}
	if !strings.Contains(output, "0.1.0-alpha.1\ncommit: "+commit+"\ndate: "+commitDate+"\n") {
		t.Errorf("the archive's version output is missing: %s", output)
	}
	if output, err := smoke(dist, testTag, strings.Repeat("0", 40)); err == nil {
		t.Errorf("another commit passed: %s", output)
	}
	wrongDate := exec.Command("bash", "smoke.sh", dist, testTag, commit, "2023-11-14T22:13:21Z")
	if output, err := wrongDate.CombinedOutput(); err == nil || !bytes.Contains(output, []byte("smoke: version, commit and date")) {
		t.Errorf("wrong date should fail the stamp check: %v: %s", err, output)
	}
	damaged := t.TempDir()
	if err := os.CopyFS(damaged, os.DirFS(dist)); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(damaged, targets[0].archiveName(testVersion)+".tar.gz")
	if err := os.WriteFile(archive, append(read(t, archive), 0), 0o644); err != nil {
		t.Fatal(err)
	}
	if output, err := smoke(damaged, testTag, commit); err == nil {
		t.Errorf("a damaged archive passed: %s", output)
	}
}

// roadmap: REL1-AC13
func TestSourcesThatNobodyCanRebuildAreRefused(t *testing.T) {
	dir, _ := checkout(t, "changed")
	refused := func(name, reason string) {
		t.Helper()
		output := filepath.Join(t.TempDir(), "dist")
		if err := build(io.Discard, dir, testVersion, output); err == nil || !strings.Contains(err.Error(), reason) {
			t.Errorf("%s: error = %v, want %q", name, err, reason)
		}
		if _, err := os.Stat(output); !os.IsNotExist(err) {
			t.Errorf("%s: the output directory was touched: %v", name, err)
		}
	}
	extra := filepath.Join(dir, "cmd", "tarmind", "extra.go")
	if err := os.WriteFile(extra, []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	refused("changed work tree", "changed, staged or untracked")
	if err := os.RemoveAll(filepath.Join(dir, ".git")); err != nil {
		t.Fatal(err)
	}
	refused("unpacked sources", "Git checkout")
}

func TestEarlierOutputIsNotMixedWithTheRelease(t *testing.T) {
	output := t.TempDir()
	if err := os.WriteFile(filepath.Join(output, "old.tar.gz"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := prepareOutput(output); err == nil || !strings.Contains(err.Error(), "not empty") {
		t.Errorf("error = %v, want a refused directory", err)
	}
}

func TestNotesStateTheLimitsAndEveryFile(t *testing.T) {
	var notes bytes.Buffer
	if err := run(&notes, []string{"notes", testTag}); err != nil {
		t.Fatal(err)
	}
	want := []string{"pre-release for testing", "SHA256SUMS", "not a sandbox", "not signed", "--resumable", "isolation: worktree", "Linux and macOS",
		"--repo Neuvelia/agent-plane --signer-workflow Neuvelia/agent-plane/.github/workflows/release.yml"}
	for _, platform := range targets {
		want = append(want, "`"+platform.archiveName(testVersion)+".tar.gz`")
	}
	for _, text := range want {
		if !strings.Contains(notes.String(), text) {
			t.Errorf("the notes lack %q", text)
		}
	}
	notes.Reset()
	if err := run(&notes, []string{"notes", "v1.0.0"}); err != nil || strings.Contains(notes.String(), "pre-release") {
		t.Errorf("notes of a full release: error %v, text %q", err, notes.String())
	}
}

func read(t *testing.T, path string) []byte {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return content
}
