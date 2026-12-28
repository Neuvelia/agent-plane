package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/Neuvelia/tarmind/internal/gitstate"
	"github.com/Neuvelia/tarmind/internal/testenv"
)

func newRepoServer(t *testing.T) (*Server, *httptest.Server) {
	t.Helper()
	s, ts := newServer(t, nil)
	s.ValidateRepository = gitstate.CanonicalWorkspace
	return s, ts
}

func gitForTests(t *testing.T) string {
	t.Helper()
	path, err := exec.LookPath("git")
	if err != nil {
		if runtime.GOOS == "linux" || runtime.GOOS == "darwin" {
			t.Fatalf("git is not available: %v", err)
		}
		t.Skip("git is not available")
	}
	return path
}

func gitIn(t *testing.T, dir string, args ...string) {
	t.Helper()
	c := exec.Command(gitForTests(t), append([]string{"-c", "user.name=Test", "-c", "user.email=test@example.invalid"}, args...)...)
	c.Dir = dir
	c.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull)
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v %s", args, err, out)
	}
}

// newRepo creates a committed repository named name inside a fresh parent and
// returns its canonical root.
func newRepo(t *testing.T, parent, name string) string {
	t.Helper()
	dir := filepath.Join(parent, name)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	gitIn(t, dir, "init", "-q")
	gitIn(t, dir, "commit", "-q", "--allow-empty", "-m", "base")
	root, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func canonicalTemp(t *testing.T) string {
	t.Helper()
	d, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func pathBody(path string) string {
	b, _ := json.Marshal(map[string]string{"path": path})
	return string(b)
}

type repoReply struct {
	Grant, Status, Root, Label string
	Code                       string
}

func register(t *testing.T, ts *httptest.Server, path string) (int, repoReply, string) {
	t.Helper()
	status, reply, body, err := tryRegister(ts, path)
	if err != nil {
		t.Fatal(err)
	}
	return status, reply, body
}

// tryRegister reports a transport failure as an error, so it is safe to call
// from goroutines other than the test's.
func tryRegister(ts *httptest.Server, path string) (int, repoReply, string, error) {
	req, err := http.NewRequest("POST", ts.URL+"/repositories/grants", strings.NewReader(pathBody(path)))
	if err != nil {
		return 0, repoReply{}, "", err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, repoReply{}, "", err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return 0, repoReply{}, "", err
	}
	body := string(raw)
	var parsed struct {
		Grant, Status, Root, Label string
		Error                      struct{ Code string }
	}
	_ = json.Unmarshal(raw, &parsed)
	return resp.StatusCode, repoReply{parsed.Grant, parsed.Status, parsed.Root, parsed.Label, parsed.Error.Code}, body, nil
}

func heldCount(s *Server) int {
	s.repos.mu.Lock()
	defer s.repos.mu.Unlock()
	return len(s.repos.roots)
}

// roadmap: F2.13-AC2
func TestRepositoryRegistrationRefusesWithTypedCodesAndHoldsNothing(t *testing.T) {
	gitForTests(t)
	parent := canonicalTemp(t)
	empty := filepath.Join(parent, "empty")
	bare := filepath.Join(parent, "bare")
	for _, d := range []string{empty, bare} {
		if err := os.Mkdir(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	gitIn(t, empty, "init", "-q")
	gitIn(t, bare, "init", "-q", "--bare")
	repoRoot := newRepo(t, parent, "repo")
	sub := filepath.Join(repoRoot, "sub")
	if err := os.Mkdir(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	cases := map[string]struct{ path, code string }{
		"plain folder": {t.TempDir(), "not_git_repository"},
		"subfolder":    {sub, "not_repository_root"},
		"no commit":    {empty, "no_commit"},
		"bare":         {bare, "not_git_repository"},
		"missing":      {filepath.Join(parent, "absent"), "missing"},
	}
	s, ts := newRepoServer(t)
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			status, reply, _ := register(t, ts, c.path)
			if status != http.StatusUnprocessableEntity || reply.Code != c.code {
				t.Fatalf("status %d code %q, want 422 %q", status, reply.Code, c.code)
			}
		})
	}
	if n := heldCount(s); n != 0 {
		t.Fatalf("%d roots held after refusals", n)
	}
}

// roadmap: F2.13-AC2, F2.13-AC5
func TestRepositoryRegistrationUnreadableFolderIsNotAccessible(t *testing.T) {
	testenv.RequireUnixPermissions(t)
	if os.Geteuid() == 0 {
		t.Skip("root bypasses directory permissions")
	}
	gitForTests(t)
	locked := filepath.Join(canonicalTemp(t), "locked")
	if err := os.Mkdir(locked, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o700) })
	s, ts := newRepoServer(t)
	if status, reply, _ := register(t, ts, locked); status != 422 || reply.Code != "not_accessible" {
		t.Fatalf("status %d code %q", status, reply.Code)
	}
	if heldCount(s) != 0 {
		t.Fatal("a refused root is held")
	}
}

