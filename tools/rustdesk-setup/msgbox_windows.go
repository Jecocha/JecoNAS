//go:build windows

package main

import (
	"fmt"
	"os/exec"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

var (
	modUser32     = syscall.NewLazyDLL("user32.dll")
	modShell32    = syscall.NewLazyDLL("shell32.dll")
	modWintrust   = syscall.NewLazyDLL("wintrust.dll")
	procMsgBoxW   = modUser32.NewProc("MessageBoxW")
	procShellEx   = modShell32.NewProc("ShellExecuteW")
	procWinVerify = modWintrust.NewProc("WinVerifyTrust")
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

type winGUID struct {
	Data1 uint32
	Data2 uint16
	Data3 uint16
	Data4 [8]byte
}

type winTrustFileInfo struct {
	cbStruct       uint32
	pcwszFilePath  *uint16
	hFile          syscall.Handle
	pgKnownSubject uintptr
}

type winTrustData struct {
	cbStruct            uint32
	pPolicyCallbackData uintptr
	pSIPClientData      uintptr
	dwUIChoice          uint32
	fdwRevocationChecks uint32
	dwUnionChoice       uint32
	pFile               *winTrustFileInfo
	dwStateAction       uint32
	hWVTStateData       syscall.Handle
	pwszURLReference    *uint16
	dwProvFlags         uint32
	dwUIContext         uint32
	pSignatureSettings  uintptr
}

func verifyAuthenticode(exePath string) error {
	p, err := syscall.UTF16PtrFromString(exePath)
	if err != nil {
		return err
	}
	action := winGUID{
		Data1: 0x00AAC56B,
		Data2: 0xCD44,
		Data3: 0x11d0,
		Data4: [8]byte{0x8C, 0xC2, 0x00, 0xC0, 0x4F, 0xC2, 0x95, 0xEE},
	}
	fi := winTrustFileInfo{
		cbStruct:      uint32(unsafe.Sizeof(winTrustFileInfo{})),
		pcwszFilePath: p,
	}
	dt := winTrustData{
		cbStruct:            uint32(unsafe.Sizeof(winTrustData{})),
		dwUIChoice:          2, // WTD_UI_NONE
		fdwRevocationChecks: 1, // WTD_REVOKE_WHOLECHAIN
		dwUnionChoice:       1, // WTD_CHOICE_FILE
		pFile:               &fi,
		dwStateAction:       1, // WTD_STATEACTION_VERIFY
	}
	r, _, _ := procWinVerify.Call(0, uintptr(unsafe.Pointer(&action)), uintptr(unsafe.Pointer(&dt)))
	dt.dwStateAction = 2 // WTD_STATEACTION_CLOSE
	_, _, _ = procWinVerify.Call(0, uintptr(unsafe.Pointer(&action)), uintptr(unsafe.Pointer(&dt)))
	if r != 0 {
		return fmt.Errorf("firma Authenticode inválida o ausente (0x%08X)", uint32(r))
	}
	return nil
}
