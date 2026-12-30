package diagnostics

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

// keys lists the JSON paths of every field of t.
func keys(t reflect.Type, prefix string) []string {
	for t.Kind() == reflect.Pointer || t.Kind() == reflect.Slice {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct || t == reflect.TypeFor[time.Time]() {
		return nil
	}
	var out []string
	for field := range t.Fields() {
		name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
		if field.Anonymous {
			out = append(out, keys(field.Type, prefix)...)
			continue
		}
		if name == "" {
			name = field.Name
		}
		out = append(out, prefix+name)
		out = append(out, keys(field.Type, prefix+name+".")...)
	}
	return out
}

// roadmap: F3.11-AC1
// A new field of the document must be added here on purpose (ADR-0076).
func TestDocumentHasOnlyTheAllowlistedKeys(t *testing.T) {
	want := strings.Fields(`diagnostics_version generated_at
		runtime runtime.version runtime.go_version os os.name os.arch
		capabilities capabilities.version capabilities.checked_at capabilities.engine
		capabilities.engine.version capabilities.engine.os capabilities.engine.arch capabilities.tools
		capabilities.tools.id capabilities.tools.kind capabilities.tools.status capabilities.tools.version capabilities.tools.reason
		self_check self_check.passed self_check.reason
		store store.present store.readable store.store_format store.total_bytes store.runs_by_status
		store.runs_by_status.running store.runs_by_status.interrupted store.runs_by_status.succeeded
		store.runs_by_status.failed store.runs_by_status.cancelled store.runs_by_status.corrupt
		store.runs_by_status.unsupported store.runs_by_status.unknown store.interrupted_runs store.unreadable_runs
		store.event_schema_versions store.event_schema_versions.min store.event_schema_versions.max
		store.recent_runs store.recent_runs.run_id store.recent_runs.status store.recent_runs.started_at
		store.recent_runs.finished_at store.recent_runs.duration_ms store.recent_runs.graph_version
		store.recent_runs.failure_kind store.recent_runs.reason`)
	got := keys(reflect.TypeFor[Document](), "")
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("document keys\n got %q\nwant %q", got, want)
	}
}

type fakeRuns struct {
	facts StoreFacts
	err   error
	asked *int
}

func (f fakeRuns) Inspect(_ context.Context, recent int) (StoreFacts, error) {
	if f.asked != nil {
		*f.asked = recent
	}
	return f.facts, f.err
}

type fakeDetector struct{ calls *int }

func (f fakeDetector) Detect(context.Context) Capabilities { *f.calls++; return Capabilities{} }

type fakeSelfCheck struct{ calls *int }

func (f fakeSelfCheck) SelfCheck(context.Context) SelfCheck {
	*f.calls++
	return SelfCheck{Passed: true}
}

func sources(runs RunLister, detected, checked *int) Sources {
	return Sources{Runs: runs, Capabilities: fakeDetector{detected}, SelfCheck: fakeSelfCheck{checked}, Now: func() time.Time { return time.Unix(0, 0) }}
}

func TestBuildCallsEachSourceOnce(t *testing.T) {
	var asked, detected, checked int
	doc, err := Build(context.Background(), sources(fakeRuns{asked: &asked}, &detected, &checked))
	if err != nil || asked != RecentRuns || detected != 1 || checked != 1 || !doc.SelfCheck.Passed || doc.Store.Present {
		t.Fatalf("doc %+v, asked %d, detected %d, checked %d, err %v", doc, asked, detected, checked, err)
	}
}

func TestBuildFailsWhenTheStoreInspectionDoes(t *testing.T) {
	var detected, checked int
	want := errors.New("stopped")
	if _, err := Build(context.Background(), sources(fakeRuns{err: want}, &detected, &checked)); !errors.Is(err, want) || detected+checked != 0 {
		t.Fatalf("err %v, calls %d", err, detected+checked)
	}
}

func TestToolVersionKeepsAtMostThreeNumbers(t *testing.T) {
	got := checkCapabilities(Capabilities{Tools: []Tool{{Version: "10.20.30.40"}, {Version: "2.45.1.windows.1"}, {Version: "v2"}}})
	for i, want := range []string{"10.20.30", "2.45.1", ""} {
		if got.Tools[i].Version != want {
			t.Errorf("row %d: %q, want %q", i, got.Tools[i].Version, want)
		}
	}
}

