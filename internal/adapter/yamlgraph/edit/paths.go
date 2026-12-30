package edit

import (
	"hash/maphash"
	"strconv"

	"go.yaml.in/yaml/v3"
)

// elementPath is the path of a mapping key or sequence item (`nodes.left`,
// `edges[0]`), held as a hash of its text so that memory does not grow with
// the length of the path. Equal texts give equal sums under one seed.
type elementPath struct {
	hash  maphash.Hash // copied by value to extend a path
	empty bool         // no text yet, so the next key takes no dot
}

// renameRule maps the path an element has now back to the one it had before.
type renameRule struct {
	now    uint64
	before maphash.Hash
}

// pathWalk visits every element of a tree with the sums of its path and of the
// paths it had before a rename.
type pathWalk struct {
	seed    maphash.Seed
	renames []renameRule
	visit   func(sum uint64, before []uint64, line int)
}

// newPathWalk prepares a walk. renames lists old and new element paths.
func newPathWalk(seed maphash.Seed, renames [][2]string, visit func(uint64, []uint64, int)) *pathWalk {
	w := &pathWalk{seed: seed, visit: visit}
	for _, r := range renames {
		old := w.root()
		old.hash.WriteString(r[0])
		w.renames = append(w.renames, renameRule{now: maphash.String(seed, r[1]), before: old.hash})
	}
	return w
}

func (w *pathWalk) root() elementPath {
	p := elementPath{empty: true}
	p.hash.SetSeed(w.seed)
	return p
}

// position is an element path together with its forms from before the renames.
type position struct {
	path   elementPath
	before []maphash.Hash
}

// extend appends text to p. An old form starts where the path so far is a
// renamed path and the text goes on with "." or "[": a prefix of the text, so
// the boundary may lie inside a key that itself contains one of those.
func (w *pathWalk) extend(p position, text string) position {
	out := position{path: p.path, before: append([]maphash.Hash(nil), p.before...)}
	done := 0
	for i := 0; i < len(text) && len(w.renames) > 0; i++ {
		if text[i] != '.' && text[i] != '[' {
			continue
		}
		out.write(text[done:i])
		done = i
		sum := out.path.hash.Sum64()
		for _, r := range w.renames {
			if r.now == sum {
				out.before = append(out.before, r.before)
			}
		}
	}
	out.write(text[done:])
	return out
}

func (p *position) write(text string) {
	if text == "" {
		return
	}
	p.path.empty = false
	p.path.hash.WriteString(text)
	for i := range p.before {
		p.before[i].WriteString(text)
	}
}

// report visits the element at p, with the sums of the old forms of its path.
func (w *pathWalk) report(p position, line int) {
	sum := p.path.hash.Sum64()
	var before []uint64
	for _, r := range w.renames {
		if r.now == sum {
			before = append(before, r.before.Sum64())
		}
	}
	for i := range p.before {
		before = append(before, p.before[i].Sum64())
	}
	w.visit(sum, before, line)
}

func (w *pathWalk) walk(n *yaml.Node, p position) {
	switch n.Kind {
	case yaml.DocumentNode:
		for _, c := range n.Content {
			w.walk(c, p)
		}
	case yaml.MappingNode:
		for i := 0; i+1 < len(n.Content); i += 2 {
			key := p
			if !p.path.empty {
				key = w.extend(p, ".")
			}
			key = w.extend(key, n.Content[i].Value)
			w.report(key, n.Content[i].Line)
			w.walk(n.Content[i+1], key)
		}
	case yaml.SequenceNode:
		for i, c := range n.Content {
			item := w.extend(p, "["+strconv.Itoa(i)+"]")
			w.report(item, c.Line)
			w.walk(c, item)
		}
	}
}

// elements walks every element of root.
func (w *pathWalk) elements(root *yaml.Node) {
	w.walk(root, position{path: w.root()})
}
