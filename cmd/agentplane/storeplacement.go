package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	"agentplane/internal/canonpath"
	"agentplane/internal/domain/graph"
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

// pathChain describes dir and every directory above it, twice: as the path is
// spelled, so that a link inside a workspace counts, and as it resolves, so
// that a link into a workspace counts. A part that does not exist yet is left
// out. Files are compared by identity, which covers letter case too.
func pathChain(dir string) []os.FileInfo {
	spelled := dir
	if !filepath.IsAbs(spelled) {
		if cwd, err := os.Getwd(); err == nil {
			spelled = cwd + string(filepath.Separator) + spelled
		}
	}
	var chain []os.FileInfo
	resolved := false
	for _, start := range []string{spelled, filepath.Clean(spelled)} {
		for path := start; path != ""; path = parentAsSpelled(path) {
			info, err := os.Stat(path)
			if err != nil {
				continue
			}
			chain = append(chain, info)
			if !resolved {
				chain, resolved = append(chain, resolvedChain(path)...), true
			}
		}
	}
	return chain
}

// parentAsSpelled drops the last element without cleaning the rest, so that
// ".." after a link keeps its meaning. It returns "" above the root.
func parentAsSpelled(path string) string {
	parent, _ := filepath.Split(strings.TrimRightFunc(path, isSeparator))
	if parent == path {
		return ""
	}
	return parent
}

func isSeparator(r rune) bool { return r < utf8.RuneSelf && os.IsPathSeparator(uint8(r)) }

func resolvedChain(path string) []os.FileInfo {
	real, err := canonpath.Resolve(path)
	if err != nil {
		return nil
	}
	var chain []os.FileInfo
	for {
		if info, err := os.Stat(real); err == nil {
			chain = append(chain, info)
		}
		if parent := filepath.Dir(real); parent != real {
			real = parent
			continue
		}
		return chain
	}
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
	sibling := fmt.Sprintf("%s-agentplane-runs", filepath.Clean(workspaces[0]))
	config, err := os.UserConfigDir()
	if err != nil {
		return sibling
	}
	candidate := filepath.Join(config, "agentplane", "runs")
	chain := pathChain(candidate)
	for _, workspace := range workspaces {
		if holds(workspace, chain) {
			return sibling
		}
	}
	return candidate
}
