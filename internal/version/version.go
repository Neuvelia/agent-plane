// Package version reports the version of this build.
package version

import "strings"

// devVersion is what a build without a stamped version reports.
const devVersion = "0.0.0-dev"

// The values below are variables only so that the linker can stamp them with
// -ldflags "-X github.com/Neuvelia/tarmind/internal/version.<name>=<value>" (REL1
// requirements 2 and 7). `go run ./scripts/versionstamp` prints those flags, and
// `make desktop-package` uses them. Nothing writes the values at run time.
// Renaming one breaks stamping without a build error; the tests in
// cmd/tarmind and scripts/versionstamp read stamped binaries back.
var (
	current = devVersion
	// commit is the full commit ID, with the suffix "-dirty" when the work tree
	// had changes that the commit does not hold.
	commit string
	// date is the build date in UTC (RFC 3339, seconds): the time of the commit
	// or SOURCE_DATE_EPOCH, never the wall clock, so a build is reproducible.
	date string
)

// String returns the version of this build.
func String() string {
	if current == "" {
		return devVersion
	}
	return current
}

// Report returns the output of `tarmind version`. The first line is the bare
// version, which the packaged desktop app and scripts compare; the lines
// "commit: " and "date: " follow only for the values this build was stamped with.
func Report() string {
	var report strings.Builder
	report.WriteString(String() + "\n")
	if commit != "" {
		report.WriteString("commit: " + commit + "\n")
	}
	if date != "" {
		report.WriteString("date: " + date + "\n")
	}
	return report.String()
}
