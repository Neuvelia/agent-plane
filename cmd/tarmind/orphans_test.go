package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/app/orphans"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/store"
)

// scriptedProcesses is a machine on which the runner (pid 10) is gone and only
// pids 200 and 201 are alive, each leading its own group. Pid 66 exists but
// cannot be read.
type scriptedProcesses struct{}

func (scriptedProcesses) Host() (orphans.Host, error) {
	return orphans.Host{BootID: "boot-now", PIDNamespace: 3}, nil
}

func (scriptedProcesses) Process(pid int) (orphans.Process, error) {
	switch pid {
	case 200, 201:
		return orphans.Process{Identity: orphans.Identity{PID: pid, Start: 2}, Group: pid, Live: true}, nil
	case 66:
		return orphans.Process{}, errors.New("unreadable")
	}
	return orphans.Process{}, orphans.ErrNoProcess
}

func (p scriptedProcesses) Groups(_ context.Context, pgids []int) (map[int]orphans.Group, error) {
	groups := map[int]orphans.Group{}
	for _, pgid := range pgids {
		groups[pgid] = orphans.Group{}
		if pgid == 200 || pgid == 201 {
			leader, err := p.Process(pgid)
			groups[pgid] = orphans.Group{Members: []orphans.Process{leader}, Err: err}
		}
	}
	return groups, nil
}

func scriptedReporter(dir, goos string) processReporter {
	classifier := orphans.Classifier{Table: scriptedProcesses{}, Listing: orphans.ListingProvesDeath, Version: store.ProcessRecordVersion}
	return processReporter{store: store.Store{Dir: dir}, classifier: classifier, goos: goos}
}

const (
	orphanRun     = "00000000-0000-4000-8000-000000000001"
	cleanRun      = "00000000-0000-4000-8000-000000000002"
	unrecordedRun = "00000000-0000-4000-8000-000000000003"
	badRun        = "00000000-0000-4000-8000-000000000004"
)

func storeEvent(t *testing.T, w *store.Writer, run string, sequence uint64, typ events.Type, payload events.Payload) {
	t.Helper()
	err := w.Append(events.Event{
		SchemaVersion: events.SchemaVersion, Type: typ, Timestamp: time.Unix(int64(sequence), 0).UTC(),
		RunID: events.RunID(run), Sequence: sequence, GraphID: "g", GraphVersion: "v", Payload: payload,
	})
	if err != nil {
		t.Fatal(err)
	}
}

