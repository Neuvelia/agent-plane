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
	release := string(testVersion)
	want := map[string]bool{}
	for _, arch := range []string{"arm64", "x64"} {
		want["Tarmind-"+release+"-"+arch+".dmg"] = true
	}
	for _, platform := range targets {
		want[platform.archiveName(testVersion)+".tar.gz"] = true
	}
	for _, arch := range []string{"amd64", "arm64"} {
		want["tarmind-desktop-"+release+"-linux-"+arch+".deb"] = true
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