// roadmap: F2.13-AC2
func TestRepositoryRegistrationReportsUnavailableGit(t *testing.T) {
	dir := canonicalTemp(t)
	s, ts := newRepoServer(t)
	t.Setenv("PATH", canonicalTemp(t)) // a directory without git
	status, reply, _ := register(t, ts, dir)
	if status != 422 || reply.Code != "git_unavailable" {
		t.Fatalf("status %d code %q", status, reply.Code)
	}
	if heldCount(s) != 0 {
		t.Fatal("a refused root is held")
	}
}

// roadmap: F2.13-AC2
func TestRepositoryRegistrationResolvesASymlinkToTheCanonicalRoot(t *testing.T) {
	gitForTests(t)
	parent := canonicalTemp(t)
	root := newRepo(t, parent, "repo")
	link := filepath.Join(parent, "link")
	if err := os.Symlink(root, link); err != nil {
		t.Skipf("symlinks are unavailable here: %v", err)
	}
	s, ts := newRepoServer(t)
	status, reply, _ := register(t, ts, link)
	if status != 200 || reply.Root != root || reply.Status != "ready" || reply.Label != "repo" || len(reply.Grant) != 32 {
		t.Fatalf("status %d reply %+v", status, reply)
	}
	if !s.repositoryHeld(root) {
		t.Fatal("canonical root is not held")
	}
}

// roadmap: F2.13-AC9
func TestRepositoryRoutesRequireTokenAndHost(t *testing.T) {
	s, ts := newRepoServer(t)
	for _, c := range []struct{ method, path string }{
		{"POST", "/repositories/grants"}, {"DELETE", "/repositories/grants/abc"},
	} {
		if resp, _ := do(t, ts, c.method, c.path, `{"path":"/x"}`, false); resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("%s %s without token: %d", c.method, c.path, resp.StatusCode)
		}
	}
	s.ExpectHost("127.0.0.1:1")
	if resp, _ := do(t, ts, "POST", "/repositories/grants", `{"path":"/x"}`, true); resp.StatusCode != http.StatusMisdirectedRequest {
		t.Fatalf("wrong host: %d", resp.StatusCode)
	}
}

// roadmap: F2.13-AC9
func TestRepositoryReregistrationReturnsTheSameGrant(t *testing.T) {
	gitForTests(t)
	root := newRepo(t, canonicalTemp(t), "repo")
	_, ts := newRepoServer(t)
	_, first, _ := register(t, ts, root)
	_, again, _ := register(t, ts, root)
	if first.Grant == "" || again.Grant != first.Grant {
		t.Fatalf("grants %q then %q", first.Grant, again.Grant)
	}
}

// roadmap: F2.13-AC9, F2.13-AC8
func TestRepositoryReregistrationThroughASymlinkReturnsTheSameGrant(t *testing.T) {
	gitForTests(t)
	parent := canonicalTemp(t)
	root := newRepo(t, parent, "repo")
	link := filepath.Join(parent, "link")
	if err := os.Symlink(root, link); err != nil {
		t.Skipf("symlinks are unavailable here: %v", err)
	}
	_, ts := newRepoServer(t)
	_, first, _ := register(t, ts, root)
	if _, viaLink, _ := register(t, ts, link); first.Grant == "" || viaLink.Grant != first.Grant {
		t.Fatalf("symlink grant %q, want %q", viaLink.Grant, first.Grant)
	}
}

