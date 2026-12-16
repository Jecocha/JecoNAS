package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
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
	rePXEISOName = regexp.MustCompile(`(?i)^[A-Za-z0-9._()+ -]+\.iso$`)
)

func sanitizePXELabel(s string) string {
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') ||
			r == ' ' || r == '.' || r == '_' || r == '-' || r == '(' || r == ')' || r == '+' {
			b.WriteRune(r)
		}
	}
	return strings.TrimSpace(b.String())
}

func openNoFollowRegular(path string) (*os.File, os.FileInfo, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, nil, err
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		_ = f.Close()
		return nil, nil, os.ErrNotExist
	}
	return f, info, nil
}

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

func isPXEEnabled() bool {
	pxeMu.Lock()
	en := loadPXEConfigLocked().Enabled
	pxeMu.Unlock()
	return en
}

func pxeHTTPBase(lanIP string) string {
	if !mock {
		ports := loadPanelPorts()
		if ports.HTTPPort > 0 && ports.HTTPPort != 80 {
			return fmt.Sprintf("http://%s:%d", lanIP, ports.HTTPPort)
		}
	}
	return "http://" + lanIP
}

func pxeWimbootPath() string {
	candidates := []string{
		sysPath(filepath.Join(pxeDataRoot, "wimboot")),
		sysPath("/usr/lib/ipxe/wimboot"),
		sysPath("/usr/share/ipxe/wimboot"),
	}
	for _, p := range candidates {
		st, err := os.Lstat(p)
		if err == nil && st.Mode()&os.ModeSymlink == 0 && st.Mode().IsRegular() && st.Size() >= 64 {
			return p
		}
	}
	return ""
}

func findCaseInsensitiveSubfile(baseHostDir, subDir, fileName string) string {
	entries, err := os.ReadDir(baseHostDir)
	if err != nil {
		return ""
	}
	var subHost string
	for _, e := range entries {
		if !e.IsDir() || e.Type()&os.ModeSymlink != 0 {
			continue
		}
		if strings.EqualFold(e.Name(), subDir) {
			cand := filepath.Join(baseHostDir, e.Name())
			if st, err := os.Lstat(cand); err == nil && st.IsDir() && st.Mode()&os.ModeSymlink == 0 {
				subHost = cand
				break
			}
		}
	}
	if subHost == "" {
		return ""
	}
	subEntries, err := os.ReadDir(subHost)
	if err != nil {
		return ""
	}
	for _, f := range subEntries {
		if f.IsDir() || f.Type()&os.ModeSymlink != 0 {
			continue
		}
		if strings.EqualFold(f.Name(), fileName) {
			full := filepath.Join(subHost, f.Name())
			if st, err := os.Lstat(full); err == nil && st.Mode()&os.ModeSymlink == 0 && st.Mode().IsRegular() {
				return full
			}
		}
	}
	return ""
}

func inspectPXEWinBootFiles(winSMBShare string) (bcd, sdi, wim string, missing []string, ok bool) {
	rel := strings.TrimSpace(winSMBShare)
	if rel == "" || rePXEInvalid.MatchString(rel) || strings.Contains(rel, "..") || strings.Contains(rel, "\\") {
		return "", "", "", nil, false
	}
	rel = strings.Trim(rel, "/")
	if rel == "" {
		return "", "", "", nil, false
	}
	mounts := readableDataMounts()
	var hostDir string
	for _, m := range mounts {
		cand := filepath.Join(m, rel)
		_, hDir, err := resolveSafeReadableDataPath(cand, true)
		if err != nil {
			continue
		}
		if st, err := os.Lstat(hDir); err == nil && st.IsDir() && st.Mode()&os.ModeSymlink == 0 {
			hostDir = hDir
			break
		}
	}
	if hostDir == "" {
		return "", "", "", []string{"carpeta " + rel + " no encontrada en ningún volumen"}, false
	}
	bcd = findCaseInsensitiveSubfile(hostDir, "boot", "bcd")
	sdi = findCaseInsensitiveSubfile(hostDir, "boot", "boot.sdi")
	wim = findCaseInsensitiveSubfile(hostDir, "sources", "boot.wim")
	if bcd == "" {
		missing = append(missing, "boot/bcd")
	}
	if sdi == "" {
		missing = append(missing, "boot/boot.sdi")
	}
	if wim == "" {
		missing = append(missing, "sources/boot.wim")
	}
	return bcd, sdi, wim, missing, len(missing) == 0
}

