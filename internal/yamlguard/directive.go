// Package yamlguard holds the checks of YAML text that have to run on the bytes,
// before the YAML library reads them (ADR-0001). It is stdlib only.
package yamlguard

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"unicode/utf16"
	"unicode/utf8"
)

const byteOrderMark = "\ufeff"

// TagDirectiveError reports a %TAG directive.
type TagDirectiveError struct{ Line int }

func (e *TagDirectiveError) Error() string {
	return fmt.Sprintf("line %d: %%TAG directives are not accepted; remove the directive and write tags in full", e.Line)
}

// CheckDirectives refuses a %TAG directive in any document of data, which may be
// UTF-8 or UTF-16 with a byte order mark, as the YAML library reads it.
//
// A directive is a line that starts with "%TAG" and is followed, after only
// blank, comment and directive lines, by a "---" line; without that line the
// library stops with a syntax error instead. So a line of a text that merely
// starts like a directive is not refused.
func CheckDirectives(data []byte) error {
	rest := UTF8(data)
	pending := 0
	for number := 1; len(rest) > 0; number++ {
		var line []byte
		line, rest = cutLine(rest)
		switch {
		case isTagLine(line):
			if pending == 0 {
				pending = number
			}
		case pending == 0 || isBetweenDirectives(line):
		case isDocumentStart(line):
			return &TagDirectiveError{Line: pending}
		default:
			pending = 0
		}
	}
	return nil
}

func isTagLine(line []byte) bool {
	after, found := bytes.CutPrefix(line, []byte("%TAG"))
	return found && len(after) > 0 && (after[0] == ' ' || after[0] == '\t')
}

// isBetweenDirectives reports a line that may stand between a directive and its
// "---": blank, a comment or another directive.
func isBetweenDirectives(line []byte) bool {
	if len(line) > 0 && line[0] == '%' {
		return true
	}
	text := bytes.TrimLeft(line, " \t"+byteOrderMark)
	return len(text) == 0 || text[0] == '#'
}

func isDocumentStart(line []byte) bool {
	after, found := bytes.CutPrefix(line, []byte("---"))
	return found && (len(after) == 0 || after[0] == ' ' || after[0] == '\t' || after[0] == 0)
}

// cutLine splits at the first line break of YAML: CR LF, CR, LF, NEL, LS or PS.
func cutLine(text []byte) (line, rest []byte) {
	for i := 0; i < len(text); {
		r, size := utf8.DecodeRune(text[i:])
		switch r {
		case '\r':
			if i+1 < len(text) && text[i+1] == '\n' {
				size = 2
			}
			return text[:i], text[i+size:]
		case '\n', '\u0085', '\u2028', '\u2029':
			return text[:i], text[i+size:]
		}
		i += size
	}
	return text, nil
}

// UTF8 is the text of data without a byte order mark, as the YAML library reads
// it.
func UTF8(data []byte) []byte {
	return bytes.TrimPrefix(asUTF8(data), []byte(byteOrderMark))
}

func asUTF8(data []byte) []byte {
	var order binary.ByteOrder
	switch {
	case bytes.HasPrefix(data, []byte{0xff, 0xfe}):
		order = binary.LittleEndian
	case bytes.HasPrefix(data, []byte{0xfe, 0xff}):
		order = binary.BigEndian
	default:
		return data
	}
	units := make([]uint16, 0, len(data)/2)
	for i := 2; i+1 < len(data); i += 2 {
		units = append(units, order.Uint16(data[i:]))
	}
	return []byte(string(utf16.Decode(units)))
}
