package edit

import (
	"bytes"
	"fmt"
	"hash/maphash"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

var utf8BOM = []byte("\xef\xbb\xbf")

// encode writes the tree with two-space indentation, then puts back what the
// encoder drops or changes and is not part of the tree: blank lines above keys,
// a byte order mark and CRLF line endings. orig is the file the tree came from;
// renames maps old element paths to new ones so a renamed key keeps its blank line.
func encode(orig []byte, root *yaml.Node, renames [][2]string) ([]byte, error) {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(root); err != nil {
		return nil, fmt.Errorf("encode graph: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("encode graph: %w", err)
	}
	out := restoreBlankLines(orig, buf.Bytes(), renames)
	return restoreEnvelope(orig, out), nil
}

func restoreEnvelope(orig, out []byte) []byte {
	if bytes.Contains(orig, []byte("\r\n")) {
		out = bytes.ReplaceAll(out, []byte("\n"), []byte("\r\n"))
	}
	if bytes.HasPrefix(orig, utf8BOM) && !bytes.HasPrefix(out, utf8BOM) {
		out = append(append([]byte{}, utf8BOM...), out...)
	}
	return out
}

// restoreBlankLines re-inserts a blank line above every key or sequence item that
// had one in the original (looking above the comment block directly over it),
// matching elements by path. Elements that did not exist before get none.
func restoreBlankLines(orig, out []byte, renames [][2]string) []byte {
	seed := maphash.MakeSeed()
	want := blankAbove(seed, orig)
	if len(want) == 0 {
		return out
	}
	var doc yaml.Node
	if yaml.Unmarshal(out, &doc) != nil {
		return out
	}
	lines := strings.Split(string(out), "\n")
	insert := map[int]bool{}
	for _, line := range wantedLines(&doc, want, newPathWalk(seed, renames, nil)) {
		at := line - 1 // 0-based index of the key line
		for at > 0 && strings.HasPrefix(strings.TrimSpace(lines[at-1]), "#") {
			at--
		}
		if at > 0 && strings.TrimSpace(lines[at-1]) != "" {
			insert[at] = true // a set: several keys can share a line
		}
	}
	// One pass: inserting into the slice line by line would copy the rest of
	// the file for every blank line.
	spaced := make([]string, 0, len(lines)+len(insert))
	for i, line := range lines {
		if insert[i] {
			spaced = append(spaced, "")
		}
		spaced = append(spaced, line)
	}
	return []byte(strings.Join(spaced, "\n"))
}

// wantedLines gives the line of each element of root whose path is wanted, as
// it is or under its old name if a rename moved it. Of two elements with one
// path, the later one counts.
func wantedLines(root *yaml.Node, want map[uint64]bool, w *pathWalk) map[uint64]int {
	out := map[uint64]int{}
	w.visit = func(sum uint64, before []uint64, line int) {
		if want[sum] || slices.ContainsFunc(before, func(old uint64) bool { return want[old] }) {
			out[sum] = line
		}
	}
	w.elements(root)
	return out
}

// blankAbove returns the paths of the elements of src with a blank line above.
func blankAbove(seed maphash.Seed, src []byte) map[uint64]bool {
	var doc yaml.Node
	out := map[uint64]bool{}
	if yaml.Unmarshal(src, &doc) != nil {
		return out
	}
	lineByPath := map[uint64]int{}
	newPathWalk(seed, nil, func(sum uint64, _ []uint64, line int) { lineByPath[sum] = line }).elements(&doc)
	lines := strings.Split(string(src), "\n")
	for sum, line := range lineByPath {
		at := line - 1
		for at > 0 && strings.HasPrefix(strings.TrimSpace(lines[at-1]), "#") {
			at--
		}
		if at > 0 && strings.TrimSpace(lines[at-1]) == "" {
			out[sum] = true
		}
	}
	return out
}
