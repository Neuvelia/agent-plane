package confine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

// credentialEntries is the fixed list of places below HOME whose files a
// command held to a CredentialLimit cannot read (F3.9f requirement 3,
// ADR-0068). Changing it amends that ADR.
var credentialEntries = []string{
	".ssh", ".gnupg", ".aws", ".azure", ".config/gcloud", ".kube", ".docker", ".netrc", ".npmrc", ".pypirc",
	".git-credentials", ".config/git/credentials", ".config/gh", ".terraform.d", ".vault-token",
	// Logins of AI agents.
	".codex", ".claude", ".claude.json", ".claude.json.backup", ".gemini", ".grok", ".copilot", ".cursor", ".config/cursor",
	".config/opencode", ".local/share/opencode",
	// Browser profiles.
	".mozilla", ".config/google-chrome", ".config/chromium", "snap/firefox/common/.mozilla", "snap/chromium/common/chromium",
	// Keyrings.
	".local/share/keyrings", ".password-store",
}

// maxLinks bounds the symbolic links one entry may lead through, as the kernel
// bounds them.
const maxLinks = 40

// place is a path that must stay unreadable, and the entry it comes from.
type place struct{ path, entry string }

// fileIdentity tells a file apart whatever name leads to it.
type fileIdentity struct{ device, inode uint64 }

// shield is the credential list of one HOME as it is at the start: the places
// that get no read rule.
type shield struct {
	home   string // resolved
	places []place
	// identities are those of the places, and of the directories on the way to
	// them, that exist: a rule for one of these files would open a place, by
	// whatever name it is found.
	identities map[fileIdentity]bool
	proofs     []*os.File // unnamed files that must be unreadable, see verify
}

// newShield resolves home and every entry of the list. An entry counts whether
// or not it exists, one that is a symbolic link covers what it leads to, and
// every other path the mount table gives for a place is a place too. No error
// quotes a path of HOME.
func newShield(home string) (*shield, error) {
	resolved, err := resolveHome(home)
	if err != nil {
		return nil, err
	}
	s := &shield{home: resolved, identities: map[fileIdentity]bool{}}
	for _, entry := range credentialEntries {
		if err := s.add(entry); err != nil {
			return nil, err
		}
	}
	table, err := readMountTable(mountTablePath)
	if err != nil {
		return nil, err
	}
	if err := s.addOtherPaths(table); err != nil {
		return nil, err
	}
	return s, s.identify()
}

func resolveHome(home string) (string, error) {
	switch {
	case home == "":
		return "", errors.New("HOME is not set")
	case !filepath.IsAbs(home):
		return "", errors.New("HOME is not an absolute path")
	}
	resolved, err := filepath.EvalSymlinks(home)
	if err != nil {
		return "", errors.New("HOME does not lead to a directory")
	}
	if info, err := os.Stat(resolved); err != nil || !info.IsDir() {
		return "", errors.New("HOME does not lead to a directory")
	}
	return resolved, nil
}

// add takes the entry's own place below HOME and the place it leads to.
func (s *shield) add(entry string) error {
	own := filepath.Join(s.home, entry)
	target, err := resolveLinks(own)
	if err != nil {
		return fmt.Errorf("the credential location %s of HOME cannot be resolved: %w", entry, err)
	}
	s.places = append(s.places, place{own, entry})
	if target != own {
		s.places = append(s.places, place{target, entry})
	}
	return nil
}

func identityOf(stat *unix.Stat_t) fileIdentity {
	return fileIdentity{device: uint64(stat.Dev), inode: stat.Ino} //nolint:unconvert // the type of Dev differs per architecture
}

// resolveLinks follows every symbolic link of an absolute path, also one whose
// target does not exist. From the first element that is missing or cannot be
// looked at, the rest is taken as written.
func resolveLinks(path string) (string, error) {
	resolved, rest, links := "/", strings.Split(path, "/"), 0
	for len(rest) > 0 {
		element := rest[0]
		rest = rest[1:]
		next := filepath.Join(resolved, element) // also resolves "." and ".."
		if element == "" || element == "." || element == ".." {
			resolved = next
			continue
		}
		target, err := readLink(next)
		switch {
		case err == nil:
			if links++; links > maxLinks {
				return "", unix.ELOOP
			}
			if filepath.IsAbs(target) {
				resolved = "/"
			}
			rest = append(strings.Split(target, "/"), rest...)
		case errors.Is(err, unix.EINVAL): // not a link
			resolved = next
		case errors.Is(err, unix.ENOENT), errors.Is(err, unix.ENOTDIR), errors.Is(err, unix.EACCES):
			return filepath.Join(append([]string{next}, rest...)...), nil
		default:
			return "", err
		}
	}
	return resolved, nil
}

func readLink(path string) (string, error) {
	buffer := make([]byte, unix.PathMax)
	length, err := unix.Readlink(path, buffer)
	if err != nil {
		return "", err
	}
	return string(buffer[:length]), nil
}

// refuseOverlap refuses a directory the command is given that contains, or lies
// below, a place of the list: a rule for it would cover the place.
func (s *shield) refuseOverlap(directory string) error {
	for _, p := range s.places {
		if isBelow(directory, p.path) || isBelow(p.path, directory) {
			return fmt.Errorf("a directory of the command contains or lies below the credential location %s of HOME", p.entry)
		}
	}
	return nil
}

// isBelow reports that path is directory or lies below it.
func isBelow(path, directory string) bool {
	rest, ok := strings.CutPrefix(path, directory)
	return ok && (rest == "" || rest[0] == '/' || strings.HasSuffix(directory, "/"))
}

// refuseDirectories checks the command's working directory and the granted
// directories, each by the path the kernel gives for what is open.
func (s *shield) refuseDirectories(grants []int) error {
	buffer := make([]byte, unix.PathMax)
	length, err := unix.Getcwd(buffer)
	if err != nil {
		return fmt.Errorf("find the command's directory: %w", err)
	}
	paths := []string{strings.TrimRight(string(buffer[:length]), "\x00")}
	for _, fd := range grants {
		path, err := readLink(fmt.Sprintf("/proc/self/fd/%d", fd))
		if err != nil {
			return fmt.Errorf("find a granted directory: %w", err)
		}
		paths = append(paths, path)
	}
	for _, path := range paths {
		if err := s.refuseOverlap(path); err != nil {
			return err
		}
	}
	return s.refuseIdentities(grants)
}

// refuseIdentities refuses a granted directory that is a place of the list, or
// on the way to one, by a path that is not known.
func (s *shield) refuseIdentities(grants []int) error {
	for _, fd := range grants {
		var stat unix.Stat_t
		if err := unix.Fstat(fd, &stat); err != nil {
			return fmt.Errorf("look at a granted directory: %w", err)
		}
		if s.identities[identityOf(&stat)] {
			return errors.New("a directory of the command is also a credential location of HOME, or on the way to one")
		}
	}
	return nil
}
