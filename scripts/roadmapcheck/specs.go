package main

import (
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

const specDir = "docs/features"

var specNamePattern = regexp.MustCompile(`^(F\d\.\d+[a-z]?(?:-E\d+)?|FX\.\d+|REL\d+)-.+\.md$`)

// checkSpec requires an entry's spec to exist in docs/features and to be named
// after the entry, or after its parent for a derived entry that shares the
// parent's spec. The path is published in the feed (REL2).
func (c *checker) checkSpec(f *feature) {
	if f.Spec == "" {
		return
	}
	name := path.Base(f.Spec)
	match := specNamePattern.FindStringSubmatch(name)
	if f.Spec != path.Join(specDir, name) || match == nil ||
		(match[1] != f.ID && !(f.Kind == kindDerived && match[1] == f.Parent)) {
		c.out.errorf(f.location(), "spec %s does not match the id: want %s/<id>-*.md (a derived entry may use its parent's id)", f.Spec, specDir)
		return
	}
	info, err := os.Lstat(filepath.Join(c.root, f.Spec))
	switch {
	case os.IsNotExist(err):
		c.out.errorf(f.location(), "spec %s does not exist", f.Spec)
	case err != nil:
		c.out.errorf(f.location(), "cannot inspect spec %s: %v", f.Spec, err)
	case !info.Mode().IsRegular():
		c.out.errorf(f.location(), "spec %s must be a regular file", f.Spec)
	}
}

// checkSpecFiles requires every spec file to belong to a registry entry.
func (c *checker) checkSpecFiles() {
	files, err := os.ReadDir(filepath.Join(c.root, specDir))
	if os.IsNotExist(err) {
		return
	}
	if err != nil {
		c.out.errorf(specDir, "cannot list specs: %v", err)
		return
	}
	for _, file := range files {
		name := file.Name()
		if file.IsDir() || !strings.HasSuffix(name, ".md") || name == "README.md" || name == "_template.md" {
			continue
		}
		match := specNamePattern.FindStringSubmatch(name)
		switch {
		case match == nil:
			c.out.errorf(path.Join(specDir, name), "spec file name does not start with a feature id")
		case c.features[match[1]] == nil:
			c.out.errorf(path.Join(specDir, name), "spec id %s is not in %s", match[1], featuresPath)
		}
	}
}
