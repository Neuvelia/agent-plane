package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// maxTagLength keeps the archive names well inside file name and tar header
// limits.
const maxTagLength = 64

// tagPattern is semantic versioning 2.0.0 behind a "v", without build metadata:
// a release has one set of bytes per version.
var tagPattern = regexp.MustCompile(`^v((0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)` +
	`(-(0|[1-9]\d*|\d*[a-zA-Z-][0-9a-zA-Z-]*)(\.(0|[1-9]\d*|\d*[a-zA-Z-][0-9a-zA-Z-]*))*)?)$`)

// parseTag returns the version a release tag names, without the "v".
func parseTag(tag string) (string, error) {
	match := tagPattern.FindStringSubmatch(tag)
	if match == nil || len(tag) > maxTagLength {
		return "", fmt.Errorf("%q is not a release tag: use vMAJOR.MINOR.PATCH or vMAJOR.MINOR.PATCH-PRERELEASE, such as v0.1.0-alpha.1, of at most %d characters", tag, maxTagLength)
	}
	return match[1], nil
}

// source is the commit a release is built from.
type source struct {
	root   string
	commit string
	// time is the commit's; stamp replaces it with the stamped build date.
	time time.Time
	// ldflags are the linker flags that stamp the binaries.
	ldflags string
}

// buildDate finds the date among the flags of scripts/versionstamp.
var buildDate = regexp.MustCompile(`/internal/version\.date=(\S+)`)

// stamp takes the linker flags from scripts/versionstamp, the one place that
// decides what a build is stamped with, including SOURCE_DATE_EPOCH. The stamped
// date is also the time of the files in the archives.
func stamp(ctx context.Context, src source, version string) (source, error) {
	cmd := exec.CommandContext(ctx, "go", "run", "./scripts/versionstamp", version)
	cmd.Dir = src.root
	cmd.Env = append(os.Environ(), "GIT_NO_REPLACE_OBJECTS=1")
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return source{}, fmt.Errorf("stamp the build: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	src.ldflags = strings.TrimSpace(string(out))
	date := buildDate.FindStringSubmatch(src.ldflags)
	if date == nil {
		return source{}, fmt.Errorf("no build date among the flags %q", src.ldflags)
	}
	src.time, err = time.Parse(time.RFC3339, date[1])
	if err != nil {
		return source{}, fmt.Errorf("read the build date: %w", err)
	}
	return src, nil
}

// readSource reads the commit of a clean checkout. A changed or untracked file
// is refused, because the stamped commit would not describe what was built.
func readSource(ctx context.Context, root string) (source, error) {
	status, err := git(ctx, root, "status", "--porcelain", "--untracked-files=normal")
	if err != nil {
		return source{}, err
	}
	if status != "" {
		return source{}, errors.New("the checkout has uncommitted or untracked files; build a release from a clean checkout:\n" + status)
	}
	head, err := git(ctx, root, "show", "--no-patch", "--no-show-signature", "--format=%H %ct", "HEAD")
	if err != nil {
		return source{}, err
	}
	commit, seconds, found := strings.Cut(head, " ")
	unix, err := strconv.ParseInt(seconds, 10, 64)
	if !found || err != nil {
		return source{}, fmt.Errorf("unexpected commit description %q", head)
	}
	return source{root: root, commit: commit, time: time.Unix(unix, 0).UTC()}, nil
}

// gitCommand runs Git in root on the objects as they are: a replacement ref
// must not change what a commit holds.
func gitCommand(ctx context.Context, root string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", root}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_NO_REPLACE_OBJECTS=1")
	return cmd
}

func git(ctx context.Context, root string, args ...string) (string, error) {
	cmd := gitCommand(ctx, root, args...)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return strings.TrimSpace(string(out)), nil
}
