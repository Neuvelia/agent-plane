package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/Neuvelia/tarmind/internal/adapter/yamlgraph"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	goruntime "runtime"
	"slices"
	"sort"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/Neuvelia/tarmind/internal/adapter/yamlgraph/edit"
	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

// F2.12: the graph templates offered by "New graph" are ordinary graph files.
// These tests are the contract that every template parses, validates with
// exactly the diagnostics its index declares, and breaks no safety rule.

const templateDir = "../../.agents/templates"

type templateIndex struct {
	Version   int             `json:"version"`
	Templates []templateEntry `json:"templates"`
}

type templateEntry struct {
	ID           string   `json:"id"`
	File         string   `json:"file"`
	Requires     []string `json:"requires"`
	Platforms    []string `json:"platforms"`
	Placeholders []struct {
		Path   string `json:"path"`
		Marker string `json:"marker"`
	} `json:"placeholders"`
	ExpectedDiagnostics []struct {
		Code string `json:"code"`
		Path string `json:"path"`
	} `json:"expected_diagnostics"`
}

func loadTemplateIndex(t *testing.T) templateIndex {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(templateDir, "index.json"))
	if err != nil {
		t.Fatal(err)
	}
	var idx templateIndex
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(&idx); err != nil {
		t.Fatalf("index.json: %v", err)
	}
	if idx.Version != 1 || len(idx.Templates) != 14 {
		t.Fatalf("index version %d with %d templates, want version 1 with 14", idx.Version, len(idx.Templates))
	}
	return idx
}

type loadedTemplate struct {
	entry templateEntry
	text  []byte
	def   *graph.Definition
}

func loadTemplates(t *testing.T) []loadedTemplate {
	t.Helper()
	var out []loadedTemplate
	for _, e := range loadTemplateIndex(t).Templates {
		text, err := os.ReadFile(filepath.Join(templateDir, e.File))
		if err != nil {
			t.Fatal(err)
		}
		def, err := yamlgraph.Parse(text)
		if err != nil {
			t.Fatalf("%s: %v", e.File, err)
		}
		out = append(out, loadedTemplate{entry: e, text: text, def: def})
	}
	return out
}

func TestTemplateIndexMatchesTheDirectory(t *testing.T) {
	idx := loadTemplateIndex(t)
	var named []string
	seen := map[string]bool{}
	allowedRequires := map[string]bool{"git": true, "agent": true}
	for _, e := range idx.Templates {
		if seen[e.ID] {
			t.Fatalf("duplicate template id %q", e.ID)
		}
		seen[e.ID] = true
		if e.File != e.ID+".yaml" {
			t.Errorf("%s: file %q, want %q", e.ID, e.File, e.ID+".yaml")
		}
		named = append(named, e.File)
		for _, r := range e.Requires {
			if !allowedRequires[r] {
				t.Errorf("%s: unknown requirement %q", e.ID, r)
			}
		}
		want := []string{"linux", "darwin"}
		if _, windows := windowsTemplates[e.ID]; windows {
			want = []string{"windows"}
		}
		if !reflect.DeepEqual(e.Platforms, want) {
			t.Errorf("%s: platforms %v", e.ID, e.Platforms)
		}
		for _, p := range e.Placeholders {
			if p.Marker != "FILL" {
				t.Errorf("%s: placeholder marker %q", e.ID, p.Marker)
			}
		}
	}
	files, _ := filepath.Glob(filepath.Join(templateDir, "*.yaml"))
	var onDisk []string
	for _, f := range files {
		onDisk = append(onDisk, filepath.Base(f))
	}
	sort.Strings(named)
	sort.Strings(onDisk)
	if !reflect.DeepEqual(named, onDisk) {
		t.Fatalf("index names %v, directory has %v", named, onDisk)
	}
}

func TestTemplatesFollowTheFileRules(t *testing.T) {
	for _, tpl := range loadTemplates(t) {
		id, text := tpl.entry.ID, tpl.text
		if len(text) > 8192 {
			t.Errorf("%s: %d bytes, limit 8192", id, len(text))
		}
		if !utf8.Valid(text) || bytes.HasPrefix(text, []byte("\xef\xbb\xbf")) || bytes.Contains(text, []byte("\r")) {
			t.Errorf("%s: must be UTF-8 without BOM and with LF line endings", id)
		}
		if !bytes.HasPrefix(text, []byte("# Template: ")) {
			t.Errorf("%s: must start with a '# Template: ' header comment", id)
		}
		if got := regexp.MustCompile(`(?m)^id: .*$`).FindAll(text, -1); len(got) != 1 || string(got[0]) != "id: "+id {
			t.Errorf("%s: want exactly one top-level line %q, got %q", id, "id: "+id, got)
		}
		if tpl.def.ID != id || tpl.def.SchemaVersion != 0 || strings.TrimSpace(tpl.def.Name) == "" {
			t.Errorf("%s: id %q, schema %d, name %q", id, tpl.def.ID, tpl.def.SchemaVersion, tpl.def.Name)
		}
		if reasons := edit.Inspect(text); len(reasons) != 0 {
			t.Errorf("%s: canvas would be read-only: %v", id, reasons)
		}
		res, err := edit.Apply(text, nil)
		if err != nil || !bytes.Equal(res.Text, text) {
			t.Errorf("%s: a no-op edit must return the same bytes (err %v)", id, err)
		}
		nodes := asMap(asMap(tpl.def.Metadata["layout"])["nodes"])
		for nodeID := range tpl.def.Nodes {
			if _, ok := nodes[nodeID]; !ok {
				t.Errorf("%s: node %q has no metadata.layout position", id, nodeID)
			}
		}
	}
}

