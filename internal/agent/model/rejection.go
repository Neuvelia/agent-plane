package model

import "fmt"

// Kind is the red Check Result kind a rejected reply maps to (ADR-0066
// decision 2).
type Kind string

const (
	// KindFormat marks a reply that cannot be parsed or cannot be applied to
	// the files it may edit.
	KindFormat Kind = "edit_format"
	// KindOutOfScope marks a reply naming a path it may not write.
	KindOutOfScope Kind = "edit_out_of_scope"
)

// Rejection says why a reply was refused with nothing written. It never carries
// file content or reply text, so it can enter feedback and the trace
// (F1.6b-AC7).
type Rejection struct {
	Kind Kind
	// Reason is one of the fixed reason texts of this package.
	Reason string
	// Block is the 1-based block number, or 0 when no single block is at fault.
	Block int
	// Line is the 1-based reply line, or 0 when no single line is at fault.
	Line int
	// Path is set only when it is one of the allowed paths.
	Path string
}

// FromWorkspace reports that the state of the workspace, not the reply, caused
// the rejection: no other reply could have edited that path. A caller can check
// for these states before it asks a model.
func (r *Rejection) FromWorkspace() bool {
	switch r.Reason {
	case reasonSymlink, reasonNotRegular, reasonNameAlias, reasonFileSize, reasonFileEncoding, reasonFileCRLF:
		return true
	}
	return false
}

// Error renders the fields of the rejection.
func (r *Rejection) Error() string {
	text := fmt.Sprintf("%s: %s", r.Kind, r.Reason)
	if r.Block > 0 {
		text += fmt.Sprintf(" (block %d)", r.Block)
	}
	if r.Line > 0 {
		text += fmt.Sprintf(" (reply line %d)", r.Line)
	}
	if r.Path != "" {
		text += fmt.Sprintf(" (path %q)", r.Path)
	}
	return text
}

// Fixed rejection reasons.
const (
	reasonReplySize      = "the reply is larger than the limit"
	reasonReplyEncoding  = "the reply is not valid UTF-8"
	reasonReplyCR        = "the reply contains a carriage return; only LF line endings are accepted"
	reasonNoBlock        = "the reply has no block"
	reasonOutsideText    = "text outside a block"
	reasonPathLength     = "the path is longer than the limit"
	reasonBlockCount     = "more blocks than the limit"
	reasonHunkCount      = "more hunks than the limit"
	reasonDuplicatePath  = "the path appears in more than one block"
	reasonUnclosed       = "the block is not closed"
	reasonNoHunk         = "the EDIT block has no hunk"
	reasonMarker         = "a marker is missing, repeated or out of place"
	reasonEmptySearch    = "the SEARCH text is empty"
	reasonNotAllowed     = "the path is not in allowed_paths"
	reasonPathConflict   = "block paths collide: one is a parent of another, or they differ only in case"
	reasonSymlink        = "a path component is a symbolic link or not a directory"
	reasonNotRegular     = "the path is not a regular file"
	reasonNameAlias      = "the file system knows the path under another spelling"
	reasonMissingFile    = "EDIT names a file that does not exist"
	reasonExistingFile   = "FILE names a file that already exists"
	reasonFileSize       = "the file is larger than the limit"
	reasonResultSize     = "the edited file would be larger than the limit"
	reasonFileEncoding   = "the file is not valid UTF-8"
	reasonFileCRLF       = "the file has CRLF line endings, which EDIT does not support"
	reasonSearchAbsent   = "the SEARCH text does not occur in the file"
	reasonSearchRepeated = "the SEARCH text occurs more than once in the file"
	reasonOverlap        = "two hunks overlap"
)
