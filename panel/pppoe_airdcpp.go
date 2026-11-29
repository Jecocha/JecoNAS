package main

// Cliente PPPoE (pppd + rp-pppoe.so + VLAN 802.1Q + MSS clamping)
// y gestión gráfica de AirDC++ Web Client 2.14.0 (/opt/airdcpp/airdcppd).

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// ================================================================ CLIENTE PPPoE

type PPPoEConfig struct {
	Enabled      bool   `json:"enabled"`
	Iface        string `json:"iface"`  // eth0 | eth1 | bond0
	VlanID       int    `json:"vlanId"` // 0 = sin VLAN, 1..4094 (ej: 6 Movistar, 20 Digi)
	User         string `json:"user"`
	Password     string `json:"password"`
	ServiceName  string `json:"serviceName"`
	MTU          int    `json:"mtu"` // 1492 por defecto (576..1500)
	DefaultRoute bool   `json:"defaultRoute"`
	UsePeerDNS   bool   `json:"usePeerDNS"`
	MSSClamp     bool   `json:"mssClamp"`
}

type PPPoEStatus struct {
	Connected bool   `json:"connected"`
	Iface     string `json:"iface"`
	ParentDev string `json:"parentDev"`
	IP        string `json:"ip"`
	PeerIP    string `json:"peerIp"`
	RxBytes   uint64 `json:"rxBytes"`
	TxBytes   uint64 `json:"txBytes"`
	State     string `json:"state"` // active | connecting | disabled
}

var (
	pppoeMu      sync.Mutex
	airMu        sync.Mutex
	rePPPoESafe  = regexp.MustCompile(`^[^\x00-\x1f\x7f"'` + "`" + `\\]{0,128}$`)
	reAirUser    = regexp.MustCompile(`^[A-Za-z0-9._-]{2,32}$`)
	reAirDirPath = regexp.MustCompile(`^/[a-zA-Z0-9._/-]{1,200}$`)
)

func loadPPPoEConfig() PPPoEConfig {
	var c PPPoEConfig
	if err := loadJSON("pppoe.json", &c); err != nil {
		c = PPPoEConfig{
			Enabled:      false,
			Iface:        "eth0",
			VlanID:       0,
			MTU:          1492,
			DefaultRoute: true,
			UsePeerDNS:   true,
			MSSClamp:     true,
		}
	}
	if c.Iface == "" {
		c.Iface = "eth0"
	}
	if c.MTU < 576 || c.MTU > 1500 {
		c.MTU = 1492
	}
	return c
}

func pppoeParentDev(c PPPoEConfig) string {
	if c.VlanID > 0 {
		return fmt.Sprintf("pppoe.%d", c.VlanID)
	}
	return c.Iface
}

func readPPPoEStatus() PPPoEStatus {
	c := loadPPPoEConfig()
	parent := pppoeParentDev(c)
	if !c.Enabled {
		return PPPoEStatus{Connected: false, Iface: "ppp0", ParentDev: parent, State: "disabled"}
	}
	if mock {
		return PPPoEStatus{
			Connected: true,
			Iface:     "ppp0",
			ParentDev: parent,
			IP:        "88.14.221.45",
			PeerIP:    "192.168.144.1",
			RxBytes:   482344960,
			TxBytes:   91226112,
			State:     "active",
		}
	}
	st := PPPoEStatus{Iface: "ppp0", ParentDev: parent, State: "connecting"}
	ifc, err := net.InterfaceByName("ppp0")
	if err != nil {
		return st
	}
	st.RxBytes, _ = strconv.ParseUint(sysNet("ppp0", "statistics/rx_bytes"), 10, 64)
	st.TxBytes, _ = strconv.ParseUint(sysNet("ppp0", "statistics/tx_bytes"), 10, 64)
	if addrs, err := ifc.Addrs(); err == nil {
		for _, a := range addrs {
			s := a.String()
			if !strings.Contains(s, ":") {
				st.IP = strings.Split(s, "/")[0]
				st.Connected = true
				st.State = "active"
				break
			}
		}
	}
	if out, err := run("ip", "-4", "addr", "show", "dev", "ppp0"); err == nil {
		parts := strings.Fields(out)
		for i := 0; i < len(parts)-1; i++ {
			if parts[i] == "peer" {
				st.PeerIP = strings.Split(parts[i+1], "/")[0]
				break
			}
		}
	}
	return st
}

func pppoePublicView() H {
	c := loadPPPoEConfig()
	hasPass := c.Password != ""
	c.Password = ""
	return H{"config": c, "hasPassword": hasPass, "status": readPPPoEStatus()}
}

func getPPPoE(r *http.Request) (any, error) {
	return pppoePublicView(), nil
}