// The desktop picker's draft is the template with its id line replaced
// (desktop/src/templates.ts); the engine must treat that draft as an ordinary,
// editable graph: canvas not read-only and a no-op edit returns the same bytes.
// roadmap: F2.1-AC1, F2.12-AC1
func TestTemplateDraftsOpenEditableAndRoundTrip(t *testing.T) {
	for _, tpl := range loadTemplates(t) {
		id := tpl.entry.ID
		line := []byte("id: " + id + "\n")
		if bytes.Count(tpl.text, line) != 1 {
			t.Fatalf("%s: want one %q line", id, line)
		}
		draft := bytes.Replace(tpl.text, line, []byte("id: my-new-graph\n"), 1)
		if reasons := edit.Inspect(draft); len(reasons) != 0 {
			t.Errorf("%s draft: canvas would be read-only: %v", id, reasons)
		}
		res, err := edit.Apply(draft, nil)
		if err != nil || !bytes.Equal(res.Text, draft) {
			t.Errorf("%s draft: a no-op edit must return the same bytes (err %v)", id, err)
		}
	}
}

type diagKey struct{ Code, Path string }

// templateWants returns the entry's declared warnings (warnings true) or its
// declared errors, sorted like diagKeys.
func templateWants(entry templateEntry, warnings bool) []diagKey {
	out := []diagKey{}
	for _, d := range entry.ExpectedDiagnostics {
		if strings.HasPrefix(d.Code, "W_") == warnings {
			out = append(out, diagKey{d.Code, d.Path})
		}
	}
	sort.Slice(out, func(i, j int) bool { return fmt.Sprint(out[i]) < fmt.Sprint(out[j]) })
	return out
}

func diagKeys(diags []graph.Diagnostic) []diagKey {
	out := []diagKey{}
	for _, d := range diags {
		out = append(out, diagKey{d.Code, d.Location.Path})
	}
	sort.Slice(out, func(i, j int) bool { return fmt.Sprint(out[i]) < fmt.Sprint(out[j]) })
	return out
}

func TestTemplatesValidateWithExactlyTheDeclaredDiagnostics(t *testing.T) {
	for _, tpl := range loadTemplates(t) {
		want := []diagKey{}
		for _, d := range tpl.entry.ExpectedDiagnostics {
			want = append(want, diagKey{d.Code, d.Path})
		}
		sort.Slice(want, func(i, j int) bool { return fmt.Sprint(want[i]) < fmt.Sprint(want[j]) })
		if got := diagKeys(validateGraph(tpl.def).Diagnostics); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: diagnostics %v, want %v", tpl.entry.ID, got, want)
		}
		if len(tpl.entry.Placeholders) == 0 && len(want) != 0 {
			t.Errorf("%s: a template without placeholders must validate with no diagnostic", tpl.entry.ID)
		}
	}
}

// The CLI command is the one a person runs; its exit status must agree.
func TestTemplateValidateCommandExitStatus(t *testing.T) {
	for _, tpl := range loadTemplates(t) {
		code, _, _ := invoke(t, context.Background(), "graph", "validate", filepath.Join(templateDir, tpl.entry.File))
		// Warnings never block: only a declared error makes the command fail.
		if want := map[bool]int{true: 0, false: 3}[len(templateWants(tpl.entry, false)) == 0]; code != want {
			t.Errorf("%s: graph validate exit %d, want %d", tpl.entry.ID, code, want)
		}
	}
}

