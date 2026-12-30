package archtest

import (
	"crypto/sha256"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

const releaseWorkflow = ".github/workflows/release.yml"

type workflow struct {
	On          map[string]yaml.Node   `yaml:"on"`
	Permissions yaml.Node              `yaml:"permissions"`
	Jobs        map[string]workflowJob `yaml:"jobs"`
}

type workflowJob struct {
	Outputs         map[string]string `yaml:"outputs"`
	If              string            `yaml:"if"`
	Needs           yaml.Node         `yaml:"needs"`
	Uses            string            `yaml:"uses"`
	Permissions     yaml.Node         `yaml:"permissions"`
	ContinueOnError yaml.Node         `yaml:"continue-on-error"`
	Steps           []workflowStep    `yaml:"steps"`
}

type workflowStep struct {
	ID              string            `yaml:"id"`
	If              string            `yaml:"if"`
	Uses            string            `yaml:"uses"`
	Run             string            `yaml:"run"`
	Shell           string            `yaml:"shell"`
	Env             map[string]string `yaml:"env"`
	ContinueOnError yaml.Node         `yaml:"continue-on-error"`
	With            map[string]any    `yaml:"with"`
}

func readWorkflow(t *testing.T, path string) workflow {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(repoRoot(t), path))
	if err != nil {
		t.Fatal(err)
	}
	var parsed workflow
	decodeYAML(t, content, &parsed)
	return parsed
}

func decodeYAML(t *testing.T, content []byte, into any) {
	t.Helper()
	if err := yaml.Unmarshal(content, into); err != nil {
		t.Fatal(err)
	}
}

// permissionsOf returns nil for permissions that are not written as a map, such
// as `write-all` or an absent key, which takes the repository's default.
func permissionsOf(t *testing.T, node yaml.Node) map[string]string {
	t.Helper()
	if node.Kind != yaml.MappingNode {
		return nil
	}
	permissions := map[string]string{}
	if err := node.Decode(&permissions); err != nil {
		t.Fatal(err)
	}
	return permissions
}

// The workflow never runs before a tag, so these tests are its only check. The
// jobs with write permissions run no code of the repository, and the smoke job is
// the evidence that the archives run: they are pinned as a whole, with everything
// outside the jobs. Change release.yml and these lines together. The draft script
// is pinned by its hash; TestOnlyADraftIsCreatedAndAFailedOneIsDeleted runs it.
const pinnedWorkflow = `
name: release
on:
  push:
    tags: ['v*']
permissions:
  contents: read
concurrency:
  group: release-${{ github.ref }}
  cancel-in-progress: false
jobs:
  smoke:
    name: smoke (${{ matrix.runner }})
    needs: build
    runs-on: ${{ matrix.runner }}
    timeout-minutes: 10
    strategy:
      matrix:
        runner: [ubuntu-latest, ubuntu-24.04-arm, macos-latest, macos-15-intel]
    steps:
      - uses: actions/checkout
        with: {persist-credentials: false}
      - uses: actions/download-artifact
        with: {name: release, path: "${{ runner.temp }}/release"}
      - name: Run the archive of this platform
        shell: bash
        env: {TAG: "${{ github.ref_name }}"}
        run: scripts/release/smoke.sh "$RUNNER_TEMP/release/files" "$TAG" "$(git rev-parse HEAD)"
  attest:
    name: attest provenance
    needs: smoke
    runs-on: ubuntu-latest
    timeout-minutes: 10
    permissions: {id-token: write, attestations: write}
    steps:
      - uses: actions/download-artifact
        with: {name: release, path: release}
      - id: provenance
        uses: actions/attest
        with: {subject-path: release/files/*}
      - name: Verify the generated provenance for every release file
        id: verify
        shell: bash
        env:
          GH_TOKEN: ${{ github.token }}
          BUNDLE: ${{ steps.provenance.outputs.bundle-path }}
        run: sha256:e7e7bba07b864a0693e0ad4e897729fd1d4a98375a435c89acf2c708dc8320b7
  release:
    name: create the draft
    needs: [build, attest]
    runs-on: ubuntu-latest
    timeout-minutes: 10
    permissions: {contents: write}
    steps:
      - uses: actions/download-artifact
        with: {name: release, path: release}
      - name: Create the draft release
        id: draft
        shell: bash
        env:
          GH_TOKEN: ${{ github.token }}
          GH_REPO: ${{ github.repository }}
          TAG: ${{ github.ref_name }}
          PRERELEASE: ${{ needs.build.outputs.prerelease }}
        run: sha256:72027f397c1e936830b4eaa5f311ffa57aeb02493c51839b62fc40a97e4375ba
`

