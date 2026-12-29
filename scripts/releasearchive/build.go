package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
)

// target is one platform a release has a CLI archive for.
type target struct{ os, arch string }

func (t target) String() string { return t.os + "/" + t.arch }

// releaseTargets lists the platforms of the first releases (REL1, issue #503).
// Windows is not a supported platform.
func releaseTargets() []target {
	return []target{{"darwin", "amd64"}, {"darwin", "arm64"}, {"linux", "amd64"}, {"linux", "arm64"}}
}

// buildRequest asks for the binary of one target at path.
type buildRequest struct {
	source source
	target target
	path   string
}

// buildEnv overrides what a developer's machine could change in the bytes of the
// binary; later entries win over the inherited ones.
func buildEnv(t target) []string {
	return append(os.Environ(),
		"CGO_ENABLED=0", "GOOS="+t.os, "GOARCH="+t.arch,
		"GOAMD64=v1", "GOARM64=v8.0", "GOFLAGS=-mod=readonly", "GOWORK=off", "GOFIPS140=off",
		// GOENV=off drops settings stored with `go env -w`, which would
		// otherwise stand in for an empty variable.
		"GOEXPERIMENT=", "GOENV=off")
}

// goBuild compiles the command with the stamp of the source. The Go build ID
// stays: the linker derives the LC_UUID of a macOS binary from it, and with
// -trimpath it does not depend on where the source is.
func goBuild(ctx context.Context, req buildRequest) error {
	cmd := exec.CommandContext(ctx, "go", "build", "-trimpath", "-buildvcs=false",
		"-ldflags", req.source.ldflags, "-o", req.path, "./cmd/tarmind")
	cmd.Dir = req.source.root
	cmd.Env = buildEnv(req.target)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("go build: %w: %s", err, out)
	}
	return nil
}
