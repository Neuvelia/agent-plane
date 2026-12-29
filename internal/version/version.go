// Package version reports the version of this build.
package version

// current is the version this binary reports. It is a variable only so that a
// package build can stamp it at link time with
// -ldflags "-X github.com/Neuvelia/tarmind/internal/version.current=<version>" (REL1
// requirements 2 and 7: `make desktop-package` stamps the sidecar with the
// desktop app's version). Nothing writes it at run time; a plain `go build`
// reports 0.0.0-dev.
var current = "0.0.0-dev"

// String returns the version of this build.
func String() string {
	return current
}