// roadmap: F2.13-AC9
func TestRepositoryMovedRootLeavesNoStaleKey(t *testing.T) {
	gitForTests(t)
	parent := canonicalTemp(t)
	old := newRepo(t, parent, "repo")
	moved := filepath.Join(parent, "moved")
	s, ts := newRepoServer(t)
	_, first, _ := register(t, ts, old)
	if err := os.Rename(old, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(moved, old); err != nil {
		t.Skipf("symlinks are unavailable here: %v", err)
	}
	status, again, _ := register(t, ts, old)
	if status != 200 || again.Root != moved || again.Grant == first.Grant {
		t.Fatalf("status %d reply %+v", status, again)
	}
	if s.repositoryHeld(old) || !s.repositoryHeld(moved) || heldCount(s) != 1 {
		t.Fatalf("held: old=%v moved=%v count=%d", s.repositoryHeld(old), s.repositoryHeld(moved), heldCount(s))
	}
}

// roadmap: F2.13-AC9
func TestRepositorySlowValidationDoesNotBlockTheSet(t *testing.T) {
	s, ts := newServer(t, nil)
	base := t.TempDir() // the validator is fake: the paths need only be absolute on every OS
	fast, slow, other := filepath.Join(base, "fast"), filepath.Join(base, "slow"), filepath.Join(base, "other")
	entered, release := make(chan struct{}), make(chan struct{})
	var releaseOnce sync.Once
	t.Cleanup(func() { releaseOnce.Do(func() { close(release) }) }) // runs before ts.Close: never leaves the handler blocked
	s.ValidateRepository = func(_ context.Context, path string) (string, error) {
		if path == slow {
			close(entered)
			<-release
		}
		return path, nil
	}
	_, held, _ := register(t, ts, fast)
	done, status := make(chan struct{}), make(chan int, 1)
	go func() {
		defer close(done)
		code, _, _, _ := tryRegister(ts, slow)
		status <- code
	}()
	select {
	case <-entered: // the slow validation is running and must hold no lock
	case <-done:
		t.Fatalf("slow registration answered %d without validating", <-status)
	}
	if !s.repositoryHeld(fast) {
		t.Fatal("repositoryHeld blocked or lost the root")
	}
	if resp, _ := do(t, ts, "DELETE", "/repositories/grants/"+held.Grant, "", true); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("delete while another validation runs: %d", resp.StatusCode)
	}
	if code, _, _ := register(t, ts, other); code != 200 {
		t.Fatalf("registration while another validation runs: %d", code)
	}
	releaseOnce.Do(func() { close(release) })
	<-done
}

// roadmap: F2.13-AC9
func TestRepositoryFailedRecheckDropsTheRoot(t *testing.T) {
	gitForTests(t)
	parent := canonicalTemp(t)
	deleted := newRepo(t, parent, "deleted")
	unrooted := newRepo(t, parent, "unrooted")
	s, ts := newRepoServer(t)
	for _, root := range []string{deleted, unrooted} {
		if status, _, _ := register(t, ts, root); status != 200 {
			t.Fatalf("register %d", status)
		}
	}
	if err := os.RemoveAll(deleted); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(unrooted, ".git")); err != nil {
		t.Fatal(err)
	}
	for _, root := range []string{deleted, unrooted} {
		if status, _, _ := register(t, ts, root); status != http.StatusUnprocessableEntity {
			t.Fatalf("re-check of %s: %d", filepath.Base(root), status)
		}
		if s.repositoryHeld(root) {
			t.Fatalf("%s is still held after a failed re-check", filepath.Base(root))
		}
	}
}

// roadmap: F2.13-AC9, F2.13-AC4
func TestRepositoryRevokeIsOnceOnly(t *testing.T) {
	gitForTests(t)
	root := newRepo(t, canonicalTemp(t), "repo")
	s, ts := newRepoServer(t)
	_, reply, _ := register(t, ts, root)
	if resp, _ := do(t, ts, "DELETE", "/repositories/grants/"+reply.Grant, "", true); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("first delete %d", resp.StatusCode)
	}
	if s.repositoryHeld(root) {
		t.Fatal("revoked root is still held")
	}
	resp, body := do(t, ts, "DELETE", "/repositories/grants/"+reply.Grant, "", true)
	if resp.StatusCode != http.StatusNotFound || !strings.Contains(body, `"not_found"`) {
		t.Fatalf("second delete %d %s", resp.StatusCode, body)
	}
}

