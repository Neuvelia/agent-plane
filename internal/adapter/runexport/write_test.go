package runexport_test

import (
	"bytes"
	"encoding/csv"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/adapter/runexport"
	"github.com/Neuvelia/tarmind/internal/domain/events"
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

// acceptedAgentRun is a realistic successful Agent run: one accepted attempt,
// a succeeded node and run, and durations consistent with the timestamps
// (events are one second apart). extra events are recorded inside the attempt.
func acceptedAgentRun(extra ...events.Event) runexport.Input {
	s := &seq{}
	s.add(events.Event{Type: events.RunStarted, Payload: events.RunStartedPayload{NodeCount: 1}})
	s.add(node("ag", events.NodeStarted, events.NodeStartedPayload{}))
	s.add(attempt("ag", events.AttemptStarted, "a1", events.AttemptStartedPayload{Number: 1, MaxAttempts: 2}))
	for _, e := range extra {
		s.add(e)
	}
	s.add(attempt("ag", events.AttemptFinished, "a1", events.AttemptFinishedPayload{Outcome: "accepted"}))
	n := int64(len(s.list))
	s.add(node("ag", events.NodeFinished, events.NodeFinishedPayload{Status: "succeeded", DurationMS: i64((n - 1) * 1000)}))
	finish(s, "succeeded", (n+1)*1000)
	return runexport.Input{Events: s.list, NodeTypes: map[string]string{"ag": "agent"}}
}

func usageKnownScenario() runexport.Input {
	return acceptedAgentRun(usageEvent("ag", "a1", "usage",
		`{"input_tokens":0,"output_tokens":12,"provider_cost":"0.0042","currency":"USD","model_name":"m"}`))
}

func unknownUsageScenario() runexport.Input { return acceptedAgentRun() }

// mixedScenario is the criterion 3/4 run: a loop Agent node with a red and a
// green attempt plus a node-level secret-scan check, a standalone Gate node
// whose check has no attempt id, and an approved human node.
func mixedScenario() runexport.Input {
	s := &seq{}
	s.add(events.Event{Type: events.RunStarted, Payload: events.RunStartedPayload{NodeCount: 3}})
	s.add(node("loop", events.NodeStarted, events.NodeStartedPayload{}))
	s.add(attempt("loop", events.AttemptStarted, "a1", events.AttemptStartedPayload{Number: 1, MaxAttempts: 2}))
	s.add(gate("loop", "a1", "red", "tests failed", 2_500_000))
	s.add(attempt("loop", events.AttemptFinished, "a1", events.AttemptFinishedPayload{Outcome: "rejected", CheckID: "c-reda1"}))
	s.add(attempt("loop", events.AttemptStarted, "a2", events.AttemptStartedPayload{Number: 2, MaxAttempts: 2}))
	s.add(gate("loop", "a2", "green", "ok", 0))
	s.add(attempt("loop", events.AttemptFinished, "a2", events.AttemptFinishedPayload{Outcome: "accepted", CheckID: "c-greena2"}))
	s.add(gate("loop", "", "green", "no secrets", 1_000_000))
	s.add(node("loop", events.NodeFinished, events.NodeFinishedPayload{Status: "succeeded", DurationMS: i64(9000)}))
	s.add(gate("g1", "", "green", "predicate true", 0))
	s.add(node("g1", events.NodeFinished, events.NodeFinishedPayload{Status: "succeeded", DurationMS: i64(1)}))
	s.add(node("h", events.ApprovalRequested, events.ApprovalRequestedPayload{Prompt: "private prompt", Context: []events.ApprovalContext{}}))
	s.add(node("h", events.ApprovalDecided, events.ApprovalDecidedPayload{Decision: events.ApprovalApproved, Comment: "private comment"}))
	s.add(node("h", events.NodeFinished, events.NodeFinishedPayload{Status: "succeeded", DurationMS: i64(2000)}))
	finish(s, "succeeded", 15_000)
	return runexport.Input{Events: s.list, NodeTypes: map[string]string{"loop": "agent", "g1": "gate", "h": "human"}}
}

// shellOnlyScenario is a succeeded run of one Shell node: no check, no
// approval and no usage, so every such cell is empty.
func shellOnlyScenario() runexport.Input {
	s := &seq{}
	s.add(events.Event{Type: events.RunStarted, Payload: events.RunStartedPayload{NodeCount: 1}})
	s.add(node("sh", events.NodeStarted, events.NodeStartedPayload{}))
	s.add(node("sh", events.NodeFinished, events.NodeFinishedPayload{Status: "succeeded", DurationMS: i64(1000)}))
	finish(s, "succeeded", 2000)
	return runexport.Input{Events: s.list, NodeTypes: map[string]string{"sh": "shell"}}
}

var scenarios = []scenario{
	{"loop-success", func() runexport.Input { return pinned(loopScenario()) }},
	{"human-rejection", func() runexport.Input { return pinned(rejectionScenario()) }},
	{"interrupted", func() runexport.Input { return pinned(interruptedScenario()) }},
	{"usage-known", func() runexport.Input { return pinned(usageKnownScenario()) }},
	{"unknown-usage", func() runexport.Input { return pinned(unknownUsageScenario()) }},
	{"mixed", func() runexport.Input { return pinned(mixedScenario()) }},
	{"shell-only", func() runexport.Input { return pinned(shellOnlyScenario()) }},
	{"run-timeout", func() runexport.Input { return pinned(runTimeoutScenario()) }},
	{"user-cancel", func() runexport.Input { return pinned(userCancelScenario()) }},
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

// roadmap: F3.7-AC2
func TestCSVGateRowShellOnlyAndMixedRows(t *testing.T) {
	rows := readCSV(t, render(t, csvWriter, mustBuild(t, pinned(mixedScenario()))))
	if len(rows) != 5 {
		t.Fatalf("loop x2, gate, human + header expected, got %d rows", len(rows))
	}
	loop2, gateRow, human := rows[2], rows[3], rows[4]
	if loop2[5] != "green" || gateRow[1] != "g1" || gateRow[2] != "gate" || gateRow[5] != "green" || gateRow[6] != "" {
		t.Fatalf("gate row = %q (loop attempt 2 = %q)", gateRow, loop2)
	}
	if human[8] != "approved" || human[5] != "" {
		t.Fatalf("human row = %q", human)
	}
	shell := readCSV(t, render(t, csvWriter, mustBuild(t, pinned(shellOnlyScenario()))))[1]
	for _, i := range []int{5, 6, 8, 9, 10, 11} {
		if shell[i] != "" {
			t.Fatalf("shell-only cell %d = %q, want empty: %q", i, shell[i], shell)
		}
	}
	if shell[4] != "succeeded" || shell[7] != "1000" {
		t.Fatalf("shell row = %q", shell)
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
		"usage_input_tokens,usage_output_tokens,usage_cost"
	rows := readCSV(t, render(t, csvWriter, mustBuild(t, loopScenario())))
	if got := strings.Join(rows[0], ","); got != want || len(rows[0]) != 12 {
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
	if use[9] != "0" || use[10] != "12" || use[11] != "0.0042" || len(use) != 12 {
		t.Fatalf("usage cells = %q", use)
	}
}

// The CSV has no currency column (owner decision F3.7-Q2); the JSON export
// keeps the currency of a known cost.
func TestCurrencyOnlyInJSONExport(t *testing.T) {
	run := mustBuild(t, pinned(usageKnownScenario()))
	if out := string(render(t, csvWriter, run)); strings.Contains(out, "USD") || strings.Contains(out, "currency") {
		t.Fatalf("CSV must not carry a currency:\n%s", out)
	}
	if out := string(render(t, jsonWriter, run)); !strings.Contains(out, `"currency": "USD"`) {
		t.Fatalf("JSON must keep the currency:\n%s", out)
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
	for _, f := range goldenFiles(t, "*.csv") {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, row := range readCSV(t, raw)[1:] {
			for i, cell := range row {
				if cell != "" && strings.ContainsRune("=+-@\t\r", rune(cell[0])) {
					t.Fatalf("%s: cell %d %q starts with a trigger character", f, i, cell)
				}
			}
		}
	}
}

// roadmap: F3.7-AC2
func TestCSVFormulaGuardCoversCellsFromAnUntrustedLog(t *testing.T) {
	run := runexport.Run{RunID: "r", Nodes: []runexport.Node{{
		NodeID: "-n", NodeType: "@type", Status: "failed",
		Attempts: []runexport.Attempt{{Number: 1, Status: "=status", DurationMS: i64(-5), HumanDecision: "+x"}},
	}}}
	row := readCSV(t, render(t, csvWriter, run))[1]
	want := map[int]string{1: "'-n", 2: "'@type", 4: "'=status", 7: "'-5", 8: "'+x"}
	for i, cell := range want {
		if row[i] != cell {
			t.Fatalf("cell %d = %q, want %q (row %q)", i, row[i], cell, row)
		}
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errWrite }

var errWrite = errors.New("disk full")

func TestWritersReturnTheWriterError(t *testing.T) {
	run := mustBuild(t, pinned(mixedScenario()))
	if err := runexport.WriteJSON(failingWriter{}, run); !errors.Is(err, errWrite) {
		t.Fatalf("WriteJSON error = %v, want %v", err, errWrite)
	}
	if err := runexport.WriteCSV(failingWriter{}, run); !errors.Is(err, errWrite) {
		t.Fatalf("WriteCSV error = %v, want %v", err, errWrite)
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

// roadmap: F3.7-AC2
func TestCSVGuardedReasonCodeStaysWithinTheByteBound(t *testing.T) {
	for _, reason := range []string{"=" + strings.Repeat("x", 300), "=" + strings.Repeat("é", 200)} {
		got := readCSV(t, render(t, csvWriter, formulaRun(reason)))[1][6]
		if len(got) > runexport.MaxReasonCodeBytes || !strings.HasPrefix(got, "'=") || strings.Contains(got, "\ufffd") {
			t.Fatalf("guarded reason len %d: %.20q", len(got), got)
		}
	}
}
