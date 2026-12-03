package cliproc

import (
	"os"
	"path/filepath"
	"strings"
)

// StageEnvironment means the private directory broke an environment rule (it
// lay inside the workspace, or could not be removed).
const StageEnvironment Stage = "environment"

// PrivateDirError reports a private directory failure under a Stage, with a
// safe message that never carries a path or the underlying error text. Cause is
// kept for errors.Is and errors.As only.
type PrivateDirError struct {
	Stage   Stage
	Message string
	Cause   error
}

func (e *PrivateDirError) Error() string { return e.Message }

// Unwrap exposes the retained cause.
func (e *PrivateDirError) Unwrap() error { return e.Cause }

// DirVar names one environment variable that points into a private directory:
// Sub is empty for the directory itself (HOME) or a relative subdirectory that
// is created with it (CLAUDE_CONFIG_DIR -> "config", XDG_CONFIG_HOME -> ".config").
type DirVar struct{ Name, Sub string }

// DirVars is the set of variables an adapter points into its private directory.
type DirVars []DirVar

// Environment returns the NAME=VALUE entries for the directory dir.
func (v DirVars) Environment(dir string) []string {
	env := make([]string, 0, len(v))
	for _, item := range v {
		env = append(env, item.Name+"="+filepath.Join(dir, filepath.FromSlash(item.Sub)))
	}
	return env
}

// validate rejects a Sub that is not a local relative path ("..", absolute or
// empty-after-cleaning forms), which would point a variable outside the
// private directory. It runs before anything is created.
func (v DirVars) validate() error {
	for _, item := range v {
		if item.Sub != "" && !filepath.IsLocal(filepath.FromSlash(item.Sub)) {
			return &PrivateDirError{Stage: StageEnvironment, Message: "private directory variable must name a subdirectory inside it"}
		}
	}
	return nil
}

// NewPrivateDir creates a private temporary directory outside the workspace,
// with each Sub of vars created inside it, all mode 0700. The caller removes it
// with RemovePrivateDir after the run. An empty workspace skips the containment
// check (capability probes have no workspace). The prefix names the adapter in
// the temporary directory's name. Failures are *PrivateDirError.
func NewPrivateDir(prefix, workspace string, vars DirVars) (string, error) {
	if err := vars.validate(); err != nil {
		return "", err
	}
	dir, err := os.MkdirTemp("", prefix)
	if err != nil {
		return "", &PrivateDirError{Stage: StageStart, Message: "cannot create private home directory", Cause: err}
	}
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil || (workspace != "" && Within(workspace, resolved)) {
		_ = os.RemoveAll(dir)
		return "", &PrivateDirError{Stage: StageEnvironment, Message: "private home directory must be outside the workspace", Cause: err}
	}
	for _, item := range vars {
		if item.Sub == "" {
			continue
		}
		if err = os.MkdirAll(filepath.Join(resolved, filepath.FromSlash(item.Sub)), 0700); err != nil {
			_ = os.RemoveAll(dir)
			return "", &PrivateDirError{Stage: StageStart, Message: "cannot create private config directory", Cause: err}
		}
	}
	return resolved, nil
}

// RemovePrivateDir deletes a directory created by NewPrivateDir. A failed
// removal must always be reported: the directory may hold credential caches.
func RemovePrivateDir(dir string) error {
	if err := os.RemoveAll(dir); err != nil {
		return &PrivateDirError{Stage: StageEnvironment, Message: "cannot remove private home directory", Cause: err}
	}
	return nil
}

// Within reports whether path equals root or lies below it, lexically.
func Within(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
