package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/Neuvelia/tarmind/internal/proctree"
	"github.com/Neuvelia/tarmind/internal/store"
)

// The tests here replace stop: nothing is signalled, whatever a change to the
// command does.

// fakeStop records the groups it was asked to stop and answers for each.
type fakeStop struct {
	asked  []int
	answer func(pid int) (proctree.Outcome, error)
}

func (f *fakeStop) stop(_ context.Context, leader proctree.Identity, _ proctree.Policy) (proctree.Outcome, error) {
	f.asked = append(f.asked, leader.PID)
	if f.answer != nil {
		return f.answer(leader.PID)
	}
	return proctree.Outcome{Method: proctree.MethodForced}, nil
}

func scriptedTerminator(dir string, fake *fakeStop) orphanTerminator {
	return orphanTerminator{
		reporter: scriptedReporter(dir, "linux"), stop: fake.stop,
		protected: func() ([]int, error) { return []int{50}, nil },
	}
}

func terminate(t *testing.T, ctx context.Context, terminator orphanTerminator, jsonMode bool) (int, string, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	request := orphansRequest{runID: orphanRun, terminate: true, jsonMode: jsonMode}
	code := dispatchOrphans(ctx, terminator, request, &out, &errOut)
	return code, out.String(), errOut.String()
}

func runnerRecordLine(pid int) string {
	return fmt.Sprintf(`{"type":"runner","version":1,"boot_id":"boot-now","pid_namespace":3,"pid":%d,"start_time":2}`, pid)
}

func shellEntry(number, pid int) []string {
	return []string{
		fmt.Sprintf(`{"type":"starting","entry":%d,"kind":"shell","node_id":"n%d"}`, number, number),
		fmt.Sprintf(`{"type":"started","entry":%d,"pid":%d,"start_time":2}`, number, pid),
	}
}

// recordedStore is one interrupted run with the given record.
func recordedStore(t *testing.T, lines ...[]string) string {
	t.Helper()
	dir := t.TempDir()
	storedRunWithout(t, dir, orphanRun, false)
	writeRecord(t, dir, orphanRun, slices.Concat(lines...)...)
	return dir
}

// deadRunner is the record of a runner that is gone, with one entry per pid.
func deadRunner(t *testing.T, pids ...int) string {
	t.Helper()
	lines := [][]string{{runnerRecordLine(10)}}
	for i, pid := range pids {
		lines = append(lines, shellEntry(i+1, pid))
	}
	return recordedStore(t, lines...)
}

func readRunFile(t *testing.T, dir, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, orphanRun, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestTerminateResolvesAndLeavesTheLogAlone(t *testing.T) {
	dir := deadRunner(t, 200)
	log, record := readRunFile(t, dir, "events.jsonl"), readRunFile(t, dir, "processes.jsonl")
	fake := &fakeStop{}
	code, out, errOut := terminate(t, context.Background(), scriptedTerminator(dir, fake), false)
	if code != exitOK || errOut != "" || !slices.Equal(fake.asked, []int{200}) || !strings.Contains(out, `shell node "n1" pid 200: forced`) {
		t.Fatalf("code=%d asked=%v out=%q err=%q", code, fake.asked, out, errOut)
	}
	if readRunFile(t, dir, "events.jsonl") != log {
		t.Fatal("the event log changed")
	}
	want := record + `{"type":"resolved","entry":1,"outcome":"forced"}` + "\n"
	if got := readRunFile(t, dir, "processes.jsonl"); got != want {
		t.Fatalf("record %q", got)
	}
	// Settled: a second call has nothing to do.
	if code, out, _ = terminate(t, context.Background(), scriptedTerminator(dir, fake), false); code != exitOK || len(fake.asked) != 1 || !strings.Contains(out, "no recorded process group was signalled") {
		t.Fatalf("code=%d asked=%v out=%q", code, fake.asked, out)
	}
}

func TestTerminateOutcomes(t *testing.T) {
	cases := map[string]struct {
		method   proctree.Method
		err      error
		code     int
		outcome  string
		resolved bool
	}{
		"graceful":       {method: proctree.MethodGraceful, code: exitOK, outcome: "graceful", resolved: true},
		"already exited": {method: proctree.MethodAlreadyExited, code: exitOK, outcome: "already_exited", resolved: true},
		"leaked":         {method: proctree.MethodForced, err: &proctree.LeakError{Leaked: 1}, code: exitInternal, outcome: "leaked", resolved: true},
		"proof lost":     {err: proctree.ErrProofLost, code: exitInternal, outcome: "leader_gone"},
		"not permitted":  {err: fmt.Errorf("signalling: %w", syscall.EPERM), code: exitInternal, outcome: "unverifiable"},
		"refused":        {err: fmt.Errorf("%w: own group", proctree.ErrRefused), code: exitInternal, outcome: "refused"},
		"interrupted":    {err: context.Canceled, code: exitInternal, outcome: "not_attempted"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			dir := deadRunner(t, 200)
			record := readRunFile(t, dir, "processes.jsonl")
			fake := &fakeStop{answer: func(int) (proctree.Outcome, error) { return proctree.Outcome{Method: tc.method}, tc.err }}
			code, out, errOut := terminate(t, context.Background(), scriptedTerminator(dir, fake), false)
			if code != tc.code || !strings.Contains(out, "pid 200: "+tc.outcome) {
				t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
			}
			if got := readRunFile(t, dir, "processes.jsonl") != record; got != tc.resolved {
				t.Fatalf("resolved=%v, want %v", got, tc.resolved)
			}
		})
	}
}

