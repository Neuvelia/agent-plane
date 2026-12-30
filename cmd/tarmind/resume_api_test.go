package main

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/resume"
	"github.com/Neuvelia/tarmind/internal/store"
	"github.com/Neuvelia/tarmind/internal/testenv"
)

// F3.3 T9: POST /runs/{id}/resume against `runs resume` over the same store.

// resumeAnswer is what the route answers, accepted or refused.
type resumeAnswer struct {
	status int
	body   string
	// err is a request that failed or an answer that is not JSON.
	err error

	RunID    string       `json:"run_id"`
	Warnings []cliWarning `json:"warnings"`
	Error    struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
	Nodes  []string   `json:"nodes"`
	PIDs   []int      `json:"pids"`
	Values []cliValue `json:"values"`
	Paths  []cliPath  `json:"paths"`
	Steps  []cliStep  `json:"steps"`
}

func postResume(t *testing.T, s *servedAPI, id, body string) resumeAnswer {
	t.Helper()
	answer := sendResume(s, id, body)
	if answer.err != nil {
		t.Fatal(answer.err)
	}
	return answer
}

// sendResume is postResume for a goroutine other than the one of the test: a
// failure is in the answer.
func sendResume(s *servedAPI, id, body string) resumeAnswer {
	status, text, err := s.send("POST", "/runs/"+id+"/resume", body)
	answer := resumeAnswer{status: status, body: text, err: err}
	if err != nil {
		return answer
	}
	if err := json.Unmarshal([]byte(text), &answer); err != nil {
		answer.err = fmt.Errorf("%d %q: %w", status, text, err)
	}
	return answer
}

// serveStore is a `serve` over the store of a run made by `run`, in the same
// working directory.
func serveStore(t *testing.T, s store.Store, extra ...string) *servedAPI {
	t.Helper()
	return startServe(t, append([]string{"--store-dir", s.Dir}, extra...)...)
}

// bodyOf turns the selection flags of `runs resume` into the request body.
func bodyOf(t *testing.T, args []string) string {
	t.Helper()
	body := map[string][]string{}
	for i := 0; i+1 < len(args); i += 2 {
		name := strings.TrimPrefix(args[i], "--")
		body[name] = append(body[name], args[i+1])
	}
	encoded, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}

// routeAnswer is the status and code of the route for a refusal that the
// command reports without an E_RESUME_* code.
type routeAnswer struct {
	status int
	code   string
}

var uncodedAnswers = map[string]routeAnswer{
	"flag that does not apply": {http.StatusBadRequest, "bad_request"},
	"approve a shell node":     {http.StatusBadRequest, "bad_request"},
	"manifest version":         {http.StatusConflict, resumeRefusedCode},
	"manifest encoding":        {http.StatusConflict, resumeRefusedCode},
	"manifest field":           {http.StatusConflict, resumeRefusedCode},
	"policy mode":              {http.StatusConflict, resumeRefusedCode},
	"retention":                {http.StatusConflict, resumeRefusedCode},
	"worktree root":            {http.StatusConflict, resumeRefusedCode},
	"cancel grace":             {http.StatusConflict, resumeRefusedCode},
	"redact name":              {http.StatusConflict, resumeRefusedCode},
	"redact unset":             {http.StatusConflict, redactionUnsetCode},
	"event schema":             {http.StatusUnprocessableEntity, "unsupported_schema"},
	"corrupt log":              {http.StatusNotFound, "not_found"},
}

// requireSameRefusal holds the route to the code, the lists and the text of the
// command, and both to a byte-identical run directory and an unchanged lock.
func requireSameRefusal(t *testing.T, s store.Store, served *servedAPI, id, name string, args []string) resumeAnswer {
	t.Helper()
	code, document, errout := resumeJSON(t, s, id, args...)
	if code == exitOK || document.Error == nil {
		t.Fatalf("the command did not refuse: code=%d %s", code, errout)
	}
	before, locked := runDirectory(t, s, id), runLocked(t, s, id)
	answer := postResume(t, served, id, bodyOf(t, args))
	want := routeAnswer{http.StatusConflict, string(document.Error.Code)}
	if document.Error.Code == "" {
		want = uncodedAnswers[name]
	}
	if answer.status != want.status || answer.Error.Code != want.code {
		t.Fatalf("route %d %s, want %+v; command %+v", answer.status, answer.body, want, document.Error)
	}
	requireSameLists(t, answer, *document.Error)
	if after := runDirectory(t, s, id); !reflect.DeepEqual(after, before) || runLocked(t, s, id) != locked {
		t.Fatalf("a refusal changed the run or its lock:\n%q", after)
	}
	return answer
}

