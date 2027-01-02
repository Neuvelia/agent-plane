// Package archtest enforces the layer dependency rules of AGENTS.md
// ("Clean architecture rules" R1, R2, R4) by reading production imports.
//
// Layers, inside out: domain -> app -> adapter / delivery -> cmd (composition
// root). Packages are classified by path; packages that have not been moved
// yet are classified by the legacy table below, which shrinks to nothing as
// the refactor lands (docs/audits/2026-11-16-clean-architecture-refactor-plan.md).
//
// Known violations are recorded in baseline.txt. The test fails on a violation
// that is not in the baseline AND on a baseline entry that no longer occurs, so
// the baseline can only shrink.
package archtest

import (
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
)

const modulePath = "github.com/Neuvelia/tarmind"

type layer string

const (
	layerDomain   layer = "domain"
	layerApp      layer = "app"
	layerAdapter  layer = "adapter"
	layerDelivery layer = "delivery"
	layerRoot     layer = "root"
	layerNeutral  layer = "neutral" // importable by every layer, e.g. version metadata
)

// legacyLayers classifies packages that predate the layered layout.
var legacyLayers = map[string]layer{
	"internal/runtime":           layerApp,
	"internal/agent":             layerAdapter,
	"internal/agent/codex":       layerAdapter,
	"internal/agent/claudecode":  layerAdapter,
	"internal/agent/cursor":      layerAdapter,
	"internal/agent/gemini":      layerAdapter,
	"internal/agent/grok":        layerAdapter,
	"internal/agent/copilot":     layerAdapter,
	"internal/agent/opencode":    layerAdapter,
	"internal/agent/model":       layerAdapter, // edit replies of the future model adapter (F1.6b)
	"internal/agent/cliproc":     layerAdapter, // shared CLI process/JSON helpers; same family as agent and codex
	"internal/shell":             layerAdapter,
	"internal/gate":              layerAdapter,
	"internal/gitstate":          layerAdapter,
	"internal/store":             layerAdapter,
	"internal/api":               layerDelivery,
	"internal/version":           layerNeutral,
	"internal/gitlocate":         layerNeutral, // resolves the git executable; shared by adapters and runtime
	"internal/yamlguard":         layerNeutral, // YAML text checks before the library; stdlib only, shared by the YAML adapters
	"internal/canonpath":         layerNeutral, // canonical form of an existing path; shared by adapters and delivery
	"internal/privatedir":        layerNeutral, // directories only the current user can use; stdlib and golang.org/x/sys only, shared by store and worktree
	"internal/fields":            layerNeutral, // config field descriptors shared by domain, adapters and delivery
	"internal/fields/fieldstest": layerNeutral,
	"internal/proctree":          layerNeutral, // owns child process trees; stdlib and golang.org/x/sys/unix only, shared by every process-running adapter
	"internal/testenv":           layerNeutral, // test-only helpers
	"internal/capability":        layerAdapter, // probes Git and agent adapters (F2.11)
	"internal/worktree":          layerAdapter, // Git worktree isolation (ADR-0024, F3.1)
	"cmd/tarmind":                layerRoot,
	"internal/agent/adaptertest": layerAdapter,
}

// rootOnlyRule names the R7 violation for adapters that touch plaintext secrets
// (ADR-0029). It is a
// separate rule from the layer rules because delivery -> adapter imports are
// baselined; this one must never be (TestRootOnlyRuleIsNotBaselined).
const rootOnlyRule = "R7 secret providers and the secret scanner are imported only by the composition root"

// rootOnlyPackages are providers of secret values and the workspace scanner that
// receives them; only cmd/tarmind may import them, so no other layer can
// reach a plaintext source or sink.
var rootOnlyPackages = map[string]bool{
	"internal/adapter/envsecrets": true,
	"internal/adapter/secretscan": true,
	"internal/adapter/confine":    true, // kernel write confinement (F3.9b, ADR-0094)
	"internal/adapter/hostprobe":  true, // platform enforcement facts (F3.9a, criterion 18)
}

// forbiddenStdlib are standard-library packages that domain and application
// code must reach only through ports (R4).
var forbiddenStdlib = map[string]bool{
	"os": true, "os/exec": true, "net": true, "net/http": true,
	"crypto/rand": true, "math/rand": true, "io/ioutil": true,
}

func classify(pkg string) (layer, bool) {
	if l, ok := legacyLayers[pkg]; ok {
		return l, true
	}
	switch {
	case pkg == "cmd/tarmind" || strings.HasPrefix(pkg, "cmd/tarmind/"):
		return layerRoot, true
	case strings.HasPrefix(pkg, "internal/domain/"):
		return layerDomain, true
	case strings.HasPrefix(pkg, "internal/app/"):
		return layerApp, true
	case strings.HasPrefix(pkg, "internal/adapter/"):
		return layerAdapter, true
	case strings.HasPrefix(pkg, "internal/delivery/"):
		return layerDelivery, true
	}
	return "", false
}

