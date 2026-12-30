package worktree

import (
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// CodeUnrepresentablePath identifies a base path unsafe for Windows checkout.
const CodeUnrepresentablePath Code = "unrepresentable_path"

// Device names remain reserved with extensions, including after spaces.
// Windows also treats superscript 1, 2 and 3 as port numbers.
var deviceName = regexp.MustCompile(`(?i)^(con|prn|aux|nul|conin\$|conout\$|(com|lpt)[1-9¹²³]) *($|\.)`)

// checkRepresentablePaths checks Git bytes before filepath can clean or
// reinterpret them. Only Git's slash separates components (ADR-0082 §5).
func checkRepresentablePaths(files string) error {
	for file := range strings.SplitSeq(files, "\x00") {
		if file == "" {
			continue
		}
		for component := range strings.SplitSeq(file, "/") {
			if !representableComponent(component) {
				return fail(CodeUnrepresentablePath, "Windows cannot check out "+strconv.Quote(file)+" safely; rename the offending component "+strconv.Quote(component)+" in the base commit", nil)
			}
		}
	}
	return nil
}

func representableComponent(name string) bool {
	if name == "" || !utf8.ValidString(name) || strings.HasSuffix(name, ".") || strings.HasSuffix(name, " ") {
		return false
	}
	if strings.EqualFold(name, ".git") || strings.EqualFold(name, "git~1") || deviceName.MatchString(name) {
		return false
	}
	return validWindowsCharacters(name)
}

func validWindowsCharacters(name string) bool {
	for _, character := range name {
		if character < 32 || strings.ContainsRune(`:?*<>|"\`, character) {
			return false
		}
	}
	return true
}