// runDirectory is every file of the run with its content.
func runDirectory(t *testing.T, s store.Store, id string) map[string]string {
	t.Helper()
	files := map[string]string{}
	root := filepath.Join(s.Dir, id)
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		files[path] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func runLocked(t *testing.T, s store.Store, id string) bool {
	t.Helper()
	locked, err := s.RunLocked(id)
	if err != nil {
		t.Fatal(err)
	}
	return locked
}

func requireSameLists(t *testing.T, answer resumeAnswer, problem cliError) {
	t.Helper()
	got := cliError{Nodes: answer.Nodes, PIDs: answer.PIDs, Values: answer.Values, Paths: answer.Paths, Steps: answer.Steps}
	want := cliError{Nodes: problem.Nodes, PIDs: problem.PIDs, Values: problem.Values, Paths: problem.Paths, Steps: problem.Steps}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("lists %+v, command %+v", got, want)
	}
}

// F3.3 FR8: the route gives the refusals of the command, with the same codes
// and lists, and leaves the run as it was.
//
// roadmap: F3.3-AC2
func TestResumeAPIMatchesCLIRefusals(t *testing.T) {
	testenv.RequireDarwinOrLinux(t, "runs resume is not offered on Windows")
	for _, c := range refusalCases {
		t.Run(c.name, func(t *testing.T) {
			s, work, id := cutRun(t)
			appendTorn(t, filepath.Join(s.Dir, id, "events.jsonl"), `{"schema_ver`)
			if c.setup != nil {
				c.setup(t, s, work, id)
			}
			answer := requireSameRefusal(t, s, serveStore(t, s), id, c.name, c.args)
			if c.name != "corrupt log" && !strings.Contains(answer.Error.Message, c.message) && c.name != "uncertain" {
				t.Fatalf("%q lacks %q", answer.Error.Message, c.message)
			}
			if got := counts(t, work); !reflect.DeepEqual(got, map[string]int{"a": 1, "b": 1, "c": 1, "d": 1}) {
				t.Fatalf("executions = %v", got)
			}
		})
	}
	t.Run("finished", func(t *testing.T) {
		s, _, id := resumableStored(t, "", exitOK)
		requireSameRefusal(t, s, serveStore(t, s), id, "finished", nil)
	})
	t.Run("unknown run", func(t *testing.T) {
		s, _, _ := cutRun(t)
		served := serveStore(t, s)
		for _, id := range []string{"00000000-0000-4000-8000-000000000000", "not-a-run"} {
			if answer := postResume(t, served, id, `{}`); answer.status != http.StatusNotFound || answer.Error.Code != "not_found" {
				t.Fatalf("%d %s", answer.status, answer.body)
			}
		}
	})
}

// The body is closed, and a client chooses nothing but node names.
func TestResumeAPIRefusesAnUnreadableBody(t *testing.T) {
	s, _, id := cutRun(t)
	served := serveStore(t, s)
	before := logBytes(t, s, id)
	for _, body := range []string{``, `[]`, `{"retry":"b"}`, `{"workspace":"/"}`} {
		if answer := postResume(t, served, id, body); answer.status != http.StatusBadRequest || answer.Error.Code != "bad_request" {
			t.Fatalf("%q: %d %s", body, answer.status, answer.body)
		}
	}
	if logBytes(t, s, id) != before {
		t.Fatal("the log changed")
	}
}

