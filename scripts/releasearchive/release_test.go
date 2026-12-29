package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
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

const repoRoot = "../.."

func testSource() source {
	return source{root: repoRoot, commit: "0123456789abcdef0123456789abcdef01234567", time: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)}
}

// fakeBuild writes a small stand-in for the binary and fails for one target.
func fakeBuild(failing target) func(context.Context, buildRequest) error {
	return func(_ context.Context, req buildRequest) error {
		if req.target == failing {
			return errors.New("no compiler for this target")
		}
		return os.WriteFile(req.path, []byte("binary of "+req.target.String()), 0o600)
	}
}

func testRelease(failing target) release {
	return release{version: "0.1.0-alpha.1", source: testSource(), targets: releaseTargets(), build: fakeBuild(failing)}
}

func names(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

type member struct {
	header tar.Header
	data   []byte
}

func readArchive(t *testing.T, path string) []member {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	compressed, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	var members []member
	for archive := tar.NewReader(compressed); ; {
		header, err := archive.Next()
		if errors.Is(err, io.EOF) {
			return members
		}
		if err != nil {
			t.Fatal(err)
		}
		content, err := io.ReadAll(archive)
		if err != nil {
			t.Fatal(err)
		}
		members = append(members, member{header: *header, data: content})
	}
}

// roadmap: REL1-AC10
func TestReleaseWritesOneArchivePerTargetAndTheirChecksums(t *testing.T) {
	out := filepath.Join(t.TempDir(), "dist")
	if err := testRelease(target{}).write(context.Background(), out, io.Discard); err != nil {
		t.Fatal(err)
	}
	var archives []string
	var sums strings.Builder
	for _, platform := range []string{"darwin_amd64", "darwin_arm64", "linux_amd64", "linux_arm64"} {
		name := "tarmind_0.1.0-alpha.1_" + platform + ".tar.gz"
		data, err := os.ReadFile(filepath.Join(out, name))
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(data)
		sums.WriteString(hex.EncodeToString(sum[:]) + "  " + name + "\n")
		archives = append(archives, name)
	}
	if got, want := names(t, out), append([]string{"SHA256SUMS"}, archives...); !slices.Equal(got, want) {
		t.Fatalf("output = %v, want %v", got, want)
	}
	got, err := os.ReadFile(filepath.Join(out, "SHA256SUMS"))
	if err != nil || string(got) != sums.String() {
		t.Fatalf("SHA256SUMS = %q (%v), want %q", got, err, sums.String())
	}
}

// roadmap: REL1-AC10
func TestArchiveHoldsTheProgramAndLicensesWithFixedMetadata(t *testing.T) {
	out := t.TempDir()
	if err := testRelease(target{}).write(context.Background(), out, io.Discard); err != nil {
		t.Fatal(err)
	}
	const prefix = "tarmind_0.1.0-alpha.1_linux_amd64/"
	var got []string
	for _, m := range readArchive(t, filepath.Join(out, "tarmind_0.1.0-alpha.1_linux_amd64.tar.gz")) {
		name := strings.TrimPrefix(m.header.Name, prefix)
		got = append(got, name)
		wantMode := int64(0o644)
		if name == "tarmind" {
			wantMode = 0o755
		}
		h := m.header
		if h.Mode != wantMode || !h.ModTime.Equal(testSource().time) || h.Uid != 0 || h.Gid != 0 || h.Uname != "" || h.Gname != "" {
			t.Errorf("%s: mode %o time %v owner %d:%d %q:%q", name, h.Mode, h.ModTime, h.Uid, h.Gid, h.Uname, h.Gname)
		}
		if slices.Contains(licenseFiles, name) {
			want, err := os.ReadFile(filepath.Join(repoRoot, name))
			if err != nil || !bytes.Equal(m.data, want) {
				t.Errorf("%s differs from the repository's file (%v)", name, err)
			}
		}
		if name == "README.txt" && (!bytes.Contains(m.data, []byte("0.1.0-alpha.1 for linux/amd64")) || bytes.Contains(m.data, []byte("{{"))) {
			t.Errorf("README.txt is not filled in:\n%s", m.data)
		}
	}
	want := []string{"LICENSE", "NOTICE", "THIRD_PARTY_NOTICES", "README.txt", "tarmind"}
	if !slices.Equal(got, want) {
		t.Fatalf("archive = %v, want %v", got, want)
	}
}

// roadmap: REL1-AC12
func TestAFailedTargetLeavesNoOutput(t *testing.T) {
	parent := t.TempDir()
	err := testRelease(target{"linux", "amd64"}).write(context.Background(), filepath.Join(parent, "dist"), io.Discard)
	if err == nil || !strings.Contains(err.Error(), "linux/amd64") {
		t.Fatalf("error = %v, want one naming linux/amd64", err)
	}
	if left := names(t, parent); len(left) != 0 {
		t.Fatalf("left behind: %v", left)
	}
}

// roadmap: REL1-AC12
func TestANonEmptyOutputDirectoryIsRefusedAndKept(t *testing.T) {
	out := t.TempDir()
	if err := os.WriteFile(filepath.Join(out, "mine.txt"), []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	err := testRelease(target{}).write(context.Background(), out, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "not empty") {
		t.Fatalf("error = %v, want a refusal", err)
	}
	if got := names(t, out); !slices.Equal(got, []string{"mine.txt"}) {
		t.Fatalf("output directory = %v", got)
	}
}

// roadmap: REL1-AC12
func TestReleaseTagsAreStrictSemanticVersions(t *testing.T) {
	for tag, want := range map[string]string{
		"v0.1.0-alpha.1": "0.1.0-alpha.1", "v1.0.0": "1.0.0", "v2.3.4-rc.10": "2.3.4-rc.10", "v1.0.0-x-y.0a": "1.0.0-x-y.0a",
	} {
		if got, err := parseTag(tag); err != nil || got != want {
			t.Errorf("parseTag(%q) = %q, %v; want %q", tag, got, err, want)
		}
	}
	for _, tag := range []string{
		"", "0.1.0", "v1", "v1.0", "v01.0.0", "v1.0.0-", "v1.0.0-alpha..1", "v1.0.0-01", "v1.0.0+build",
		"v1.0.0\n", " v1.0.0", "v1.0.0 -X main.x=y", "v1.0.0;id", "v1.0.0/..", "vv1.0.0", "release-1",
	} {
		if got, err := parseTag(tag); err == nil {
			t.Errorf("parseTag(%q) = %q, want an error", tag, got)
		}
	}
}

// roadmap: REL1-AC12
func TestABadTagFailsBeforeTheCheckoutIsRead(t *testing.T) {
	err := run(context.Background(), []string{"-version", "v1", "-root", "does-not-exist"}, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "not a release tag") {
		t.Fatalf("error = %v, want the tag error", err)
	}
}

func gitIn(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_COMMITTER_DATE=2026-01-02T03:04:05+02:00")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v %s", args, err, out)
	}
}