func pppoeDropinPath(ifn string) string {
	if ifn == "bond0" {
		return "/etc/systemd/network/06-bond0.network.d/pppoe-vlan.conf"
	}
	return "/etc/systemd/network/10-" + ifn + ".network.d/pppoe-vlan.conf"
}

func cleanupPPPoEVlanFiles() {
	for _, ifn := range []string{"eth0", "eth1", "bond0"} {
		_ = os.Remove(sysPath(pppoeDropinPath(ifn)))
	}
	_ = os.Remove(sysPath("/etc/systemd/network/10-bond0.network.d/pppoe-vlan.conf"))
	_ = os.Remove(sysPath("/etc/systemd/network/10-pppoe-vlan.netdev"))
	_ = os.Remove(sysPath("/etc/systemd/network/10-pppoe-vlan.network"))
}

func postPPPoE(r *http.Request) (any, error) {
	defer invalidateHomeCache()
	pppoeMu.Lock()
	defer pppoeMu.Unlock()

	var req PPPoEConfig
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	cur := loadPPPoEConfig()
	if req.Password == "" {
		req.Password = cur.Password
	}
	if !reIface.MatchString(req.Iface) {
		return nil, bad("interfaz PPPoE inválida")
	}
	if req.VlanID < 0 || req.VlanID > 4094 {
		return nil, bad("VLAN ID fuera de rango (0 = sin VLAN, 1-4094)")
	}
	if req.MTU == 0 {
		req.MTU = 1492
	}
	if req.MTU < 576 || req.MTU > 1500 {
		return nil, bad("MTU PPPoE fuera de rango (576-1500)")
	}
	req.User = strings.TrimSpace(req.User)
	req.ServiceName = strings.TrimSpace(req.ServiceName)
	if !rePPPoESafe.MatchString(req.User) || !rePPPoESafe.MatchString(req.Password) || !rePPPoESafe.MatchString(req.ServiceName) {
		return nil, bad("caracteres inválidos en usuario, contraseña o servicio PPPoE")
	}
	if req.Enabled && req.User == "" {
		return nil, bad("indica el usuario PPPoE de tu operador")
	}
	netMu.Lock()
	defer netMu.Unlock()
	if req.Enabled {
		if loadBridgeConf().Enabled {
			return nil, bad("desactiva el Modo Bridge (br0) antes de habilitar PPPoE")
		}
		if rc := loadRouterConf(); rc.Enabled && (req.Iface == rc.LanIface || req.Iface == rc.WanIface) {
			return nil, bad("la interfaz %s está asignada al Modo Router (%s/%s); usa la otra boca Ethernet para PPPoE", req.Iface, rc.WanIface, rc.LanIface)
		}
		clearActiveFallback(req.Iface)
	}

	oldVlan := 0
	if cur.VlanID > 0 && (!req.Enabled || req.VlanID != cur.VlanID || req.Iface != cur.Iface) {
		oldVlan = cur.VlanID
	}
	// Limpiar VLAN previa antes de regenerar
	cleanupPPPoEVlanFiles()

	parentDev := pppoeParentDev(req)
	if req.Enabled && req.VlanID > 0 {
		netdev := fmt.Sprintf("# Generado por JecoNAS PPPoE\n[NetDev]\nName=%s\nKind=vlan\n\n[VLAN]\nId=%d\n", parentDev, req.VlanID)
		if err := writeSys("/etc/systemd/network/10-pppoe-vlan.netdev", netdev, 0o644); err != nil {
			return nil, err
		}

		dropin := fmt.Sprintf("# Generado por JecoNAS PPPoE\n[Network]\nVLAN=%s\n", parentDev)
		if err := writeSys(pppoeDropinPath(req.Iface), dropin, 0o644); err != nil {
			return nil, err
		}

		vnet := fmt.Sprintf("# Generado por JecoNAS PPPoE\n[Match]\nName=%s\n\n[Link]\nRequiredForOnline=no\n\n[Network]\nDHCP=no\nLinkLocalAddressing=no\nConfigureWithoutCarrier=yes\n", parentDev)
		if err := writeSys("/etc/systemd/network/10-pppoe-vlan.network", vnet, 0o644); err != nil {
			return nil, err
		}
	}

	if req.Enabled {
		// Generar /etc/ppp/peers/jeconas-pppoe con sintaxis moderna de Debian 13 ppp 2.5.x
		var pb strings.Builder
		pb.WriteString("# Generado por JecoNAS\n")
		pb.WriteString("plugin pppoe.so\n")
		fmt.Fprintf(&pb, "nic-%s\n", parentDev)
		fmt.Fprintf(&pb, "user \"%s\"\n", req.User)
		pb.WriteString("noauth\n")
		pb.WriteString("hide-password\n")
		pb.WriteString("persist\n")
		pb.WriteString("maxfail 0\n")
		pb.WriteString("holdoff 5\n")
		pb.WriteString("lcp-echo-interval 20\n")
		pb.WriteString("lcp-echo-failure 3\n")
		pb.WriteString("noipdefault\n")
		fmt.Fprintf(&pb, "mtu %d\nmru %d\n", req.MTU, req.MTU)
		if req.DefaultRoute {
			pb.WriteString("defaultroute\nreplacedefaultroute\n")
		} else {
			pb.WriteString("nodefaultroute\n")
		}
		if req.UsePeerDNS {
			pb.WriteString("usepeerdns\n")
		}
		if req.ServiceName != "" {
			fmt.Fprintf(&pb, "pppoe-service \"%s\"\n", req.ServiceName)
		}
		if err := writeSys("/etc/ppp/peers/jeconas-pppoe", pb.String(), 0o640); err != nil {
			return nil, err
		}

		secretLine := fmt.Sprintf("# Generado por JecoNAS\n\"%s\" * \"%s\" *\n", req.User, req.Password)
		if err := writeSys("/etc/ppp/pap-secrets", secretLine, 0o600); err != nil {
			return nil, err
		}
		if err := writeSys("/etc/ppp/chap-secrets", secretLine, 0o600); err != nil {
			return nil, err
		}

		// Hook DNS para systemd-resolved (Debian 13 0000usepeerdns omite systemd-resolved)
		if req.UsePeerDNS {
			upDNS := "#!/bin/sh\n[ -n \"$USEPEERDNS\" ] || exit 0\n[ -n \"$PPP_IFACE\" ] || exit 0\nif [ -n \"$DNS1\" ] || [ -n \"$DNS2\" ]; then\n  resolvectl dns \"$PPP_IFACE\" $DNS1 $DNS2 2>/dev/null || true\n  resolvectl domain \"$PPP_IFACE\" \"~.\" 2>/dev/null || true\nfi\n"
			downDNS := "#!/bin/sh\n[ -n \"$PPP_IFACE\" ] && resolvectl revert \"$PPP_IFACE\" 2>/dev/null || true\n"
			_ = writeSys("/etc/ppp/ip-up.d/98-jeconas-dns", upDNS, 0o755)
			_ = writeSys("/etc/ppp/ip-down.d/98-jeconas-dns", downDNS, 0o755)
		} else {
			_ = os.Remove(sysPath("/etc/ppp/ip-up.d/98-jeconas-dns"))
			_ = os.Remove(sysPath("/etc/ppp/ip-down.d/98-jeconas-dns"))
		}

		// Hook TCP MSS Clamping con nftables (evita paquetes fragmentados en PPPoE MTU 1492)
		if req.MSSClamp {
			upMSS := "#!/bin/sh\n[ -n \"$PPP_IFACE\" ] || exit 0\nnft delete table inet jeconas_pppoe 2>/dev/null || true\nnft add table inet jeconas_pppoe\nnft add chain inet jeconas_pppoe forward '{ type filter hook forward priority mangle; policy accept; }'\nnft add chain inet jeconas_pppoe output '{ type filter hook output priority mangle; policy accept; }'\nnft add rule inet jeconas_pppoe forward oifname \"$PPP_IFACE\" tcp flags syn / syn,rst tcp option maxseg size set rt mtu\nnft add rule inet jeconas_pppoe forward iifname \"$PPP_IFACE\" tcp flags syn / syn,rst tcp option maxseg size set rt mtu\nnft add rule inet jeconas_pppoe output oifname \"$PPP_IFACE\" tcp flags syn / syn,rst tcp option maxseg size set rt mtu\n"
			downMSS := "#!/bin/sh\nnft delete table inet jeconas_pppoe 2>/dev/null || true\n"
			_ = writeSys("/etc/ppp/ip-up.d/99-jeconas-mss", upMSS, 0o755)
			_ = writeSys("/etc/ppp/ip-down.d/99-jeconas-mss", downMSS, 0o755)
		} else {
			_ = os.Remove(sysPath("/etc/ppp/ip-up.d/99-jeconas-mss"))
			_ = os.Remove(sysPath("/etc/ppp/ip-down.d/99-jeconas-mss"))
		}

		if mock {
			mockServiceAction("jeconas-pppoe", "enable")
			mockServiceAction("jeconas-pppoe", "start")
		} else {
			if oldVlan > 0 {
				_, _ = run("ip", "link", "del", fmt.Sprintf("pppoe.%d", oldVlan))
			}
			_, _ = run("networkctl", "reload")
			if req.VlanID > 0 {
				time.Sleep(800 * time.Millisecond)
			}
			_, _ = run("systemctl", "enable", "jeconas-pppoe")
			if _, err := run("systemctl", "restart", "jeconas-pppoe"); err != nil {
				return nil, err
			}
			time.Sleep(1200 * time.Millisecond)
		}
	} else {
		_ = os.Remove(sysPath("/etc/ppp/ip-up.d/98-jeconas-dns"))
		_ = os.Remove(sysPath("/etc/ppp/ip-down.d/98-jeconas-dns"))
		_ = os.Remove(sysPath("/etc/ppp/ip-up.d/99-jeconas-mss"))
		_ = os.Remove(sysPath("/etc/ppp/ip-down.d/99-jeconas-mss"))
		if mock {
			mockServiceAction("jeconas-pppoe", "disable")
			mockServiceAction("jeconas-pppoe", "stop")
		} else {
			_, _ = run("systemctl", "disable", "--now", "jeconas-pppoe")
			_, _ = run("nft", "delete", "table", "inet", "jeconas_pppoe")
			if oldVlan > 0 {
				_, _ = run("ip", "link", "del", fmt.Sprintf("pppoe.%d", oldVlan))
			}
			_, _ = run("networkctl", "reload")
		}
	}
	if err := saveJSON("pppoe.json", req); err != nil {
		return nil, err
	}

	return H{"ok": true, "hasPassword": req.Password != "", "status": readPPPoEStatus()}, nil
}

