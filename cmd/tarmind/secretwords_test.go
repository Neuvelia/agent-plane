package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/app/permissions"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/testenv"
)

const (
	wordsNotSearched  = "writer gate secret_in_workspace: not searched for secrets (secret_scan_unobserved)"
	wordsPartSearched = "writer gate secret_in_workspace: searched in part (secret_scan_incomplete)"
)

// A secret search that was not done, or was done in part, is green in the event
// because only a finding is red. `run`, `runs show` and the exports say what it
// was (ADR-0029, "secrets on Windows", S5).
//
// roadmap: F3.8-AC12
func TestASearchThatWasNotDoneIsNotShownAsPassed(t *testing.T) {
	for name, tc := range map[string]struct {
		cwd           func(*testing.T) string
		script        string
		words, reason string
	}{
		"not done": {plainDir, "true", wordsNotSearched, events.ReasonSecretScanUnobserved},
		// A file above the size limit is a gap of the search.
		"in part": {scanRepo, "dd if=/dev/zero of=big bs=1 count=1 seek=12000000 2>/dev/null", wordsPartSearched, events.ReasonSecretScanIncomplete},
	} {
		t.Run(name, func(t *testing.T) {
			store, _, printed := runWriter(t, tc.cwd(t), tc.script)
			if checks := secretChecks(t, store); len(checks) != 1 || checks[0].Verdict != events.CheckGreen || checks[0].Reason != tc.reason {
				t.Fatalf("checks = %+v, want the verdict green and the reason %s unchanged", checks, tc.reason)
			}
			id := onlyRunID(t, store)
			_, out, errout := cli(t, "runs", "show", id, "--store-dir", store)
			for surface, text := range map[string]string{"run": printed, "runs show": out + errout} {
				if !strings.Contains(text, tc.words) || strings.Contains(text, "secret_in_workspace: green") {
					t.Errorf("%s does not say %q:\n%s", surface, tc.words, text)
				}
			}
			for _, format := range []string{"json", "csv"} {
				if doc := string(exportRun(t, store, id, format)); !strings.Contains(doc, tc.reason) {
					t.Errorf("the %s export does not name %s:\n%s", format, tc.reason, doc)
				}
			}
		})
	}
}

// Every other check keeps its verdict, a clean search included.
func TestOnlyAnUnfinishedSearchReplacesTheVerdict(t *testing.T) {
	for _, tc := range []struct {
		kind    events.CheckKind
		verdict events.CheckVerdict
		reason  string
		want    string
	}{
		{events.CheckSecretInWorkspace, events.CheckGreen, "no_secret_in_changed_files", "green"},
		{events.CheckSecretInWorkspace, events.CheckRed, "secret_found_in_workspace", "red"},
		{events.CheckSecretInWorkspace, events.CheckRed, events.ReasonSecretScanUnobserved, "red"},
		{events.CheckTestCommand, events.CheckGreen, events.ReasonSecretScanUnobserved, "green"},
		{events.CheckSecretInWorkspace, events.CheckGreen, events.ReasonSecretScanUnobserved, "not searched for secrets"},
		{events.CheckSecretInWorkspace, events.CheckGreen, events.ReasonSecretScanIncomplete, "searched in part"},
	} {
		if got := checkWords(events.GateCheckPayload{Kind: tc.kind, Verdict: tc.verdict, Reason: tc.reason}); got != tc.want {
			t.Errorf("%s %s %s: %q, want %q", tc.kind, tc.verdict, tc.reason, got, tc.want)
		}
	}
}

// The permissions report warns before the run about a node that holds a secret
// where nothing can be searched, in both modes, and about no other node
// (ADR-0029, "secrets on Windows", S5). The route, which the desktop shows, and
// `run` give the same warning.
//
// roadmap: F3.8-AC12
func TestPermissionsWarnWhereASecretCannotBeSearchedFor(t *testing.T) {
	graphIn := func(t *testing.T, cwd string) string {
		return writeGraph(t, secretGraphText(writerNode(cwd, "true")+"  other: {type: shell, config: {command: /bin/sh, args: [-c, \"true\"], cwd: "+quote(cwd)+"}}\n"))
	}
	t.Run("where nothing can be searched", func(t *testing.T) {
		path := graphIn(t, plainDir(t))
		cliAnswer := cliReport(t, path)
		requireSearchWarning(t, cliAnswer, "the run records that they were not searched")
		s := startServe(t)
		audit, _ := askPermissions(t, s, path, "")
		if !bytes.Equal(audit.Report, cliAnswer) || len(audit.Blockers) != 0 {
			t.Errorf("route = %s, blockers %v; want the report of the CLI and no blocker", audit.Report, audit.Blockers)
		}
		enforce, _ := askPermissions(t, s, path, "enforce")
		requireSearchWarning(t, enforce.Report, "enforce mode does not start such a run")
	})
	t.Run("before the run starts", func(t *testing.T) {
		_, _, printed := runWriter(t, plainDir(t), "true")
		warned, started := strings.Index(printed, permissions.CodeSecretSearchUnobserved), strings.Index(printed, "writer gate")
		if warned < 0 || started < warned {
			t.Errorf("run does not warn before its first event:\n%s", printed)
		}
	})
	t.Run("not where it can be searched", func(t *testing.T) {
		if report := string(cliReport(t, graphIn(t, scanRepo(t)))); strings.Contains(report, permissions.CodeSecretSearchUnobserved) {
			t.Errorf("report warns about a searchable node: %s", report)
		}
	})
}

// requireSearchWarning checks that only the node writer has the one warning.
func requireSearchWarning(t *testing.T, answer json.RawMessage, effect string) {
	t.Helper()
	testenv.AssertNoSecretText(t, "report", string(answer), deliveryValue)
	var report permissions.Report
	if err := json.Unmarshal(answer, &report); err != nil {
		t.Fatal(err)
	}
	for _, node := range report.Nodes {
		if node.ID != "writer" {
			if len(node.Warnings) != 0 {
				t.Errorf("node %s has warnings %v", node.ID, node.Warnings)
			}
			continue
		}
		if len(node.Warnings) != 1 || node.Warnings[0].Code != permissions.CodeSecretSearchUnobserved || !strings.Contains(node.Warnings[0].Message, effect) {
			t.Errorf("warnings = %v, want one %s with %q", node.Warnings, permissions.CodeSecretSearchUnobserved, effect)
		}
	}
}
