package main

import (
	_ "embed" // the texts below
	"io"
	"os"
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
	Tag        string
	Prerelease bool
	Archive    string
	MacOS      bool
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
	return notesTemplate.Execute(out, textValues{Version: release, Tag: "v" + string(release), Prerelease: release.prerelease()})
}
