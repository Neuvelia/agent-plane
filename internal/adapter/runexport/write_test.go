package runexport_test

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agentplane/internal/adapter/runexport"
	"agentplane/internal/domain/events"
)

// Run `go test ./internal/adapter/runexport -run Golden -update` only when a
// format change is intended and documented in docs/reference/run-export.md.
var updateGolden = flag.Bool("update", false, "rewrite golden files")

const goldenDir = "testdata/export"

type scenario struct {
	name  string
	input func() runexport.Input
}

func loopScenario() runexport.Input {
	s := loopRun()
	s.list[0].Payload = events.RunStartedPayload{
		NodeCount: 2, RepoName: "demo", RepoID: "0123456789abcdef", RepoBranch: "main",
		RepoCommit: "abc123", RuntimeVersion: "test",
	}
	finish(s, "succeeded", 10_000)
	return runexport.Input{Events: s.list, NodeTypes: map[string]string{"loop": "agent"}}
}

func rejectionScenario() runexport.Input {
	s := &seq{}
	s.add(events.Event{Type: events.RunStarted, Payload: events.RunStartedPayload{NodeCount: 1}})
	s.add(node("h", events.ApprovalRequested, events.ApprovalRequestedPayload{Prompt: "private prompt", Context: []events.ApprovalContext{}}))
	s.add(node("h", events.ApprovalDecided, events.ApprovalDecidedPayload{Decision: events.ApprovalRejected, Comment: "private comment"}))
	s.add(node("h", events.NodeFinished, events.NodeFinishedPayload{Status: "failed", DurationMS: i64(3000)}))
	finish(s, "failed", 4000)
	return runexport.Input{Events: s.list, NodeTypes: map[string]string{"h": "human"}}
}

func interruptedScenario() runexport.Input {
	s := &seq{}
	s.add(events.Event{Type: events.RunStarted, Payload: events.RunStartedPayload{NodeCount: 2}})
	s.add(node("a", events.NodeStarted, events.NodeStartedPayload{}))
	s.add(node("b", events.NodeReady, events.NodeReadyPayload{}))
	s.add(attempt("a", events.AttemptStarted, "a1", events.AttemptStartedPayload{Number: 1, MaxAttempts: 1}))
	return runexport.Input{Events: s.list, NodeTypes: map[string]string{"a": "agent", "b": "shell"}, Status: "interrupted", Truncated: true}
}

func usageKnownScenario() runexport.Input {
	return usageRun("agent", usageEvent("ag", "a1", "usage",
		`{"input_tokens":0,"output_tokens":12,"provider_cost":"0.0042","currency":"USD","model_name":"m"}`))
}

func unknownUsageScenario() runexport.Input { return usageRun("agent") }

var scenarios = []scenario{
	{"loop-success", func() runexport.Input { return pinned(loopScenario()) }},
	{"human-rejection", func() runexport.Input { return pinned(rejectionScenario()) }},
	{"interrupted", func() runexport.Input { return pinned(interruptedScenario()) }},
	{"usage-known", func() runexport.Input { return pinned(usageKnownScenario()) }},
	{"unknown-usage", func() runexport.Input { return pinned(unknownUsageScenario()) }},
}

type writer func(*bytes.Buffer, runexport.Run) error

func jsonWriter(b *bytes.Buffer, r runexport.Run) error { return runexport.WriteJSON(b, r) }
func csvWriter(b *bytes.Buffer, r runexport.Run) error  { return runexport.WriteCSV(b, r) }

// pinned fixes the event schema of a scenario so the goldens do not move when
// the engine bumps its schema version; the writers only copy what they read.
func pinned(in runexport.Input) runexport.Input {
	for i := range in.Events {
		in.Events[i].SchemaVersion = 17
	}
	return in
}

func render(t *testing.T, w writer, r runexport.Run) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := w(&b, r); err != nil {
		t.Fatalf("write: %v", err)
	}
	return b.Bytes()
}

