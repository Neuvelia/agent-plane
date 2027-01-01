package main

import (
	"errors"
	"os"
	"path/filepath"
	goruntime "runtime"
)

// errSystemOutput refuses an output that replacing would damage: /dev/stdout is
// a link, and a rename puts a plain file in its place for the whole machine.
var errSystemOutput = errors.New("the path is in /dev or /proc, or is a link that leads there; name a plain file")

// maxLinkHops is where Linux stops following links too, so a longer chain
// leads nowhere.
const maxLinkHops = 40

// refuseSystemOutput refuses a path whose folder is in /dev or /proc, and a link
// that passes through such a folder on its way. Each hop is checked, because
// /proc/self/fd/1 itself leads on to a regular file when stdout is redirected.
// It only reads. A path it cannot follow is left for the write to report.
func refuseSystemOutput(path string) error {
	if goruntime.GOOS == "windows" {
		return nil // no such folders; /dev would name a plain C:\dev
	}
	for range maxLinkHops {
		// Split does not clean: ".." counts after the link before it is resolved.
		dir, base := filepath.Split(path)
		dir, err := resolvedFolder(dir)
		if err != nil {
			return nil
		}
		if inSystemFolder(dir) {
			return errSystemOutput
		}
		next, err := os.Readlink(filepath.Join(dir, base))
		if err != nil {
			return nil // not a link, or absent
		}
		if !filepath.IsAbs(next) {
			next = dir + string(filepath.Separator) + next
		}
		path = next
	}
	return nil
}

// resolvedFolder is the absolute path of dir without links.
func resolvedFolder(dir string) (string, error) {
	if !filepath.IsAbs(dir) {
		wd, err := os.Getwd()
		if err != nil {
			return "", err
		}
		dir = wd + string(filepath.Separator) + dir
	}
	return filepath.EvalSymlinks(dir)
}

func inSystemFolder(dir string) bool {
	for _, system := range []string{"/dev", "/proc"} {
		if info, err := os.Stat(system); err == nil && insideDirectory(dir, info) {
			return true
		}
	}
	return false
}
