//go:build !unix

package shell

import "os"

// checkDirectory reports why a command could not start in directory. No
// confinement exists on this platform, so only its existence is asked.
func checkDirectory(directory string) error {
	if directory == "" {
		return nil
	}
	_, err := os.Stat(directory)
	return err
}