func checkGolden(t *testing.T, name string, got []byte) {
	t.Helper()
	path := filepath.Join(goldenDir, name)
	if *updateGolden {
		if err := os.MkdirAll(goldenDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read golden (run with -update to create): %v", err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("%s differs from golden:\n--- got ---\n%s\n--- want ---\n%s", name, got, want)
	}
}

// roadmap: F3.7-AC1
func TestGoldenJSON(t *testing.T) {
	for _, sc := range scenarios {
		t.Run(sc.name, func(t *testing.T) {
			checkGolden(t, sc.name+".json", render(t, jsonWriter, mustBuild(t, sc.input())))
		})
	}
}

// roadmap: F3.7-AC2
func TestGoldenCSV(t *testing.T) {
	for _, sc := range scenarios {
		t.Run(sc.name, func(t *testing.T) {
			checkGolden(t, sc.name+".csv", render(t, csvWriter, mustBuild(t, sc.input())))
		})
	}
}

// roadmap: F3.7-AC2
func TestWritersAreDeterministic(t *testing.T) {
	for _, sc := range scenarios {
		for name, w := range map[string]writer{"json": jsonWriter, "csv": csvWriter} {
			a := render(t, w, mustBuild(t, sc.input()))
			b := render(t, w, mustBuild(t, sc.input()))
			if !bytes.Equal(a, b) {
				t.Fatalf("%s %s: two exports differ", sc.name, name)
			}
		}
	}
}

// roadmap: F3.7-AC1
func TestJSONIsReadableWithPlainEncodingJSON(t *testing.T) {
	for _, sc := range scenarios {
		var doc map[string]any
		if err := json.Unmarshal(render(t, jsonWriter, mustBuild(t, sc.input())), &doc); err != nil {
			t.Fatalf("%s: %v", sc.name, err)
		}
		if v, ok := doc["export_schema_version"].(float64); !ok || v != 1 {
			t.Fatalf("%s: export_schema_version = %v", sc.name, doc["export_schema_version"])
		}
		if _, ok := doc["finished_at"]; !ok {
			t.Fatalf("%s: finished_at must always be present", sc.name)
		}
		if nodes, ok := doc["nodes"].([]any); !ok || len(nodes) == 0 {
			t.Fatalf("%s: nodes = %v", sc.name, doc["nodes"])
		}
	}
}

func TestJSONKeyOrderStartsWithSchemaVersion(t *testing.T) {
	out := string(render(t, jsonWriter, mustBuild(t, loopScenario())))
	if !strings.HasPrefix(out, "{\n  \"export_schema_version\": 1,\n  \"run_id\":") || !strings.HasSuffix(out, "}\n") {
		t.Fatalf("unexpected framing:\n%s", out)
	}
}

// roadmap: F3.7-AC2
func TestJSONUnknownMembersFollowTheOmissionRule(t *testing.T) {
	out := string(render(t, jsonWriter, mustBuild(t, pinned(interruptedScenario()))))
	for _, want := range []string{`"finished_at": null`, `"duration_ms": null`, `"truncated": true`} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %s:\n%s", want, out)
		}
	}
	if strings.Contains(out, `"usage"`) || strings.Contains(out, `"human_decision"`) || strings.Contains(out, `"repo"`) {
		t.Fatalf("unknown members must be omitted:\n%s", out)
	}
	zero := string(render(t, jsonWriter, mustBuild(t, pinned(usageKnownScenario()))))
	if !strings.Contains(zero, `"input_tokens": 0`) {
		t.Fatalf("reported zero must stay 0:\n%s", zero)
	}
}

func readCSV(t *testing.T, raw []byte) [][]string {
	t.Helper()
	rows, err := csv.NewReader(bytes.NewReader(raw)).ReadAll()
	if err != nil {
		t.Fatalf("encoding/csv: %v", err)
	}
	return rows
}

