package gitstate

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Neuvelia/tarmind/internal/canonpath"
)

// ControlPaths are the Git control locations of a worktree that snapshots
// exclude yet that change what Git reports or runs. An adapter that lets a
// process write files can fingerprint them before and after the run.
type ControlPaths struct {
	// Dirs are the symlink-resolved shared (common) Git directory first and,
	// for a linked worktree, its own per-worktree directory.
	Dirs []string
	// Hooks are hook directories named by core.hooksPath in the repository's
	// own config files (`config`, `config.worktree`), cleaned but not resolved:
	// they may not exist yet.
	Hooks []string
	// Files are files named by core.excludesFile, core.attributesFile,
	// include.path and includeIf.*.path in the same config files, plus every
	// workspace path any other value names (a program in core.fsmonitor,
	// filter.*.clean, diff.*.textconv, alias.*, ...). Files included by those
	// config files are read too; includes nested deeper are not followed.
	Files []string
}

// referenceKeys are the config keys whose value is itself a control location.
// Git lowercases section and key names in its output.
var referenceKeys = map[string]bool{"core.hookspath": true, "core.excludesfile": true, "core.attributesfile": true}

func isInclude(key string) bool {
	return key == "include.path" || (strings.HasPrefix(key, "includeif.") && strings.HasSuffix(key, ".path"))
}

// GitControlPaths resolves the control locations of the worktree root. It
// reads the repository's local config files directly (`git config --file`), so
// neither the engine's own `-c` overrides nor global or system config are
// involved: those live outside the workspace.
func GitControlPaths(ctx context.Context, root string) (ControlPaths, error) {
	dirs, err := gitDirs(ctx, root)
	if err != nil {
		return ControlPaths{}, err
	}
	paths := ControlPaths{Dirs: dirs}
	var includes []string
	for _, dir := range dirs {
		for _, name := range []string{"config", "config.worktree"} {
			found, err := paths.addReferences(ctx, root, filepath.Join(dir, name))
			if err != nil {
				return ControlPaths{}, err
			}
			includes = append(includes, found...)
		}
	}
	for _, include := range includes {
		if _, err := paths.addReferences(ctx, root, include); err != nil {
			return ControlPaths{}, err
		}
	}
	return paths, nil
}

// gitDirs returns the shared Git directory and, when different, the
// per-worktree one. `--path-format=absolute` needs Git 2.31, so relative
// output is resolved against root (rev-parse runs in root).
func gitDirs(ctx context.Context, root string) ([]string, error) {
	result, err := Run(ctx, root, RunOptions{}, "rev-parse", "--git-common-dir", "--git-dir")
	if err != nil {
		return nil, err
	}
	var dirs []string
	for _, line := range strings.Split(strings.TrimSuffix(string(result.Stdout), "\n"), "\n") {
		if !filepath.IsAbs(line) {
			line = filepath.Join(root, line)
		}
		dir, err := canonpath.Resolve(line)
		if err != nil {
			return nil, err
		}
		if !slices.Contains(dirs, dir) {
			dirs = append(dirs, dir)
		}
	}
	return dirs, nil
}

// addReferences adds the control locations named in one config file and
// returns the files it includes. A missing file adds nothing.
func (p *ControlPaths) addReferences(ctx context.Context, root, configFile string) ([]string, error) {
	if _, err := os.Lstat(configFile); errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	result, err := Run(ctx, root, RunOptions{}, "config", "--file", configFile, "--null", "--list")
	if err != nil {
		return nil, err
	}
	var includes []string
	for _, entry := range bytes.Split(result.Stdout, []byte{0}) {
		key, value, ok := strings.Cut(string(entry), "\n")
		if !ok || value == "" {
			continue
		}
		if include := p.addEntry(root, configFile, key, value); include != "" {
			includes = append(includes, include)
		}
	}
	return includes, nil
}

// addEntry adds the locations one config entry names and returns the file it
// includes, if any.
func (p *ControlPaths) addEntry(root, configFile, key, value string) string {
	switch {
	case referenceKeys[key] || isInclude(key):
		path := referencePath(root, configFile, key, value)
		p.add(key, path)
		if isInclude(key) {
			return path
		}
	case !nonProgramSection(key):
		p.addNamedPaths(root, value)
	}
	return ""
}

// nonProgramSection reports keys whose values are refs, remotes or URLs,
// never a program or file Git runs or reads from the workspace.
func nonProgramSection(key string) bool {
	for _, prefix := range []string{"remote.", "branch.", "url."} {
		if strings.HasPrefix(key, prefix) {
			return true
		}
	}
	return false
}

// addNamedPaths guards every workspace path a config value names, such as
// `tools/fsmon.sh` in core.fsmonitor or `scripts/clean %f` in a filter: Git
// runs such a program from the worktree root, so rewriting it (even in an
// ignored path the evidence never shows) runs code at the user's next Git
// command. Only words containing a slash count; a bare word is a PATH lookup.
func (p *ControlPaths) addNamedPaths(root, value string) {
	for _, word := range strings.Fields(value) {
		word = strings.Trim(word, "\"'!;&|()")
		if !strings.Contains(word, "/") || strings.Contains(word, "://") {
			continue
		}
		path := referencePath(root, "", "", word)
		if path == "" || path == root || !within(root, path) {
			continue
		}
		p.add("", path)
	}
}

// within reports whether path lies at or below root, lexically.
func within(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func (p *ControlPaths) add(key, path string) {
	if path == "" {
		return
	}
	target := &p.Files
	if key == "core.hookspath" {
		target = &p.Hooks
	}
	if !slices.Contains(*target, path) {
		*target = append(*target, path)
	}
}

// referencePath turns a config value into an absolute path the way Git reads
// it: `~/` is the user's home, an include is relative to its config file, and
// the other keys are relative to the worktree root. It returns "" for a value
// it cannot place (a `~user` form or no home directory).
func referencePath(root, configFile, key, value string) string {
	if strings.HasPrefix(value, "~") {
		home, err := os.UserHomeDir()
		if err != nil || !strings.HasPrefix(value, "~/") {
			return ""
		}
		return filepath.Join(home, value[2:])
	}
	if filepath.IsAbs(value) {
		return filepath.Clean(value)
	}
	if strings.HasPrefix(key, "include") {
		return filepath.Join(filepath.Dir(configFile), value)
	}
	return filepath.Join(root, value)
}
