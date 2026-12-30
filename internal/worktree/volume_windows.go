package worktree

import (
	"errors"
	"strings"

	"golang.org/x/sys/windows"
)

var errUnsupportedVolume = errors.New("volume must be local NTFS or ReFS")

// verifyVolume probes an existing, canonical path. Query the actual mount
// point because a directory on C: can hold a different volume.
func verifyVolume(path string) error {
	name, err := windows.UTF16FromString(path)
	if err != nil {
		return err
	}
	mount := make([]uint16, len(name)+1) // allow the trailing separator
	if err := windows.GetVolumePathName(&name[0], &mount[0], uint32(len(mount))); err != nil {
		return err
	}
	if !localDrive(windows.GetDriveType(&mount[0])) {
		return errUnsupportedVolume
	}
	var filesystem [windows.MAX_PATH + 1]uint16
	if err := windows.GetVolumeInformation(&mount[0], nil, 0, nil, nil, nil, &filesystem[0], uint32(len(filesystem))); err != nil {
		return err
	}
	if !supportedFilesystem(windows.UTF16ToString(filesystem[:])) {
		return errUnsupportedVolume
	}
	return nil
}

// localDrive excludes mapped network drives even when they have a drive letter.
func localDrive(kind uint32) bool {
	switch kind {
	case windows.DRIVE_FIXED, windows.DRIVE_REMOVABLE, windows.DRIVE_RAMDISK, windows.DRIVE_CDROM:
		return true
	}
	return false
}

func supportedFilesystem(name string) bool {
	return strings.EqualFold(name, "NTFS") || strings.EqualFold(name, "ReFS")
}
