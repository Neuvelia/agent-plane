package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/api"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/store"
	"github.com/Neuvelia/tarmind/internal/testenv"
)

const pathMarker = "wsmarker"

func wsGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	testenv.RequireExecutable(t, "/usr/bin/git")
	c := exec.Command("/usr/bin/git", append([]string{"-c", "user.name=Test", "-c", "user.email=test@example.invalid", "-c", "commit.gpgsign=false"}, args...)...)
	c.Dir = dir
	c.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull)
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v %s", args, err, out)
	}
}

// wsRepo creates a committed repository whose path contains pathMarker and
// returns its canonical root.
func wsRepo(t *testing.T, name string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("workspace fixtures use POSIX Git")
	}
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(parent, pathMarker+"-"+name)
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	wsGit(t, dir, "init", "-q")
	wsGit(t, dir, "commit", "-q", "--allow-empty", "-m", "base")
	return dir
}

// agentGraph writes a graph with one Agent node per id=workspace pair, in the
// given order, plus a shell node when withShell is set.
func agentGraph(t *testing.T, withShell bool, pairs ...string) string {
	t.Helper()
	return agentGraphWith(t, withShell, "", pairs...)
}

// agentGraphWith adds extra (already indented config lines) to every Agent node.
func agentGraphWith(t *testing.T, withShell bool, extra string, pairs ...string) string {
	t.Helper()
	var doc strings.Builder
	doc.WriteString("schema_version: 0\nid: ws-check\ninputs: {}\nnodes:\n")
	for i := 0; i+1 < len(pairs); i += 2 {
		doc.WriteString("  " + pairs[i] + ":\n    type: agent\n    config:\n      adapter: codex\n      workspace: " + quote(pairs[i+1]) + "\n      task: edit\n" + extra + "    outputs:\n      summary: {type: string}\n")
	}
	if withShell {
		doc.WriteString("  sh:\n    type: shell\n    config:\n      command: /usr/bin/printf\n      args: [x]\n    outputs:\n      stdout: {type: string}\n")
	}
	doc.WriteString("edges: []\noutputs: {}\n")
	path := filepath.Join(t.TempDir(), "graph.yaml")
	if err := os.WriteFile(path, []byte(doc.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// register holds path and returns its grant id.
func (s *servedAPI) register(t *testing.T, path string) string {
	t.Helper()
	code, body := s.call(t, "POST", "/repositories/grants", `{"path":`+quote(path)+`}`)
	var reply struct{ Grant string }
	if err := json.Unmarshal([]byte(body), &reply); code != http.StatusOK || err != nil {
		t.Fatalf("register %d %s", code, body)
	}
	return reply.Grant
}

type refusal struct {
	Error struct{ Code, Message string }
	Nodes []string
}

// start posts the graph and returns the status, parsed refusal and raw body.
func (s *servedAPI) start(t *testing.T, graphPath string) (int, refusal, string) {
	t.Helper()
	code, body := s.call(t, "POST", "/runs", `{"graph_path":`+quote(graphPath)+`,"inputs":[]}`)
	var r refusal
	_ = json.Unmarshal([]byte(body), &r)
	return code, r, body
}

func requireNoRun(t *testing.T, s *servedAPI) {
	t.Helper()
	entries, err := os.ReadDir(s.dir)
	if err != nil || len(entries) != 0 {
		t.Fatalf("store holds %v (err %v)", entries, err)
	}
	if code, body := s.call(t, "GET", "/runs", ""); code != 200 || !strings.Contains(body, `"runs":[]`) {
		t.Fatalf("runs %d %s", code, body)
	}
}

func requireRefused(t *testing.T, s *servedAPI, graphPath string, nodes ...string) {
	t.Helper()
	code, r, body := s.start(t, graphPath)
	if code != http.StatusUnprocessableEntity || r.Error.Code != "workspace_not_registered" || strings.Join(r.Nodes, ",") != strings.Join(nodes, ",") {
		t.Fatalf("status %d body %s, want nodes %v", code, body, nodes)
	}
	if strings.Contains(body, pathMarker) || strings.Contains(body, string(filepath.Separator)+"tmp") {
		t.Fatalf("refusal names a path: %s", body)
	}
	requireNoRun(t, s)
}

// roadmap: F2.14-AC9
func TestServeRefusesAnAgentWorkspaceTheSidecarDoesNotHold(t *testing.T) {
	repo := wsRepo(t, "repo")
	s := startServe(t)
	requireRefused(t, s, agentGraph(t, false, "b", repo, "a", repo), "a", "b")
}

// roadmap: F2.14-AC9
func TestServeAdmitsARegisteredAgentWorkspace(t *testing.T) {
	repo := wsRepo(t, "repo")
	s := startServe(t)
	s.register(t, repo)
	code, r, body := s.start(t, agentGraph(t, false, "a", repo))
	if r.Error.Code == "workspace_not_registered" || code == http.StatusUnprocessableEntity && strings.Contains(body, "workspace") {
		t.Fatalf("registered workspace refused: %d %s", code, body)
	}
}

// roadmap: F2.14-AC9
func TestServeListsOnlyTheUnregisteredAgentNodes(t *testing.T) {
	held, other := wsRepo(t, "held"), wsRepo(t, "other")
	s := startServe(t)
	s.register(t, held)
	requireRefused(t, s, agentGraph(t, false, "z", other, "a", held, "m", other), "m", "z")
}

// roadmap: F2.14-AC9
func TestServeAdmitsAWorkspaceGivenThroughASymlink(t *testing.T) {
	testenv.RequireUnixPermissions(t)
	repo := wsRepo(t, "repo")
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(repo, link); err != nil {
		t.Skipf("symlinks are unavailable here: %v", err)
	}
	s := startServe(t)
	s.register(t, repo)
	if code, r, body := s.start(t, agentGraph(t, false, "a", link)); r.Error.Code == "workspace_not_registered" {
		t.Fatalf("symlink to a registered root refused: %d %s", code, body)
	}
}

// roadmap: F2.14-AC9
func TestServeRefusesAHandMadeLinkedWorktreeUnlessItIsRegistered(t *testing.T) {
	isolated := "      isolation: worktree\n      allowed_paths: [\"./\"]\n"
	for name, extra := range map[string]string{"shared": "", "isolated": isolated} {
		t.Run(name, func(t *testing.T) {
			repo := wsRepo(t, "repo")
			linked := filepath.Join(filepath.Dir(repo), pathMarker+"-linked")
			wsGit(t, repo, "worktree", "add", "-q", "-b", "side", linked)
			s := startServe(t, "--worktree-root", filepath.Join(t.TempDir(), "wt"))
			s.register(t, repo)
			requireRefused(t, s, agentGraphWith(t, false, extra, "a", linked), "a")
			s.register(t, linked)
			if code, r, body := s.start(t, agentGraphWith(t, false, extra, "a", linked)); r.Error.Code == "workspace_not_registered" {
				t.Fatalf("registered linked worktree refused: %d %s", code, body)
			}
		})
	}
}

// roadmap: F2.14-AC9
func TestServeRefusesARevokedWorkspace(t *testing.T) {
	repo := wsRepo(t, "repo")
	s := startServe(t)
	grant := s.register(t, repo)
	if _, r, body := s.start(t, agentGraph(t, false, "a", repo)); r.Error.Code == "workspace_not_registered" {
		t.Fatalf("registered workspace refused: %s", body)
	}
	if code, body := s.call(t, "DELETE", "/repositories/grants/"+grant, ""); code != http.StatusNoContent {
		t.Fatalf("revoke %d %s", code, body)
	}
	code, r, body := s.start(t, agentGraph(t, false, "a", repo))
	if code != http.StatusUnprocessableEntity || r.Error.Code != "workspace_not_registered" || strings.Contains(body, pathMarker) {
		t.Fatalf("revoked workspace: %d %s", code, body)
	}
}

// roadmap: F2.13-AC10
// Registering, refusing, revoking and a refused run on a marked repository path leave
// serve's stdout at its announce line: no registered path reaches the parent process.
func TestServeStdoutNamesNoRegisteredRepository(t *testing.T) {
	repo := wsRepo(t, "stdout")
	sub := filepath.Join(repo, "sub")
	if err := os.Mkdir(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	s := startServe(t)
	grant := s.register(t, repo)
	if code, body := s.call(t, "POST", "/repositories/grants", `{"path":`+quote(sub)+`}`); code != http.StatusUnprocessableEntity {
		t.Fatalf("subfolder: %d %s", code, body)
	}
	if code, body := s.call(t, "DELETE", "/repositories/grants/"+grant, ""); code != http.StatusNoContent {
		t.Fatalf("revoke %d %s", code, body)
	}
	if code, _, body := s.start(t, agentGraph(t, false, "a", repo)); code != http.StatusUnprocessableEntity {
		t.Fatalf("revoked workspace: %d %s", code, body)
	}
	s.closeStdin()
	if code := <-s.exit; code != 0 {
		t.Fatalf("serve exit %d", code)
	}
	rest := <-s.rest
	if rest != "" || strings.Contains(s.announce, pathMarker) {
		t.Fatalf("serve stdout after the announce line: %q (announce %q)", rest, s.announce)
	}
}

// roadmap: F2.14-AC9
func TestServeRefusesAnInvalidWorkspaceWithoutNamingIt(t *testing.T) {
	repo := wsRepo(t, "repo")
	sub := filepath.Join(repo, "sub")
	if err := os.Mkdir(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	s := startServe(t)
	s.register(t, repo)
	missing := filepath.Join(filepath.Dir(repo), pathMarker+"-missing")
	requireRefused(t, s, agentGraph(t, false, "gone", missing, "sub", sub, "ok", repo), "gone", "sub")
}

// roadmap: F2.14-AC9
func TestServeShellOnlyGraphIgnoresTheRepositorySet(t *testing.T) {
	path := filepath.Join(t.TempDir(), "graph.yaml")
	doc := "schema_version: 0\nid: shell-only\ninputs: {}\nnodes:\n  sh:\n    type: shell\n    config:\n      command: /usr/bin/printf\n      args: [x]\n    outputs:\n      stdout: {type: string}\nedges: []\noutputs: {}\n"
	if err := os.WriteFile(path, []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}
	s := startServe(t)
	if code, r, body := s.start(t, path); code != http.StatusAccepted || r.Error.Code != "" {
		t.Fatalf("shell-only graph: %d %s", code, body)
	}
}

// roadmap: F2.14-AC9
func TestStarterRefusesWithoutACreatedRunWhenTheContextIsCancelled(t *testing.T) {
	repo := wsRepo(t, "repo")
	dir := t.TempDir()
	graphPath := agentGraph(t, false, "a", repo)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	held := func() map[string]struct{} { return map[string]struct{}{repo: {}} }
	err := starter(store.Store{Dir: dir}, serveRunOptions{concurrency: 1, registered: held})(ctx, api.StartRequest{GraphPath: graphPath}, func(events.Event) error { return nil }, nil)
	var refusal *api.StartError
	if !errors.Is(err, context.Canceled) || errors.As(err, &refusal) {
		t.Fatalf("error %v", err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatalf("store holds %v", entries)
	}
}

// roadmap: F2.14-AC9
func TestRefuseUnregisteredWorkspacesNeedsNoSetForANonAgentGraph(t *testing.T) {
	def := &graph.Definition{Nodes: map[string]graph.NodeDefinition{"sh": {Type: "shell"}}}
	if err := refuseUnregisteredWorkspaces(context.Background(), def, nil); err != nil {
		t.Fatal(err)
	}
}