// roadmap: F3.7-AC2
func TestCSVHeaderAndRowsReadWithEncodingCSV(t *testing.T) {
	want := "run_id,node_id,node_type,attempt,status,verdict,reason_code,duration_ms,human_decision," +
		"usage_input_tokens,usage_output_tokens,usage_cost,usage_currency"
	rows := readCSV(t, render(t, csvWriter, mustBuild(t, loopScenario())))
	if got := strings.Join(rows[0], ","); got != want || len(rows[0]) != 13 {
		t.Fatalf("header = %q", got)
	}
	if len(rows) != 3 {
		t.Fatalf("one row per attempt expected, got %d rows", len(rows))
	}
	red := rows[1]
	if red[3] != "1" || red[5] != "red" || red[6] != "tests failed" || red[7] != "2000" || red[8] != "" {
		t.Fatalf("attempt 1 row = %q", red)
	}
	for _, c := range red[9:] {
		if c != "" {
			t.Fatalf("unknown usage must be empty cells: %q", red)
		}
	}
}

// roadmap: F3.7-AC2
func TestCSVHumanDecisionAndUsageCells(t *testing.T) {
	rej := readCSV(t, render(t, csvWriter, mustBuild(t, rejectionScenario())))
	if rej[1][8] != "rejected" || rej[1][4] != "failed" {
		t.Fatalf("rejection row = %q", rej[1])
	}
	use := readCSV(t, render(t, csvWriter, mustBuild(t, pinned(usageKnownScenario()))))[1]
	if use[9] != "0" || use[10] != "12" || use[11] != "0.0042" || use[12] != "USD" {
		t.Fatalf("usage cells = %q", use)
	}
}

func formulaRun(reason string) runexport.Run {
	return runexport.Run{RunID: "r", Nodes: []runexport.Node{{
		NodeID: "n", Status: "failed", FailureKind: reason,
		Attempts: []runexport.Attempt{{Number: 1, Status: "failed"}},
	}}}
}

// roadmap: F3.7-AC2
func TestCSVFormulaGuardPrefixesTriggerCharacters(t *testing.T) {
	for _, reason := range []string{"=1+1", "+1", "-1", "@sum", "\tx", "\rx"} {
		rows := readCSV(t, render(t, csvWriter, formulaRun(reason)))
		if got := rows[1][6]; got != "'"+reason {
			t.Fatalf("reason %q written as %q", reason, got)
		}
	}
	if got := readCSV(t, render(t, csvWriter, formulaRun("plain")))[1][6]; got != "plain" {
		t.Fatalf("plain reason changed: %q", got)
	}
}

// roadmap: F3.7-AC2
func TestCSVNoGoldenCellStartsWithATriggerCharacter(t *testing.T) {
	for _, sc := range scenarios {
		for _, row := range readCSV(t, render(t, csvWriter, mustBuild(t, sc.input())))[1:] {
			for i, cell := range row {
				if cell != "" && strings.ContainsRune("=+-@\t\r", rune(cell[0])) && i != 6 {
					t.Fatalf("%s: cell %d %q starts with a trigger character", sc.name, i, cell)
				}
			}
		}
	}
}

// roadmap: F3.7-AC2
func TestCSVQuotesCommaQuoteAndNewline(t *testing.T) {
	reason := "a,b \"c\"\nline two"
	raw := render(t, csvWriter, formulaRun(reason))
	if !bytes.Contains(raw, []byte(`"a,b ""c""`+"\n"+`line two"`)) {
		t.Fatalf("RFC 4180 quoting missing:\n%s", raw)
	}
	if bytes.Contains(raw, []byte("\r\n")) || bytes.HasPrefix(raw, []byte("\xef\xbb\xbf")) {
		t.Fatalf("CSV must use \\n and carry no BOM:\n%q", raw)
	}
	if got := readCSV(t, raw)[1][6]; got != reason {
		t.Fatalf("round trip = %q", got)
	}
}

// roadmap: F3.7-AC2
func TestCSVReasonCodeIsBoundedAndKeepsUTF8(t *testing.T) {
	long := strings.Repeat("é", 300)
	got := readCSV(t, render(t, csvWriter, formulaRun(long)))[1][6]
	if len(got) > runexport.MaxReasonCodeBytes || strings.Contains(got, "\ufffd") {
		t.Fatalf("reason len %d", len(got))
	}
}
