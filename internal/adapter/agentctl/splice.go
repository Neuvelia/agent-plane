package agentctl

import (
	"regexp"
	"slices"
	"strings"
)

const (
	// wordBreaks end a shell word.
	wordBreaks = " \t\n;|&()<>"
	// maxWord bounds the word around one {{ item }}.
	maxWord = 4096
)

var (
	itemToken = regexp.MustCompile(`\{\{\s*item\s*\}\}`)
	// plainExpansion is the only ${ } a double-quoted part of a word may hold.
	plainExpansion = regexp.MustCompile(`\$\{[A-Za-z0-9_]+\}`)
)

// unsafeSplice reports why the item cannot take the place of p, or "". It is an
// allow-list: the shell must read the item as literal text of one word.
func unsafeSplice(script string, p placeholder, item string) string {
	switch p.quoting {
	case unquoted:
		return unsafeWord(script, p, item)
	case doubleQuoted:
		return unsafeQuoted(script, p)
	}
	return "in " + p.why
}

// unsafeQuoted judges a placeholder in double quotes by the text before it,
// which may turn the item into a name or escape it, and by what the quoted
// word is the operand of.
func unsafeQuoted(script string, p placeholder) string {
	before := trimContinuations(script[:p.start])
	switch {
	case oddBackslashes(before):
		return "right after a \\"
	case endsInVariable(before):
		return "right after a $ or a variable name"
	case afterDescriptorRedirection(script[:strings.LastIndexAny(script[:p.quoteAt], wordBreaks)+1]):
		return "after >& or <&"
	}
	return ""
}

// unsafeWord accepts an unquoted placeholder only in a word made of item
// characters, =, complete quoted parts and other {{ item }}.
func unsafeWord(script string, p placeholder, item string) string {
	start, ok := wordStartAt(script, p.start)
	end, closed := wordEndAt(script, p.end)
	if !ok || !closed {
		return "in a word with other shell syntax"
	}
	before, after := script[:start], script[end:]
	switch {
	case strings.HasSuffix(before, ")"):
		return "in a word right after )"
	case strings.HasSuffix(before, "\n") && oddBackslashes(before[:len(before)-1]):
		return "right after a line continuation"
	case afterDescriptorRedirection(before):
		return "after >& or <&"
	case strings.HasPrefix(after, "<") || strings.HasPrefix(after, ">"):
		return "right before a redirection"
	case slices.Contains(reservedWords, itemToken.ReplaceAllLiteralString(script[start:end], item)):
		return "in a word that becomes a reserved word of the shell"
	}
	return ""
}

// wordStartAt walks back from at to the start of the word, or returns false at
// anything that is not allowed in it.
func wordStartAt(script string, at int) (int, bool) {
	i := at
	for i > 0 && at-i <= maxWord {
		c, ok := script[i-1], true
		switch {
		case wordByte(c):
			i--
		case c == '"' || c == '\'':
			i, ok = quotedStart(script, i)
		case c == '}':
			i, ok = itemStart(script, i)
		default:
			return i, strings.IndexByte(wordBreaks, c) >= 0
		}
		if !ok {
			return 0, false
		}
	}
	return i, i == 0
}

// wordEndAt is wordStartAt forwards.
func wordEndAt(script string, at int) (int, bool) {
	i := at
	for i < len(script) && i-at <= maxWord {
		c, ok := script[i], true
		switch {
		case wordByte(c):
			i++
		case c == '"' || c == '\'':
			i, ok = quotedEnd(script, i)
		case c == '{':
			i, ok = itemEnd(script, i)
		default:
			return i, strings.IndexByte(wordBreaks, c) >= 0
		}
		if !ok {
			return 0, false
		}
	}
	return i, i == len(script)
}

// quotedStart returns the opening quote of the part that closes before i.
func quotedStart(script string, i int) (int, bool) {
	quote, from := script[i-1], max(0, i-1-maxWord)
	open := strings.LastIndexByte(script[from:i-1], quote)
	if open < 0 || !plainQuoted(quote, script[from+open+1:i-1]) {
		return 0, false
	}
	return from + open, true
}

// quotedEnd returns the end of the quoted part that opens at i.
func quotedEnd(script string, i int) (int, bool) {
	rest := script[i+1 : min(len(script), i+1+maxWord)]
	end := strings.IndexByte(rest, script[i])
	if end < 0 || !plainQuoted(script[i], rest[:end]) {
		return 0, false
	}
	return i + end + 2, true
}

// itemStart returns the start of the {{ item }} that ends at i.
func itemStart(script string, i int) (int, bool) {
	from := max(0, i-maxPlaceholder)
	open := strings.LastIndex(script[from:i], "{{")
	if open < 0 || !isItemToken(script[from+open:i]) {
		return 0, false
	}
	return from + open, true
}

// itemEnd returns the end of the {{ item }} that starts at i.
func itemEnd(script string, i int) (int, bool) {
	token := itemToken.FindStringIndex(script[i:min(len(script), i+maxPlaceholder)])
	if token == nil || token[0] != 0 {
		return 0, false
	}
	return i + token[1], true
}

func isItemToken(text string) bool {
	token := itemToken.FindStringIndex(text)
	return token != nil && token[0] == 0 && token[1] == len(text)
}

// wordByte is a byte an item may hold, or =.
func wordByte(c byte) bool {
	return c == '=' || nameByte(c) || strings.IndexByte("./:@%,+-", c) >= 0
}

// plainQuoted reports a quoted part whose end is the next quote: in double
// quotes nothing that could nest or escape one.
func plainQuoted(quote byte, content string) bool {
	if quote == '\'' {
		return true
	}
	rest := plainExpansion.ReplaceAllLiteralString(content, "")
	return !strings.ContainsAny(rest, "\\`") && !strings.Contains(rest, "$(") && !strings.Contains(rest, "${")
}

// trimContinuations removes the backslash-newlines at the end of text, which
// the shell removes before it reads anything.
func trimContinuations(text string) string {
	for strings.HasSuffix(text, "\n") && oddBackslashes(text[:len(text)-1]) {
		text = text[:len(text)-2]
	}
	return text
}

func oddBackslashes(text string) bool {
	return (len(text)-len(strings.TrimRight(text, `\`)))%2 == 1
}

// endsInVariable reports a $ or $name at the end of text, which would take the
// item as part of the name.
func endsInVariable(text string) bool {
	for text != "" && nameByte(text[len(text)-1]) {
		text = trimContinuations(text[:len(text)-1])
	}
	return strings.HasSuffix(text, "$")
}

// afterDescriptorRedirection reports that the next word is the operand of >& or
// <&, where a number is a file descriptor.
func afterDescriptorRedirection(before string) bool {
	for {
		trimmed := trimContinuations(strings.TrimRight(before, " \t"))
		if trimmed == before {
			return strings.HasSuffix(before, ">&") || strings.HasSuffix(before, "<&")
		}
		before = trimmed
	}
}
