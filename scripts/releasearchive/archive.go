package main

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"time"
)

// entry is one file of an archive.
type entry struct {
	name string
	mode int64
	data []byte
}

// writeArchive writes entries, in the order given, under the directory prefix
// into a new .tar.gz at path and returns the SHA-256 of the file. Every header
// has the time modTime and no owner, so equal input gives equal bytes.
func writeArchive(path, prefix string, modTime time.Time, entries []entry) (sum string, err error) {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return "", fmt.Errorf("create archive: %w", err)
	}
	defer func() {
		if closeErr := file.Close(); err == nil && closeErr != nil {
			err = fmt.Errorf("close archive: %w", closeErr)
		}
	}()
	hash := sha256.New()
	if err := writeTarGz(io.MultiWriter(file, hash), prefix, modTime, entries); err != nil {
		return "", fmt.Errorf("write archive: %w", err)
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func writeTarGz(w io.Writer, prefix string, modTime time.Time, entries []entry) error {
	compressed := gzip.NewWriter(w)
	archive := tar.NewWriter(compressed)
	for _, e := range entries {
		header := &tar.Header{
			Typeflag: tar.TypeReg, Name: prefix + "/" + e.name, Mode: e.mode,
			Size: int64(len(e.data)), ModTime: modTime, Format: tar.FormatUSTAR,
		}
		if err := archive.WriteHeader(header); err != nil {
			return err
		}
		if _, err := archive.Write(e.data); err != nil {
			return err
		}
	}
	if err := archive.Close(); err != nil {
		return err
	}
	return compressed.Close()
}
