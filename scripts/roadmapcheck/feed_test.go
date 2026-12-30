package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func readFeed(t *testing.T, root string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, feedPath))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func writeFile(t *testing.T, root, rel, content string) {
	t.Helper()
	path := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// roadmap: REL2-AC1
func TestFeedIsByteIdenticalAcrossRunsAndRepositoryLocations(t *testing.T) {
	first := fixture(t, validFeatures, validPhases, taggedTest)
	second := fixture(t, validFeatures, validPhases, taggedTest)
	runCheck(t, first, writeStatus)
	runCheck(t, second, writeStatus)
	want := readFeed(t, first)
	runCheck(t, first, writeStatus)
	if got := readFeed(t, first); got != want {
		t.Fatalf("second run changed the feed:\n%s", got)
	}
	if got := readFeed(t, second); got != want {
		t.Fatalf("the feed depends on the repository location:\n%s", got)
	}
}

// privateFeatures puts the marker "PRIVATE" in every free-text field that must
// not be published, next to one derived, one enabler and one future entry.
const privateFeatures = `schema_version: 1
needs_decision:
  - {id: Q1, text: "PRIVATE decision", feature: F0.1}
features:
  - id: F0.1
    name: "Schema <v0> & \"more\""
    kind: roadmap
    phase: 0
    priority: P0
    status: partial
    owner_package: graph-schema
    spec: docs/features/F0.1-schema.md
    depends_on: []
    acceptance:
      - id: F0.1-AC1
        text: "PRIVATE criterion"
        status: open
        evidence: ["pkg/schema_test.go::TestRoundTrip"]
        issue: 4711
        note: "PRIVATE criterion note"
    evidence: ["pkg/schema_test.go"]
    out_of_scope: ["PRIVATE scope"]
    decisions: ["ADR-0001"]
    divergences: [{text: "PRIVATE divergence", issue: 4712}]
    tasks: [4713]
    note: "PRIVATE note"
  - {id: F0.1a, name: "PRIVATE derived", kind: derived, parent: F0.1, phase: 0, priority: P1, status: not_started, owner_package: cli}
  - {id: REL1, name: "PRIVATE enabler", kind: enabler, phase: null, priority: P1, status: not_started, owner_package: release}
  - {id: FX.1, name: "PRIVATE future", kind: future, phase: null, priority: P2, status: deferred, owner_package: release}
`

// roadmap: REL2-AC4
func TestFeedPublishesOnlyAllowListedFieldsOfRoadmapEntries(t *testing.T) {
	phases := strings.Replace(validPhases, "    exit_evidence: []\n", "    exit_evidence: []\n    note: \"PRIVATE phase note\"\n", 1)
	root := fixture(t, privateFeatures, phases, taggedTest)
	writeFile(t, root, "docs/features/F0.1-schema.md", "# PRIVATE spec body\n**Public note:** PRIVATE\n")
	if failed, out := runCheck(t, root, writeStatus); failed {
		t.Fatalf("run failed:\n%s", out)
	}
	want := `{
  "schema_version": 1,
  "phases": [
    {
      "id": 0,
      "name": "Core",
      "goal": "Prove semantics.",
      "release": "v0.1",
      "state": "now"
    }
  ],
  "items": [
    {
      "id": "F0.1",
      "title": "Schema \u003cv0\u003e \u0026 \"more\"",
      "phase": 0,
      "priority": "P0",
      "status": "partial",
      "spec_path": "docs/features/F0.1-schema.md"
    }
  ]
}
`
	if got := readFeed(t, root); got != want {
		t.Fatalf("unexpected feed:\n%s", got)
	}
}

// roadmap: REL2-AC5
func TestEveryRegistryStatusHasItsOwnPublicWord(t *testing.T) {
	for status := range featureStatuses {
		if publicStatus[status] != status {
			t.Errorf("status %q is published as %q", status, publicStatus[status])
		}
	}
	if len(publicStatus) != len(featureStatuses) {
		t.Errorf("public statuses %v do not match the registry vocabulary", publicStatus)
	}
}

// roadmap: REL2-AC2
func TestFeedRefusesAStatusWithoutPublicWord(t *testing.T) {
	zero := 0
	reg := registry{Features: []feature{{ID: "F0.1", Kind: kindRoadmap, Phase: &zero, Status: "unknown", line: 4}}}
	_, err := buildFeed(reg, phasesFile{Phases: []phase{{ID: 0}}})
	const want = `docs/roadmap/features.yaml:4 F0.1: status "unknown" has no public status`
	if err == nil || err.Error() != want {
		t.Fatalf("got %v, want %s", err, want)
	}
}

func TestFeedRefusesARoadmapEntryWhosePhaseIsNotListed(t *testing.T) {
	five := 5
	reg := registry{Features: []feature{{ID: "F5.1", Kind: kindRoadmap, Phase: &five, Status: statusDone, line: 7}}}
	_, err := buildFeed(reg, phasesFile{Phases: []phase{{ID: 0}}})
	const want = `docs/roadmap/features.yaml:7 F5.1: its phase has no entry in docs/roadmap/phases.yaml`
	if err == nil || err.Error() != want {
		t.Fatalf("got %v, want %s", err, want)
	}
}

// roadmap: REL2-AC2
func TestDivergedRequiresEveryCriterionLikeDone(t *testing.T) {
	cases := []struct {
		name     string
		features string
		want     string
	}{
		{"open criterion", strings.Replace(validFeatures, "status: in_progress", "status: diverged", 1),
			"error: F0.2: status diverged but F0.2-AC1 is open"},
		{"neither criteria nor evidence", validFeatures + `  - {id: REL1, name: "Release", kind: enabler, status: diverged, priority: P1, owner_package: release}
`, "error: REL1: status diverged needs acceptance criteria or feature evidence"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := fixture(t, tc.features, validPhases, taggedTest)
			failed, out := runCheck(t, root, writeStatus)
			if !failed || !strings.Contains(out, tc.want+"\n") {
				t.Fatalf("want failure with %q, got failed=%v:\n%s", tc.want, failed, out)
			}
		})
	}
}

