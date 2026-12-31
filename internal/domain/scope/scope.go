package scope

import (
	"errors"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/Neuvelia/tarmind/internal/domain/events"
)

// Rules is a sorted, deduplicated list of normalized scope rules.
type Rules []string

// Normalize validates scope rules with the F1.8 grammar and returns them in
// canonical form: exact paths, directory prefixes ending in "/" (a trailing
// "/**" is folded into "/"), or "./" for the whole workspace. Errors never quote a rule.
func Normalize(allowed []string) (Rules, error) {
	normalized, err := events.NormalizeUnitScope(allowed)
	if err != nil {
		return nil, err
	}
	for i, rule := range normalized {
		if strings.HasSuffix(rule, "/**") {
			rule = strings.TrimSuffix(rule, "**")
		}
		if strings.ContainsAny(rule, "*?[]") {
			return nil, errors.New("unsupported scope pattern")
		}
		normalized[i] = rule
	}
	sort.Strings(normalized)
	unique := normalized[:0]
	for _, rule := range normalized {
		if len(unique) == 0 || unique[len(unique)-1] != rule {
			unique = append(unique, rule)
		}
	}
	return unique, nil
}

// Allows reports whether path is inside the rules.
func (r Rules) Allows(path string) bool {
	for _, rule := range r {
		if rule == "./" || path == rule || strings.HasSuffix(rule, "/") && strings.HasPrefix(path, rule) {
			return true
		}
	}
	return false
}

// ValidatePattern rejects every path form that could escape the workspace:
// empty or non-UTF-8 text, NUL, backslashes (Windows separators and UNC),
// absolute POSIX paths, drive letters, ".." segments and NTFS alternate data
// streams ("name:stream"). It is a necessary, not sufficient, check: policy
// uses NormalizePolicy. Normalize keeps the F1.8 grammar unchanged.
func ValidatePattern(pattern string) error {
	if pattern == "" || !utf8.ValidString(pattern) {
		return errors.New("scope pattern must be nonempty UTF-8")
	}
	if strings.ContainsAny(pattern, "\\\x00") {
		return errors.New("scope pattern must not contain backslash or NUL")
	}
	if strings.HasPrefix(pattern, "/") {
		return errors.New("scope pattern must be relative")
	}
	for _, segment := range strings.Split(pattern, "/") {
		if segment == ".." {
			return errors.New("scope pattern forbids parent traversal")
		}
		if strings.Contains(segment, ":") {
			return errors.New("scope pattern forbids drive letters and alternate data streams")
		}
	}
	return nil
}

// NormalizePolicy validates policy paths.write patterns: every pattern must
// pass ValidatePattern and the F1.8 grammar. Errors never quote the pattern.
func NormalizePolicy(patterns []string) (Rules, error) {
	for _, p := range patterns {
		if err := ValidatePattern(p); err != nil {
			return nil, err
		}
	}
	rules, err := Normalize(patterns)
	if err != nil {
		return nil, errors.New("scope pattern is outside the F1.8 grammar")
	}
	return rules, nil
}