func TestTemplatePlaceholdersAreMarkedAndAreTheOnlyGap(t *testing.T) {
	workspace, err := filepath.Abs(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, tpl := range loadTemplates(t) {
		id := tpl.entry.ID
		marks := regexp.MustCompile(`(?m)^\s+(\w+): "" # FILL: \S.*$`).FindAllSubmatch(tpl.text, -1)
		if got := bytes.Count(tpl.text, []byte("# FILL:")); got != len(marks) || got != len(tpl.entry.Placeholders) {
			t.Fatalf("%s: %d FILL comments, %d well-formed, %d placeholders", id, got, len(marks), len(tpl.entry.Placeholders))
		}
		for i, p := range tpl.entry.Placeholders {
			parts := strings.Split(p.Path, ".")
			if len(parts) != 4 || parts[0] != "nodes" || parts[2] != "config" || parts[3] != string(marks[i][1]) {
				t.Fatalf("%s: placeholder %q does not match FILL line %q", id, p.Path, marks[i][0])
			}
			node := tpl.def.Nodes[parts[1]]
			if v, ok := node.Config[parts[3]]; !ok || v != "" {
				t.Fatalf("%s: %s must be the empty string, is %#v", id, p.Path, v)
			}
			node.Config[parts[3]] = map[string]string{"adapter": "codex", "workspace": workspace}[parts[3]]
		}
		// Once filled, exactly the declared warnings remain and no error.
		if diags, want := diagKeys(validateGraph(tpl.def).Diagnostics), templateWants(tpl.entry, true); !reflect.DeepEqual(diags, want) {
			t.Errorf("%s: filled template reports %v, want only the declared warnings %v", id, diags, want)
		}
	}
}

// roadmap: F2.12-AC4
// A bundled graph is for any AI agent: no file names a product, and an agent
// node leaves the adapter for the person to choose.
func TestTemplatesNameNoAgent(t *testing.T) {
	product := regexp.MustCompile(`(?i)codex|claude|cursor|gemini|grok|copilot|opencode|anthropic|openai`)
	for _, tpl := range loadTemplates(t) {
		if found := product.Find(tpl.text); found != nil {
			t.Errorf("%s names %q", tpl.entry.ID, found)
		}
		hasAgent := false
		for nodeID, n := range tpl.def.Nodes {
			if n.Type != "agent" {
				continue
			}
			hasAgent = true
			if n.Config["adapter"] != "" {
				t.Errorf("%s: %s names an adapter", tpl.entry.ID, nodeID)
			}
			if path := "nodes." + nodeID + ".config.adapter"; !hasPlaceholder(tpl.entry, path) {
				t.Errorf("%s: %s is not a placeholder", tpl.entry.ID, path)
			}
		}
		if requires := slices.Contains(tpl.entry.Requires, "agent"); requires != hasAgent {
			t.Errorf("%s: requires %v, has an agent node: %v", tpl.entry.ID, tpl.entry.Requires, hasAgent)
		}
	}
}

func hasPlaceholder(entry templateEntry, path string) bool {
	for _, p := range entry.Placeholders {
		if p.Path == path {
			return true
		}
	}
	return false
}

// agentChoices is every choice "New graph" can fill in: an adapter of the
// production table and the at most one environment name the desktop writes for
// it (desktop/src/templateAgent.ts). OpenCode has no fixed name; one stands for
// whichever the person listed.
func agentChoices() map[string][][]string {
	choices := map[string][][]string{
		"codex":    {nil, {"HOME"}, {"CODEX_HOME"}},
		"opencode": {nil, {"OPENROUTER_API_KEY"}},
	}
	for _, row := range installedAdapters() {
		for _, name := range row.providerEnv {
			choices[string(row.id)] = append(choices[string(row.id)], []string{name})
		}
	}
	return choices
}

// The draft "New graph" makes from an agent template: the chosen repository, the
// chosen AI agent and the names it signs in with, sent as ordinary edits before
// the first save. Through the real edit operations only the declared warnings
// remain, the template's own name and the placeholder comments are kept and the
// safety rules still hold.
// roadmap: F2.12-AC5, F2.13-AC6
func TestFilledAgentDraftsValidateAndKeepTheSafetyRules(t *testing.T) {
	t.Parallel()
	root := jsonValue(t, mustAbs(t))
	choices := agentChoices()
	if len(choices) != len(installedAdapters()) {
		t.Fatalf("choices cover %d adapters, the table has %d", len(choices), len(installedAdapters()))
	}
	filled := 0
	for _, tpl := range loadTemplates(t) {
		if len(tpl.entry.Placeholders) == 0 {
			continue
		}
		filled++
		draft := draftOf(tpl)
		for adapter, refSets := range choices {
			for _, refs := range refSets {
				ops := append(fillOps(tpl.entry, "workspace", root), fillOps(tpl.entry, "adapter", jsonValue(t, adapter))...)
				if refs != nil {
					ops = append(ops, fillOps(tpl.entry, "environment_refs", jsonValue(t, refs))...)
				}
				assertFilledDraft(t, tpl, draft, ops, adapter, refs)
			}
		}
	}
	if filled == 0 {
		t.Fatal("no template has a placeholder")
	}
}

func assertFilledDraft(t *testing.T, tpl loadedTemplate, draft []byte, ops []edit.Op, adapter string, refs []string) {
	t.Helper()
	entry := tpl.entry
	label := fmt.Sprintf("%s with %s %v", entry.ID, adapter, refs)
	res, err := edit.Apply(draft, ops)
	if err != nil {
		t.Fatalf("%s: edit refused: %v", label, err)
	}
	def, err := yamlgraph.Parse(res.Text)
	if err != nil {
		t.Fatalf("%s: filled draft does not parse: %v\n%s", label, err, res.Text)
	}
	if got, want := diagKeys(validateGraph(def).Diagnostics), templateWants(entry, true); !reflect.DeepEqual(got, want) {
		t.Errorf("%s: diagnostics %v, want %v", label, got, want)
	}
	if got := brokenRules(res.Text, def, filledAgentRule); len(got) != 0 {
		t.Errorf("%s: breaks safety rules %v", label, got)
	}
	if got, want := bytes.Count(res.Text, []byte("# FILL:")), len(entry.Placeholders); got != want {
		t.Errorf("%s: %d FILL comments, want %d", label, got, want)
	}
	if def.Name != tpl.def.Name {
		t.Errorf("%s: name %q, want the template's %q", label, def.Name, tpl.def.Name)
	}
	for _, n := range def.Nodes {
		if n.Type != "agent" {
			continue
		}
		names, err := agent.EnvironmentRefs(n)
		if err != nil || n.Config["adapter"] != adapter || !slices.Equal(names, refs) {
			t.Errorf("%s: adapter %v, refs %v (%v)", label, n.Config["adapter"], names, err)
		}
	}
}

// S3 for a filled draft: two sign-in names break it for every adapter that could
// be given two (ADR-0089 decisions 3 and 6).
// roadmap: F2.12-AC5
func TestFilledAgentDraftWithTwoSignInNamesBreaksTheSafetyRules(t *testing.T) {
	pairs := map[string][]string{
		"codex":    {"HOME", "CODEX_HOME"},
		"claude":   {"ANTHROPIC_API_KEY", "CLAUDE_CODE_OAUTH_TOKEN"},
		"opencode": {"OPENROUTER_API_KEY", "OPENAI_API_KEY"},
	}
	for _, tpl := range loadTemplates(t) {
		if !hasPlaceholder(tpl.entry, "nodes.fix.config.adapter") {
			continue
		}
		for adapter, refs := range pairs {
			ops := append(fillOps(tpl.entry, "adapter", jsonValue(t, adapter)), fillOps(tpl.entry, "environment_refs", jsonValue(t, refs))...)
			res, err := edit.Apply(draftOf(tpl), ops)
			if err != nil {
				t.Fatalf("%s: edit refused: %v", adapter, err)
			}
			def, err := yamlgraph.Parse(res.Text)
			if err != nil {
				t.Fatalf("%s: %v", adapter, err)
			}
			if got := brokenRules(res.Text, def, filledAgentRule); !slices.Equal(got, []string{"S3"}) {
				t.Errorf("%s with %v breaks %v, want S3", adapter, refs, got)
			}
		}
		return
	}
	t.Fatal("no template has the fix agent node")
}

// With "Choose later" for the agent, a chosen repository alone leaves the
// declared diagnostics, one per agent node.
// roadmap: F2.13-AC6
func TestTemplateRepositoryFillAloneLeavesTheAgentToChoose(t *testing.T) {
	root := jsonValue(t, mustAbs(t))
	for _, tpl := range loadTemplates(t) {
		if len(tpl.entry.Placeholders) == 0 {
			continue
		}
		draft := draftOf(tpl)
		res, err := edit.Apply(draft, fillOps(tpl.entry, "workspace", root))
		if err != nil {
			t.Fatalf("%s: fill edit refused: %v", tpl.entry.ID, err)
		}
		assertOnlyPlaceholderLinesChanged(t, tpl.entry.ID, draft, res.Text, len(tpl.entry.ExpectedDiagnostics))
		def, err := yamlgraph.Parse(res.Text)
		if err != nil {
			t.Fatalf("%s: filled draft does not parse: %v", tpl.entry.ID, err)
		}
		want := []diagKey{}
		for _, d := range tpl.entry.ExpectedDiagnostics {
			want = append(want, diagKey{d.Code, d.Path})
		}
		if got := diagKeys(validateGraph(def).Diagnostics); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: diagnostics %v, want %v", tpl.entry.ID, got, want)
		}
	}
}

