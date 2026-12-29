//go:build darwin || linux

package main

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/testenv"
)

// hungGit puts a `git` on PATH that ignores SIGTERM, starts a child that does
// too, reports both pids through a FIFO and never answers.
type hungGit struct {
	t       *testing.T
	path    string // of the fake, usable as any hung CLI
	fifo    *os.File
	reports chan string
	pids    []int
}

const lastReport = "end"

func newHungGit(t *testing.T) *hungGit {
	t.Helper()
	g := newHungCLI(t)
	t.Setenv("PATH", filepath.Dir(g.path)+string(os.PathListSeparator)+os.Getenv("PATH"))
	return g
}

// newHungCLI is the same fake outside PATH, so the real Git stays in use.
func newHungCLI(t *testing.T) *hungGit {
	t.Helper()
	dir := t.TempDir()
	fifo := filepath.Join(dir, "started")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\ntrap '' TERM\n/bin/sleep 300 &\nprintf '%s %s\\n' $$ $! > " + fifo + "\nwait\n"
	if err := os.WriteFile(filepath.Join(dir, "git"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	// Read and write, so that the reader never sees an end of file.
	f, err := os.OpenFile(fifo, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	g := &hungGit{t: t, path: filepath.Join(dir, "git"), fifo: f, reports: make(chan string, 256)}
	go func() {
		for lines := bufio.NewScanner(f); lines.Scan(); {
			g.reports <- lines.Text()
		}
	}()
	t.Cleanup(func() {
		for _, pid := range g.pids {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
		_ = f.Close()
	})
	return g
}

// next returns the next report, after noting its pids.
func (g *hungGit) next() string {
	g.t.Helper()
	select {
	case line := <-g.reports:
		for _, field := range strings.Fields(line) {
			if pid, err := strconv.Atoi(field); err == nil {
				g.pids = append(g.pids, pid)
			}
		}
		return line
	case <-time.After(20 * time.Second):
		g.t.Fatal("no report from the hung git")
		return ""
	}
}

func (g *hungGit) awaitStarts(n int) {
	g.t.Helper()
	for range n {
		g.next()
	}
}

// started counts every Git that has started so far.
func (g *hungGit) started() int {
	g.t.Helper()
	if _, err := g.fifo.WriteString(lastReport + "\n"); err != nil {
		g.t.Fatal(err)
	}
	for g.next() != lastReport {
	}
	return len(g.pids) / 2
}

// stopAndCheck stops the server and requires that no process of the hung Git is
// left the moment serve has returned.
func (g *hungGit) stopAndCheck(s *servedAPI) {
	g.t.Helper()
	start := time.Now()
	s.closeStdin()
	defer func() { g.t.Logf("stop took %.2fs", time.Since(start).Seconds()) }()
	select {
	case code := <-s.exit:
		if code != exitOK {
			g.t.Fatalf("serve exit %d", code)
		}
	case <-time.After(20 * time.Second):
		g.t.Fatal("serve did not stop")
	}
	g.started()
	for _, pid := range g.pids {
		if testenv.ProcessAlive(pid) {
			g.t.Errorf("process %d of a request's git is left after serve returned", pid)
		}
	}
}

func grantFor(t *testing.T, s *servedAPI, path string) string {
	t.Helper()
	_, body := s.call(t, "POST", "/graphs/grants", `{"path":`+quote(path)+`,"mode":"open"}`)
	var granted struct {
		Grant string `json:"grant"`
	}
	if err := json.Unmarshal([]byte(body), &granted); err != nil || granted.Grant == "" {
		t.Fatalf("grant: %s (%v)", body, err)
	}
	return granted.Grant
}

// post sends a request whose answer the test does not read: the server stops
// while it is open.
func (s *servedAPI) post(path, body string) {
	go func() { _, _, _ = s.send("POST", path, body) }()
}

// workspacesGraph has one Agent node per new folder, so a validation counts n
// workspaces.
func workspacesGraph(t *testing.T, n int) string {
	t.Helper()
	var pairs []string
	for i := range n {
		pairs = append(pairs, "a"+strconv.Itoa(i), t.TempDir())
	}
	return agentGraph(t, false, pairs...)
}

// foldersGraph has one Shell node with a write scope per new folder, so a
// permissions report asks about n work trees.
func foldersGraph(t *testing.T, n int) string {
	t.Helper()
	doc := "schema_version: 0\nid: folders\ninputs: {}\nnodes:\n"
	for i := range n {
		doc += "  n" + strconv.Itoa(i) + `: {type: shell, config: {command: /usr/bin/true, cwd: ` + quote(t.TempDir()) + `, policy: {paths: {write: ["out/**"]}}}}` + "\n"
	}
	return writeGraph(t, doc+"edges: []\noutputs: {}\n")
}

// roadmap: F3.4-AC1
func TestStoppingServeLeavesNoGitProcessOfARequest(t *testing.T) {
	git := newHungGit(t)
	s := startServe(t)
	s.post("/graphs/validate", `{"grant":`+quote(grantFor(t, s, workspacesGraph(t, 1)))+`}`)
	s.post("/graphs/permissions", `{"grant":`+quote(grantFor(t, s, foldersGraph(t, 1)))+`}`)
	s.post("/repositories/grants", `{"path":`+quote(t.TempDir())+`}`)
	s.post("/capabilities/check", "")
	git.awaitStarts(4)
	git.stopAndCheck(s)
}

// roadmap: F3.4-AC1
func TestStoppingServeWithTenRequestsLeavesNoGitProcess(t *testing.T) {
	git := newHungGit(t)
	s := startServe(t)
	validate := `{"grant":` + quote(grantFor(t, s, workspacesGraph(t, 4))) + `}`
	permissions := `{"grant":` + quote(grantFor(t, s, foldersGraph(t, 4))) + `}`
	for range 5 {
		s.post("/graphs/validate", validate)
		s.post("/graphs/permissions", permissions)
	}
	git.awaitStarts(gitCheckLimit)
	git.stopAndCheck(s)
	if n := git.started(); n != gitCheckLimit {
		t.Errorf("%d git checks started, want %d", n, gitCheckLimit)
	}
}

// One validation holds every slot, so a permissions report gets none within its
// time: it starts no Git and answers as for a check that ran out of time.
func TestServedGitChecksShareOneLimitAcrossRoutes(t *testing.T) {
	git := newHungGit(t)
	s := startServe(t)
	validate := grantFor(t, s, workspacesGraph(t, gitCheckLimit))
	permissions := grantFor(t, s, foldersGraph(t, 1))
	s.post("/graphs/validate", `{"grant":`+quote(validate)+`}`)
	git.awaitStarts(gitCheckLimit)
	status, body := s.call(t, "POST", "/graphs/permissions", `{"grant":`+quote(permissions)+`}`)
	if status != 200 || !strings.Contains(body, `"unobserved"`) {
		t.Fatalf("permissions: %d %s", status, body)
	}
	if n := git.started(); n != gitCheckLimit {
		t.Errorf("%d git checks started, want %d", n, gitCheckLimit)
	}
	git.stopAndCheck(s)
}

// The repository observation of a run start is abandoned by the runtime; serve
// still ends its Git.
// roadmap: F3.4-AC1
func TestStoppingServeLeavesNoGitProcessOfARunStart(t *testing.T) {
	git := newHungGit(t)
	s := startServe(t)
	graph := writeGraph(t, "schema_version: 0\nid: x\ninputs: {}\nnodes:\n  a: {type: shell, config: {command: /usr/bin/true}}\nedges: []\noutputs: {}\n")
	s.post("/runs", `{"graph_path":`+quote(graph)+`}`)
	git.awaitStarts(1)
	git.stopAndCheck(s)
}

// The preflight of a run start asks Git about the folders of a policy. With a
// client that is gone and a short --cancel-grace the runs are given up before
// that Git ends by itself, so it needs the bound of requests.
// roadmap: F3.4-AC1
func TestStoppingServeLeavesNoGitProcessOfARunPreflight(t *testing.T) {
	git := newHungGit(t)
	s := startServe(t, "--cancel-grace", "500ms")
	ctx, leave := context.WithCancel(context.Background())
	defer leave()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.base+"/runs", strings.NewReader(`{"graph_path":`+quote(foldersGraph(t, 1))+`}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+s.token)
	left := make(chan struct{})
	go func() {
		defer close(left)
		if resp, err := http.DefaultClient.Do(req); err == nil {
			resp.Body.Close()
		}
	}()
	git.awaitStarts(1)
	leave()
	<-left
	git.stopAndCheck(s)
}

// The bound of a stop does not grow with --cancel-grace, also for the probe of
// an agent CLI, whose own grace that flag sets.
// roadmap: F3.4-AC1
func TestStoppingServeKillsAHungAgentProbeWhateverTheCancelGrace(t *testing.T) {
	probe := newHungGit(t)
	s := startServe(t, "--codex-bin", probe.path, "--cancel-grace", "20s")
	s.post("/capabilities/check", "")
	probe.awaitStarts(1) // the git probe
	probe.awaitStarts(1) // the codex probe
	start := time.Now()
	probe.stopAndCheck(s)
	if took := time.Since(start); took > 12*time.Second {
		t.Errorf("the stop took %s", took)
	}
}

// The adapter checks of a run start are a request's work too: they are killed
// within the same bound, not after the --cancel-grace of runs.
// roadmap: F3.4-AC1
func TestStoppingServeKillsAHungAgentCheckOfARunStart(t *testing.T) {
	repo := wsRepo(t, "hung-check")
	cli := newHungCLI(t)
	s := startServe(t, "--codex-bin", cli.path, "--cancel-grace", "20s")
	if status, body := s.call(t, "POST", "/repositories/grants", `{"path":`+quote(repo)+`}`); status != 200 {
		t.Fatalf("register: %d %s", status, body)
	}
	s.post("/runs", `{"graph_path":`+quote(agentGraph(t, false, "a", repo))+`}`)
	cli.awaitStarts(1)
	start := time.Now()
	cli.stopAndCheck(s)
	if took := time.Since(start); took > 12*time.Second {
		t.Errorf("the stop took %s", took)
	}
}