func TestALeakedEntryStaysVisibleAndCanBeTerminatedAgain(t *testing.T) {
	dir := deadRunner(t, 200)
	leak := &fakeStop{answer: func(int) (proctree.Outcome, error) { return proctree.Outcome{}, &proctree.LeakError{Leaked: 1} }}
	terminate(t, context.Background(), scriptedTerminator(dir, leak), false)

	_, report, _ := runScripted(t, scriptedReporter(dir, "linux"), orphansRequest{runID: orphanRun})
	if !strings.Contains(report, `"n1" pid 200: confirmed`) {
		t.Fatalf("report %q", report)
	}
	again := &fakeStop{}
	code, _, _ := terminate(t, context.Background(), scriptedTerminator(dir, again), false)
	_, report, _ = runScripted(t, scriptedReporter(dir, "linux"), orphansRequest{runID: orphanRun})
	if code != exitOK || len(again.asked) != 1 || strings.Contains(report, "pid 200") {
		t.Fatalf("code=%d asked=%v report %q", code, again.asked, report)
	}
}

// Each of these records holds something the command must leave alone.
func TestTerminateLeavesAlone(t *testing.T) {
	cases := map[string]struct {
		lines []string
		code  int
		want  string
	}{
		"leader gone on a dead group": {lines: slices.Concat([]string{runnerRecordLine(10)}, shellEntry(1, 300)), code: exitOK},
		"never identified": {
			lines: []string{runnerRecordLine(10), `{"type":"starting","entry":1,"kind":"shell","node_id":"n1"}`},
			code:  exitOK, want: "unidentified",
		},
		"other boot": {
			lines: slices.Concat([]string{strings.Replace(runnerRecordLine(10), "boot-now", "boot-old", 1)}, shellEntry(1, 200)),
			code:  exitOK, want: "other_boot",
		},
		"unknown version": {
			lines: slices.Concat([]string{strings.Replace(runnerRecordLine(10), `"version":1`, `"version":2`, 1)}, shellEntry(1, 200)),
			code:  exitOK, want: "unverifiable",
		},
		"confirmed under an unverifiable runner": {
			lines: slices.Concat([]string{runnerRecordLine(66)}, shellEntry(1, 200)),
			code:  exitInternal, want: "its runner cannot be shown to be over",
		},
		"own group": {
			lines: slices.Concat([]string{runnerRecordLine(10)}, shellEntry(1, 201)),
			code:  exitInternal, want: "it is the process group of this command or of its parent",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			dir := recordedStore(t, tc.lines)
			record := readRunFile(t, dir, "processes.jsonl")
			fake := &fakeStop{}
			terminator := scriptedTerminator(dir, fake)
			terminator.protected = func() ([]int, error) { return []int{50, 201}, nil }
			code, out, errOut := terminate(t, context.Background(), terminator, false)
			if code != tc.code || len(fake.asked) != 0 || !strings.Contains(out, tc.want) {
				t.Fatalf("code=%d asked=%v out=%q err=%q", code, fake.asked, out, errOut)
			}
			if readRunFile(t, dir, "processes.jsonl") != record {
				t.Fatal("the record changed")
			}
		})
	}
}

