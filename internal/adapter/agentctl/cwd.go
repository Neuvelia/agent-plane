package agentctl

import (
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
)

// foreignCwd matches a relative cwd that another host or a shell would read as
// something other than a directory below --workdir: a Windows drive or rooted
// path, a home directory or a variable.
var foreignCwd = regexp.MustCompile(`^([A-Za-z]:|[\\~])|\$`)

// CheckWorkdir reports why dir cannot be the --workdir value.
func CheckWorkdir(dir string) error {
	switch {
	case !filepath.IsAbs(dir):
		return errWorkdir("an absolute directory")
	case !utf8.ValidString(dir) || strings.ContainsFunc(dir, isControl):
		return errWorkdir("valid text without control characters")
	case leavesLexically(dir):
		return errWorkdir("written without ..")
	}
	return nil
}

type errWorkdir string

func (e errWorkdir) Error() string { return "--workdir must be " + string(e) }

// leavesLexically reports a .. element. Joining paths removes it textually,
// which differs from what the kernel does behind a symbolic link.
func leavesLexically(path string) bool {
	return slices.Contains(strings.Split(filepath.ToSlash(path), "/"), "..")
}

// readCwd keeps what the Shell node treats as absolute on this host and joins a
// relative path with --workdir. Nothing is looked up on disk.
func readCwd(n *sourceNode, value *yaml.Node, report *Report) {
	cwd, ok := scalar(value, "!!str")
	switch {
	case !ok || cwd == "" || strings.ContainsFunc(cwd, isControl):
		report.refuse(n.at("cwd"), "cwd must be a nonempty string without control characters", "")
	case filepath.IsAbs(cwd):
		n.cwd = cwd
		report.translate(n.at("cwd"), "cwd", "config.cwd, the same path")
	default:
		joinCwd(n, cwd, report)
	}
}

func joinCwd(n *sourceNode, cwd string, report *Report) {
	switch {
	case n.workdir == "":
		report.refuse(n.at("cwd"), "a relative cwd needs --workdir DIR", "no feature")
	case foreignCwd.MatchString(cwd) || filepath.VolumeName(cwd) != "":
		report.refuse(n.at("cwd"), "a cwd with a drive, a leading \\ or ~, or a $ is not resolved against --workdir", "no feature")
	case leavesLexically(cwd):
		report.refuse(n.at("cwd"), "a relative cwd with .. is not resolved; write the directory without it", "no feature")
	default:
		n.cwd, n.joined = filepath.Join(n.workdir, cwd), true
		report.translate(n.at("cwd"), "relative cwd", "config.cwd, joined with --workdir")
	}
}