// The build date is the commit's, so it does not change between two builds.
// roadmap: REL1-AC11
func TestSourceIsTheCommitOfACleanCheckout(t *testing.T) {
	dir := t.TempDir()
	gitIn(t, dir, "init", "-q")
	gitIn(t, dir, "commit", "-q", "--allow-empty", "-m", "first")
	got, err := readSource(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if want := time.Date(2026, 1, 2, 1, 4, 5, 0, time.UTC); !got.time.Equal(want) || got.time.Location() != time.UTC || len(got.commit) != 40 {
		t.Fatalf("source = %s %v, want a commit at %v", got.commit, got.time, want)
	}
	if err := os.WriteFile(filepath.Join(dir, "new.go"), []byte("package p"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readSource(context.Background(), dir); err == nil || !strings.Contains(err.Error(), "new.go") {
		t.Fatalf("error = %v, want a refusal naming new.go", err)
	}
}

// The real compiler, twice, with what a developer's shell might set differently.
// roadmap: REL1-AC11
func TestTwoBuildsOfOneCommitAreByteIdentical(t *testing.T) {
	other := target{"linux", "arm64"}
	rel := release{version: "1.2.3", source: testSource(), targets: []target{other}, build: goBuild}
	build := func() []byte {
		out := t.TempDir()
		if err := rel.write(context.Background(), out, io.Discard); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(filepath.Join(out, "tarmind_1.2.3_linux_arm64.tar.gz"))
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	first := build()
	t.Setenv("GOFLAGS", "-tags=somethingelse")
	t.Setenv("CGO_ENABLED", "1")
	if !bytes.Equal(first, build()) {
		t.Fatal("the two archives differ")
	}
}

// Builds the archive of this machine, extracts it and runs the smoke script.
// roadmap: REL1-AC15
func TestSmokeScriptPassesOnABuiltArchive(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("release archives exist for Linux and macOS")
	}
	out := t.TempDir()
	host := target{runtime.GOOS, runtime.GOARCH}
	rel := release{version: "1.2.3-rc.1", source: testSource(), targets: []target{host}, build: goBuild}
	if err := rel.write(context.Background(), out, io.Discard); err != nil {
		t.Fatal(err)
	}
	extracted := t.TempDir()
	name := "tarmind_1.2.3-rc.1_" + host.os + "_" + host.arch
	for _, m := range readArchive(t, filepath.Join(out, name+".tar.gz")) {
		path := filepath.Join(extracted, strings.TrimPrefix(m.header.Name, name+"/"))
		if err := os.WriteFile(path, m.data, os.FileMode(m.header.Mode)); err != nil {
			t.Fatal(err)
		}
	}
	smoke := filepath.Join(repoRoot, "scripts", "release-smoke.sh")
	if got, err := exec.Command("sh", smoke, extracted, "1.2.3-rc.1").CombinedOutput(); err != nil {
		t.Fatalf("smoke: %v\n%s", err, got)
	}
	if got, err := exec.Command("sh", smoke, extracted, "9.9.9").CombinedOutput(); err == nil {
		t.Fatalf("smoke accepted the wrong version:\n%s", got)
	}
}

// The compiler runs in the repository root; a relative output is still meant
// from the directory the command was started in.
// roadmap: REL1-AC10
func TestARelativeOutputIsResolvedFromTheStartingDirectory(t *testing.T) {
	root, err := filepath.Abs(repoRoot)
	if err != nil {
		t.Fatal(err)
	}
	start := t.TempDir()
	t.Chdir(start)
	src := testSource()
	src.root = root
	rel := release{version: "1.2.3", source: src, targets: []target{{"linux", "amd64"}}, build: goBuild}
	if err := rel.write(context.Background(), "dist", io.Discard); err != nil {
		t.Fatal(err)
	}
	if got := names(t, filepath.Join(start, "dist")); len(got) != 2 {
		t.Fatalf("output = %v, want one archive and SHA256SUMS", got)
	}
}
