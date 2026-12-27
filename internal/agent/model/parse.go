package model

import (
	"strings"
	"unicode/utf8"
)

// Bounds on one reply.
const (
	MaxReplyBytes = 1 << 20
	MaxBlocks     = 64
	// MaxHunks bounds the hunks of all blocks together.
	MaxHunks = 256
)

const (
	editHeader    = "=== EDIT "
	fileHeader    = "=== FILE "
	headerSuffix  = " ==="
	endMarker     = "=== END ==="
	searchMarker  = "<<<<<<< SEARCH"
	separator     = "======="
	replaceMarker = ">>>>>>> REPLACE"
)

// block is one parsed EDIT or FILE block.
type block struct {
	path    string
	create  bool     // a FILE block
	content []string // lines of a FILE block
	hunks   []hunk   // hunks of an EDIT block
	line    int      // reply line of the header
}

type hunk struct {
	search, replace []string
	line            int // reply line of the SEARCH marker
}

// parser reads a reply line by line, once.
type parser struct {
	lines  []string
	next   int
	blocks []block
	seen   map[string]bool
	hunks  int
}

// parse turns a reply into blocks, or rejects it as edit_format.
func parse(reply string) ([]block, *Rejection) {
	if reason := checkReply(reply); reason != "" {
		return nil, &Rejection{Kind: KindFormat, Reason: reason}
	}
	p := &parser{lines: strings.Split(reply, "\n"), seen: map[string]bool{}}
	if p.lines[len(p.lines)-1] == "" {
		p.lines = p.lines[:len(p.lines)-1]
	}
	for {
		line, ok := p.take()
		if !ok {
			break
		}
		if isBlank(line) {
			continue
		}
		if rejection := p.block(line); rejection != nil {
			return nil, rejection
		}
	}
	if len(p.blocks) == 0 {
		return nil, &Rejection{Kind: KindFormat, Reason: reasonNoBlock}
	}
	return p.blocks, nil
}

func checkReply(reply string) string {
	switch {
	case len(reply) > MaxReplyBytes:
		return reasonReplySize
	case !utf8.ValidString(reply):
		return reasonReplyEncoding
	case strings.ContainsRune(reply, '\r'):
		return reasonReplyCR
	}
	return ""
}

func (p *parser) take() (string, bool) {
	if p.next >= len(p.lines) {
		return "", false
	}
	p.next++
	return p.lines[p.next-1], true
}

// reject blames the line taken last and the block being read.
func (p *parser) reject(reason string) *Rejection {
	return &Rejection{Kind: KindFormat, Reason: reason, Block: len(p.blocks) + 1, Line: p.next}
}

func (p *parser) block(header string) *Rejection {
	b, ok := parseHeader(header)
	switch {
	case !ok:
		return p.reject(reasonOutsideText)
	case len(p.blocks) == MaxBlocks:
		return p.reject(reasonBlockCount)
	case len(b.path) > MaxPathBytes:
		return p.reject(reasonPathLength)
	case p.seen[b.path]:
		return p.reject(reasonDuplicatePath)
	}
	p.seen[b.path] = true
	b.line = p.next
	read := p.editBody
	if b.create {
		read = p.fileBody
	}
	if rejection := read(&b); rejection != nil {
		return rejection
	}
	p.blocks = append(p.blocks, b)
	return nil
}

func parseHeader(line string) (block, bool) {
	rest, edit := strings.CutPrefix(line, editHeader)
	create := false
	if !edit {
		rest, create = strings.CutPrefix(line, fileHeader)
	}
	path, closed := strings.CutSuffix(rest, headerSuffix)
	return block{path: path, create: create}, (edit || create) && closed
}

// fileBody reads until the end marker. A block header inside it means the end
// marker was forgotten, so the next block is never written into the file.
func (p *parser) fileBody(b *block) *Rejection {
	for {
		line, ok := p.take()
		if !ok {
			return p.reject(reasonUnclosed)
		}
		if line == endMarker {
			return nil
		}
		trimmed := strings.TrimRight(line, " \t")
		if trimmed == endMarker {
			return p.reject(reasonMarker)
		}
		if _, header := parseHeader(trimmed); header {
			return p.reject(reasonUnclosed)
		}
		b.content = append(b.content, line)
	}
}

func (p *parser) editBody(b *block) *Rejection {
	for {
		line, ok := p.take()
		switch {
		case !ok:
			return p.reject(reasonUnclosed)
		case line == endMarker:
			if len(b.hunks) == 0 {
				return p.reject(reasonNoHunk)
			}
			return nil
		case isBlank(line):
			continue
		case line != searchMarker:
			return p.reject(reasonMarker)
		case p.hunks == MaxHunks:
			return p.reject(reasonHunkCount)
		}
		if rejection := p.hunk(b); rejection != nil {
			return rejection
		}
	}
}

func (p *parser) hunk(b *block) *Rejection {
	h := hunk{line: p.next}
	var rejection *Rejection
	if h.search, rejection = p.section(separator); rejection != nil {
		return rejection
	}
	if len(h.search) == 0 {
		return p.reject(reasonEmptySearch)
	}
	if h.replace, rejection = p.section(replaceMarker); rejection != nil {
		return rejection
	}
	p.hunks++
	b.hunks = append(b.hunks, h)
	return nil
}

// section reads lines until the marker end. Any other marker or block header,
// also with trailing blanks, is an error rather than content.
func (p *parser) section(end string) ([]string, *Rejection) {
	var lines []string
	for {
		line, ok := p.take()
		if !ok {
			return nil, p.reject(reasonUnclosed)
		}
		if line == end {
			return lines, nil
		}
		if isReserved(line) {
			return nil, p.reject(reasonMarker)
		}
		lines = append(lines, line)
	}
}

// isReserved reports whether a line inside a hunk would be a marker or a block
// header, ignoring trailing blanks.
func isReserved(line string) bool {
	trimmed := strings.TrimRight(line, " \t")
	switch trimmed {
	case searchMarker, separator, replaceMarker, endMarker:
		return true
	}
	_, header := parseHeader(trimmed)
	return header
}

func isBlank(line string) bool { return strings.Trim(line, " \t") == "" }