// ================================================================ AIRDC++ WEB CLIENT 2.14.0

type AirDCPPConfig struct {
	Enabled     bool   `json:"enabled"`
	Port        int    `json:"port"`                  // 5600 por defecto (Web HTTP)
	TLSPort     int    `json:"tlsPort"`               // 0 = desactivado (o 5601 Web HTTPS)
	ConfigDir   string `json:"configDir"`             // /data/airdcpp/config
	DownloadDir string `json:"downloadDir"`           // /data/airdcpp/downloads
	User        string `json:"user"`                  // admin
	Password    string `json:"password,omitempty"`    // solo entrada en POST, nunca persistida en claro
	HasPassword bool   `json:"hasPassword,omitempty"` // true si el usuario web ya tiene clave en web-users.json
	MemMaxMB    int    `json:"memMaxMB"`              // 280 MB por defecto (128..384)
}

type AirDCPPStatus struct {
	Installed  bool   `json:"installed"`
	InstallDir string `json:"installDir"`
	Version    string `json:"version"`
	Running    bool   `json:"running"`
	Enabled    bool   `json:"enabled"`
	MemMB      int    `json:"memMB"`
}

func airDCPPBinDir() string {
	if inst, ok := getInstalledApp("airdcpp"); ok && inst.BinDir != "" {
		if _, err := os.Stat(sysPath(filepath.Join(inst.BinDir, "airdcppd"))); err == nil {
			return inst.BinDir
		}
	}
	if !mock {
		if _, err := os.Stat("/opt/airdcpp/airdcppd"); err == nil {
			return "/opt/airdcpp"
		}
	}
	return ""
}

