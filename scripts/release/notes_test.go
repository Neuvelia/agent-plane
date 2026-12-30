package main

import (
	"maps"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// releaseAssetNames is the set of downloads of a release: the archives of this
// tool and the desktop packages named by electron-builder (REL1 AC14).
func releaseAssetNames(release version) []string {
	var names []string
	for _, platform := range targets {
		names = append(names, platform.archiveName(release)+".tar.gz")
	}
	for _, arch := range []string{"arm64", "x64"} {
		names = append(names, "Tarmind-"+string(release)+"-"+arch+".dmg")
	}
	for _, arch := range []string{"amd64", "arm64"} {
		names = append(names, "tarmind-desktop-"+string(release)+"-linux-"+arch+".deb")
	}
	return names
}

// roadmap: REL1-AC23
func TestNotesNameExactlyTheReleaseAssets(t *testing.T) {
	files := regexp.MustCompile("`(?i)(tarmind[a-z0-9._-]*\\.(?:tar\\.gz|deb|dmg|appimage|exe|msi|zip))`")
	for _, release := range []version{testVersion, "1.0.0"} {
		var notes strings.Builder
		if err := writeNotes(&notes, release); err != nil {
			t.Fatal(err)
		}
		text := notes.String()
		named := map[string]bool{}
		for _, match := range files.FindAllStringSubmatch(text, -1) {
			named[match[1]] = true
		}
		want := releaseAssetNames(release)
		if got := slices.Sorted(maps.Keys(named)); !slices.Equal(got, slices.Sorted(slices.Values(want))) {
			t.Errorf("notes of %s name %v, want %v", release, got, slices.Sorted(slices.Values(want)))
		}
		guide := "https://github.com/Neuvelia/agent-plane/blob/v" + string(release) + "/docs/install.md"
		for _, required := range []string{guide, "SHA256SUMS", "gh attestation verify", "not signed", "source-available"} {
			if !strings.Contains(text, required) {
				t.Errorf("notes of %s lack %q", release, required)
			}
		}
		lower := strings.ToLower(text)
		for _, forbidden := range []string{"windows", "{{", "<version>", "x.y.z", "already available", "is available now"} {
			if strings.Contains(lower, forbidden) {
				t.Errorf("notes of %s contain %q", release, forbidden)
			}
		}
		if got := strings.Contains(lower, "pre-release for testing"); got != release.prerelease() {
			t.Errorf("notes of %s: pre-release notice = %v", release, got)
		}
	}
}
