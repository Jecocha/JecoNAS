package main

import (
	"crypto/rand"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
)

// ================================================================ TRANSMISSION 4.1.4 (CLIENTE BITTORRENT)

type TransmissionConfig struct {
	Enabled       bool   `json:"enabled"`
	Port          int    `json:"port"`                    // 9091 por defecto (WebUI / RPC HTTP)
	PeerPort      int    `json:"peerPort"`                // 51413 por defecto (P2P TCP/UDP)
	ConfigDir     string `json:"configDir"`               // /data/transmission/config
	DownloadDir   string `json:"downloadDir"`             // /data/transmission/downloads
	IncompleteDir string `json:"incompleteDir"`           // /data/transmission/incomplete (opcional)
	WatchDir      string `json:"watchDir"`                // /data/transmission/watch (opcional)
	User          string `json:"user"`                    // admin
	Password      string `json:"password,omitempty"`      // solo entrada en POST, nunca persistida en claro
	HasPassword   bool   `json:"hasPassword,omitempty"`   // true si hay rpc-password en settings.json
	UPnP          bool   `json:"upnp"`                    // mapeo UPnP / NAT-PMP
	MemMaxMB      int    `json:"memMaxMB"`                // 160 MB en RN104, 256 MB en amd64
}

type TransmissionStatus struct {
	Installed  bool   `json:"installed"`
	InstallDir string `json:"installDir"`
	Version    string `json:"version"`
	Running    bool   `json:"running"`
	Enabled    bool   `json:"enabled"`
	MemMB      int    `json:"memMB"`
}

var trMu sync.Mutex

var transmissionRequiredLibs = []string{
	"libb64.so.0d",
	"libbrotlicommon.so.1",
	"libbrotlidec.so.1",
	"libcurl.so.4",
	"libdeflate.so.0",
	"libevent_core-2.1.so.7",
	"libevent_extra-2.1.so.7",
	"libminiupnpc.so.18",
	"libnatpmp.so.1",
	"libnghttp2.so.14",
	"libnghttp3.so.9",
	"libpsl.so.5",
	"librtmp.so.1",
}

func defaultTransmissionMemMB() int {
	if nativeAppArch() == "amd64" {
		return 256
	}
	return 160
}

func maxTransmissionMemMB() int {
	maxMemMB := 384
	if totalMB := int(memInfo()["MemTotal"] >> 20); totalMB > 1024 {
		maxMemMB = totalMB * 3 / 4
		if maxMemMB > 4096 {
			maxMemMB = 4096
		}
	}
	return maxMemMB
}

func transmissionBinDir() string {
	if inst, ok := getInstalledApp("transmission"); ok && inst.BinDir != "" {
		if _, err := os.Stat(sysPath(filepath.Join(inst.BinDir, "transmission-daemon"))); err == nil {
			return inst.BinDir
		}
	}
	return ""
}

func loadTransmissionConfig() TransmissionConfig {
	var c TransmissionConfig
	baseMnt := defaultAppBaseMount()
	if err := loadJSON("transmission.json", &c); err != nil {
		return TransmissionConfig{
			Enabled:       false,
			Port:          9091,
			PeerPort:      51413,
			ConfigDir:     filepath.Join(baseMnt, "transmission", "config"),
			DownloadDir:   filepath.Join(baseMnt, "transmission", "downloads"),
			IncompleteDir: filepath.Join(baseMnt, "transmission", "incomplete"),
			WatchDir:      filepath.Join(baseMnt, "transmission", "watch"),
			User:          "admin",
			UPnP:          true,
			MemMaxMB:      defaultTransmissionMemMB(),
		}
	}
	if c.Port == 0 {
		c.Port = 9091
	}
	if c.PeerPort == 0 {
		c.PeerPort = 51413
	}
	if c.ConfigDir == "" {
		c.ConfigDir = filepath.Join(baseMnt, "transmission", "config")
	}
	if c.DownloadDir == "" {
		c.DownloadDir = filepath.Join(baseMnt, "transmission", "downloads")
	}
	if c.User == "" {
		c.User = "admin"
	}
	maxMem := maxTransmissionMemMB()
	if c.MemMaxMB < 64 || c.MemMaxMB > maxMem {
		c.MemMaxMB = defaultTransmissionMemMB()
	}
	if c.Password != "" {
		c.HasPassword = true
		c.Password = ""
	}
	return c
}

