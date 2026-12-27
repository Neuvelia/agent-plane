package agentctl

import (
	"slices"
	"strings"
)

// maxPlaceholder bounds one {{ ... }}; a longer one is not a placeholder of the
// source format.
const maxPlaceholder = 256

// quoting is the shell quote state in front of a placeholder. Only the first
// two can be rewritten safely.
type quoting int

const (
	unquoted quoting = iota
	doubleQuoted
	untracked
)

type placeholder struct {
	start, end int
	body       string // trimmed text between the braces; "" when not closed
	quoting    quoting
	quoteAt    int    // the opening " when quoting is doubleQuoted
	why        string // why quoting is untracked
}

type frame byte

const (
	frameGroup    frame = '(' // subshell or brace-less grouping: still code
	frameSubst    frame = 'S' // $( ), <( ), >( ), =( )
	frameArith    frame = 'A' // (( ))
	frameBrace    frame = '{' // ${ }
	frameDouble   frame = '"'
	frameSingle   frame = '\''
	frameAnsi     frame = 'E' // $' '
	frameBacktick frame = '`'
	frameComment  frame = '#'
)

var frameNames = map[frame]string{
	frameSubst: "a $( ) or process substitution", frameArith: "arithmetic (( ))",
	frameBrace: "a ${ } expansion", frameSingle: "single quotes", frameAnsi: "a $' ' string",
	frameBacktick: "backticks", frameComment: "a comment",
	frameDouble: "double quotes nested in another construct",
}

// scanner tracks only the quote state of a shell script. It is not a shell
// parser: whatever it cannot follow makes every later placeholder untracked.
type scanner struct {
	script string
	pos    int
	stack  []frame
	prev   byte // last byte that can decide whether # starts a comment
	lost   string
	quoted int    // the last " opened outside every construct but subshells
	index  int    // open [ of an array subscript outside every frame
	prefix string // set when the next placeholder follows a \ or a $
	found  []placeholder
}

// scanPlaceholders returns every {{ in script with the quote state around it.
func scanPlaceholders(script string) []placeholder {
	s := &scanner{script: script}
	if strings.Contains(script, "<<") {
		s.lost = "a script with a heredoc or here-string (<<)"
	}
	for s.pos < len(s.script) {
		s.step()
	}
	return s.found
}

func (s *scanner) rest() string { return s.script[s.pos:] }

func (s *scanner) top() frame {
	if len(s.stack) == 0 {
		return 0
	}
	return s.stack[len(s.stack)-1]
}

// push enters a frame opened by the next width bytes.
func (s *scanner) push(f frame, width int) {
	if f == frameDouble && !slices.ContainsFunc(s.stack, func(open frame) bool { return open != frameGroup }) {
		s.quoted = s.pos
	}
	s.stack = append(s.stack, f)
	s.prev = s.script[s.pos+width-1]
	s.pos += width
}

// pop leaves the current frame; prev says what the closer means to a later #.
func (s *scanner) pop(prev byte) {
	s.stack = s.stack[:len(s.stack)-1]
	s.prev = prev
	s.pos++
}

func (s *scanner) advance(width int) {
	s.pos += width
	s.prev = s.script[s.pos-1]
}

func (s *scanner) step() {
	if strings.HasPrefix(s.rest(), "{{") {
		s.placeholder()
		return
	}
	switch s.top() {
	case frameComment:
		s.comment()
	case frameSingle:
		s.closer('\'')
	case frameAnsi:
		s.escapable('\'')
	case frameBacktick:
		s.escapable('`')
	default:
		s.code()
	}
}

func (s *scanner) comment() {
	if s.script[s.pos] == '\n' {
		s.pop('\n')
		return
	}
	s.pos++
}

// closer consumes one byte of a literal string, leaving it at its quote.
func (s *scanner) closer(quote byte) {
	if s.script[s.pos] == quote {
		s.pop('x')
		return
	}
	s.advance(1)
}

