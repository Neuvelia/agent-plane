package main

import (
	"fmt"
	"regexp"
	"strings"
)

// version is a semantic version without the "v" of its tag. parseTag is the only
// way to make one from outside input, so it is safe in file names and flags.
type version string

const (
	numericID    = `(?:0|[1-9][0-9]*)`
	prereleaseID = `(?:` + numericID + `|[0-9]*[A-Za-z-][0-9A-Za-z-]*)`
)

// tagPattern is Semantic Versioning 2.0.0 after a "v", without build metadata:
// tags that differ only there are the same version, and GitHub changes the "+"
// in asset names.
var tagPattern = regexp.MustCompile(`\Av(` + numericID + `\.` + numericID + `\.` + numericID +
	`(?:-` + prereleaseID + `(?:\.` + prereleaseID + `)*)?)\z`)

// maxTagLength keeps archive names below the limits of common file systems.
const maxTagLength = 100

func parseTag(tag string) (version, error) {
	match := tagPattern.FindStringSubmatch(tag)
	if match == nil || len(tag) > maxTagLength {
		return "", fmt.Errorf("tag %q is not a release tag: want v and a semantic version without build metadata, such as v0.1.0-alpha.1 or v1.2.3", tag)
	}
	return version(match[1]), nil
}

func (v version) prerelease() bool {
	return strings.Contains(string(v), "-")
}
