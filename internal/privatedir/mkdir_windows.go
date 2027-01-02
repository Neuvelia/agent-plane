//go:build windows

package privatedir

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Mkdir creates path, private to the current user, and fails when it exists.
// The current user owns it, and its protected access list names only that user,
// SYSTEM and Administrators; what is created in it inherits that list. The
// directory is created with the list, so it is never open to others. The owner is
// explicit because an elevated process would otherwise create it owned by
// Administrators.
func Mkdir(path string) error {
	if err := createPrivate(path); err != nil {
		return &os.PathError{Op: "mkdir", Path: path, Err: err}
	}
	return nil
}

func createPrivate(path string) error {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return err
	}
	descriptor, err := windows.SecurityDescriptorFromString(fmt.Sprintf("O:%[1]sD:P(A;OICI;FA;;;%[1]s)(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)", user.User.Sid))
	if err != nil {
		return err
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	attributes := windows.SecurityAttributes{SecurityDescriptor: descriptor}
	attributes.Length = uint32(unsafe.Sizeof(attributes))
	return withOwnerHint(windows.CreateDirectory(name, &attributes))
}

// withOwnerHint adds the way out when the file system refuses the current user
// as owner, as a file server can that does not know the account. The directory
// is never created without its list instead.
func withOwnerHint(err error) error {
	if !errors.Is(err, windows.ERROR_INVALID_OWNER) {
		return err
	}
	return fmt.Errorf("%w (the file server may not know your account; create this directory yourself, readable only by you, and try again)", err)
}

// MkdirAll creates path as Mkdir does. Missing parents are ordinary directories
// that inherit their access list. A directory that exists, or that another
// process creates meanwhile, is left unchanged, also behind a link.
func MkdirAll(path string) error {
	if isDir(path) {
		return nil
	}
	// Clean first: the Dir of a path that ends in a separator is the path itself,
	// which would then be created without the private list.
	if err := os.MkdirAll(filepath.Dir(filepath.Clean(path)), mode); err != nil {
		return err
	}
	if err := Mkdir(path); err != nil && !isDir(path) {
		return err
	}
	return nil
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}
