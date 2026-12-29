package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/Neuvelia/tarmind/internal/canonpath"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

// The store of a resumable run lies outside the workspace of every Agent node
// that works in the shared workspace (ADR-0070, amendment 2026-12-26): a resume
// trusts what the store holds, so the store is kept where those nodes do not
// work. Shell nodes run with the user's rights and are not covered.

// storeInWorkspaceCode is the reason code of `run` and POST /runs.
const storeInWorkspaceCode = "store_in_workspace"

// storeConflict is a store directory that Agent nodes work in.
type storeConflict struct {
	nodes []string
	// outside is a directory that no Agent node of the graph works in.
	outside string
}

// findStoreConflict returns nil when no Agent node without isolation has a
// workspace that is storeDir or holds it.
func findStoreConflict(storeDir string, def *graph.Definition) *storeConflict {
	chain := pathChain(storeDir)
	conflict := &storeConflict{}
	var held []string
	for _, id := range agentNodeIDs(def) {
		node := def.Nodes[id]
		workspace, _ := node.Config["workspace"].(string)
		if node.Config["isolation"] == "worktree" || !holds(workspace, chain) {
			continue
		}
		conflict.nodes = append(conflict.nodes, id)
		held = append(held, workspace)
	}
	if len(conflict.nodes) == 0 {
		return nil
	}
	conflict.outside = storeOutside(held)
	return conflict
}

// message states the rule and names a directory that satisfies it.
func (c storeConflict) message() string {
	quoted := make([]string, len(c.nodes))
	for i, id := range c.nodes {
		quoted[i] = strconv.Quote(id)
	}
	return "the store of a resumable run must lie outside the workspace of every Agent node that works in the shared workspace (nodes " +
		strings.Join(quoted, ", ") + "); use a store directory outside it, for example --store-dir " + shellQuote(c.outside)
}

// pathChain describes every directory that leads to dir: those the system goes
// through when it opens the path, and those above the place it resolves to. A
// part that does not exist yet is left out. Files are compared by identity,
// which covers letter case too.
func pathChain(dir string) []os.FileInfo {
	spelled := dir
	if !filepath.IsAbs(spelled) {
		if cwd, err := os.Getwd(); err == nil {
			spelled = cwd + string(filepath.Separator) + spelled
		}
	}
	chain, end := followedChain(spelled)
	cleaned, _ := followedChain(filepath.Clean(spelled))
	return slices.Concat(chain, cleaned, resolvedChain(end))
}

// maxLinks is above the number of links every supported system follows in one
// path, so a path with more of them cannot be opened.
const maxLinks = 255

// followedChain walks an absolute path element by element and follows each link
// one hop at a time, so that a link reached through another link counts where it
// lies: whoever works there can point it elsewhere. It also returns where the
// path leads.
func followedChain(path string) ([]os.FileInfo, string) {
	at, rest := enterPath("", path)
	chain := appendDirectory(nil, at)
	for links := 0; len(rest) > 0; {
		// at is free of links, so joining ".." to it gives its real parent.
		next := filepath.Join(at, rest[0])
		rest = rest[1:]
		if target, err := os.Readlink(next); err == nil && links < maxLinks {
			links++
			var elements []string
			at, elements = enterPath(at, target)
			rest = slices.Concat(elements, rest)
		} else {
			at = next
		}
		chain = appendDirectory(chain, at)
	}
	return chain, at
}

// enterPath returns the directory that path, read in directory at, starts from
// and the elements that follow. ".." is kept: after a link it is not the
// directory the link lies in.
func enterPath(at, path string) (string, []string) {
	volume := filepath.VolumeName(path)
	rest := path[len(volume):]
	switch {
	case volume != "":
		at = volume + string(filepath.Separator)
	case strings.IndexFunc(rest, isSeparator) == 0:
		at = filepath.VolumeName(at) + string(filepath.Separator)
	}
	return at, strings.FieldsFunc(rest, isSeparator)
}

func isSeparator(r rune) bool { return r < utf8.RuneSelf && os.IsPathSeparator(uint8(r)) }

func appendDirectory(chain []os.FileInfo, path string) []os.FileInfo {
	if info, err := os.Stat(path); err == nil {
		return append(chain, info)
	}
	return chain
}

// resolvedChain describes the directories above the canonical form of path, or
// of the deepest part of it that exists. It adds what is not a link: on Windows
// a substituted drive stands for a directory.
func resolvedChain(path string) []os.FileInfo {
	real, err := canonpath.Resolve(path)
	for err != nil {
		parent := filepath.Dir(path)
		if parent == path {
			return nil
		}
		path = parent
		real, err = canonpath.Resolve(path)
	}
	chain := appendDirectory(nil, real)
	for parent := filepath.Dir(real); parent != real; parent = filepath.Dir(real) {
		real = parent
		chain = appendDirectory(chain, real)
	}
	return chain
}

// holds reports that workspace is one of the directories of chain. A workspace
// that does not exist holds nothing: no node can work in it.
func holds(workspace string, chain []os.FileInfo) bool {
	info, err := os.Stat(workspace)
	if workspace == "" || err != nil {
		return false
	}
	for _, directory := range chain {
		if os.SameFile(info, directory) {
			return true
		}
	}
	return false
}

// storeOutside suggests a directory none of workspaces holds: one in the user's
// configuration directory, else one next to the first workspace.
func storeOutside(workspaces []string) string {
	sibling := fmt.Sprintf("%s-tarmind-runs", filepath.Clean(workspaces[0]))
	config, err := os.UserConfigDir()
	if err != nil {
		return sibling
	}
	candidate := filepath.Join(config, "tarmind", "runs")
	chain := pathChain(candidate)
	for _, workspace := range workspaces {
		if holds(workspace, chain) {
			return sibling
		}
	}
	return candidate
}
