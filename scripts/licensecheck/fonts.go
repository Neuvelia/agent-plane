package main

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
)

// fontLicenses names the license file of every bundled font family. A font of
// another family fails until its license is added here.
var fontLicenses = map[string]string{
	"geist":      "LICENSE-Geist.txt",
	"geist-mono": "LICENSE-Geist-Mono.txt",
}

// fontSubset is the part of a font file name after its family.
var fontSubset = regexp.MustCompile(`-(latin|latin-ext)-wght-normal\.woff2$`)

// bundledFonts lists the license of each font family of the desktop app. A font
// without a mapped and present license file is listed without one, so it fails.
func bundledFonts(root string) ([]dependency, error) {
	dir := filepath.Join(root, "desktop", "src", "design", "fonts")
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var fonts []dependency
	for _, e := range entries {
		if licenseName.MatchString(e.Name()) {
			continue
		}
		font := dependency{name: "bundled font " + e.Name()}
		if license := fontLicenses[fontSubset.ReplaceAllString(e.Name(), "")]; license != "" {
			path := filepath.Join(dir, license)
			if _, err := os.Stat(path); err == nil {
				font = dependency{name: "bundled font license " + license, files: []string{path}}
			}
		}
		if !slices.ContainsFunc(fonts, func(d dependency) bool { return d.name == font.name }) {
			fonts = append(fonts, font)
		}
	}
	return fonts, nil
}
