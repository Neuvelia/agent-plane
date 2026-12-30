//go:build windows

package worktree

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

// DefaultRootLeaf is the last element of the default worktree root. It is
// short because it counts against the path limit (ADR-0082 section 3).
const DefaultRootLeaf = "wt"

// maxPathUnits is MAX_PATH without its terminating NUL. The runtime cannot
// know whether a child tool handles longer paths, so none may be needed.
const maxPathUnits = windows.MAX_PATH - 1

func directoryName(runID, nodeRunID string) string { return shortDirectoryName(runID, nodeRunID) }

// createRoot creates root owned by the current user, with a protected ACL for
// that user, SYSTEM and Administrators only. The owner is explicit because an
// elevated process would otherwise create it owned by Administrators.
func createRoot(root string) error {
	if err := os.MkdirAll(filepath.Dir(root), 0o700); err != nil {
		return err
	}
	if err := makePrivateRoot(root); err != nil && !errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		return err
	}
	return nil
}

// makePrivateRoot preserves the already-exists error so probe cleanup never
// records a directory created by another process.
func makePrivateRoot(root string) error {
	user, err := currentUser()
	if err != nil {
		return err
	}
	descriptor, err := windows.SecurityDescriptorFromString(fmt.Sprintf("O:%[1]sD:P(A;OICI;FA;;;%[1]s)(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)", user))
	if err != nil {
		return err
	}
	name, err := windows.UTF16PtrFromString(root)
	if err != nil {
		return err
	}
	attributes := windows.SecurityAttributes{SecurityDescriptor: descriptor}
	attributes.Length = uint32(unsafe.Sizeof(attributes))
	return windows.CreateDirectory(name, &attributes)
}

// verifyPrivate refuses a root that another user owns or that its ACL opens to
// anyone but the current user, SYSTEM and Administrators.
func verifyPrivate(root string, _ os.FileInfo) error {
	user, err := currentUser()
	if err != nil {
		return fail(CodeWorktreeRoot, "cannot identify the current user", err)
	}
	descriptor, err := windows.GetNamedSecurityInfo(root, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return fail(CodeWorktreeRoot, "cannot read the permissions of the worktree root", err)
	}
	owner, _, err := descriptor.Owner()
	if err != nil || owner == nil {
		return fail(CodeWorktreeRoot, "cannot read the owner of the worktree root", err)
	}
	if !owner.Equals(user) {
		return fail(CodeWorktreeRoot, fmt.Sprintf("the worktree root is owned by %s, not by the current user; choose a new directory with --worktree-root", accountName(owner)), nil)
	}
	acl, _, err := descriptor.DACL()
	if err != nil {
		return fail(CodeWorktreeRoot, "cannot read the access list of the worktree root", err)
	}
	return verifyAccessList(acl, user)
}

func verifyAccessList(acl *windows.ACL, user *windows.SID) error {
	if acl == nil {
		return fail(CodeWorktreeRoot, "the worktree root has no access list, so every user can access it; choose a new directory with --worktree-root", nil)
	}
	for i := uint32(0); i < uint32(acl.AceCount); i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(acl, i, &ace); err != nil {
			return fail(CodeWorktreeRoot, "cannot read the access list of the worktree root", err)
		}
		switch ace.Header.AceType {
		case windows.ACCESS_DENIED_ACE_TYPE: // only narrows access
		case windows.ACCESS_ALLOWED_ACE_TYPE:
			sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
			if !sid.Equals(user) && !sid.IsWellKnown(windows.WinLocalSystemSid) && !sid.IsWellKnown(windows.WinBuiltinAdministratorsSid) {
				return fail(CodeWorktreeRoot, fmt.Sprintf("the worktree root is accessible to %s; remove that permission or choose a new directory with --worktree-root", accountName(sid)), nil)
			}
		default:
			return fail(CodeWorktreeRoot, "the worktree root has an access rule of an unsupported kind; choose a new directory with --worktree-root", nil)
		}
	}
	return nil
}

func currentUser() (*windows.SID, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, err
	}
	return user.User.Sid, nil
}

// accountName is the account of sid for a message, or the SID itself when
// Windows cannot name it.
func accountName(sid *windows.SID) string {
	account, domain, _, err := sid.LookupAccount("")
	if err != nil {
		return sid.String()
	}
	if domain == "" {
		return account
	}
	return domain + `\` + account
}
