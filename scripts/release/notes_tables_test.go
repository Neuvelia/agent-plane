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
func TestReleaseNotesDownloadTable(t *testing.T) {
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
		header := []string{"| Platform | Command line tool |", "| --- | --- |"}
		if desktop {
			header = []string{"| Platform | Command line tool | Desktop app |", "| --- | --- | --- |"}
		}
		var want, got []string
		for _, platform := range targets {
			entry := platforms[platform]
			row := "| " + entry.label + " | `" + platform.archiveName(release) + ".tar.gz` |"
			if desktop {
				row += " `" + entry.installer + "` |"
			}
			want = append(want, row)
		}
		for line := range strings.SplitSeq(text, "\n") {
			if strings.HasPrefix(line, "|") {
				got = append(got, line)
			}
		}
		// A blank line inside the rows would end the table in Markdown.
		if !strings.Contains(text, "\n\n"+strings.Join(got, "\n")+"\n\n") {
			t.Errorf("the download rows are not one table: %q", got)
		}
		if len(got) < len(header) || !slices.Equal(got[:len(header)], header) {
			t.Fatalf("table = %q, want the header %q", got, header)
		}
		rows := got[len(header):]
		slices.Sort(rows)
		slices.Sort(want)
		if !slices.Equal(rows, want) {
			t.Errorf("download rows = %q, want %q", rows, want)
		}
	})
}
