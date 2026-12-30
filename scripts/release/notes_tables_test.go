package main

import (
	"slices"
	"strings"
	"testing"
)

func checkPreviews(t *testing.T, check func(*testing.T, version, bool, string)) {
	t.Helper()
	for _, release := range []version{testVersion, "1.2.3"} {
		tag := "v" + string(release)
		for _, mode := range []string{"cli", "desktop"} {
			t.Run(tag+"/"+mode, func(t *testing.T) {
				args := []string{"notes", tag}
				if mode == "desktop" {
					directory, _ := releaseFixture(t, release)
					args = append(args, directory)
				}
				var notes strings.Builder
				if err := run(&notes, args); err != nil {
					t.Fatal(err)
				}
				check(t, release, mode == "desktop", notes.String())
			})
		}
	}
}

// roadmap: REL1-AC23
func TestReleaseNotesDownloadTables(t *testing.T) {
	checkPreviews(t, func(t *testing.T, release version, desktop bool, text string) {
		// The installer patterns are pinned against electron-builder.cjs by
		// TestInstallPageNamesTheFilesThatAreBuilt. Intel uses x64 only for DMGs.
		v := string(release)
		platforms := map[target]struct{ label, installer string }{
			{"darwin", "amd64"}: {"macOS, Intel", "Tarmind-" + v + "-x64.dmg"},
			{"darwin", "arm64"}: {"macOS, Apple silicon", "Tarmind-" + v + "-arm64.dmg"},
			{"linux", "amd64"}:  {"Linux, x86-64", "tarmind-desktop-" + v + "-linux-amd64.deb"},
			{"linux", "arm64"}:  {"Linux, ARM64", "tarmind-desktop-" + v + "-linux-arm64.deb"},
		}
		var want, got []string
		for _, platform := range targets {
			entry := platforms[platform]
			want = append(want, "Command line tool | "+entry.label+" | `"+platform.archiveName(release)+".tar.gz`")
			if desktop {
				want = append(want, "Desktop app | "+entry.label+" | `"+entry.installer+"`")
			}
		}
		var table string
		for line := range strings.SplitSeq(text, "\n") {
			if !strings.HasPrefix(line, "|") || line == "| --- | --- |" {
				continue
			}
			row := strings.Trim(line, "| ")
			if title, ok := strings.CutPrefix(row, "Platform | "); ok {
				table = title
			} else {
				got = append(got, table+" | "+row)
			}
		}
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Errorf("download rows = %q, want %q", got, want)
		}
	})
}
