package model

import "slices"

// Result lists what an applied reply did.
type Result struct {
	// Changed holds, sorted, the paths whose content the reply changed or
	// created, for changed_files with provenance "reported". It is empty, not
	// nil, when nothing changed.
	Changed []string
	// Leftovers holds, sorted, temporary files of this call that could not be
	// removed although the reply was applied. They stay in the workspace, where
	// a Git-observed scope check would count them as out-of-scope changes.
	Leftovers []string
}

// Apply parses reply and writes its edits to files of the workspace directory
// that allowedPaths names exactly. A refused reply returns a *Rejection and
// writes nothing. Any other error is operational: a bad argument, a concurrent
// change or a file system failure, after which the writes were undone unless the
// error says otherwise. Operational errors hold absolute paths; a caller must
// not put their text into events.
//
// The order of checks, and so the kind of a reply that breaks several rules, is:
// grammar (edit_format), allowed_paths (edit_out_of_scope), collisions between
// block paths (edit_format), links and file types of every path
// (edit_out_of_scope), then file contents and hunks (edit_format). Within a
// step the first block wins.
//
// A crash between two renames leaves some files new and others old, plus
// temporary files named .agentplane-edit-*.tmp. Another process that changes a
// file or swaps a directory for a link between the last inspection of a path and
// its rename is not detected, so a write can then replace that change or land
// outside the workspace; the caller must not share the workspace with a hostile
// writer.
func Apply(dir string, allowedPaths []string, reply string) (Result, error) {
	return applyOn(osDisk(), dir, allowedPaths, reply)
}

func applyOn(d disk, dir string, allowedPaths []string, reply string) (Result, error) {
	w, err := openWorkspace(dir, allowedPaths)
	if err != nil {
		return Result{}, err
	}
	changes, err := w.prepareChanges(reply)
	if err != nil {
		return Result{}, err
	}
	t := &transaction{disk: d, workspace: w}
	if err := t.apply(changes); err != nil {
		return Result{}, err
	}
	result := Result{Changed: []string{}}
	for _, c := range changes {
		result.Changed = append(result.Changed, c.path)
	}
	for _, l := range t.leftovers {
		result.Leftovers = append(result.Leftovers, l.path)
	}
	slices.Sort(result.Leftovers)
	return result, nil
}

// prepareChanges validates the whole reply without writing.
func (w workspace) prepareChanges(reply string) ([]change, error) {
	blocks, rejection := parse(reply)
	if rejection != nil {
		return nil, rejection
	}
	if rejection := w.authorize(blocks); rejection != nil {
		return nil, rejection
	}
	states, rejection, err := w.inspect(blocks)
	if err != nil {
		return nil, err
	}
	if rejection != nil {
		return nil, rejection
	}
	changes, rejection := plan(blocks, states)
	if rejection != nil {
		return nil, rejection
	}
	return changes, nil
}