func TestTerminateSignalsNothingWhenItsOwnGroupCannotBeRead(t *testing.T) {
	fake := &fakeStop{}
	terminator := scriptedTerminator(deadRunner(t, 200), fake)
	terminator.protected = func() ([]int, error) { return nil, errors.New("hidden") }
	code, _, errOut := terminate(t, context.Background(), terminator, false)
	if code != exitInternal || len(fake.asked) != 0 || !strings.Contains(errOut, "nothing is signalled") {
		t.Fatalf("code=%d asked=%v err=%q", code, fake.asked, errOut)
	}
}

// requireTerminateRefused checks that a refused call asked for no signal and left the run
// byte-identical.
func requireTerminateRefused(t *testing.T, dir, code string) {
	t.Helper()
	before := storeBytes(t, dir)
	fake := &fakeStop{}
	exit, out, errOut := terminate(t, context.Background(), scriptedTerminator(dir, fake), true)
	var doc cliDocument
	if err := json.Unmarshal([]byte(out), &doc); err != nil || doc.Error == nil {
		t.Fatalf("out=%q err=%q %v", out, errOut, err)
	}
	if exit != exitInternal || doc.Error.Kind != code || len(fake.asked) != 0 || !strings.Contains(doc.Error.Message, code) {
		t.Fatalf("exit=%d asked=%v error=%+v", exit, fake.asked, doc.Error)
	}
	if !maps.Equal(before, storeBytes(t, dir)) {
		t.Fatal("a refused call changed the store")
	}
}

func TestTerminateRefusesWhileTheRunIsLocked(t *testing.T) {
	dir := deadRunner(t, 200)
	held, err := store.Store{Dir: dir}.LockProcessRecord(orphanRun)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = held.Close() })
	requireTerminateRefused(t, dir, "run_locked")
}

func TestTerminateRefusesWhileAnyRunnerIsAlive(t *testing.T) {
	// The second segment's runner, pid 200, is alive; the first one's is not.
	dir := recordedStore(t, []string{runnerRecordLine(10)}, shellEntry(1, 201), []string{runnerRecordLine(200)})
	requireTerminateRefused(t, dir, "runner_alive")
}

func TestASecondTerminateWhileTheFirstHoldsTheRunIsRefused(t *testing.T) {
	dir := deadRunner(t, 200)
	second := &fakeStop{}
	var secondCode int
	first := &fakeStop{answer: func(int) (proctree.Outcome, error) {
		secondCode, _, _ = terminate(t, context.Background(), scriptedTerminator(dir, second), false)
		return proctree.Outcome{Method: proctree.MethodForced}, nil
	}}
	code, _, _ := terminate(t, context.Background(), scriptedTerminator(dir, first), false)
	if code != exitOK || secondCode != exitInternal || len(second.asked) != 0 {
		t.Fatalf("first=%d second=%d asked=%v", code, secondCode, second.asked)
	}
}

func TestEntriesOfOneGroupAreStoppedOnceAndEachResolved(t *testing.T) {
	dir := deadRunner(t, 200, 200)
	fake := &fakeStop{}
	code, out, _ := terminate(t, context.Background(), scriptedTerminator(dir, fake), true)
	if code != exitOK || len(fake.asked) != 1 || strings.Count(readRunFile(t, dir, "processes.jsonl"), `"resolved"`) != 2 {
		t.Fatalf("code=%d asked=%v out=%q", code, fake.asked, out)
	}
	want := `"termination":{"run_id":"` + orphanRun + `","record":true,"complete":true,"groups":[{"pid":200,"outcome":"forced","entries":[` +
		`{"number":1,"kind":"shell","node_id":"n1","state":"confirmed","pid":200},{"number":2,"kind":"shell","node_id":"n2","state":"confirmed","pid":200}]}],"left_alone":[]}`
	if !strings.Contains(out, want) || !strings.Contains(out, `"status":"ok"`) {
		t.Fatalf("out %s", out)
	}
}

func TestInterruptBeforeTheFirstSignalStopsNothing(t *testing.T) {
	dir := deadRunner(t, 200)
	record := readRunFile(t, dir, "processes.jsonl")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	fake := &fakeStop{}
	code, _, _ := terminate(t, ctx, scriptedTerminator(dir, fake), false)
	if code != exitInterrupted || len(fake.asked) != 0 || readRunFile(t, dir, "processes.jsonl") != record {
		t.Fatalf("code=%d asked=%v", code, fake.asked)
	}
}

