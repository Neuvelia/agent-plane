//go:build windows

package worktree

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

func userSID(t *testing.T) *windows.SID {
	t.Helper()
	user, err := currentUser()
	if err != nil {
		t.Fatal(err)
	}
	return user
}

// setSecurity gives an existing directory exactly the owner and ACL of sddl.
func setSecurity(t *testing.T, path, sddl string) {
	t.Helper()
	descriptor, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		t.Fatal(err)
	}
	owner, _, err := descriptor.Owner()
	if err != nil {
		t.Fatal(err)
	}
	acl, _, err := descriptor.DACL()
	if err != nil {
		t.Fatal(err)
	}
	parts := windows.SECURITY_INFORMATION(windows.OWNER_SECURITY_INFORMATION | windows.DACL_SECURITY_INFORMATION | windows.PROTECTED_DACL_SECURITY_INFORMATION)
	if err := windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, parts, owner, nil, acl, nil); err != nil {
		t.Fatal(err)
	}
}

func TestNewManagerCreatesAPrivateWindowsRoot(t *testing.T) {
	root := filepath.Join(canonical(t, t.TempDir()), "a", "b", "wt")
	if _, err := NewManager(root); err != nil {
		t.Fatal(err)
	}
	descriptor, err := windows.GetNamedSecurityInfo(root, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	if owner, _, err := descriptor.Owner(); err != nil || !owner.Equals(userSID(t)) {
		t.Fatalf("owner %v, %v", owner, err)
	}
	if control, _, err := descriptor.Control(); err != nil || control&windows.SE_DACL_PROTECTED == 0 {
		t.Fatalf("the access list must not inherit: %v, %v", control, err)
	}
	if acl, _, err := descriptor.DACL(); err != nil || acl.AceCount != 3 {
		t.Fatalf("access list %+v, %v", acl, err)
	}
	if _, err := NewManager(root); err != nil {
		t.Fatalf("a root this package created is accepted again: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "f"), nil, 0o600); err != nil {
		t.Fatalf("the user must be able to write below the root: %v", err)
	}
}

func TestNewManagerVerifiesOwnerAndAccessListOfAnExistingRoot(t *testing.T) {
	user := userSID(t).String()
	const allow = "(A;OICI;FA;;;%s)"
	private := "D:P" + fmt.Sprintf(allow, user) + fmt.Sprintf(allow, "SY") + fmt.Sprintf(allow, "BA")
	for _, tc := range []struct{ name, sddl, refusal string }{
		{"private", "O:" + user + private, ""},
		{"user only", "O:" + user + "D:P" + fmt.Sprintf(allow, user), ""},
		{"a deny rule narrows", "O:" + user + "D:P(D;OICI;FW;;;BG)" + strings.TrimPrefix(private, "D:P"), ""},
		{"Everyone can read", "O:" + user + private + "(A;OICI;FR;;;WD)", "accessible to"},
		{"Users can write", "O:" + user + private + "(A;OICI;FW;;;BU)", "accessible to"},
		{"Authenticated Users, children only", "O:" + user + private + "(A;OICIIO;FA;;;AU)", "accessible to"},
		{"an unknown account", "O:" + user + private + "(A;OICI;FA;;;S-1-5-21-1-2-3-4567)", "S-1-5-21-1-2-3-4567"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := filepath.Join(canonical(t, t.TempDir()), "wt")
			if err := os.Mkdir(root, 0o700); err != nil {
				t.Fatal(err)
			}
			setSecurity(t, root, tc.sddl)
			_, err := NewManager(root)
			if tc.refusal == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if refused := wantCode(t, err, CodeWorktreeRoot); !strings.Contains(refused.Message, tc.refusal) {
				t.Fatalf("message %q does not mention %q", refused.Message, tc.refusal)
			}
		})
	}
	wantCode(t, verifyAccessList(nil, userSID(t)), CodeWorktreeRoot)
}

func TestNewManagerRefusesAWindowsRootOfAnotherOwner(t *testing.T) {
	root := filepath.Join(canonical(t, t.TempDir()), "wt")
	if err := os.Mkdir(root, 0o700); err != nil {
		t.Fatal(err)
	}
	administrators, err := windows.CreateWellKnownSid(windows.WinBuiltinAdministratorsSid)
	if err != nil {
		t.Fatal(err)
	}
	if err := windows.SetNamedSecurityInfo(root, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION, administrators, nil, nil, nil); err != nil {
		t.Skipf("only an elevated process can hand a directory to Administrators: %v", err)
	}
	_, err = NewManager(root)
	if refused := wantCode(t, err, CodeWorktreeRoot); !strings.Contains(refused.Message, "owned by") {
		t.Fatalf("message %q", refused.Message)
	}
}

func TestNewManagerRefusesAWindowsRootThatIsALinkOrAFile(t *testing.T) {
	dir := canonical(t, t.TempDir())
	target := filepath.Join(dir, "target")
	if _, err := NewManager(target); err != nil {
		t.Fatal(err)
	}
	link, file := filepath.Join(dir, "link"), filepath.Join(dir, "file")
	makeJunction(t, link, target)
	writeFile(t, file, "x")
	for _, root := range []string{link, file} {
		_, err := NewManager(root)
		wantCode(t, err, CodeWorktreeRoot)
	}
}

func TestPreflightRefusesATreeThatDoesNotFitBelowTheRoot(t *testing.T) {
	src := newSource(t)
	writeFile(t, filepath.Join(src, strings.Repeat("d", 40), strings.Repeat("f", 40)+".txt"), "x\n")
	gitIn(t, src, "add", ".")
	gitIn(t, src, "commit", "-q", "-m", "long")
	parent := filepath.Dir(src)
	var refused *Error
	if _, err := Preflight(context.Background(), src, filepath.Join(parent, "wt")); asWorktreeError(err, &refused) && refused.Code != CodePathTooLong {
		t.Fatal(err)
	} else if err != nil {
		t.Skipf("the temporary directory itself is too long: %v", err)
	}
	_, err := Preflight(context.Background(), src, filepath.Join(parent, strings.Repeat("r", 200)))
	wantCode(t, err, CodePathTooLong)
}

func TestPreflightChecksTreeLengthBeforeDirtyStatusAndDrivers(t *testing.T) {
	src := newSource(t)
	root := filepath.Join(filepath.Dir(src), strings.Repeat("r", 230))
	writeFile(t, filepath.Join(src, "a.txt"), "changed\n")
	_, err := Preflight(t.Context(), src, root)
	wantCode(t, err, CodePathTooLong)
	gitIn(t, src, "config", "filter.example.clean", "cat")
	_, err = Preflight(t.Context(), src, root)
	wantCode(t, err, CodePathTooLong)
}
