//go:build windows

package store

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func security(t *testing.T, path string) *windows.SECURITY_DESCRIPTOR {
	t.Helper()
	descriptor, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	return descriptor
}

func currentUser(t *testing.T) *windows.SID {
	t.Helper()
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	return user.User.Sid
}

func isProtected(t *testing.T, path string) bool {
	t.Helper()
	control, _, err := security(t, path).Control()
	if err != nil {
		t.Fatal(err)
	}
	return control&windows.SE_DACL_PROTECTED != 0
}

// requireOnlyPrivateAccess fails unless the access list of path gives full
// control to the current user, SYSTEM and Administrators and names nobody else.
func requireOnlyPrivateAccess(t *testing.T, path string) {
	t.Helper()
	descriptor := security(t, path)
	acl, _, err := descriptor.DACL()
	if err != nil || acl == nil {
		t.Fatalf("%s: access list %v, %v", path, acl, err)
	}
	var got []string
	for i := range uint32(acl.AceCount) {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(acl, i, &ace); err != nil {
			t.Fatal(err)
		}
		const fullControl = windows.STANDARD_RIGHTS_REQUIRED | windows.SYNCHRONIZE | 0x1FF
		if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE || ace.Mask != fullControl {
			t.Errorf("%s: unexpected rule in %s", path, descriptor)
		}
		got = append(got, (*windows.SID)(unsafe.Pointer(&ace.SidStart)).String())
	}
	want := []string{currentUser(t).String(), "S-1-5-18", "S-1-5-32-544"}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("%s is accessible to %v, want %v", path, got, want)
	}
}

func TestWindowsNewStoreIsPrivate(t *testing.T) {
	for name, create := range map[string]func(Store) error{
		"check": Store.Check,
		"write": func(s Store) error { write(t, s, runA, started(runA, time.Now().UTC())); return nil },
	} {
		t.Run(name, func(t *testing.T) {
			parent := filepath.Join(t.TempDir(), "new", "parent")
			dir := filepath.Join(parent, "runs")
			// As typed: a separator at the end must not change who can read it.
			if err := create(Store{Dir: dir + `\`}); err != nil {
				t.Fatal(err)
			}
			if owner, _, err := security(t, dir).Owner(); err != nil || !owner.Equals(currentUser(t)) {
				t.Errorf("owner %v, %v", owner, err)
			}
			if !isProtected(t, dir) {
				t.Error("the store inherits rules of its parent")
			}
			if isProtected(t, parent) {
				t.Error("a created parent must keep inheriting")
			}
			requireOnlyPrivateAccess(t, dir)
			write(t, Store{Dir: dir}, runB, started(runB, time.Now().UTC()))
			for _, path := range []string{formatFile, runB, filepath.Join(runB, eventsFile), filepath.Join(runB, graphFile)} {
				requireOnlyPrivateAccess(t, filepath.Join(dir, path))
			}
		})
	}
}

func TestWindowsExistingStoreKeepsItsAccessList(t *testing.T) {
	for _, throughJunction := range []bool{false, true} {
		name := "directory"
		if throughJunction {
			name = "junction"
		}
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			existing, dir := filepath.Join(root, "history"), filepath.Join(root, "history")
			if err := os.Mkdir(existing, 0o700); err != nil {
				t.Fatal(err)
			}
			letUsersRead(t, existing)
			if throughJunction {
				dir = filepath.Join(root, "link")
				if out, err := exec.Command("cmd", "/c", "mklink", "/J", dir, existing).CombinedOutput(); err != nil {
					t.Fatalf("cannot create a junction: %v %s", err, out)
				}
				t.Cleanup(func() { _ = os.Remove(dir) }) // removes the junction only
			}
			before := security(t, existing).String()
			s := Store{Dir: dir}
			if err := s.Check(); err != nil {
				t.Fatal(err)
			}
			write(t, s, runA, started(runA, time.Now().UTC()))
			if after := security(t, existing).String(); after != before {
				t.Errorf("access list changed from %s to %s", before, after)
			}
		})
	}
}

// letUsersRead adds to dir what a new store would never have: a rule for every
// user of the computer.
func letUsersRead(t *testing.T, dir string) {
	t.Helper()
	descriptor, err := windows.SecurityDescriptorFromString("D:P(A;OICI;FA;;;" + currentUser(t).String() + ")(A;OICI;FR;;;BU)")
	if err != nil {
		t.Fatal(err)
	}
	acl, _, err := descriptor.DACL()
	if err != nil {
		t.Fatal(err)
	}
	parts := windows.SECURITY_INFORMATION(windows.DACL_SECURITY_INFORMATION | windows.PROTECTED_DACL_SECURITY_INFORMATION)
	if err := windows.SetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT, parts, nil, nil, acl, nil); err != nil {
		t.Fatal(err)
	}
}
