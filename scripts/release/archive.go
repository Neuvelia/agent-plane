package main

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"time"
)

type archiveFile struct {
	name string // inside the archive's directory
	path string
	mode int64
}

// writeArchive packs files in the given order below one directory. Owner, time
// and mode come from here and never from the file system, and the gzip header
// keeps no name or time, so equal contents give equal bytes.
func writeArchive(path, directory string, modified time.Time, files []archiveFile) (err error) {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, regularFileMode)
	if err != nil {
		return err
	}
	defer func() { err = firstError(err, file.Close()) }()
	compressed, err := gzip.NewWriterLevel(file, gzip.BestCompression)
	if err != nil {
		return err
	}
	archive := tar.NewWriter(compressed)
	if err := archive.WriteHeader(&tar.Header{
		Typeflag: tar.TypeDir, Name: directory + "/", Mode: directoryMode, ModTime: modified, Format: tar.FormatUSTAR,
	}); err != nil {
		return err
	}
	for _, entry := range files {
		if err := addFile(archive, directory, modified, entry); err != nil {
			return err
		}
	}
	if err := archive.Close(); err != nil {
		return err
	}
	return compressed.Close()
}

func addFile(archive *tar.Writer, directory string, modified time.Time, entry archiveFile) error {
	content, err := os.ReadFile(entry.path)
	if err != nil {
		return err
	}
	if err := archive.WriteHeader(&tar.Header{
		Typeflag: tar.TypeReg, Name: directory + "/" + entry.name, Mode: entry.mode,
		Size: int64(len(content)), ModTime: modified, Format: tar.FormatUSTAR,
	}); err != nil {
		return err
	}
	_, err = archive.Write(content)
	return err
}

func checksum(path string) (sum string, size int64, err error) {
	file, err := os.Open(filepath.Clean(path))
	if err != nil {
		return "", 0, err
	}
	defer func() { err = firstError(err, file.Close()) }()
	hash := sha256.New()
	size, err = io.Copy(hash, file)
	return hex.EncodeToString(hash.Sum(nil)), size, err
}

func firstError(first, second error) error {
	if first != nil {
		return first
	}
	return second
}
