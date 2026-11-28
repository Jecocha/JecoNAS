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
)

//go:embed payload/JecoBackUpDrive.exe
var appPayload []byte

const (
	appName    = "JecoBackUp Drive"
	appVersion = "7.0.5"
	mbOK       = 0x00000000
	mbYesNo    = 0x00000004
	mbIconInfo = 0x00000040
	mbIconErr  = 0x00000010
	idYes      = 6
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

func msgBox(title, text string, flags uintptr) int {
	t, _ := syscall.UTF16PtrFromString(title)
	m, _ := syscall.UTF16PtrFromString(text)
	r, _, _ := procMessageBoxW.Call(0, uintptr(unsafe.Pointer(m)), uintptr(unsafe.Pointer(t)), flags)
	return int(r)
}

func runHidden(exePath string, args ...string) {
	cmd := exec.Command(exePath, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	_ = cmd.Run()
}

func installDir() string {
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		base, _ = os.UserConfigDir()
	}
	return filepath.Join(base, "JecoBackUpDrive")
}

func createShortcut(lnkPath, targetPath, args string) {
	esc := func(s string) string { return strings.ReplaceAll(s, "'", "''") }
	ps := fmt.Sprintf(
		"$ws = New-Object -ComObject WScript.Shell; $s = $ws.CreateShortcut('%s'); $s.TargetPath = '%s'; $s.Arguments = '%s'; $s.WorkingDirectory = '%s'; $s.Save()",
		esc(lnkPath), esc(targetPath), esc(args), esc(filepath.Dir(targetPath)),
	)
	runHidden(sys32(`WindowsPowerShell\v1.0\powershell.exe`), "-NoProfile", "-ExecutionPolicy", "Bypass", "-Command", ps)
}

func doInstall() {
	dir := installDir()
	ans := msgBox(
		"Instalador de "+appName,
		fmt.Sprintf("Se instalara %s %s en:\n%s\n\n- Icono en la bandeja del sistema\n- Inicio automatico con Windows\n- Accesos directos en Menu Inicio y Escritorio\n- Desinstalador en Aplicaciones instaladas\n\n¿Deseas continuar?", appName, appVersion, dir),
		mbYesNo|mbIconInfo,
	)
	if ans != idYes {
		return
	}
	runHidden(sys32("taskkill.exe"), "/F", "/IM", "JecoBackUpDrive.exe")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		msgBox("Error de instalacion", "No se pudo crear la carpeta:\n"+err.Error(), mbOK|mbIconErr)
		return
	}
	appExe := filepath.Join(dir, "JecoBackUpDrive.exe")
	if err := os.WriteFile(appExe, appPayload, 0o755); err != nil {
		msgBox("Error de instalacion", "No se pudo escribir JecoBackUpDrive.exe:\n"+err.Error(), mbOK|mbIconErr)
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
	runHidden(regExe, "add", `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`, "/v", "JecoBackUpDrive", "/t", "REG_SZ", "/d", fmt.Sprintf(`"%s"`, appExe), "/f")
	uninstKey := `HKCU\Software\Microsoft\Windows\CurrentVersion\Uninstall\JecoBackUpDrive`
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
	msgBox(appName+" instalado", appName+" se ha instalado correctamente y ya esta ejecutandose en la bandeja del sistema.\n\nSe abrira la configuracion en tu navegador para vincular tu JecoNAS.", mbOK|mbIconInfo)
}

func doUninstall() {
	ans := msgBox("Desinstalar "+appName, "¿Seguro que deseas desinstalar "+appName+"?\n(Se eliminara el programa y sus credenciales guardadas. Tus archivos sincronizados NO se borraran.)", mbYesNo|mbIconInfo)
	if ans != idYes {
		return
	}
	runHidden(sys32("taskkill.exe"), "/F", "/IM", "JecoBackUpDrive.exe")
	regExe := sys32("reg.exe")
	runHidden(regExe, "delete", `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`, "/v", "JecoBackUpDrive", "/f")
	runHidden(regExe, "delete", `HKCU\Software\Microsoft\Windows\CurrentVersion\Uninstall\JecoBackUpDrive`, "/f")
	if appData := os.Getenv("APPDATA"); appData != "" {
		_ = os.Remove(filepath.Join(appData, "Microsoft", "Windows", "Start Menu", "Programs", appName+".lnk"))
	}
	if home, err := os.UserHomeDir(); err == nil {
		_ = os.Remove(filepath.Join(home, "Desktop", appName+".lnk"))
	}
	dir := installDir()
	_ = os.Remove(filepath.Join(dir, "JecoBackUpDrive.exe"))
	_ = os.Remove(filepath.Join(dir, "config.json"))
	_ = os.Remove(filepath.Join(dir, "state.json"))
	msgBox(appName+" desinstalado", appName+" se ha desinstalado correctamente.", mbOK|mbIconInfo)
	// Limpieza diferida segura via variable de entorno (sin inyeccion de metacaracteres)
	cmd := exec.Command(sys32(`WindowsPowerShell\v1.0\powershell.exe`), "-NoProfile", "-ExecutionPolicy", "Bypass", "-Command", "Start-Sleep -Seconds 2; Remove-Item -LiteralPath $env:JBD_UNINST_DIR -Recurse -Force -ErrorAction SilentlyContinue")
	cmd.Env = append(os.Environ(), "JBD_UNINST_DIR="+dir)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	_ = cmd.Start()
}

func main() {
	for _, a := range os.Args[1:] {
		if a == "--uninstall" {
			doUninstall()
			return
		}
	}
	doInstall()
}
