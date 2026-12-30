package main

import (
	_ "embed" // the texts below
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"text/template"
)

// The texts state the limits of REL1 requirement 11. They are not Markdown files
// by name, because CI runs no job for a change of Markdown files only.
var (
	//go:embed README.tmpl
	readmeText string
	//go:embed notes.tmpl
	notesText string

	readmeTemplate = template.Must(template.New("README").Parse(readmeText))
	notesTemplate  = template.Must(template.New("notes").Parse(notesText))
)

type textValues struct {
	Version    version
	Prerelease bool
	Archive    string
	MacOS      bool
	Installers []installer
}

func writeReadme(path string, release version, platform target) error {
	var text strings.Builder
	values := textValues{
		Version: release, Prerelease: release.prerelease(),
		Archive: platform.archiveName(release), MacOS: platform.os == "darwin",
	}
	if err := readmeTemplate.Execute(&text, values); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(text.String()), regularFileMode)
}

func writeNotes(out io.Writer, release version) error {
	return notesTemplate.Execute(out, textValues{Version: release, Prerelease: release.prerelease()})
}

type installer struct {
	Platform string
	Name     string
}

func writeDesktopNotes(out io.Writer, release version, directory string) error {
	installers := []installer{
		{"Linux, x86-64", "tarmind-desktop-" + string(release) + "-linux-amd64.deb"},
		{"Linux, ARM64", "tarmind-desktop-" + string(release) + "-linux-arm64.deb"},
		{"macOS, Apple silicon", "Tarmind-" + string(release) + "-arm64.dmg"},
		{"macOS, Intel", "Tarmind-" + string(release) + "-x64.dmg"},
	}
	var names []string
	for _, file := range installers {
		names = append(names, file.Name)
	}
	for _, platform := range targets {
		names = append(names, platform.archiveName(release)+".tar.gz")
	}
	if err := verifyInventory(directory, names); err != nil {
		return err
	}
	return notesTemplate.Execute(out, textValues{Version: release, Prerelease: release.prerelease(), Installers: installers})
}

// verifyInventory uses only the expected names when opening files. The combined
// manifest may list platforms in any order, but each must occur exactly once.
func verifyInventory(directory string, names []string) error {
	if err := checkReleaseDirectory(directory, names); err != nil {
		return err
	}
	manifest, err := readReleaseManifest(directory)
	if err != nil {
		return err
	}
	content, terminated := strings.CutSuffix(string(manifest), "\n")
	if !terminated {
		return fmt.Errorf("SHA256SUMS must end with LF")
	}
	var expected []string
	for _, name := range names {
		path := filepath.Join(directory, name)
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() || info.Size() == 0 {
			return fmt.Errorf("expected a nonempty regular file: %s", name)
		}
		sum, _, err := checksum(path)
		if err != nil {
			return err
		}
		expected = append(expected, sum+"  "+name)
	}
	lines := strings.Split(content, "\n")
	slices.Sort(lines)
	slices.Sort(expected)
	if !slices.Equal(lines, expected) {
		return fmt.Errorf("SHA256SUMS must match all CLI archives and desktop installers for this tag")
	}
	return nil
}

func checkReleaseDirectory(directory string, names []string) error {
	// A trailing slash would make Lstat follow a directory symlink.
	info, err := os.Lstat(filepath.Clean(directory))
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("expected a release directory, not a file or symbolic link")
	}
	// Join cleans paths below. With a symlink followed by ".." that can
	// point at a different directory from the one supplied by the caller.
	original, err := os.Stat(directory)
	if err != nil {
		return err
	}
	if !os.SameFile(info, original) {
		return fmt.Errorf("use an unambiguous release directory path without parent directory references")
	}
	entries, err := os.ReadDir(directory)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.Name() != "SHA256SUMS" && !slices.Contains(names, entry.Name()) {
			return fmt.Errorf("unexpected release directory entry %q", entry.Name())
		}
	}
	return nil
}

func readReleaseManifest(directory string) ([]byte, error) {
	manifestPath := filepath.Join(directory, "SHA256SUMS")
	info, err := os.Lstat(manifestPath)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > 4096 {
		return nil, fmt.Errorf("invalid SHA256SUMS for eight files")
	}
	return os.ReadFile(manifestPath)
}
