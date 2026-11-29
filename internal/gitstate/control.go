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
	// include.path and includeIf.*.path in the same config files. Only one
	// level of includes is followed.
	Files []string
}

// referenceKeys selects the config keys whose values name a control location.
// Git lowercases section and key names in --get-regexp output.
const referenceKeys = `^(core\.(hookspath|excludesfile|attributesfile)|include\.path|includeif\..+\.path)$`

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
	for _, dir := range dirs {
		for _, name := range []string{"config", "config.worktree"} {
			if err := paths.addReferences(ctx, root, filepath.Join(dir, name)); err != nil {
				return ControlPaths{}, err
			}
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
		dir, err := filepath.EvalSymlinks(line)
		if err != nil {
			return nil, err
		}
		if !slices.Contains(dirs, dir) {
			dirs = append(dirs, dir)
		}
	}
	return dirs, nil
}

// addReferences adds the control locations named in one config file. A
// missing file or one without matching keys adds nothing.
func (p *ControlPaths) addReferences(ctx context.Context, root, configFile string) error {
	if _, err := os.Lstat(configFile); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	result, err := Run(ctx, root, RunOptions{}, "config", "--file", configFile, "--null", "--get-regexp", referenceKeys)
	if err != nil {
		if result.ExitCode == 1 { // git config: no matching key
			return nil
		}
		return err
	}
	for _, entry := range bytes.Split(result.Stdout, []byte{0}) {
		key, value, ok := strings.Cut(string(entry), "\n")
		if !ok || value == "" {
			continue
		}
		p.add(key, referencePath(root, configFile, key, value))
	}
	return nil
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
