// Command licensecheck fails when a dependency that is shipped with Tarmind has
// a license that is not on the list of those that can be redistributed with it
// (REL1 requirement 1). It covers the Go modules built into the CLI, the
// production npm packages of the desktop app, Electron and the bundled fonts.
//
// It reads only the module cache, the npm lock file and the repository, so it
// needs no network. A license it cannot recognize fails.
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
)

func main() {
	root := flag.String("root", ".", "repository root")
	flag.Parse()
	if err := run(context.Background(), *root, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "licensecheck:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, root string, stdout io.Writer) error {
	modules, err := goModules(ctx, root)
	if err != nil {
		return err
	}
	packages, err := npmPackages(root)
	if err != nil {
		return err
	}
	fonts, err := bundledFonts(root)
	if err != nil {
		return err
	}
	var refused []string
	for _, d := range append(append(modules, packages...), fonts...) {
		if err := d.check(); err != nil {
			refused = append(refused, d.name+": "+err.Error())
		}
	}
	if len(refused) > 0 {
		return fmt.Errorf("licenses that may not be redistributed:\n  %s", strings.Join(refused, "\n  "))
	}
	_, err = fmt.Fprintf(stdout, "licensecheck: %d Go modules, %d npm packages, %d font licenses: OK\n", len(modules), len(packages), len(fonts))
	return err
}
