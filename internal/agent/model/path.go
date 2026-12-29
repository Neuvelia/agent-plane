package model

import (
	"errors"
	"strings"
	"unicode"

	"github.com/Neuvelia/tarmind/internal/domain/scope"
)

// MaxPathBytes bounds one path, in allowed_paths and in a block header.
const MaxPathBytes = 1024

// checkAllowedPath accepts one canonical, workspace-relative file path. The
// rules are the same on every platform, so that a graph means the same files
// everywhere. Errors never quote the path.
func checkAllowedPath(path string) error {
	if len(path) > MaxPathBytes {
		return errors.New("allowed path is longer than the limit")
	}
	if err := scope.ValidatePattern(path); err != nil {
		return err
	}
	if strings.IndexFunc(path, unicode.IsControl) >= 0 || strings.ContainsAny(path, `*?"<>|`) {
		return errors.New("allowed path contains a control or reserved character")
	}
	for _, segment := range strings.Split(path, "/") {
		if err := checkSegment(segment); err != nil {
			return err
		}
	}
	return nil
}

func checkSegment(segment string) error {
	switch {
	case segment == "" || segment == ".":
		return errors.New("allowed path must name a file, without empty or \".\" segments")
	case strings.HasSuffix(segment, ".") || strings.HasSuffix(segment, " "):
		return errors.New("allowed path segment ends in a dot or a space")
	case strings.EqualFold(segment, ".git"):
		return errors.New("allowed path enters a Git directory")
	case isDeviceName(segment):
		return errors.New("allowed path uses a Windows device name")
	}
	return nil
}

// isDeviceName reports whether Windows would open a device for this segment,
// with or without an extension.
func isDeviceName(segment string) bool {
	stem, _, _ := strings.Cut(segment, ".")
	stem = strings.ToUpper(strings.TrimRight(stem, " "))
	switch stem {
	case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$":
		return true
	}
	if !strings.HasPrefix(stem, "COM") && !strings.HasPrefix(stem, "LPT") {
		return false
	}
	number := []rune(stem[3:])
	return len(number) == 1 && strings.ContainsRune("0123456789¹²³", number[0])
}

// foldKey maps spellings that a case-insensitive file system treats as one.
func foldKey(path string) string { return strings.ToLower(strings.ToUpper(path)) }
