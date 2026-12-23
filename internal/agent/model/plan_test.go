package model

import (
	"strings"
	"testing"
)

func TestEditContentMatchesWholeLines(t *testing.T) {
	type pairs = []string
	cases := []struct {
		name, content string
		hunks         pairs // search, replace, ...
		want          string
		reason        string
	}{
		{"one line", "a\nb\nc\n", pairs{"b", "B"}, "a\nB\nc\n", ""},
		{"delete", "a\nb\nc\n", pairs{"b", ""}, "a\nc\n", ""},
		{"grow", "a\nb\n", pairs{"a", "1\n2"}, "1\n2\nb\n", ""},
		{"two hunks out of order", "a\nb\nc\n", pairs{"c", "C", "a", "A"}, "A\nb\nC\n", ""},
		{"adjacent hunks", "a\nb\n", pairs{"a", "A", "b", "B"}, "A\nB\n", ""},
		{"matched against the original", "a\nb\n", pairs{"a", "b", "b", "c"}, "b\nc\n", ""},
		{"no final newline kept", "a\nb", pairs{"b", "B"}, "a\nB", ""},
		{"no final newline, untouched end", "a\nb", pairs{"a", "A"}, "A\nb", ""},
		{"no final newline, last line deleted", "a\nb", pairs{"b", ""}, "a", ""},
		{"no final newline, only line deleted", "a", pairs{"a", ""}, "", ""},
		{"no final newline, blank line added", "a\nb", pairs{"b", "B\n"}, "a\nB\n\n", ""},
		{"no final newline, blank line left last", "\nb", pairs{"b", ""}, "\n", ""},
		{"blank line searched", "a\n\nb\n", pairs{"", "x"}, "a\nx\nb\n", ""},
		{"BOM is part of the line", "\ufeffa\n", pairs{"a", "b"}, "", reasonSearchAbsent},
		{"part of a line", "abc\n", pairs{"b", "x"}, "", reasonSearchAbsent},
		{"indentation differs", "\ta\n", pairs{"a", "x"}, "", reasonSearchAbsent},
		{"trailing space differs", "a \n", pairs{"a", "x"}, "", reasonSearchAbsent},
		{"lines not consecutive", "a\nb\nc\n", pairs{"a\nc", "x"}, "", reasonSearchAbsent},
		{"empty file", "", pairs{"", "x"}, "", reasonSearchAbsent},
		{"twice", "a\nb\na\n", pairs{"a", "x"}, "", reasonSearchRepeated},
		{"overlapping occurrences", "a\na\na\n", pairs{"a\na", "x"}, "", reasonSearchRepeated},
		{"hunks overlap", "a\nb\nc\n", pairs{"a\nb", "x", "b\nc", "y"}, "", reasonOverlap},
		{"same hunk twice", "a\n", pairs{"a", "x", "a", "y"}, "", reasonOverlap},
	}
	for _, c := range cases {
		var hunks []hunk
		for i := 0; i < len(c.hunks); i += 2 {
			h := hunk{search: strings.Split(c.hunks[i], "\n")}
			if c.hunks[i+1] != "" {
				h.replace = strings.Split(c.hunks[i+1], "\n")
			}
			hunks = append(hunks, h)
		}
		got, rejection := editContent(c.content, hunks)
		reason := ""
		if rejection != nil {
			reason = rejection.Reason
		}
		if string(got) != c.want || reason != c.reason {
			t.Errorf("%s: got %q %q, want %q %q", c.name, got, reason, c.want, c.reason)
		}
	}
}

// Every content and search over two letters, checked against a direct search.
func TestFindAgreesWithDirectSearch(t *testing.T) {
	var words [][]string
	words = append(words, nil)
	for i := 0; len(words[i]) < 7; i++ {
		for _, letter := range []string{"a", "b"} {
			words = append(words, append(append([]string{}, words[i]...), letter))
		}
	}
	for _, content := range words {
		doc := newDocument(string(joinLines(content)))
		for _, search := range words[1:31] {
			var at []int
			for i := 0; i+len(search) <= len(content); i++ {
				if strings.Join(content[i:i+len(search)], "") == strings.Join(search, "") {
					at = append(at, i)
				}
			}
			start, reason := doc.find(search)
			want := map[int]string{0: reasonSearchAbsent, 1: ""}
			expected, ok := want[len(at)]
			if !ok {
				expected = reasonSearchRepeated
			}
			if reason != expected || len(at) == 1 && start != at[0] {
				t.Fatalf("find %v in %v: %d %q, occurrences %v", search, content, start, reason, at)
			}
		}
	}
}
