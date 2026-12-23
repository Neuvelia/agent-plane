//go:build !windows

package canonpath

import "path/filepath"

func resolve(path string) (string, error) { return filepath.EvalSymlinks(path) }