// family groups packages that form one adapter (internal/agent and
// internal/agent/codex are one adapter); imports within a family are allowed.
func family(pkg string) string {
	parts := strings.Split(pkg, "/")
	switch {
	case strings.HasPrefix(pkg, "internal/adapter/") && len(parts) >= 3:
		return strings.Join(parts[:3], "/")
	case len(parts) >= 2:
		return strings.Join(parts[:2], "/")
	}
	return pkg
}

func isProject(path string) bool {
	return path == modulePath || strings.HasPrefix(path, modulePath+"/")
}

// isStdlib reports whether an import path belongs to the standard library
// (its first element has no dot).
func isStdlib(path string) bool {
	first, _, _ := strings.Cut(path, "/")
	return !strings.Contains(first, ".") && !isProject(path)
}

type violation struct{ importer, imported, rule string }

func (v violation) String() string { return v.importer + " -> " + v.imported + " : " + v.rule }

func check(importer string, from layer, imported string) []violation {
	var out []violation
	add := func(rule string) { out = append(out, violation{importer, imported, rule}) }
	switch {
	case isStdlib(imported):
		if (from == layerDomain || from == layerApp) && forbiddenStdlib[imported] {
			add("R4 domain/app must not use " + imported + " directly")
		}
	case !isProject(imported):
		if from == layerDomain || from == layerApp {
			add("R1 domain/app must be standard-library only")
		}
	default:
		pkg := strings.TrimPrefix(strings.TrimPrefix(imported, modulePath), "/")
		to, ok := classify(pkg)
		if !ok {
			add("unclassified package " + pkg)
			return out
		}
		out = append(out, checkLayers(importer, from, imported, pkg, to)...)
	}
	return out
}

func checkLayers(importer string, from layer, imported, pkg string, to layer) []violation {
	var out []violation
	add := func(rule string) { out = append(out, violation{importer, imported, rule}) }
	if rootOnlyPackages[pkg] && from != layerRoot && family(importer) != family(pkg) {
		add(rootOnlyRule)
	}
	if to == layerNeutral || family(importer) == family(pkg) || from == layerRoot {
		return nil
	}
	switch from {
	case layerDomain:
		if to != layerDomain {
			add("R1 domain imports only domain")
		}
	case layerApp:
		if to != layerDomain && to != layerApp {
			add("R1 app imports only domain and app")
		}
	case layerAdapter:
		if to == layerAdapter {
			add("R2 adapters must not import other adapters")
		}
		if to == layerDelivery || to == layerRoot {
			add("R1 adapter must not import delivery")
		}
	case layerDelivery:
		if to == layerAdapter || to == layerDelivery {
			add("R1 delivery must not import adapters")
		}
	}
	return out
}

func repoRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func productionImports(t *testing.T, root string) map[string][]string {
	t.Helper()
	imports := map[string][]string{}
	for _, top := range []string{"cmd", "internal"} {
		err := filepath.WalkDir(filepath.Join(root, top), func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			rel, _ := filepath.Rel(root, filepath.Dir(path))
			pkg := filepath.ToSlash(rel)
			if pkg == "internal/archtest" {
				return nil
			}
			file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
			if err != nil {
				return err
			}
			for _, spec := range file.Imports {
				imported, _ := strconv.Unquote(spec.Path.Value)
				imports[pkg] = append(imports[pkg], imported)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return imports
}

func collect(t *testing.T) []string {
	t.Helper()
	seen := map[string]bool{}
	for pkg, imports := range productionImports(t, repoRoot(t)) {
		from, ok := classify(pkg)
		if !ok {
			seen[violation{pkg, "-", "unclassified package"}.String()] = true
			continue
		}
		for _, imported := range imports {
			for _, v := range check(pkg, from, imported) {
				seen[v.String()] = true
			}
		}
	}
	lines := make([]string, 0, len(seen))
	for line := range seen {
		lines = append(lines, line)
	}
	sort.Strings(lines)
	return lines
}

func readBaseline(t *testing.T) map[string]bool {
	t.Helper()
	raw, err := os.ReadFile("baseline.txt")
	if err != nil {
		t.Fatal(err)
	}
	baseline := map[string]bool{}
	for _, line := range strings.Split(string(raw), "\n") {
		if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, "#") {
			baseline[line] = true
		}
	}
	return baseline
}

// roadmap: F1.1-AC2
func TestDependencyRules(t *testing.T) {
	baseline := readBaseline(t)
	current := collect(t)
	present := map[string]bool{}
	for _, line := range current {
		present[line] = true
		if !baseline[line] {
			t.Errorf("new architecture violation (fix it; do not add it to baseline.txt):\n  %s", line)
		}
	}
	for line := range baseline {
		if !present[line] {
			t.Errorf("baseline.txt lists a violation that is gone; delete the line:\n  %s", line)
		}
	}
}

func TestRulesDetectViolations(t *testing.T) {
	cases := []struct {
		name     string
		from     layer
		importer string
		imported string
		want     bool
	}{
		{"domain imports third party", layerDomain, "internal/domain/graph", "go.yaml.in/yaml/v3", true},
		{"domain imports os", layerDomain, "internal/domain/graph", "os", true},
		{"domain imports app", layerDomain, "internal/domain/graph", modulePath + "/internal/app/engine", true},
		{"domain imports domain", layerDomain, "internal/domain/run", modulePath + "/internal/domain/graph", false},
		{"app imports adapter", layerApp, "internal/app/engine", modulePath + "/internal/adapter/shell", true},
		{"adapter imports adapter", layerAdapter, "internal/adapter/shell", modulePath + "/internal/adapter/gitstate", true},
		{"adapter imports app port", layerAdapter, "internal/adapter/shell", modulePath + "/internal/app/engine", false},
		{"delivery imports adapter", layerDelivery, "internal/delivery/httpapi", modulePath + "/internal/adapter/runstore", true},
		{"root imports anything", layerRoot, "cmd/tarmind", modulePath + "/internal/adapter/shell", false},
		{"secret provider imported by delivery", layerDelivery, "internal/api", modulePath + "/internal/adapter/envsecrets", true},
		{"secret provider imported by app", layerApp, "internal/runtime", modulePath + "/internal/adapter/envsecrets", true},
		{"secret provider imported by adapter", layerAdapter, "internal/shell", modulePath + "/internal/adapter/envsecrets", true},
		{"secret provider imported by root", layerRoot, "cmd/tarmind", modulePath + "/internal/adapter/envsecrets", false},
		{"secret scanner imported by delivery", layerDelivery, "internal/api", modulePath + "/internal/adapter/secretscan", true},
		{"secret scanner imported by app", layerApp, "internal/runtime", modulePath + "/internal/adapter/secretscan", true},
		{"secret scanner imported by adapter", layerAdapter, "internal/shell", modulePath + "/internal/adapter/secretscan", true},
		{"secret scanner imported by root", layerRoot, "cmd/tarmind", modulePath + "/internal/adapter/secretscan", false},
		{"anyone imports version", layerDomain, "internal/domain/graph", modulePath + "/internal/version", false},
	}
	for _, tc := range cases {
		if got := len(check(tc.importer, tc.from, tc.imported)) > 0; got != tc.want {
			t.Errorf("%s: violation=%v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestRootOnlyRuleIsNotBaselined(t *testing.T) {
	for line := range readBaseline(t) {
		if strings.Contains(line, rootOnlyRule) {
			t.Errorf("the composition-root rule cannot be baselined; fix the import:\n  %s", line)
		}
	}
}

// TestRootOnlyPackagesExist keeps the rule from rotting: a renamed provider
// package would silently stop being guarded, and one the composition root no
// longer imports would leave runs unable to resolve secrets. Importers other
// than the root are already rejected by TestDependencyRules.
func TestRootOnlyPackagesExist(t *testing.T) {
	root := repoRoot(t)
	rootImports := productionImports(t, root)["cmd/tarmind"]
	for pkg := range rootOnlyPackages {
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(pkg))); err != nil {
			t.Errorf("root-only package %s does not exist: %v", pkg, err)
		}
		if !slices.Contains(rootImports, modulePath+"/"+pkg) {
			t.Errorf("cmd/tarmind does not import root-only package %s; runs could not resolve secrets", pkg)
		}
	}
}

// roadmap: F1.2b-AC11
// TestClaudeAndCodexAdaptersAreIndependent forbids production imports between
// the two CLI adapters in either direction. Shared code belongs in
// internal/agent/cliproc. It is checked separately from the baseline-driven
// layer rules, which allow imports inside one family.
func TestClaudeAndCodexAdaptersAreIndependent(t *testing.T) {
	const claude, codex = "internal/agent/claudecode", "internal/agent/codex"
	imports := productionImports(t, repoRoot(t))
	for _, pair := range [][2]string{{claude, codex}, {codex, claude}} {
		for _, imported := range imports[pair[0]] {
			if imported == modulePath+"/"+pair[1] || strings.HasPrefix(imported, modulePath+"/"+pair[1]+"/") {
				t.Errorf("%s must not import %s; move shared code to internal/agent/cliproc", pair[0], pair[1])
			}
		}
	}
}

// roadmap: F1.2d-AC11
// TestCursorAdapterIsIndependent forbids production imports between the Cursor
// CLI adapter and the other two CLI adapters in either direction; shared code
// belongs in internal/agent/cliproc.
func TestCursorAdapterIsIndependent(t *testing.T) {
	const cursor = "internal/agent/cursor"
	imports := productionImports(t, repoRoot(t))
	for _, other := range []string{"internal/agent/codex", "internal/agent/claudecode"} {
		for _, pair := range [][2]string{{cursor, other}, {other, cursor}} {
			for _, imported := range imports[pair[0]] {
				if imported == modulePath+"/"+pair[1] || strings.HasPrefix(imported, modulePath+"/"+pair[1]+"/") {
					t.Errorf("%s must not import %s; move shared code to internal/agent/cliproc", pair[0], pair[1])
				}
			}
		}
	}
}

// roadmap: F1.2c-AC11
// TestGeminiAdapterIsIndependent forbids production imports between the Gemini
// CLI adapter and the other three CLI adapters in either direction; shared code
// belongs in internal/agent/cliproc.
func TestGeminiAdapterIsIndependent(t *testing.T) {
	const gemini = "internal/agent/gemini"
	imports := productionImports(t, repoRoot(t))
	for _, other := range []string{"internal/agent/codex", "internal/agent/claudecode", "internal/agent/cursor"} {
		for _, pair := range [][2]string{{gemini, other}, {other, gemini}} {
			for _, imported := range imports[pair[0]] {
				if imported == modulePath+"/"+pair[1] || strings.HasPrefix(imported, modulePath+"/"+pair[1]+"/") {
					t.Errorf("%s must not import %s; move shared code to internal/agent/cliproc", pair[0], pair[1])
				}
			}
		}
	}
}

// roadmap: F1.2e-AC11
// TestGrokAdapterIsIndependent forbids production imports between the Grok
// Build adapter and the other CLI adapters in either direction; shared code
// belongs in internal/agent/cliproc.
func TestGrokAdapterIsIndependent(t *testing.T) {
	const grok = "internal/agent/grok"
	imports := productionImports(t, repoRoot(t))
	for _, other := range []string{"internal/agent/codex", "internal/agent/claudecode", "internal/agent/cursor", "internal/agent/gemini"} {
		for _, pair := range [][2]string{{grok, other}, {other, grok}} {
			for _, imported := range imports[pair[0]] {
				if imported == modulePath+"/"+pair[1] || strings.HasPrefix(imported, modulePath+"/"+pair[1]+"/") {
					t.Errorf("%s must not import %s; move shared code to internal/agent/cliproc", pair[0], pair[1])
				}
			}
		}
	}
}

// roadmap: F1.2f-AC11
// TestCopilotAdapterIsIndependent forbids production imports between the
// Copilot CLI adapter and the other CLI adapters in either direction;
// shared code belongs in internal/agent/cliproc.
func TestCopilotAdapterIsIndependent(t *testing.T) {
	const copilot = "internal/agent/copilot"
	imports := productionImports(t, repoRoot(t))
	for _, other := range []string{"internal/agent/codex", "internal/agent/claudecode", "internal/agent/cursor", "internal/agent/gemini", "internal/agent/grok", "internal/agent/opencode"} {
		for _, pair := range [][2]string{{copilot, other}, {other, copilot}} {
			for _, imported := range imports[pair[0]] {
				if imported == modulePath+"/"+pair[1] || strings.HasPrefix(imported, modulePath+"/"+pair[1]+"/") {
					t.Errorf("%s must not import %s; move shared code to internal/agent/cliproc", pair[0], pair[1])
				}
			}
		}
	}
}

// roadmap: F1.2g-AC11
// TestOpenCodeAdapterIsIndependent forbids production imports between the
// OpenCode adapter and the other CLI adapters in either direction; shared code
// belongs in internal/agent/cliproc.
func TestOpenCodeAdapterIsIndependent(t *testing.T) {
	const opencode = "internal/agent/opencode"
	imports := productionImports(t, repoRoot(t))
	for _, other := range []string{"internal/agent/codex", "internal/agent/claudecode", "internal/agent/cursor", "internal/agent/gemini", "internal/agent/grok", "internal/agent/copilot"} {
		for _, pair := range [][2]string{{opencode, other}, {other, opencode}} {
			for _, imported := range imports[pair[0]] {
				if imported == modulePath+"/"+pair[1] || strings.HasPrefix(imported, modulePath+"/"+pair[1]+"/") {
					t.Errorf("%s must not import %s; move shared code to internal/agent/cliproc", pair[0], pair[1])
				}
			}
		}
	}
}
