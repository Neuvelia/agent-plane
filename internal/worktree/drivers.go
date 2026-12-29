package worktree

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/Neuvelia/tarmind/internal/gitstate"
)

// driverKind is one kind of command that repository configuration can make Git
// run on file contents.
type driverKind struct {
	keys    string         // for `git config --get-regexp`
	name    *regexp.Regexp // captures the driver name of a key
	refusal string         // takes the quoted driver names
}

var (
	// A driver may have an empty name (`[filter ""]`).
	filterDrivers = driverKind{
		keys:    `^filter\..*\.(smudge|clean|process)$`,
		name:    regexp.MustCompile(`^filter\.(.*)\.(smudge|clean|process)$`),
		refusal: "the repository configures Git filter driver(s) %s (for example Git LFS); creating a checkout or staging or merging files would run them, so workspace isolation refuses this repository. Only the repository's own configuration counts. Remove the filter configuration or use isolation: none",
	}
	mergeDrivers = driverKind{
		keys:    `^merge\..*\.driver$`,
		name:    regexp.MustCompile(`^merge\.(.*)\.driver$`),
		refusal: "the repository configures Git merge driver(s) %s; integrating a unit would run them, so workspace isolation refuses this repository, also when no file uses them. Only the repository's own configuration counts. Remove the merge driver configuration or use isolation: none",
	}
)

// rejectDrivers refuses both kinds, for a command that merges.
func rejectDrivers(ctx context.Context, dir string) error {
	if err := rejectFilterDrivers(ctx, dir); err != nil {
		return err
	}
	return rejectMergeDrivers(ctx, dir)
}

// rejectFilterDrivers refuses a configuration that defines a filter driver.
// Checkout and staging run filters even with a cleaned environment and disabled
// hooks, and an unknown driver cannot be overridden safely.
func rejectFilterDrivers(ctx context.Context, dir string) error {
	return rejectConfigured(ctx, dir, filterDrivers)
}

// rejectMergeDrivers refuses a configuration that defines a merge driver, which
// `merge-tree` runs and Git offers no option to ignore.
func rejectMergeDrivers(ctx context.Context, dir string) error {
	return rejectConfigured(ctx, dir, mergeDrivers)
}

// rejectConfigured reads the configuration Git would use in dir, including
// included files. Only driver names are reported, never their commands.
func rejectConfigured(ctx context.Context, dir string, kind driverKind, global ...string) error {
	// -z and --name-only: a driver name may contain spaces.
	args := append(append([]string{}, global...), "config", "--null", "--name-only", "--get-regexp", kind.keys)
	res, err := gitstate.Run(ctx, dir, gitstate.RunOptions{}, args...)
	if isGitExit(err, 1) {
		return nil // no matching key
	}
	if err != nil {
		return fail(CodeWorkspace, "cannot read the repository Git configuration", err)
	}
	found := map[string]bool{}
	for _, key := range strings.Split(string(res.Stdout), "\x00") {
		if m := kind.name.FindStringSubmatch(key); m != nil {
			found[strconv.Quote(m[1])] = true
		}
	}
	if len(found) == 0 {
		return nil
	}
	names := make([]string, 0, len(found))
	for n := range found {
		names = append(names, n)
	}
	sort.Strings(names)
	return fail(CodeFilterDriver, fmt.Sprintf(kind.refusal, strings.Join(names, ", ")), nil)
}
