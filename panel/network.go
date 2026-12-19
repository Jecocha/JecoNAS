package main

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"sync"
)

type NetIface struct {
	Name    string   `json:"name"`
	MAC     string   `json:"mac"`
	MTU     int      `json:"mtu"`
	State   string   `json:"state"`
	Carrier bool     `json:"carrier"`
	Speed   int      `json:"speed"`
	Duplex  string   `json:"duplex"`
	Addrs   []string `json:"addrs"`
	RxBytes uint64   `json:"rx"`
	TxBytes    uint64   `json:"tx"`
	Config     NetConf  `json:"config"`
	IPv6Rescue bool     `json:"ipv6Rescue,omitempty"`
}

type NetConf struct {
	Mode       string   `json:"mode"` // dhcp | static
	Address    string   `json:"address"`
	Netmask    string   `json:"netmask"`
	Gateway    string   `json:"gateway"`
	DNS        []string `json:"dns"`
	MTU        int      `json:"mtu"`
	IPv6       *bool    `json:"ipv6,omitempty"`
	FallbackIP string   `json:"fallbackIP,omitempty"`
}

type BondConf struct {
	Enabled bool   `json:"enabled"`
	Mode    string `json:"mode"` // 802.3ad | active-backup | balance-rr | balance-alb
	Address string `json:"address"`
	Netmask string `json:"netmask"`
	Gateway string `json:"gateway"`
	DHCP    bool   `json:"dhcp"`
	IPv6    *bool  `json:"ipv6,omitempty"`
}

func boolOrTrue(p *bool) bool  { return p == nil || *p }
func boolOrFalse(p *bool) bool { return p != nil && *p }

var (
	iperfMu  sync.Mutex
	iperfCmd *exec.Cmd
	iperfOn  bool
)

var reIface = regexp.MustCompile(`^(eth[0-9]+|en[a-zA-Z0-9_-]{1,15}|bond0|br0)$`)

func physEthIfaces() []string {
	if mock {
		return []string{"eth0", "eth1"}
	}
	entries, err := os.ReadDir("/sys/class/net")
	if err != nil {
		return []string{"eth0", "eth1"}
	}
	var out []string
	for _, e := range entries {
		name := e.Name()
		if !reIface.MatchString(name) || strings.HasPrefix(name, "bond") || strings.HasPrefix(name, "br") {
			continue
		}
		if _, err := os.Stat(filepath.Join("/sys/class/net", name, "device")); err == nil {
			out = append(out, name)
		}
	}
	if len(out) == 0 {
		return []string{"eth0", "eth1"}
	}
	sort.Strings(out)
	return out
}

func isPhysEthIface(name string) bool {
	for _, p := range physEthIfaces() {
		if p == name {
			return true
		}
	}
	return false
}

func networkFile(iface string) string { return "/etc/systemd/network/10-" + iface + ".network" }

func parseNetworkFile(iface string) NetConf {
	ipv6 := false
	c := NetConf{Mode: "dhcp", IPv6: &ipv6}
	txt := readSys(networkFile(iface))
	for _, l := range strings.Split(txt, "\n") {
		p := strings.SplitN(strings.TrimSpace(l), "=", 2)
		if len(p) != 2 {
			continue
		}
		k, v := strings.TrimSpace(p[0]), strings.TrimSpace(p[1])
		switch k {
		case "DHCP":
			if v == "no" {
				c.Mode = "static"
			}
		case "IPv6AcceptRA":
			if v == "yes" {
				ipv6 = true
			} else if v == "no" {
				ipv6 = false
			}
		case "LinkLocalAddressing":
			if v == "ipv6" || v == "yes" {
				ipv6 = true
			} else if v == "ipv4" || v == "no" {
				ipv6 = false
			}
		case "Address":
			c.Mode = "static"
			if ip, n, err := net.ParseCIDR(v); err == nil {
				c.Address = ip.String()
				c.Netmask = net.IP(n.Mask).String()
			}
		case "Gateway":
			c.Gateway = v
		case "DNS":
			c.DNS = append(c.DNS, strings.Fields(v)...)
		case "MTUBytes":
			c.MTU, _ = strconv.Atoi(v)
		}
	}
	c.FallbackIP = getFallbackIP(iface)
	return c
}

func loadBondConf() BondConf {
	var b BondConf
	if err := loadJSON("bond.json", &b); err != nil {
		f := false
		b = BondConf{Enabled: false, Mode: "802.3ad", DHCP: true, IPv6: &f}
	} else if b.IPv6 == nil {
		f := false
		b.IPv6 = &f
	}
	return b
}

func sysNet(iface, attr string) string {
	if mock {
		return mockSysNet(iface, attr)
	}
	return readFileTrim("/sys/class/net/" + iface + "/" + attr)
}

type DNSConf struct {
	Servers  []string `json:"servers"`
	Fallback []string `json:"fallback"`
}

type StaticRoute struct {
	ID      string `json:"id"`
	Dst     string `json:"dst"`     // CIDR ej: 10.20.0.0/24 o default
	Gateway string `json:"gateway"` // IP gateway
	Iface   string `json:"iface"`   // eth0 / eth1 / bond0 / wg0
	Metric  int    `json:"metric"`
}

func loadDNSConf() DNSConf {
	var c DNSConf
	if err := loadJSON("dns.json", &c); err != nil {
		c = DNSConf{Servers: []string{"1.1.1.1", "8.8.8.8"}, Fallback: []string{"9.9.9.9"}}
	}
	return c
}

func loadStaticRoutes() []StaticRoute {
	var rs []StaticRoute
	_ = loadJSON("routes.json", &rs)
	return rs
}

