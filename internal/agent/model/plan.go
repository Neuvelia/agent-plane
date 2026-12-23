package model

import (
	"bytes"
	"io/fs"
	"slices"
	"strings"
	"unicode/utf8"
)

// MaxFileBytes bounds an edited file, before and after the edit.
const MaxFileBytes = 1 << 20

// fileState is what the workspace holds at a block's path before the reply.
type fileState struct {
	exists bool
	data   []byte
	mode   fs.FileMode
}

// change is one file to write.
type change struct {
	path   string
	before fileState
	after  []byte
}

// plan computes the new contents; states[i] belongs to blocks[i]. It returns
// only files whose content changes, sorted by path, or the first rejection in
// block order.
func plan(blocks []block, states []fileState) ([]change, *Rejection) {
	var changes []change
	for i, b := range blocks {
		after, rejection := planBlock(b, states[i])
		if rejection != nil {
			rejection.Kind, rejection.Block, rejection.Path = KindFormat, i+1, b.path
			return nil, rejection
		}
		if b.create || !bytes.Equal(after, states[i].data) {
			changes = append(changes, change{path: b.path, before: states[i], after: after})
		}
	}
	slices.SortFunc(changes, func(a, b change) int { return strings.Compare(a.path, b.path) })
	return changes, nil
}

func planBlock(b block, state fileState) ([]byte, *Rejection) {
	if reason := checkState(b, state); reason != "" {
		return nil, &Rejection{Reason: reason, Line: b.line}
	}
	var after []byte
	if b.create {
		after = joinLines(b.content)
	} else {
		edited, rejection := editContent(string(state.data), b.hunks)
		if rejection != nil {
			return nil, rejection
		}
		after = edited
	}
	if len(after) > MaxFileBytes {
		return nil, &Rejection{Reason: reasonResultSize, Line: b.line}
	}
	return after, nil
}

func checkState(b block, state fileState) string {
	switch {
	case b.create && state.exists:
		return reasonExistingFile
	case b.create:
		return ""
	case !state.exists:
		return reasonMissingFile
	case len(state.data) > MaxFileBytes:
		return reasonFileSize
	case !utf8.Valid(state.data):
		return reasonFileEncoding
	case bytes.Contains(state.data, []byte("\r\n")):
		return reasonFileCRLF
	}
	return ""
}

func joinLines(lines []string) []byte {
	var out []byte
	for _, line := range lines {
		out = append(append(out, line...), '\n')
	}
	return out
}

// document is a file split into whole lines. Each distinct line has a number,
// so matching compares integers and stays linear in the file size.
type document struct {
	lines   []string // with their newline, if any
	ids     []int
	numbers map[string]int
}

func newDocument(content string) document {
	lines := strings.SplitAfter(content, "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	d := document{lines: lines, ids: make([]int, len(lines)), numbers: map[string]int{}}
	for i, line := range lines {
		text := strings.TrimSuffix(line, "\n")
		id, ok := d.numbers[text]
		if !ok {
			id = len(d.numbers)
			d.numbers[text] = id
		}
		d.ids[i] = id
	}
	return d
}

// find returns the first line of the only occurrence of search, or the reason
// it has none. Overlapping occurrences count separately (Knuth-Morris-Pratt).
func (d document) find(search []string) (int, string) {
	pattern := make([]int, len(search))
	for i, line := range search {
		id, ok := d.numbers[line]
		if !ok {
			return 0, reasonSearchAbsent
		}
		pattern[i] = id
	}
	start, found := 0, 0
	back := borders(pattern)
	for i, matched := 0, 0; i < len(d.ids) && found < 2; i++ {
		matched = advance(pattern, back, matched, d.ids[i])
		if matched == len(pattern) {
			start, found = i+1-matched, found+1
			matched = back[matched-1]
		}
	}
	switch found {
	case 0:
		return 0, reasonSearchAbsent
	case 1:
		return start, ""
	}
	return 0, reasonSearchRepeated
}

func advance(pattern, back []int, matched, id int) int {
	for matched > 0 && pattern[matched] != id {
		matched = back[matched-1]
	}
	if pattern[matched] == id {
		matched++
	}
	return matched
}

func borders(pattern []int) []int {
	back := make([]int, len(pattern))
	for i, matched := 1, 0; i < len(pattern); i++ {
		matched = advance(pattern, back, matched, pattern[i])
		back[i] = matched
	}
	return back
}

// match is a hunk located in the original content: lines [start, end).
type match struct {
	start, end int
	hunk       hunk
}

// editContent applies the hunks, all matched against the original content.
func editContent(content string, hunks []hunk) ([]byte, *Rejection) {
	doc := newDocument(content)
	matches := make([]match, 0, len(hunks))
	for _, h := range hunks {
		start, reason := doc.find(h.search)
		if reason != "" {
			return nil, &Rejection{Reason: reason, Line: h.line}
		}
		matches = append(matches, match{start: start, end: start + len(h.search), hunk: h})
	}
	slices.SortStableFunc(matches, func(a, b match) int { return a.start - b.start })
	for i := 1; i < len(matches); i++ {
		if matches[i].start < matches[i-1].end {
			return nil, &Rejection{Reason: reasonOverlap, Line: max(matches[i].hunk.line, matches[i-1].hunk.line)}
		}
	}
	return splice(doc.lines, matches), nil
}

func splice(lines []string, matches []match) []byte {
	var out []byte
	next := 0
	for _, m := range matches {
		for _, line := range lines[next:m.start] {
			out = append(out, line...)
		}
		out = append(out, joinLines(m.hunk.replace)...)
		next = m.end
	}
	for _, line := range lines[next:] {
		out = append(out, line...)
	}
	unterminated := !strings.HasSuffix(lines[len(lines)-1], "\n")
	if unterminated && next == len(lines) {
		out = dropFinalNewline(out)
	}
	return out
}

// dropFinalNewline keeps a file without a final newline that way. A last line
// that is empty exists only through its newline, so that one stays.
func dropFinalNewline(out []byte) []byte {
	if bytes.Equal(out, []byte("\n")) || bytes.HasSuffix(out, []byte("\n\n")) {
		return out
	}
	return bytes.TrimSuffix(out, []byte("\n"))
}
