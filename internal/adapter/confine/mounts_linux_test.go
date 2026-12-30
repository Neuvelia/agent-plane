package confine

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// line is one entry of a mount table.
func line(device, root, point, kind, options string) string {
	return fmt.Sprintf("36 25 %s %s %s rw,relatime shared:1 - %s source %s\n", device, root, point, kind, options)
}

func tableOf(t *testing.T, content string) (mountTable, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "mountinfo")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return readMountTable(path)
}

// The other paths of a place follow from the table alone, so layouts that a test
// cannot make are described here.
func TestOtherPathsOfAPlaceFollowFromTheMountTable(t *testing.T) {
	const key = "/home/u/.ssh"
	layers := t.TempDir() // the layers of an overlay have to exist
	linked := filepath.Join(t.TempDir(), "linked")
	if err := os.Symlink("/home", linked); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		table string
		want  []string // beside the place itself
	}{
		"one mount": {line("8:1", "/", "/", "ext4", "rw"), nil},
		"WSL2, the whole disk below /mnt/wslg": {
			line("8:1", "/", "/", "ext4", "rw") + line("0:38", "/", "/mnt/wslg", "tmpfs", "rw") + line("8:1", "/", "/mnt/wslg/distro", "ext4", "ro"),
			[]string{"/mnt/wslg/distro/home/u/.ssh"},
		},
		"HOME on its own file system": {
			line("8:1", "/", "/", "ext4", "rw") + line("8:2", "/", "/home", "ext4", "rw") + line("8:2", "/u", "/srv/u", "ext4", "rw"),
			[]string{"/srv/u/.ssh"},
		},
		"btrfs subvolumes, one number for all": {
			line("0:30", "/@", "/", "btrfs", "rw,subvol=/@") + line("0:30", "/@home", "/home", "btrfs", "rw") + line("0:30", "/", "/mnt/pool", "btrfs", "rw"),
			[]string{"/mnt/pool/@/home/u/.ssh", "/mnt/pool/@home/u/.ssh"},
		},
		"a part of the place, the place itself and what is mounted in it": {
			line("8:1", "/", "/", "ext4", "rw") + line("8:1", key+"/keys", "/a", "ext4", "rw") + line("8:1", key, "/b", "ext4", "rw") +
				line("8:3", "/vault", key+"/more", "ext4", "rw") + line("8:3", "/", "/data", "ext4", "rw"),
			[]string{"/a", "/b", "/data/vault", key + "/more"},
		},
		"blanks and backslashes": {
			line("8:1", "/", "/", "ext4", "rw") + line("8:1", "/home/u", `/m\040a\011b\012c\134040d`, "ext4", "rw"),
			[]string{"/m a\tb\nc\\040d/.ssh"},
		},
		"replaced since it was mounted": {
			line("8:1", "/", "/", "ext4", "rw") + line("8:1", key+"//deleted", "/old", "ext4", "rw"), []string{"/old"},
		},
		"a name that only begins alike": {
			line("8:1", "/", "/", "ext4", "rw") + line("8:1", key+"-notes", "/notes", "ext4", "rw") + line("8:1", "/home/u2", "/u2", "ext4", "rw"), nil,
		},
		"entries that are no directories": {
			line("8:1", "/", "/", "ext4", "rw") + line("0:4", "net:[4026532281]", "/run/netns/x", "nsfs", "rw"), nil,
		},
		"an overlay and its layers": {
			line("0:50", "/", "/", "overlay", "rw,lowerdir=/no/such/layer:"+layers+",upperdir="+layers+"/up,workdir=/w"),
			[]string{layers + key},
		},
		"an overlay made over HOME": {
			line("8:1", "/", "/", "ext4", "rw") + line("0:50", "/", "/merged", "overlay", "ro,lowerdir=/home:/usr"), []string{"/merged/u/.ssh"},
		},
		"an overlay made over a link to HOME's parent": {
			line("8:1", "/", "/", "ext4", "rw") + line("0:50", "/", "/merged", "overlay", "ro,lowerdir="+linked+":/usr"), []string{"/merged/u/.ssh"},
		},
		"other systems whose layers are not known": {
			line("8:1", "/", "/", "ext4", "rw") + line("0:50", "/", "/c", "overlay", "rw,lowerdir=l/A:l/B"), nil,
		},
		"NFS, mounted once": {line("8:1", "/", "/", "ext4", "rw") + line("0:60", "/", "/home", "nfs4", "rw"), nil},
	} {
		t.Run(name, func(t *testing.T) {
			table, err := tableOf(t, c.table)
			if err != nil {
				t.Fatal(err)
			}
			s := &shield{places: []place{{key, ".ssh"}}}
			if err := s.addOtherPaths(table); err != nil {
				t.Fatal(err)
			}
			got := map[string]bool{}
			for _, p := range s.places {
				got[p.path] = true
			}
			for _, path := range append(c.want, key) {
				if !got[path] {
					t.Errorf("%q is missing from %q", path, s.places)
				}
			}
			// Beside an overlay there are paths of its other layers, which do not exist.
			if !strings.Contains(c.table, "overlay") && len(got) != len(c.want)+1 {
				t.Errorf("places %q, want %q", s.places, c.want)
			}
		})
	}
}

