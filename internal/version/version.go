// Package version reports the version of this build.
package version

// The three values describe the build. They are variables only so that a
// package or release build can stamp them at link time with
// -ldflags "-X github.com/Neuvelia/tarmind/internal/version.<name>=<value>"
// (REL1 requirements 2 and 7: `make desktop-package` stamps the sidecar with the
// desktop app's version, `make release-archives` stamps all three). Nothing
// writes them at run time; a plain `go build` reports 0.0.0-dev and no commit or
// date.
var (
	current = "0.0.0-dev"
	commit  = ""
	date    = ""
)

// String returns the version of this build.
func String() string {
	return current
}

// Report returns what `tarmind version` prints: the bare version on the first
// line, which scripts and the desktop app read (ADR-0030), then the commit and
// the build date when the build was stamped with them.
func Report() string {
	report := current + "\n"
	if commit != "" {
		report += "commit: " + commit + "\n"
	}
	if date != "" {
		report += "built: " + date + "\n"
	}
	return report
}
