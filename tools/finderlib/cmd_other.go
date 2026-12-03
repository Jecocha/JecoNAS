//go:build !windows

package finderlib

import "os/exec"

func hiddenCommand(name string, args ...string) *exec.Cmd {
	return exec.Command(name, args...)
}

// EnsureSingleInstance returns true on non-Windows platforms.
func EnsureSingleInstance(_ string) bool {
	return true
}

// FocusWindowByTitle is a no-op outside Windows.
func FocusWindowByTitle(_ string) bool {
	return false
}

// OpenSMB is a no-op outside Windows.
func OpenSMB(_ string) error {
	return nil
}