func writeAirDCPPUnit(binDir string, req AirDCPPConfig) error {
	if binDir == "" {
		return bad("AirDC++ no está instalado")
	}
	cfgDir := req.ConfigDir
	if cfgDir == "" {
		cfgDir = filepath.Join(defaultAppBaseMount(), "airdcpp", "config")
	}
	dlDir := req.DownloadDir
	if dlDir == "" {
		dlDir = filepath.Join(defaultAppBaseMount(), "airdcpp", "downloads")
	}
	memMB := req.MemMaxMB
	if memMB < 128 || memMB > 384 {
		memMB = 280
	}
	_ = ensureAirDCPPBootXML(binDir, cfgDir)
	binPath := filepath.Join(binDir, "airdcppd")
	webRes := filepath.Join(binDir, "web-resources")
	unit := fmt.Sprintf(`[Unit]
Description=AirDC++ Web Client 2.14.0 (P2P / DC++)
After=network-online.target local-fs.target jeconas-mount-btrfs.service

[Service]
Type=simple
User=airdcpp
Group=airdcpp
Environment="AIRDCPP_CONFIG_DIR=%s"
ExecStartPre=/bin/sh -c 'test -d "$AIRDCPP_CONFIG_DIR" && test "$(stat -c %%%%d "$AIRDCPP_CONFIG_DIR")" != "$(stat -c %%%%d /)"'
ExecStart=%s -c=${AIRDCPP_CONFIG_DIR} --web-resources=%s
UMask=0077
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
ReadWritePaths=-%s -%s
Nice=10
IOSchedulingClass=idle
MemoryMax=%dM
Restart=on-failure
RestartSec=5s

[Install]
WantedBy=multi-user.target
`, cfgDir, binPath, webRes, cfgDir, dlDir, memMB)
	return writeSys("/etc/systemd/system/airdcppd.service", unit, 0o644)
}

