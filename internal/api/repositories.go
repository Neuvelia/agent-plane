package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/Neuvelia/tarmind/internal/canonpath"
)

const (
	// maxRepositories bounds the repository roots one server process holds.
	maxRepositories = 50
	// maxRepositoryPathBytes bounds the path of a registration request.
	maxRepositoryPathBytes = 4096
)

// repoState is the sidecar's in-memory repository set (ADR-0063): canonical
// root to grant id. It is never persisted and never written to an event, the
// store, the capability report or a log. mu guards only the map, never
// validation (which touches the filesystem and Git), so a slow folder cannot
// block other registrations, revokes or repositoryHeld; the insert-if-absent
// under mu keeps one grant per root.
type repoState struct {
	mu    sync.Mutex
	roots map[string]string // canonical root -> grant id
}

// RepositoryValidator returns the canonical root of a Git working tree or an
// error. A refusal that carries a kind implements WorkspaceFailure.
type RepositoryValidator func(ctx context.Context, path string) (string, error)

// workspaceFailure is implemented by gitstate.WorkspaceError; the API reads
// the kind through it with errors.As and never by message.
type workspaceFailure interface {
	error
	WorkspaceFailure() string
}

// workspaceRootNamer is implemented by gitstate.WorkspaceError: the base name
// of the working tree's root for a not_repository_root refusal.
type workspaceRootNamer interface {
	error
	WorkspaceRootName() string
}

type repositoryBody struct {
	Path string `json:"path"`
}

// validRepositoryPath rejects a path before any Git runs. JSON decoding turns
// invalid UTF-8 into U+FFFD, so the U+FFFD check is the effective one; the
// utf8.ValidString check stays as defence in depth.
func validRepositoryPath(path string) bool {
	return path != "" && len(path) <= maxRepositoryPathBytes && utf8.ValidString(path) &&
		!strings.ContainsRune(path, 0) && !strings.ContainsRune(path, utf8.RuneError) && filepath.IsAbs(path)
}

// repositoryHeld reports whether the canonical root is currently registered.
// It is the in-process read accessor the engine can use to enforce the list.
func (s *Server) repositoryHeld(root string) bool {
	s.repos.mu.Lock()
	defer s.repos.mu.Unlock()
	_, ok := s.repos.roots[root]
	return ok
}

// RegisteredRepositories returns a copy of the registered canonical roots, so
// the composition root can enforce the set (ADR-0060 decision 4.2) with one
// read per run start. The copy keeps a later revoke from changing a decision
// already taken.
func (s *Server) RegisteredRepositories() map[string]struct{} {
	s.repos.mu.Lock()
	defer s.repos.mu.Unlock()
	roots := make(map[string]struct{}, len(s.repos.roots))
	for root := range s.repos.roots {
		roots[root] = struct{}{}
	}
	return roots
}

// registerRepository validates a Git working-tree root and holds it. The
// desktop's main process calls it; the renderer cannot reach it (ADR-0063).
// Responses carry the canonical root only on success, never in a refusal.
func (s *Server) registerRepository(w http.ResponseWriter, r *http.Request) {
	var body repositoryBody
	if !readJSON(w, r, &body) {
		return
	}
	if !validRepositoryPath(body.Path) {
		writeError(w, http.StatusBadRequest, "bad_request", "path must be an absolute path of at most 4096 bytes")
		return
	}
	if s.ValidateRepository == nil {
		writeError(w, http.StatusServiceUnavailable, "repositories_unavailable", "repository validation is not configured")
		return
	}
	root, err := s.ValidateRepository(r.Context(), body.Path)
	if s.refuseStopped(w) { // and keep the grant: nothing was learnt about the folder
		return
	}
	if err != nil {
		s.repos.drop(body.Path)
		writeRepositoryRefusal(w, err)
		return
	}
	id, err := s.repos.hold(body.Path, root)
	switch {
	case errors.Is(err, errTooManyRepositories):
		writeError(w, http.StatusConflict, "too_many", "too many repositories are held")
	case err != nil:
		writeError(w, http.StatusInternalServerError, "internal", "cannot create a grant")
	default:
		writeJSON(w, http.StatusOK, map[string]any{"grant": id, "status": "ready", "root": root, "label": filepath.Base(root)})
	}
}

