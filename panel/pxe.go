package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
)

const (
	pxeConfName    = "pxe.json"
	pxeDataRoot    = "/var/lib/jeconas-pxe"
	pxeDnsmasqConf = "/etc/jeconas/pxe-dnsmasq.conf"
	pxeUnitPath    = "/etc/systemd/system/jeconas-pxe.service"
)

type PXEConfig struct {
	Enabled     bool   `json:"enabled"`
	Iface       string `json:"iface"`
	ISODir      string `json:"isoDir"`
	WinSMBShare string `json:"winSmbShare"`
}

type PXEISOInfo struct {
	Name      string `json:"name"`
	SizeBytes int64  `json:"sizeBytes"`
	URLPath   string `json:"urlPath"`
}

var (
	pxeMu        sync.Mutex
	rePXEIface   = regexp.MustCompile(`^[a-zA-Z0-9._:-]{1,16}$`)
	rePXEInvalid = regexp.MustCompile(`[\r\n\x00]`)
)

func loadPXEConfigLocked() PXEConfig {
	cfg := PXEConfig{ISODir: "/data"}
	if dataDir == "" {
		return cfg
	}
	b, err := os.ReadFile(filepath.Join(dataDir, pxeConfName))
	if err != nil {
		return cfg
	}
	_ = json.Unmarshal(b, &cfg)
	if cfg.ISODir == "" {
		cfg.ISODir = "/data"
	}
	return cfg
}

func savePXEConfigLocked(cfg PXEConfig) error {
	if dataDir == "" {
		return nil
	}
	_ = os.MkdirAll(dataDir, 0o700)
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(dataDir, pxeConfName), b, 0o600)
}

func pxeCleanSafeISODir(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	if rePXEInvalid.MatchString(raw) || strings.Contains(raw, "..") {
		return "", bad("ruta de carpeta ISO inválida")
	}
	clean := filepath.Clean(raw)
	if !strings.HasPrefix(clean, "/data") && !strings.HasPrefix(clean, "/mnt") {
		return "", bad("la carpeta de ISOs debe estar bajo /data o /mnt")
	}
	return clean, nil
}

func validatePXEConfig(req PXEConfig) (PXEConfig, error) {
	iface := strings.TrimSpace(req.Iface)
	if iface != "" && !rePXEIface.MatchString(iface) {
		return PXEConfig{}, bad("nombre de interfaz de red inválido")
	}
	isoDir, err := pxeCleanSafeISODir(req.ISODir)
	if err != nil {
		return PXEConfig{}, err
	}
	smb := strings.TrimSpace(req.WinSMBShare)
	if rePXEInvalid.MatchString(smb) || strings.ContainsAny(smb, ";&|$`\t ") {
		return PXEConfig{}, bad("nombre de recurso SMB inválido")
	}
	if !mock && req.Enabled && isoDir != "" {
		sp := sysPath(isoDir)
		info, err := os.Lstat(sp)
		if err != nil || !info.IsDir() {
			return PXEConfig{}, bad("la carpeta de ISOs no existe o no es un directorio")
		}
		if realP, err := filepath.EvalSymlinks(sp); err == nil {
			realBase := sysPath("/data")
			realMnt := sysPath("/mnt")
			if !strings.HasPrefix(realP, realBase) && !strings.HasPrefix(realP, realMnt) {
				return PXEConfig{}, bad("symlink fuera de /data o /mnt no permitido")
			}
		}
	}
	return PXEConfig{
		Enabled:     req.Enabled,
		Iface:       iface,
		ISODir:      isoDir,
		WinSMBShare: smb,
	}, nil
}

func pxeBinInstalled() bool {
	if mock {
		return true
	}
	for _, p := range []string{"/usr/sbin/dnsmasq", "/sbin/dnsmasq"} {
		if st, err := os.Stat(sysPath(p)); err == nil && !st.IsDir() {
			return true
		}
	}
	return false
}

func pxeServiceActive() bool {
	if mock {
		pxeMu.Lock()
		en := loadPXEConfigLocked().Enabled
		pxeMu.Unlock()
		return en
	}
	out, _ := run("systemctl", "is-active", "jeconas-pxe.service")
	return strings.TrimSpace(out) == "active"
}