func loadAirDCPPConfig() AirDCPPConfig {
	var c AirDCPPConfig
	baseMnt := defaultAppBaseMount()
	if err := loadJSON("airdcpp.json", &c); err != nil {
		c = AirDCPPConfig{
			Enabled:     false,
			Port:        5600,
			TLSPort:     0,
			ConfigDir:   filepath.Join(baseMnt, "airdcpp", "config"),
			DownloadDir: filepath.Join(baseMnt, "airdcpp", "downloads"),
			User:        "admin",
			MemMaxMB:    280,
		}
	}
	if c.Port == 0 {
		c.Port = 5600
	}
	if c.ConfigDir == "" {
		c.ConfigDir = "/data/airdcpp/config"
	}
	if c.DownloadDir == "" {
		c.DownloadDir = "/data/airdcpp/downloads"
	}
	if c.User == "" {
		c.User = "admin"
	}
	if c.MemMaxMB < 128 || c.MemMaxMB > 384 {
		c.MemMaxMB = 280
	}
	if c.Password != "" {
		c.HasPassword = true
		c.Password = ""
	}
	return c
}

func readAirDCPPStatus() AirDCPPStatus {
	c := loadAirDCPPConfig()
	binDir := airDCPPBinDir()
	ver := "2.14.0"
	if inst, ok := getInstalledApp("airdcpp"); ok && inst.Version != "" {
		ver = inst.Version
	}
	if mock {
		r, en := mockServiceState("airdcppd")
		mem := 0
		if r {
			mem = 78
		}
		return AirDCPPStatus{
			Installed:  binDir != "",
			InstallDir: binDir,
			Version:    "AirDC++w " + ver,
			Running:    r,
			Enabled:    en,
			MemMB:      mem,
		}
	}
	st := AirDCPPStatus{Installed: binDir != "", InstallDir: binDir, Version: "AirDC++w " + ver, Enabled: c.Enabled}
	out, err := run("systemctl", "show", "airdcppd.service", "--property=ActiveState,UnitFileState,MemoryCurrent")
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

func airDCPPPublicView() H {
	c := loadAirDCPPConfig()
	hasPass := c.HasPassword
	if !hasPass && !mock {
		if _, err := os.Stat(filepath.Join(c.ConfigDir, "web-users.json")); err == nil {
			hasPass = true
		}
	}
	c.Password = ""
	return H{"config": c, "hasPassword": hasPass, "status": readAirDCPPStatus()}
}

func getAirDCPP(r *http.Request) (any, error) {
	return airDCPPPublicView(), nil
}

func xmlEscape(s string) string {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", "\"", "&quot;", "'", "&apos;")
	return r.Replace(s)
}

func isForbiddenSystemPrefix(clean string) bool {
	for _, pref := range []string{"/etc", "/usr", "/var", "/boot", "/tmp", "/run", "/dev", "/proc", "/sys", "/root", "/bin", "/sbin", "/lib", "/opt"} {
		if clean == pref || strings.HasPrefix(clean, pref+"/") {
			return true
		}
	}
	return false
}

func validDataDirPath(p string, requireMounted bool) (string, error) {
	p = strings.TrimSpace(p)
	if p == "" || !strings.HasPrefix(p, "/") {
		return "", bad("ruta inválida: %s", p)
	}
	clean := filepath.Clean(p)
	for _, seg := range strings.Split(clean, "/") {
		if seg == ".jeconas-apps" {
			return "", bad("la ruta no puede apuntar al directorio interno .jeconas-apps")
		}
	}
	if clean == "/" || strings.Contains(clean, "..") || hasSnapshotsSegment(clean) || !reAirDirPath.MatchString(clean) {
		return "", bad("ruta inválida (usa un subdirectorio alfanumérico dentro de un volumen montado): %s", p)
	}
	if isForbiddenSystemPrefix(clean) {
		return "", bad("la ruta '%s' no puede apuntar a directorios del sistema ni tmpfs", clean)
	}
	if requireMounted {
		// Exigir subdirectorio estricto dentro de un volumen montado (nunca la raíz /data ni tmpfs)
		if !isUnderDataMount(clean, false) {
			return "", bad("la ruta '%s' debe ser un subdirectorio dentro de un volumen de datos montado (ej. /data/airdcpp/config)", clean)
		}
		if hasSymlinkComponent(fsRoot, sysPath(clean)) {
			return "", bad("la ruta '%s' no puede contener enlaces simbólicos", clean)
		}
	}
	return clean, nil
}