// roadmap: REL1-AC14
func TestWriteJobsAndSmokeTestArePinned(t *testing.T) {
	content, err := os.ReadFile(filepath.Join(repoRoot(t), releaseWorkflow))
	if err != nil {
		t.Fatal(err)
	}
	var got, want map[string]any
	decodeYAML(t, content, &got)
	decodeYAML(t, []byte(pinnedWorkflow), &want)
	jobs, _ := got["jobs"].(map[string]any)
	delete(jobs, "build")
	unpin(jobs)
	if !reflect.DeepEqual(got, want) {
		text, err := yaml.Marshal(got)
		if err != nil {
			t.Fatal(err)
		}
		t.Errorf("release.yml differs from pinnedWorkflow outside the build job; read the change, then update both:\n%s", text)
	}
}

// unpin drops the commit of every action, which actionpins_test.go holds, and
// replaces the verification and draft scripts by their hashes.
func unpin(jobs map[string]any) {
	for _, job := range jobs {
		fields, _ := job.(map[string]any)
		steps, _ := fields["steps"].([]any)
		for _, entry := range steps {
			step, _ := entry.(map[string]any)
			if uses, ok := step["uses"].(string); ok {
				step["uses"], _, _ = strings.Cut(uses, "@")
			}
			if step["id"] == "draft" || step["id"] == "verify" {
				step["run"] = fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(fmt.Sprint(step["run"]))))
			}
		}
	}
}

// The second build with an empty cache is what shows that the archives can be
// built again from the commit, so the step must end in the comparison.
// roadmap: REL1-AC14
func TestReleaseBuildsTwiceAndCompares(t *testing.T) {
	const (
		again   = `go run ./scripts/release build "$TAG" "$RUNNER_TEMP/second"`
		compare = `diff -r "$RUNNER_TEMP/release/files" "$RUNNER_TEMP/second"`
	)
	for _, step := range readWorkflow(t, releaseWorkflow).Jobs["build"].Steps {
		if strings.TrimSpace(step.Run) == again+"\n"+compare && step.Env["GOCACHE"] == "${{ runner.temp }}/second-cache" {
			return
		}
	}
	t.Errorf("no step of the build job runs %q with an empty cache and then %q", again, compare)
}

// roadmap: REL1-AC14
func TestReleaseStartsOnlyOnAVersionTag(t *testing.T) {
	release := readWorkflow(t, releaseWorkflow)
	push, found := release.On["push"]
	if !found || len(release.On) != 1 {
		t.Fatalf("triggers = %v, want only push", slices.Collect(maps.Keys(release.On)))
	}
	var filters map[string][]string
	if err := push.Decode(&filters); err != nil {
		t.Fatal(err)
	}
	if len(filters) != 1 || !slices.Equal(filters["tags"], []string{"v*"}) {
		t.Errorf("push filters = %v, want only tags: ['v*']", filters)
	}
}

// roadmap: REL1-AC14
func TestReleasePermissionsAreOnTheNarrowestJob(t *testing.T) {
	release := readWorkflow(t, releaseWorkflow)
	if got := permissionsOf(t, release.Permissions); !maps.Equal(got, map[string]string{"contents": "read"}) {
		t.Errorf("default permissions = %v, want only contents: read", got)
	}
	want := map[string]map[string]string{
		"attest":  {"id-token": "write", "attestations": "write"},
		"release": {"contents": "write"},
	}
	for name, job := range release.Jobs {
		if job.Permissions.IsZero() && want[name] == nil {
			continue
		}
		if got := permissionsOf(t, job.Permissions); !maps.Equal(got, want[name]) {
			t.Errorf("job %s: permissions = %v, want %v", name, got, want[name])
		}
	}
	for name := range want {
		if _, found := release.Jobs[name]; !found {
			t.Errorf("there is no job %s", name)
		}
		for _, step := range release.Jobs[name].Steps {
			if strings.HasPrefix(step.Uses, "actions/checkout@") {
				t.Errorf("job %s has write permissions and checks out the repository", name)
			}
		}
	}
}