func hashTransmissionPassword(pass string) (string, error) {
	const saltChars = "0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ./"
	var rb [8]byte
	if _, err := rand.Read(rb[:]); err != nil {
		return "", err
	}
	var sb strings.Builder
	sb.Grow(8)
	for _, b := range rb {
		sb.WriteByte(saltChars[int(b)%len(saltChars)])
	}
	salt := sb.String()
	sum := sha1.Sum([]byte(pass + salt))
	return "{" + hex.EncodeToString(sum[:]) + salt, nil
}

func transmissionHasPassword(cfgDir string) bool {
	if cfgDir == "" || (!mock && hasSymlinkComponent("/", cfgDir)) {
		return false
	}
	p := sysPath(filepath.Join(cfgDir, "settings.json"))
	f, err := os.OpenFile(p, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > (1<<20) {
		return false
	}
	b, err := io.ReadAll(io.LimitReader(f, 1<<20))
	if err != nil {
		return false
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		return false
	}
	pw, _ := m["rpc-password"].(string)
	return strings.TrimSpace(pw) != ""
}

func writeTransmissionSettingsJSON(cfgDir string, req TransmissionConfig, rawPass string, passChanged bool) error {
	realCfgDir := sysPath(cfgDir)
	if err := os.MkdirAll(realCfgDir, 0o700); err != nil {
		return err
	}
	if hasSymlinkComponent(fsRoot, realCfgDir) {
		return bad("el directorio de configuración de Transmission contiene enlaces simbólicos")
	}

	settingsPath := filepath.Join(realCfgDir, "settings.json")
	m := map[string]any{}
	if f, err := os.OpenFile(settingsPath, os.O_RDONLY|syscall.O_NOFOLLOW, 0); err == nil {
		info, serr := f.Stat()
		if serr == nil && info.Mode().IsRegular() && info.Size() <= (2<<20) {
			if b, rerr := io.ReadAll(io.LimitReader(f, 2<<20)); rerr == nil {
				_ = json.Unmarshal(b, &m)
			}
		}
		_ = f.Close()
	} else if !os.IsNotExist(err) {
		return err
	}

	// Valores por defecto optimizados la primera vez (sin pisar ajustes manuales posteriores de la WebUI)
	setDefault := func(k string, v any) {
		if _, ok := m[k]; !ok {
			m[k] = v
		}
	}
	if nativeAppArch() == "amd64" {
		setDefault("cache-size-mb", 16)
		setDefault("peer-limit-global", 200)
		setDefault("peer-limit-per-torrent", 50)
		setDefault("download-queue-size", 5)
	} else {
		setDefault("cache-size-mb", 4)
		setDefault("peer-limit-global", 100)
		setDefault("peer-limit-per-torrent", 30)
		setDefault("download-queue-size", 3)
	}
	setDefault("download-queue-enabled", true)
	setDefault("utp-enabled", true)
	setDefault("encryption", 1)
	setDefault("umask", 2) // 0002 octal -> compatible con grupo users/SMB
	setDefault("dht-enabled", true)
	setDefault("pex-enabled", true)
	setDefault("lpd-enabled", false)
	setDefault("start-added-torrents", true)
	setDefault("trash-original-torrent-files", false)

	existingPass, _ := m["rpc-password"].(string)
	if passChanged {
		hashed, err := hashTransmissionPassword(rawPass)
		if err != nil {
			return err
		}
		m["rpc-password"] = hashed
	} else if strings.TrimSpace(existingPass) == "" {
		return bad("debes introducir una contraseña (mín. 8 caracteres) para configurar el usuario '%s' en Transmission", req.User)
	}

	m["rpc-enabled"] = true
	m["rpc-bind-address"] = "0.0.0.0"
	m["rpc-port"] = req.Port
	m["rpc-url"] = "/transmission/"
	m["rpc-authentication-required"] = true
	m["rpc-username"] = req.User
	m["rpc-whitelist-enabled"] = false
	m["rpc-host-whitelist-enabled"] = false
	m["download-dir"] = req.DownloadDir
	m["incomplete-dir-enabled"] = req.IncompleteDir != ""
	if req.IncompleteDir != "" {
		m["incomplete-dir"] = req.IncompleteDir
	}
	m["watch-dir-enabled"] = req.WatchDir != ""
	if req.WatchDir != "" {
		m["watch-dir"] = req.WatchDir
	}
	m["peer-port"] = req.PeerPort
	m["port-forwarding-enabled"] = req.UPnP

	out, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	out = append(out, '\n')
	tmpPath := settingsPath + ".tmp"
	if err := os.WriteFile(tmpPath, out, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, settingsPath); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

func renderTransmissionUnit(binDir string, req TransmissionConfig) string {
	cfgDir := req.ConfigDir
	if cfgDir == "" {
		cfgDir = filepath.Join(defaultAppBaseMount(), "transmission", "config")
	}
	dlDir := req.DownloadDir
	if dlDir == "" {
		dlDir = filepath.Join(defaultAppBaseMount(), "transmission", "downloads")
	}
	memMB := req.MemMaxMB
	maxMem := maxTransmissionMemMB()
	if memMB < 64 || memMB > maxMem {
		memMB = defaultTransmissionMemMB()
	}

	rwPaths := []string{"-" + cfgDir, "-" + dlDir}
	if req.IncompleteDir != "" {
		rwPaths = append(rwPaths, "-"+req.IncompleteDir)
	}
	if req.WatchDir != "" {
		rwPaths = append(rwPaths, "-"+req.WatchDir)
	}

	binPath := filepath.Join(binDir, "transmission-daemon")
	libDir := filepath.Join(binDir, "lib")
	webDir := filepath.Join(binDir, "web")

	return fmt.Sprintf(`[Unit]
Description=Transmission 4.1.4 BitTorrent Daemon
After=network-online.target local-fs.target jeconas-mount-btrfs.service

[Service]
Type=simple
User=transmission
Group=users
Environment="TR_CONFIG_DIR=%s"
Environment="LD_LIBRARY_PATH=%s"
Environment="TRANSMISSION_WEB_HOME=%s"
ExecStartPre=/bin/sh -c 'test -d "$TR_CONFIG_DIR" && test "$(stat -c %%%%d "$TR_CONFIG_DIR")" != "$(stat -c %%%%d /)"'
ExecStart=%s -f --config-dir ${TR_CONFIG_DIR}
UMask=0002
NoNewPrivileges=yes
ProtectSystem=strict
ProtectHome=yes
PrivateTmp=yes
PrivateDevices=yes
ProtectKernelTunables=yes
ProtectKernelModules=yes
ProtectControlGroups=yes
RestrictSUIDSGID=yes
LockPersonality=yes
ReadWritePaths=%s
Nice=10
IOSchedulingClass=idle
MemoryMax=%dM
Restart=on-failure
RestartSec=5s

[Install]
WantedBy=multi-user.target
`, cfgDir, libDir, webDir, binPath, strings.Join(rwPaths, " "), memMB)
}

func writeTransmissionUnit(binDir string, req TransmissionConfig) error {
	if binDir == "" {
		return bad("Transmission no está instalado")
	}
	unit := renderTransmissionUnit(binDir, req)
	return writeSys("/etc/systemd/system/transmission-daemon.service", unit, 0o644)
}

func ensureTransmissionUser() error {
	if mock {
		return nil
	}
	if _, ok := lookupUID("transmission"); ok {
		return nil
	}
	// Crear usuario/grupo de sistema aislado (por si se actualizó un rootfs antiguo vía .jup)
	_, err := run("sh", "-c", `
if ! id transmission >/dev/null 2>&1; then
  ID=$(awk -F: '{used[$3]=1} END {for(i=950;i>=500;i--) if(!used[i]){print i; exit}}' /etc/passwd /etc/group)
  groupadd -g "$ID" transmission 2>/dev/null || true
  useradd -u "$ID" -g "$ID" -d /nonexistent -s /usr/sbin/nologin -c "Transmission BitTorrent" transmission
fi`)
	return err
}

func readTransmissionStatus() TransmissionStatus {
	c := loadTransmissionConfig()
	binDir := transmissionBinDir()
	ver := "4.1.4"
	if inst, ok := getInstalledApp("transmission"); ok && inst.Version != "" {
		ver = inst.Version
	}
	if mock {
		r, en := mockServiceState("transmission-daemon")
		mem := 0
		if r {
			mem = 32
		}
		return TransmissionStatus{
			Installed:  binDir != "",
			InstallDir: binDir,
			Version:    "Transmission " + ver,
			Running:    r,
			Enabled:    en,
			MemMB:      mem,
		}
	}
	st := TransmissionStatus{
		Installed:  binDir != "",
		InstallDir: binDir,
		Version:    "Transmission " + ver,
		Enabled:    c.Enabled,
	}
	out, err := run("systemctl", "show", "transmission-daemon.service", "--property=ActiveState,UnitFileState,MemoryCurrent")
	if err == nil {
		for _, line := range strings.Split(out, "\n") {
			p := strings.SplitN(strings.TrimSpace(line), "=", 2)
			if len(p) != 2 {
				continue
			}
			switch p[0] {
			case "ActiveState":
				st.Running = p[1] == "active"
			case "UnitFileState":
				st.Enabled = p[1] == "enabled"
			case "MemoryCurrent":
				if v, e := strconv.ParseUint(p[1], 10, 64); e == nil && v < (1<<40) {
					st.MemMB = int(v >> 20)
				}
			}
		}
	}
	return st
}

func getTransmission(r *http.Request) (any, error) {
	c := loadTransmissionConfig()
	hasPass := transmissionHasPassword(c.ConfigDir)
	if c.HasPassword {
		hasPass = true
	}
	return H{"config": c, "hasPassword": hasPass, "maxMemMB": maxTransmissionMemMB(), "status": readTransmissionStatus()}, nil
}

func applyTransmission(req TransmissionConfig, rawPass string, passChanged bool) error {
	binDir := transmissionBinDir()
	if binDir == "" {
		if req.Enabled {
			return bad("Transmission no está instalado; instálalo primero desde el Gestor de APPs")
		}
		return nil
	}
	if req.Enabled && !mock {
		for _, p := range []string{req.ConfigDir, req.DownloadDir, req.IncompleteDir, req.WatchDir} {
			if p != "" && !isOnNonRootMount(p) {
				return bad("el directorio '%s' está en la NAND/sistema raíz; monta primero tu volumen de datos", p)
			}
		}
		for _, p := range []string{binDir, req.ConfigDir, req.DownloadDir, req.IncompleteDir, req.WatchDir} {
			if p != "" && hasSymlinkComponent("/", p) {
				return bad("las rutas de Transmission no pueden contener enlaces simbólicos")
			}
		}
	}
	if err := writeTransmissionUnit(binDir, req); err != nil {
		return err
	}
	if mock {
		if req.Enabled {
			if err := writeTransmissionSettingsJSON(req.ConfigDir, req, rawPass, passChanged); err != nil {
				return err
			}
			mockServiceAction("transmission-daemon", "enable")
			mockServiceAction("transmission-daemon", "start")
		} else {
			if passChanged {
				if err := writeTransmissionSettingsJSON(req.ConfigDir, req, rawPass, true); err != nil {
					return err
				}
			}
			mockServiceAction("transmission-daemon", "disable")
			mockServiceAction("transmission-daemon", "stop")
		}
		return nil
	}

	if req.Enabled {
		for _, p := range []string{binDir, req.ConfigDir, req.DownloadDir, req.IncompleteDir, req.WatchDir} {
			if p != "" && hasSymlinkComponent("/", p) {
				return bad("las rutas de Transmission no pueden contener enlaces simbólicos")
			}
		}
		if err := ensureTransmissionUser(); err != nil {
			return err
		}
		// Detener antes de escribir settings.json (Transmission guarda en memoria al salir)
		_, _ = run("systemctl", "stop", "transmission-daemon")

		for _, p := range []string{binDir, req.ConfigDir, req.DownloadDir, req.IncompleteDir, req.WatchDir} {
			if p != "" {
				if err := ensureTraverseAncestors(p); err != nil {
					return err
				}
			}
		}
		if err := os.MkdirAll(req.ConfigDir, 0o700); err != nil {
			return err
		}
		for _, d := range []string{req.DownloadDir, req.IncompleteDir, req.WatchDir} {
			if d == "" {
				continue
			}
			if err := os.MkdirAll(d, 0o775); err != nil {
				return err
			}
		}
		for _, p := range []string{req.ConfigDir, req.DownloadDir, req.IncompleteDir, req.WatchDir} {
			if p != "" && hasSymlinkComponent("/", p) {
				return bad("las rutas de Transmission no pueden contener enlaces simbólicos")
			}
		}
		_ = os.Chmod(req.ConfigDir, 0o700)
		// Desactivar CoW en Btrfs (best-effort) para evitar fragmentación con I/O aleatorio de torrents
		for _, cowDir := range []string{req.DownloadDir, req.IncompleteDir} {
			if cowDir != "" {
				_, _ = run("chattr", "+C", cowDir)
			}
		}
		if err := writeTransmissionSettingsJSON(req.ConfigDir, req, rawPass, passChanged); err != nil {
			return err
		}
		if _, err := run("chown", "-Rh", "transmission:transmission", req.ConfigDir); err != nil {
			return fmt.Errorf("error asignando permisos de configuración a transmission: %w", err)
		}
		for _, d := range []string{req.DownloadDir, req.IncompleteDir, req.WatchDir} {
			if d != "" {
				_, _ = run("chown", "-Rh", "transmission:users", d)
				_ = os.Chmod(d, 0o775)
			}
		}
		_, _ = run("systemctl", "daemon-reload")
		_, _ = run("systemctl", "enable", "transmission-daemon")
		if _, err := run("systemctl", "restart", "transmission-daemon"); err != nil {
			return err
		}
	} else {
		if passChanged && req.ConfigDir != "" && isOnNonRootMount(req.ConfigDir) && !hasSymlinkComponent("/", req.ConfigDir) {
			_, _ = run("systemctl", "stop", "transmission-daemon")
			if err := writeTransmissionSettingsJSON(req.ConfigDir, req, rawPass, true); err != nil {
				return err
			}
			_, _ = run("chown", "-Rh", "transmission:transmission", req.ConfigDir)
		}
		_, _ = run("systemctl", "daemon-reload")
		_, _ = run("systemctl", "disable", "--now", "transmission-daemon")
	}
	return nil
}

func validateTransmissionConfig(req *TransmissionConfig, rawPass string, passChanged bool) error {
	if req.Port == 0 {
		req.Port = 9091
	}
	if req.PeerPort == 0 {
		req.PeerPort = 51413
	}
	if req.Port < 1024 || req.Port > 65535 {
		return bad("puerto Web/RPC de Transmission fuera de rango (1024-65535)")
	}
	if req.PeerPort < 1024 || req.PeerPort > 65535 || req.PeerPort == req.Port {
		return bad("puerto P2P de Transmission inválido (1024-65535 y distinto del puerto Web)")
	}
	if req.MemMaxMB == 0 {
		req.MemMaxMB = defaultTransmissionMemMB()
	}
	maxMem := maxTransmissionMemMB()
	if req.MemMaxMB < 64 || req.MemMaxMB > maxMem {
		return bad("límite de RAM fuera de rango (64-%d MB)", maxMem)
	}
	var err error
	if req.ConfigDir, err = validDataDirPath(req.ConfigDir, req.Enabled); err != nil {
		return err
	}
	if req.DownloadDir, err = validDataDirPath(req.DownloadDir, req.Enabled); err != nil {
		return err
	}
	req.IncompleteDir = strings.TrimSpace(req.IncompleteDir)
	if req.IncompleteDir != "" {
		if req.IncompleteDir, err = validDataDirPath(req.IncompleteDir, req.Enabled); err != nil {
			return err
		}
	}
	req.WatchDir = strings.TrimSpace(req.WatchDir)
	if req.WatchDir != "" {
		if req.WatchDir, err = validDataDirPath(req.WatchDir, req.Enabled); err != nil {
			return err
		}
	}
	req.User = strings.TrimSpace(req.User)
	if !reAirUser.MatchString(req.User) {
		return bad("usuario de Transmission inválido (2-32 caracteres alfanuméricos)")
	}
	if passChanged && (len(rawPass) < 8 || len(rawPass) > 128 || strings.ContainsAny(rawPass, "\r\n\x00")) {
		return bad("la contraseña de Transmission debe tener entre 8 y 128 caracteres sin saltos de línea")
	}
	return nil
}

func postTransmission(r *http.Request) (any, error) {
	defer invalidateHomeCache()
	trMu.Lock()
	defer trMu.Unlock()

	var req TransmissionConfig
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	cur := loadTransmissionConfig()
	rawPass := req.Password
	passChanged := rawPass != ""
	if err := validateTransmissionConfig(&req, rawPass, passChanged); err != nil {
		return nil, err
	}

	// Nunca almacenar la contraseña de Transmission en claro dentro de transmission.json
	req.Password = ""
	req.HasPassword = cur.HasPassword || passChanged || transmissionHasPassword(req.ConfigDir)
	if err := applyTransmission(req, rawPass, passChanged); err != nil {
		return nil, err
	}
	if err := saveJSON("transmission.json", req); err != nil {
		return nil, err
	}
	return H{"ok": true, "hasPassword": req.HasPassword || transmissionHasPassword(req.ConfigDir), "status": readTransmissionStatus()}, nil
}

func postTransmissionAction(r *http.Request) (any, error) {
	defer invalidateHomeCache()
	trMu.Lock()
	defer trMu.Unlock()

	var req struct {
		Action string `json:"action"` // start | stop | restart
	}
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	if req.Action != "start" && req.Action != "stop" && req.Action != "restart" {
		return nil, bad("acción Transmission inválida")
	}
	c := loadTransmissionConfig()
	if req.Action == "start" || req.Action == "restart" {
		c.Enabled = true
		if err := validateTransmissionConfig(&c, "", false); err != nil {
			return nil, err
		}
		if err := applyTransmission(c, "", false); err != nil {
			return nil, err
		}
		_ = saveJSON("transmission.json", c)
	} else {
		c.Enabled = false
		if err := applyTransmission(c, "", false); err != nil {
			return nil, err
		}
		_ = saveJSON("transmission.json", c)
	}
	return H{"ok": true, "status": readTransmissionStatus()}, nil
}