// storedRunWithout stores a run that is interrupted, or finished.
func storedRunWithout(t *testing.T, dir, run string, finished bool) {
	t.Helper()
	w := store.Store{Dir: dir}.NewWriter([]byte("schema_version: 0\n"))
	storeEvent(t, w, run, 1, events.RunStarted, events.RunStartedPayload{NodeCount: 1})
	if finished {
		storeEvent(t, w, run, 2, events.RunFinished, events.RunFinishedPayload{Status: "succeeded"})
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
}

func writeRecord(t *testing.T, dir, run string, lines ...string) {
	t.Helper()
	path := filepath.Join(dir, run, "processes.jsonl")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

// orphanLines is a record of a dead runner: entry 1 is alive, entry 2 is gone,
// entry 3 was never identified and entry 4 ended; the record is incomplete.
func orphanLines(boot string) []string {
	return []string{
		fmt.Sprintf(`{"type":"runner","version":1,"boot_id":%q,"pid_namespace":3,"pid":10,"start_time":1}`, boot),
		`{"type":"starting","entry":1,"kind":"shell","node_id":"build"}`,
		`{"type":"started","entry":1,"pid":200,"start_time":2}`,
		`{"type":"starting","entry":2,"kind":"agent","node_id":"review"}`,
		`{"type":"started","entry":2,"pid":300,"start_time":3}`,
		`{"type":"starting","entry":3,"kind":"gate","node_id":"review"}`,
		`{"type":"starting","entry":4,"kind":"shell","node_id":"done"}`,
		`{"type":"ended","entry":4}`,
		`{"type":"incomplete","reason":"size_cap"}`,
	}
}

func orphanStore(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	storedRunWithout(t, dir, orphanRun, false)
	writeRecord(t, dir, orphanRun, orphanLines("boot-now")...)
	storedRunWithout(t, dir, cleanRun, true)
	storedRunWithout(t, dir, unrecordedRun, false)
	storedRunWithout(t, dir, badRun, false)
	if err := os.Mkdir(filepath.Join(dir, badRun, "processes.jsonl"), 0o700); err != nil {
		t.Fatal(err)
	}
	// Status must be derived without writing the snapshot back.
	if err := os.Remove(filepath.Join(dir, cleanRun, "summary.json")); err != nil {
		t.Fatal(err)
	}
	return dir
}

// storeBytes maps every path of the store to its mode, time and content. Of run.lock it
// takes the size only: Windows refuses to read a file while it is locked.
func storeBytes(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		// Not entry.Info: Windows answers it from the parent directory's index,
		// whose times lag behind the file.
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		files[path] = fmt.Sprintf("%v %v", info.Mode(), info.ModTime())
		switch {
		case entry.IsDir():
		case entry.Name() == "run.lock":
			files[path] += fmt.Sprintf(" %d bytes", info.Size())
		default:
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			files[path] += string(data)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func runScripted(t *testing.T, reporter processReporter, request orphansRequest) (int, string, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code := runOrphans(context.Background(), reporter, request, &out, &errOut)
	return code, out.String(), errOut.String()
}

func TestRunsOrphansReportsEveryRunAndChangesNothing(t *testing.T) {
	dir := orphanStore(t)
	before := storeBytes(t, dir)
	code, out, errOut := runScripted(t, scriptedReporter(dir, "linux"), orphansRequest{})
	if code != exitOK || errOut != "" {
		t.Fatalf("code=%d err=%q", code, errOut)
	}
	for _, want := range []string{
		"processes of run " + orphanRun + ": recorded processes", "runner over, pid 10",
		`shell node "build" pid 200: confirmed`, `gate node "review": unidentified`,
		"the record is incomplete", "processes of run " + unrecordedRun + ": no process record",
		"processes of run " + badRun + ": the process record cannot be used",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	for _, unwanted := range []string{cleanRun, "boot-now", "pid 300", `"done"`, dir} {
		if strings.Contains(out, unwanted) {
			t.Errorf("output holds %q:\n%s", unwanted, out)
		}
	}
	if after := storeBytes(t, dir); !maps.Equal(before, after) {
		t.Fatalf("the report changed the store:\n%v\n%v", before, after)
	}
}

func TestRunsOrphansJSONShape(t *testing.T) {
	dir := orphanStore(t)
	code, out, _ := runScripted(t, scriptedReporter(dir, "linux"), orphansRequest{runID: orphanRun, jsonMode: true})
	var doc struct {
		Command string          `json:"command"`
		Reports json.RawMessage `json:"process_reports"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil || code != exitOK || doc.Command != "runs orphans" {
		t.Fatalf("code=%d %q %v", code, out, err)
	}
	want := `[{"run_id":"` + orphanRun + `","state":"recorded","complete":false,"segments":[{"runner":"over","runner_pid":10,"complete":false,"entries":[` +
		`{"number":1,"kind":"shell","node_id":"build","state":"confirmed","pid":200},` +
		`{"number":3,"kind":"gate","node_id":"review","state":"unidentified"}]}]}]`
	if string(doc.Reports) != want {
		t.Fatalf("process_reports\n%s\nwant\n%s", doc.Reports, want)
	}
}

// onThisPlatform picks what the real CLI prints: Windows answers with the Job
// Object sentence instead of reading records.
func onThisPlatform(records, windows string) string {
	if runtime.GOOS == windowsGOOS {
		return windows
	}
	return records
}

func TestRunsOrphansUsageAndUnknownRun(t *testing.T) {
	dir := t.TempDir()
	cases := map[string]struct {
		args []string
		code int
		want string
	}{
		"unknown run":             {[]string{orphanRun, "--store-dir", dir}, exitRun, "no such run"},
		"invalid run ID":          {[]string{"nope", "--store-dir", dir}, exitRun, "invalid run ID"},
		"terminate without a run": {[]string{"--terminate", "--store-dir", dir}, exitUsage, "requires a run ID"},
		"grace without terminate": {[]string{orphanRun, "--cancel-grace", "1s"}, exitUsage, "needs --terminate"},
		"zero grace":              {[]string{orphanRun, "--terminate", "--cancel-grace", "0s"}, exitUsage, "--cancel-grace"},
		"terminate unknown run":   {[]string{orphanRun, "--terminate", "--store-dir", dir}, exitRun, "no such run"},
		"terminate invalid ID":    {[]string{"nope", "--terminate", "--store-dir", dir}, exitRun, "invalid run ID"},
		"two run IDs":             {[]string{orphanRun, cleanRun}, exitUsage, "positional"},
		"empty store":             {[]string{"--store-dir", filepath.Join(dir, "none")}, exitOK, onThisPlatform("Nothing to report", jobObjectText)},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			code, out, errOut := cli(t, append([]string{"runs", "orphans"}, tc.args...)...)
			if code != tc.code || !strings.Contains(out+errOut, tc.want) {
				t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
			}
		})
	}
}

func TestRunsOrphansOnWindowsNamesTheJobObject(t *testing.T) {
	dir := orphanStore(t)
	code, out, _ := runScripted(t, scriptedReporter(dir, "windows"), orphansRequest{})
	if code != exitOK || out != jobObjectText+"\n" {
		t.Fatalf("code=%d out=%q", code, out)
	}
	reporter := scriptedReporter(dir, "windows")
	for run, want := range map[string]bool{unrecordedRun: true, cleanRun: false} {
		report, ok := reporter.report(context.Background(), run, func() string { return reporter.store.Status(run) })
		if ok != want || report.State != processesJobObject {
			t.Fatalf("%s: %+v ok=%v", run, report, ok)
		}
	}
}

func TestRunsShowAddsProcessesOnlyWhenThereIsSomethingToSay(t *testing.T) {
	dir := orphanStore(t)
	interrupted := processReportState(onThisPlatform(string(processesRecorded), string(processesJobObject)))
	for run, want := range map[string]processReportState{orphanRun: interrupted, cleanRun: ""} {
		code, out, errOut := cli(t, "runs", "show", run, "--store-dir", dir, "--json")
		var doc map[string]json.RawMessage
		if err := json.Unmarshal([]byte(out), &doc); err != nil || code != exitOK {
			t.Fatalf("code=%d %q %v", code, errOut, err)
		}
		raw, present := doc["processes"]
		var report cliProcessReport
		if present {
			if err := json.Unmarshal(raw, &report); err != nil {
				t.Fatal(err)
			}
		}
		if present != (want != "") || report.State != want || (present && report.RunID != run) {
			t.Fatalf("%s: processes %s", run, raw)
		}
		code, out, errOut = cli(t, "runs", "show", run, "--store-dir", dir)
		said := onThisPlatform("processes of run "+run, jobObjectText)
		if code != exitOK || strings.Contains(out, "processes of run") || strings.Contains(out, jobObjectText) || strings.Contains(errOut, said) != present {
			t.Fatalf("%s: code=%d out=%q err=%q", run, code, out, errOut)
		}
	}
}

func TestServeLineCountsAndIsSilentWithoutFindings(t *testing.T) {
	dir := orphanStore(t)
	before := storeBytes(t, dir)
	var stderr bytes.Buffer
	reportOrphansOnServeStart(context.Background(), scriptedReporter(dir, "linux"), &stderr)
	want := "process records: 1 confirmed orphan process(es), 1 unproven, 1 incomplete record(s) of this boot; run `tarmind runs orphans` with the same --store-dir\n"
	if stderr.String() != want {
		t.Fatalf("%q", stderr.String())
	}
	if !maps.Equal(before, storeBytes(t, dir)) {
		t.Fatal("the check changed the store")
	}

	silent := t.TempDir()
	storedRunWithout(t, silent, unrecordedRun, false) // no record at all
	storedRunWithout(t, silent, orphanRun, false)
	writeRecord(t, silent, orphanRun, orphanLines("boot-before")[:6]...) // another boot
	stderr.Reset()
	reportOrphansOnServeStart(context.Background(), scriptedReporter(silent, "linux"), &stderr)
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	reportOrphansOnServeStart(cancelled, scriptedReporter(dir, "linux"), &stderr)
	if stderr.String() != "" {
		t.Fatalf("%q", stderr.String())
	}
}

// The line is derived from processes.jsonl files alone.
func TestServeLineDoesNotReadEventLogs(t *testing.T) {
	dir := t.TempDir()
	storedRunWithout(t, dir, orphanRun, false)
	writeRecord(t, dir, orphanRun, orphanLines("boot-now")...)
	if err := os.WriteFile(filepath.Join(dir, orphanRun, "events.jsonl"), []byte("not an event\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	reportOrphansOnServeStart(context.Background(), scriptedReporter(dir, "linux"), &stderr)
	if !strings.Contains(stderr.String(), "1 confirmed orphan") {
		t.Fatalf("%q", stderr.String())
	}
}

// While a writer holds the run lock nothing else is said about the run.
func TestReportsSayOnlyRunningWhileTheLockIsHeld(t *testing.T) {
	dir := t.TempDir()
	w := store.Store{Dir: dir}.NewWriter([]byte("schema_version: 0\n"))
	t.Cleanup(func() { _ = w.Close() })
	storeEvent(t, w, orphanRun, 1, events.RunStarted, events.RunStartedPayload{NodeCount: 1})
	writeRecord(t, dir, orphanRun, orphanLines("boot-now")...)

	code, out, _ := runScripted(t, scriptedReporter(dir, "linux"), orphansRequest{})
	if want := "processes of run " + orphanRun + ": the run is running\n"; code != exitOK || out != want {
		t.Fatalf("code=%d out=%q", code, out)
	}
	var stderr bytes.Buffer
	reportOrphansOnServeStart(context.Background(), scriptedReporter(dir, "linux"), &stderr)
	if stderr.String() != "" {
		t.Fatalf("%q", stderr.String())
	}
}

// Two segments: the first is incomplete and its only live entry resolved, the
// last is complete. Neither fact may be read from the last segment alone.
func TestResolvedEntriesAreNotListedAndAnyIncompleteSegmentCounts(t *testing.T) {
	dir := t.TempDir()
	storedRunWithout(t, dir, orphanRun, false)
	lines := append(orphanLines("boot-now"), `{"type":"resolved","entry":1,"outcome":"forced"}`,
		`{"type":"runner","version":1,"boot_id":"boot-now","pid_namespace":3,"pid":11,"start_time":1}`)
	writeRecord(t, dir, orphanRun, lines...)

	reporter := scriptedReporter(dir, "linux")
	report, ok := reporter.report(context.Background(), orphanRun, func() string { return store.StatusInterrupted })
	if !ok || len(report.Segments) != 2 || *report.Complete || !report.Segments[1].Complete {
		t.Fatalf("%+v", report)
	}
	for _, e := range report.Segments[0].Entries {
		if e.Number == 1 {
			t.Fatalf("a resolved entry is listed: %+v", e)
		}
	}
}

// A lock that cannot be probed is not a free lock.
func TestLockThatCannotBeProbedIsNotReadAsFree(t *testing.T) {
	dir := t.TempDir()
	storedRunWithout(t, dir, orphanRun, false)
	writeRecord(t, dir, orphanRun, orphanLines("boot-now")...)
	lock := filepath.Join(dir, orphanRun, "run.lock")
	if err := os.Remove(lock); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(lock, 0o700); err != nil {
		t.Fatal(err)
	}
	code, out, _ := runScripted(t, scriptedReporter(dir, "linux"), orphansRequest{})
	if code != exitOK || !strings.Contains(out, "the process record cannot be used: probe the lock") || strings.Contains(out, "confirmed") {
		t.Fatalf("code=%d out=%q", code, out)
	}
	var stderr bytes.Buffer
	reportOrphansOnServeStart(context.Background(), scriptedReporter(dir, "linux"), &stderr)
	if stderr.String() != "" {
		t.Fatalf("%q", stderr.String())
	}
}

func TestNothingToReportForOneRunSpeaksOfThatRunOnly(t *testing.T) {
	dir := orphanStore(t)
	code, out, _ := runScripted(t, scriptedReporter(dir, "linux"), orphansRequest{runID: cleanRun})
	want := "Nothing to report for run " + cleanRun + ": it has no process record and does not read as running or interrupted.\n"
	if code != exitOK || out != want {
		t.Fatalf("code=%d out=%q", code, out)
	}
}

func TestRunsOrphansOnWindowsStillRefusesABadRunID(t *testing.T) {
	dir := orphanStore(t)
	for _, id := range []string{"nope", "00000000-0000-4000-8000-0000000000ff"} {
		code, out, errOut := runScripted(t, scriptedReporter(dir, "windows"), orphansRequest{runID: id})
		if code != exitRun || out != "" || errOut == "" {
			t.Fatalf("%s: code=%d out=%q err=%q", id, code, out, errOut)
		}
	}
	code, out, _ := runScripted(t, scriptedReporter(dir, "windows"), orphansRequest{runID: orphanRun})
	if code != exitOK || out != jobObjectText+"\n" {
		t.Fatalf("code=%d out=%q", code, out)
	}
}

func TestCancelledReportsEndAsInterrupted(t *testing.T) {
	dir := orphanStore(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, args := range [][]string{
		{"runs", "show", orphanRun}, {"runs", "show", orphanRun, "--json"},
		{"runs", "orphans", orphanRun}, {"runs", "orphans", "--json"},
	} {
		code, out, errOut := invoke(t, ctx, append(args, "--store-dir", dir)...)
		both := out + errOut
		if code != exitInterrupted || !strings.Contains(both, "context canceled") || strings.Contains(both, "unreadable") || strings.Contains(both, "cannot be used") {
			t.Fatalf("%v: code=%d out=%q err=%q", args, code, out, errOut)
		}
	}
}

func TestOnlyLinuxGroupListingsProveADeath(t *testing.T) {
	for goos, want := range map[string]orphans.Listing{
		"linux": orphans.ListingProvesDeath, "darwin": orphans.ListingMayMissMembers, "freebsd": orphans.ListingMayMissMembers,
	} {
		if got := hostListing(goos); got != want {
			t.Errorf("%s: %v, want %v", goos, got, want)
		}
	}
}
