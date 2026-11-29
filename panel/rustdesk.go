package main

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	qrcode "github.com/skip2/go-qrcode"
)

// ================================================================ RUSTDESK SERVER 1.1.16 (hbbs + hbbr)

type RustDeskConfig struct {
	Enabled    bool   `json:"enabled"`
	DataDir    string `json:"dataDir"`    // ej. /NAS_18TB/rustdesk o /data/rustdesk
	RelayHost  string `json:"relayHost"`  // opcional: dominio DDNS o IP WAN para anunciar relay (-r)
	IDPort     int    `json:"idPort"`     // por defecto 21116 (usa 21115 TCP, 21116 TCP/UDP, 21118 WS)
	RelayPort  int    `json:"relayPort"`  // por defecto 21117 (usa 21117 TCP, 21119 WS)
	RequireKey *bool  `json:"requireKey"` // -k _ por defecto true
	MemMaxMB   int    `json:"memMaxMB"`   // 96 MB por defecto (48..256)
}

type RustDeskStatus struct {
	Installed   bool   `json:"installed"`
	InstallDir  string `json:"installDir"`
	Version     string `json:"version"`
	HBBSRunning bool   `json:"hbbsRunning"`
	HBBRRunning bool   `json:"hbbrRunning"`
	Enabled     bool   `json:"enabled"`
	MemMB       int    `json:"memMB"`
	PublicKey   string `json:"publicKey"`
}

var (
	rdMu        sync.Mutex
	reRelayHost = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9.-]{0,126}[a-zA-Z0-9])?$`)
)

func defaultAppBaseMount() string {
	mounts := dataMounts()
	if len(mounts) > 0 && mounts[0] != "" {
		return filepath.Clean(mounts[0])
	}
	return "/data"
}

func loadRustDeskConfig() RustDeskConfig {
	var c RustDeskConfig
	if err := loadJSON("rustdesk.json", &c); err != nil {
		t := true
		c = RustDeskConfig{
			Enabled:    false,
			DataDir:    filepath.Join(defaultAppBaseMount(), "rustdesk"),
			IDPort:     21116,
			RelayPort:  21117,
			RequireKey: &t,
			MemMaxMB:   96,
		}
		return c
	}
	if c.DataDir == "" {
		c.DataDir = filepath.Join(defaultAppBaseMount(), "rustdesk")
	}
	if c.IDPort == 0 {
		c.IDPort = 21116
	}
	if c.RelayPort == 0 {
		c.RelayPort = 21117
	}
	if c.RequireKey == nil {
		t := true
		c.RequireKey = &t
	}
	if c.MemMaxMB < 48 || c.MemMaxMB > 256 {
		c.MemMaxMB = 96
	}
	return c
}

func rustDeskBinDir() string {
	if inst, ok := getInstalledApp("rustdesk"); ok && inst.BinDir != "" {
		hbbs := sysPath(filepath.Join(inst.BinDir, "hbbs"))
		hbbr := sysPath(filepath.Join(inst.BinDir, "hbbr"))
		if _, err := os.Stat(hbbs); err == nil {
			if _, err2 := os.Stat(hbbr); err2 == nil {
				return inst.BinDir
			}
		}
	}
	if !mock {
		if _, err := os.Stat("/opt/rustdesk/hbbs"); err == nil {
			if _, err2 := os.Stat("/opt/rustdesk/hbbr"); err2 == nil {
				return "/opt/rustdesk"
			}
		}
	}
	return ""
}

func readRustDeskPublicKey(dataDirPath string) string {
	if dataDirPath == "" || (!mock && hasSymlinkComponent("/", dataDirPath)) {
		return ""
	}
	p := sysPath(filepath.Join(dataDirPath, "id_ed25519.pub"))
	f, err := os.OpenFile(p, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return ""
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return ""
	}
	b, err := io.ReadAll(io.LimitReader(f, 512))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func validateRustDeskConfig(req *RustDeskConfig) error {
	if req.IDPort == 0 {
		req.IDPort = 21116
	}
	if req.RelayPort == 0 {
		req.RelayPort = 21117
	}
	if req.IDPort < 1025 || req.IDPort > 65533 {
		return bad("puerto hbbs inválido (1025-65533)")
	}
	if req.RelayPort < 1025 || req.RelayPort > 65533 {
		return bad("puerto hbbr inválido (1025-65533)")
	}
	// hbbs usa IDPort-1 (NAT test), IDPort (TCP/UDP) e IDPort+2 (WebSocket); hbbr usa RelayPort y RelayPort+2
	hbbsSet := map[int]bool{req.IDPort - 1: true, req.IDPort: true, req.IDPort + 2: true}
	if hbbsSet[req.RelayPort] || hbbsSet[req.RelayPort+2] {
		return bad("los puertos de hbbs (%d/%d/%d) y hbbr (%d/%d) colisionan entre sí",
			req.IDPort-1, req.IDPort, req.IDPort+2, req.RelayPort, req.RelayPort+2)
	}
	req.RelayHost = strings.TrimSpace(req.RelayHost)
	if req.RelayHost != "" && !reRelayHost.MatchString(req.RelayHost) && net.ParseIP(req.RelayHost) == nil {
		return bad("host/IP de relay público inválido (sin puerto)")
	}
	if req.RequireKey == nil {
		t := true
		req.RequireKey = &t
	}
	if req.MemMaxMB == 0 {
		req.MemMaxMB = 96
	}
	if req.MemMaxMB < 48 || req.MemMaxMB > 256 {
		return bad("límite de RAM fuera de rango (48-256 MB)")
	}
	d, err := validDataDirPath(req.DataDir, req.Enabled)
	if err != nil {
		return err
	}
	req.DataDir = d
	return nil
}

func renderRustDeskUnits(cfg RustDeskConfig, binDir string) (string, string) {
	hbbsBin := filepath.Join(binDir, "hbbs")
	hbbrBin := filepath.Join(binDir, "hbbr")
	keyFlag := ""
	if boolOrTrue(cfg.RequireKey) {
		keyFlag = " -k _"
	}
	relayFlag := ""
	if cfg.RelayHost != "" {
		relayFlag = " -r " + net.JoinHostPort(cfg.RelayHost, strconv.Itoa(cfg.RelayPort))
	}
	hbbsMem := (cfg.MemMaxMB * 60) / 100
	if hbbsMem < 24 {
		hbbsMem = 24
	}
	hbbrMem := cfg.MemMaxMB - hbbsMem
	if hbbrMem < 24 {
		hbbrMem = 24
	}
	pre := fmt.Sprintf(`/bin/sh -c 'test -d "%s" && test "$(stat -c %%%%d "%s")" != "$(stat -c %%%%d /)"'`, cfg.DataDir, cfg.DataDir)
	hardening := `UMask=0077
