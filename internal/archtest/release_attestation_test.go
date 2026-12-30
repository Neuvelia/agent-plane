package archtest

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

// roadmap: REL1-AC15
func TestReleaseChecksEveryAttestedFile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("workflow runs on Linux")
	}
	for _, step := range readWorkflow(t, releaseWorkflow).Jobs["attest"].Steps {
		if step.ID != "verify" {
			continue
		}
		for _, fail := range []string{"", "SHA256SUMS", "archive.tar.gz"} {
			calls, err := verifyRelease(t, step.Run, fail)
			if (err == nil) != (fail == "") {
				t.Fatalf("failure at %q: %v, calls %q", fail, err, calls)
			}
			const flags = " --bundle proof --repo org/project --signer-workflow org/project/.github/workflows/release.yml --source-ref refs/tags/v1.0.0 --source-digest commit\n"
			want := "attestation verify release/files/SHA256SUMS" + flags
			if fail != "SHA256SUMS" {
				want += "attestation verify release/files/archive.tar.gz" + flags
			}
			if calls != want {
				t.Fatalf("got %q, want %q", calls, want)
			}
		}
		return
	}
	t.Fatal("missing verification step")
}

func verifyRelease(t *testing.T, script, fail string) (string, error) {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "release", "files"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"release/files/SHA256SUMS", "release/files/archive.tar.gz", "proof"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("fixture"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	const fake = `#!/bin/bash
echo "$*"
[[ "$3" != "release/files/$FAIL" ]]
`
	if err := os.WriteFile(filepath.Join(dir, "gh"), []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}
	command := exec.Command("bash", "--noprofile", "--norc", "-eo", "pipefail", "-c", script)
	command.Dir = dir
	command.Env = []string{"PATH=" + dir + ":/usr/bin:/bin", "LC_ALL=C", "FAIL=" + fail, "BUNDLE=proof", "GITHUB_REPOSITORY=org/project", "GITHUB_REF=refs/tags/v1.0.0", "GITHUB_SHA=commit"}
	output, err := command.CombinedOutput()
	return string(output), err
}
