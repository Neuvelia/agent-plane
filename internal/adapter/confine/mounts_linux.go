package confine

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// A file system can be mounted in more than one place, so a listed file can
// have more than one path (WSL2, for one, shows its whole disk a second time
// below /mnt/wslg). The kernel's mount table tells them all: it names, for each
// mount, the file system by its device number and the directory of it that is
// mounted. Only these entries are compared with each other. The device number
// that stat gives is not used here, since it differs from the table's on some
// file systems (btrfs subvolumes, overlay).

// mountTablePath is the kernel's table of the mounts this process sees.
const mountTablePath = "/proc/self/mountinfo"

// maxStacked is how many overlay file systems the kernel lets lie on each other.
const maxStacked = 2

var (
	errNoMountTable     = errors.New("the mount table (" + mountTablePath + ") cannot be read, so the other paths of the credential locations are not known")
	errMountTableFormat = errors.New("the mount table (" + mountTablePath + ") has an entry that is not understood, so the other paths of the credential locations are not known")
)

// mount is one entry of the mount table.
type mount struct {
	device string // number of the file system, the same for each mount of it
	root   string // the directory or file of the file system that is mounted
	point  string // where it is mounted
	kind   string // type of the file system
	// layers are the directories an overlay shows; unknown says that some of
	// them cannot be told from the table.
	layers  []string
	unknown bool
}

type mountTable []mount

// readMountTable reads the table at path. An entry it does not understand is an
// error, since it could be another path of a listed place.
func readMountTable(path string) (mountTable, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return nil, errNoMountTable
	}
	var table mountTable
	for line := range strings.Lines(string(content)) {
		entry, err := parseMount(strings.TrimSuffix(line, "\n"))
		if err != nil {
			return nil, err
		}
		table = append(table, entry)
	}
	// Without the mount of "/" the table does not say where every path lies.
	if !slices.ContainsFunc(table, func(m mount) bool { return m.point == "/" }) {
		return nil, errMountTableFormat
	}
	return table, nil
}

// parseMount reads one line: ID, parent, device, root, mount point, options, any
// number of further fields, "-", type, source and the file system's options.
func parseMount(line string) (mount, error) {
	const fixed, after = 6, 4
	fields := strings.Split(line, " ")
	if len(fields) < fixed+after {
		return mount{}, errMountTableFormat
	}
	dash := slices.Index(fields[fixed:], "-") + fixed
	if dash < fixed || len(fields) < dash+after || !strings.Contains(fields[2], ":") {
		return mount{}, errMountTableFormat
	}
	root, rootErr := unescape(fields[3])
	point, pointErr := unescape(fields[4])
	if rootErr != nil || pointErr != nil || !filepath.IsAbs(point) {
		return mount{}, errMountTableFormat
	}
	m := mount{device: fields[2], root: root, point: point, kind: fields[dash+1]}
	if m.kind == "overlay" {
		m.layers, m.unknown = overlayLayers(fields[dash+3])
	}
	return m, nil
}

