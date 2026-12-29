package main

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/resume"
	"github.com/Neuvelia/tarmind/internal/store"
	"github.com/Neuvelia/tarmind/internal/testenv"
)

// A resume trusts only what the nodes of the run could not have written, as far
// as the product can tell (ADR-0070, amendment 2026-12-26).

// startResumable runs graphPath with --resumable and the store at dir.
func startResumable(t *testing.T, graphPath, dir string) (int, resumeDocument) {
	t.Helper()
	code, out, errout := cli(t, "run", graphPath, "--store-dir", dir, "--resumable", "--json")
	var document resumeDocument
	if err := json.Unmarshal([]byte(out), &document); err != nil {
		t.Fatalf("code=%d stdout=%q stderr=%q: %v", code, out, errout, err)
	}
	return code, document
}

func requireStorePlacementRefused(t *testing.T, graphPath, dir string, nodes ...string) {
	t.Helper()
	code, document := startResumable(t, graphPath, dir)
	if code != exitUsage || document.Error == nil || document.Error.Code != storeInWorkspaceCode ||
		!slices.Equal(document.Error.Nodes, nodes) || !strings.Contains(document.Error.Message, "--store-dir ") {
		t.Fatalf("code=%d error=%+v", code, document.Error)
	}
	if entries, err := os.ReadDir(dir); err == nil && len(entries) != 0 {
		t.Fatalf("the refusal left %v in the store", entries)
	}
}

func TestRunResumableRefusesAStoreInASharedAgentWorkspace(t *testing.T) {
	workspace := t.TempDir()
	path := agentGraph(t, true, "b", workspace, "a", workspace)
	requireStorePlacementRefused(t, path, workspace, "a", "b")
	requireStorePlacementRefused(t, path, filepath.Join(workspace, ".tarmind", "runs"), "a", "b")
}

func TestRunResumableSeesThroughLinksToTheStore(t *testing.T) {
	testenv.RequireUnixPermissions(t)
	workspace, outside := t.TempDir(), t.TempDir()
	inside := filepath.Join(workspace, "sub")
	if err := os.Mkdir(inside, 0o700); err != nil {
		t.Fatal(err)
	}
	into, out := filepath.Join(outside, "into"), filepath.Join(workspace, "out")
	if err := os.Symlink(inside, into); err != nil {
		t.Skipf("symlinks are unavailable here: %v", err)
	}
	if err := os.Symlink(outside, out); err != nil {
		t.Fatal(err)
	}
	path := agentGraph(t, false, "a", workspace)
	requireStorePlacementRefused(t, path, filepath.Join(into, "runs"), "a")
	requireStorePlacementRefused(t, path, filepath.Join(out, "runs"), "a")
}

// A link that another link leads to counts where it lies: an Agent that works
// there can point it elsewhere, although neither the spelled path nor the
// resolved one is in its workspace.
func TestRunResumableSeesALinkThatAnotherLinkLeadsTo(t *testing.T) {
	testenv.RequireUnixPermissions(t)
	workspace, outside, start := t.TempDir(), t.TempDir(), t.TempDir()
	path := agentGraph(t, false, "a", workspace)
	relative, err := filepath.Rel(start, workspace)
	if err != nil {
		t.Fatal(err)
	}
	for link, target := range map[string]string{
		filepath.Join(workspace, "out"):  outside,
		filepath.Join(start, "absolute"): filepath.Join(workspace, "out"),
		filepath.Join(start, "relative"): filepath.Join(relative, "out"),
		filepath.Join(start, "third"):    "absolute",
		filepath.Join(start, "loop"):     "loop",
		filepath.Join(start, "direct"):   outside,
	} {
		if err := os.Symlink(target, link); err != nil {
			t.Skipf("symlinks are unavailable here: %v", err)
		}
	}
	for _, name := range []string{"absolute", "relative", "third"} {
		t.Run(name, func(t *testing.T) {
			requireStorePlacementRefused(t, path, filepath.Join(start, name, "runs"), "a")
		})
	}
	for _, name := range []string{"loop", "direct"} {
		t.Run(name, func(t *testing.T) {
			if _, document := startResumable(t, path, filepath.Join(start, name, "runs")); document.Error != nil && document.Error.Code == storeInWorkspaceCode {
				t.Fatalf("%+v", document.Error)
			}
		})
	}
}

// An isolated Agent node and a Shell node do not refuse a store.
func TestRunResumableAllowsAStoreNoSharedAgentWorksIn(t *testing.T) {
	workspace := t.TempDir()
	for name, path := range map[string]string{
		"isolated agent":  agentGraphWith(t, false, "      isolation: worktree\n", "a", workspace),
		"agent elsewhere": agentGraph(t, false, "a", t.TempDir()),
	} {
		_, document := startResumable(t, path, filepath.Join(workspace, "runs"))
		if document.Error != nil && document.Error.Code == storeInWorkspaceCode {
			t.Errorf("%s: %+v", name, document.Error)
		}
	}
}

// relocate moves the store of a run to dir, as a run stored before this rule
// could be.
func relocate(t *testing.T, s store.Store, dir string) store.Store {
	t.Helper()
	if err := os.CopyFS(dir, os.DirFS(s.Dir)); err != nil {
		t.Fatal(err)
	}
	return store.Store{Dir: dir}
}