func (s *scanner) escapable(quote byte) {
	if s.script[s.pos] == '\\' {
		// dash has no $' ': there \' closes the string instead of standing in it.
		if s.top() == frameAnsi && strings.HasPrefix(s.rest()[1:], "'") {
			s.lost = "text after \\' inside a $' ' string"
		}
		s.escape()
		return
	}
	s.closer(quote)
}

// escape consumes a backslash. A backslash-newline disappears from the script,
// so it leaves prev as it was.
func (s *scanner) escape() {
	next := s.rest()[1:]
	switch {
	case strings.HasPrefix(next, "{{"):
		s.prefix = "a placeholder right after a backslash"
		s.pos++
	case strings.HasPrefix(next, "\n"):
		s.continuation()
		s.pos += 2
	case next == "":
		s.pos++
	default:
		s.pos += 2
		s.prev = 'x'
	}
}

// continuation gives up when a backslash-newline may join two halves of a
// token, which the shell reads and this scanner does not: always after $, and
// outside double quotes unless a blank or an operator comes before it.
func (s *scanner) continuation() {
	if s.pos == 0 {
		return
	}
	before := s.script[s.pos-1]
	if before == '$' || s.top() != frameDouble && strings.IndexByte(" \t\n|&;", before) < 0 {
		s.lost = "text after a line continuation inside a word"
	}
}

// code handles unquoted text, double quotes and ${ }.
func (s *scanner) code() {
	switch s.script[s.pos] {
	case '\\':
		s.escape()
	case '`':
		s.push(frameBacktick, 1)
	case '$':
		s.dollar()
	case '"':
		s.doubleQuote()
	default:
		if s.top() == frameDouble {
			s.advance(1)
			return
		}
		s.unquotedByte()
	}
}

func (s *scanner) doubleQuote() {
	if s.top() == frameDouble {
		s.pop('x')
		return
	}
	s.push(frameDouble, 1)
}

func (s *scanner) dollar() {
	rest := s.rest()
	switch {
	case strings.HasPrefix(rest, "${{"):
		s.prefix = "a placeholder right after a $"
		s.advance(1)
	case strings.HasPrefix(rest, "$$"):
		s.advance(2)
	case strings.HasPrefix(rest, "$("):
		s.push(frameSubst, 2)
	case strings.HasPrefix(rest, "${"):
		s.push(frameBrace, 2)
	case strings.HasPrefix(rest, "$["):
		s.lost = "text after $[ ]"
		s.advance(2)
	default:
		s.dollarQuote()
	}
}

// dollarQuote handles $' and $", which open a string only outside double quotes.
func (s *scanner) dollarQuote() {
	rest, quoted := s.rest(), s.top() == frameDouble
	switch {
	case s.top() == frameBrace && s.inDouble() && strings.HasPrefix(rest, "$'"):
		s.lost = "text after $' inside a quoted ${ }"
		s.advance(2)
	case !quoted && strings.HasPrefix(rest, "$'"):
		s.push(frameAnsi, 2)
	case !quoted && strings.HasPrefix(rest, `$"`):
		s.lost = `text after a $" " string` // it may nest quotes in $( ) and ${ }
		s.advance(2)
	default:
		s.advance(1)
	}
}

func (s *scanner) unquotedByte() {
	c := s.script[s.pos]
	if s.top() == frameBrace {
		s.braceByte(c)
		return
	}
	switch {
	case c == '\'':
		s.push(frameSingle, 1)
	case c == '#' && wordStart(s.prev):
		s.hash()
	case c == '(':
		s.openParen()
	case c == ')':
		s.closeParen()
	default:
		s.checkCase()
		s.subscript(c)
		s.advance(1)
	}
}

// braceByte reads inside ${ }. A single quote there is literal or not depending
// on the quotes around it, which the scanner does not decide.
func (s *scanner) braceByte(c byte) {
	switch {
	case c == '}':
		s.pop('x')
	case c == '\'' && s.inDouble():
		s.lost = "text after a single quote inside a quoted ${ }"
		s.advance(1)
	case c == '\'':
		s.push(frameSingle, 1)
	default:
		s.advance(1)
	}
}