// codeNotRepositoryRoot is the refusal code that also carries root_label.
const codeNotRepositoryRoot = "not_repository_root"

var errTooManyRepositories = errors.New("too many repositories")

// hold records the canonical root and returns its grant, reusing the grant of
// an already held root. A request spelled differently from its canonical root
// forgets the old spelling, so a moved root leaves no stale key behind.
func (r *repoState) hold(requested, root string) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if clean := filepath.Clean(requested); clean != root {
		delete(r.roots, clean)
	}
	if id, ok := r.roots[root]; ok {
		return id, nil
	}
	if len(r.roots) >= maxRepositories {
		return "", errTooManyRepositories
	}
	id, err := newGrantID()
	if err != nil {
		return "", err
	}
	if r.roots == nil {
		r.roots = map[string]string{}
	}
	r.roots[root] = id
	return id, nil
}

// drop forgets the root a failed re-check named. The root may no longer
// resolve, so the cleaned path and its resolved parent are tried too.
func (r *repoState) drop(path string) {
	clean := filepath.Clean(path)
	keys := []string{clean}
	if resolved, err := canonpath.Resolve(clean); err == nil {
		keys = append(keys, resolved)
	}
	if parent, err := canonpath.Resolve(filepath.Dir(clean)); err == nil {
		keys = append(keys, filepath.Join(parent, filepath.Base(clean)))
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, k := range keys {
		delete(r.roots, k)
	}
}

// revokeRepository forgets a grant. Like registerRepository it is main-only.
func (s *Server) revokeRepository(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("grant")
	s.repos.mu.Lock()
	defer s.repos.mu.Unlock()
	for root, held := range s.repos.roots {
		if held == id {
			delete(s.repos.roots, root)
			w.WriteHeader(http.StatusNoContent)
			return
		}
	}
	writeError(w, http.StatusNotFound, "not_found", "no such repository grant")
}

func newGrantID() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw[:]), nil
}

// writeRepositoryRefusal answers 422 with the refusal's code and fixed
// message. A not_repository_root refusal also carries root_label, the base
// name of the working tree's root (F2.13 requirement 3, ADR-0063 decision 6):
// one path element, never the path, and omitted when it is not a plain name.
func writeRepositoryRefusal(w http.ResponseWriter, err error) {
	var b errorBody
	b.Error.Code, b.Error.Message = repositoryRefusal(err)
	var namer workspaceRootNamer
	if b.Error.Code == codeNotRepositoryRoot && errors.As(err, &namer) && plainName(namer.WorkspaceRootName()) {
		b.RootLabel = namer.WorkspaceRootName()
	}
	writeJSON(w, http.StatusUnprocessableEntity, b)
}

// plainName reports whether name is one path element: no separator, no NUL.
func plainName(name string) bool {
	return name != "" && name != "." && name != ".." && utf8.ValidString(name) &&
		!strings.ContainsAny(name, "/\\\x00") && filepath.Base(name) == name
}

// repositoryRefusal maps a gitstate failure kind to the API code and a fixed
// message that never names the path.
func repositoryRefusal(err error) (code, message string) {
	var failure workspaceFailure
	kind := ""
	if errors.As(err, &failure) {
		kind = failure.WorkspaceFailure()
	}
	switch kind {
	case "missing":
		return "missing", "the folder does not exist"
	case "not_accessible":
		return "not_accessible", "the folder cannot be read"
	case "not_git_repository":
		return "not_git_repository", "the folder is not a Git working tree"
	case codeNotRepositoryRoot:
		return codeNotRepositoryRoot, "the folder is not the root of its Git working tree"
	case "no_commit":
		return "no_commit", "the repository has no commit yet"
	}
	return "git_unavailable", "Git could not inspect the folder"
}