func getNetwork(r *http.Request) (any, error) {
	out, _ := run("ip", "-j", "addr", "show")
	var ipa []struct {
		Ifname    string `json:"ifname"`
		Address   string `json:"address"`
		Mtu       int    `json:"mtu"`
		Operstate string `json:"operstate"`
		Linkinfo  any    `json:"linkinfo"`
		AddrInfo  []struct {
			Family    string `json:"family"`
			Local     string `json:"local"`
			Prefixlen int    `json:"prefixlen"`
		} `json:"addr_info"`
	}
	json.Unmarshal([]byte(out), &ipa)
	var ifs []NetIface
	for _, i := range ipa {
		if !reIface.MatchString(i.Ifname) {
			continue
		}
		n := NetIface{Name: i.Ifname, MAC: i.Address, MTU: i.Mtu, State: i.Operstate}
		n.Carrier = sysNet(i.Ifname, "carrier") == "1"
		n.Speed, _ = strconv.Atoi(sysNet(i.Ifname, "speed"))
		n.Duplex = sysNet(i.Ifname, "duplex")
		n.RxBytes, _ = strconv.ParseUint(sysNet(i.Ifname, "statistics/rx_bytes"), 10, 64)
		n.TxBytes, _ = strconv.ParseUint(sysNet(i.Ifname, "statistics/tx_bytes"), 10, 64)
		for _, a := range i.AddrInfo {
			n.Addrs = append(n.Addrs, fmt.Sprintf("%s/%d", a.Local, a.Prefixlen))
		}
		n.Config = parseNetworkFile(i.Ifname)
		n.IPv6Rescue = isIPv6RescueActive(i.Ifname)
		ifs = append(ifs, n)
	}
	rout, _ := run("ip", "-j", "route", "show", "default")
	var routes []map[string]any
	json.Unmarshal([]byte(rout), &routes)
	dnsCfg := loadDNSConf()
	dns := dnsCfg.Servers
	if len(dns) == 0 {
		resolv := readSys("/run/systemd/resolve/resolv.conf")
		if resolv == "" {
			resolv = readSys("/etc/resolv.conf")
		}
		for _, l := range strings.Split(resolv, "\n") {
			f := strings.Fields(l)
			if len(f) >= 2 && f[0] == "nameserver" {
				dns = append(dns, f[1])
			}
		}
	}
	host := getHostname()
	iperfMu.Lock()
	ipf := iperfOn
	iperfMu.Unlock()
	return H{
		"ifaces":       ifs,
		"physIfaces":   physEthIfaces(),
		"routes":       routes,
		"staticRoutes": loadStaticRoutes(),
		"dns":          dns,
		"dnsConfig":    dnsCfg,
		"hostname":     host,
		"bond":          loadBondConf(),
		"bridge":        loadBridgeConf(),
		"router":        loadRouterConf(),
		"routerClients": readRouterClients(loadRouterConf()),
		"iperf":            H{"running": ipf, "port": 5201},
		"pppoe":            pppoePublicView(),
		"ipv6RescueActive": anyIPv6RescueActive(),
	}, nil
}

func maskToPrefix(m string) (int, error) {
	if n, err := strconv.Atoi(m); err == nil && n >= 0 && n <= 32 {
		return n, nil
	}
	ip := net.ParseIP(m).To4()
	if ip == nil {
		return 0, bad("máscara inválida: %s", m)
	}
	ones, bits := net.IPMask(ip).Size()
	if bits == 0 {
		return 0, bad("máscara no contigua: %s", m)
	}
	return ones, nil
}

func validateIfaceConfig(iface string, conf NetConf) (string, error) {
	if !reIface.MatchString(iface) || iface == "br0" || iface == "bond0" {
		return "", bad("interfaz inválida (configura br0/bond0 desde su tarjeta específica)")
	}
	if loadBondConf().Enabled && isPhysEthIface(iface) {
		return "", bad("desactiva Bonding (bond0) antes de configurar %s por separado", iface)
	}
	if loadBridgeConf().Enabled && isPhysEthIface(iface) {
		return "", bad("desactiva el Modo Bridge (br0) antes de configurar %s por separado", iface)
	}
	if rc := loadRouterConf(); rc.Enabled && iface == rc.LanIface {
		return "", bad("%s es la interfaz LAN del Modo Router; edítala desde la tarjeta Modo Router", iface)
	}
	if conf.MTU != 0 && (conf.MTU < 576 || conf.MTU > 9000) {
		return "", bad("MTU fuera de rango (576-9000)")
	}
	targetIP := ""
	switch conf.Mode {
	case "dhcp":
		if _, err := normalizeFallbackCIDR(conf.FallbackIP); err != nil {
			return "", err
		}
	case "static":
		ip := net.ParseIP(strings.TrimSpace(conf.Address)).To4()
		if !isValidUnicastHostIPv4(ip) {
			return "", bad("IP inválida")
		}
		if _, err := maskToPrefix(conf.Netmask); err != nil {
			return "", err
		}
		if strings.TrimSpace(conf.Gateway) != "" {
			gw := net.ParseIP(strings.TrimSpace(conf.Gateway)).To4()
			if !isValidUnicastHostIPv4(gw) {
				return "", bad("gateway inválido")
			}
		}
		targetIP = ip.String()
	default:
		return "", bad("modo inválido")
	}
	for _, d := range conf.DNS {
		d = strings.TrimSpace(d)
		if d != "" && net.ParseIP(d) == nil {
			return "", bad("DNS inválido: %s", d)
		}
	}
	return targetIP, nil
}

