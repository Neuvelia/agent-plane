//go:build linux

package proctree

import (
	"os"
	"path/filepath"
	"testing"
)

// Fake task stats for anyTaskLive: a stat line, or one of these markers.
const (
	unreadableStat = "<unreadable>" // reading fails with an error other than "not found"
	vanishedStat   = "<vanished>"   // the task is listed but its stat is gone
)

// roadmap: F3.4-AC1
func TestTaskLivenessOfAZombieLeader(t *testing.T) {
	tests := []struct {
		name  string
		tasks map[string]string // task id -> stat or marker; nil: no task directory
		want  bool
	}{
		{name: "another thread runs", tasks: map[string]string{"10": "10 (x) Z 1 10 10", "11": "11 (x) S 1 10 10"}, want: true},
		{name: "every thread is a zombie", tasks: map[string]string{"10": "10 (x) Z 1 10 10", "11": "11 (x) Z 1 10 10"}, want: false},
		{name: "a thread exited while listing", tasks: map[string]string{"10": "10 (x) Z 1 10 10", "11": vanishedStat}, want: false},
		{name: "a thread's stat is unreadable", tasks: map[string]string{"10": "10 (x) Z 1 10 10", "11": unreadableStat}, want: true},
		{name: "task directory unreadable", tasks: nil, want: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			writeTasks(t, dir, tt.tasks)
			if got := anyTaskLive(dir); got != tt.want {
				t.Fatalf("anyTaskLive = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestTaskLivenessOfAReapedProcess(t *testing.T) {
	if anyTaskLive(filepath.Join(t.TempDir(), "reaped")) {
		t.Fatal("a process whose /proc entry is gone must not be live")
	}
}

func writeTasks(t *testing.T, dir string, tasks map[string]string) {
	t.Helper()
	if tasks != nil {
		writeStats(t, filepath.Join(dir, "task"), tasks)
	}
}

// writeStats lays out <root>/<id>/stat as procfs does, for lines and markers.
func writeStats(t *testing.T, root string, stats map[string]string) {
	t.Helper()
	for id, stat := range stats {
		dir := filepath.Join(root, id)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		statPath := filepath.Join(dir, "stat")
		var err error
		switch stat {
		case vanishedStat:
		case unreadableStat:
			err = os.Mkdir(statPath, 0o700) // reading a directory fails with EISDIR
		default:
			err = os.WriteFile(statPath, []byte(stat), 0o600)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
}
