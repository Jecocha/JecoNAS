//go:build windows

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"jeconas-finderlib"
)

const (
	wmApp           = 0x8000
	wmTrayCallback  = wmApp + 1
	wmOpenUI        = wmApp + 2
	wmOpenFinder    = wmApp + 3
	wmCommand       = 0x0111
	wmDestroy       = 0x0002
	wmLButtonUp     = 0x0202
	wmRButtonUp     = 0x0205
	trayClassName   = "JecoNASSyncTrayClass"
	syncWindowTitle = "JecoNAS Sync —"
	nimAdd          = 0x00000000
	nimDelete       = 0x00000002
	nifMessage      = 0x00000001
	nifIcon         = 0x00000002
	nifTip          = 0x00000004
	mfString        = 0x00000000
	mfSeparator     = 0x00000800
	tpmRightButton  = 0x0002
	idiApplication  = 32512
	menuOpenUI      = 1001
	menuSyncNow     = 1002
	menuTogglePause = 1003
	menuQuit        = 1004
	menuFindNAS     = 1005
	menuOpenPanel   = 1006
	menuOpenSMB     = 1007
	menuWakeNAS     = 1008
)

var (
	kernel32             = syscall.NewLazyDLL("kernel32.dll")
	user32               = syscall.NewLazyDLL("user32.dll")
	shell32              = syscall.NewLazyDLL("shell32.dll")
	procGetModuleHandleW = kernel32.NewProc("GetModuleHandleW")
	procRegisterClassExW = user32.NewProc("RegisterClassExW")
	procCreateWindowExW  = user32.NewProc("CreateWindowExW")
	procDefWindowProcW   = user32.NewProc("DefWindowProcW")
	procGetMessageW      = user32.NewProc("GetMessageW")
	procTranslateMessage = user32.NewProc("TranslateMessage")
	procDispatchMessageW = user32.NewProc("DispatchMessageW")
	procPostQuitMessage  = user32.NewProc("PostQuitMessage")
	procPostMessageW     = user32.NewProc("PostMessageW")
	procLoadIconW        = user32.NewProc("LoadIconW")
	procCreatePopupMenu  = user32.NewProc("CreatePopupMenu")
	procAppendMenuW      = user32.NewProc("AppendMenuW")
	procDestroyMenu      = user32.NewProc("DestroyMenu")
	procTrackPopupMenu   = user32.NewProc("TrackPopupMenu")
	procGetCursorPos     = user32.NewProc("GetCursorPos")
	procSetForegroundWin = user32.NewProc("SetForegroundWindow")
	procShellNotifyIconW = shell32.NewProc("Shell_NotifyIconW")
)

type wndClassExW struct {
	Size       uint32
	Style      uint32
	WndProc    uintptr
	ClsExtra   int32
	WndExtra   int32
	Instance   syscall.Handle
	Icon       syscall.Handle
	Cursor     syscall.Handle
	Background syscall.Handle
	MenuName   *uint16
	ClassName  *uint16
	IconSm     syscall.Handle
}

type point struct{ X, Y int32 }
type msg struct {
	Hwnd    syscall.Handle
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      point
}

type notifyIconDataW struct {
	CbSize           uint32
	Hwnd             syscall.Handle
	UID              uint32
	UFlags           uint32
	UCallbackMessage uint32
	HIcon            syscall.Handle
	SzTip            [64]uint16
}

var (
	trayNID           notifyIconDataW
	openBrowserMu     sync.Mutex
	lastBrowserLaunch time.Time
)

func ensureSingleInstance() bool {
	return finderlib.EnsureSingleInstance("Local\\JecoNASSyncSingleInstance")
}

func signalExistingInstance() bool {
	if finderlib.SignalTrayWindow(trayClassName, wmOpenUI) {
		return true
	}
	return finderlib.FocusWindowByTitle(syncWindowTitle)
}