func applyIfaceInternal(iface string, conf NetConf, deferReload bool) error {
	netMu.Lock()
	defer netMu.Unlock()
	if _, err := validateIfaceConfig(iface, conf); err != nil {
		return err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# Generado por JecoNAS panel\n[Match]\nName=%s\n\n[Link]\nRequiredForOnline=no\n", iface)
	if conf.MTU != 0 {
		fmt.Fprintf(&b, "MTUBytes=%d\n", conf.MTU)
	}
	b.WriteString("\n[Network]\n")
	ipv6On := boolOrFalse(conf.IPv6)
	switch conf.Mode {
	case "dhcp":
		if ipv6On {
			b.WriteString("DHCP=yes\n")
		} else {
			b.WriteString("DHCP=ipv4\n")
		}
		fbNorm, err := normalizeFallbackCIDR(conf.FallbackIP)
		if err != nil {
			return err
		}
		if err := setFallbackIP(iface, fbNorm); err != nil {
			return err
		}
	case "static":
		ip := net.ParseIP(strings.TrimSpace(conf.Address)).To4()
		pfx, _ := maskToPrefix(conf.Netmask)
		fmt.Fprintf(&b, "DHCP=no\nAddress=%s/%d\n", ip, pfx)
		if strings.TrimSpace(conf.Gateway) != "" {
			gw := net.ParseIP(strings.TrimSpace(conf.Gateway)).To4()
			fmt.Fprintf(&b, "Gateway=%s\n", gw.String())
		}
	}
	if ipv6On {
		b.WriteString("IPv6AcceptRA=yes\nLinkLocalAddressing=ipv6\n")
	} else {
		b.WriteString("IPv6AcceptRA=no\nLinkLocalAddressing=no\n")
	}
	for _, d := range conf.DNS {
		d = strings.TrimSpace(d)
		if d != "" {
			fmt.Fprintf(&b, "DNS=%s\n", d)
		}
	}
	if err := writeSys(networkFile(iface), b.String(), 0o644); err != nil {
		return err
	}
	setIPv6RescueState(iface, false)
	_ = os.Remove(sysPath(ipv6RescueDropinPath(iface)))
	if !mock {
		dis := "0"
		if !ipv6On {
			dis = "1"
		}
		_, _ = run("sysctl", "-w", "net.ipv6.conf."+iface+".disable_ipv6="+dis)
	}
	doReload := func() error {
		if _, err := run("networkctl", "reload"); err != nil {
			return err
		}
		_, err := run("networkctl", "reconfigure", iface)
		if err == nil && !mock {
			clearActiveFallback(iface)
			notifyDiscoveryTopologyChanged()
			go func() { time.Sleep(2 * time.Second); sendWSDDHello() }()
		}
		return err
	}
	if deferReload && !mock {
		time.AfterFunc(1200*time.Millisecond, func() { _ = doReload() })
		return nil
	}
	return doReload()
}

func ifaceCurrentIPv4(iface string) string {
	if !mock {
		if ifc, err := net.InterfaceByName(iface); err == nil {
			if addrs, err := ifc.Addrs(); err == nil {
				for _, a := range addrs {
					if ipn, ok := a.(*net.IPNet); ok {
						if v4 := ipn.IP.To4(); v4 != nil && !v4.IsLinkLocalUnicast() {
							return v4.String()
						}
					}
				}
			}
		}
	}
	return parseNetworkFile(iface).Address
}

func postIface(r *http.Request) (any, error) {
	var req struct {
		Iface string `json:"iface"`
		NetConf
	}
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	prevIP := ifaceCurrentIPv4(req.Iface)
	newIP := strings.TrimSpace(req.Address)
	deferReload := !mock && req.Mode == "static" && newIP != "" && prevIP != "" && newIP != prevIP
	if err := applyIfaceInternal(req.Iface, req.NetConf, deferReload); err != nil {
		return nil, err
	}
	return H{
		"ok":     true,
		"iface":  req.Iface,
		"mode":   req.Mode,
		"prevIP": prevIP,
		"newIP":  newIP,
	}, nil
}

func postBond(r *http.Request) (any, error) {
	var req BondConf
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	validModes := map[string]bool{"802.3ad": true, "active-backup": true, "balance-rr": true, "balance-alb": true}
	if req.Enabled && !validModes[req.Mode] {
		return nil, bad("modo bonding inválido")
	}
	if req.Enabled && len(physEthIfaces()) < 2 {
		return nil, bad("Bonding requiere al menos 2 interfaces Ethernet físicas")
	}
	if req.Enabled && !req.DHCP {
		ip := net.ParseIP(req.Address).To4()
		if !isValidUnicastHostIPv4(ip) {
			return nil, bad("IP de bond0 inválida")
		}
		req.Address = ip.String()
		if _, err := maskToPrefix(req.Netmask); err != nil {
			return nil, err
		}
		if req.Gateway != "" {
			gw := net.ParseIP(req.Gateway).To4()
			if !isValidUnicastHostIPv4(gw) {
				return nil, bad("gateway de bond0 inválido")
			}
			req.Gateway = gw.String()
		}
	}
	netMu.Lock()
	defer netMu.Unlock()
	if req.Enabled && loadPPPoEConfig().Enabled {
		return nil, bad("desactiva el Cliente PPPoE antes de habilitar Bonding (bond0)")
	}
	prevBond := loadBondConf()
	wasEnabled := prevBond.Enabled
	if req.Enabled {
		disableBridgeLocked()
		disableRouterLocked()
		for _, ifc := range physEthIfaces() {
			clearActiveFallback(ifc)
		}
		if err := saveJSON("bond.json", req); err != nil {
			return nil, err
		}
	} else {
		prevBond.Enabled = false
		if err := saveJSON("bond.json", prevBond); err != nil {
			return nil, err
		}
	}

	if req.Enabled {
		netdev := fmt.Sprintf("# JecoNAS Bonding\n[NetDev]\nName=bond0\nKind=bond\n\n[Bond]\nMode=%s\nMIIMonitorSec=100ms\n", req.Mode)
		if req.Mode == "802.3ad" {
			netdev += "LACPTransmitRate=fast\nTransmitHashPolicy=layer3+4\n"
		}
		if err := writeSys("/etc/systemd/network/05-bond0.netdev", netdev, 0o644); err != nil {
			return nil, err
		}

		var bn strings.Builder
		bn.WriteString("# JecoNAS bond0\n[Match]\nName=bond0\n\n[Network]\n")
		bondIPv6 := boolOrFalse(req.IPv6)
		if req.DHCP {
			if bondIPv6 {
				bn.WriteString("DHCP=yes\n")
			} else {
				bn.WriteString("DHCP=ipv4\n")
			}
		} else {
			pfx, _ := maskToPrefix(req.Netmask)
			fmt.Fprintf(&bn, "DHCP=no\nAddress=%s/%d\n", req.Address, pfx)
			if req.Gateway != "" {
				fmt.Fprintf(&bn, "Gateway=%s\n", req.Gateway)
			}
		}
		if bondIPv6 {
			bn.WriteString("IPv6AcceptRA=yes\nLinkLocalAddressing=ipv6\n")
		} else {
			bn.WriteString("IPv6AcceptRA=no\nLinkLocalAddressing=no\n")
		}
		if err := writeSys("/etc/systemd/network/06-bond0.network", bn.String(), 0o644); err != nil {
			return nil, err
		}
		for _, slave := range physEthIfaces() {
			sl := fmt.Sprintf("# Esclavo bond0\n[Match]\nName=%s\n\n[Network]\nBond=bond0\n", slave)
			if err := writeSys(networkFile(slave), sl, 0o644); err != nil {
				return nil, err
			}
		}
	} else {
		_ = os.Remove(sysPath("/etc/systemd/network/05-bond0.netdev"))
		_ = os.Remove(sysPath("/etc/systemd/network/06-bond0.network"))
		restoredSlave := false
		for _, slave := range physEthIfaces() {
			curTxt := readSys(networkFile(slave))
			if strings.Contains(curTxt, "Bond=bond0") {
				def := fmt.Sprintf("# JecoNAS %s\n[Match]\nName=%s\n\n[Link]\nRequiredForOnline=no\n\n[Network]\nDHCP=ipv4\nIPv6AcceptRA=no\nLinkLocalAddressing=no\n", slave, slave)
				if err := writeSys(networkFile(slave), def, 0o644); err != nil {
					return nil, err
				}
				restoredSlave = true
			}
		}
		phys := physEthIfaces()
		allBond := append([]string{"bond0"}, phys...)
		for _, ifc := range allBond {
			setIPv6RescueState(ifc, false)
			_ = os.Remove(sysPath(ipv6RescueDropinPath(ifc)))
		}
		if !mock && (wasEnabled || restoredSlave) {
			_, _ = run("ip", "link", "del", "bond0")
			for _, slave := range phys {
				if !ifaceIPv6SavedEnabled(slave) {
					_, _ = run("sysctl", "-w", "net.ipv6.conf."+slave+".disable_ipv6=1")
				}
			}
			_, _ = run("networkctl", "reload")
			_, _ = run("networkctl", append([]string{"reconfigure"}, phys...)...)
			notifyDiscoveryTopologyChanged()
			go sendWSDDHello()
		}
		return H{"ok": true, "bond": req}, nil
	}
	phys := physEthIfaces()
	allBond := append([]string{"bond0"}, phys...)
	for _, ifc := range allBond {
		setIPv6RescueState(ifc, false)
		_ = os.Remove(sysPath(ipv6RescueDropinPath(ifc)))
	}
	if !mock {
		_, _ = run("networkctl", "reload")
		_, _ = run("networkctl", append([]string{"reconfigure"}, allBond...)...)
		dis := "0"
		if !boolOrFalse(req.IPv6) {
			dis = "1"
		}
		_, _ = run("sysctl", "-w", "net.ipv6.conf.bond0.disable_ipv6="+dis)
		for _, slave := range phys {
			_, _ = run("sysctl", "-w", "net.ipv6.conf."+slave+".disable_ipv6="+dis)
		}
		notifyDiscoveryTopologyChanged()
		go sendWSDDHello()
	}
	return H{"ok": true, "bond": req}, nil
}

var rePingTarget = regexp.MustCompile(`^[a-zA-Z0-9:][a-zA-Z0-9._:-]{0,127}$`)

func postNetPing(r *http.Request) (any, error) {
	var req struct{ Target string `json:"target"` }
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	if !rePingTarget.MatchString(req.Target) {
		return nil, bad("destino de ping inválido")
	}
	if mock {
		out := fmt.Sprintf("PING %s (%s) 56(84) bytes of data.\n64 bytes from %s: icmp_seq=1 ttl=64 time=0.42 ms\n64 bytes from %s: icmp_seq=2 ttl=64 time=0.39 ms\n64 bytes from %s: icmp_seq=3 ttl=64 time=0.41 ms\n64 bytes from %s: icmp_seq=4 ttl=64 time=0.38 ms\n--- %s ping statistics ---\n4 packets transmitted, 4 received, 0%% packet loss\nrtt min/avg/max = 0.380/0.400/0.420 ms", req.Target, req.Target, req.Target, req.Target, req.Target, req.Target, req.Target)
		return H{"output": out}, nil
	}
	out, err := run("ping", "-c", "4", "-W", "2", "--", req.Target)
	return H{"output": out, "error": err != nil}, nil
}

func postIperf(r *http.Request) (any, error) {
	var req struct{ Enable bool `json:"enable"` }
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	iperfMu.Lock()
	defer iperfMu.Unlock()
	if req.Enable {
		if !iperfOn {
			if !mock {
				cmd := exec.Command("iperf3", "-s", "-p", "5201")
				if err := cmd.Start(); err != nil {
					return nil, fmt.Errorf("no se pudo iniciar iperf3: %w", err)
				}
				iperfCmd = cmd
				go func(c *exec.Cmd) {
					_ = c.Wait()
					iperfMu.Lock()
					if iperfCmd == c {
						iperfOn = false
						iperfCmd = nil
					}
					iperfMu.Unlock()
				}(cmd)
			}
			iperfOn = true
		}
	} else {
		if iperfCmd != nil && iperfCmd.Process != nil {
			_ = iperfCmd.Process.Kill()
			iperfCmd = nil
		}
		iperfOn = false
	}
	return H{"ok": true, "running": iperfOn, "port": 5201}, nil
}

var reHost = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?$`)

func validateDNS(servers, fallback []string) ([]string, []string, error) {
	var cleanS, cleanF []string
	for _, d := range servers {
		d = strings.TrimSpace(d)
		if d == "" {
			continue
		}
		if net.ParseIP(d) == nil {
			return nil, nil, bad("DNS inválido: %s", d)
		}
		cleanS = append(cleanS, d)
	}
	for _, d := range fallback {
		d = strings.TrimSpace(d)
		if d == "" {
			continue
		}
		if net.ParseIP(d) == nil {
			return nil, nil, bad("DNS secundario inválido: %s", d)
		}
		cleanF = append(cleanF, d)
	}
	return cleanS, cleanF, nil
}

func applyDNSInternal(cleanS, cleanF []string) (DNSConf, error) {
	netMu.Lock()
	defer netMu.Unlock()
	cfg := DNSConf{Servers: cleanS, Fallback: cleanF}
	if err := saveJSON("dns.json", cfg); err != nil {
		return cfg, err
	}
	txt := fmt.Sprintf("# Generado por JecoNAS\n[Resolve]\nDNS=%s\nFallbackDNS=%s\n",
		strings.Join(cleanS, " "), strings.Join(cleanF, " "))
	if err := writeSys("/etc/systemd/resolved.conf.d/jeconas.conf", txt, 0o644); err != nil {
		return cfg, err
	}
	if !mock {
		_, _ = run("systemctl", "restart", "systemd-resolved")
	}
	return cfg, nil
}

func postDNS(r *http.Request) (any, error) {
	var req DNSConf
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	cleanS, cleanF, err := validateDNS(req.Servers, req.Fallback)
	if err != nil {
		return nil, err
	}
	cfg, err := applyDNSInternal(cleanS, cleanF)
	if err != nil {
		return nil, err
	}
	return H{"ok": true, "dnsConfig": cfg}, nil
}

func syncStaticRoutesFile(rs []StaticRoute) {
	// systemd-networkd solo aplica el primer .network que coincide, pero SI combina
	// drop-ins 10-<iface>.network.d/*.conf. Agrupamos rutas por interfaz.
	byIf := map[string][]StaticRoute{}
	for _, rt := range rs {
		ifc := rt.Iface
		if ifc == "" {
			if phys := physEthIfaces(); len(phys) > 0 {
				ifc = phys[0]
			} else {
				ifc = "eth0"
			}
		}
		byIf[ifc] = append(byIf[ifc], rt)
	}
	rtCfg := loadRouterConf()
	seenIf := map[string]bool{"bond0": true, "br0": true}
	var ifaces []string
	for _, ifc := range physEthIfaces() {
		seenIf[ifc] = true
		ifaces = append(ifaces, ifc)
	}
	ifaces = append(ifaces, "bond0", "br0")
	for ifc := range byIf {
		if !seenIf[ifc] {
			seenIf[ifc] = true
			ifaces = append(ifaces, ifc)
		}
	}
	for _, ifc := range ifaces {
		drop := fmt.Sprintf("/etc/systemd/network/10-%s.network.d/routes.conf", ifc)
		switch {
		case ifc == "bond0":
			drop = "/etc/systemd/network/06-bond0.network.d/routes.conf"
		case ifc == "br0":
			drop = "/etc/systemd/network/06-br0.network.d/routes.conf"
		case rtCfg.Enabled && ifc == rtCfg.LanIface:
			_ = os.Remove(sysPath(drop))
			drop = "/etc/systemd/network/07-router-lan.network.d/routes.conf"
		}
		list := byIf[ifc]
		if len(list) == 0 {
			_ = os.Remove(sysPath(drop))
			continue
		}
		var b strings.Builder
		b.WriteString("# Rutas estaticas generadas por JecoNAS\n")
		for _, rt := range list {
			b.WriteString("[Route]\n")
			fmt.Fprintf(&b, "Destination=%s\n", rt.Dst)
			if rt.Gateway != "" {
				fmt.Fprintf(&b, "Gateway=%s\n", rt.Gateway)
			}
			if rt.Metric > 0 {
				fmt.Fprintf(&b, "Metric=%d\n", rt.Metric)
			}
			b.WriteString("\n")
		}
		_ = writeSys(drop, b.String(), 0o644)
	}
}

var (
	netMu        sync.Mutex
	reRouteIface = regexp.MustCompile(`^(eth[0-9]+|en[a-zA-Z0-9_-]{1,15}|bond[0-9]+|br[0-9]|wg[0-9]{1,2}|ppp[0-9]+)$`)
)

func routeIsIPv6(dst, gw string) bool {
	return strings.Contains(dst, ":") || strings.Contains(gw, ":")
}

func postRoute(r *http.Request) (any, error) {
	netMu.Lock()
	defer netMu.Unlock()

	var req struct {
		Action  string `json:"action"` // add | delete
		ID      string `json:"id"`
		Dst     string `json:"dst"`
		Gateway string `json:"gateway"`
		Iface   string `json:"iface"`
		Metric  int    `json:"metric"`
	}
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	rs := loadStaticRoutes()
	switch req.Action {
	case "add":
		if len(rs) >= 64 {
			return nil, bad("límite máximo de rutas estáticas alcanzado (64)")
		}
		if req.Dst != "default" {
			if _, _, err := net.ParseCIDR(req.Dst); err != nil {
				return nil, bad("destino inválido (usa CIDR, ej: 10.20.0.0/24 o 'default')")
			}
		}
		if req.Gateway == "" && req.Iface == "" {
			return nil, bad("indica al menos un Gateway o una Interfaz")
		}
		if req.Gateway != "" {
			gw := net.ParseIP(req.Gateway)
			if gw == nil {
				return nil, bad("gateway inválido: %s", req.Gateway)
			}
			req.Gateway = gw.String()
		}
		if req.Iface != "" && !reRouteIface.MatchString(req.Iface) {
			return nil, bad("interfaz de ruta inválida: %s", req.Iface)
		}
		if req.Metric < 0 || req.Metric > 65535 {
			return nil, bad("métrica inválida (0-65535)")
		}
		rt := StaticRoute{ID: newID(), Dst: req.Dst, Gateway: req.Gateway, Iface: req.Iface, Metric: req.Metric}
		if !mock {
			var args []string
			if routeIsIPv6(rt.Dst, rt.Gateway) {
				args = append(args, "-6")
			}
			args = append(args, "route", "replace", rt.Dst)
			if rt.Gateway != "" {
				args = append(args, "via", rt.Gateway)
			}
			if rt.Iface != "" {
				args = append(args, "dev", rt.Iface)
			}
			if rt.Metric > 0 {
				args = append(args, "metric", strconv.Itoa(rt.Metric))
			}
			if _, err := run("ip", args...); err != nil {
				return nil, err
			}
		}
		rs = append(rs, rt)
		if err := saveJSON("routes.json", rs); err != nil {
			return nil, err
		}
		syncStaticRoutesFile(rs)
		if !mock {
			_, _ = run("networkctl", "reload")
		}
		return H{"ok": true, "route": rt}, nil
	case "delete":
		var keep []StaticRoute
		var removed *StaticRoute
		for _, rt := range rs {
			if rt.ID == req.ID {
				c := rt
				removed = &c
			} else {
				keep = append(keep, rt)
			}
		}
		if removed == nil {
			return nil, bad("ruta no encontrada")
		}
		if err := saveJSON("routes.json", keep); err != nil {
			return nil, err
		}
		syncStaticRoutesFile(keep)
		if !mock {
			_, _ = run("networkctl", "reload")
			var args []string
			if routeIsIPv6(removed.Dst, removed.Gateway) {
				args = append(args, "-6")
			}
			args = append(args, "route", "del", removed.Dst)
			if removed.Gateway != "" && net.ParseIP(removed.Gateway) != nil {
				args = append(args, "via", removed.Gateway)
			}
			if removed.Iface != "" && reRouteIface.MatchString(removed.Iface) {
				args = append(args, "dev", removed.Iface)
			}
			if removed.Metric > 0 && removed.Metric <= 65535 {
				args = append(args, "metric", strconv.Itoa(removed.Metric))
			}
			_, _ = run("ip", args...)
		}
		return H{"ok": true}, nil
	default:
		return nil, bad("acción inválida (add o delete)")
	}
}

func validateHostname(raw string) (string, error) {
	h := strings.TrimSpace(raw)
	if !reHost.MatchString(h) {
		return "", bad("hostname inválido")
	}
	return h, nil
}

func applyHostnameInternal(hname string) (string, error) {
	hname, err := validateHostname(hname)
	if err != nil {
		return "", err
	}
	if mock {
		mockMu.Lock()
		mockHostname = hname
		h := mockHostname
		mockMu.Unlock()
		return h, nil
	}
	if _, err := run("hostnamectl", "set-hostname", hname); err != nil {
		if werr := writeSys("/etc/hostname", hname+"\n", 0o644); werr != nil {
			return "", err
		}
		_, _ = run("hostname", hname)
	}
	hosts := readSys("/etc/hosts")
	var out []string
	for _, l := range strings.Split(hosts, "\n") {
		if strings.HasPrefix(l, "127.0.1.1") {
			continue
		}
		out = append(out, l)
	}
	txt := strings.TrimRight(strings.Join(out, "\n"), "\n") + "\n127.0.1.1\t" + hname + "\n"
	if err := writeSys("/etc/hosts", txt, 0o644); err != nil {
		return "", err
	}
	sharesMu.Lock()
	loadShares()
	_ = syncShareConfigs()
	sharesMu.Unlock()
	go sendWSDDHello()
	return hname, nil
}

func postHostname(r *http.Request) (any, error) {
	var req struct{ Hostname string }
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	h, err := applyHostnameInternal(req.Hostname)
	if err != nil {
		return nil, err
	}
	return H{"ok": true, "hostname": h}, nil
}


// ---------------------------------------------------------------- DHCP FALLBACK IP

var (
	fbMu     sync.Mutex
	fbActive = map[string]string{} // iface -> assigned CIDR
)

func defaultFallbackIP(iface string) string {
	phys := physEthIfaces()
	if len(phys) >= 1 && iface == phys[0] {
		return "192.168.168.168/24"
	}
	if len(phys) >= 2 && iface == phys[1] {
		return "192.168.168.169/24"
	}
	switch iface {
	case "eth0":
		return "192.168.168.168/24"
	case "eth1":
		return "192.168.168.169/24"
	default:
		return ""
	}
}

func loadFallbackMapLocked() map[string]string {
	m := map[string]string{}
	_ = loadJSON("net-fallback.json", &m)
	return m
}

func getFallbackIP(iface string) string {
	fbMu.Lock()
	defer fbMu.Unlock()
	m := loadFallbackMapLocked()
	if v, ok := m[iface]; ok {
		return v
	}
	return defaultFallbackIP(iface)
}

func normalizeFallbackCIDR(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" || strings.EqualFold(s, "none") || strings.EqualFold(s, "off") {
		return "", nil
	}
	if !strings.Contains(s, "/") {
		s += "/24"
	}
	ip, ipNet, err := net.ParseCIDR(s)
	if err != nil {
		return "", bad("IP de fallback inválida (ej: 192.168.168.168/24)")
	}
	v4 := ip.To4()
	if v4 == nil {
		return "", bad("La IP de fallback debe ser IPv4")
	}
	ones, bits := ipNet.Mask.Size()
	if bits != 32 || ones < 8 || ones > 30 {
		return "", bad("Máscara de fallback fuera de rango (/8 a /30)")
	}
	if v4.IsLoopback() || v4.IsLinkLocalUnicast() || v4.IsMulticast() || v4.IsUnspecified() {
		return "", bad("La IP de fallback no puede ser loopback, 169.254.x.x ni multicast")
	}
	return fmt.Sprintf("%s/%d", v4.String(), ones), nil
}

func setFallbackIP(iface, cidr string) error {
	fbMu.Lock()
	defer fbMu.Unlock()
	m := loadFallbackMapLocked()
	m[iface] = cidr
	return saveJSON("net-fallback.json", m)
}

func clearActiveFallback(iface string) {
	fbMu.Lock()
	prev := fbActive[iface]
	delete(fbActive, iface)
	fbMu.Unlock()
	if prev != "" && !mock {
		_, _ = run("ip", "addr", "del", prev, "dev", iface)
	}
}

func dhcpFallbackLoop() {
	if mock {
		return
	}
	noDHCP := map[string]time.Time{}
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	for range t.C {
		phys := physEthIfaces()
		if loadBondConf().Enabled || loadBridgeConf().Enabled {
			for _, ifname := range phys {
				delete(noDHCP, ifname)
				clearActiveFallback(ifname)
			}
			continue
		}
		routerCfg := loadRouterConf()
		pppoeCfg := loadPPPoEConfig()
		for _, ifname := range phys {
			if (routerCfg.Enabled && (ifname == routerCfg.LanIface || ifname == routerCfg.WanIface)) ||
				(pppoeCfg.Enabled && ifname == pppoeCfg.Iface) {
				delete(noDHCP, ifname)
				clearActiveFallback(ifname)
				continue
			}
			cfg := parseNetworkFile(ifname)
			fbCIDR := cfg.FallbackIP
			carrier := sysNet(ifname, "carrier") == "1"
			if cfg.Mode != "dhcp" || !carrier || fbCIDR == "" {
				delete(noDHCP, ifname)
				clearActiveFallback(ifname)
				continue
			}
			fbIP, _, err := net.ParseCIDR(fbCIDR)
			if err != nil || fbIP.To4() == nil {
				continue
			}
			ifc, err := net.InterfaceByName(ifname)
			if err != nil {
				continue
			}
			addrs, _ := ifc.Addrs()
			hasRealIPv4 := false
			hasFbIP := false
			for _, a := range addrs {
				ipn, ok := a.(*net.IPNet)
				if !ok {
					continue
				}
				v4 := ipn.IP.To4()
				if v4 == nil || v4.IsLoopback() || v4.IsLinkLocalUnicast() {
					continue
				}
				if v4.Equal(fbIP.To4()) {
					hasFbIP = true
				} else {
					hasRealIPv4 = true
				}
			}
			if hasRealIPv4 {
				delete(noDHCP, ifname)
				fbMu.Lock()
				act := fbActive[ifname]
				if act != "" {
					delete(fbActive, ifname)
				}
				fbMu.Unlock()
				if act != "" {
					_, _ = run("ip", "addr", "del", act, "dev", ifname)
				} else if hasFbIP {
					_, _ = run("ip", "addr", "del", fbCIDR, "dev", ifname)
				}
				continue
			}
			first, ok := noDHCP[ifname]
			if !ok {
				noDHCP[ifname] = time.Now()
				continue
			}
			if time.Since(first) >= 20*time.Second && !hasFbIP {
				if netMu.TryLock() {
					rNow := loadRouterConf()
					pNow := loadPPPoEConfig()
					if !loadBondConf().Enabled && !loadBridgeConf().Enabled &&
						!(rNow.Enabled && (ifname == rNow.LanIface || ifname == rNow.WanIface)) &&
						!(pNow.Enabled && ifname == pNow.Iface) &&
						parseNetworkFile(ifname).Mode == "dhcp" {
						fbMu.Lock()
						prev := fbActive[ifname]
						if prev != "" && prev != fbCIDR {
							_, _ = run("ip", "addr", "del", prev, "dev", ifname)
						}
						if _, err := run("ip", "addr", "replace", fbCIDR, "dev", ifname); err == nil {
							fbActive[ifname] = fbCIDR
						}
						fbMu.Unlock()
					}
					netMu.Unlock()
				}
			}
		}
	}
}

var (
	ipv6RescueMu     sync.Mutex
	ipv6RescueActive = map[string]bool{}
)

func ipv6RescueDropinPath(iface string) string {
	switch iface {
	case "bond0":
		return "/run/systemd/network/06-bond0.network.d/99-ipv6-rescue.conf"
	case "br0":
		return "/run/systemd/network/06-br0.network.d/99-ipv6-rescue.conf"
	default:
		return "/run/systemd/network/10-" + iface + ".network.d/99-ipv6-rescue.conf"
	}
}

func setIPv6RescueState(iface string, active bool) {
	ipv6RescueMu.Lock()
	if active {
		ipv6RescueActive[iface] = true
	} else {
		delete(ipv6RescueActive, iface)
	}
	ipv6RescueMu.Unlock()
}

func isIPv6RescueActive(iface string) bool {
	ipv6RescueMu.Lock()
	defer ipv6RescueMu.Unlock()
	return ipv6RescueActive[iface]
}

func anyIPv6RescueActive() bool {
	ipv6RescueMu.Lock()
	defer ipv6RescueMu.Unlock()
	return len(ipv6RescueActive) > 0
}

func hasAnyRealIPv4() bool {
	fbMu.Lock()
	fbSnapshot := map[string]string{}
	for k, v := range fbActive {
		fbSnapshot[k] = v
	}
	fbMu.Unlock()

	for _, name := range append(physEthIfaces(), "bond0", "br0", "ppp0") {
		ifc, err := net.InterfaceByName(name)
		if err != nil {
			continue
		}
		var skipIPs []net.IP
		for _, cidr := range []string{fbSnapshot[name], getFallbackIP(name)} {
			if cidr == "" {
				continue
			}
			if ip, _, e := net.ParseCIDR(cidr); e == nil && ip.To4() != nil {
				skipIPs = append(skipIPs, ip.To4())
			}
		}
		addrs, _ := ifc.Addrs()
		for _, a := range addrs {
			ipn, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			v4 := ipn.IP.To4()
			if v4 == nil || v4.IsLoopback() || v4.IsLinkLocalUnicast() {
				continue
			}
			isFb := false
			for _, sk := range skipIPs {
				if v4.Equal(sk) {
					isFb = true
					break
				}
			}
			if !isFb {
				return true
			}
		}
	}
	return false
}

func ifaceIPv6SavedEnabled(iface string) bool {
	switch iface {
	case "bond0":
		return boolOrFalse(loadBondConf().IPv6)
	case "br0":
		return boolOrFalse(loadBridgeConf().IPv6)
	default:
		return boolOrFalse(parseNetworkFile(iface).IPv6)
	}
}

// clearIPv6Rescue elimina el rescate IPv6 temporal cuando ya hay IPv4 o cambia la configuracion.
func clearIPv6Rescue(iface string) {
	setIPv6RescueState(iface, false)
	drop := sysPath(ipv6RescueDropinPath(iface))
	_, statErr := os.Stat(drop)
	_ = os.Remove(drop)
	if mock || statErr != nil {
		return
	}
	if !ifaceIPv6SavedEnabled(iface) {
		_, _ = run("sysctl", "-w", "net.ipv6.conf."+iface+".disable_ipv6=1")
	}
	_, _ = run("networkctl", "reload")
	_, _ = run("networkctl", "reconfigure", iface)
}

func enforceDefaultIPv6OffOnBoot() {
	routerCfg := loadRouterConf()
	bondCfg := loadBondConf()
	brCfg := loadBridgeConf()
	check := func(ifc string, saved bool) {
		if !saved {
			_, _ = run("sysctl", "-w", "net.ipv6.conf."+ifc+".disable_ipv6=1")
		}
	}
	phys := physEthIfaces()
	if bondCfg.Enabled {
		bv := boolOrFalse(bondCfg.IPv6)
		check("bond0", bv)
		for _, ifc := range phys {
			check(ifc, bv)
		}
		return
	}
	if brCfg.Enabled {
		brv := boolOrFalse(brCfg.IPv6)
		check("br0", brv)
		for _, ifc := range phys {
			check(ifc, brv)
		}
		return
	}
	for _, ifc := range phys {
		if routerCfg.Enabled && ifc == routerCfg.LanIface {
			check(ifc, false)
			continue
		}
		check(ifc, boolOrFalse(parseNetworkFile(ifc).IPv6))
	}
}

func rescueCandidateIfaces() []string {
	bondCfg := loadBondConf()
	brCfg := loadBridgeConf()
	routerCfg := loadRouterConf()
	pppoeCfg := loadPPPoEConfig()
	if bondCfg.Enabled {
		if bondCfg.DHCP && sysNet("bond0", "carrier") == "1" {
			return []string{"bond0"}
		}
		return nil
	}
	if brCfg.Enabled {
		if brCfg.DHCP && sysNet("br0", "carrier") == "1" {
			return []string{"br0"}
		}
		return nil
	}
	var out []string
	for _, ifname := range physEthIfaces() {
		if routerCfg.Enabled && (ifname == routerCfg.LanIface || ifname == routerCfg.WanIface) {
			continue
		}
		if pppoeCfg.Enabled && ifname == pppoeCfg.Iface {
			continue
		}
		if sysNet(ifname, "carrier") != "1" {
			continue
		}
		if parseNetworkFile(ifname).Mode != "dhcp" {
			continue
		}
		out = append(out, ifname)
	}
	return out
}

// ipv6BootRescueLoop espera hasta 18 s por IPv4 en el arranque; si no llega IPv4 pero hay enlace,
// habilita IPv6 temporalmente por rescate y lo desactiva automaticamente en cuanto llegue IPv4.
func ipv6BootRescueLoop() {
	if mock {
		return
	}
	enforceDefaultIPv6OffOnBoot()
	bootStart := time.Now()
	const waitIPv4 = 18 * time.Second
	for {
		if hasAnyRealIPv4() {
			if anyIPv6RescueActive() {
				netMu.Lock()
				for _, ifc := range append(physEthIfaces(), "bond0", "br0") {
					if isIPv6RescueActive(ifc) {
						clearIPv6Rescue(ifc)
					}
				}
				netMu.Unlock()
			}
			return
		}
		if time.Since(bootStart) >= waitIPv4 && !anyIPv6RescueActive() {
			netMu.Lock()
			if !hasAnyRealIPv4() {
				cands := rescueCandidateIfaces()
				activated := []string{}
				for _, ifc := range cands {
					drop := sysPath(ipv6RescueDropinPath(ifc))
					_ = os.MkdirAll(filepath.Dir(drop), 0o755)
					content := "[Network]\nDHCP=yes\nIPv6AcceptRA=yes\nLinkLocalAddressing=ipv6\n"
					if os.WriteFile(drop, []byte(content), 0o644) == nil {
						_, _ = run("sysctl", "-w", "net.ipv6.conf."+ifc+".disable_ipv6=0")
						setIPv6RescueState(ifc, true)
						activated = append(activated, ifc)
					}
				}
				if len(activated) > 0 {
					_, _ = run("networkctl", "reload")
					for _, ifc := range activated {
						_, _ = run("networkctl", "reconfigure", ifc)
					}
				}
			}
			netMu.Unlock()
		}
		if anyIPv6RescueActive() {
			time.Sleep(8 * time.Second)
		} else {
			enforceDefaultIPv6OffOnBoot()
			time.Sleep(3 * time.Second)
		}
	}
}
