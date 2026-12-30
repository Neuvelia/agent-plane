package archtest

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

const ciWorkflow = ".github/workflows/ci.yml"

// roadmap: REL1-AC22
func TestVulnerabilityCheckRunsInCI(t *testing.T) {
	ci := readWorkflow(t, ciWorkflow)
	for _, event := range []string{"push", "pull_request"} {
		if _, found := ci.On[event]; !found {
			t.Errorf("ci.yml does not run on %s", event)
		}
	}
	push := ci.On["push"]
	var trigger struct {
		Branches []string `yaml:"branches"`
	}
	if err := push.Decode(&trigger); err != nil || !slices.Equal(trigger.Branches, []string{"main"}) {
		t.Errorf("push branches = %q (%v), want main", trigger.Branches, err)
	}
	// Without the output or `needs`, the condition is false and the job is
	// skipped, which reads as passed.
	if got := ci.Jobs["detect"].Outputs["vuln"]; got != "${{ steps.lanes.outputs.vuln }}" {
		t.Errorf("detect output vuln = %q", got)
	}
	job := ci.Jobs["vuln"]
	if job.Needs.Value != "detect" {
		t.Errorf("job vuln needs %q, want detect", job.Needs.Value)
	}
	const condition = "${{ !cancelled() && (needs.detect.result == 'failure' || needs.detect.outputs.vuln == 'true') }}"
	if job.If != condition || !job.ContinueOnError.IsZero() {
		t.Errorf("job vuln: if = %q, want %q and no continue-on-error", job.If, condition)
	}
	runs := slices.ContainsFunc(job.Steps, func(step workflowStep) bool {
		return step.Run == "make vuln" && step.If == "" && step.ContinueOnError.IsZero()
	})
	if !runs {
		t.Error("job vuln has no step that runs `make vuln` and can fail the job")
	}
}

// The lane script of the detect job runs with a stand-in for git that lists the
// changed paths.
// roadmap: REL1-AC22
func TestVulnerabilityLaneFollowsWhatTheCheckReads(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the detect job runs on Linux")
	}
	script := laneScript(t)
	for path, want := range map[string]bool{
		"go.mod":                              true,
		"go.sum":                              true,
		"internal/api/server.go":              true,
		"desktop/package.json":                true,
		"desktop/package-lock.json":           true,
		"Makefile":                            true,
		".github/workflows/ci.yml":            true,
		"desktop/src/App.tsx":                 false,
		"docs/release.md":                     false,
		"docs/roadmap/features.yaml":          false,
		"desktop/test/fixtures/run/log.jsonl": false,
	} {
		if got := vulnLane(t, script, "pull_request", path); got != want {
			t.Errorf("a pull request that changes %s: vuln = %t, want %t", path, got, want)
		}
	}
	if !vulnLane(t, script, "push", "docs/release.md") {
		t.Error("a push to main must run the check")
	}
}

func laneScript(t *testing.T) string {
	t.Helper()
	for _, step := range readWorkflow(t, ciWorkflow).Jobs["detect"].Steps {
		if step.ID == "lanes" {
			return step.Run
		}
	}
	t.Fatal("the detect job has no step `lanes`")
	return ""
}

func vulnLane(t *testing.T, script, event, changed string) bool {
	t.Helper()
	dir := t.TempDir()
	output := filepath.Join(dir, "output")
	git := "#!/bin/sh\nprintf '%s\\n' \"$CHANGED\"\n"
	if err := os.WriteFile(filepath.Join(dir, "git"), []byte(git), 0o755); err != nil {
		t.Fatal(err)
	}
	step := exec.Command("bash", "--noprofile", "--norc", "-eo", "pipefail", "-c", script)
	step.Env = append(os.Environ(), "PATH="+dir+string(os.PathListSeparator)+os.Getenv("PATH"),
		"CHANGED="+changed, "EVENT_NAME="+event, "GITHUB_OUTPUT="+output)
	if log, err := step.CombinedOutput(); err != nil {
		t.Fatalf("lane script: %v\n%s", err, log)
	}
	lanes, err := os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	return slices.Contains(strings.Split(string(lanes), "\n"), "vuln=true")
}
