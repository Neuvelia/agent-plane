package model

import (
	"reflect"
	"strings"
	"testing"
)

// render writes blocks in the canonical form of the grammar.
func render(blocks []block) string {
	var out strings.Builder
	lines := func(all []string) {
		for _, line := range all {
			out.WriteString(line + "\n")
		}
	}
	for _, b := range blocks {
		if b.create {
			out.WriteString(fileHeader + b.path + headerSuffix + "\n")
			lines(b.content)
		} else {
			out.WriteString(editHeader + b.path + headerSuffix + "\n")
		}
		for _, h := range b.hunks {
			out.WriteString(searchMarker + "\n")
			lines(h.search)
			out.WriteString(separator + "\n")
			lines(h.replace)
			out.WriteString(replaceMarker + "\n")
		}
		out.WriteString(endMarker + "\n")
	}
	return out.String()
}

func withoutLines(blocks []block) []block {
	for i := range blocks {
		blocks[i].line = 0
		for j := range blocks[i].hunks {
			blocks[i].hunks[j].line = 0
		}
	}
	return blocks
}

func FuzzParse(f *testing.F) {
	f.Add(edit("a/b.go", "x\n", "y\n", "z\n", ""))
	f.Add(create("new.txt", "hello\n\nworld\n"))
	f.Add("\n" + edit("a", "x\n", "y\n") + " \n" + create("b", ""))
	f.Add("```\n=== EDIT a ===\n")
	f.Add("=== FILE a ===\n=======\n=== END ===")
	f.Fuzz(func(t *testing.T, reply string) {
		blocks, rejection := parse(reply)
		if rejection != nil {
			if blocks != nil || rejection.Kind != KindFormat || rejection.Reason == "" {
				t.Fatalf("bad rejection: %v %v", blocks, rejection)
			}
			return
		}
		hunks := 0
		for _, b := range blocks {
			hunks += len(b.hunks)
		}
		if len(blocks) == 0 || len(blocks) > MaxBlocks || hunks > MaxHunks {
			t.Fatalf("out of bounds: %d blocks, %d hunks", len(blocks), hunks)
		}
		canonical := render(blocks)
		if len(canonical) > MaxReplyBytes {
			return // the final newline can push a reply at the limit over it
		}
		again, rejection := parse(canonical)
		if rejection != nil {
			t.Fatalf("canonical form rejected: %v", rejection)
		}
		if !reflect.DeepEqual(withoutLines(again), withoutLines(blocks)) {
			t.Fatalf("round trip changed blocks: %#v != %#v", again, blocks)
		}
	})
}