func draftOf(tpl loadedTemplate) []byte {
	return bytes.Replace(tpl.text, []byte("id: "+tpl.entry.ID+"\n"), []byte("id: my-new-graph\n"), 1)
}

// fillOps sets config[key] on every agent node the index lists a placeholder for.
func fillOps(entry templateEntry, key string, value json.RawMessage) []edit.Op {
	var ops []edit.Op
	for _, p := range entry.Placeholders {
		parts := strings.Split(p.Path, ".")
		if parts[3] != "workspace" {
			continue
		}
		ops = append(ops, edit.Op{Op: edit.OpSetConfig, Node: parts[1], Path: []string{key}, Value: value})
	}
	return ops
}

func jsonValue(t *testing.T, v any) json.RawMessage {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func mustAbs(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func assertOnlyPlaceholderLinesChanged(t *testing.T, id string, before, after []byte, placeholders int) {
	t.Helper()
	was, now := strings.Split(string(before), "\n"), strings.Split(string(after), "\n")
	if len(was) != len(now) {
		t.Fatalf("%s: fill changed the line count from %d to %d", id, len(was), len(now))
	}
	changed := 0
	for i := range was {
		if was[i] == now[i] {
			continue
		}
		changed++
		_, comment, marked := strings.Cut(was[i], " # FILL:")
		if !marked || !strings.HasSuffix(now[i], " # FILL:"+comment) {
			t.Errorf("%s: line %d changed from %q to %q", id, i+1, was[i], now[i])
		}
	}
	if changed != placeholders {
		t.Errorf("%s: %d lines changed, want %d", id, changed, placeholders)
	}
}

func TestAgentTemplateScopeIsConsistentAndGuardedByApproval(t *testing.T) {
	for _, tpl := range loadTemplates(t) {
		for nodeID, n := range tpl.def.Nodes {
			if n.Type != "agent" {
				continue
			}
			if n.Loop == nil || !reflect.DeepEqual(n.Config["allowed_paths"], n.Loop.Gate.Config["allowed_paths"]) {
				t.Errorf("%s: %s allowed_paths must equal its gate's", tpl.entry.ID, nodeID)
			}
			// The agent must depend on a human decision, so no model call happens
			// before a person approves it (owner decision 2026-11-15).
			guarded := false
			for _, e := range tpl.def.Edges {
				src := strings.SplitN(string(e.From), ".", 2)[0]
				if strings.HasPrefix(string(e.To), nodeID+".inputs.") && tpl.def.Nodes[src].Type == "human" {
					guarded = true
				}
			}
			if !guarded {
				t.Errorf("%s: agent %s does not wait for a human approval", tpl.entry.ID, nodeID)
			}
		}
	}
}

// The domain templates (fix issue, code review, dependency update, repo audit,
// write tests, update docs, two reviews) share one shape: a deterministic scope gate inside a bounded loop, and a
// person who sees the agent's output before anything is recorded.
func TestDomainTemplatesAreBoundedGatedAndReviewedByAPerson(t *testing.T) {
	readOnly := map[string]bool{"code-review": true, "repo-audit": true, "two-reviews": true}
	domain := map[string]bool{"fix-issue": true, "code-review": true, "dependency-update": true, "repo-audit": true, "write-tests": true, "update-docs": true, "two-reviews": true}
	seen := 0
	for _, tpl := range loadTemplates(t) {
		id := tpl.entry.ID
		if !domain[id] {
			continue
		}
		seen++
		agents := map[string]bool{}
		for nodeID, n := range tpl.def.Nodes {
			if n.Type != "agent" {
				continue
			}
			agents[nodeID] = true
			if n.Loop == nil || n.Loop.MaxAttempts != 3 || n.Loop.Gate.Config["kind"] != "reported_file_scope" {
				t.Errorf("%s: agent %s needs a bounded loop (3) with a reported_file_scope gate", id, nodeID)
				continue
			}
			paths, _ := n.Config["allowed_paths"].([]any)
			if readOnly[id] && len(paths) != 0 {
				t.Errorf("%s: a read-only template must have empty allowed_paths, has %v", id, paths)
			}
			if !readOnly[id] && len(paths) == 0 {
				t.Errorf("%s: a changing template must name allowed_paths", id)
			}
		}
		reviewed := map[string]bool{}
		for _, e := range tpl.def.Edges {
			src := strings.SplitN(string(e.From), ".", 2)[0]
			dst := strings.SplitN(string(e.To), ".", 2)[0]
			if agents[src] && tpl.def.Nodes[dst].Type == "human" {
				reviewed[src] = true
			}
		}
		if len(agents) == 0 || !reflect.DeepEqual(reviewed, agents) {
			t.Errorf("%s: every agent's output must reach a human node (agents %v, reviewed %v)", id, agents, reviewed)
		}
	}
	if seen != len(domain) {
		t.Fatalf("found %d of %d domain templates", seen, len(domain))
	}
}

// A template with two agents says they work at the same time. In one checkout the
// scheduler would run them one after another (ADR-0015), so each must have its
// own worktree, and neither may depend on the other.
// roadmap: F2.12-AC8
func TestTwoAgentTemplatesCanRunTheirAgentsAtTheSameTime(t *testing.T) {
	found := 0
	for _, tpl := range loadTemplates(t) {
		agents := map[string]bool{}
		for nodeID, n := range tpl.def.Nodes {
			if n.Type == "agent" {
				agents[nodeID] = true
			}
		}
		if len(agents) < 2 {
			continue
		}
		found++
		for nodeID := range agents {
			if got := tpl.def.Nodes[nodeID].Config["isolation"]; got != "worktree" {
				t.Errorf("%s: %s has isolation %v, want worktree", tpl.entry.ID, nodeID, got)
			}
		}
		for _, e := range tpl.def.Edges {
			src := strings.SplitN(string(e.From), ".", 2)[0]
			dst := strings.SplitN(string(e.To), ".", 2)[0]
			if agents[src] && agents[dst] {
				t.Errorf("%s: %s waits for %s", tpl.entry.ID, dst, src)
			}
		}
	}
	if found == 0 {
		t.Fatal("no template has two agents")
	}
}

// --- Safety rules S1-S7 (F2.12 requirement 6) ---

var (
	shMetachars   = []string{"`", "$(", ">", "<", "|", "&"}
	shDeniedWords = regexp.MustCompile(`\b(rm|mv|cp|dd|ln|chmod|chown|sudo|su|curl|wget|nc|ncat|ssh|scp|rsync|git|eval|exec|source|kill|mkfs|npm|pip|go|docker)\b`)
	shVariable    = regexp.MustCompile(`\$\{?([A-Za-z_][A-Za-z0-9_]*)`)
	shVarRef      = regexp.MustCompile(`^\$(\{[A-Za-z_][A-Za-z0-9_]*\}|[A-Za-z_][A-Za-z0-9_]*)`)
	secretValue   = regexp.MustCompile(`sk-|ghp_|github_pat_|AKIA[0-9A-Z]{16}|xox[abp]-|-----BEGIN`)
)

// agentRule reports whether an agent node's environment_refs (S3) and adapter
// (S7) are acceptable.
type agentRule func(n graph.NodeDefinition) (s3, s7 bool)

// templateAgentRule is S3 and S7 for a bundled file: it names no adapter and no
// environment variable (ADR-0089).
func templateAgentRule(n graph.NodeDefinition) (bool, bool) {
	_, refs := n.Config["environment_refs"]
	return !refs, n.Config["adapter"] == ""
}

// filledAgentRule is S3 and S7 for the draft the person's choice filled: an
// adapter of the production table and at most one sign-in name of that adapter.
func filledAgentRule(n graph.NodeDefinition) (bool, bool) {
	adapter, _ := n.Config["adapter"].(string)
	allowed, known := agentChoices()[adapter]
	names, err := agent.EnvironmentRefs(n)
	_, present := n.Config["environment_refs"]
	ok := !present || err == nil && slices.ContainsFunc(allowed, func(a []string) bool { return a != nil && slices.Equal(a, names) })
	return ok, known
}

// safetyViolations returns the ids of the rules a bundled file breaks.
func safetyViolations(text []byte, def *graph.Definition) []string {
	return brokenRules(text, def, templateAgentRule)
}

func brokenRules(text []byte, def *graph.Definition, rule agentRule) []string {
	bad := map[string]bool{}
	agents := 0
	for _, n := range def.Nodes {
		if n.Loop != nil && (n.Loop.MaxAttempts < 1 || n.Loop.MaxAttempts > 3) {
			bad["S7"] = true
		}
		switch n.Type {
		case "shell":
			cmd, _ := n.Config["command"].(string)
			if cmd != "/usr/bin/printf" && cmd != "/bin/sh" && cmd != powershell {
				bad["S1"] = true
			}
			if cmd == "/bin/sh" && !safeShellScript(n) || cmd == powershell && !safePowerShellScript(n) {
				bad["S2"] = true
			}
			for _, k := range []string{"cwd", "env", "env_allowlist"} {
				if _, ok := n.Config[k]; ok {
					bad["S3"] = true
				}
			}
		case "agent":
			agents++
			s3, s7 := rule(n)
			if _, ok := n.Config["context_refs"]; ok || !s3 {
				bad["S3"] = true
			}
			if !s7 {
				bad["S7"] = true
			}
		case "gate":
			if k := n.Config["kind"]; k == "command" || k == "changed_files_scope" {
				bad["S4"] = true
			}
		case "human":
		default:
			// A node type these rules do not know cannot be shown safe.
			bad["unknown_type"] = true
		}
		if n.Loop != nil {
			if k := n.Loop.Gate.Config["kind"]; k == "command" || k == "changed_files_scope" {
				bad["S4"] = true
			}
		}
	}
	if agents > 2 {
		bad["S7"] = true
	}
	if bytes.Contains(text, []byte("://")) || bytes.Contains(text, []byte("git@")) || bytes.Contains(text, []byte("www.")) {
		bad["S5"] = true
	}
	if secretValue.Match(text) || hasSecretKey(def.Metadata) {
		bad["S6"] = true
	}
	for _, n := range def.Nodes {
		if hasSecretKey(n.Config) || (n.Loop != nil && hasSecretKey(n.Loop.Gate.Config)) {
			bad["S6"] = true
		}
	}
	out := []string{}
	for k := range bad {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// hasSecretKey walks a parsed YAML value, so block and flow mappings are
// treated alike, and reports a key named like a secret (S6).
func hasSecretKey(v any) bool {
	if m := asMap(v); m != nil {
		for k, child := range m {
			switch strings.ToLower(k) {
			case "token", "secret", "password", "api_key":
				return true
			}
			if hasSecretKey(child) {
				return true
			}
		}
		return false
	}
	if list, ok := v.([]any); ok {
		for _, child := range list {
			if hasSecretKey(child) {
				return true
			}
		}
	}
	return false
}

// asMap reads a nested YAML mapping, which graph.Parse may return as one of
// its named map types.
func asMap(v any) map[string]any {
	switch m := v.(type) {
	case map[string]any:
		return m
	case graph.Metadata:
		return m
	case graph.NodeConfig:
		return m
	}
	return nil
}

func safeShellScript(n graph.NodeDefinition) bool {
	args, _ := n.Config["args"].([]any)
	if len(args) != 2 || args[0] != "-c" {
		return false
	}
	script, ok := args[1].(string)
	if !ok {
		return false
	}
	for _, m := range shMetachars {
		if strings.Contains(script, m) {
			return false
		}
	}
	if shDeniedWords.MatchString(script) {
		return false
	}
	allowed := map[string]bool{"TARMIND_ATTEMPT": true}
	for _, v := range asMap(n.Config["input_env"]) {
		if s, ok := v.(string); ok {
			allowed[s] = true
		}
	}
	for _, m := range shVariable.FindAllStringSubmatch(script, -1) {
		if !allowed[m[1]] {
			return false
		}
	}
	return shellCommandWordsAllowed(script)
}

// powershell is the one Windows executable S1 allows, by its full path.
const powershell = `C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe`

// psTerm is a single-quoted literal (PowerShell expands nothing in it) or a
// reference to an environment variable. A literal is printable ASCII only:
// PowerShell also ends it at the quotes U+2018 to U+201B.
const psTerm = `(?:'[ -&(-~]*'|\$env:[A-Za-z_][A-Za-z0-9_]*)`

var (
	psScript = regexp.MustCompile(`^\[Console\]::Out\.Write\(` + psTerm + `(?: \+ ` + psTerm + `)*\)$`)
	psTerms  = regexp.MustCompile(psTerm)
)

// safePowerShellScript is S2 for Windows: no profile is loaded and the script is
// one write to standard output of literals and declared input variables.
func safePowerShellScript(n graph.NodeDefinition) bool {
	args, _ := n.Config["args"].([]any)
	if len(args) != 4 || args[0] != "-NoProfile" || args[1] != "-NonInteractive" || args[2] != "-Command" {
		return false
	}
	script, ok := args[3].(string)
	if !ok || !psScript.MatchString(script) {
		return false
	}
	declared := map[string]bool{}
	for _, v := range asMap(n.Config["input_env"]) {
		if s, ok := v.(string); ok {
			declared["$env:"+s] = true
		}
	}
	for _, term := range psTerms.FindAllString(script, -1) {
		if strings.HasPrefix(term, "$") && !declared[term] {
			return false
		}
	}
	return true
}

// shBuiltins is the S2 allowlist. An empty child environment does not stop
// /bin/sh from finding programs (dash falls back to a default PATH), so every
// command word must be one of these builtins or keywords; anything else,
// including an absolute path, is rejected.
var shBuiltins = map[string]bool{
	"printf": true, "echo": true, "test": true, "[": true, "]": true,
	"if": true, "then": true, "else": true, "fi": true,
}

// shellCommandWordsAllowed tokenizes script and reports whether every word in
// command position is an unquoted allowlisted builtin. It accepts only the
// syntax the templates use: words, single- and double-quoted strings,
// $NAME/${NAME} references, and the separators ";" and newline. Any other
// unquoted character (subshells, globs, redirection, comments, escapes) is
// rejected rather than interpreted.
func shellCommandWordsAllowed(script string) bool {
	const plain = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_-.,:=%+/[]"
	cmdPos := true
	i := 0
	for i < len(script) {
		c := script[i]
		switch {
		case c == ' ' || c == '\t':
			i++
			continue
		case c == ';' || c == '\n':
			cmdPos = true
			i++
			continue
		}
		// Read one word.
		var word strings.Builder
		quoted := false
		for i < len(script) {
			c = script[i]
			if c == ' ' || c == '\t' || c == ';' || c == '\n' {
				break
			}
			switch {
			case c == '\'':
				end := strings.IndexByte(script[i+1:], '\'')
				if end < 0 {
					return false
				}
				quoted = true
				i += end + 2
			case c == '"':
				j := i + 1
				for j < len(script) && script[j] != '"' {
					if script[j] == '\\' {
						j++
					}
					j++
				}
				if j >= len(script) {
					return false
				}
				quoted = true
				i = j + 1
			case c == '$':
				m := shVarRef.FindString(script[i:])
				if m == "" {
					return false
				}
				quoted = true // a variable never names a builtin
				i += len(m)
			case strings.IndexByte(plain, c) >= 0:
				word.WriteByte(c)
				i++
			default:
				return false
			}
		}
		if cmdPos {
			if quoted || !shBuiltins[word.String()] {
				return false
			}
			switch word.String() {
			case "if", "then", "else":
				continue // the next word is a command again
			}
			cmdPos = false
		}
	}
	return true
}

func TestTemplatesBreakNoSafetyRule(t *testing.T) {
	for _, tpl := range loadTemplates(t) {
		if got := safetyViolations(tpl.text, tpl.def); len(got) != 0 {
			t.Errorf("%s breaks safety rules %v", tpl.entry.ID, got)
		}
	}
}

// Each checker must reject a deliberately unsafe graph, or the test above
// proves nothing.
func TestSafetyRulesRejectUnsafeFixtures(t *testing.T) {
	const head = "schema_version: 0\nid: unsafe\ninputs: {}\nedges: []\noutputs: {}\nnodes:\n"
	shell := func(cfg string) string {
		return head + "  a:\n    type: shell\n    config:\n" + cfg + "    outputs:\n      stdout: {type: string}\n"
	}
	agent := func(extra string) string {
		return head + "  a:\n    type: agent\n    config:\n      adapter: \"\"\n      workspace: /tmp\n      task: t\n" + extra
	}
	ps := func(args string) string {
		return shell("      command: 'C:\\Windows\\System32\\WindowsPowerShell\\v1.0\\powershell.exe'\n      args: [" + args + "]\n")
	}
	const flags = `"-NoProfile", "-NonInteractive", "-Command", `
	cases := []struct{ rule, text string }{
		{"S1", shell("      command: powershell.exe\n      args: [\"x\"]\n")},
		{"S2", ps(`"-Command", "[Console]::Out.Write('x')"`)},
		{"S2", ps(flags + `"Remove-Item x"`)},
		{"S2", ps(flags + `"[Console]::Out.Write('x'); Remove-Item x"`)},
		{"S2", ps(flags + `"[Console]::Out.Write($env:HOME)"`)},
		{"S2", ps(flags + `"[Console]::Out.Write($(Remove-Item x))"`)},
		{"S2", ps(flags + `"[Console]::Out.Write('x\u2018); Remove-Item x; (\u2018')"`)},
		{"S1", shell("      command: /bin/rm\n      args: [\"-rf\", \"x\"]\n")},
		{"S1", shell("      command: printf\n      args: [\"x\"]\n")},
		{"S2", shell("      command: /bin/sh\n      args: [\"-c\", \"printf x > out\"]\n")},
		{"S2", shell("      command: /bin/sh\n      args: [\"-c\", \"printf x | cat\"]\n")},
		{"S2", shell("      command: /bin/sh\n      args: [\"-c\", \"echo $(id)\"]\n")},
		{"S2", shell("      command: /bin/sh\n      args: [\"-c\", \"rm x\"]\n")},
		{"S2", shell("      command: /bin/sh\n      args: [\"-c\", \"printf %s $HOME\"]\n")},
		{"S2", shell("      command: /bin/sh\n      args: [\"printf x\"]\n")},
		{"S2", shell("      command: /bin/sh\n      args: [\"-c\", \"unlink important.txt\"]\n")},
		{"S2", shell("      command: /bin/sh\n      args: [\"-c\", \"/usr/bin/find . -delete\"]\n")},
		{"S2", shell("      command: /bin/sh\n      args: [\"-c\", \"find . -delete\"]\n")},
		{"S2", shell("      command: /bin/sh\n      args: [\"-c\", \"tee out.txt\"]\n")},
		{"S2", shell("      command: /bin/sh\n      args: [\"-c\", \"python3 -c 'print(1)'\"]\n")},
		{"S2", shell("      command: /bin/sh\n      args: [\"-c\", \"/bin/printf x\"]\n")},
		{"S2", shell("      command: /bin/sh\n      args: [\"-c\", \"printf x; 'unlink' y\"]\n")},
		{"S2", shell("      command: /bin/sh\n      args: [\"-c\", \"if [ 1 ]; then unlink y; fi\"]\n")},
		{"S3", shell("      command: /usr/bin/printf\n      args: [\"x\"]\n      cwd: /tmp\n")},
		{"S3", shell("      command: /usr/bin/printf\n      args: [\"x\"]\n      env_allowlist: [HOME]\n")},
		{"S3", shell("      command: /usr/bin/printf\n      args: [\"x\"]\n      env: {A: b}\n")},
		{"S3", agent("      environment_refs: [HOME]\n")},
		{"S3", agent("      context_refs: [docs/a.md]\n")},
		{"S4", head + "  a:\n    type: gate\n    config:\n      check_id: c\n      kind: command\n"},
		{"S4", agent("      allowed_paths: []\n    loop:\n      max_attempts: 2\n      gate:\n        config: {check_id: c, kind: changed_files_scope}\n      bindings: []\n")},
		{"S5", shell("      command: /usr/bin/printf\n      args: [\"see https://example.com\"]\n")},
		{"S5", shell("      command: /usr/bin/printf\n      args: [\"git@host:repo\"]\n")},
		{"S6", shell("      command: /usr/bin/printf\n      args: [\"ghp_abcdef\"]\n")},
		{"S6", shell("      command: /usr/bin/printf\n      args: [\"AKIAABCDEFGHIJKLMNOP\"]\n")},
		{"S6", shell("      command: /usr/bin/printf\n      args: [\"x\"]\n      password: hunter2\n")},
		{"S6", shell("      command: /usr/bin/printf\n      args: [\"x\"]\n      extra: {nested: [{Api_Key: x}]}\n")},
		{"S6", head + "  a:\n    type: gate\n    config: {check_id: c, kind: json_predicate, token: x}\n"},
		{"unknown_type", head + "  a:\n    type: code\n    config: {}\n"},
		{"S7", agent("      allowed_paths: []\n    loop:\n      max_attempts: 5\n      gate:\n        config: {check_id: c, kind: json_predicate}\n      bindings: []\n")},
		{"S7", strings.Replace(agent(""), `adapter: ""`, "adapter: codex", 1)},
		{"S3", agent("      environment_refs: [ANTHROPIC_API_KEY]\n")},
		{"S3", agent("      environment_refs: []\n")},
		{"S7", agent("  b:\n    type: agent\n    config:\n      adapter: \"\"\n      workspace: /tmp\n      task: t\n  c:\n    type: agent\n    config:\n      adapter: \"\"\n      workspace: /tmp\n      task: t\n")},
	}
	for _, c := range cases {
		def, err := yamlgraph.Parse([]byte(c.text))
		if err != nil {
			t.Fatalf("fixture for %s does not parse: %v\n%s", c.rule, err, c.text)
		}
		got := safetyViolations([]byte(c.text), def)
		found := false
		for _, r := range got {
			found = found || r == c.rule
		}
		if !found {
			t.Errorf("%s fixture not rejected (got %v):\n%s", c.rule, got, c.text)
		}
	}
}

// windowsTemplates names each Windows template and the one it mirrors.
var windowsTemplates = map[string]string{"parallel-windows": "parallel-shell", "human-approval-windows": "human-approval"}

// A Windows template does what its counterpart does: the same nodes, ports,
// edges, outputs and layout; only the command lines differ.
// roadmap: F2.12-AC2
func TestWindowsTemplatesMirrorTheirCounterparts(t *testing.T) {
	byID := map[string]*graph.Definition{}
	for _, tpl := range loadTemplates(t) {
		byID[tpl.entry.ID] = tpl.def
	}
	for windows, posix := range windowsTemplates {
		a, b := byID[windows], byID[posix]
		if a == nil || b == nil {
			t.Fatalf("%s or %s is missing", windows, posix)
		}
		if !reflect.DeepEqual(a.Edges, b.Edges) || !reflect.DeepEqual(a.Outputs, b.Outputs) || !reflect.DeepEqual(a.Metadata, b.Metadata) || len(a.Nodes) != len(b.Nodes) {
			t.Errorf("%s: edges, outputs, layout or node count differ from %s", windows, posix)
		}
		for id, n := range a.Nodes {
			m := b.Nodes[id]
			if n.Type != m.Type || !reflect.DeepEqual(n.Inputs, m.Inputs) || !reflect.DeepEqual(n.Outputs, m.Outputs) || !reflect.DeepEqual(n.Config["input_env"], m.Config["input_env"]) || n.Config["prompt"] != m.Config["prompt"] {
				t.Errorf("%s: node %q differs from %s", windows, id, posix)
			}
		}
	}
}

// The Windows templates run unedited on Windows. Elsewhere there is no
// PowerShell to run them with, so the test is skipped, not faked.
// roadmap: F2.12-AC3
func TestWindowsTemplatesRunUnedited(t *testing.T) {
	if goruntime.GOOS != "windows" {
		t.Skip("needs Windows PowerShell")
	}
	cases := []struct {
		id, output string
		extra      []string
	}{
		{"parallel-windows", `"left branch done + right branch done"`, nil},
		{"human-approval-windows", "", []string{"--approve", "approve"}},
	}
	for _, c := range cases {
		t.Run(c.id, func(t *testing.T) {
			args := append([]string{"run", filepath.Join(templateDir, c.id+".yaml"), "--store-dir", t.TempDir(), "--json"}, c.extra...)
			code, stdout, stderr := invoke(t, context.Background(), args...)
			if code != 0 {
				t.Fatalf("%s: exit %d: %s", c.id, code, stderr)
			}
			var out struct {
				Status  string `json:"status"`
				Outputs []struct {
					Value json.RawMessage `json:"value"`
				} `json:"outputs"`
			}
			if err := json.Unmarshal([]byte(stdout), &out); err != nil || out.Status != "succeeded" {
				t.Fatalf("%s: status %q (%v)", c.id, out.Status, err)
			}
			if c.output != "" && (len(out.Outputs) != 1 || string(out.Outputs[0].Value) != c.output) {
				t.Errorf("%s: outputs %+v, want %s", c.id, out.Outputs, c.output)
			}
		})
	}
}

// The three templates without placeholders must run unedited (Linux and macOS).
// roadmap: F2.11-AC1
func TestRunnableTemplatesRunUnedited(t *testing.T) {
	if goruntime.GOOS != "linux" && goruntime.GOOS != "darwin" {
		t.Skip("templates use POSIX commands")
	}
	type runOut struct {
		Status  string `json:"status"`
		Outputs []struct {
			Name  string          `json:"name"`
			Value json.RawMessage `json:"value"`
		} `json:"outputs"`
		Events []struct {
			Type    string `json:"type"`
			GraphID string `json:"graph_id"`
			NodeID  string `json:"node_id"`
		} `json:"events"`
	}
	cases := []struct {
		id      string
		extra   []string
		output  string
		attempt int
	}{
		{"parallel-shell", nil, `"left branch done + right branch done\n"`, 0},
		{"shell-check-loop", nil, `{"ready":true}`, 2},
		{"human-approval", []string{"--approve", "approve"}, "", 0},
		{"modify-test-approve", []string{"--approve", "approve"}, "", 0},
	}
	for _, c := range cases {
		args := append([]string{"run", filepath.Join(templateDir, c.id+".yaml"), "--store-dir", t.TempDir(), "--json"}, c.extra...)
		code, stdout, stderr := invoke(t, context.Background(), args...)
		if code != 0 {
			t.Fatalf("%s: exit %d: %s", c.id, code, stderr)
		}
		var out runOut
		if err := json.Unmarshal([]byte(stdout), &out); err != nil || out.Status != "succeeded" {
			t.Fatalf("%s: status %q (%v)", c.id, out.Status, err)
		}
		src, err := os.ReadFile(filepath.Join(templateDir, c.id+".yaml"))
		if err != nil {
			t.Fatal(err)
		}
		def, err := yamlgraph.Parse(src)
		if err != nil {
			t.Fatalf("%s: %v", c.id, err)
		}
		if len(out.Events) == 0 {
			t.Errorf("%s: run reported no events", c.id)
		}
		for _, e := range out.Events {
			if _, ok := def.Nodes[e.NodeID]; e.GraphID != def.ID || (e.NodeID != "" && !ok) {
				t.Errorf("%s: event %s references graph %q node %q outside the template", c.id, e.Type, e.GraphID, e.NodeID)
			}
		}
		if c.output != "" {
			if len(out.Outputs) != 1 || out.Outputs[0].Name != "result" || string(out.Outputs[0].Value) != c.output {
				t.Errorf("%s: outputs %+v, want result = %s", c.id, out.Outputs, c.output)
			}
		}
		if c.attempt > 0 {
			attempts := 0
			for _, e := range out.Events {
				if e.Type == "attempt_started" {
					attempts++
				}
			}
			if attempts != c.attempt {
				t.Errorf("%s: %d attempts, want %d", c.id, attempts, c.attempt)
			}
		}
	}
}