func TestInterruptDuringAGroupFinishesItAndStartsNoOther(t *testing.T) {
	dir := deadRunner(t, 200, 201)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	fake := &fakeStop{answer: func(int) (proctree.Outcome, error) {
		cancel()
		return proctree.Outcome{Method: proctree.MethodForced}, nil
	}}
	code, out, _ := terminate(t, ctx, scriptedTerminator(dir, fake), false)
	if code != exitInterrupted || !slices.Equal(fake.asked, []int{200}) || !strings.Contains(out, "pid 201: not_attempted") {
		t.Fatalf("code=%d asked=%v out=%q", code, fake.asked, out)
	}
	if record := readRunFile(t, dir, "processes.jsonl"); strings.Count(record, `"resolved"`) != 1 {
		t.Fatalf("record %q", record)
	}
}

func TestTerminateWithNothingToDo(t *testing.T) {
	finished := t.TempDir()
	storedRunWithout(t, finished, orphanRun, true)
	code, out, _ := terminate(t, context.Background(), scriptedTerminator(finished, &fakeStop{}), false)
	if code != exitOK || !strings.Contains(out, "no process record") {
		t.Fatalf("code=%d out=%q", code, out)
	}
	// A finished run can keep a closed record; its processes can be stopped.
	writeRecord(t, finished, orphanRun, slices.Concat([]string{runnerRecordLine(200)}, shellEntry(1, 201), []string{`{"type":"closed"}`})...)
	fake := &fakeStop{}
	if code, out, _ = terminate(t, context.Background(), scriptedTerminator(finished, fake), false); code != exitOK || len(fake.asked) != 1 {
		t.Fatalf("code=%d asked=%v out=%q", code, fake.asked, out)
	}
}

func TestTerminateRefusesAnUnusableRecord(t *testing.T) {
	dir := t.TempDir()
	storedRunWithout(t, dir, orphanRun, false)
	if err := os.Mkdir(filepath.Join(dir, orphanRun, "processes.jsonl"), 0o700); err != nil {
		t.Fatal(err)
	}
	fake := &fakeStop{}
	code, _, errOut := terminate(t, context.Background(), scriptedTerminator(dir, fake), false)
	if code != exitInternal || len(fake.asked) != 0 || strings.Contains(errOut, dir) {
		t.Fatalf("code=%d asked=%v err=%q", code, fake.asked, errOut)
	}
}

func TestTerminateOnWindowsAnswersAsTheReportDoes(t *testing.T) {
	dir := deadRunner(t, 200)
	fake := &fakeStop{}
	terminator := scriptedTerminator(dir, fake)
	terminator.reporter.goos = windowsGOOS
	code, out, _ := terminate(t, context.Background(), terminator, false)
	if code != exitOK || out != jobObjectText+"\n" || len(fake.asked) != 0 {
		t.Fatalf("code=%d asked=%v out=%q", code, fake.asked, out)
	}
	if runtime.GOOS == windowsGOOS {
		code, out, _ = cli(t, "runs", "orphans", orphanRun, "--terminate", "--store-dir", dir)
		if code != exitOK || out != jobObjectText+"\n" {
			t.Fatalf("code=%d out=%q", code, out)
		}
	}
}

func TestTheReportNamesTheTerminateCommandOnlyWhenItCanAct(t *testing.T) {
	const hint = "tarmind runs orphans " + orphanRun + " --terminate"
	for name, tc := range map[string]struct {
		lines []string
		want  bool
	}{
		"confirmed, runner over":    {slices.Concat([]string{runnerRecordLine(10)}, shellEntry(1, 200)), true},
		"confirmed, runner unknown": {slices.Concat([]string{runnerRecordLine(66)}, shellEntry(1, 200)), false},
		"a runner is alive":         {slices.Concat([]string{runnerRecordLine(10)}, shellEntry(1, 201), []string{runnerRecordLine(200)}), false},
		"nothing confirmed":         {slices.Concat([]string{runnerRecordLine(10)}, shellEntry(1, 300)), false},
	} {
		dir := recordedStore(t, tc.lines)
		_, out, _ := runScripted(t, scriptedReporter(dir, "linux"), orphansRequest{runID: orphanRun})
		if strings.Contains(out, hint) != tc.want {
			t.Errorf("%s: %q", name, out)
		}
		if _, out, _ = runScripted(t, scriptedReporter(dir, "linux"), orphansRequest{runID: orphanRun, jsonMode: true}); strings.Contains(out, "--terminate") {
			t.Errorf("%s: JSON names the command: %q", name, out)
		}
	}
}