func sys32Exe(rel string) string {
	sr := os.Getenv("SystemRoot")
	if sr == "" {
		sr = `C:\Windows`
	}
	return filepath.Join(sr, "System32", rel)
}

func driveAppProfileDir() string {
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		base = os.TempDir()
	}
	dir := filepath.Join(base, "JecoNASSync", "edge-app")
	_ = os.MkdirAll(dir, 0o700)
	return dir
}

func openBrowser(url string) {
	if strings.Contains(url, "#finder") {
		setPendingUITab("finder")
	}
	openBrowserMu.Lock()
	defer openBrowserMu.Unlock()
	if finderlib.FocusWindowByTitle(syncWindowTitle) {
		return
	}
	if !lastBrowserLaunch.IsZero() && time.Since(lastBrowserLaunch) < 3*time.Second {
		return
	}
	profDir := driveAppProfileDir()
	_ = finderlib.CleanBrowserAppSessions(profDir)
	args := []string{
		"--user-data-dir=" + profDir,
		"--app=" + url,
		"--window-size=980,790",
		"--no-first-run",
		"--no-default-browser-check",
		"--disable-session-crashed-bubble",
		"--disable-background-mode",
		"--disable-features=msEdgeSidebarV2",
	}
	var progDirs []string
	for _, k := range []string{"ProgramFiles(x86)", "ProgramFiles"} {
		if v := os.Getenv(k); v != "" {
			progDirs = append(progDirs, v)
		}
	}
	for _, base := range progDirs {
		ep := filepath.Join(base, `Microsoft\Edge\Application\msedge.exe`)
		if _, err := os.Stat(ep); err == nil {
			if err := exec.Command(ep, args...).Start(); err == nil {
				lastBrowserLaunch = time.Now()
				return
			}
		}
	}
	for _, base := range progDirs {
		cp := filepath.Join(base, `Google\Chrome\Application\chrome.exe`)
		if _, err := os.Stat(cp); err == nil {
			if err := exec.Command(cp, args...).Start(); err == nil {
				lastBrowserLaunch = time.Now()
				return
			}
		}
	}
	if err := exec.Command(sys32Exe("rundll32.exe"), "url.dll,FileProtocolHandler", url).Start(); err == nil {
		lastBrowserLaunch = time.Now()
	}
}

func showTrayMenu(hwnd syscall.Handle) {
	menu, _, _ := procCreatePopupMenu.Call()
	if menu == 0 {
		return
	}
	defer procDestroyMenu.Call(menu)
	addItem := func(id uintptr, text string) {
		p, _ := syscall.UTF16PtrFromString(text)
		procAppendMenuW.Call(menu, mfString, id, uintptr(unsafe.Pointer(p)))
	}
	addItem(menuOpenUI, "Abrir JecoNAS Sync")
	addItem(menuFindNAS, "Buscar NAS en la red")
	host, mac := configuredNASHostAndMAC()
	if host != "" {
		addItem(menuOpenPanel, "Abrir Panel Web ("+host+")")
		addItem(menuOpenSMB, "Abrir carpeta SMB (\\\\"+host+")")
	}
	if mac != "" {
		addItem(menuWakeNAS, "Despertar NAS (WoL)")
	}
	procAppendMenuW.Call(menu, mfSeparator, 0, 0)
	addItem(menuSyncNow, "Sincronizar ahora")
	if isPaused() {
		addItem(menuTogglePause, "Reanudar sincronización")
	} else {
		addItem(menuTogglePause, "Pausar sincronización")
	}
	procAppendMenuW.Call(menu, mfSeparator, 0, 0)
	addItem(menuQuit, "Salir")

	var pt point
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	procSetForegroundWin.Call(uintptr(hwnd))
	procTrackPopupMenu.Call(menu, tpmRightButton, uintptr(pt.X), uintptr(pt.Y), 0, uintptr(hwnd), 0)
	procPostMessageW.Call(uintptr(hwnd), 0, 0, 0)
}