// unescape decodes the octal form (\040) the kernel gives to blanks and
// backslashes.
func unescape(field string) (string, error) {
	var out strings.Builder
	for {
		before, after, found := strings.Cut(field, `\`)
		out.WriteString(before)
		if !found {
			return out.String(), nil
		}
		if len(after) < 3 {
			return "", errMountTableFormat
		}
		value, err := strconv.ParseUint(after[:3], 8, 8)
		if err != nil {
			return "", errMountTableFormat
		}
		out.WriteByte(byte(value))
		field = after[3:]
	}
}

// overlayLayers returns the directories an overlay shows, from its options.
// unknown reports one that is relative or not clearly written.
func overlayLayers(options string) (layers []string, unknown bool) {
	for option := range strings.SplitSeq(options, ",") {
		name, value, _ := strings.Cut(option, "=")
		if !slices.Contains([]string{"lowerdir", "lowerdir+", "datadir+", "upperdir"}, name) {
			continue
		}
		for part := range strings.SplitSeq(value, ":") {
			layer, err := unescape(part)
			switch {
			case part == "": // two colons stand before a layer that holds data only
			case err != nil || !filepath.IsAbs(layer) || strings.Contains(layer, `\`):
				unknown = true
			default: // written as it was given to mount, so links may be in it
				resolved, err := resolveLinks(layer)
				if err != nil {
					unknown = true
					continue
				}
				layers = append(layers, resolved)
			}
		}
	}
	return layers, unknown
}

// spot is a path inside a file system, and the mount it was found by.
type spot struct {
	mount mount
	path  string
}

// locate returns where path and everything mounted below it lie. A mount that
// another one hides counts too: its files can be visible elsewhere.
func (t mountTable) locate(path string) []spot {
	var spots []spot
	for _, m := range t {
		switch {
		case isBelow(path, m.point):
			spots = append(spots, spot{m, moved(path, m.point, m.root)})
		case isBelow(m.point, path):
			spots = append(spots, spot{m, m.root})
		}
	}
	return spots
}

// paths returns every path that leads to s, or to a part of it.
func (t mountTable) paths(s spot) ([]string, error) {
	var paths []string
	mounts := 0
	for _, m := range t {
		if m.device != s.mount.device {
			continue
		}
		mounts++
		switch {
		case !filepath.IsAbs(m.root):
			return nil, errMountTableFormat
		case isBelow(s.path, m.root):
			paths = append(paths, moved(s.path, m.root, m.point))
		case isBelow(m.root, s.path): // also with "//deleted" behind it: replaced since it was mounted
			paths = append(paths, m.point)
		}
	}
	// NFS does not say which of its directories is mounted.
	if strings.HasPrefix(s.mount.kind, "nfs") && mounts > 1 {
		return nil, errors.New("it lies on a network file system that is mounted more than once")
	}
	return paths, nil
}

// names returns every path of a listed place: by each mount of its file system,
// by the layers of an overlay it lies on, and by an overlay that shows it.
func (t mountTable) names(path string, stacked int) ([]string, error) {
	var names []string
	spots := t.locate(path)
	for _, s := range spots {
		paths, err := t.paths(s)
		if err != nil {
			return nil, err
		}
		names = append(names, paths...)
	}
	if stacked == maxStacked {
		return names, nil
	}
	further, err := inLayers(spots)
	if err != nil {
		return nil, err
	}
	shown, err := t.shownBy(names)
	if err != nil {
		return nil, err
	}
	for _, name := range append(further, shown...) {
		more, err := t.names(name, stacked+1)
		if err != nil {
			return nil, err
		}
		names = append(append(names, name), more...)
	}
	return names, nil
}

// inLayers returns where the layers of overlays hold what lies at spots. A layer
// this process cannot see, as in a container, leads nowhere.
func inLayers(spots []spot) ([]string, error) {
	var paths []string
	for _, s := range spots {
		if s.mount.unknown {
			return nil, errors.New("it lies on an overlay file system whose layers cannot be located")
		}
		for _, layer := range s.mount.layers {
			if _, err := os.Lstat(layer); !errors.Is(err, fs.ErrNotExist) {
				paths = append(paths, filepath.Join(layer, s.path))
			}
		}
	}
	return paths, nil
}

// shownBy returns the paths by which overlays show the files at paths, or a part
// of them.
func (t mountTable) shownBy(paths []string) ([]string, error) {
	var shown []string
	for _, m := range t {
		for _, layer := range m.layers {
			for _, path := range paths {
				inside := spot{m, "/"}
				if isBelow(path, layer) {
					inside.path = moved(path, layer, "/")
				} else if !isBelow(layer, path) {
					continue
				}
				more, err := t.paths(inside)
				if err != nil {
					return nil, err
				}
				shown = append(shown, more...)
			}
		}
	}
	return shown, nil
}

// moved is path, which lies at or below from, as it is called below to.
func moved(path, from, to string) string {
	return filepath.Join(to, strings.TrimPrefix(path, from))
}

// addOtherPaths adds, to the places of the list, every other path that leads to
// them.
func (s *shield) addOtherPaths(table mountTable) error {
	known := map[string]bool{}
	for _, p := range s.places {
		known[p.path] = true
	}
	for _, p := range slices.Clone(s.places) {
		names, err := table.names(p.path, 0)
		if err != nil {
			return fmt.Errorf("the other paths of the credential location %s of HOME cannot be found: %w", p.entry, err)
		}
		for _, name := range names {
			if !known[name] {
				known[name] = true
				s.places = append(s.places, place{name, p.entry})
			}
		}
	}
	return nil
}