// A served resume works in the directory of `serve`: a run of another one is
// left to the command, unless the resume only finishes it.
func TestResumeAPIRefusesAnotherWorkspace(t *testing.T) {
	s, work, id := cutRun(t)
	editManifest(t, s, id, func(m map[string]any) { m["workspace_path"] = work })
	served := serveStore(t, s)
	before := logBytes(t, s, id)
	answer := postResume(t, served, id, `{"retry":["b"]}`)
	if answer.status != http.StatusConflict || answer.Error.Code != resumeOtherWorkspaceCode ||
		!strings.Contains(answer.Error.Message, "`tarmind runs resume "+id+"`") || strings.Contains(answer.body, work) {
		t.Fatalf("%d %s", answer.status, answer.body)
	}
	if logBytes(t, s, id) != before {
		t.Fatal("the log changed")
	}
	// The order of refusals is that of the command: values come first.
	if err := os.Remove(valueFileOf(t, s, id)); err != nil {
		t.Fatal(err)
	}
	if answer := postResume(t, served, id, `{"retry":["b"]}`); answer.Error.Code != string(resume.CodeValuesMissing) {
		t.Fatalf("%d %s", answer.status, answer.body)
	}
	// A run whose limit is used up is only finished, wherever it was started.
	editManifest(t, s, id, func(m map[string]any) { m["run_timeout_ns"] = 1 })
	startedAt(t, s, id, longAgo)
	answer = postResume(t, served, id, `{"retry":["b"]}`)
	if answer.status != http.StatusAccepted || answer.RunID != id || !hasWarning(answer.Warnings, warnFinishOnly) || !hasWarning(answer.Warnings, warnNoEffect) {
		t.Fatalf("%d %s", answer.status, answer.body)
	}
	requireStream(t, served, s, id)
	record, err := s.Read(id)
	if err != nil || record.Summary.Status != "cancelled" || record.Summary.ResumeCount != 1 {
		t.Fatalf("%+v %v", record.Summary, err)
	}
}

func hasWarning(warnings []cliWarning, code resume.WarningCode) bool {
	for _, w := range warnings {
		if w.Code == code {
			return true
		}
	}
	return false
}

// sseSequences reads the event stream of a run to its end.
func sseSequences(t *testing.T, s *servedAPI, id string) []uint64 {
	t.Helper()
	status, text := s.call(t, "GET", "/runs/"+id+"/events", "")
	if status != http.StatusOK || !strings.Contains(text, "event: end") {
		t.Fatalf("%d %q", status, text)
	}
	var sequences []uint64
	for _, line := range strings.Split(text, "\n") {
		if !strings.HasPrefix(line, `data: {"`) {
			continue
		}
		var event events.Event
		if err := json.Unmarshal([]byte(line[len("data: "):]), &event); err != nil {
			t.Fatal(err)
		}
		sequences = append(sequences, event.Sequence)
	}
	return sequences
}

func storedSequences(t *testing.T, s store.Store, id string) []uint64 {
	t.Helper()
	record, err := s.Read(id)
	if err != nil {
		t.Fatal(err)
	}
	var sequences []uint64
	for _, e := range record.Events {
		sequences = append(sequences, e.Sequence)
	}
	return sequences
}

// requireStream holds the stream to the whole stored log, each event once.
func requireStream(t *testing.T, served *servedAPI, s store.Store, id string) {
	t.Helper()
	got := sseSequences(t, served, id) // returns once the run has ended
	if want := storedSequences(t, s, id); !reflect.DeepEqual(got, want) {
		t.Fatalf("stream %v, stored %v", got, want)
	}
}

// An accepted resume runs only what is left, answers with the warnings of the
// command and serves the whole log to clients before and after it.
func TestResumeAPIRunsOnlyWhatIsLeft(t *testing.T) {
	s, work, id := cutRun(t)
	appendTorn(t, filepath.Join(s.Dir, id, "events.jsonl"), `{"schema_ver`)
	served := serveStore(t, s)
	before := sseSequences(t, served, id)
	if !reflect.DeepEqual(before, storedSequences(t, s, id)) {
		t.Fatalf("before: %v", before)
	}
	answer := postResume(t, served, id, `{"retry":["b"]}`)
	if answer.status != http.StatusAccepted || answer.RunID != id || !hasWarning(answer.Warnings, resume.WarnNoRecord) || answer.Warnings[0].PIDs == nil {
		t.Fatalf("%d %s", answer.status, answer.body)
	}
	requireStream(t, served, s, id)
	if got := counts(t, work); !reflect.DeepEqual(got, map[string]int{"a": 1, "b": 2, "c": 1, "d": 2}) {
		t.Fatalf("executions = %v", got)
	}
	status, run := served.call(t, "GET", "/runs/"+id, "")
	if status != http.StatusOK || !strings.Contains(run, `"status":"succeeded"`) || !strings.Contains(run, `"resume_count":1`) {
		t.Fatalf("%d %s", status, run)
	}
	if status, listed := served.call(t, "GET", "/runs", ""); status != http.StatusOK || !strings.Contains(listed, `"status":"succeeded"`) {
		t.Fatalf("%d %s", status, listed)
	}
	if again := postResume(t, served, id, `{}`); again.Error.Code != string(resume.CodeTerminal) {
		t.Fatalf("%d %s", again.status, again.body)
	}
}
