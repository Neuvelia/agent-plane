// Command release builds the CLI archives of a release (REL1, "Fifth step"):
//
//	go run ./scripts/release check-tag TAG       # version=..., prerelease=...
//	go run ./scripts/release build TAG DIRECTORY # archives and SHA256SUMS
//	go run ./scripts/release notes TAG [DIRECTORY] # include desktop after checking all release files
//
// Run it from the repository root. It publishes nothing and contacts no service
// except, through the go command, the module proxy for modules not yet downloaded.
package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
)

var errUsage = errors.New("usage: go run ./scripts/release check-tag TAG | build TAG DIRECTORY | notes TAG [DIRECTORY]")

func main() {
	if err := run(os.Stdout, os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "release:", err)
		os.Exit(1)
	}
}

// run checks the tag before it does anything else, whatever the command.
func run(out io.Writer, args []string) error {
	if len(args) < 2 {
		return errUsage
	}
	release, err := parseTag(args[1])
	if err != nil {
		return err
	}
	switch command := args[0]; {
	case command == "check-tag" && len(args) == 2:
		_, err = fmt.Fprintf(out, "version=%s\nprerelease=%t\n", release, release.prerelease())
		return err
	case command == "notes" && len(args) == 2:
		return writeNotes(out, release)
	case command == "notes" && len(args) == 3:
		return writeDesktopNotes(out, release, args[2])
	case command == "build" && len(args) == 3:
		if err := checkToolchain(".", runtime.Version()); err != nil {
			return err
		}
		return build(out, ".", release, args[2])
	}
	return errUsage
}

var goLine = regexp.MustCompile(`(?m)^go (\S+)$`)

// checkToolchain refuses a Go version other than the one of go.mod: another
// compiler or compress/gzip gives other bytes, so nobody could rebuild the
// published archives from the tag alone.
func checkToolchain(source, running string) error {
	module, err := os.ReadFile(filepath.Join(source, "go.mod"))
	if err != nil {
		return err
	}
	match := goLine.FindSubmatch(module)
	if match == nil {
		return errors.New("go.mod has no go line")
	}
	if want := "go" + string(match[1]); running != want {
		return fmt.Errorf("a release is built with %s, the version in go.mod, not %s: use make release-archives or set GOTOOLCHAIN=%s", want, running, want)
	}
	return nil
}
