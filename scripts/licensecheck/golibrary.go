package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const standardLibrary = "Go standard library and runtime"

// goStandardLibrary is the license of the Go that builds the CLI.
func goStandardLibrary(ctx context.Context, root string) (dependency, error) {
	cmd := exec.CommandContext(ctx, "go", "env", "GOROOT")
	cmd.Dir = root
	out, err := cmd.Output()
	if err != nil {
		return dependency{}, fmt.Errorf("find GOROOT: %w", err)
	}
	license := filepath.Join(strings.TrimSpace(string(out)), "LICENSE")
	return dependency{name: standardLibrary, files: []string{license}}, nil
}

// checkNotices requires THIRD_PARTY_NOTICES, which every archive and package
// carries, to repeat the license of the Go that builds the CLI.
func checkNotices(root string, library dependency) error {
	license, err := os.ReadFile(library.files[0])
	if err != nil {
		return err
	}
	notices, err := os.ReadFile(filepath.Join(root, "THIRD_PARTY_NOTICES"))
	if err != nil {
		return err
	}
	entry := standardLibrary + "\n" + strings.Repeat("-", 78) + "\n\n" + string(license)
	if !strings.Contains(normalize(string(notices)), normalize(entry)) {
		return errors.New("THIRD_PARTY_NOTICES does not repeat its license; run `npm run notices` in desktop/")
	}
	return nil
}
