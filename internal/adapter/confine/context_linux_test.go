package confine

import (
	"context"
	"encoding/json"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// preparedLaunch is the request a start would send to its helper.
func preparedLaunch(t *testing.T, ctx context.Context, command *exec.Cmd, limits Limits) launch {
	t.Helper()
	start, err := ConfineContext(ctx, command, limits)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = start.Close() }()
	var request launch
	if err := json.Unmarshal(start.request, &request); err != nil {
		t.Fatal(err)
	}
	return request
}

// The probe for a localhost runs under the caller's context: a cancel and a
// time limit that is over end it at once.
//
// roadmap: F3.9f-AC11
func TestLocalhostProbeEndsWithItsContext(t *testing.T) {
	requireLocalhost(t)
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	expired, stop := context.WithDeadline(context.Background(), time.Unix(0, 0))
	defer stop()
	limits := Limits{Offline: true, Localhost: true}
	if !preparedLaunch(t, context.Background(), exec.Command("/bin/true"), limits).Localhost {
		t.Fatal("no localhost under a live context, so nothing is proven")
	}
	noChildLeft(t)
	for name, ctx := range map[string]context.Context{"cancelled": cancelled, "time limit over": expired} {
		if preparedLaunch(t, ctx, exec.Command("/bin/true"), limits).Localhost {
			t.Errorf("%s: the probe still ran", name)
		}
	}
	noChildLeft(t)
}

// A check's build cache lies in the private directory unless the command names
// one; a Shell step's environment is not touched.
func TestBuildCacheLiesInThePrivateDirectory(t *testing.T) {
	requireLandlock(t)
	root := resolvedPath(t, t.TempDir())
	cacheOf := func(buildCache bool, environment ...string) (cache []string, scratch string) {
		command := exec.Command("/bin/true")
		command.Dir, command.Env = root, environment
		writes := &WriteLimit{Root: root, Directories: []string{"."}, BuildCache: buildCache}
		for _, entry := range toStrings(preparedLaunch(t, context.Background(), command, Limits{Writes: writes}).Env) {
			if value, ok := cutVariable(entry, "GOCACHE"); ok {
				cache = append(cache, value)
			}
			if value, ok := cutVariable(entry, "TMPDIR"); ok {
				scratch = value
			}
		}
		return cache, scratch
	}
	if cache, scratch := cacheOf(true, "A=b"); !slices.Equal(cache, []string{filepath.Join(scratch, "gocache")}) {
		t.Errorf("GOCACHE %v, TMPDIR %s", cache, scratch)
	}
	for _, own := range []string{"/elsewhere", ""} {
		if cache, _ := cacheOf(true, "GOCACHE="+own); !slices.Equal(cache, []string{own}) {
			t.Errorf("the command's GOCACHE %q became %v", own, cache)
		}
	}
	if cache, _ := cacheOf(false, "A=b"); cache != nil {
		t.Errorf("a command that does not ask got GOCACHE %v", cache)
	}
}

func cutVariable(entry, name string) (string, bool) {
	return strings.CutPrefix(entry, name+"=")
}
