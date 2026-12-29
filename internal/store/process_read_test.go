//go:build !windows

package store

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/proctree"
)

const (
	lineRunner   = `{"type":"runner","version":1,"boot_id":"b","pid_namespace":7,"pid":50,"start_time":5}` + "\n"
	lineStarting = `{"type":"starting","entry":1,"kind":"shell","node_id":"a"}` + "\n"
	lineStarted  = `{"type":"started","entry":1,"pid":4001,"start_time":9}` + "\n"
	lineEnded    = `{"type":"ended","entry":1}` + "\n"
	lineClosed   = `{"type":"closed"}` + "\n"
)

// recordStore is a store in which runA has the given record.
func recordStore(t *testing.T, content string) (s Store, path string) {
	t.Helper()
	s = Store{Dir: t.TempDir()}
	path = filepath.Join(s.Dir, runA, processesFile)
	if err := os.Mkdir(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return s, path
}

func TestReadProcessesKeepsWhatCanBeTrusted(t *testing.T) {
	start := uint64(5)
	runner := &ProcessRunner{Version: 1, PID: 50, Host: &proctree.Host{BootID: "b", PIDNamespace: 7}, StartTime: &start}
	starting := ProcessEntry{Number: 1, Kind: ProcessShell, NodeID: "a"}
	identified := starting
	identified.Identity = &proctree.Identity{PID: 4001, Start: 9}
	ended := identified
	ended.Ended = true
	resolved := identified
	resolved.Resolved = ProcessForced
	second := ProcessEntry{Number: 2, Kind: ProcessGit, NodeID: "b"}
	const lineSecond = `{"type":"starting","entry":2,"kind":"git","node_id":"b"}` + "\n"
	cases := map[string]struct {
		content string
		want    []ProcessSegment
	}{
		"torn last line":               {lineRunner + lineStarting + lineStarted[:20], []ProcessSegment{{Runner: runner, Entries: []ProcessEntry{starting}}}},
		"last line without newline":    {lineRunner + lineStarting + strings.TrimSuffix(lineStarted, "\n"), []ProcessSegment{{Runner: runner, Entries: []ProcessEntry{starting}}}},
		"malformed line":               {lineRunner + lineStarting + "garbage\n" + lineStarted, []ProcessSegment{{Runner: runner, Entries: []ProcessEntry{identified}}}},
		"unknown line type":            {lineRunner + `{"type":"paused"}` + "\n", []ProcessSegment{{Runner: runner}}},
		"unknown kind":                 {lineRunner + `{"type":"starting","entry":1,"kind":"x"}` + "\n", []ProcessSegment{{Runner: runner}}},
		"incomplete line":              {lineRunner + `{"type":"incomplete","reason":"size_cap"}` + "\n", []ProcessSegment{{Runner: runner}}},
		"unknown version":              {`{"type":"runner","version":2,"pid":50}` + "\n" + lineStarting, []ProcessSegment{{Runner: &ProcessRunner{Version: 2, PID: 50}, Entries: []ProcessEntry{starting}}}},
		"missing runner line":          {lineStarting + lineStarted, []ProcessSegment{{Entries: []ProcessEntry{identified}}}},
		"empty file":                   {"", []ProcessSegment{{}}},
		"closed":                       {lineRunner + lineStarting + lineStarted + lineClosed, []ProcessSegment{{Runner: runner, Entries: []ProcessEntry{identified}, Complete: true, Closed: true}}},
		"resolved in a later segment":  {lineRunner + lineStarting + lineStarted + lineRunner + `{"type":"resolved","entry":1,"outcome":"forced"}` + "\n", []ProcessSegment{{Runner: runner, Entries: []ProcessEntry{resolved}, Complete: true}, {Runner: runner, Complete: true}}},
		"ended from another segment":   {lineRunner + lineStarting + lineRunner + lineEnded, []ProcessSegment{{Runner: runner, Entries: []ProcessEntry{starting}, Complete: true}, {Runner: runner}}},
		"malformed runner line":        {lineRunner + `{"type":"runner","version":"x"}` + "\n" + lineStarting, []ProcessSegment{{Runner: runner, Complete: true}, {Entries: []ProcessEntry{starting}}}},
		"lost runner line":             {lineRunner + lineStarting + lineClosed + `{"type":"run` + "\n" + lineSecond, []ProcessSegment{{Runner: runner, Entries: []ProcessEntry{starting}, Closed: true}, {Entries: []ProcessEntry{second}}}},
		"entry after a lost line":      {lineRunner + lineStarting + "{\n" + lineSecond, []ProcessSegment{{Runner: runner, Entries: []ProcessEntry{starting}}, {Entries: []ProcessEntry{second}}}},
		"entry after closed":           {lineRunner + lineClosed + lineSecond, []ProcessSegment{{Runner: runner, Complete: true, Closed: true}, {Entries: []ProcessEntry{second}}}},
		"second identity":              {lineRunner + lineStarting + lineStarted + strings.Replace(lineStarted, "4001", "4002", 1), []ProcessSegment{{Runner: runner, Entries: []ProcessEntry{identified}}}},
		"started after ended":          {lineRunner + lineStarting + lineStarted + lineEnded + lineStarted, []ProcessSegment{{Runner: runner, Entries: []ProcessEntry{ended}}}},
		"started without a start time": {lineRunner + lineStarting + `{"type":"started","entry":1,"pid":4001}` + "\n" + lineEnded, []ProcessSegment{{Runner: runner, Entries: []ProcessEntry{{Number: 1, Kind: ProcessShell, NodeID: "a", Ended: true}}}}},
		"empty lines":                  {lineRunner + "\n\n" + lineStarting, []ProcessSegment{{Runner: runner}, {Entries: []ProcessEntry{starting}}}},
		"repeated entry number":        {lineRunner + lineStarting + lineStarting, []ProcessSegment{{Runner: runner, Entries: []ProcessEntry{starting}}}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			s, _ := recordStore(t, tc.content)
			got, err := s.ReadProcesses(runA)
			if err != nil || !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("err %v\n got %+v\nwant %+v", err, got, tc.want)
			}
		})
	}
}

