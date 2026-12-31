//go:build windows

package store

import (
	"errors"

	"golang.org/x/sys/windows"
)

// transientReplaceError reports whether a failed rename onto an existing file,
// or a failed read of it, can succeed a moment later. Windows answers
// ERROR_ACCESS_DENIED or ERROR_SHARING_VIOLATION while another writer is
// replacing the same target or a reader still holds it open.
func transientReplaceError(err error) bool {
	return errors.Is(err, windows.ERROR_ACCESS_DENIED) || errors.Is(err, windows.ERROR_SHARING_VIOLATION)
}