NoNewPrivileges=yes
ProtectSystem=strict
ProtectHome=yes
PrivateTmp=yes
PrivateDevices=yes
ProtectKernelTunables=yes
ProtectKernelModules=yes
ProtectControlGroups=yes
RestrictSUIDSGID=yes
LockPersonality=yes`

	hbbsUnit := fmt.Sprintf(`[Unit]
Description=JecoNAS RustDesk ID/Rendezvous Server (hbbs)
After=network-online.target local-fs.target jeconas-mount-btrfs.service rustdesk-hbbr.service
Requires=rustdesk-hbbr.service

[Service]
Type=simple
User=rustdesk
Group=rustdesk
WorkingDirectory=%s
ExecStartPre=%s
ExecStart=%s -p %d%s%s
%s
ReadWritePaths=-%s
Nice=5
MemoryMax=%dM
Restart=on-failure
RestartSec=5s

[Install]
WantedBy=multi-user.target
`, cfg.DataDir, pre, hbbsBin, cfg.IDPort, relayFlag, keyFlag, hardening, cfg.DataDir, hbbsMem)

	hbbrUnit := fmt.Sprintf(`[Unit]
Description=JecoNAS RustDesk Relay Server (hbbr)
After=network-online.target local-fs.target jeconas-mount-btrfs.service

[Service]
Type=simple
User=rustdesk
Group=rustdesk
WorkingDirectory=%s
ExecStartPre=%s
ExecStart=%s -p %d%s
%s
ReadWritePaths=-%s
Nice=5
MemoryMax=%dM
Restart=on-failure
RestartSec=5s