// A pid beyond 32 bits is refused too: kill would cut 4294967297 to 1.
func TestReadProcessesRefusesPidsThatAddressOtherProcesses(t *testing.T) {
	for pid, accepted := range map[string]bool{"2": true, "2147483647": true, "1": false, "0": false, "-1": false, "-4001": false, "4294967297": false, "99999999999999999999": false} {
		s, _ := recordStore(t, lineRunner+lineStarting+strings.Replace(lineStarted, "4001", pid, 1))
		got, err := s.ReadProcesses(runA)
		if err != nil {
			t.Fatal(err)
		}
		if (got[0].Entries[0].Identity != nil) != accepted || got[0].Complete != accepted {
			t.Errorf("started pid %s: %+v", pid, got[0])
		}
	}
	for pid, accepted := range map[string]bool{"1": true, "50": true, "0": false, "-1": false, "4294967297": false} {
		s, _ := recordStore(t, strings.Replace(lineRunner, "50", pid, 1)+lineStarting)
		got, err := s.ReadProcesses(runA)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 1 || (got[0].Runner != nil) != accepted || got[0].Complete != accepted || len(got[0].Entries) != 1 {
			t.Errorf("runner pid %s: %+v", pid, got)
		}
	}
}

func TestReadProcessesRefusesAnythingButAPlainBoundedFile(t *testing.T) {
	replace := func(t *testing.T, path string, with func() error) {
		if err := errors.Join(os.Remove(path), with()); err != nil {
			t.Fatal(err)
		}
	}
	cases := map[string]func(t *testing.T, path string){
		"symlink": func(t *testing.T, path string) {
			target := filepath.Join(t.TempDir(), "record")
			if err := os.WriteFile(target, []byte(lineRunner), 0o600); err != nil {
				t.Fatal(err)
			}
			replace(t, path, func() error { return os.Symlink(target, path) })
		},
		"fifo":      func(t *testing.T, path string) { replace(t, path, func() error { return syscall.Mkfifo(path, 0o600) }) },
		"directory": func(t *testing.T, path string) { replace(t, path, func() error { return os.Mkdir(path, 0o700) }) },
		"too large": func(t *testing.T, path string) {
			if err := os.Truncate(path, maxProcessRecordBytes+1); err != nil {
				t.Fatal(err)
			}
		},
		"symlinked run directory": func(t *testing.T, path string) {
			moved := filepath.Join(t.TempDir(), "run")
			if err := errors.Join(os.Rename(filepath.Dir(path), moved), os.Symlink(moved, filepath.Dir(path))); err != nil {
				t.Fatal(err)
			}
		},
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			s, path := recordStore(t, lineRunner)
			change(t, path)
			got, err := s.ReadProcesses(runA)
			if !errors.Is(err, ErrProcessRecordUnsafe) || got != nil {
				t.Fatalf("%+v %v", got, err)
			}
			if strings.Contains(err.Error(), s.Dir) {
				t.Fatalf("the error holds a path: %v", err)
			}
		})
	}
}

func TestReadProcessesOfARunWithoutARecord(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	if _, err := s.ReadProcesses(runA); !errors.Is(err, os.ErrNotExist) || strings.Contains(err.Error(), s.Dir) {
		t.Fatalf("%v", err)
	}
	if _, err := s.ReadProcesses("../" + runA); err == nil || errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a path was accepted as a run ID: %v", err)
	}
}

func TestEmptyLinesAreDroppedWithoutDecoding(t *testing.T) {
	p := processParser{entries: map[uint64]entryPlace{}}
	p.current()
	if allocations := testing.AllocsPerRun(100, func() { p.add(nil, true) }); allocations != 0 {
		t.Fatalf("%v allocations for an empty line", allocations)
	}
}

func TestReadProcessesAcceptsAFileOfExactlyTheLimit(t *testing.T) {
	s, path := recordStore(t, lineRunner)
	if err := os.Truncate(path, maxProcessRecordBytes); err != nil {
		t.Fatal(err)
	}
	if got, err := s.ReadProcesses(runA); err != nil || len(got) != 1 || got[0].Runner == nil {
		t.Fatalf("%+v %v", got, err)
	}
}

// The swap happens between the check of the path and the open.
func TestReadProcessesRefusesAFileSwappedAfterTheCheck(t *testing.T) {
	cases := map[string]func(path, moved string) error{
		"another file":               func(path, _ string) error { return os.WriteFile(path, []byte(lineRunner), 0o600) },
		"symlink to the same file":   func(path, moved string) error { return os.Symlink(moved, path) },
		"fifo that nobody writes to": func(path, _ string) error { return syscall.Mkfifo(path, 0o600) },
	}
	for name, swap := range cases {
		t.Run(name, func(t *testing.T) {
			s, path := recordStore(t, lineRunner)
			moved := path + ".moved"
			s.afterLstat = func() {
				if err := errors.Join(os.Rename(path, moved), swap(path, moved)); err != nil {
					t.Error(err)
				}
			}
			result := make(chan error, 1)
			go func() {
				_, err := s.ReadProcesses(runA)
				result <- err
			}()
			select {
			case err := <-result:
				if err == nil || strings.Contains(err.Error(), s.Dir) {
					t.Fatalf("err %v", err)
				}
			case <-time.After(30 * time.Second): // hang guard
				t.Fatal("the reader waits for a writer of the FIFO")
			}
		})
	}
}
