package main

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

//go:embed README.txt
var readmeTemplate string

// sumsName is moved into the output last: a directory without it is not a
// complete release.
const sumsName = "SHA256SUMS"

// licenseFiles are copied from the repository root into every archive.
var licenseFiles = []string{"LICENSE", "NOTICE", "THIRD_PARTY_NOTICES"}

// release is one version of the CLI built from one commit.
type release struct {
	version string
	source  source
	targets []target
	build   func(context.Context, buildRequest) error
}

// write builds every target into a temporary directory beside out and moves the
// files into out only when all of them succeeded.
func (r release) write(ctx context.Context, out string, log io.Writer) (err error) {
	// The compiler runs in the repository root, so its output path is made absolute.
	out, err = filepath.Abs(out)
	if err != nil {
		return fmt.Errorf("resolve the output directory: %w", err)
	}
	if err := requireEmpty(out); err != nil {
		return err
	}
	parent := filepath.Dir(filepath.Clean(out))
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return fmt.Errorf("create the parent of the output directory: %w", err)
	}
	staging, err := os.MkdirTemp(parent, ".releasearchive-")
	if err != nil {
		return fmt.Errorf("create a temporary directory: %w", err)
	}
	defer func() { err = errors.Join(err, os.RemoveAll(staging)) }()
	names, err := r.stage(ctx, staging, log)
	if err != nil {
		return err
	}
	return move(staging, out, names)
}

// requireEmpty accepts an output path that is absent or an empty directory.
// Nothing that is already there is ever removed or replaced.
func requireEmpty(out string) error {
	entries, err := os.ReadDir(out)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil
	case err != nil:
		return fmt.Errorf("read the output directory: %w", err)
	case len(entries) > 0:
		return fmt.Errorf("the output directory %s is not empty; choose an empty or new one", out)
	}
	return nil
}

// stage writes every archive and then SHA256SUMS into dir and returns their
// names in the order they were written.
func (r release) stage(ctx context.Context, dir string, log io.Writer) ([]string, error) {
	var names []string
	var sums strings.Builder
	for _, t := range r.targets {
		name := fmt.Sprintf("tarmind_%s_%s_%s", r.version, t.os, t.arch)
		sum, err := r.archive(ctx, dir, name, t)
		if err != nil {
			return nil, fmt.Errorf("target %s: %w", t, err)
		}
		fmt.Fprintf(&sums, "%s  %s.tar.gz\n", sum, name)
		if _, err := fmt.Fprintf(log, "%s  %s.tar.gz\n", sum, name); err != nil {
			return nil, fmt.Errorf("report %s: %w", name, err)
		}
		names = append(names, name+".tar.gz")
	}
	if err := os.WriteFile(filepath.Join(dir, sumsName), []byte(sums.String()), 0o644); err != nil {
		return nil, fmt.Errorf("write %s: %w", sumsName, err)
	}
	return append(names, sumsName), nil
}

// archive builds the binary of one target and packs it with the other files.
func (r release) archive(ctx context.Context, dir, name string, t target) (string, error) {
	binary := filepath.Join(dir, name+".bin")
	if err := r.build(ctx, buildRequest{version: r.version, source: r.source, target: t, path: binary}); err != nil {
		return "", err
	}
	entries, err := r.entries(binary, t)
	if err != nil {
		return "", err
	}
	return writeArchive(filepath.Join(dir, name+".tar.gz"), name, r.source.time, entries)
}

func (r release) entries(binary string, t target) ([]entry, error) {
	var entries []entry
	for _, name := range licenseFiles {
		data, err := os.ReadFile(filepath.Join(r.source.root, name))
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", name, err)
		}
		entries = append(entries, entry{name: name, mode: 0o644, data: data})
	}
	program, err := os.ReadFile(binary)
	if err != nil {
		return nil, fmt.Errorf("read the binary: %w", err)
	}
	readme := strings.NewReplacer("{{version}}", r.version, "{{target}}", t.String(), "{{commit}}", r.source.commit).Replace(readmeTemplate)
	return append(entries,
		entry{name: "README.txt", mode: 0o644, data: []byte(readme)},
		entry{name: "tarmind", mode: 0o755, data: program}), nil
}

// move puts the named files of from into out, in order. A failure takes back the
// files this call had already put there.
func move(from, out string, names []string) error {
	if err := os.MkdirAll(out, 0o755); err != nil {
		return fmt.Errorf("create the output directory: %w", err)
	}
	for i, name := range names {
		if err := os.Rename(filepath.Join(from, name), filepath.Join(out, name)); err != nil {
			errs := []error{fmt.Errorf("move %s into the output directory: %w", name, err)}
			for _, moved := range names[:i] {
				errs = append(errs, os.Remove(filepath.Join(out, moved)))
			}
			return errors.Join(errs...)
		}
	}
	return nil
}
