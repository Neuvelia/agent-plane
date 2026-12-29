package model

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/domain/events"
)

// files adds the allowed files, then the context files. A path is sent once; an
// allowed path that is also a context ref is sent as the allowed file.
func (c *collector) files(in agent.AgentExecutionInput) error {
	for _, path := range in.AllowedPaths {
		if err := c.allowedFile(path); err != nil {
			return err
		}
	}
	for i, path := range in.ContextRefs {
		if err := c.contextFile(i, path); err != nil {
			return err
		}
	}
	return nil
}

// allowedFile adds one editable file, or the Rejection of a file no reply could
// edit (open decision F1.6b-Q3).
func (c *collector) allowedFile(path string) error {
	if c.sent[path] {
		return nil
	}
	state, reason, err := c.workspace.read(path)
	if err != nil {
		return err
	}
	if reason != "" {
		return &Rejection{Kind: KindOutOfScope, Reason: reason, Path: path}
	}
	if state.exists {
		if reason := checkState(block{path: path}, state); reason != "" {
			return &Rejection{Kind: KindFormat, Reason: reason, Path: path}
		}
	}
	return c.addFile("file", path, state)
}

// contextFile adds one read-only file. It must exist, be UTF-8 and be within
// the size bound; CRLF is sent as it is, because nothing edits it.
func (c *collector) contextFile(index int, path string) error {
	refuse := func(reason string) error {
		return &PromptError{fmt.Sprintf("context_refs[%d]: %s", index, reason)}
	}
	if c.sent[path] {
		return nil
	}
	if err := c.workspace.checkEntry(path); err != nil {
		return refuse(err.Error())
	}
	state, reason, err := c.workspace.read(path)
	switch {
	case err != nil:
		return err
	case reason != "":
		return refuse(reason)
	case !state.exists:
		return refuse("the file does not exist")
	case len(state.data) > MaxFileBytes:
		return refuse(reasonFileSize)
	case !utf8.Valid(state.data):
		return refuse(reasonFileEncoding)
	}
	return c.addFile("context file", path, state)
}

func (c *collector) addFile(name, path string, state fileState) error {
	c.sent[path] = true
	content := string(state.data)
	c.add(section{title: name + " " + quote(path), content: content, missing: !state.exists},
		part{name: name, path: path, texts: []string{content}})
	if c.size > MaxPromptBytes {
		return &PromptError{"the prompt is larger than the limit"}
	}
	return nil
}

// evidenceView is a GateEvidence with its process streams as text rather than
// base64, which a model could not read.
type evidenceView struct {
	events.GateEvidence
	Stdout string `json:"stdout,omitempty"`
	Stderr string `json:"stderr,omitempty"`
}

type resultView struct {
	events.GateCheckPayload
	Evidence []evidenceView `json:"evidence"`
}

// feedback adds the previous Check Result, and nothing else of the correction
// feedback.
func (c *collector) feedback(result events.CheckResult) error {
	view := resultView{GateCheckPayload: result, Evidence: []evidenceView{}}
	var streams []string
	for _, e := range result.Evidence {
		view.Evidence = append(view.Evidence, evidenceView{GateEvidence: e,
			Stdout: strings.ToValidUTF8(string(e.Stdout), "\ufffd"), Stderr: strings.ToValidUTF8(string(e.Stderr), "\ufffd")})
		streams = append(streams, string(e.Stdout), string(e.Stderr))
	}
	var encoded bytes.Buffer
	encoder := json.NewEncoder(&encoded)
	encoder.SetEscapeHTML(false)
	var decoded any
	if err := encoder.Encode(view); err != nil {
		return &PromptError{"the previous check result cannot be serialized"}
	}
	if err := json.Unmarshal(encoded.Bytes(), &decoded); err != nil {
		return &PromptError{"the previous check result cannot be serialized"}
	}
	c.add(section{title: "previous check result (JSON)", content: encoded.String()},
		part{name: "feedback", texts: append(stringsOf(decoded), streams...)})
	return nil
}

// stringsOf returns every string value of a decoded JSON document, in a fixed
// order.
func stringsOf(value any) []string {
	switch v := value.(type) {
	case string:
		return []string{v}
	case []any:
		var out []string
		for _, item := range v {
			out = append(out, stringsOf(item)...)
		}
		return out
	case map[string]any:
		var out []string
		for _, key := range slices.Sorted(maps.Keys(v)) {
			out = append(out, stringsOf(v[key])...)
		}
		return out
	}
	return nil
}
