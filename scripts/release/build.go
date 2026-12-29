package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// target is a platform that a release has an archive for.
type target struct{ os, arch string }

// targets are the supported platforms of REL1, in the order of SHA256SUMS.
var targets = []target{
	{"darwin", "amd64"},
	{"darwin", "arm64"},
	{"linux", "amd64"},
	{"linux", "arm64"},
}

// archiveName is also the name of the one directory inside the archive.
func (t target) archiveName(release version) string {
	return fmt.Sprintf("tarmind-%s-%s-%s", release, t.os, t.arch)
}

const (
	binaryName      = "tarmind"
	directoryMode   = 0o755
	executableMode  = 0o755
	regularFileMode = 0o644
)

// legalFiles are packed as they are at the root of the repository.
var legalFiles = []string{"LICENSE", "NOTICE", "THIRD_PARTY_NOTICES"}

// build writes one archive per target and SHA256SUMS into output, which must be
// empty or not exist, and reports each file with its size and checksum. It builds
// from an export of the commit, not from the files of the checkout.
func build(out io.Writer, source string, release version, output string) error {
	stamp, err := readStamp(source, release)
	if err != nil {
		return err
	}
	if err := prepareOutput(output); err != nil {
		return err
	}
	work, err := os.MkdirTemp("", "tarmind-release-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(work) }()
	exported := filepath.Join(work, "source")
	if err := export(source, stamp.commit, exported); err != nil {
		return err
	}
	var checksums strings.Builder
	for _, platform := range targets {
		archive, err := buildArchive(exported, work, output, release, stamp, platform)
		if err != nil {
			return fmt.Errorf("%s/%s: %w", platform.os, platform.arch, err)
		}
		sum, size, err := checksum(archive)
		if err != nil {
			return err
		}
		fmt.Fprintf(&checksums, "%s  %s\n", sum, filepath.Base(archive))
		if _, err := fmt.Fprintf(out, "%s %d bytes sha256:%s\n", filepath.Base(archive), size, sum); err != nil {
			return err
		}
	}
	return os.WriteFile(filepath.Join(output, "SHA256SUMS"), []byte(checksums.String()), regularFileMode)
}

func prepareOutput(output string) error {
	if err := os.MkdirAll(output, directoryMode); err != nil {
		return err
	}
	entries, err := os.ReadDir(output)
	if err != nil {
		return err
	}
	if len(entries) > 0 {
		return fmt.Errorf("the output directory %s is not empty", output)
	}
	return nil
}

func buildArchive(source, work, output string, release version, stamp sourceStamp, platform target) (string, error) {
	name := platform.archiveName(release)
	binary := filepath.Join(work, name)
	if err := compile(source, binary, stamp.ldflags, platform); err != nil {
		return "", err
	}
	files := []archiveFile{{name: binaryName, path: binary, mode: executableMode}}
	for _, legal := range legalFiles {
		files = append(files, archiveFile{name: legal, path: filepath.Join(source, legal), mode: regularFileMode})
	}
	readme := filepath.Join(work, name+".README")
	if err := writeReadme(readme, release, platform); err != nil {
		return "", err
	}
	files = append(files, archiveFile{name: "README", path: readme, mode: regularFileMode})
	archive := filepath.Join(output, name+".tar.gz")
	return archive, writeArchive(archive, name, stamp.time, files)
}

// buildEnv replaces every setting of the caller that changes the binary. The go
// command's own configuration file is ignored for the same reason.
var buildEnv = []string{
	"CGO_ENABLED=0", "GOENV=off", "GOFLAGS=", "GOEXPERIMENT=", "GOWORK=off",
	"GOAMD64=v1", "GOARM64=v8.0", "GOFIPS140=off",
}

// compile leaves out the go command's VCS stamp: it depends on the tags and the
// history of the checkout, and the version, commit and date are in ldflags.
func compile(source, binary, ldflags string, platform target) error {
	cmd := exec.Command("go", "build", "-trimpath", "-buildvcs=false", "-ldflags", ldflags, "-o", binary, "./cmd/tarmind")
	cmd.Dir = source
	cmd.Env = append(append(os.Environ(), buildEnv...), "GOOS="+platform.os, "GOARCH="+platform.arch)
	if output, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("go build: %w: %s", err, output)
	}
	return nil
}

// sourceStamp is what scripts/versionstamp says about the checkout.
type sourceStamp struct {
	commit  string
	ldflags string
	time    time.Time
}

var (
	stampCommit = regexp.MustCompile(`\.commit=([0-9a-f]+)(-dirty)?(?:\s|$)`)
	stampDate   = regexp.MustCompile(`\.date=(\S+)`)
)

// readStamp refuses sources that no commit describes: nobody could rebuild them.
func readStamp(source string, release version) (sourceStamp, error) {
	cmd := exec.Command("go", "run", "./scripts/versionstamp", string(release))
	cmd.Dir = source
	var stderr strings.Builder
	cmd.Stderr = &stderr
	output, err := cmd.Output()
	if err != nil {
		return sourceStamp{}, fmt.Errorf("scripts/versionstamp: %w: %s", err, stderr.String())
	}
	ldflags := strings.TrimSpace(string(output))
	commit := stampCommit.FindStringSubmatch(ldflags)
	date := stampDate.FindStringSubmatch(ldflags)
	if commit == nil || date == nil {
		return sourceStamp{}, errors.New("a release is built from a Git checkout, not from unpacked sources")
	}
	if commit[2] != "" {
		return sourceStamp{}, errors.New("the work tree has changed, staged or untracked files; commit or remove them first")
	}
	modified, err := time.Parse(time.RFC3339, date[1])
	if err != nil {
		return sourceStamp{}, err
	}
	return sourceStamp{commit: commit[1], ldflags: ldflags, time: modified}, nil
}