// roadmap: F2.13-AC9, F2.13-AC8
func TestRepositoryFiftyFirstDistinctRootIsTooMany(t *testing.T) {
	gitForTests(t)
	parent := canonicalTemp(t)
	s, ts := newRepoServer(t)
	var roots []string
	for i := 0; i <= maxRepositories; i++ {
		roots = append(roots, newRepo(t, parent, "r"+strconv.Itoa(i)))
	}
	for _, root := range roots[:maxRepositories] {
		if status, _, _ := register(t, ts, root); status != 200 {
			t.Fatalf("register %d", status)
		}
	}
	status, reply, _ := register(t, ts, roots[maxRepositories])
	if status != http.StatusConflict || reply.Code != "too_many" {
		t.Fatalf("status %d code %q", status, reply.Code)
	}
	if heldCount(s) != maxRepositories || s.repositoryHeld(roots[maxRepositories]) {
		t.Fatal("the refused root is held or the set changed")
	}
	if status, _, _ := register(t, ts, roots[0]); status != 200 {
		t.Fatalf("re-registering a held root at the cap: %d", status)
	}
}

// roadmap: F2.13-AC9
func TestRepositoryBadBodiesAreRefusedBeforeAnyGitRuns(t *testing.T) {
	gitForTests(t)
	root := newRepo(t, canonicalTemp(t), "repo")
	s, ts := newRepoServer(t)
	t.Setenv("PATH", canonicalTemp(t)) // were Git started, the answer would be 422 git_unavailable
	long := root + "/" + strings.Repeat("a", maxRepositoryPathBytes)
	bodies := map[string]string{
		"relative":         pathBody("relative/dir"),
		"empty":            pathBody(""),
		"NUL":              pathBody(root + "\x00"),
		"too long":         pathBody(long),
		"invalid UTF-8":    `{"path":"` + root + "\xff" + `"}`,
		"unknown field":    `{"path":` + strconv.Quote(root) + `,"extra":1}`,
		"malformed JSON":   `{"path":`,
		"not an object":    `[]`,
		"missing path":     `{}`,
		"path is a number": `{"path":5}`,
	}
	for name, body := range bodies {
		t.Run(name, func(t *testing.T) {
			resp, text := do(t, ts, "POST", "/repositories/grants", body, true)
			if resp.StatusCode != http.StatusBadRequest || !strings.Contains(text, `"bad_request"`) {
				t.Fatalf("%d %s", resp.StatusCode, text)
			}
		})
	}
	if heldCount(s) != 0 {
		t.Fatal("a bad body held a root")
	}
}

// roadmap: F2.13-AC9
func TestFreshServerHoldsNoRepositories(t *testing.T) {
	s, _ := newRepoServer(t)
	if heldCount(s) != 0 || s.repositoryHeld("/anything") {
		t.Fatal("a new server holds repositories")
	}
}

// roadmap: F2.13-AC9
func TestRepositoryConcurrentRegistrationsYieldOneGrant(t *testing.T) {
	gitForTests(t)
	root := newRepo(t, canonicalTemp(t), "repo")
	s, ts := newRepoServer(t)
	const workers = 8
	var ready, done sync.WaitGroup
	start := make(chan struct{})
	grants := make([]string, workers)
	errs := make([]error, workers)
	ready.Add(workers)
	done.Add(workers)
	for i := 0; i < workers; i++ {
		go func() {
			defer done.Done()
			ready.Done()
			<-start
			_, reply, _, err := tryRegister(ts, root)
			grants[i], errs[i] = reply.Grant, err
		}()
	}
	ready.Wait()
	close(start)
	done.Wait()
	for i, g := range grants {
		if errs[i] != nil {
			t.Fatal(errs[i])
		}
		if g == "" || g != grants[0] {
			t.Fatalf("grants differ: %v", grants)
		}
	}
	if heldCount(s) != 1 {
		t.Fatalf("%d roots held", heldCount(s))
	}
}

