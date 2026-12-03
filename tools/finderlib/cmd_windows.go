//go:build windows

package finderlib

import (
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"unsafe"
)

func hiddenCommand(name string, args ...string) *exec.Cmd {
	cmd := exec.Command(name, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	return cmd
}

var (
	k32              = syscall.NewLazyDLL("kernel32.dll")
	u32              = syscall.NewLazyDLL("user32.dll")
	pCreateMutexW    = k32.NewProc("CreateMutexW")
	pEnumWindows     = u32.NewProc("EnumWindows")
	pIsWindowVisible = u32.NewProc("IsWindowVisible")
	pGetWindowTextW  = u32.NewProc("GetWindowTextW")
	pIsIconic        = u32.NewProc("IsIconic")
	pShowWindow      = u32.NewProc("ShowWindow")
	pSetForeground   = u32.NewProc("SetForegroundWindow")

	enumMu     sync.Mutex
	enumOnce   sync.Once
	enumCb     uintptr
	enumTarget string
	enumFound  bool
)

// EnsureSingleInstance creates a named Windows mutex and returns true only for the first instance.
func EnsureSingleInstance(mutexName string) bool {
	name, _ := syscall.UTF16PtrFromString(mutexName)
	h, _, err := pCreateMutexW.Call(0, 0, uintptr(unsafe.Pointer(name)))
	if h == 0 {
		return true
	}
	return err != syscall.Errno(183) // ERROR_ALREADY_EXISTS
}

// FocusWindowByTitle restores and focuses the first visible top-level window whose title contains substr.
func FocusWindowByTitle(substr string) bool {
	if strings.TrimSpace(substr) == "" {
		return false
	}
	enumMu.Lock()
	defer enumMu.Unlock()

	enumOnce.Do(func() {
		enumCb = syscall.NewCallback(func(hwnd, _ uintptr) uintptr {
			vis, _, _ := pIsWindowVisible.Call(hwnd)
			if vis == 0 {
				return 1
			}
			var buf [256]uint16
			n, _, _ := pGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
			if n == 0 {
				return 1
			}
			title := syscall.UTF16ToString(buf[:n])
			if strings.Contains(strings.ToLower(title), enumTarget) {
				if ic, _, _ := pIsIconic.Call(hwnd); ic != 0 {
					pShowWindow.Call(hwnd, 9) // SW_RESTORE
				}
				pSetForeground.Call(hwnd)
				enumFound = true
				return 0
			}
			return 1
		})
	})

	enumTarget = strings.ToLower(substr)
	enumFound = false
	pEnumWindows.Call(enumCb, 0)
	return enumFound
}

// OpenSMB opens the UNC share root in Windows Explorer for a validated private IPv4 address.
func OpenSMB(ip string) error {
	return exec.Command("explorer.exe", `\\`+ip).Start()
}