func runInAsAirDCPP(stdin, bin string, args ...string) (string, error) {
	uid, ok := lookupUID("airdcpp")
	gid := lookupGID("airdcpp")
	if !ok || uid < 0 || gid < 0 {
		return "", bad("usuario de sistema 'airdcpp' no encontrado")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	c := exec.CommandContext(ctx, bin, args...)
	c.SysProcAttr = &syscall.SysProcAttr{
		Credential: &syscall.Credential{Uid: uint32(uid), Gid: uint32(gid)},
	}
	c.Stdin = strings.NewReader(stdin)
	var out bytes.Buffer
	c.Stdout, c.Stderr = &out, &out
	err := c.Run()
	if err != nil {
		return out.String(), fmt.Errorf("%s: %w (%s)", bin, err, strings.TrimSpace(out.String()))
	}
	return out.String(), nil
}

func ensureTraverseAncestors(dir string) error {
	parent := filepath.Dir(dir)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return err
	}
	// Garantizar +rx en cada ancestro intermedio dentro del volumen de datos para que User=airdcpp pueda atravesarlo
	for _, m := range dataMounts() {
		cm := filepath.Clean(m)
		if strings.HasPrefix(parent, cm+"/") || parent == cm {
			cur := parent
			for cur != cm && cur != "/" && cur != "." {
				_ = os.Chmod(cur, 0o755)
				cur = filepath.Dir(cur)
			}
			break
		}
	}
	return nil
}

func writeAirDCPPWebServerJSON(cfgDir string, port, tlsPort int) error {
	p := filepath.Join(cfgDir, "web-server.json")
	doc := map[string]any{"version": 1, "settings": map[string]any{}}
	if b, err := os.ReadFile(p); err == nil {
		var existing map[string]any
		if json.Unmarshal(b, &existing) == nil {
			doc = existing
		}
	}
	doc["version"] = 1
	settings, ok := doc["settings"].(map[string]any)
	if !ok || settings == nil {
		settings = map[string]any{}
	}
	settings["web_plain_port"] = port
	settings["web_tls_port"] = tlsPort
	doc["settings"] = settings
	b, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(cfgDir, ".web-server-*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	if _, err := f.Write(b); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	_ = f.Chmod(0o600)
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, p)
}

