package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// roadmap: REL1-AC12
func TestSmokeRejectsUnexpectedArchiveMembers(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" || runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64" {
		t.Skip("no release archive")
	}
	name := target{os: runtime.GOOS, arch: runtime.GOARCH}.archiveName(testVersion)
	for label, member := range map[string]tar.Header{
		"extra":     {Name: name + "/extra", Typeflag: tar.TypeReg},
		"duplicate": {Name: name + "/LICENSE", Typeflag: tar.TypeReg},
		"traversal": {Name: name + "/../README", Typeflag: tar.TypeReg},
		"absolute":  {Name: "/" + name + "/README", Typeflag: tar.TypeReg},
		"symlink":   {Name: name + "/README", Typeflag: tar.TypeSymlink, Linkname: "LICENSE"},
		"hardlink":  {Name: name + "/README", Typeflag: tar.TypeLink, Linkname: name + "/LICENSE"},
		"pipe":      {Name: name + "/README", Typeflag: tar.TypeFifo},
		"directory": {Name: name + "/README", Typeflag: tar.TypeDir},
	} {
		t.Run(label, func(t *testing.T) {
			directory := t.TempDir()
			writeSmokeFixture(t, directory, name, member)
			output, err := exec.Command("bash", "smoke.sh", directory, testTag, "commit").CombinedOutput()
			if err == nil || !strings.Contains(string(output), "smoke: unexpected archive members") {
				t.Fatalf("expected refusal before extraction, got %v: %s", err, output)
			}
		})
	}
}

func writeSmokeFixture(t *testing.T, directory, name string, last tar.Header) {
	t.Helper()
	var data bytes.Buffer
	compressed := gzip.NewWriter(&data)
	archive := tar.NewWriter(compressed)
	headers := []tar.Header{{Name: name + "/", Typeflag: tar.TypeDir}}
	for _, file := range []string{"tarmind", "LICENSE", "NOTICE", "THIRD_PARTY_NOTICES"} {
		headers = append(headers, tar.Header{Name: name + "/" + file, Typeflag: tar.TypeReg})
	}
	if last.Name == name+"/extra" || last.Name == name+"/LICENSE" {
		headers = append(headers, tar.Header{Name: name + "/README", Typeflag: tar.TypeReg})
	}
	for _, header := range append(headers, last) {
		header.Mode = 0o755
		if err := archive.WriteHeader(&header); err != nil {
			t.Fatal(err)
		}
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	if err := compressed.Close(); err != nil {
		t.Fatal(err)
	}
	filename := name + ".tar.gz"
	path := filepath.Join(directory, filename)
	if err := os.WriteFile(path, data.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	sum, _, err := checksum(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, "SHA256SUMS"), []byte(sum+"  "+filename+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}
