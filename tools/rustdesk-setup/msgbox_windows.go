//go:build windows

package main

import (
	"os/exec"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

var (
	modUser32   = syscall.NewLazyDLL("user32.dll")
	modShell32  = syscall.NewLazyDLL("shell32.dll")
	procMsgBoxW = modUser32.NewProc("MessageBoxW")
	procShellEx = modShell32.NewProc("ShellExecuteW")
)

const (
	mbOK              = 0x00000000
	mbIconError       = 0x00000010
	mbIconWarning     = 0x00000030
	mbIconInformation = 0x00000040
	mbTopMost         = 0x00040000
	createNoWindow    = 0x08000000
)

func showMessageBox(title, text string, isError bool) {
	tPtr, _ := syscall.UTF16PtrFromString(title)
	mPtr, _ := syscall.UTF16PtrFromString(text)
	flags := uintptr(mbOK | mbTopMost)
	if isError {
		flags |= mbIconError
	} else {
		flags |= mbIconInformation
	}
	_, _, _ = procMsgBoxW.Call(0, uintptr(unsafe.Pointer(mPtr)), uintptr(unsafe.Pointer(tPtr)), flags)
}

func runHiddenCmd(name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func startDetachedCmd(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
	return cmd.Start()
}

func runElevatedInstaller(exePath, params string) error {
	verbPtr, _ := syscall.UTF16PtrFromString("runas")
	filePtr, _ := syscall.UTF16PtrFromString(exePath)
	paramPtr, _ := syscall.UTF16PtrFromString(params)
	ret, _, err := procShellEx.Call(
		0,
		uintptr(unsafe.Pointer(verbPtr)),
		uintptr(unsafe.Pointer(filePtr)),
		uintptr(unsafe.Pointer(paramPtr)),
		0,
		1,
	)
	if ret <= 32 {
		if err != nil && err != syscall.Errno(0) {
			return err
		}
		return syscall.Errno(ret)
	}
	// Esperar hasta 90 s a que aparezca rustdesk.exe tras la elevacion UAC
	for i := 0; i < 90; i++ {
		if findRustDeskExe() != "" {
			return nil
		}
		time.Sleep(1 * time.Second)
	}
	return nil
}

func showWarningBox(title, text string) {
	tPtr, _ := syscall.UTF16PtrFromString(title)
	mPtr, _ := syscall.UTF16PtrFromString(text)
	flags := uintptr(mbOK | mbTopMost | mbIconWarning)
	_, _, _ = procMsgBoxW.Call(0, uintptr(unsafe.Pointer(mPtr)), uintptr(unsafe.Pointer(tPtr)), flags)
}
