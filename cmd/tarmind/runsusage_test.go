package main

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/agent/adaptertest"
)

// The F3.10a runs show tests run the real runtime with a test adapter and read
// the stored run back through the command.

// shownUsage runs `runs show` in both forms and returns the usage section of
// the text and the usage object of the JSON.
func shownUsage(t *testing.T, storeDir, runID string) (string, string) {
	t.Helper()
	exit, out, errout := cli(t, "runs", "show", runID, "--store-dir", storeDir)
	if exit != 0 {
		t.Fatalf("runs show: exit=%d stderr=%s", exit, errout)
	}
	_, text, found := strings.Cut(out, `is left out`+"\n")
	if !found {
		// The one line of a run whose calls reported nothing, if it is there.
		if at := strings.Index(out, "usage unknown:"); at >= 0 {
			text = out[at:]
		} else {
			text = ""
		}
	}
	exit, out, errout = cli(t, "runs", "show", runID, "--store-dir", storeDir, "--json")
	var doc struct {
		Usage json.RawMessage `json:"usage"`
	}
	if err := json.Unmarshal([]byte(out), &doc); exit != 0 || err != nil {
		t.Fatalf("runs show --json: exit=%d err=%v stderr=%s", exit, err, errout)
	}
	return text, string(doc.Usage)
}

// decodedUsage is the usage object without the ids, which differ per run.
func decodedUsage(t *testing.T, raw string) cliUsage {
	t.Helper()
	var doc cliUsage
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		t.Fatalf("usage %q: %v", raw, err)
	}
	return doc
}

// roadmap: F3.10a-AC3
func TestRunsShowGivesTheUsageOfEachAttemptNodeAndRun(t *testing.T) {
	t.Parallel()
	storeDir := t.TempDir()
	runID := storeMockRun(t, storeDir, usageGraph, loopUsageAdapter(), false)

	text, raw := shownUsage(t, storeDir, runID)
	want := "  run: input 987654321, output 876543256\n" +
		"  work: input 987654321, output 876543256, cost not added (see each call)\n" +
		"    attempt 1: input 987654321, output 876543219, cost 7.65432198 (currency not reported)\n" +
		"    attempt 2: input 0, output 37, cost 0.0125 USD\n"
	if text != want {
		t.Errorf("text usage =\n%s\nwant\n%s", text, want)
	}
	doc := decodedUsage(t, raw)
	node := doc.Nodes[0]
	if *doc.InputTokens.Total != 987654321 || doc.InputTokens.Incomplete || !node.Cost.NotAdded || node.Cost.Total != "" ||
		len(node.Calls) != 2 || node.Calls[1].Attempt != 2 || *node.Calls[1].InputTokens != 0 || node.Calls[1].AttemptID == "" {
		t.Errorf("json usage = %s", raw)
	}
}

// roadmap: F3.10a-AC3
func TestRunsShowMarksATotalThatLeavesOutAnUnknownAttempt(t *testing.T) {
	t.Parallel()
	storeDir := t.TempDir()
	adapter := loopUsageAdapter()
	adapter.Output.Usage = nil
	runID := storeMockRun(t, storeDir, usageGraph, adapter, false)

	text, raw := shownUsage(t, storeDir, runID)
	want := "  run: input 0 (incomplete), output 37 (incomplete)\n" +
		"  work: input 0 (incomplete), output 37 (incomplete), cost 0.0125 USD (incomplete)\n" +
		"    attempt 1: input unknown, output unknown, cost unknown\n" +
		"    attempt 2: input 0, output 37, cost 0.0125 USD\n"
	if text != want {
		t.Errorf("text usage =\n%s\nwant\n%s", text, want)
	}
	doc := decodedUsage(t, raw)
	if !doc.InputTokens.Incomplete || doc.Nodes[0].Calls[0].InputTokens != nil {
		t.Errorf("json usage = %s", raw)
	}
}

// roadmap: F3.10a-AC3
func TestRunsShowSaysUnknownWhenNothingWasReported(t *testing.T) {
	t.Parallel()
	storeDir := t.TempDir()
	silent := &adaptertest.MockAdapter{AdapterID: usageAdapterID, Report: usageReport(),
		Output: agent.AgentExecutionOutput{}, ExecuteErr: errors.New("provider refused the task")}
	runID := storeMockRun(t, storeDir, failingUsageGraph, silent, false)

	text, raw := shownUsage(t, storeDir, runID)
	want := "usage unknown: no Agent call of this run reported any\n"
	if text != want {
		t.Errorf("text usage =\n%s\nwant\n%s", text, want)
	}
	if calls := decodedUsage(t, raw).Nodes[0].Calls; len(calls) != 1 {
		t.Errorf("json calls = %s", raw)
	}
	if strings.Contains(raw, `"total"`) || strings.Contains(raw, `"input_tokens":0`) {
		t.Errorf("an unknown value became a number: %s", raw)
	}
}

// roadmap: F3.10a-AC3
func TestRunsShowOfARunWithoutAnAgentSaysNothingAboutUsage(t *testing.T) {
	storeDir := t.TempDir()
	runID := storedRun(t, storeDir)

	text, raw := shownUsage(t, storeDir, runID)
	if text != "" || raw != "" {
		t.Errorf("usage = %q / %q", text, raw)
	}
}