// Where the table does not tell the other paths, there is no answer, and the
// reason names no path of HOME.
func TestMountTableThatDoesNotTellStartsNothing(t *testing.T) {
	disk := line("8:1", "/", "/", "ext4", "rw")
	for name, c := range map[string]struct{ table, reason string }{
		"empty":                 {"", "not understood"},
		"no mount of the root":  {line("8:1", "/", "/home", "ext4", "rw"), "not understood"},
		"a short entry":         {disk + "36 25 8:1 / /x rw\n", "not understood"},
		"no separator":          {disk + "36 25 8:1 / /x rw a b c d e f\n", "not understood"},
		"nothing after it":      {disk + "36 25 8:1 / /x rw a b c - ext4\n", "not understood"},
		"no device":             {disk + line("8", "/", "/x", "ext4", "rw"), "not understood"},
		"an unknown escape":     {disk + line("8:1", "/", `/x\0`, "ext4", "rw"), "not understood"},
		"another one":           {disk + line("8:1", `/\999`, "/x", "ext4", "rw"), "not understood"},
		"a relative point":      {disk + line("8:1", "/", "x", "ext4", "rw"), "not understood"},
		"the disk by no path":   {disk + line("8:1", "x", "/x", "ext4", "rw"), "not understood"},
		"NFS, mounted twice":    {disk + line("0:60", "/", "/home", "nfs4", "rw") + line("0:60", "/", "/x", "nfs4", "rw"), "network file system"},
		"layers that move":      {line("0:50", "/", "/", "overlay", "rw,lowerdir=l/A:l/B"), "layers cannot be located"},
		"layers with an escape": {line("0:50", "/", "/", "overlay", `rw,lowerdir=/a\134:b`), "layers cannot be located"},
	} {
		t.Run(name, func(t *testing.T) {
			table, err := tableOf(t, c.table)
			if err == nil {
				err = (&shield{places: []place{{"/home/u/.ssh", ".ssh"}}}).addOtherPaths(table)
			}
			if err == nil || !strings.Contains(err.Error(), c.reason) || strings.Contains(err.Error(), "/home") {
				t.Fatalf("err = %v, want %q", err, c.reason)
			}
		})
	}
	if _, err := readMountTable(filepath.Join(t.TempDir(), "missing")); err == nil || !strings.Contains(err.Error(), "cannot be read") {
		t.Errorf("err = %v", err)
	}
}

// The runner is not allowed to read the mount table, as a runner that is itself
// held to rules: the start is refused before the command.
func TestUnreadableMountTableStartsNothing(t *testing.T) {
	requireLandlock(t)
	home, root := dirs(t)
	put(t, filepath.Join(home, ".ssh", "id_test"))
	t.Setenv("TMPDIR", directory(t, filepath.Dir(home), "tmp"))
	answer := make(chan error)
	go func() {
		answer <- onThreadWithoutProc(filepath.Dir(home), func() error {
			command := shellCommand(root, "echo ran > ran")
			start, err := Confine(command, checkLimits(home, root))
			if err != nil {
				return err
			}
			defer func() { _ = start.Close() }()
			if err := command.Start(); err != nil {
				return err
			}
			_, err = start.Await()
			_ = command.Wait()
			return err
		})
	}()
	err := <-answer
	if err == nil || !strings.Contains(err.Error(), "the mount table (/proc/self/mountinfo) cannot be read") {
		t.Errorf("err = %v", err)
	}
	if exists(filepath.Join(root, "ran")) {
		t.Error("the command ran")
	}
}

func TestEveryPathOfAPlaceIsKnownOnce(t *testing.T) {
	table, err := tableOf(t, strings.Repeat(line("8:1", "/", "/", "ext4", "rw"), 3))
	if err != nil {
		t.Fatal(err)
	}
	s := &shield{places: []place{{"/h/.ssh", ".ssh"}, {"/h/.aws", ".aws"}}}
	if err := s.addOtherPaths(table); err != nil || !slices.Equal(s.places, []place{{"/h/.ssh", ".ssh"}, {"/h/.aws", ".aws"}}) {
		t.Errorf("places %q, %v", s.places, err)
	}
}