func writeAtomicMode(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".jn-air-*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	if _, err := f.Write(data); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Chmod(mode); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

func ensureAirDCPPBootXML(binDir, cfgDir string) error {
	if binDir == "" || cfgDir == "" {
		return nil
	}
	cfgSlash := filepath.Clean(cfgDir)
	if !strings.HasSuffix(cfgSlash, "/") {
		cfgSlash += "/"
	}
	bootPath := sysPath(filepath.Join(binDir, "dcppboot.xml"))
	if _, err := os.Stat(filepath.Dir(bootPath)); err != nil {
		return err
	}
	_ = os.MkdirAll(sysPath(filepath.Join(cfgDir, "Language")), 0o750)
	_ = os.MkdirAll(sysPath(filepath.Join(cfgDir, "tmp")), 0o750)
	escaped := xmlEscape(cfgSlash)
	xml := fmt.Sprintf(`<?xml version="1.0" encoding="utf-8" standalone="yes"?>
<Boot>
  <LocalMode>0</LocalMode>
  <ConfigPath>%s</ConfigPath>
  <ResourcePath>%s</ResourcePath>
  <TempPath>%stmp/</TempPath>
</Boot>
`, escaped, escaped, escaped)
	return writeAtomicMode(bootPath, []byte(xml), 0o644)
}

func ensureAirDCPPDefaultsXML(cfgDir, dlDir string) {
	p := filepath.Join(cfgDir, "DCPlusPlus.xml")
	if _, err := os.Lstat(p); err == nil {
		return
	}
	dl := dlDir
	if !strings.HasSuffix(dl, "/") {
		dl += "/"
	}
	xml := fmt.Sprintf(`<?xml version="1.0" encoding="utf-8" standalone="yes"?>
<DCPlusPlus>
	<Settings>
		<DownloadDirectory type="string">%s</DownloadDirectory>
		<HashingMaxThreads type="int">1</HashingMaxThreads>
		<MaxHashSpeed type="int">25</MaxHashSpeed>
	</Settings>
</DCPlusPlus>
`, xmlEscape(dl))
	_ = writeAtomicMode(p, []byte(xml), 0o640)
}

func airDCPPUserExists(cfgDir, username string) bool {
	b, err := os.ReadFile(filepath.Join(cfgDir, "web-users.json"))
	if err != nil {
		return false
	}
	var doc struct {
		Settings struct {
			Users []struct {
				Username string `json:"username"`
			} `json:"users"`
		} `json:"settings"`
	}
	if json.Unmarshal(b, &doc) != nil {
		return false
	}
	for _, u := range doc.Settings.Users {
		if strings.EqualFold(u.Username, username) {
			return true
		}
	}
	return false
}

func applyAirDCPP(req AirDCPPConfig, rawPass string, passChanged bool) error {
	// En hardware real verificar que configDir y downloadDir NO estén en la NAND raíz ni en tmpfs
	if req.Enabled && !mock {
		if !isOnNonRootMount(req.ConfigDir) {
			return bad("directorio de configuración '%s' está en la NAND raíz; monta primero tu volumen de datos (ej. /data)", req.ConfigDir)
		}
		if !isOnNonRootMount(req.DownloadDir) {
			return bad("directorio de descargas '%s' está en la NAND raíz; monta primero tu volumen de datos (ej. /data)", req.DownloadDir)
		}
	}

	binDir := airDCPPBinDir()
	if binDir == "" {
		if req.Enabled {
			return bad("AirDC++ no está instalado; instálalo primero desde el Gestor de Paquetes (.japp)")
		}
		return nil
	}
	dropin := fmt.Sprintf("# Generado por JecoNAS\n[Service]\nEnvironment=\"AIRDCPP_CONFIG_DIR=%s\"\nReadWritePaths=\nReadWritePaths=-%s -%s\nMemoryMax=%dM\n",
		req.ConfigDir, req.ConfigDir, req.DownloadDir, req.MemMaxMB)
	_ = writeSys("/etc/systemd/system/airdcppd.service.d/jeconas.conf", dropin, 0o644)
	_ = writeAirDCPPUnit(binDir, req)
	if mock {
		if req.Enabled {
			mockServiceAction("airdcppd", "enable")
			mockServiceAction("airdcppd", "start")
		} else {
			mockServiceAction("airdcppd", "disable")
			mockServiceAction("airdcppd", "stop")
		}
		mockCfgDir := sysPath(req.ConfigDir)
		_ = os.MkdirAll(mockCfgDir, 0o750)
		_ = writeAirDCPPWebServerJSON(mockCfgDir, req.Port, req.TLSPort)
		ensureAirDCPPDefaultsXML(mockCfgDir, req.DownloadDir)
		return nil
	}

	if req.Enabled {
		if hasSymlinkComponent("/", req.ConfigDir) || hasSymlinkComponent("/", req.DownloadDir) || hasSymlinkComponent("/", binDir) {
			return bad("las rutas de AirDC++ no pueden contener enlaces simbólicos")
		}
		binPath := filepath.Join(binDir, "airdcppd")
		// Detener demonio en ejecución ANTES de modificar XML/JSON o añadir usuario para evitar sobrescritura al salir
		_, _ = run("systemctl", "stop", "airdcppd")

		if err := ensureTraverseAncestors(binDir); err != nil {
			return err
		}
		if err := ensureTraverseAncestors(req.ConfigDir); err != nil {
			return err
		}
		if err := ensureTraverseAncestors(req.DownloadDir); err != nil {
			return err
		}
		if err := os.MkdirAll(req.ConfigDir, 0o700); err != nil {
			return err
		}
		if err := os.MkdirAll(req.DownloadDir, 0o775); err != nil {
			return err
		}
		_ = os.MkdirAll(filepath.Join(req.ConfigDir, "Language"), 0o750)
		_ = os.MkdirAll(filepath.Join(req.ConfigDir, "tmp"), 0o750)
		if hasSymlinkComponent("/", req.ConfigDir) || hasSymlinkComponent("/", req.DownloadDir) {
			return bad("las rutas de AirDC++ no pueden contener enlaces simbólicos")
		}
		_ = os.Chmod(req.ConfigDir, 0o700)
		ensureAirDCPPDefaultsXML(req.ConfigDir, req.DownloadDir)
		// Asegurar propiedad del usuario sin privilegios airdcpp (descargas con grupo users para conservar compatibilidad Samba)
		_, _ = run("chown", "-Rh", "airdcpp:airdcpp", req.ConfigDir)
		_, _ = run("chown", "-Rh", "airdcpp:users", req.DownloadDir)

		usersFile := filepath.Join(req.ConfigDir, "web-users.json")
		_, usersErr := os.Stat(usersFile)
		userExists := airDCPPUserExists(req.ConfigDir, req.User)
		if usersErr != nil || passChanged || !userExists {
			if rawPass == "" {
				return bad("debes introducir una contraseña (mín. 8 caracteres) para crear/configurar el usuario '%s' en AirDC++", req.User)
			}
			// Ejecutar --add-user como usuario sin privilegios airdcpp (sin shell, sin riesgo symlink->root)
			var stdin string
			if userExists {
				stdin = fmt.Sprintf("%s\ny\n%s\n%s\n", req.User, rawPass, rawPass)
			} else {
				stdin = fmt.Sprintf("%s\n%s\n%s\n", req.User, rawPass, rawPass)
			}
			if _, err := runInAsAirDCPP(stdin, binPath, "-c="+req.ConfigDir, "--add-user"); err != nil {
				return fmt.Errorf("configurando usuario AirDC++: %w", err)
			}
		}
		// Escribir web-server.json DESPUÉS de --add-user para garantizar los puertos configurados
		if err := writeAirDCPPWebServerJSON(req.ConfigDir, req.Port, req.TLSPort); err != nil {
			return err
		}
		_, _ = run("chown", "-Rh", "airdcpp:airdcpp", req.ConfigDir)
		_, _ = run("systemctl", "daemon-reload")
		_, _ = run("systemctl", "enable", "airdcppd")
		if _, err := run("systemctl", "restart", "airdcppd"); err != nil {
			return err
		}
	} else {
		_, _ = run("systemctl", "daemon-reload")
		_, _ = run("systemctl", "disable", "--now", "airdcppd")
	}
	return nil
}

func postAirDCPP(r *http.Request) (any, error) {
	defer invalidateHomeCache()
	airMu.Lock()
	defer airMu.Unlock()

	var req AirDCPPConfig
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	cur := loadAirDCPPConfig()
	rawPass := req.Password
	passChanged := rawPass != ""
	if req.Port == 0 {
		req.Port = 5600
	}
	if req.Port < 1024 || req.Port > 65535 {
		return nil, bad("puerto HTTP de AirDC++ fuera de rango (1024-65535)")
	}
	if req.TLSPort != 0 && (req.TLSPort < 1024 || req.TLSPort > 65535 || req.TLSPort == req.Port) {
		return nil, bad("puerto HTTPS de AirDC++ inválido (0 = desactivado, o 1024-65535 distinto del HTTP)")
	}
	if req.MemMaxMB == 0 {
		req.MemMaxMB = 280
	}
	maxMemMB := 384
	if totalMB := int(memInfo()["MemTotal"] >> 20); totalMB > 1024 {
		maxMemMB = totalMB * 3 / 4
		if maxMemMB > 4096 {
			maxMemMB = 4096
		}
	}
	if req.MemMaxMB < 128 || req.MemMaxMB > maxMemMB {
		return nil, bad("límite de RAM fuera de rango (128-%d MB)", maxMemMB)
	}
	cfgDir, err := validDataDirPath(req.ConfigDir, req.Enabled)
	if err != nil {
		return nil, err
	}
	dlDir, err := validDataDirPath(req.DownloadDir, req.Enabled)
	if err != nil {
		return nil, err
	}
	req.ConfigDir = cfgDir
	req.DownloadDir = dlDir
	req.User = strings.TrimSpace(req.User)
	if !reAirUser.MatchString(req.User) {
		return nil, bad("usuario AirDC++ inválido (2-32 caracteres alfanuméricos)")
	}
	if passChanged && (len(rawPass) < 8 || len(rawPass) > 128 || strings.ContainsAny(rawPass, "\r\n\x00")) {
		return nil, bad("la contraseña de AirDC++ debe tener entre 8 y 128 caracteres sin saltos de línea")
	}

	// Nunca almacenar la contraseña de AirDC++ en claro dentro de airdcpp.json
	req.Password = ""
	req.HasPassword = cur.HasPassword || passChanged
	if err := applyAirDCPP(req, rawPass, passChanged); err != nil {
		return nil, err
	}
	if err := saveJSON("airdcpp.json", req); err != nil {
		return nil, err
	}
	return H{"ok": true, "hasPassword": req.HasPassword, "status": readAirDCPPStatus()}, nil
}

func postAirDCPPAction(r *http.Request) (any, error) {
	defer invalidateHomeCache()
	airMu.Lock()
	defer airMu.Unlock()

	var req struct {
		Action string `json:"action"` // start | stop | restart
	}
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	if req.Action != "start" && req.Action != "stop" && req.Action != "restart" {
		return nil, bad("acción AirDC++ inválida")
	}
	c := loadAirDCPPConfig()
	if req.Action == "start" || req.Action == "restart" {
		c.Enabled = true
		var err error
		if c.ConfigDir, err = validDataDirPath(c.ConfigDir, true); err != nil {
			return nil, err
		}
		if c.DownloadDir, err = validDataDirPath(c.DownloadDir, true); err != nil {
			return nil, err
		}
		if err := applyAirDCPP(c, "", false); err != nil {
			return nil, err
		}
		_ = saveJSON("airdcpp.json", c)
	} else {
		c.Enabled = false
		if err := applyAirDCPP(c, "", false); err != nil {
			return nil, err
		}
		_ = saveJSON("airdcpp.json", c)
	}
	return H{"ok": true, "status": readAirDCPPStatus()}, nil
}
