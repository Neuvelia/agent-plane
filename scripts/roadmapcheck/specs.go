package main

import (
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
	if !c.exists(f.Spec) {
		c.out.errorf(f.location(), "spec %s does not exist", f.Spec)
		return
	}
	name := path.Base(f.Spec)
	own := strings.HasPrefix(name, f.ID+"-")
	parents := f.Kind == kindDerived && strings.HasPrefix(name, f.Parent+"-")
	if f.Spec != path.Join(specDir, name) || (!own && !parents) {
		c.out.errorf(f.location(), "spec %s does not match the id: want %s/<id>-*.md (a derived entry may use its parent's id)", f.Spec, specDir)
	}
}

// checkSpecFiles requires every spec file to belong to a registry entry.
func (c *checker) checkSpecFiles() {
	// Glob fails only on a malformed pattern, and this one is constant after root.
	files, _ := filepath.Glob(filepath.Join(c.root, specDir, "*.md"))
	for _, file := range files {
		name := filepath.Base(file)
		if name == "README.md" || name == "_template.md" {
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
