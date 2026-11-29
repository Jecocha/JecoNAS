//go:build windows

package main

import (
	"runtime"
	"syscall"
	"unsafe"
)

type comGUID struct {
	Data1 uint32
	Data2 uint16
	Data3 uint16
	Data4 [8]byte
}

var (
	ole32               = syscall.NewLazyDLL("ole32.dll")
	procCoInitializeEx  = ole32.NewProc("CoInitializeEx")
	procCoUninitialize  = ole32.NewProc("CoUninitialize")
	procCoCreateInst    = ole32.NewProc("CoCreateInstance")
	procCoTaskMemFree   = ole32.NewProc("CoTaskMemFree")
	procDestroyWindow   = user32.NewProc("DestroyWindow")

	clsidFileOpenDialog = comGUID{0xDC1C5A9C, 0xE88A, 0x4DDE, [8]byte{0xA5, 0xA1, 0x60, 0xF8, 0x2A, 0x20, 0xAE, 0xF7}}
	iidIFileOpenDialog  = comGUID{0xD57C7288, 0xD4AD, 0x4768, [8]byte{0xBE, 0x02, 0x9D, 0x96, 0x95, 0x32, 0xD9, 0x60}}
)

const (
	coinitApartmentThreaded = 0x2
	coinitDisableOLE1DDE    = 0x4
	clsctxAll               = 0x17
	fosPickFolders          = 0x00000020
	fosForceFilesystem      = 0x00000040
	fosPathMustExist        = 0x00000800
	sigdnFileSysPath        = 0x80058000
	wsExTopMost             = 0x00000008
	wsExToolWindow          = 0x00000080
	wsPopup                 = 0x80000000
)

type comUnknown struct {
	vtbl *[32]uintptr
}

func utf16PtrToString(p *uint16) string {
	if p == nil {
		return ""
	}
	var buf []uint16
	for ptr := unsafe.Pointer(p); ; ptr = unsafe.Add(ptr, 2) {
		v := *(*uint16)(ptr)
		if v == 0 {
			break
		}
		buf = append(buf, v)
		if len(buf) > 32768 {
			break
		}
	}
	return syscall.UTF16ToString(buf)
}

// pickFolderNative abre al instante el selector nativo IFileOpenDialog de Windows en primer plano.
func pickFolderNative(title string) string {
	ch := make(chan string, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()

		hr, _, _ := procCoInitializeEx.Call(0, coinitApartmentThreaded|coinitDisableOLE1DDE)
		if hr == 0 || hr == 1 {
			defer procCoUninitialize.Call()
		}

		clsStatic, _ := syscall.UTF16PtrFromString("STATIC")
		hInst, _, _ := procGetModuleHandleW.Call(0)
		owner, _, _ := procCreateWindowExW.Call(
			wsExTopMost|wsExToolWindow,
			uintptr(unsafe.Pointer(clsStatic)),
			0,
			wsPopup,
			0, 0, 0, 0,
			0, 0, hInst, 0,
		)
		if owner != 0 {
			defer procDestroyWindow.Call(owner)
			procSetForegroundWin.Call(owner)
		}

		var dlg *comUnknown
		hr, _, _ = procCoCreateInst.Call(
			uintptr(unsafe.Pointer(&clsidFileOpenDialog)),
			0,
			clsctxAll,
			uintptr(unsafe.Pointer(&iidIFileOpenDialog)),
			uintptr(unsafe.Pointer(&dlg)),
		)
		if hr != 0 || dlg == nil {
			ch <- ""
			return
		}
		defer syscall.SyscallN(dlg.vtbl[2], uintptr(unsafe.Pointer(dlg))) // Release

		var opts uint32
		if r, _, _ := syscall.SyscallN(dlg.vtbl[10], uintptr(unsafe.Pointer(dlg)), uintptr(unsafe.Pointer(&opts))); r == 0 {
			_, _, _ = syscall.SyscallN(dlg.vtbl[9], uintptr(unsafe.Pointer(dlg)), uintptr(opts|fosPickFolders|fosForceFilesystem|fosPathMustExist))
		}
		if title != "" {
			tPtr, _ := syscall.UTF16PtrFromString(title)
			_, _, _ = syscall.SyscallN(dlg.vtbl[17], uintptr(unsafe.Pointer(dlg)), uintptr(unsafe.Pointer(tPtr)))
		}

		hr, _, _ = syscall.SyscallN(dlg.vtbl[3], uintptr(unsafe.Pointer(dlg)), owner) // Show
		if hr != 0 {
			ch <- ""
			return
		}

		var item *comUnknown
		hr, _, _ = syscall.SyscallN(dlg.vtbl[20], uintptr(unsafe.Pointer(dlg)), uintptr(unsafe.Pointer(&item))) // GetResult
		if hr != 0 || item == nil {
			ch <- ""
			return
		}
		defer syscall.SyscallN(item.vtbl[2], uintptr(unsafe.Pointer(item))) // Release

		var pszPath *uint16
		hr, _, _ = syscall.SyscallN(item.vtbl[5], uintptr(unsafe.Pointer(item)), sigdnFileSysPath, uintptr(unsafe.Pointer(&pszPath))) // GetDisplayName
		if hr != 0 || pszPath == nil {
			ch <- ""
			return
		}
		defer procCoTaskMemFree.Call(uintptr(unsafe.Pointer(pszPath)))

		ch <- utf16PtrToString(pszPath)
	}()
	return <-ch
}
