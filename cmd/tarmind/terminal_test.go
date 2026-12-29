package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
)

func TestTerminalTextShowsControlCharactersAndKeepsLayout(t *testing.T) {
	cases := map[string]struct{ in, want string }{
		"plain text":            {"zażółć 🚀\tok\n", "zażółć 🚀\tok\n"},
		"CRLF":                  {"one\r\ntwo\r\n", "one\r\ntwo\r\n"},
		"lone CR":               {"failed\rpassed\n", "failed\\rpassed\n"},
		"CR at the end":         {"50%\r", "50%\\r"},
		"CSI":                   {"\x1b[2Jx", "\\x1b[2Jx"},
		"OSC title":             {"\x1b]0;t\x07", "\\x1b]0;t\\a"},
		"backspace and DEL":     {"a\b\x7f", "a\\b\\x7f"},
		"C1 as UTF-8":           {"\u009b2J", "\\u009b2J"},
		"C1 as a byte":          {"\x9b2J", "\\x9b2J"},
		"bidi and invisible":    {"a\u202eb\u200b", "a\\u202eb\\u200b"},
		"line separator":        {"a\u2028b", "a\\u2028b"},
		"truncated character":   {"a\xe2\x82", "a\\xe2\\x82"},
		"replacement character": {"\ufffd", "\ufffd"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			var out bytes.Buffer
			n, err := forDisplay(&out, true).Write([]byte(tc.in))
			if err != nil || n != len(tc.in) {
				t.Fatalf("Write = %d, %v; want %d", n, err, len(tc.in))
			}
			if out.String() != tc.want {
				t.Fatalf("got %q, want %q", out.String(), tc.want)
			}
		})
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("closed") }

func TestTerminalTextReportsWriteFailure(t *testing.T) {
	if _, err := forDisplay(failingWriter{}, true).Write([]byte("x")); err == nil {
		t.Fatal("write error was lost")
	}
}

func renderedOutput(t *testing.T, stdoutTerminal, stderrTerminal, live bool) (string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	renderer := newEventRenderer(forDisplay(&stdout, stdoutTerminal), forDisplay(&stderr, stderrTerminal), live)
	chunk := func(stream events.Stream, data string) events.Event {
		return events.Event{Type: events.LogChunk, NodeID: "n", Payload: events.LogChunkPayload{Stream: stream, Data: []byte(data)}}
	}
	for _, event := range []events.Event{
		chunk(events.Stdout, "a\x1b"),
		chunk(events.Stdout, "[2J\n"),
		chunk(events.Stderr, "b\x1b[31m\n"),
		{Type: events.TextDelta, NodeID: "n", Payload: events.TextDeltaPayload{Text: "c\x1b]0;t\x07"}},
		{Type: events.Status, NodeID: "n", Payload: events.StatusPayload{Code: "d\u202e"}},
	} {
		if err := renderer.Event(event); err != nil {
			t.Fatal(err)
		}
	}
	return stdout.String(), stderr.String()
}

func TestRendererEscapesOnlyTheTerminalStream(t *testing.T) {
	const rawStdout = "[n stdout] a\x1b[2J\n[n text] c\x1b]0;t\x07\n"
	const shownStdout = "[n stdout] a\\x1b[2J\n[n text] c\\x1b]0;t\\a\n"
	const rawStderr = "[n stderr] b\x1b[31m\nn status: d\u202e\n"
	const shownStderr = "[n stderr] b\\x1b[31m\nn status: d\\u202e\n"
	cases := map[string]struct {
		stdoutTerminal, stderrTerminal bool
		stdout, stderr                 string
	}{
		"both pipes":      {false, false, rawStdout, rawStderr},
		"stdout terminal": {true, false, shownStdout, rawStderr},
		"stderr terminal": {false, true, rawStdout, shownStderr},
		"both terminals":  {true, true, shownStdout, shownStderr},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			stdout, stderr := renderedOutput(t, tc.stdoutTerminal, tc.stderrTerminal, false)
			if stdout != tc.stdout || stderr != tc.stderr {
				t.Fatalf("stdout %q\nstderr %q", stdout, stderr)
			}
		})
	}
}

func TestLiveRendererEscapesASequenceSplitAcrossChunks(t *testing.T) {
	stdout, _ := renderedOutput(t, true, true, true)
	want := "[n stdout] a\\x1b\n[n stdout] [2J\n[n text] c\\x1b]0;t\\a\n"
	if stdout != want {
		t.Fatalf("got %q, want %q", stdout, want)
	}
}

func TestJSONDocumentStaysExactOnATerminal(t *testing.T) {
	var out, stderr bytes.Buffer
	message := "a\x7f\u009b\u202e"
	code := writeJSON(forDisplay(&out, true), &stderr, cliDocument{Error: &cliError{Message: message}}, exitOK)
	var document cliDocument
	if err := json.Unmarshal(out.Bytes(), &document); err != nil || code != exitOK {
		t.Fatalf("code %d, %v", code, err)
	}
	if document.Error.Message != message {
		t.Fatalf("message = %q", document.Error.Message)
	}
}

func TestMaskedJSONDocumentStaysExactOnATerminal(t *testing.T) {
	var out bytes.Buffer
	masked := maskedDocumentWriter{exactBytes(forDisplay(&out, true)), secretMask{}}
	if _, err := masked.Write([]byte("{\"status\":\"\u009b\"}")); err != nil {
		t.Fatal(err)
	}
	if out.String() != "{\"status\":\"\u009b\"}\n" {
		t.Fatalf("got %q", out.String())
	}
}

// The installed table is plain ASCII, so only a made-up row shows the difference.
func TestAdapterDocumentStaysExactOnATerminal(t *testing.T) {
	var out bytes.Buffer
	if err := writeAdapterDocument(forDisplay(&out, true), adapterTable{{id: "x", display: "a\u202e"}}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "\"a\u202e\"") {
		t.Fatalf("got %q", out.String())
	}
}

func TestPipesAndFilesAreNotTerminals(t *testing.T) {
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = read.Close(); _ = write.Close() }()
	file, err := os.Create(filepath.Join(t.TempDir(), "out"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	if isTerminal(write) || isTerminal(file) {
		t.Fatal("a pipe or a file was taken for a terminal")
	}
}