// roadmap: REL2-AC1
func TestFeedListsPhasesByIDWhateverTheirOrderInTheRegistry(t *testing.T) {
	phases := phasesFile{Phases: []phase{{ID: 2}, {ID: 0, ExitStatus: criterionMet}, {ID: 1}}}
	zero := 0
	reg := registry{Features: []feature{{ID: "F0.1", Kind: kindRoadmap, Phase: &zero, Priority: "P0", Status: statusDone}}}
	built, err := buildFeed(reg, phases)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, p := range built.Phases {
		got = append(got, fmt.Sprintf("%d:%s", p.ID, p.State))
	}
	if want := "0:done 1:next 2:later"; strings.Join(got, " ") != want {
		t.Fatalf("got %q, want %q", strings.Join(got, " "), want)
	}
}

// phaseCase lists a phase's exit status and its items as "priority:status".
type phaseCase struct {
	exit  string
	items []string
}

// roadmap: REL2-AC5
func TestPhaseStateDerivation(t *testing.T) {
	complete := phaseCase{"met", []string{"P0:done", "P0:diverged", "P1:partial"}}
	idle := phaseCase{"not_met", []string{"P0:not_started", "P1:deferred"}}
	started := phaseCase{"not_met", []string{"P0:not_started", "P1:in_progress"}}
	cases := []struct {
		name   string
		phases []phaseCase
		want   string
	}{
		{"progression", []phaseCase{complete, started, idle, idle}, "done now next later"},
		{"unmet exit criterion keeps a phase open", []phaseCase{{"partial", []string{"P0:done"}}, idle}, "now next"},
		{"open P0 keeps a phase open", []phaseCase{{"met", []string{"P0:done", "P0:partial"}}, idle}, "now next"},
		{"deferred P0 keeps a phase open", []phaseCase{{"met", []string{"P0:done", "P0:deferred"}}}, "now"},
		{"a phase without P0 is never done", []phaseCase{{"met", []string{"P2:done"}}}, "now"},
		{"only the first started phase is now", []phaseCase{started, started, started}, "now next later"},
		{"next skips a done phase", []phaseCase{started, complete, idle}, "now done next"},
		{"nothing started", []phaseCase{complete, idle, idle}, "done next later"},
		{"a later start is now", []phaseCase{idle, started, idle}, "later now next"},
		{"all done", []phaseCase{complete, complete}, "done done"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var phases []phase
			var items []feedItem
			for id, p := range tc.phases {
				phases = append(phases, phase{ID: id, ExitStatus: p.exit})
				for _, text := range p.items {
					priority, status, _ := strings.Cut(text, ":")
					items = append(items, feedItem{Phase: id, Priority: priority, Status: status})
				}
			}
			var got []string
			for _, p := range feedPhases(phases, items) {
				got = append(got, string(p.State))
			}
			if strings.Join(got, " ") != tc.want {
				t.Fatalf("got %q, want %q", strings.Join(got, " "), tc.want)
			}
		})
	}
}