// A second workflow with `contents: write` could publish without the checks of
// the release workflow.
// roadmap: REL1-AC14
func TestNoOtherWorkflowWritesContents(t *testing.T) {
	root := repoRoot(t)
	for _, path := range workflowFiles(t, root) {
		path = filepath.ToSlash(path)
		if path == releaseWorkflow || !strings.HasPrefix(path, ".github/workflows/") {
			continue
		}
		other := readWorkflow(t, path)
		defaults := permissionsOf(t, other.Permissions)
		if defaults == nil {
			t.Errorf("%s: write the default permissions as a map", path)
		}
		for scope, access := range defaults {
			if access != "read" && access != "none" {
				t.Errorf("%s: default permission %s: %s; give it to the one job that needs it", path, scope, access)
			}
		}
		for name, job := range other.Jobs {
			if permissions := permissionsOf(t, job.Permissions); !job.Permissions.IsZero() && (permissions == nil || permissions["contents"] == "write") {
				t.Errorf("%s: job %s may write contents", path, name)
			}
		}
	}
}

// roadmap: REL1-AC14
func TestOneFailureStopsTheRelease(t *testing.T) {
	release := readWorkflow(t, releaseWorkflow)
	want := map[string][]string{"build": nil, "smoke": {"build"}, "attest": {"smoke"}, "release": {"build", "attest"}}
	if len(release.Jobs) != len(want) {
		t.Errorf("jobs = %v; a new job must be needed by attest or release", slices.Collect(maps.Keys(release.Jobs)))
	}
	for name, job := range release.Jobs {
		if got := needs(t, job.Needs); !slices.Equal(got, want[name]) {
			t.Errorf("job %s needs %v, want %v", name, got, want[name])
		}
		if job.If != "" || !job.ContinueOnError.IsZero() || job.Uses != "" {
			t.Errorf("job %s: `if`, `continue-on-error` and reusable workflows can hide a failure", name)
		}
		for i, step := range job.Steps {
			if step.If != "" || !step.ContinueOnError.IsZero() {
				t.Errorf("job %s, step %d: `if` and `continue-on-error` can hide a failure", name, i+1)
			}
		}
	}
}

func needs(t *testing.T, node yaml.Node) []string {
	t.Helper()
	switch node.Kind {
	case 0:
		return nil
	case yaml.ScalarNode:
		return []string{node.Value}
	}
	var names []string
	if err := node.Decode(&names); err != nil {
		t.Fatal(err)
	}
	return names
}

// roadmap: REL1-AC14
func TestReleaseScriptsTakeNoExpressions(t *testing.T) {
	release := readWorkflow(t, releaseWorkflow)
	checkedTag, built := false, false
	for name, job := range release.Jobs {
		for i, step := range job.Steps {
			if strings.Contains(step.Run, "${{") {
				t.Errorf("job %s, step %d: pass the value through env, not into the script", name, i+1)
			}
			if step.Run != "" && step.Shell != "bash" {
				t.Errorf("job %s, step %d: without `shell: bash` a pipeline hides the failure of its first command", name, i+1)
			}
			if strings.HasPrefix(step.Uses, "actions/checkout@") && step.With["persist-credentials"] != false {
				t.Errorf("job %s: checkout must not leave the token in the work tree", name)
			}
			if strings.HasPrefix(step.Uses, "actions/setup-go@") && step.With["cache"] != false {
				t.Errorf("job %s: a release must not use a shared build cache", name)
			}
		}
	}
	for _, step := range release.Jobs["build"].Steps {
		checkedTag = checkedTag || strings.Contains(step.Run, "release check-tag ")
		if strings.Contains(step.Run, "release build ") {
			built = true
			if !checkedTag {
				t.Error("the build starts before the tag is checked")
			}
		}
	}
	if !built {
		t.Error("the build job builds nothing")
	}
}

// draftScript allows only the pinned provenance verification to use gh outside the draft.
func draftScript(t *testing.T) string {
	t.Helper()
	var scripts []string
	for name, job := range readWorkflow(t, releaseWorkflow).Jobs {
		for _, step := range job.Steps {
			if name == "attest" && step.ID == "verify" {
				continue
			}
			if strings.Contains(step.Run, "gh ") {
				if name != "release" || step.ID != "draft" {
					t.Errorf("job %s calls gh outside the draft step", name)
				}
				scripts = append(scripts, step.Run)
			}
		}
	}
	if len(scripts) != 1 {
		t.Fatalf("%d steps call gh, want 1", len(scripts))
	}
	return scripts[0]
}

