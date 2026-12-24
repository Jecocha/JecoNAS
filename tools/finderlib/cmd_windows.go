//go:build windows

package finderlib

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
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
	k32                      = syscall.NewLazyDLL("kernel32.dll")
	u32                      = syscall.NewLazyDLL("user32.dll")
	pCreateMutexW            = k32.NewProc("CreateMutexW")
	pGetCurrentThreadId      = k32.NewProc("GetCurrentThreadId")
	pEnumWindows             = u32.NewProc("EnumWindows")
	pIsWindowVisible         = u32.NewProc("IsWindowVisible")
	pGetWindowTextW          = u32.NewProc("GetWindowTextW")
	pIsIconic                = u32.NewProc("IsIconic")
	pShowWindow              = u32.NewProc("ShowWindow")
	pBringWindowToTop        = u32.NewProc("BringWindowToTop")
	pSetForeground           = u32.NewProc("SetForegroundWindow")
	pGetForegroundWindow     = u32.NewProc("GetForegroundWindow")
	pGetWindowThreadProcId   = u32.NewProc("GetWindowThreadProcessId")
	pAttachThreadInput       = u32.NewProc("AttachThreadInput")
	pSetWindowPos            = u32.NewProc("SetWindowPos")
	pAllowSetForegroundWin   = u32.NewProc("AllowSetForegroundWindow")
	pFindWindowW             = u32.NewProc("FindWindowW")
	pPostMessageW            = u32.NewProc("PostMessageW")

	enumMu      sync.Mutex
	enumOnce    sync.Once
	enumCb      uintptr
	enumCloseCb uintptr
	enumTarget  string
	enumFound   bool
	enumClosed  int
)

const wmCloseMsg = 0x0010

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
				fgWin, _, _ := pGetForegroundWindow.Call()
				curTID, _, _ := pGetCurrentThreadId.Call()
				var fgTID uintptr
				if fgWin != 0 {
					fgTID, _, _ = pGetWindowThreadProcId.Call(fgWin, 0)
				}
				attached := false
				if fgTID != 0 && fgTID != curTID {
					if r, _, _ := pAttachThreadInput.Call(curTID, fgTID, 1); r != 0 {
						attached = true
					}
				}
				if ic, _, _ := pIsIconic.Call(hwnd); ic != 0 {
					pShowWindow.Call(hwnd, 9) // SW_RESTORE
				} else {
					pShowWindow.Call(hwnd, 5) // SW_SHOW
				}
				const swpNoMoveSizeShow = 0x0002 | 0x0001 | 0x0040
				pSetWindowPos.Call(hwnd, ^uintptr(0), 0, 0, 0, 0, swpNoMoveSizeShow) // HWND_TOPMOST
				pSetWindowPos.Call(hwnd, ^uintptr(1), 0, 0, 0, 0, swpNoMoveSizeShow) // HWND_NOTOPMOST
				pBringWindowToTop.Call(hwnd)
				pSetForeground.Call(hwnd)
				if attached {
					pAttachThreadInput.Call(curTID, fgTID, 0)
				}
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

var enumCloseOnce sync.Once

// CloseWindowByTitle posts WM_CLOSE to all visible top-level windows whose title contains substr.
func CloseWindowByTitle(substr string) int {
	if strings.TrimSpace(substr) == "" {
		return 0
	}
	enumMu.Lock()
	defer enumMu.Unlock()

	enumCloseOnce.Do(func() {
		enumCloseCb = syscall.NewCallback(func(hwnd, _ uintptr) uintptr {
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
				pPostMessageW.Call(hwnd, wmCloseMsg, 0, 0)
				enumClosed++
			}
			return 1
		})
	})

	enumTarget = strings.ToLower(substr)
	enumClosed = 0
	pEnumWindows.Call(enumCloseCb, 0)
	return enumClosed
}

// SignalTrayWindow sends an asynchronous message to a hidden tray window identified by its Win32 class name.
func SignalTrayWindow(className string, msg uint32) bool {
	cls, err := syscall.UTF16PtrFromString(className)
	if err != nil {
		return false
	}
	hwnd, _, _ := pFindWindowW.Call(uintptr(unsafe.Pointer(cls)), 0)
	if hwnd == 0 {
		return false
	}
	pAllowSetForegroundWin.Call(^uintptr(0)) // ASFW_ANY
	pPostMessageW.Call(hwnd, uintptr(msg), 0, 0)
	return true
}

// OpenDefaultBrowser opens a validated private LAN panel URL in the user's normal default browser.
func OpenDefaultBrowser(rawURL string) error {
	cleanURL, ok := ValidatePrivatePanelURL(rawURL)
	if !ok {
		return fmt.Errorf("URL de panel inválida: %s", rawURL)
	}
	sr := os.Getenv("SystemRoot")
	if sr == "" {
		sr = `C:\Windows`
	}
	rundll := filepath.Join(sr, "System32", "rundll32.exe")
	return exec.Command(rundll, "url.dll,FileProtocolHandler", cleanURL).Start()
}

// OpenSMB opens the UNC share root in Windows Explorer for a validated private IPv4 address.
func OpenSMB(ip string) error {
	cleanIP, ok := IsValidPrivateIPv4(ip)
	if !ok {
		return fmt.Errorf("IP privada inválida para SMB: %s", ip)
	}
	sr := os.Getenv("SystemRoot")
	if sr == "" {
		sr = `C:\Windows`
	}
	return exec.Command(filepath.Join(sr, "explorer.exe"), `\\`+cleanIP.String()).Start()
}
