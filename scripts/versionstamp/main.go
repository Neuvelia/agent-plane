// Command versionstamp prints the -ldflags value that stamps a build with its
// version, commit and build date (REL1 requirement 2):
//
//	go build -trimpath -ldflags "$(go run ./scripts/versionstamp 1.2.3)" ./cmd/tarmind
//
// Run it from the repository root. The same commit always gives the same flags:
// the date is the commit's own time, or SOURCE_DATE_EPOCH when that is set.
package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const variablePrefix = "github.com/Neuvelia/tarmind/internal/version."

// versionPattern admits only characters that need no quoting inside -ldflags.
// Whether the version is a valid release version is the release job's check.
var versionPattern = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z.+-]*$`)

// maxEpoch is the last second that a four-digit year can express.
var maxEpoch = time.Date(9999, 12, 31, 23, 59, 59, 0, time.UTC).Unix()

// stamp holds the values for the variables of internal/version; an empty one is
// left out of the flags.
type stamp struct {
	version string
	commit  string
	date    string
}

func main() {
	epoch := os.Getenv("SOURCE_DATE_EPOCH") //nolint:forbidigo // this main is the helper's composition root (R4, R7)
	if err := run(os.Stdout, ".", os.Args[1:], epoch); err != nil {
		fmt.Fprintln(os.Stderr, "versionstamp:", err)
		os.Exit(1)
	}
}

func run(out io.Writer, dir string, args []string, sourceDateEpoch string) error {
	if len(args) != 1 {
		return errors.New("usage: go run ./scripts/versionstamp VERSION")
	}
	if !versionPattern.MatchString(args[0]) {
		return fmt.Errorf("version %q may hold only letters, digits, '.', '+' and '-', and starts with a letter or digit", args[0])
	}
	commit, epoch, err := sourceState(dir)
	if err != nil {
		return err
	}
	if sourceDateEpoch != "" {
		epoch = sourceDateEpoch
	}
	date, err := formatDate(epoch)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(out, stamp{version: args[0], commit: commit, date: date}.ldflags())
	return err
}

func (s stamp) ldflags() string {
	flags := []string{"-X " + variablePrefix + "current=" + s.version}
	if s.commit != "" {
		flags = append(flags, "-X "+variablePrefix+"commit="+s.commit)
	}
	if s.date != "" {
		flags = append(flags, "-X "+variablePrefix+"date="+s.date)
	}
	return strings.Join(flags, " ")
}

// sourceState returns the commit checked out in dir, marked "-dirty" when the
// work tree differs from it, and the commit's time as Unix seconds. Both are
// empty when dir is not the root of a checkout, such as an unpacked source
// archive: a repository around it says nothing about these sources.
func sourceState(dir string) (commit, epoch string, err error) {
	if _, err := os.Lstat(filepath.Join(dir, ".git")); errors.Is(err, os.ErrNotExist) {
		return "", "", nil
	} else if err != nil {
		return "", "", err
	}
	head, err := gitOutput(dir, "rev-list", "--max-count=1", "--timestamp", "HEAD")
	if err != nil {
		return "", "", err
	}
	epoch, commit, found := strings.Cut(strings.TrimSpace(head), " ")
	if !found {
		return "", "", fmt.Errorf("unexpected git rev-list output %q", head)
	}
	changes, err := gitOutput(dir, "status", "--porcelain", "--untracked-files=normal", "--ignore-submodules=none")
	if err != nil {
		return "", "", err
	}
	if changes != "" {
		commit += "-dirty"
	}
	return commit, epoch, nil
}

// formatDate turns Unix seconds into RFC 3339 in UTC; an empty value stays empty.
func formatDate(epoch string) (string, error) {
	if epoch == "" {
		return "", nil
	}
	seconds, err := strconv.ParseInt(epoch, 10, 64)
	if err != nil || seconds < 0 || seconds > maxEpoch {
		return "", fmt.Errorf("the build date %q (SOURCE_DATE_EPOCH or the commit's time) is not a number of seconds since 1970 before the year 10000", epoch)
	}
	return time.Unix(seconds, 0).UTC().Format(time.RFC3339), nil
}

func gitOutput(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", append([]string{"-c", "core.fsmonitor=false", "-C", dir}, args...)...)
	cmd.Env = append(checkoutEnv(os.Environ()), "GIT_OPTIONAL_LOCKS=0")
	output, err := cmd.Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return "", fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(string(exit.Stderr)))
		}
		return "", fmt.Errorf("git %s: %w", args[0], err)
	}
	return string(output), nil
}

// checkoutEnv drops the variables, set inside a Git hook for example, that would
// make git describe another repository or index than the one in dir.
func checkoutEnv(env []string) []string {
	return slices.DeleteFunc(env, func(entry string) bool {
		name, _, _ := strings.Cut(entry, "=")
		return name == "GIT_DIR" || name == "GIT_WORK_TREE" || name == "GIT_INDEX_FILE"
	})
}
