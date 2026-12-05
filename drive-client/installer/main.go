//go:build windows

package main

import (
	_ "embed"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"jeconas-finderlib"
)

//go:embed payload/JecoNASSync.exe
var appPayload []byte

const (
	appName       = "JecoNAS Sync"
	appVersion    = "1.15.0"
	legacyAppName = "JecoBackUp Drive"
	mbOK          = 0x00000000
	mbYesNo       = 0x00000004
	mbIconInfo    = 0x00000040
	mbIconErr     = 0x00000010
	idYes         = 6
)

var (
	user32          = syscall.NewLazyDLL("user32.dll")
	procMessageBoxW = user32.NewProc("MessageBoxW")
)

func sys32(rel string) string {
	sr := os.Getenv("SystemRoot")
	if sr == "" {
		sr = `C:\Windows`
	}
	return filepath.Join(sr, "System32", rel)
}

func msgBox(title, text string, flags uint32) int {
	t, _ := syscall.UTF16PtrFromString(title)
	m, _ := syscall.UTF16PtrFromString(text)
	r, _, _ := procMessageBoxW.Call(0, uintptr(unsafe.Pointer(m)), uintptr(unsafe.Pointer(t)), uintptr(flags))
	return int(r)
}

func runHidden(exe string, args ...string) {
	cmd := exec.Command(exe, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	_ = cmd.Run()
}

func installBase() string {
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		base, _ = os.UserConfigDir()
	}
	return base
}

func installDir() string {
	return filepath.Join(installBase(), "JecoNASSync")
}

func createShortcut(lnkPath, target, args string) {
	_ = os.MkdirAll(filepath.Dir(lnkPath), 0o755)
	ps := "$ws=New-Object -ComObject WScript.Shell;$s=$ws.CreateShortcut($env:JN_LNK);$s.TargetPath=$env:JN_TGT;$s.Arguments=$env:JN_ARGS;$s.WorkingDirectory=(Split-Path $env:JN_TGT);$s.IconLocation=\"$($env:JN_TGT),0\";$s.Save()"
	cmd := exec.Command(sys32(`WindowsPowerShell\v1.0\powershell.exe`), "-NoProfile", "-ExecutionPolicy", "Bypass", "-Command", ps)
	cmd.Env = append(os.Environ(), "JN_LNK="+lnkPath, "JN_TGT="+target, "JN_ARGS="+args)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	_ = cmd.Run()
}

func migrateLegacyInstall(base, newDir string) {
	legacyDir := filepath.Join(base, "JecoBackUpDrive")
	for _, fn := range []string{"config.json", "state.json"} {
		dst := filepath.Join(newDir, fn)
		if _, err := os.Stat(dst); err == nil {
			continue
		}
		if data, err := os.ReadFile(filepath.Join(legacyDir, fn)); err == nil {
			_ = os.WriteFile(dst, data, 0o600)
		}
	}
	regExe := sys32("reg.exe")
	runHidden(regExe, "delete", `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`, "/v", "JecoBackUpDrive", "/f")
	runHidden(regExe, "delete", `HKCU\Software\Microsoft\Windows\CurrentVersion\Uninstall\JecoBackUpDrive`, "/f")
	if appData := os.Getenv("APPDATA"); appData != "" {
		_ = os.Remove(filepath.Join(appData, "Microsoft", "Windows", "Start Menu", "Programs", legacyAppName+".lnk"))
	}
	if home, err := os.UserHomeDir(); err == nil {
		_ = os.Remove(filepath.Join(home, "Desktop", legacyAppName+".lnk"))
	}
	_ = os.RemoveAll(legacyDir)
}

