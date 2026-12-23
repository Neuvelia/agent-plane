package model

import (
	"reflect"
	"strconv"
	"strings"
	"testing"
)

func TestParseReadsBlocksAndHunks(t *testing.T) {
	reply := "\n=== EDIT a/b.go ===\n<<<<<<< SEARCH\nx\n\n=======\n>>>>>>> REPLACE\n \t\n" +
		"<<<<<<< SEARCH\ny\n=======\nz\n>>>>>>> REPLACE\n\n=== END ===\n\n=== FILE c ===\n=======\n```\n=== END ==="
	got, rejection := parse(reply)
	if rejection != nil {
		t.Fatal(rejection)
	}
	want := []block{
		{path: "a/b.go", line: 2, hunks: []hunk{
			{search: []string{"x", ""}, line: 3},
			{search: []string{"y"}, replace: []string{"z"}, line: 9},
		}},
		{path: "c", create: true, content: []string{"=======", "```"}, line: 17},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("blocks = %#v\nwant %#v", got, want)
	}
}

func TestParseRejectsMalformedReplies(t *testing.T) {
	ok := edit("a", "x\n", "y\n")
	const head = "=== EDIT a ===\n<<<<<<< SEARCH\n"
	cases := []struct {
		name, reply, reason string
		block, line         int
	}{
		{"empty", "", reasonNoBlock, 0, 0},
		{"blank only", "\n \n", reasonNoBlock, 0, 0},
		{"prose before", "Here you go:\n" + ok, reasonOutsideText, 1, 1},
		{"prose after", ok + "Done.\n", reasonOutsideText, 2, 8},
		{"code fence", "```\n" + ok + "```\n", reasonOutsideText, 1, 1},
		{"header without suffix", "=== EDIT a\n=== END ===\n", reasonOutsideText, 1, 1},
		{"stray end", "=== END ===\n", reasonOutsideText, 1, 1},
		{"unclosed edit", head + "x\n=======\ny\n>>>>>>> REPLACE\n", reasonUnclosed, 1, 6},
		{"unclosed search", head + "x\n", reasonUnclosed, 1, 3},
		{"unclosed replace", head + "x\n=======\n", reasonUnclosed, 1, 4},
		{"unclosed file", "=== FILE a ===\nx\n", reasonUnclosed, 1, 2},
		{"file swallows next block", "=== FILE b ===\nx\n" + ok, reasonUnclosed, 1, 3},
		{"missing separator", head + "x\n>>>>>>> REPLACE\n=== END ===\n", reasonMarker, 1, 4},
		{"second separator", head + "x\n=======\ny\n=======\n>>>>>>> REPLACE\n=== END ===\n", reasonMarker, 1, 6},
		{"search inside search", head + "<<<<<<< SEARCH\n", reasonMarker, 1, 3},
		{"end inside hunk", head + "x\n=== END ===\n", reasonMarker, 1, 4},
		{"text between hunks", "=== EDIT a ===\nnote\n=== END ===\n", reasonMarker, 1, 2},
		{"separator with a space", head + "x\n=======\ny\n======= \n>>>>>>> REPLACE\n=== END ===\n", reasonMarker, 1, 6},
		{"search marker with a tab", head + "<<<<<<< SEARCH\t\n", reasonMarker, 1, 3},
		{"replace marker with a space", head + "x\n=======\ny\n>>>>>>> REPLACE \n", reasonMarker, 1, 6},
		{"end with a space in a hunk", head + "x\n=== END === \n", reasonMarker, 1, 4},
		{"end with a space in a file", "=== FILE a ===\nx\n=== END === \n=== END ===\n", reasonMarker, 1, 3},
		{"header with a space in a file", "=== FILE a ===\n=== FILE b === \n=== END ===\n", reasonUnclosed, 1, 2},
		{"header in search", head + "=== EDIT b ===\n", reasonMarker, 1, 3},
		{"header in replace", head + "x\n=======\n=== FILE b ===\n", reasonMarker, 1, 5},
		{"no hunk", "=== EDIT a ===\n=== END ===\n", reasonNoHunk, 1, 2},
		{"empty search", head + "=======\ny\n>>>>>>> REPLACE\n=== END ===\n", reasonEmptySearch, 1, 3},
		{"duplicate path", ok + create("a", ""), reasonDuplicatePath, 2, 8},
		{"carriage returns", strings.ReplaceAll(ok, "\n", "\r\n"), reasonReplyCR, 0, 0},
		{"not UTF-8", create("a", "\xff\n"), reasonReplyEncoding, 0, 0},
	}
	for _, c := range cases {
		blocks, rejection := parse(c.reply)
		if rejection == nil {
			t.Errorf("%s: accepted %v", c.name, blocks)
			continue
		}
		want := Rejection{Kind: KindFormat, Reason: c.reason, Block: c.block, Line: c.line}
		if *rejection != want {
			t.Errorf("%s: %+v, want %+v", c.name, *rejection, want)
		}
	}
}

func TestParseBounds(t *testing.T) {
	files := func(n int) string {
		var out strings.Builder
		for i := range n {
			out.WriteString(create("f"+strconv.Itoa(i), ""))
		}
		return out.String()
	}
	hunks := func(n int) string {
		return "=== EDIT a ===\n" + strings.Repeat("<<<<<<< SEARCH\nx\n=======\n>>>>>>> REPLACE\n", n) + "=== END ===\n"
	}
	sized := func(n int) string {
		frame := create("a", "\n")
		return create("a", strings.Repeat("x", n-len(frame))+"\n")
	}
	cases := []struct {
		name, at, over, reason string
	}{
		{"blocks", files(MaxBlocks), files(MaxBlocks + 1), reasonBlockCount},
		{"hunks", hunks(MaxHunks), hunks(MaxHunks + 1), reasonHunkCount},
		{"reply bytes", sized(MaxReplyBytes), sized(MaxReplyBytes + 1), reasonReplySize},
		{"path bytes", create(strings.Repeat("p", MaxPathBytes), ""), create(strings.Repeat("p", MaxPathBytes+1), ""), reasonPathLength},
	}
	for _, c := range cases {
		if _, rejection := parse(c.at); rejection != nil {
			t.Errorf("%s at the limit: %v", c.name, rejection)
		}
		if _, rejection := parse(c.over); rejection == nil || rejection.Reason != c.reason {
			t.Errorf("%s over the limit: %v", c.name, rejection)
		}
	}
}
