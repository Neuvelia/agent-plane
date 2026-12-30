package main

import (
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// docs/install.md tells a person which file to download, so its names must be
// the ones the builds give: the archives of this tool and the desktop packages of
// electron-builder.
//
// roadmap: REL1-AC23
func TestInstallPageNamesTheFilesThatAreBuilt(t *testing.T) {
	builder := string(read(t, filepath.Join("..", "..", "desktop", "electron-builder.cjs")))
	for _, template := range []string{"'tarmind-desktop-${version}-linux-${env.TARMIND_ARCH}.${ext}'", "'${productName}-${version}-${arch}.${ext}'"} {
		if !strings.Contains(builder, template) {
			t.Errorf("electron-builder.cjs no longer names a package %s", template)
		}
	}
	want := map[string]bool{}
	for _, name := range releaseAssetNames(testVersion) {
		want[name] = true
	}
	files := regexp.MustCompile(`(?i)tarmind[a-z0-9._-]*\.(tar\.gz|deb|dmg|appimage)`)
	named := map[string]bool{}
	for _, name := range files.FindAllString(string(read(t, filepath.Join("..", "..", "docs", "install.md"))), -1) {
		named[name] = true
	}
	if got := slices.Sorted(maps.Keys(named)); !slices.Equal(got, slices.Sorted(maps.Keys(want))) {
		t.Errorf("docs/install.md names %v, want %v", got, slices.Sorted(maps.Keys(want)))
	}
}
