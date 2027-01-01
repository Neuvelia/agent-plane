//go:build unix

package secretscan

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/domain/secrets"
)

// writeDated writes a file modified the given hours after a fixed time.
func writeDated(t *testing.T, root, rel, content string, hours int) {
	t.Helper()
	write(t, root, rel, content)
	at := time.Date(2026, 1, 1, hours, 0, 0, 0, time.UTC)
	mustDo(t, os.Chtimes(filepath.Join(root, rel), at, at))
}

func scanNewest(t *testing.T, root string, paths []string, limits secrets.ScanLimits) secrets.ScanReport {
	t.Helper()
	report, err := Scanner{NewestFirst: true}.ScanFiles(context.Background(), root, paths, []secrets.ScanTarget{target(t, "gh_token", leak)}, limits)
	mustDo(t, err)
	return report
}

// roadmap: F3.8-AC11
func TestScanNewestFirstSpendsTheLimitsOnTheNewestFiles(t *testing.T) {
	limits := secrets.DefaultScanLimits()
	for name, bound := range map[string]func(*secrets.ScanLimits){
		"files": func(l *secrets.ScanLimits) { l.Files = 1 },
		"bytes": func(l *secrets.ScanLimits) { l.TotalBytes = int64(len(leak)) },
	} {
		t.Run(name, func(t *testing.T) {
			root, limits := t.TempDir(), limits
			bound(&limits)
			writeDated(t, root, "a", "older file, same size....", 1)
			writeDated(t, root, "z", leak, 2)
			paths := []string{"a", "z", "gone"}
			if report := scan(t, root, paths, limits); len(report.Findings) != 0 {
				t.Fatalf("in path order: %+v", report)
			}
			report := scanNewest(t, root, paths, limits)
			if len(report.Findings) != 1 || report.Findings[0].Path != "z" || len(report.Gaps) != 1 {
				t.Fatalf("%+v", report)
			}
		})
	}
}

// roadmap: F3.8-AC11
func TestScanNewestFirstBreaksTiesByPath(t *testing.T) {
	root, limits := t.TempDir(), secrets.DefaultScanLimits()
	limits.Files = 1
	for _, name := range []string{"c", "a", "b"} {
		writeDated(t, root, name, leak, 1)
	}
	report := scanNewest(t, root, []string{"c", "a", "b"}, limits)
	if len(report.Findings) != 1 || report.Findings[0].Path != "a" || gapCount(report, secrets.GapFileLimitReached) != 2 {
		t.Fatalf("%+v", report)
	}
}

func TestNewestFirstStopsWhenCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := newestFirst(ctx, t.TempDir(), []string{"a"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
}
