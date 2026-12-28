package main

import (
	"io"
	"os"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Text that reaches a terminal can move its cursor, clear it or rename its
// window, and much of what the CLI prints comes from nodes, agents and graph
// files. So a terminal destination shows control characters instead of obeying
// them (F0.7). Pipes, files and --json documents stay byte-exact.

// forDisplay is w, or, when w is a terminal, a writer that makes control
// characters visible. stdout and stderr are each judged on their own.
func forDisplay(w io.Writer, terminal bool) io.Writer {
	if !terminal {
		return w
	}
	return terminalWriter{w: w}
}

// isTerminal reports whether file is a character device. That includes the
// null device, where escaping does no harm because nothing is kept. A file that
// cannot be inspected counts as a terminal, the careful answer.
func isTerminal(file *os.File) bool {
	info, err := file.Stat()
	return err != nil || info.Mode()&os.ModeCharDevice != 0
}

// exactBytes is the writer behind forDisplay, for documents a program reads.
func exactBytes(w io.Writer) io.Writer {
	if t, ok := w.(terminalWriter); ok {
		return t.w
	}
	return w
}

// terminalWriter escapes one write at a time and holds nothing back. A
// character split over two writes is therefore shown as its escaped bytes; it
// can never be put together again by the terminal.
type terminalWriter struct{ w io.Writer }

func (t terminalWriter) Write(p []byte) (int, error) {
	if _, err := io.WriteString(t.w, visible(p)); err != nil {
		return 0, err
	}
	return len(p), nil
}

// visible keeps graphic characters, line breaks (LF and CRLF) and tabs, and
// writes everything else as an escape: controls, a CR that would overwrite its
// line, bidirectional and invisible format characters, and bytes that are not
// UTF-8.
func visible(p []byte) string {
	var out strings.Builder
	for i := 0; i < len(p); {
		r, size := utf8.DecodeRune(p[i:])
		switch {
		case r == utf8.RuneError && size == 1:
			out.WriteString(`\x` + strconv.FormatUint(uint64(p[i])>>4, 16) + strconv.FormatUint(uint64(p[i])&0xf, 16))
		case unicode.IsGraphic(r), r == '\n', r == '\t', r == '\r' && i+1 < len(p) && p[i+1] == '\n':
			out.Write(p[i : i+size])
		default:
			out.WriteString(escapeRune(r))
		}
		i += size
	}
	return out.String()
}

// escapeRune is the Go escape of r, without quotes.
func escapeRune(r rune) string {
	quoted := strconv.QuoteRune(r)
	return quoted[1 : len(quoted)-1]
}