func resolvePXEWinBootFiles(winSMBShare string) (bcd, sdi, wim string, ok bool) {
	bcd, sdi, wim, _, ok = inspectPXEWinBootFiles(winSMBShare)
	return bcd, sdi, wim, ok
}

func pxeFirewallIface() string {
	pxeMu.Lock()
	cfg := loadPXEConfigLocked()
	pxeMu.Unlock()
	if !cfg.Enabled {
		return ""
	}
	return strings.TrimSpace(cfg.Iface)
}

func isPXEDirPrefix(p, base string) bool {
	return p == base || strings.HasPrefix(p, base+string(os.PathSeparator))
}

func realPathOrSelf(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return filepath.Clean(p)
}

func resolveSafePXEDir(raw string) (string, error) {
	clean, err := pxeCleanSafeISODir(raw)
	if err != nil || clean == "" {
		return clean, err
	}
	sp := sysPath(clean)
	if hasSymlinkComponent(fsRoot, sp) {
		return "", bad("no se permiten enlaces simbólicos en la carpeta de ISOs")
	}
	info, err := os.Lstat(sp)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", bad("la carpeta de ISOs no existe o no es un directorio")
	}
	realP, err := filepath.EvalSymlinks(sp)
	if err != nil {
		return "", bad("no se pudo verificar la ruta real de la carpeta de ISOs")
	}
	realBase := realPathOrSelf(sysPath("/data"))
	realMnt := realPathOrSelf(sysPath("/mnt"))
	if !isPXEDirPrefix(realP, realBase) && !isPXEDirPrefix(realP, realMnt) {
		return "", bad("symlink fuera de /data o /mnt no permitido")
	}
	if mock || fsRoot == "/" {
		if mounts := readableDataMounts(); len(mounts) > 0 {
			if _, _, err := resolveSafeReadableDataPath(clean, true); err != nil {
				return "", err
			}
		}
	}
	return sp, nil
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
	if clean != "/data" && !strings.HasPrefix(clean, "/data/") && clean != "/mnt" && !strings.HasPrefix(clean, "/mnt/") {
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
		if _, err := resolveSafePXEDir(isoDir); err != nil {
			return PXEConfig{}, err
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
	realDir, err := resolveSafePXEDir(dir)
	if err != nil || realDir == "" {
		return nil
	}
	entries, err := os.ReadDir(realDir)
	if err != nil {
		return nil
	}
	var out []PXEISOInfo
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !rePXEISOName.MatchString(name) {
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
	base := pxeHTTPBase(lanIP)
	b.WriteString("pxe-service=tag:!ipxe,x86PC,\"JecoNAS PXE (BIOS)\",undionly.kpxe\n")
	b.WriteString("pxe-service=tag:!ipxe,X86-64_EFI,\"JecoNAS PXE (UEFI)\",ipxe.efi\n")
	b.WriteString("pxe-service=tag:!ipxe,BC_EFI,\"JecoNAS PXE (UEFI)\",ipxe.efi\n")
	fmt.Fprintf(&b, "dhcp-boot=tag:ipxe,%s/pxe/boot.ipxe\n", base)
	return b.String()
}

func renderIPXEMenu(lanIP string, isos []PXEISOInfo, cfg PXEConfig) string {
	base := pxeHTTPBase(lanIP)
	wimReady := pxeWimbootPath() != ""
	var winOK bool
	if wimReady && cfg.WinSMBShare != "" {
		_, _, _, winOK = resolvePXEWinBootFiles(cfg.WinSMBShare)
	}
	var b strings.Builder
	b.WriteString("#!ipxe\n")
	b.WriteString("set nas_ip " + lanIP + "\n")
	b.WriteString("set nas_base " + base + "\n")
	b.WriteString(":start\n")
	b.WriteString("menu JecoNAS OS — Arranque en Red PXE / iPXE\n")
	for i, iso := range isos {
		if !rePXEISOName.MatchString(iso.Name) {
			continue
		}
		lbl := sanitizePXELabel(iso.Name)
		if lbl == "" {
			lbl = fmt.Sprintf("imagen-%d.iso", i)
		}
		fmt.Fprintf(&b, "item iso_%d Arrancar ISO: %s (%d MiB)\n", i, lbl, iso.SizeBytes/(1024*1024))
	}
	if len(isos) == 0 {
		b.WriteString("item --gap (Sin archivos .iso en la carpeta configurada)\n")
	}
	if winOK {
		fmt.Fprintf(&b, "item win_setup Instalador de Windows (wimboot — \\\\%s\\%s)\n", lanIP, sanitizePXELabel(strings.ReplaceAll(cfg.WinSMBShare, "/", " / ")))
	} else if cfg.WinSMBShare != "" {
		fmt.Fprintf(&b, "item --gap Windows SMB share: \\\\%s\\%s\n", lanIP, sanitizePXELabel(strings.ReplaceAll(cfg.WinSMBShare, "/", " / ")))
	}
	b.WriteString("item shell Consola iPXE\n")
	b.WriteString("item local Arrancar desde disco local\n")
	b.WriteString("item reboot Reiniciar equipo\n")
	b.WriteString("choose --default local --timeout 20000 target && goto ${target} || goto local\n\n")
	for i, iso := range isos {
		if !rePXEISOName.MatchString(iso.Name) {
			continue
		}
		fmt.Fprintf(&b, ":iso_%d\nsanboot --no-describe --drive 0x80 ${nas_base}%s || goto start\n\n", i, iso.URLPath)
	}
	if winOK {
		b.WriteString(":win_setup\n")
		b.WriteString("kernel ${nas_base}/pxe/wimboot\n")
		b.WriteString("initrd --name BCD ${nas_base}/pxe/win/bcd BCD\n")
		b.WriteString("initrd --name boot.sdi ${nas_base}/pxe/win/boot.sdi boot.sdi\n")
		b.WriteString("initrd --name boot.wim ${nas_base}/pxe/win/boot.wim boot.wim\n")
		b.WriteString("boot || goto start\n\n")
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
	wimInstalled := pxeWimbootPath() != ""
	var winReady bool
	var winMissing []string
	if cfg.WinSMBShare != "" {
		_, _, _, winMissing, winReady = inspectPXEWinBootFiles(cfg.WinSMBShare)
	}
	return H{
		"config":           cfg,
		"installed":        pxeBinInstalled(),
		"active":           pxeServiceActive(),
		"lanIP":            lanIP,
		"ifaces":           ifAddrs(),
		"isos":             isos,
		"bootURL":          pxeHTTPBase(lanIP) + "/pxe/boot.ipxe",
		"wimbootInstalled": wimInstalled,
		"winFilesReady":    winReady,
		"winFilesMissing":  winMissing,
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

func applyPXESystemConfigLocked(cfg PXEConfig) error {
	if mock {
		return nil
	}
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
		_, _ = run("systemctl", "enable", "jeconas-pxe.service")
		if out, err := run("systemctl", "restart", "jeconas-pxe.service"); err != nil {
			return fmt.Errorf("error iniciando jeconas-pxe.service: %v (%s)", err, strings.TrimSpace(out))
		}
	} else {
		_, _ = run("systemctl", "disable", "--now", "jeconas-pxe.service")
	}
	return nil
}

func resyncPXEConfigIfActive() {
	if mock {
		return
	}
	pxeMu.Lock()
	cfg := loadPXEConfigLocked()
	if cfg.Enabled && pxeBinInstalled() {
		_ = applyPXESystemConfigLocked(cfg)
	}
	pxeMu.Unlock()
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
	if !mock && cfg.Enabled && !pxeBinInstalled() {
		return nil, bad("instala primero dnsmasq-base e ipxe desde el botón 'Instalar componentes PXE'")
	}

	pxeMu.Lock()
	if err := savePXEConfigLocked(cfg); err != nil {
		pxeMu.Unlock()
		return nil, err
	}
	applyErr := applyPXESystemConfigLocked(cfg)
	pxeMu.Unlock()
	if applyErr != nil {
		return nil, applyErr
	}
	refreshFirewallIfEnabled()
	return getPXE(r)
}

func refreshPXEBootMenuLocked() {
	if mock {
		return
	}
	cfg := loadPXEConfigLocked()
	if _, err := os.Stat(sysPath(pxeDataRoot)); err != nil {
		return
	}
	lanIP := pxeCurrentLANIP(cfg.Iface)
	isos := listPXEISOs(cfg.ISODir)
	_ = writeFileAtomic(sysPath(filepath.Join(pxeDataRoot, "boot.ipxe")), []byte(renderIPXEMenu(lanIP, isos, cfg)), 0o644)
}

func handlePXEISOUpload(w http.ResponseWriter, r *http.Request) {
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(60 * time.Minute))
	r.Body = http.MaxBytesReader(w, r.Body, 8<<30)

	mr, err := r.MultipartReader()
	if err != nil {
		writeJSON(w, 400, H{"error": "Petición multipart inválida"})
		return
	}

	pxeMu.Lock()
	cfg := loadPXEConfigLocked()
	pxeMu.Unlock()

	targetDir := strings.TrimSpace(r.URL.Query().Get("dir"))
	if targetDir == "" {
		targetDir = cfg.ISODir
	}
	if targetDir == "" {
		targetDir = "/data"
	}

	uploaded := 0
	defer func() {
		if uploaded > 0 {
			pxeMu.Lock()
			refreshPXEBootMenuLocked()
			pxeMu.Unlock()
		}
	}()
	var names []string
	buf := make([]byte, 32*1024)

	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			writeJSON(w, 400, H{"error": "Error leyendo subida ISO: " + err.Error()})
			return
		}
		if part.FormName() == "dir" {
			b, _ := io.ReadAll(io.LimitReader(part, 1024))
			part.Close()
			if v := strings.TrimSpace(string(b)); v != "" {
				targetDir = v
			}
			continue
		}
		if part.FormName() != "file" {
			part.Close()
			continue
		}

		_, hostDir, err := resolveSafeDataPath(targetDir, true)
		if err != nil {
			part.Close()
			writeJSON(w, 400, H{"error": err.Error()})
			return
		}
		if fi, e := os.Lstat(hostDir); e != nil || !fi.IsDir() || fi.Mode()&os.ModeSymlink != 0 {
			part.Close()
			writeJSON(w, 400, H{"error": "Carpeta de ISOs no disponible"})
			return
		}

		baseName := filepath.Base(strings.ReplaceAll(part.FileName(), "\\", "/"))
		safeName, err := validEntryName(baseName)
		if err != nil || !rePXEISOName.MatchString(safeName) {
			part.Close()
			writeJSON(w, 400, H{"error": "Solo se permiten archivos .iso válidos (caracteres estándar)"})
			return
		}

		finalPath := filepath.Join(hostDir, safeName)
		if fi, e := os.Lstat(finalPath); e == nil && (fi.Mode()&os.ModeSymlink != 0 || fi.IsDir()) {
			part.Close()
			writeJSON(w, 400, H{"error": "No se permite sobrescribir un directorio o enlace simbólico"})
			return
		}

		tmpFile, err := os.CreateTemp(hostDir, ".jn-iso-*")
		if err != nil {
			part.Close()
			writeJSON(w, 500, H{"error": "Error creando archivo temporal: " + err.Error()})
			return
		}
		tmpPath := tmpFile.Name()
		_, cpErr := io.CopyBuffer(tmpFile, part, buf)
		part.Close()
		clErr := tmpFile.Close()
		if cpErr != nil || clErr != nil {
			_ = os.Remove(tmpPath)
			writeJSON(w, 400, H{"error": "Error guardando archivo .iso"})
			return
		}
		if !mock {
			if gid := lookupGID("users"); gid > 0 {
				_ = os.Chown(tmpPath, 0, gid)
			}
		}
		_ = os.Chmod(tmpPath, 0o664)
		if err := os.Rename(tmpPath, finalPath); err != nil {
			_ = os.Remove(tmpPath)
			writeJSON(w, 500, H{"error": "Error guardando ISO final: " + err.Error()})
			return
		}
		uploaded++
		names = append(names, safeName)
	}

	if uploaded == 0 {
		writeJSON(w, 400, H{"error": "No se recibió ningún archivo .iso"})
		return
	}
	writeJSON(w, 200, H{"ok": true, "uploaded": uploaded, "files": names})
}

func postPXEISODelete(r *http.Request) (any, error) {
	var req struct {
		Name string `json:"name"`
	}
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	rawName := strings.TrimSpace(req.Name)
	base := filepath.Base(rawName)
	if base == "" || base == "." || base == ".." || base != rawName ||
		strings.ContainsAny(base, `/\`) || !rePXEISOName.MatchString(base) {
		return nil, bad("nombre de archivo ISO inválido")
	}

	pxeMu.Lock()
	cfg := loadPXEConfigLocked()
	pxeMu.Unlock()
	if cfg.ISODir == "" {
		return nil, bad("carpeta de ISOs no configurada")
	}
	_, hostDir, err := resolveSafeDataPath(cfg.ISODir, true)
	if err != nil {
		return nil, err
	}
	full := filepath.Join(hostDir, base)
	fi, err := os.Lstat(full)
	if err != nil || fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
		return nil, bad("archivo ISO no encontrado")
	}
	if err := os.Remove(full); err != nil {
		return nil, err
	}
	pxeMu.Lock()
	refreshPXEBootMenuLocked()
	pxeMu.Unlock()
	return H{"ok": true}, nil
}

func handlePXEWimbootUpload(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4<<20)
	mr, err := r.MultipartReader()
	if err != nil {
		writeJSON(w, 400, H{"error": "Petición multipart inválida"})
		return
	}
	var data []byte
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			writeJSON(w, 400, H{"error": "Error leyendo wimboot: " + err.Error()})
			return
		}
		if part.FormName() != "file" {
			part.Close()
			continue
		}
		data, err = io.ReadAll(io.LimitReader(part, (4<<20)+1))
		part.Close()
		if err != nil {
			writeJSON(w, 400, H{"error": "Error leyendo binario wimboot"})
			return
		}
		if len(data) > 4<<20 {
			writeJSON(w, 400, H{"error": "El archivo wimboot supera el límite máximo de 4 MiB"})
			return
		}
		break
	}
	if len(data) < 64 || data[0] != 'M' || data[1] != 'Z' {
		writeJSON(w, 400, H{"error": "Archivo wimboot inválido (se esperaba binario iPXE PE/MZ)"})
		return
	}
	rootDir := sysPath(pxeDataRoot)
	if err := os.MkdirAll(rootDir, 0o755); err != nil {
		writeJSON(w, 500, H{"error": "No se pudo preparar directorio PXE: " + err.Error()})
		return
	}
	if err := writeFileAtomic(filepath.Join(rootDir, "wimboot"), data, 0o644); err != nil {
		writeJSON(w, 500, H{"error": "Error guardando wimboot: " + err.Error()})
		return
	}
	pxeMu.Lock()
	refreshPXEBootMenuLocked()
	pxeMu.Unlock()
	writeJSON(w, 200, H{"ok": true, "sizeBytes": len(data)})
}

func handlePXEWimbootDownload(w http.ResponseWriter, r *http.Request) {
	if !isPXEEnabled() {
		http.NotFound(w, r)
		return
	}
	wp := pxeWimbootPath()
	if wp == "" {
		http.NotFound(w, r)
		return
	}
	f, info, err := openNoFollowRegular(wp)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", "application/octet-stream")
	http.ServeContent(w, r, "wimboot", info.ModTime(), f)
}

func handlePXEWinFileDownload(w http.ResponseWriter, r *http.Request) {
	pxeMu.Lock()
	cfg := loadPXEConfigLocked()
	pxeMu.Unlock()
	if !cfg.Enabled || cfg.WinSMBShare == "" {
		http.NotFound(w, r)
		return
	}
	name := strings.TrimPrefix(r.URL.Path, "/pxe/win/")
	bcd, sdi, wim, ok := resolvePXEWinBootFiles(cfg.WinSMBShare)
	if !ok {
		http.NotFound(w, r)
		return
	}
	var target, dlName string
	switch name {
	case "bcd":
		target, dlName = bcd, "BCD"
	case "boot.sdi":
		target, dlName = sdi, "boot.sdi"
	case "boot.wim":
		target, dlName = wim, "boot.wim"
	default:
		http.NotFound(w, r)
		return
	}
	f, info, err := openNoFollowRegular(target)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", "application/octet-stream")
	http.ServeContent(w, r, dlName, info.ModTime(), f)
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
	if base == "" || base == "." || base == ".." || base != rawName || strings.ContainsAny(base, `/\`) || !rePXEISOName.MatchString(base) {
		http.NotFound(w, r)
		return
	}
	realDir, err := resolveSafePXEDir(cfg.ISODir)
	if err != nil || realDir == "" {
		http.NotFound(w, r)
		return
	}
	full := filepath.Join(realDir, base)
	f, info, err := openNoFollowRegular(full)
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
	if r.URL.Path == "/pxe/wimboot" {
		handlePXEWimbootDownload(w, r)
		return true
	}
	if strings.HasPrefix(r.URL.Path, "/pxe/win/") {
		handlePXEWinFileDownload(w, r)
		return true
	}
	if strings.HasPrefix(r.URL.Path, "/pxe/iso/") {
		handlePXEISODownload(w, r)
		return true
	}
	return false
}