// roadmap: F2.13-AC9
func TestRepositoryPathAppearsOnlyAsTheRootOfASuccess(t *testing.T) {
	gitForTests(t)
	const marker = "marker-secret-7f3a"
	parent := filepath.Join(canonicalTemp(t), marker)
	if err := os.Mkdir(parent, 0o700); err != nil {
		t.Fatal(err)
	}
	root := newRepo(t, parent, "repo")
	plain := filepath.Join(parent, "plain")
	if err := os.Mkdir(plain, 0o700); err != nil {
		t.Fatal(err)
	}
	_, ts := newRepoServer(t)
	_, _, ok := register(t, ts, root)
	var success map[string]any
	_ = json.Unmarshal([]byte(ok), &success)
	if success["root"] != root {
		t.Fatalf("root %v", success["root"])
	}
	delete(success, "root")
	rest, _ := json.Marshal(success)
	if strings.Contains(string(rest), marker) {
		t.Fatalf("path leaked outside root: %s", rest)
	}
	for _, p := range []string{plain, filepath.Join(parent, "absent"), filepath.Join(root, "x")} {
		if _, _, body := register(t, ts, p); strings.Contains(body, marker) {
			t.Fatalf("refusal leaked the path: %s", body)
		}
	}
	_, body := do(t, ts, "DELETE", "/repositories/grants/nope", "", true)
	if strings.Contains(body, marker) {
		t.Fatalf("delete leaked the path: %s", body)
	}
}

// roadmap: F2.13-AC9
func TestRepositoryRegistrationWithoutAValidatorIsUnavailable(t *testing.T) {
	_, ts := newServer(t, nil)
	status, reply, _ := register(t, ts, filepath.Join(t.TempDir(), "x"))
	if status != http.StatusServiceUnavailable || reply.Code != "repositories_unavailable" {
		t.Fatalf("status %d code %q", status, reply.Code)
	}
}

// roadmap: F2.13-AC2
func TestRepositoryNotRootRefusalNamesOnlyTheRootFolder(t *testing.T) {
	gitForTests(t)
	const marker = "marker-secret-5c1d"
	parent := filepath.Join(canonicalTemp(t), marker)
	if err := os.Mkdir(parent, 0o700); err != nil {
		t.Fatal(err)
	}
	root := newRepo(t, parent, "project")
	sub := filepath.Join(root, "src")
	if err := os.Mkdir(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	_, ts := newRepoServer(t)
	status, _, body := register(t, ts, sub)
	var reply struct {
		Error     struct{ Code, Message string }
		RootLabel string `json:"root_label"`
	}
	if err := json.Unmarshal([]byte(body), &reply); err != nil {
		t.Fatal(err)
	}
	if status != http.StatusUnprocessableEntity || reply.Error.Code != "not_repository_root" || reply.RootLabel != "project" {
		t.Fatalf("status %d body %s", status, body)
	}
	if reply.Error.Message != "the folder is not the root of its Git working tree" {
		t.Fatalf("message %q", reply.Error.Message)
	}
	if strings.Contains(body, marker) || strings.Contains(body, "src") {
		t.Fatalf("refusal leaked the path: %s", body)
	}
}

func TestRepositoryOtherRefusalsCarryNoRootLabel(t *testing.T) {
	gitForTests(t)
	_, ts := newRepoServer(t)
	for _, p := range []string{canonicalTemp(t), filepath.Join(canonicalTemp(t), "absent")} {
		if _, _, body := register(t, ts, p); strings.Contains(body, "root_label") {
			t.Fatalf("refusal carries a root label: %s", body)
		}
	}
}

func TestRepositoryRootLabelMustBeOnePathElement(t *testing.T) {
	for _, name := range []string{"", ".", "..", "a/b", `a\b`, "a\x00b", "/abs"} {
		if plainName(name) {
			t.Fatalf("%q accepted as a root label", name)
		}
	}
	for _, name := range []string{"project", "my repo", "zażółć"} {
		if !plainName(name) {
			t.Fatalf("%q refused as a root label", name)
		}
	}
}