func doInstall(silent bool) {
	base := installBase()
	dir := installDir()
	if !silent {
		ans := msgBox(
			"Instalador de "+appName,
			fmt.Sprintf("Se instalara %s %s en:\n%s\n\n- Icono en la bandeja del sistema\n- Inicio automatico con Windows\n- Accesos directos en Menu Inicio y Escritorio\n- Desinstalador en Aplicaciones instaladas\n\n¿Deseas continuar?", appName, appVersion, dir),
			mbYesNo|mbIconInfo,
		)
		if ans != idYes {
			return
		}
	}
	runHidden(sys32("taskkill.exe"), "/F", "/IM", "JecoNASSync.exe")
	runHidden(sys32("taskkill.exe"), "/F", "/IM", "JecoBackUpDrive.exe")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		if !silent {
			msgBox("Error de instalacion", "No se pudo crear la carpeta:\n"+err.Error(), mbOK|mbIconErr)
		}
		return
	}
	migrateLegacyInstall(base, dir)
	_ = finderlib.CleanBrowserAppSessions(filepath.Join(dir, "edge-app"))

	appExe := filepath.Join(dir, "JecoNASSync.exe")
	if err := os.WriteFile(appExe, appPayload, 0o755); err != nil {
		if !silent {
			msgBox("Error de instalacion", "No se pudo escribir JecoNASSync.exe:\n"+err.Error(), mbOK|mbIconErr)
		}
		return
	}
	if selfPath, err := os.Executable(); err == nil {
		if selfBytes, err := os.ReadFile(selfPath); err == nil {
			_ = os.WriteFile(filepath.Join(dir, "Uninstall.exe"), selfBytes, 0o755)
		}
	}
	if appData := os.Getenv("APPDATA"); appData != "" {
		createShortcut(filepath.Join(appData, "Microsoft", "Windows", "Start Menu", "Programs", appName+".lnk"), appExe, "--open")
	}
	if home, err := os.UserHomeDir(); err == nil {
		createShortcut(filepath.Join(home, "Desktop", appName+".lnk"), appExe, "--open")
	}
	regExe := sys32("reg.exe")
	runHidden(regExe, "add", `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`, "/v", "JecoNASSync", "/t", "REG_SZ", "/d", fmt.Sprintf(`"%s"`, appExe), "/f")
	uninstKey := `HKCU\Software\Microsoft\Windows\CurrentVersion\Uninstall\JecoNASSync`
	uninstCmd := fmt.Sprintf(`"%s" --uninstall`, filepath.Join(dir, "Uninstall.exe"))
	runHidden(regExe, "add", uninstKey, "/v", "DisplayName", "/t", "REG_SZ", "/d", appName, "/f")
	runHidden(regExe, "add", uninstKey, "/v", "DisplayIcon", "/t", "REG_SZ", "/d", appExe, "/f")
	runHidden(regExe, "add", uninstKey, "/v", "DisplayVersion", "/t", "REG_SZ", "/d", appVersion, "/f")
	runHidden(regExe, "add", uninstKey, "/v", "Publisher", "/t", "REG_SZ", "/d", "JecoNAS", "/f")
	runHidden(regExe, "add", uninstKey, "/v", "InstallLocation", "/t", "REG_SZ", "/d", dir, "/f")
	runHidden(regExe, "add", uninstKey, "/v", "UninstallString", "/t", "REG_SZ", "/d", uninstCmd, "/f")
	runHidden(regExe, "add", uninstKey, "/v", "NoModify", "/t", "REG_DWORD", "/d", "1", "/f")
	runHidden(regExe, "add", uninstKey, "/v", "NoRepair", "/t", "REG_DWORD", "/d", "1", "/f")

	_ = exec.Command(appExe, "--open").Start()
	if !silent {
		msgBox(appName+" instalado", appName+" se ha instalado correctamente y ya esta ejecutandose en la bandeja del sistema.\n\nSe abrira la ventana de "+appName+" para vincular tu JecoNAS.", mbOK|mbIconInfo)
	}
}

func doUninstall() {
	ans := msgBox("Desinstalar "+appName, "¿Seguro que deseas desinstalar "+appName+"?\n(Se eliminara el programa y sus credenciales guardadas. Tus archivos sincronizados NO se borraran.)", mbYesNo|mbIconInfo)
	if ans != idYes {
		return
	}
	runHidden(sys32("taskkill.exe"), "/F", "/IM", "JecoNASSync.exe")
	runHidden(sys32("taskkill.exe"), "/F", "/IM", "JecoBackUpDrive.exe")
	regExe := sys32("reg.exe")
	runHidden(regExe, "delete", `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`, "/v", "JecoNASSync", "/f")
	runHidden(regExe, "delete", `HKCU\Software\Microsoft\Windows\CurrentVersion\Uninstall\JecoNASSync`, "/f")
	if appData := os.Getenv("APPDATA"); appData != "" {
		_ = os.Remove(filepath.Join(appData, "Microsoft", "Windows", "Start Menu", "Programs", appName+".lnk"))
	}
	if home, err := os.UserHomeDir(); err == nil {
		_ = os.Remove(filepath.Join(home, "Desktop", appName+".lnk"))
	}
	dir := installDir()
	_ = os.Remove(filepath.Join(dir, "JecoNASSync.exe"))
	_ = os.Remove(filepath.Join(dir, "config.json"))
	_ = os.Remove(filepath.Join(dir, "state.json"))
	msgBox(appName+" desinstalado", appName+" se ha desinstalado correctamente.", mbOK|mbIconInfo)
	cmd := exec.Command(sys32(`WindowsPowerShell\v1.0\powershell.exe`), "-NoProfile", "-ExecutionPolicy", "Bypass", "-Command", "Start-Sleep -Seconds 2; Remove-Item -LiteralPath $env:JBD_UNINST_DIR -Recurse -Force -ErrorAction SilentlyContinue")
	cmd.Env = append(os.Environ(), "JBD_UNINST_DIR="+dir)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	_ = cmd.Start()
}

func main() {
	_ = strings.TrimSpace("")
	silent := false
	for _, a := range os.Args[1:] {
		if a == "--uninstall" {
			doUninstall()
			return
		}
		if a == "--silent" {
			silent = true
		}
	}
	doInstall(silent)
}
