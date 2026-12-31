package worktree

import (
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// CodeCaseCollision identifies base paths that the volume of the worktree root
// would hold as one file or directory.
const CodeCaseCollision Code = "case_collision"

// caseRules says how the volume under the worktree root compares names. The
// zero value is a volume that tells them apart by letter case.
type caseRules struct {
	// fold maps names the volume holds as one to the same string. It keeps
	// every "/" and adds none.
	fold func(string) string
	// advice is what the person can do about a collision.
	advice string
}

// foldSimple folds one character to one character, as the NTFS upcase table
// does. It uses the case mappings of Go's Unicode tables, which pair at least
// the characters an NTFS volume pairs: where the two differ, more names are
// refused, never fewer.
func foldSimple(name string) string {
	// Ranging over other bytes would make different names equal.
	if !utf8.ValidString(name) {
		return name
	}
	return strings.Map(foldRune, name)
}

// foldRune returns the smallest character of the case orbit of the upper case
// of r, so dotless i joins "i" and "I".
func foldRune(r rune) rune {
	upper := unicode.ToUpper(r)
	lowest := upper
	for next := unicode.SimpleFold(upper); next != upper; next = unicode.SimpleFold(next) {
		lowest = min(lowest, next)
	}
	return lowest
}

// expansions are the characters that full case folding, as APFS applies it,
// maps to more than one.
var expansions = strings.NewReplacer(
	"ß", "ss", "ẞ", "ss", "İ", "i\u0307", "ŉ", "ʼn", "և", "եւ",
	"ﬀ", "ff", "ﬁ", "fi", "ﬂ", "fl", "ﬃ", "ffi", "ﬄ", "ffl", "ﬅ", "st", "ﬆ", "st",
	"ﬓ", "մն", "ﬔ", "մե", "ﬕ", "մի", "ﬖ", "վն", "ﬗ", "մխ",
)

// foldFull is foldSimple after the expansions of full case folding.
func foldFull(name string) string { return foldSimple(expansions.Replace(name)) }

// checkCaseCollisions reads the NUL separated paths of a tree once and refuses
// two files or directories whose names rules holds as one.
func checkCaseCollisions(files string, rules caseRules) error {
	if rules.fold == nil {
		return nil
	}
	seen := make(map[string]string)
	for file := range strings.SplitSeq(files, "\x00") {
		if file == "" {
			continue
		}
		if other, path, found := collision(seen, file, rules.fold(file)); found {
			return fail(CodeCaseCollision, "the base commit holds "+strconv.Quote(other)+" and "+strconv.Quote(path)+
				", which differ only by case, and the volume of the worktree root does not tell them apart; "+rules.advice, nil)
		}
	}
	return nil
}

// collision records every directory of file and file itself in seen under
// their folded names, and reports the first that another path already took.
func collision(seen map[string]string, file, folded string) (other, path string, found bool) {
	end, foldedEnd := -1, -1
	for end < len(file) {
		end, foldedEnd = nextSlash(file, end), nextSlash(folded, foldedEnd)
		path = file[:end]
		other, found = seen[folded[:foldedEnd]]
		if found && other != path {
			return other, path, true
		}
		seen[folded[:foldedEnd]] = path
	}
	return "", "", false
}

// nextSlash returns the index of the first "/" after index from, or the length
// of path.
func nextSlash(path string, from int) int {
	if i := strings.IndexByte(path[from+1:], '/'); i >= 0 {
		return from + 1 + i
	}
	return len(path)
}