func TestBuildDropsWhatJSONCannotCarry(t *testing.T) {
	var detected, checked int
	far := time.Date(9999, 12, 31, 23, 0, 0, 0, time.FixedZone("", -5*3600))
	negative := int64(-1)
	facts := StoreFacts{Present: true, Readable: true, Recent: []RunFacts{
		{RunID: "00000000-0000-4000-8000-000000000001", Status: "failed", StartedAt: far, FinishedAt: &far, DurationMS: &negative},
		{RunID: "not-a-run-id", Status: "failed"},
	}}
	doc, err := Build(context.Background(), sources(fakeRuns{facts: facts}, &detected, &checked))
	if err != nil {
		t.Fatal(err)
	}
	want := []Run{{RunID: "00000000-0000-4000-8000-000000000001", Status: "failed"}}
	if !reflect.DeepEqual(doc.Store.RecentRuns, want) {
		t.Errorf("runs %+v", doc.Store.RecentRuns)
	}
	if _, err := json.Marshal(doc); err != nil {
		t.Error(err)
	}
}

// roadmap: F3.11-AC1
func TestEngineVersionMustBeAVersionNumber(t *testing.T) {
	for version, want := range map[string]string{
		"1.2.3-beta.0+dirty":                      "1.2.3-beta.0+dirty",
		"v1.2.3-rc.0.20261229120000-0123456789ab": "v1.2.3-rc.0.20261229120000-0123456789ab",
		"1.2.3-alpha":                             unknown,
		"1.2.3-beta+dirty":                        unknown,
		"v1.2.3-rc":                               unknown,
		"v1.2.3.0.20261229120000-0123456789ab":    unknown,
		"v1.2.3-rc.1-20261229120000-0123456789ab": unknown,
		"0.0.0-dev":                               "0.0.0-dev",
		"0.0.0":                                   "0.0.0",
		"1.2.3-alpha.4":                           "1.2.3-alpha.4",
		"v1.2.3-rc.1":                             "v1.2.3-rc.1",
		"v1.2.3+dirty":                            "v1.2.3+dirty",
		"v0.0.0-20261229120000-0123456789ab":      "v0.0.0-20261229120000-0123456789ab",
		"v1.2.4-0.20261229120000-0123456789ab":    "v1.2.4-0.20261229120000-0123456789ab",
		"v1.2.3-rc.1.0.20261229120000-0123456789ab+dirty": "v1.2.3-rc.1.0.20261229120000-0123456789ab+dirty",
		"":                unknown,
		"my-host":         unknown,
		"1.2":             unknown,
		"10.20.30.40":     unknown,
		"1.2.3-my-branch": unknown,
		"1.2.3+my.host":   unknown,
		"1.2.3-dev\ntext": unknown,
	} {
		if got := checkRuntime(Runtime{Version: version}).Version; got != want {
			t.Errorf("runtime version %q: got %q, want %q", version, got, want)
		}
		if got := checkCapabilities(Capabilities{Engine: Engine{Version: version}}).Engine.Version; got != want {
			t.Errorf("engine version %q: got %q, want %q", version, got, want)
		}
	}
}

// roadmap: F3.11-AC1
// The store reader refuses such a log already; the allowlist must not rely on it.
func TestRunFieldsOutsideTheirFormatAreAbsent(t *testing.T) {
	hash := "sha256-v0:" + strings.Repeat("0123456789abcdef", 4)
	for name, c := range map[string]struct {
		facts RunFacts
		want  Run
	}{
		"known values":             {RunFacts{GraphVersion: hash, Reason: "node_timeout"}, Run{GraphVersion: hash, Reason: "node_timeout"}},
		"unknown reason":           {RunFacts{Reason: "my-project"}, Run{}},
		"text after a graph hash":  {RunFacts{GraphVersion: hash + "-text"}, Run{}},
		"text before a graph hash": {RunFacts{GraphVersion: "text-" + hash}, Run{}},
	} {
		c.facts.Status, c.want.Status = "failed", "failed"
		if got := checkRun(c.facts); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %+v, want %+v", name, got, c.want)
		}
	}
}

// The check_confinement row keeps its id and its reason in the export.
//
// roadmap: F3.9f-AC5
func TestCheckConfinementRowPassesTheAllowlist(t *testing.T) {
	for _, reason := range []string{"no_write_limit", "no_network_limit", "no_credential_limit", "localhost_unavailable"} {
		in := Tool{ID: "check_confinement", Kind: "tool", Status: "error", Reason: reason}
		if got := checkCapabilities(Capabilities{Tools: []Tool{in}}).Tools[0]; got != in {
			t.Errorf("got %+v, want %+v", got, in)
		}
	}
}