// fakeGH records its arguments, one call per line, and answers as the test says.
const fakeGH = `#!/usr/bin/env bash
printf '%s\n' "$*" >> "$GH_LOG"
case "$1 $2" in
  "release list") printf '%b' "$GH_EXISTING"; exit "$GH_LIST_STATUS" ;;
  "release create") exit "$GH_CREATE_STATUS" ;;
esac
`

type draftCase struct {
	prerelease, existing     string
	listStatus, createStatus string
	damaged                  bool
}

// runDraftStep runs the real script of the draft step with a stand-in for gh and
// returns the calls it made.
func runDraftStep(t *testing.T, script string, test draftCase) ([]string, error) {
	t.Helper()
	dir := t.TempDir()
	log := filepath.Join(dir, "gh.log")
	write := func(path, content string, mode os.FileMode) {
		path = filepath.Join(dir, path)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), mode); err != nil {
			t.Fatal(err)
		}
	}
	write("bin/gh", fakeGH, 0o755)
	write("release/notes.md", "notes", 0o644)
	content := "archive"
	if test.damaged {
		content = "damaged"
	}
	write("release/files/a.tar.gz", content, 0o644)
	write("release/files/SHA256SUMS", fmt.Sprintf("%x  a.tar.gz\n", sha256.Sum256([]byte("archive"))), 0o644)
	step := exec.Command("bash", "--noprofile", "--norc", "-eo", "pipefail", "-c", script)
	step.Dir = dir
	step.Env = append(os.Environ(), "PATH="+filepath.Join(dir, "bin")+string(os.PathListSeparator)+os.Getenv("PATH"),
		"GH_LOG="+log, "GH_EXISTING="+test.existing, "GH_LIST_STATUS="+test.listStatus, "GH_CREATE_STATUS="+test.createStatus,
		"TAG=v0.1.0-alpha.1", "PRERELEASE="+test.prerelease)
	output, stepErr := step.CombinedOutput()
	t.Logf("%s", output)
	calls, err := os.ReadFile(log)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(calls)), "\n"), stepErr
}

// roadmap: REL1-AC14
func TestOnlyADraftIsCreatedAndAFailedOneIsDeleted(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the release job runs on Linux")
	}
	script := draftScript(t)
	const (
		list      = "release list --limit 1000 --json tagName --jq .[].tagName"
		arguments = "release create v0.1.0-alpha.1 --draft --verify-tag --title Tarmind 0.1.0-alpha.1 --notes-file release/notes.md"
		files     = " release/files/SHA256SUMS release/files/a.tar.gz"
		remove    = "release delete v0.1.0-alpha.1 --yes"
	)
	for name, test := range map[string]struct {
		draftCase
		calls []string
		ok    bool
	}{
		"pre-release":       {draftCase{"true", "", "0", "0", false}, []string{list, arguments + " --prerelease" + files}, true},
		"full release":      {draftCase{"false", `v0.1.0\n`, "0", "0", false}, []string{list, arguments + files}, true},
		"failed upload":     {draftCase{"true", "", "0", "1", false}, []string{list, arguments + " --prerelease" + files, remove}, false},
		"existing release":  {draftCase{"true", `v0.2.0\nv0.1.0-alpha.1\n`, "0", "0", false}, []string{list}, false},
		"list failed":       {draftCase{"true", "", "1", "0", false}, []string{list}, false},
		"unknown kind":      {draftCase{"", "", "0", "0", false}, []string{list}, false},
		"damaged checksums": {draftCase{"true", "", "0", "0", true}, []string{""}, false},
	} {
		t.Run(name, func(t *testing.T) {
			calls, err := runDraftStep(t, script, test.draftCase)
			if !slices.Equal(calls, test.calls) {
				t.Errorf("gh calls = %q, want %q", calls, test.calls)
			}
			if ok := err == nil; ok != test.ok {
				t.Errorf("error = %v, want success %t", err, test.ok)
			}
		})
	}
}