// workspaceOfAgentRun is the workspace the graph of the run names.
func workspaceOfAgentRun(t *testing.T, s store.Store, id string) string {
	t.Helper()
	record, err := s.Read(id)
	if err != nil {
		t.Fatal(err)
	}
	_, after, _ := strings.Cut(string(record.Graph), "workspace: ")
	workspace, _, _ := strings.Cut(after, ",")
	return workspace
}

func TestResumeRefusesAStoreInASharedAgentWorkspace(t *testing.T) {
	outside, binary, id := agentRun(t)
	cutLog(t, outside, id, events.NodeStarted, "agent")
	s := relocate(t, outside, filepath.Join(workspaceOfAgentRun(t, outside, id), "runs"))
	args := []string{"--retry", "agent", "--codex-bin", binary}
	requireCommandRefused(t, s, id, refusalCase{args: args, exit: exitRun, code: resume.CodeStoreInWorkspace, message: "--store-dir "})
	served := serveStore(t, s, "--codex-bin", binary)
	answer := postResume(t, served, id, `{"retry":["agent"]}`)
	if answer.status != http.StatusConflict || answer.Error.Code != string(resume.CodeStoreInWorkspace) {
		t.Fatalf("%d %s", answer.status, answer.body)
	}
}

func TestServeResumableRefusesAStoreInASharedAgentWorkspace(t *testing.T) {
	repo := wsRepo(t, "repo")
	dir := filepath.Join(repo, "runs")
	served := startServe(t, "--store-dir", dir, "--resumable")
	served.register(t, repo)
	code, r, body := served.start(t, agentGraph(t, false, "a", repo))
	if code != http.StatusUnprocessableEntity || r.Error.Code != storeInWorkspaceCode || !slices.Equal(r.Nodes, []string{"a"}) {
		t.Fatalf("status %d body %s", code, body)
	}
}

// markerBinary is an executable that creates marker when it is started.
func markerBinary(t *testing.T, marker string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "codex")
	writeExecutable(t, path, "#!/bin/sh\n: >"+shellQuote(marker)+"\n")
	return path
}

func TestResumeStartsNoBinaryThatOnlyTheManifestNames(t *testing.T) {
	s, _, id := agentRun(t)
	cutLog(t, s, id, events.NodeStarted, "agent")
	marker := filepath.Join(t.TempDir(), "started")
	recorded := markerBinary(t, marker)
	editManifest(t, s, id, func(m map[string]any) { m["adapters"] = []any{map[string]any{"id": "codex", "binary": recorded}} })
	requireCommandRefused(t, s, id, refusalCase{args: []string{"--retry", "agent"}, exit: exitRun, message: "add: --codex-bin ABSOLUTE_PATH"})
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("the recorded binary was started: %v", err)
	}
}

func TestResumeAnnouncesAnotherBinaryThanTheRecordedOne(t *testing.T) {
	s, _, id := agentRun(t)
	cutLog(t, s, id, events.NodeStarted, "agent")
	marker := filepath.Join(t.TempDir(), "started")
	recorded := markerBinary(t, marker)
	editManifest(t, s, id, func(m map[string]any) { m["adapters"] = []any{map[string]any{"id": "codex", "binary": recorded}} })
	given := filepath.Join(t.TempDir(), "codex")
	writeExecutable(t, given, fakeCodex)
	code, document, errout := resumeJSON(t, s, id, "--retry", "agent", "--codex-bin", given)
	if code != exitOK || !slices.Contains(warningNames(document), warnAdapterBinaryChanged) || !strings.Contains(errout, recorded) {
		t.Fatalf("code=%d %+v stderr=%q", code, document, errout)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("the recorded binary was started: %v", err)
	}
}

func TestResumeRefusesAStoredGraphThatDiffersFromTheRecordedOne(t *testing.T) {
	s, _, id := cutRun(t)
	rewrite(t, filepath.Join(s.Dir, id, "graph.yaml"), func(graph string) string {
		return strings.Replace(graph, "id: ", "id: other-", 1)
	})
	requireCommandRefused(t, s, id, refusalCase{args: retryB, exit: exitRun, code: resume.CodeGraphChanged, message: "graph.yaml"})
}

func TestResumeNamesTheDecisionItTakesFromTheRecord(t *testing.T) {
	work, dir := t.TempDir(), t.TempDir()
	path := writeHumanGraph(t, work, "")
	if code, _, errout := cli(t, "run", path, "--store-dir", dir, "--resumable", "--approve", "ask"); code != exitOK {
		t.Fatalf("code=%d %s", code, errout)
	}
	s := store.Store{Dir: dir}
	id, _ := onlyRun(t, dir)
	cutLog(t, s, id, events.NodeStarted, "after")
	code, document, errout := resumeJSON(t, s, id, "--retry", "after")
	if code != exitOK || !slices.Contains(warningNames(document), resume.WarnDecisionFromRecord) {
		t.Fatalf("code=%d %+v %s", code, document, errout)
	}
	decided := recordedDecisionTime(t, s, id)
	if want := `node "ask" is not asked again: the run record holds the decision approved, recorded at ` + decided; !strings.Contains(errout, want) {
		t.Fatalf("stderr %q, want %q", errout, want)
	}
}

func recordedDecisionTime(t *testing.T, s store.Store, id string) string {
	t.Helper()
	record, err := s.Read(id)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range record.Events {
		if e.Type == events.ApprovalDecided {
			return e.Timestamp.UTC().Format(time.RFC3339)
		}
	}
	t.Fatal("no recorded decision")
	return ""
}