func listPXEISOs(dir string) []PXEISOInfo {
	if dir == "" {
		return nil
	}
	realDir := sysPath(dir)
	entries, err := os.ReadDir(realDir)
	if err != nil {
		return nil
	}
	var out []PXEISOInfo
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(strings.ToLower(name), ".iso") {
			continue
		}
		info, err := os.Lstat(filepath.Join(realDir, name))
		if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			continue
		}
		out = append(out, PXEISOInfo{
			Name:      name,
			SizeBytes: info.Size(),
			URLPath:   "/pxe/iso/" + url.PathEscape(name),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func pxeCurrentLANIP(ifaceHint string) string {
	if mock {
		return "192.0.2.10"
	}
	if ifaceHint != "" {
		if ip := ifaceCurrentIPv4(ifaceHint); ip != "" {
			return ip
		}
	}
	if ip := primaryLANIPv4(); ip != nil {
		return ip.String()
	}
	return "127.0.0.1"
}

func renderPXEDnsmasqConf(lanIP string, cfg PXEConfig) string {
	var b strings.Builder
	b.WriteString("# Generado por JecoNAS OS (PXE / iPXE Proxy-DHCP)\n")
	b.WriteString("port=0\n")
	if cfg.Iface != "" {
		fmt.Fprintf(&b, "interface=%s\n", cfg.Iface)
	}
	b.WriteString("bind-dynamic\n")
	fmt.Fprintf(&b, "dhcp-range=%s,proxy\n", lanIP)
	b.WriteString("enable-tftp\n")
	fmt.Fprintf(&b, "tftp-root=%s\n", pxeDataRoot)
	b.WriteString("tftp-secure\n")
	b.WriteString("dhcp-match=set:ipxe,175\n")
	b.WriteString("pxe-service=tag:!ipxe,x86PC,\"JecoNAS PXE (BIOS)\",undionly.kpxe\n")
	b.WriteString("pxe-service=tag:!ipxe,X86-64_EFI,\"JecoNAS PXE (UEFI)\",ipxe.efi\n")
	b.WriteString("pxe-service=tag:!ipxe,BC_EFI,\"JecoNAS PXE (UEFI)\",ipxe.efi\n")
	fmt.Fprintf(&b, "dhcp-boot=tag:ipxe,http://%s/pxe/boot.ipxe\n", lanIP)
	return b.String()
}

func renderIPXEMenu(lanIP string, isos []PXEISOInfo, cfg PXEConfig) string {
	var b strings.Builder
	b.WriteString("#!ipxe\n")
	b.WriteString("set nas_ip " + lanIP + "\n")
	b.WriteString(":start\n")
	b.WriteString("menu JecoNAS OS — Arranque en Red PXE / iPXE\n")
	for i, iso := range isos {
		fmt.Fprintf(&b, "item iso_%d Arrancar ISO: %s (%d MiB)\n", i, iso.Name, iso.SizeBytes/(1024*1024))
	}
	if len(isos) == 0 {
		b.WriteString("item --gap (Sin archivos .iso en la carpeta configurada)\n")
	}
	if cfg.WinSMBShare != "" {
		fmt.Fprintf(&b, "item --gap Windows SMB share: \\\\%s\\%s\n", lanIP, cfg.WinSMBShare)
	}
	b.WriteString("item shell Consola iPXE\n")
	b.WriteString("item local Arrancar desde disco local\n")
	b.WriteString("item reboot Reiniciar equipo\n")
	b.WriteString("choose --default local --timeout 20000 target && goto ${target} || goto local\n\n")
	for i, iso := range isos {
		fmt.Fprintf(&b, ":iso_%d\nsanboot --no-describe --drive 0x80 http://${nas_ip}%s || goto start\n\n", i, iso.URLPath)
	}
	b.WriteString(":shell\nshell\ngoto start\n\n:local\nexit\n\n:reboot\nreboot\n")
	return b.String()
}

func copyPXEBootloaders() {
	if mock {
		return
	}
	rootDir := sysPath(pxeDataRoot)
	_ = os.MkdirAll(rootDir, 0o755)
	candidates := map[string][]string{
		"undionly.kpxe": {"/usr/lib/ipxe/undionly.kpxe"},
		"ipxe.efi":      {"/usr/lib/ipxe/ipxe.efi", "/usr/lib/ipxe/snponly.efi"},
	}
	for dstName, srcs := range candidates {
		for _, s := range srcs {
			if data, err := os.ReadFile(sysPath(s)); err == nil && len(data) > 0 {
				_ = writeFileAtomic(filepath.Join(rootDir, dstName), data, 0o644)
				break
			}
		}
	}
}

func getPXE(r *http.Request) (any, error) {
	pxeMu.Lock()
	cfg := loadPXEConfigLocked()
	pxeMu.Unlock()
	lanIP := pxeCurrentLANIP(cfg.Iface)
	isos := listPXEISOs(cfg.ISODir)
	return H{
		"config":    cfg,
		"installed": pxeBinInstalled(),
		"active":    pxeServiceActive(),
		"lanIP":     lanIP,
		"isos":      isos,
		"bootURL":   "http://" + lanIP + "/pxe/boot.ipxe",
	}, nil
}

func postPXEInstall(r *http.Request) (any, error) {
	if mock {
		return H{"ok": true, "installed": true}, nil
	}
	setTaskProgress("/api/pxe/install", 20, "Actualizando repositorios APT...")
	defer clearTaskProgress("/api/pxe/install")
	_, _ = run("apt-get", "update", "-qq")
	setTaskProgress("/api/pxe/install", 55, "Instalando dnsmasq-base e ipxe...")
	if out, err := run("apt-get", "install", "-y", "--no-install-recommends", "dnsmasq-base", "ipxe"); err != nil {
		return nil, fmt.Errorf("error instalando dnsmasq-base/ipxe: %v (%s)", err, strings.TrimSpace(out))
	}
	setTaskProgress("/api/pxe/install", 85, "Preparando binarios iPXE...")
	copyPXEBootloaders()
	return H{"ok": true, "installed": pxeBinInstalled()}, nil
}

func postPXEConfig(r *http.Request) (any, error) {
	var req PXEConfig
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	cfg, err := validatePXEConfig(req)
	if err != nil {
		return nil, err
	}

	pxeMu.Lock()
	if err := savePXEConfigLocked(cfg); err != nil {
		pxeMu.Unlock()
		return nil, err
	}
	pxeMu.Unlock()

	if !mock {
		lanIP := pxeCurrentLANIP(cfg.Iface)
		isos := listPXEISOs(cfg.ISODir)
		copyPXEBootloaders()
		_ = os.MkdirAll(sysPath(pxeDataRoot), 0o755)
		_ = writeFileAtomic(sysPath(filepath.Join(pxeDataRoot, "boot.ipxe")), []byte(renderIPXEMenu(lanIP, isos, cfg)), 0o644)
		_ = writeSys(pxeDnsmasqConf, renderPXEDnsmasqConf(lanIP, cfg), 0o644)

		unit := "[Unit]\nDescription=JecoNAS PXE / iPXE Proxy-DHCP Server\nAfter=network-online.target\nWants=network-online.target\n\n[Service]\nType=simple\nExecStart=/usr/sbin/dnsmasq -k --conf-file=" + pxeDnsmasqConf + "\nRestart=on-failure\n\n[Install]\nWantedBy=multi-user.target\n"
		_ = writeSys(pxeUnitPath, unit, 0o644)
		_, _ = run("systemctl", "daemon-reload")
		if cfg.Enabled {
			if !pxeBinInstalled() {
				return nil, bad("instala primero dnsmasq-base e ipxe desde el botón 'Instalar componentes PXE'")
			}
			_, _ = run("systemctl", "enable", "jeconas-pxe.service")
			if out, err := run("systemctl", "restart", "jeconas-pxe.service"); err != nil {
				return nil, fmt.Errorf("error iniciando jeconas-pxe.service: %v (%s)", err, strings.TrimSpace(out))
			}
		} else {
			_, _ = run("systemctl", "disable", "--now", "jeconas-pxe.service")
		}
	}
	return getPXE(r)
}

func handlePXEBootScript(w http.ResponseWriter, r *http.Request) {
	pxeMu.Lock()
	cfg := loadPXEConfigLocked()
	pxeMu.Unlock()
	if !cfg.Enabled {
		http.NotFound(w, r)
		return
	}
	lanIP := pxeCurrentLANIP(cfg.Iface)
	isos := listPXEISOs(cfg.ISODir)
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte(renderIPXEMenu(lanIP, isos, cfg)))
}

func handlePXEISODownload(w http.ResponseWriter, r *http.Request) {
	pxeMu.Lock()
	cfg := loadPXEConfigLocked()
	pxeMu.Unlock()
	if !cfg.Enabled || cfg.ISODir == "" {
		http.NotFound(w, r)
		return
	}
	rawName := strings.TrimPrefix(r.URL.Path, "/pxe/iso/")
	if name, err := url.PathUnescape(rawName); err == nil {
		rawName = name
	}
	base := filepath.Base(rawName)
	if base == "" || base == "." || base == ".." || base != rawName || strings.ContainsAny(base, `/\`) || !strings.HasSuffix(strings.ToLower(base), ".iso") {
		http.NotFound(w, r)
		return
	}
	full := filepath.Join(sysPath(cfg.ISODir), base)
	info, err := os.Lstat(full)
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		http.NotFound(w, r)
		return
	}
	f, err := os.Open(full)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", "application/octet-stream")
	http.ServeContent(w, r, base, info.ModTime(), f)
}

func handlePXEHTTP(w http.ResponseWriter, r *http.Request) bool {
	if r.Method != "GET" && r.Method != "HEAD" {
		return false
	}
	if r.URL.Path == "/pxe/boot.ipxe" {
		handlePXEBootScript(w, r)
		return true
	}
	if strings.HasPrefix(r.URL.Path, "/pxe/iso/") {
		handlePXEISODownload(w, r)
		return true
	}
	return false
}