func (s *scanner) inDouble() bool { return slices.Contains(s.stack, frameDouble) }

func (s *scanner) openParen() {
	switch {
	case strings.HasPrefix(s.rest(), "((") && !slices.Contains(s.stack, frameArith):
		s.push(frameArith, 1)
		s.push(frameArith, 1)
	case s.prev == '<' || s.prev == '>' || s.prev == '=':
		s.push(frameSubst, 1)
	default:
		s.push(frameGroup, 1)
	}
}

func (s *scanner) closeParen() {
	switch s.top() {
	case frameGroup:
		s.pop(')')
	case frameSubst:
		s.pop('x') // the word goes on: a following # is not a comment
	case frameArith:
		s.closeArith()
	default:
		s.advance(1)
	}
}

// subscript counts the brackets of name[...], where bash allows blanks. The
// name may be a glob instead, which closes its bracket as well.
func (s *scanner) subscript(c byte) {
	if len(s.stack) > 0 {
		return
	}
	switch {
	case c == '[' && (s.index > 0 || nameByte(s.prev)):
		s.index++
	case c == ']' && s.index > 0:
		s.index--
	}
}

func nameByte(c byte) bool {
	return c == '_' || '0' <= c && c <= '9' || 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z'
}

// hash starts a comment. A # inside parentheses or a subscript, or right after
// a ) or |, may be literal instead: in a [[ =~ ]] expression, an extended glob,
// (( )) or name[ ].
func (s *scanner) hash() {
	if len(s.stack) > 0 || s.index > 0 || s.prev == '|' || s.prev == ')' {
		s.lost = "text after a # inside parentheses or a subscript, or right after a ) or | (write a literal one as \\#, or move the comment)"
	}
	s.push(frameComment, 1)
}

// closeArith leaves one of the two frames of (( )). The second ) ends the
// command, so a # may follow. A first ) without the second means the (( was two
// subshells, which the scanner does not follow.
func (s *scanner) closeArith() {
	if len(s.stack) < 2 || s.stack[len(s.stack)-2] != frameArith {
		s.pop(')')
		return
	}
	if !strings.HasPrefix(s.rest(), "))") {
		s.lost = "text after a (( that is not arithmetic"
	}
	s.pop('x')
}

// checkCase gives up on case inside a substitution: the ) of a pattern cannot
// be told from the one that closes it.
func (s *scanner) checkCase() {
	rest := s.rest()
	if !wordStart(s.prev) || !strings.HasPrefix(rest, "case") || len(rest) < 5 || !strings.ContainsRune(" \t\n", rune(rest[4])) {
		return
	}
	for _, f := range s.stack {
		if f == frameSubst {
			s.lost = "text after a case inside $( )"
		}
	}
}

func wordStart(prev byte) bool {
	return prev == 0 || strings.IndexByte(" \t\n;&|()<>", prev) >= 0
}

func (s *scanner) placeholder() {
	found := placeholder{start: s.pos, end: s.pos + 2}
	window := s.rest()[:min(len(s.rest()), maxPlaceholder)]
	if i := strings.Index(window[2:], "}}"); i >= 0 {
		found.body = strings.TrimSpace(window[2 : 2+i])
		found.end = s.pos + i + 4
	}
	found.quoting, found.why = s.state()
	found.quoteAt = s.quoted
	s.prefix = ""
	s.found = append(s.found, found)
	s.pos, s.prev = found.end, 'x'
}

// state judges the frames around the current position. Plain subshells are
// code; one pair of double quotes may sit inside them.
func (s *scanner) state() (quoting, string) {
	if s.lost != "" {
		return untracked, s.lost
	}
	if s.prefix != "" {
		return untracked, s.prefix
	}
	depth, inner := 0, frame(0)
	for _, f := range s.stack {
		if f != frameGroup {
			depth, inner = depth+1, f
		}
	}
	switch {
	case depth == 0:
		return unquoted, ""
	case depth == 1 && inner == frameDouble:
		return doubleQuoted, ""
	}
	return untracked, "a placeholder inside " + frameNames[inner]
}