[Install]
WantedBy=multi-user.target
`, cfg.DataDir, pre, hbbrBin, cfg.RelayPort, keyFlag, hardening, cfg.DataDir, hbbrMem)

	return hbbsUnit, hbbrUnit
}

func writeRustDeskUnits(cfg RustDeskConfig, binDir string) error {
	hbbsUnit, hbbrUnit := renderRustDeskUnits(cfg, binDir)
	if err := writeSys("/etc/systemd/system/rustdesk-hbbs.service", hbbsUnit, 0o644); err != nil {
		return err
	}
	if err := writeSys("/etc/systemd/system/rustdesk-hbbr.service", hbbrUnit, 0o644); err != nil {
		return err
	}
	if !mock {
		_, _ = run("systemctl", "daemon-reload")
	}
	return nil
}

func readRustDeskStatus() RustDeskStatus {
	c := loadRustDeskConfig()
	binDir := rustDeskBinDir()
	ver := "1.1.16"
	if inst, ok := getInstalledApp("rustdesk"); ok && inst.Version != "" {
		ver = inst.Version
	}
	st := RustDeskStatus{
		Installed:  binDir != "",
		InstallDir: binDir,
		Version:    "RustDesk Server " + ver,
		Enabled:    c.Enabled,
		PublicKey:  readRustDeskPublicKey(c.DataDir),
	}
	if mock {
		r1, e1 := mockServiceState("rustdesk-hbbs")
		r2, e2 := mockServiceState("rustdesk-hbbr")
		st.HBBSRunning = r1
		st.HBBRRunning = r2
		st.Enabled = e1 || e2 || c.Enabled
		if r1 || r2 {
			st.MemMB = 18
		}
		if st.Installed && st.PublicKey == "" && (r1 || r2) {
			st.PublicKey = "mock-rustdesk-ed25519-key=="
		}
		return st
	}
	var totalMem uint64
	anyEnabled := false
	gotShow := false
	for _, svc := range []string{"rustdesk-hbbs.service", "rustdesk-hbbr.service"} {
		out, err := run("systemctl", "show", svc, "--property=ActiveState,UnitFileState,MemoryCurrent")
		if err != nil {
			continue
		}
		var act, ufs string
		gotShow = true
		for _, line := range strings.Split(out, "\n") {
			p := strings.SplitN(strings.TrimSpace(line), "=", 2)
			if len(p) != 2 {
				continue
			}
			switch p[0] {
			case "ActiveState":
				act = p[1]
			case "UnitFileState":
				ufs = p[1]
			case "MemoryCurrent":
				if v, e := strconv.ParseUint(p[1], 10, 64); e == nil && v < (1<<40) {
					totalMem += v
				}
			}
		}
		if svc == "rustdesk-hbbs.service" {
			st.HBBSRunning = act == "active"
		} else {
			st.HBBRRunning = act == "active"
		}
		if ufs == "enabled" {
			anyEnabled = true
		}
	}
	if gotShow {
		st.Enabled = anyEnabled
	}
	st.MemMB = int(totalMem >> 20)
	return st
}

func rustDeskPublicView() H {
	c := loadRustDeskConfig()
	return H{"config": c, "status": readRustDeskStatus()}
}

func getRustDesk(r *http.Request) (any, error) {
	return rustDeskPublicView(), nil
}

func applyRustDesk(cfg RustDeskConfig) error {
	binDir := rustDeskBinDir()
	if binDir == "" {
		if cfg.Enabled {
			return bad("RustDesk Server no está instalado; instálalo primero desde el Gestor de Paquetes")
		}
		return nil
	}
	if cfg.Enabled && !mock && !isOnNonRootMount(cfg.DataDir) {
		return bad("el directorio '%s' está en la NAND raíz; monta primero tu volumen de datos", cfg.DataDir)
	}
	if mock {
		d := sysPath(cfg.DataDir)
		_ = os.MkdirAll(d, 0o750)
		_ = writeRustDeskUnits(cfg, binDir)
		if cfg.Enabled {
			pubPath := filepath.Join(d, "id_ed25519.pub")
			if _, err := os.Stat(pubPath); err != nil {
				_ = os.WriteFile(pubPath, []byte("JecoNASMockKeyEd25519PubValueForTesting=\n"), 0o644)
			}
			mockServiceAction("rustdesk-hbbr", "enable")
			mockServiceAction("rustdesk-hbbr", "start")
			mockServiceAction("rustdesk-hbbs", "enable")
			mockServiceAction("rustdesk-hbbs", "start")
		} else {
			mockServiceAction("rustdesk-hbbs", "disable")
			mockServiceAction("rustdesk-hbbs", "stop")
			mockServiceAction("rustdesk-hbbr", "disable")
			mockServiceAction("rustdesk-hbbr", "stop")
		}
		return nil
	}

	if cfg.Enabled {
		if hasSymlinkComponent("/", cfg.DataDir) || hasSymlinkComponent("/", binDir) {
			return bad("la ruta de RustDesk no puede contener enlaces simbólicos")
		}
		_, _ = run("systemctl", "stop", "rustdesk-hbbs", "rustdesk-hbbr")
		if err := ensureTraverseAncestors(binDir); err != nil {
			return err
		}
		if err := ensureTraverseAncestors(cfg.DataDir); err != nil {
			return err
		}
		if err := os.MkdirAll(cfg.DataDir, 0o700); err != nil {
			return err
		}
		if hasSymlinkComponent("/", cfg.DataDir) {
			return bad("la ruta de RustDesk no puede contener enlaces simbólicos")
		}
		_ = os.Chmod(cfg.DataDir, 0o700)
		_, _ = run("chown", "-Rh", "rustdesk:rustdesk", cfg.DataDir)
		if priv, err := os.Lstat(filepath.Join(cfg.DataDir, "id_ed25519")); err == nil && priv.Mode().IsRegular() {
			_ = os.Chmod(filepath.Join(cfg.DataDir, "id_ed25519"), 0o600)
		}
		if err := writeRustDeskUnits(cfg, binDir); err != nil {
			return err
		}
		_, _ = run("systemctl", "enable", "rustdesk-hbbr", "rustdesk-hbbs")
		if _, err := run("systemctl", "restart", "rustdesk-hbbr"); err != nil {
			return err
		}
		// Esperar a que hbbr genere id_ed25519(.pub) ANTES de arrancar hbbs (evita split-brain de claves)
		for i := 0; i < 20; i++ {
			if readRustDeskPublicKey(cfg.DataDir) != "" {
				break
			}
			time.Sleep(250 * time.Millisecond)
		}
		if priv, err := os.Lstat(filepath.Join(cfg.DataDir, "id_ed25519")); err == nil && priv.Mode().IsRegular() {
			_ = os.Chmod(filepath.Join(cfg.DataDir, "id_ed25519"), 0o600)
		}
		if _, err := run("systemctl", "restart", "rustdesk-hbbs"); err != nil {
			return err
		}
		for i := 0; i < 8; i++ {
			if readRustDeskPublicKey(cfg.DataDir) != "" {
				break
			}
			time.Sleep(250 * time.Millisecond)
		}
	} else {
		_ = writeRustDeskUnits(cfg, binDir)
		_, _ = run("systemctl", "disable", "--now", "rustdesk-hbbs", "rustdesk-hbbr")
	}
	return nil
}

func postRustDesk(r *http.Request) (any, error) {
	rdMu.Lock()
	defer rdMu.Unlock()

	var req RustDeskConfig
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	if err := validateRustDeskConfig(&req); err != nil {
		return nil, err
	}
	if err := applyRustDesk(req); err != nil {
		return nil, err
	}
	if err := saveJSON("rustdesk.json", req); err != nil {
		return nil, err
	}
	return rustDeskPublicView(), nil
}

func postRustDeskAction(r *http.Request) (any, error) {
	rdMu.Lock()
	defer rdMu.Unlock()

	var req struct {
		Action string `json:"action"` // start | stop | restart | regen_key
	}
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	c := loadRustDeskConfig()
	switch req.Action {
	case "start", "restart":
		c.Enabled = true
		if err := validateRustDeskConfig(&c); err != nil {
			return nil, err
		}
		if err := applyRustDesk(c); err != nil {
			return nil, err
		}
		_ = saveJSON("rustdesk.json", c)
	case "stop":
		c.Enabled = false
		if err := applyRustDesk(c); err != nil {
			return nil, err
		}
		_ = saveJSON("rustdesk.json", c)
	case "regen_key":
		if rustDeskBinDir() == "" {
			return nil, bad("RustDesk Server no está instalado")
		}
		dChk := c
		dChk.Enabled = true
		if err := validateRustDeskConfig(&dChk); err != nil {
			return nil, err
		}
		wasEnabled := c.Enabled
		if !mock {
			_, _ = run("systemctl", "stop", "rustdesk-hbbs", "rustdesk-hbbr")
		}
		for _, kn := range []string{"id_ed25519", "id_ed25519.pub"} {
			_ = os.Remove(sysPath(filepath.Join(c.DataDir, kn)))
		}
		if wasEnabled {
			if err := applyRustDesk(c); err != nil {
				return nil, err
			}
		}
	default:
		return nil, bad("acción de RustDesk inválida")
	}
	return H{"ok": true, "config": c, "status": readRustDeskStatus()}, nil
}

// ---------------------------------------------------------------- AUTO-CONFIGURADOR CLIENTE RUSTDESK

const rustDeskWinSetupPath = "/usr/share/jeconas/JecoNAS-RustDesk-Setup.exe"

var reRustDeskSafeFile = regexp.MustCompile(`[^a-zA-Z0-9._-]+`)

func rustDeskExtractReqHost(rHost string) string {
	h := strings.TrimSpace(rHost)
	if h == "" {
		return ""
	}
	if parsed, _, err := net.SplitHostPort(h); err == nil {
		h = parsed
	}
	return strings.Trim(h, "[]")
}

func rustDeskPrimaryLANIP() string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return ""
	}
	fallback := ""
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := ifc.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			ipNet, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			v4 := ipNet.IP.To4()
			if v4 == nil || v4.IsLoopback() || v4.IsLinkLocalUnicast() {
				continue
			}
			s := v4.String()
			if ifc.Name == "eth0" || ifc.Name == "bond0" || ifc.Name == "br0" {
				return s
			}
			if fallback == "" {
				fallback = s
			}
		}
	}
	return fallback
}

func validRustDeskHost(h string) bool {
	h = strings.TrimSpace(strings.Trim(h, "[]"))
	if h == "" || len(h) > 253 {
		return false
	}
	if net.ParseIP(h) != nil {
		return true
	}
	return reRelayHost.MatchString(h)
}

func encodeRustDeskClientConfig(idServer, relayServer, pubKey string) string {
	payload := struct {
		Host  string `json:"host"`
		Relay string `json:"relay"`
		Key   string `json:"key"`
	}{
		Host:  idServer,
		Relay: relayServer,
		Key:   pubKey,
	}
	raw, _ := json.Marshal(payload)
	b64 := strings.TrimRight(base64.StdEncoding.EncodeToString(raw), "=")
	b := []byte(b64)
	for i, j := 0, len(b)-1; i < j; i, j = i+1, j-1 {
		b[i], b[j] = b[j], b[i]
	}
	return string(b)
}

func rustDeskWinSetupAvailable() bool {
	if mock {
		return true
	}
	info, err := os.Lstat(rustDeskWinSetupPath)
	return err == nil && info.Mode()&os.ModeSymlink == 0 && info.Mode().IsRegular()
}

type rustDeskResolvedClient struct {
	Host            string
	IDServer        string
	RelayServer     string
	PublicKey       string
	ConfigString    string
	WinSetupReady   bool
	QRDataURI       string
}

func resolveRustDeskClient(rawHost, reqHost string) (*rustDeskResolvedClient, error) {
	cfg := loadRustDeskConfig()
	pubKey := readRustDeskPublicKey(cfg.DataDir)
	if mock && pubKey == "" && rustDeskBinDir() != "" {
		pubKey = "mock-rustdesk-ed25519-key=="
	}
	if boolOrTrue(cfg.RequireKey) && pubKey == "" {
		return nil, bad("aún no se ha generado la clave pública id_ed25519.pub; inicia RustDesk Server una vez")
	}

	host := strings.TrimSpace(rawHost)
	if host != "" {
		host = strings.Trim(host, "[]")
		if !validRustDeskHost(host) {
			return nil, bad("dirección IP o dominio de servidor inválido (sin http:// ni puerto)")
		}
	} else if cfg.RelayHost != "" && validRustDeskHost(cfg.RelayHost) {
		host = cfg.RelayHost
	} else if rh := rustDeskExtractReqHost(reqHost); validRustDeskHost(rh) {
		host = rh
	} else if lan := rustDeskPrimaryLANIP(); lan != "" {
		host = lan
	} else {
		host = "127.0.0.1"
	}

	idServer := host
	if strings.Contains(host, ":") {
		idServer = "[" + host + "]"
	}
	if cfg.IDPort != 0 && cfg.IDPort != 21116 {
		idServer = net.JoinHostPort(host, strconv.Itoa(cfg.IDPort))
	}

	relayServer := host
	if strings.Contains(host, ":") {
		relayServer = "[" + host + "]"
	}
	if cfg.RelayPort != 0 && cfg.RelayPort != 21117 {
		relayServer = net.JoinHostPort(host, strconv.Itoa(cfg.RelayPort))
	}

	cfgStr := encodeRustDeskClientConfig(idServer, relayServer, pubKey)
	qrData := ""
	if png, err := qrcode.Encode("config="+cfgStr, qrcode.Medium, 256); err == nil {
		qrData = "data:image/png;base64," + base64.StdEncoding.EncodeToString(png)
	}

	return &rustDeskResolvedClient{
		Host:          host,
		IDServer:      idServer,
		RelayServer:   relayServer,
		PublicKey:     pubKey,
		ConfigString:  cfgStr,
		WinSetupReady: rustDeskWinSetupAvailable(),
		QRDataURI:     qrData,
	}, nil
}

func getRustDeskClientConfig(r *http.Request) (any, error) {
	rc, err := resolveRustDeskClient(r.URL.Query().Get("host"), r.Host)
	if err != nil {
		return nil, err
	}
	return H{
		"host":          rc.Host,
		"idServer":      rc.IDServer,
		"relayServer":   rc.RelayServer,
		"publicKey":     rc.PublicKey,
		"configString":  rc.ConfigString,
		"qr":            rc.QRDataURI,
		"winSetupReady": rc.WinSetupReady,
	}, nil
}

func buildRustDeskSetupTrailer(rc *rustDeskResolvedClient) []byte {
	obj := struct {
		Host         string `json:"host"`
		Relay        string `json:"relay"`
		Key          string `json:"key"`
		ConfigString string `json:"configString"`
	}{
		Host:         rc.IDServer,
		Relay:        rc.RelayServer,
		Key:          rc.PublicKey,
		ConfigString: rc.ConfigString,
	}
	jb, _ := json.Marshal(obj)
	return []byte(fmt.Sprintf("\nJNRD_CFG_BEGIN\n%s\nJNRD_CFG_END:%08x\n", string(jb), len(jb)))
}

func handleRustDeskWinSetupDownload(w http.ResponseWriter, r *http.Request) {
	rc, err := resolveRustDeskClient(r.URL.Query().Get("host"), r.Host)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, H{"error": err.Error()})
		return
	}
	trailer := buildRustDeskSetupTrailer(rc)
	safeHost := reRustDeskSafeFile.ReplaceAllString(rc.Host, "_")
	safeHost = strings.Trim(safeHost, "_")
	if safeHost == "" {
		safeHost = "nas"
	}
	fname := fmt.Sprintf("JecoNAS-RustDesk-Setup-%s.exe", safeHost)

	if mock {
		w.Header().Set("Content-Type", "application/vnd.microsoft.portable-executable")
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, fname))
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write([]byte("MZ-mock-JecoNAS-RustDesk-Setup"))
		_, _ = w.Write(trailer)
		return
	}

	f, err := os.OpenFile(rustDeskWinSetupPath, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		writeJSON(w, http.StatusNotFound, H{"error": "ejecutable JecoNAS-RustDesk-Setup.exe no incluido en esta imagen"})
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		writeJSON(w, http.StatusNotFound, H{"error": "ejecutable JecoNAS-RustDesk-Setup.exe no válido"})
		return
	}

	w.Header().Set("Content-Type", "application/vnd.microsoft.portable-executable")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, fname))
	w.Header().Set("Content-Length", strconv.FormatInt(info.Size()+int64(len(trailer)), 10))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = io.Copy(w, f)
	_, _ = w.Write(trailer)
}
