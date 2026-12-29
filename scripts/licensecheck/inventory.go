package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// dependency is one piece of other people's software that is shipped: its
// license is either a declared SPDX expression or the text of license files.
type dependency struct {
	name       string
	expression string
	files      []string
}

func (d dependency) check() error {
	if d.files == nil {
		if d.expression == "" {
			return errors.New("no license file and no declared license")
		}
		return checkExpression(d.expression)
	}
	for _, path := range d.files {
		text, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if err := checkText(string(text)); err != nil {
			return fmt.Errorf("%s: %w", filepath.Base(path), err)
		}
	}
	return nil
}

var licenseName = regexp.MustCompile(`(?i)^(licen[sc]e|copying)`)

// licenseFiles returns the license files of a directory, or nil when it has none.
func licenseFiles(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var files []string
	for _, e := range entries {
		if !e.IsDir() && licenseName.MatchString(e.Name()) {
			files = append(files, filepath.Join(dir, e.Name()))
		}
	}
	return files, nil
}

// releaseTargets are the platforms whose modules are shipped (REL1).
var releaseTargets = []string{"darwin/amd64", "darwin/arm64", "linux/amd64", "linux/arm64"}

// goModules lists the modules built into cmd/tarmind on any release target,
// from the module cache only.
func goModules(ctx context.Context, root string) ([]dependency, error) {
	const format = "{{with .Module}}{{if not .Main}}{{.Path}}\t{{.Version}}\t{{.Dir}}{{end}}{{end}}"
	var lines []string
	for _, target := range releaseTargets {
		goos, goarch, _ := strings.Cut(target, "/")
		cmd := exec.CommandContext(ctx, "go", "list", "-deps", "-f", format, "./cmd/tarmind")
		cmd.Dir = root
		cmd.Env = append(os.Environ(), "GOOS="+goos, "GOARCH="+goarch, "CGO_ENABLED=0",
			"GOPROXY=off", "GOFLAGS=-mod=readonly", "GOWORK=off")
		var stderr strings.Builder
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if err != nil {
			return nil, fmt.Errorf("list the Go modules of %s: %w: %s", target, err, stderr.String())
		}
		lines = append(lines, strings.Split(string(out), "\n")...)
	}
	slices.Sort(lines)
	var modules []dependency
	for _, line := range slices.Compact(lines) {
		if line == "" {
			continue
		}
		fields := strings.SplitN(line, "\t", 3)
		if len(fields) != 3 {
			return nil, fmt.Errorf("unexpected module line %q", line)
		}
		files, err := licenseFiles(fields[2])
		if err != nil {
			return nil, fmt.Errorf("read module %s: %w", fields[0], err)
		}
		modules = append(modules, dependency{name: "Go module " + fields[0] + " " + fields[1], files: files})
	}
	return modules, nil
}

// npmPackages lists what the desktop package ships according to the lock file:
// every package that is not development-only, and Electron. Their declared
// licenses are checked, so node_modules need not be installed.
func npmPackages(root string) ([]dependency, error) {
	data, err := os.ReadFile(filepath.Join(root, "desktop", "package-lock.json"))
	if err != nil {
		return nil, err
	}
	var lock struct {
		Packages map[string]struct {
			Version string `json:"version"`
			License string `json:"license"`
			Dev     bool   `json:"dev"`
		} `json:"packages"`
	}
	if err := json.Unmarshal(data, &lock); err != nil {
		return nil, fmt.Errorf("read package-lock.json: %w", err)
	}
	var packages []dependency
	for path, meta := range lock.Packages {
		if path == "" || meta.Dev && path != "node_modules/electron" {
			continue
		}
		name := path[strings.LastIndex(path, "node_modules/")+len("node_modules/"):]
		packages = append(packages, dependency{name: "npm package " + name + " " + meta.Version, expression: meta.License})
	}
	slices.SortFunc(packages, func(a, b dependency) int { return strings.Compare(a.name, b.name) })
	return packages, nil
}

// bundledFonts lists the license files that stand beside the desktop's fonts.
// A font directory without one is refused.
func bundledFonts(root string) ([]dependency, error) {
	dir := filepath.Join(root, "desktop", "src", "design", "fonts")
	if _, err := os.Stat(dir); errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	files, err := licenseFiles(dir)
	if err != nil {
		return nil, err
	}
	if files == nil {
		return []dependency{{name: "bundled fonts"}}, nil
	}
	var fonts []dependency
	for _, path := range files {
		fonts = append(fonts, dependency{name: "bundled font " + filepath.Base(path), files: []string{path}})
	}
	return fonts, nil
}
