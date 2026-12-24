//go:build !windows

package finderlib

import (
	"errors"
	"os/exec"
)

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

// CloseWindowByTitle is a no-op outside Windows.
func CloseWindowByTitle(_ string) int {
	return 0
}

// SignalTrayWindow is a no-op outside Windows.
func SignalTrayWindow(_ string, _ uint32) bool {
	return false
}

// OpenDefaultBrowser validates the LAN panel URL and returns nil on non-Windows platforms.
func OpenDefaultBrowser(rawURL string) error {
	if _, ok := ValidatePrivatePanelURL(rawURL); !ok {
		return errors.New("URL de panel inválida")
	}
	return nil
}

// OpenSMB is a no-op outside Windows.
func OpenSMB(_ string) error {
	return nil
}