func trayWndProc(hwnd syscall.Handle, umsg uint32, wParam, lParam uintptr) uintptr {
	switch umsg {
	case wmTrayCallback:
		switch lParam {
		case wmLButtonUp:
			openBrowser(localUIURL)
		case wmRButtonUp:
			showTrayMenu(hwnd)
		}
		return 0
	case wmOpenUI:
		openBrowser(localUIURL)
		return 0
	case wmOpenFinder:
		openBrowser(localUIURL + "#finder")
		return 0
	case wmCommand:
		switch wParam & 0xffff {
		case menuOpenUI:
			openBrowser(localUIURL)
		case menuFindNAS:
			openBrowser(localUIURL + "#finder")
		case menuOpenPanel:
			cfgMu.Lock()
			srvURL := appCfg.ServerURL
			cfgMu.Unlock()
			if clean, err := normalizeServerURL(srvURL); err == nil {
				_ = finderlib.OpenDefaultBrowser(clean)
			}
		case menuOpenSMB:
			host, _ := configuredNASHostAndMAC()
			if host != "" {
				_ = finderlib.OpenSMB(host)
			}
		case menuWakeNAS:
			_, mac := configuredNASHostAndMAC()
			if mac != "" {
				if err := finderlib.SendWakeOnLAN(mac); err == nil {
					addLog("-", "INFO", mac, "Paquete Wake-on-LAN enviado desde la bandeja")
				} else {
					addLog("-", "ERROR", mac, "Error WoL: "+err.Error())
				}
			}
		case menuSyncNow:
			triggerSyncNow()
		case menuTogglePause:
			togglePause()
		case menuQuit:
			finderlib.CloseWindowByTitle(syncWindowTitle)
			procShellNotifyIconW.Call(nimDelete, uintptr(unsafe.Pointer(&trayNID)))
			procDestroyWindow.Call(uintptr(hwnd))
			procPostQuitMessage.Call(0)
			go shutdownLocalUIAndExit()
		}
		return 0
	case wmDestroy:
		procShellNotifyIconW.Call(nimDelete, uintptr(unsafe.Pointer(&trayNID)))
		procPostQuitMessage.Call(0)
		return 0
	}
	ret, _, _ := procDefWindowProcW.Call(uintptr(hwnd), uintptr(umsg), wParam, lParam)
	return ret
}

func runTrayLoop() {
	hInst, _, _ := procGetModuleHandleW.Call(0)
	clsName, _ := syscall.UTF16PtrFromString(trayClassName)
	icon, _, _ := procLoadIconW.Call(hInst, 1)
	if icon == 0 {
		icon, _, _ = procLoadIconW.Call(0, idiApplication)
	}
	wc := wndClassExW{
		Size: uint32(unsafe.Sizeof(wndClassExW{})), WndProc: syscall.NewCallback(trayWndProc),
		Instance: syscall.Handle(hInst), Icon: syscall.Handle(icon), IconSm: syscall.Handle(icon), ClassName: clsName,
	}
	procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	hwnd, _, _ := procCreateWindowExW.Call(0, uintptr(unsafe.Pointer(clsName)), uintptr(unsafe.Pointer(clsName)), 0, 0, 0, 0, 0, 0, 0, hInst, 0)
	trayNID = notifyIconDataW{
		CbSize: uint32(unsafe.Sizeof(notifyIconDataW{})), Hwnd: syscall.Handle(hwnd),
		UID: 1, UFlags: nifMessage | nifIcon | nifTip, UCallbackMessage: wmTrayCallback, HIcon: syscall.Handle(icon),
	}
	tip, _ := syscall.UTF16FromString("JecoNAS Sync — Sincronización JecoNAS")
	copy(trayNID.SzTip[:], tip)
	procShellNotifyIconW.Call(nimAdd, uintptr(unsafe.Pointer(&trayNID)))
	var m msg
	for {
		ret, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(ret) <= 0 {
			break
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
}