// roadmap: REL2-AC2
func TestRegistryRejectionsNameTheFileAndEntry(t *testing.T) {
	// withSpec gives F0.2, which starts on line 22 of the fixture, a spec.
	withSpec := func(spec string) string {
		return strings.Replace(validFeatures, `    depends_on: ["F0.1"]`, "    spec: "+spec+"\n"+`    depends_on: ["F0.1"]`, 1)
	}
	const mismatch = " does not match the id: want docs/features/<id>-*.md (a derived entry may use its parent's id)"
	cases := []struct {
		name     string
		features string
		file     string
		want     string
	}{
		{"unknown status", strings.Replace(validFeatures, "status: in_progress", "status: unknown", 1), "",
			`error: docs/roadmap/features.yaml:22 F0.2: status "unknown" is not allowed`},
		{"duplicate id", strings.Replace(validFeatures, "id: F0.2\n", "id: F0.1\n", 1), "",
			"error: docs/roadmap/features.yaml:22 F0.1: duplicate feature id"},
		{"missing spec file", withSpec("docs/features/F0.2-gone.md"), "",
			"error: docs/roadmap/features.yaml:22 F0.2: spec docs/features/F0.2-gone.md does not exist"},
		{"spec named after another id", withSpec("docs/features/F0.1-schema.md"), "docs/features/F0.1-schema.md",
			"error: docs/roadmap/features.yaml:22 F0.2: spec docs/features/F0.1-schema.md" + mismatch},
		{"spec outside docs/features", withSpec("docs/adr/0001-first-adr.md"), "",
			"error: docs/roadmap/features.yaml:22 F0.2: spec docs/adr/0001-first-adr.md" + mismatch},
		{"well named spec outside docs/features", withSpec("docs/adr/F0.2-x.md"), "docs/adr/F0.2-x.md",
			"error: docs/roadmap/features.yaml:22 F0.2: spec docs/adr/F0.2-x.md" + mismatch},
		{"spec file of an unregistered id", validFeatures, "docs/features/F9.9-ghost.md",
			"error: docs/features/F9.9-ghost.md: spec id F9.9 is not in docs/roadmap/features.yaml"},
		{"spec file without an id", validFeatures, "docs/features/notes.md",
			"error: docs/features/notes.md: spec file name does not start with a feature id"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := fixture(t, tc.features, validPhases, taggedTest)
			if tc.file != "" {
				writeFile(t, root, tc.file, "# spec\n")
			}
			failed, out := runCheck(t, root, writeStatus)
			if !failed || !strings.Contains(out, tc.want+"\n") {
				t.Fatalf("want failure with %q, got failed=%v:\n%s", tc.want, failed, out)
			}
			if _, err := os.Stat(filepath.Join(root, feedPath)); !os.IsNotExist(err) {
				t.Fatalf("an invalid registry must not be published: %v", err)
			}
		})
	}
}

func TestDerivedEntryMayShareItsParentsSpec(t *testing.T) {
	features := validFeatures + `  - {id: F0.2a, name: "Slice", kind: derived, parent: F0.2, phase: 0, priority: P1, status: in_progress, owner_package: cli, spec: docs/features/F0.2-validator.md}
`
	root := fixture(t, features, validPhases, taggedTest)
	writeFile(t, root, "docs/features/F0.2-validator.md", "# spec\n")
	if failed, out := runCheck(t, root, writeStatus); failed {
		t.Fatalf("run failed:\n%s", out)
	}
}

// roadmap: REL2-AC3
func TestStaleOrMissingFeedFailsVerification(t *testing.T) {
	const stale = "error: docs/roadmap.json: out of date; run `make roadmap` and commit the result\n"
	cases := []struct {
		name   string
		change func(t *testing.T, root string)
	}{
		{"status changed in the registry", func(t *testing.T, root string) {
			writeFile(t, root, featuresPath, strings.Replace(validFeatures, "status: in_progress", "status: partial", 1))
		}},
		{"file edited by hand", func(t *testing.T, root string) {
			writeFile(t, root, feedPath, readFeed(t, root)+"\n")
		}},
		{"file missing", func(t *testing.T, root string) {
			if err := os.Remove(filepath.Join(root, feedPath)); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := fixture(t, validFeatures, validPhases, taggedTest)
			runCheck(t, root, writeStatus)
			tc.change(t, root)
			failed, out := runCheck(t, root, verifyStatus)
			if !failed || !strings.Contains(out, stale) {
				t.Fatalf("want a stale feed error, got failed=%v:\n%s", failed, out)
			}
		})
	}
}

// roadmap: REL2-AC3
func TestCommittedFeedMatchesTheRegistry(t *testing.T) {
	root := filepath.Join("..", "..")
	reg, phases, err := loadRegistry(root)
	if err != nil {
		t.Fatal(err)
	}
	want, err := renderFeed(reg, phases)
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(root, feedPath))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("%s is out of date; run `make roadmap`", feedPath)
	}
}
