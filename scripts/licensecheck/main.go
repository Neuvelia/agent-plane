// Command licensecheck fails when a dependency that is shipped with Tarmind has
// a license that has not been approved for redistribution (REL1 requirement 1).
// It covers the Go standard library and the modules built into the CLI, by the
// hash of their license texts; the production npm packages of the desktop app
// and Electron, by the license the lock file declares; and the bundled fonts, by
// the license text of each family.
//
// It reads only the Go installation, the module cache, the npm lock file and the
// repository, so it needs no network.
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
)

func main() {
	root := flag.String("root", ".", "repository root")
	flag.Parse()
	if err := run(context.Background(), *root, approvedTexts, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "licensecheck:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, root string, approved map[string]string, stdout io.Writer) error {
	library, err := goStandardLibrary(ctx, root)
	if err != nil {
		return err
	}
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
	for _, d := range slices.Concat([]dependency{library}, modules, packages, fonts) {
		if err := d.check(approved); err != nil {
			refused = append(refused, d.name+": "+err.Error())
		}
	}
	if err := checkNotices(root, library); err != nil {
		refused = append(refused, library.name+": "+err.Error())
	}
	if len(refused) > 0 {
		return fmt.Errorf("licenses that may not be redistributed:\n  %s", strings.Join(refused, "\n  "))
	}
	_, err = fmt.Fprintf(stdout, "licensecheck: %d Go modules, %d npm packages, %d font licenses: OK\n", len(modules), len(packages), len(fonts))
	return err
}
