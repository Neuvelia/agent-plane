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
)

const (
	// MaxRepositories bounds the repository roots one server process holds.
	MaxRepositories = 50
	// maxRepositoryPathBytes bounds the path of a registration request.
	maxRepositoryPathBytes = 4096
)

// repoState is the sidecar's in-memory repository set (ADR-0063): canonical
// root to grant id. It is never persisted and never written to an event, the
// store, the capability report or a log. mu is held across validation so two
// registrations of one root end with exactly one grant.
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

type repositoryBody struct {
	Path string `json:"path"`
}

// validRepositoryPath rejects a path before any Git runs. JSON decoding turns
// invalid UTF-8 into U+FFFD, so that rune is refused too.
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
		writeError(w, http.StatusServiceUnavailable, "unavailable", "repository validation is not configured")
		return
	}
	s.repos.mu.Lock()
	defer s.repos.mu.Unlock()
	root, err := s.ValidateRepository(r.Context(), body.Path)
	if err != nil {
		s.dropRepository(body.Path)
		code, message := repositoryRefusal(err)
		writeError(w, http.StatusUnprocessableEntity, code, message)
		return
	}
	id, held := s.repos.roots[root]
	if !held {
		if len(s.repos.roots) >= MaxRepositories {
			writeError(w, http.StatusConflict, "too_many", "too many repositories are held")
			return
		}
		if id, err = newGrantID(); err != nil {
			writeError(w, http.StatusInternalServerError, "internal", "cannot create a grant")
			return
		}
		if s.repos.roots == nil {
			s.repos.roots = map[string]string{}
		}
		s.repos.roots[root] = id
	}
	writeJSON(w, http.StatusOK, map[string]any{"grant": id, "status": "ready", "root": root, "label": filepath.Base(root)})
}

// dropRepository forgets the root a failed re-check named. The root may no
// longer resolve, so the cleaned path and its resolved parent are tried too.
// Callers hold s.repos.mu.
func (s *Server) dropRepository(path string) {
	clean := filepath.Clean(path)
	delete(s.repos.roots, clean)
	if resolved, err := filepath.EvalSymlinks(clean); err == nil {
		delete(s.repos.roots, resolved)
	}
	if parent, err := filepath.EvalSymlinks(filepath.Dir(clean)); err == nil {
		delete(s.repos.roots, filepath.Join(parent, filepath.Base(clean)))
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
	case "not_repository_root":
		return "not_repository_root", "the folder is not the root of its Git working tree"
	case "no_commit":
		return "no_commit", "the repository has no commit yet"
	}
	return "git_unavailable", "Git could not inspect the folder"
}
