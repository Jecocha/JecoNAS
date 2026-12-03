package main

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"sort"
	"strings"
)

// ================================================================ MODO BRIDGE (br0) & MODO ROUTER (NAT + Firewall + DHCP Server)

type BridgeConf struct {
	Enabled bool     `json:"enabled"`
	STP     bool     `json:"stp"`
	DHCP    bool     `json:"dhcp"`
	Address string   `json:"address"`
	Netmask string   `json:"netmask"`
	Gateway string   `json:"gateway"`
	DNS     []string `json:"dns"`
	IPv6    *bool    `json:"ipv6,omitempty"`
}

type PortForward struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Proto   string `json:"proto"` // tcp | udp | both
	ExtPort int    `json:"extPort"`
	IntIP   string `json:"intIp"`
	IntPort int    `json:"intPort"`
}

type RouterConf struct {
	Enabled       bool          `json:"enabled"`
	WanIface      string        `json:"wanIface"` // ppp0 | eth0 | eth1
	LanIface      string        `json:"lanIface"` // eth1 | eth0
	LanIP         string        `json:"lanIp"`
	LanMask       string        `json:"lanMask"`
	DHCPEnabled   *bool         `json:"dhcpEnabled,omitempty"`
	DHCPStart     int           `json:"dhcpStart"`
	DHCPSize      int           `json:"dhcpSize"`
	DNS           []string      `json:"dns"`
	BlockWanInput *bool         `json:"blockWanInput,omitempty"`
	AllowWGWan    *bool         `json:"allowWgWan,omitempty"`
	PortForwards  []PortForward `json:"portForwards"`
}

type RouterClient struct {
	IP       string `json:"ip"`
	MAC      string `json:"mac"`
	Hostname string `json:"hostname"`
	State    string `json:"state"`
	Source   string `json:"source"`
}

func loadBridgeConf() BridgeConf {
	var b BridgeConf
	if err := loadJSON("bridge.json", &b); err != nil {
		f := false
		b = BridgeConf{Enabled: false, STP: false, DHCP: true, Netmask: "255.255.255.0", IPv6: &f}
	} else {
		if b.IPv6 == nil {
			f := false
			b.IPv6 = &f
		}
		if b.Netmask == "" {
			b.Netmask = "255.255.255.0"
		}
	}
	return b
}

func loadRouterConf() RouterConf {
	var c RouterConf
	if err := loadJSON("router.json", &c); err != nil {
		t1, t2, t3 := true, true, true
		c = RouterConf{
			Enabled:       false,
			WanIface:      "ppp0",
			LanIface:      "eth1",
			LanIP:         "192.168.50.1",
			LanMask:       "255.255.255.0",
			DHCPEnabled:   &t1,
			DHCPStart:     100,
			DHCPSize:      100,
			DNS:           []string{"1.1.1.1", "8.8.8.8"},
			BlockWanInput: &t2,
			AllowWGWan:    &t3,
		}
		return c
	}
	if c.WanIface == "" {
		c.WanIface = "ppp0"
	}
	if c.LanIface == "" {
		if c.WanIface == "eth1" {
			c.LanIface = "eth0"
		} else {
			c.LanIface = "eth1"
		}
	}
	if c.LanIP == "" {
		c.LanIP = "192.168.50.1"
	}
	if c.LanMask == "" {
		c.LanMask = "255.255.255.0"
	}
	if c.DHCPEnabled == nil {
		t := true
		c.DHCPEnabled = &t
	}
	if c.BlockWanInput == nil {
		t := true
		c.BlockWanInput = &t
	}
	if c.AllowWGWan == nil {
		t := true
		c.AllowWGWan = &t
	}
	if c.DHCPStart <= 0 {
		c.DHCPStart = 100
	}
	if c.DHCPSize <= 0 {
		c.DHCPSize = 100
	}
	if len(c.DNS) == 0 {
		c.DNS = []string{"1.1.1.1", "8.8.8.8"}
	}
	return c
}

func hasControlOrNewline(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] == 0x7f {
			return true
		}
	}
	return false
}

func isValidUnicastHostIPv4(ip net.IP) bool {
	v4 := ip.To4()
	if v4 == nil || v4[0] >= 240 {
		return false
	}
	return !v4.IsLoopback() && !v4.IsLinkLocalUnicast() && !v4.IsLinkLocalMulticast() && !v4.IsMulticast() && !v4.IsUnspecified()
}

func validateBridgeConf(req *BridgeConf) error {
	req.Address = strings.TrimSpace(req.Address)
	req.Netmask = strings.TrimSpace(req.Netmask)
	req.Gateway = strings.TrimSpace(req.Gateway)
	if req.Netmask == "" {
		req.Netmask = "255.255.255.0"
	}
	var cleanDNS []string
	for _, d := range req.DNS {
		d = strings.TrimSpace(d)
		if d == "" {
			continue
		}
		ip := net.ParseIP(d).To4()
		if !isValidUnicastHostIPv4(ip) {
			return bad("DNS de bridge inválido: %s", d)
		}
		cleanDNS = append(cleanDNS, ip.String())
		if len(cleanDNS) >= 4 {
			break
		}
	}
	req.DNS = cleanDNS
	if req.IPv6 == nil {
		f := false
		req.IPv6 = &f
	}
	if req.Enabled && !req.DHCP {
		ip := net.ParseIP(req.Address).To4()
		if !isValidUnicastHostIPv4(ip) {
			return bad("IP de br0 inválida")
		}
		req.Address = ip.String()
		pfx, err := maskToPrefix(req.Netmask)
		if err != nil || pfx < 8 || pfx > 30 {
			return bad("máscara de br0 inválida (usa /8 a /30)")
		}
		mask := net.CIDRMask(pfx, 32)
		netU := binary.BigEndian.Uint32(ip.Mask(mask))
		ipU := binary.BigEndian.Uint32(ip)
		bcastU := netU | ((uint32(1) << (32 - pfx)) - 1)
		if ipU == netU || ipU == bcastU {
			return bad("la IP de br0 no puede ser la dirección de red ni de broadcast")
		}
		if req.Gateway != "" {
			gw := net.ParseIP(req.Gateway).To4()
			if !isValidUnicastHostIPv4(gw) {
				return bad("gateway de br0 inválido")
			}
			req.Gateway = gw.String()
		}
	}
	return nil
}

func validatePortForward(pf *PortForward, lanIP net.IP, lanNet *net.IPNet) error {
	pf.Name = strings.TrimSpace(pf.Name)
	if hasControlOrNewline(pf.Name) {
		return bad("caracteres no permitidos en el nombre de la regla")
	}
	if rn := []rune(pf.Name); len(rn) > 40 {
		pf.Name = string(rn[:40])
	}
	if pf.Name == "" {
		pf.Name = "Regla"
	}
	pf.Proto = strings.ToLower(strings.TrimSpace(pf.Proto))
	if pf.Proto != "tcp" && pf.Proto != "udp" && pf.Proto != "both" {
		return bad("protocolo inválido (usa tcp, udp o both)")
	}
	if pf.ExtPort < 1 || pf.ExtPort > 65535 {
		return bad("puerto externo inválido (1-65535)")
	}
	if pf.IntPort == 0 {
		pf.IntPort = pf.ExtPort
	}
	if pf.IntPort < 1 || pf.IntPort > 65535 {
		return bad("puerto interno inválido (1-65535)")
	}
	ip := net.ParseIP(strings.TrimSpace(pf.IntIP)).To4()
	if !isValidUnicastHostIPv4(ip) {
		return bad("IP LAN destino inválida: %s", pf.IntIP)
	}
	if lanNet != nil {
		if !lanNet.Contains(ip) {
			return bad("la IP %s no pertenece a la subred LAN %s", ip.String(), lanNet.String())
		}
		if lanIP != nil && ip.Equal(lanIP.To4()) {
			return bad("la IP destino no puede ser la IP del propio router (%s)", lanIP.String())
		}
		ones, bits := lanNet.Mask.Size()
		if bits == 32 && ones < 31 {
			netU := binary.BigEndian.Uint32(lanNet.IP.To4())
			ipU := binary.BigEndian.Uint32(ip)
			bcastU := netU | ((uint32(1) << (32 - ones)) - 1)
			if ipU == netU || ipU == bcastU {
				return bad("la IP destino no puede ser dirección de red ni de broadcast")
			}
		}
	}
	pf.IntIP = ip.String()
	return nil
}

func checkDuplicateForwards(list []PortForward) error {
	used := map[string]bool{}
	for _, pf := range list {
		protos := []string{pf.Proto}
		if pf.Proto == "both" {
			protos = []string{"tcp", "udp"}
		}
		for _, pr := range protos {
			k := fmt.Sprintf("%s:%d", pr, pf.ExtPort)
			if used[k] {
				return bad("el puerto WAN %d (%s) ya está asignado en otra regla", pf.ExtPort, strings.ToUpper(pr))
			}
			used[k] = true
		}
	}
	return nil
}

func validateRouterConf(req *RouterConf, pppoe PPPoEConfig) (int, *net.IPNet, error) {
	req.WanIface = strings.TrimSpace(req.WanIface)
	req.LanIface = strings.TrimSpace(req.LanIface)
	req.LanIP = strings.TrimSpace(req.LanIP)
	req.LanMask = strings.TrimSpace(req.LanMask)
	isPhysEth := func(ifc string) bool {
		return reIface.MatchString(ifc) && !strings.HasPrefix(ifc, "bond") && !strings.HasPrefix(ifc, "br")
	}
	if req.WanIface != "ppp0" && !isPhysEth(req.WanIface) {
		return 0, nil, bad("interfaz WAN inválida (usa ppp0 o una interfaz Ethernet física)")
	}
	if !isPhysEth(req.LanIface) {
		return 0, nil, bad("interfaz LAN inválida (usa una interfaz Ethernet física)")
	}
	if req.WanIface == req.LanIface {
		return 0, nil, bad("WAN y LAN no pueden ser la misma interfaz")
	}
	if req.Enabled && pppoe.Enabled && (req.LanIface == pppoe.Iface || req.WanIface == pppoe.Iface) {
		return 0, nil, bad("la interfaz física %s está ocupada por el Cliente PPPoE; elige la otra boca Ethernet", pppoe.Iface)
	}
	if req.DHCPEnabled == nil {
		t := true
		req.DHCPEnabled = &t
	}
	if req.BlockWanInput == nil {
		t := true
		req.BlockWanInput = &t
	}
	if req.AllowWGWan == nil {
		t := true
		req.AllowWGWan = &t
	}

	ip := net.ParseIP(req.LanIP).To4()
	if !isValidUnicastHostIPv4(ip) {
		return 0, nil, bad("IP LAN del router inválida")
	}
	req.LanIP = ip.String()
	pfx, err := maskToPrefix(req.LanMask)
	if err != nil || pfx < 16 || pfx > 30 {
		return 0, nil, bad("máscara LAN inválida (usa /16 a /30, ej. 255.255.255.0)")
	}
	mask := net.CIDRMask(pfx, 32)
	lanNet := &net.IPNet{IP: ip.Mask(mask), Mask: mask}
	netU := binary.BigEndian.Uint32(lanNet.IP.To4())
	ipU := binary.BigEndian.Uint32(ip)
	bcastU := netU | ((uint32(1) << (32 - pfx)) - 1)
	if ipU == netU || ipU == bcastU {
		return 0, nil, bad("la IP del router no puede ser la dirección de red ni de broadcast")
	}
	maxHosts := int(bcastU - netU - 1)
	if boolOrTrue(req.DHCPEnabled) {
		if req.DHCPStart < 1 || req.DHCPSize < 1 || req.DHCPStart > maxHosts || req.DHCPSize > maxHosts || int64(req.DHCPStart)+int64(req.DHCPSize)-1 > int64(maxHosts) {
			return 0, nil, bad("rango DHCP fuera de la subred LAN (máximo %d hosts en /%d)", maxHosts, pfx)
		}
		routerOff := int(ipU - netU)
		if req.DHCPSize == 1 && req.DHCPStart == routerOff {
			return 0, nil, bad("el rango DHCP de 1 IP coincide exactamente con la IP del router (%s)", req.LanIP)
		}
	} else {
		if req.DHCPStart <= 0 {
			req.DHCPStart = 100
		}
		if req.DHCPSize <= 0 {
			req.DHCPSize = 100
		}
	}

	var cleanDNS []string
	for _, d := range req.DNS {
		d = strings.TrimSpace(d)
		if d == "" {
			continue
		}
		dip := net.ParseIP(d).To4()
		if !isValidUnicastHostIPv4(dip) {
			return 0, nil, bad("servidor DNS LAN inválido: %s", d)
		}
		cleanDNS = append(cleanDNS, dip.String())
		if len(cleanDNS) >= 4 {
			break
		}
	}
	if len(cleanDNS) == 0 {
		cleanDNS = []string{"1.1.1.1", "8.8.8.8"}
	}
	req.DNS = cleanDNS

	if len(req.PortForwards) > 64 {
		return 0, nil, bad("límite máximo de 64 reglas de reenvío de puertos")
	}
	for i := range req.PortForwards {
		if req.PortForwards[i].ID == "" {
			req.PortForwards[i].ID = newID()
		}
		if err := validatePortForward(&req.PortForwards[i], ip, lanNet); err != nil {
			return 0, nil, err
		}
	}
	if err := checkDuplicateForwards(req.PortForwards); err != nil {
		return 0, nil, err
	}
	return pfx, lanNet, nil
}

func activeWGListenPorts() []int {
	wgMu.Lock()
	defer wgMu.Unlock()
	wgLoad()
	seen := map[int]bool{}
	var ports []int
	for _, w := range wg.Interfaces {
		if !w.Disabled && w.ListenPort >= 1 && w.ListenPort <= 65535 && !seen[w.ListenPort] {
			seen[w.ListenPort] = true
			ports = append(ports, w.ListenPort)
		}
	}
	sort.Ints(ports)
	return ports
}

func anyActiveWGNat() bool {
	wgMu.Lock()
	defer wgMu.Unlock()
	wgLoad()
	for _, w := range wg.Interfaces {
		if !w.Disabled && w.Nat {
			return true
		}
	}
	return false
}

func expandProtos(p string) []string {
	if p == "both" || p == "tcpudp" {
		return []string{"tcp", "udp"}
	}
	return []string{p}
}

func renderRouterNft(cfg RouterConf, wgPorts []int) string {
	var b strings.Builder
	b.WriteString("# Generado por JecoNAS (Modo Router)\n")
	b.WriteString("table inet jeconas_router\n")
	b.WriteString("delete table inet jeconas_router\n\n")
	b.WriteString("table inet jeconas_router {\n")

	if boolOrTrue(cfg.BlockWanInput) {
		b.WriteString("  chain input {\n")
		b.WriteString("    type filter hook input priority filter; policy accept;\n")
		fmt.Fprintf(&b, "    iifname \"%s\" ct state established,related accept\n", cfg.WanIface)
		fmt.Fprintf(&b, "    iifname \"%s\" ct state invalid drop\n", cfg.WanIface)
		fmt.Fprintf(&b, "    iifname \"%s\" ip protocol icmp icmp type { echo-reply, destination-unreachable, time-exceeded } accept\n", cfg.WanIface)
		fmt.Fprintf(&b, "    iifname \"%s\" ip6 nexthdr icmpv6 icmpv6 type { destination-unreachable, packet-too-big, time-exceeded, parameter-problem, nd-router-advert, nd-neighbor-solicit, nd-neighbor-advert } accept\n", cfg.WanIface)
		if cfg.WanIface != "ppp0" {
			fmt.Fprintf(&b, "    iifname \"%s\" udp sport 67 udp dport 68 accept\n", cfg.WanIface)
			fmt.Fprintf(&b, "    iifname \"%s\" udp sport 547 udp dport 546 accept\n", cfg.WanIface)
		}
		if boolOrTrue(cfg.AllowWGWan) {
			for _, p := range wgPorts {
				if p >= 1 && p <= 65535 {
					fmt.Fprintf(&b, "    iifname \"%s\" udp dport %d accept\n", cfg.WanIface, p)
				}
			}
		}
		fmt.Fprintf(&b, "    iifname \"%s\" drop\n", cfg.WanIface)
		b.WriteString("  }\n")
	}

	b.WriteString("  chain mssclamp {\n")
	b.WriteString("    type filter hook forward priority mangle; policy accept;\n")
	fmt.Fprintf(&b, "    oifname \"%s\" tcp flags syn / syn,rst tcp option maxseg size set rt mtu\n", cfg.WanIface)
	fmt.Fprintf(&b, "    iifname \"%s\" tcp flags syn / syn,rst tcp option maxseg size set rt mtu\n", cfg.WanIface)
	b.WriteString("  }\n")

	b.WriteString("  chain forward {\n")
	b.WriteString("    type filter hook forward priority filter; policy drop;\n")
	b.WriteString("    ct state established,related accept\n")
	b.WriteString("    ct state invalid drop\n")
	fmt.Fprintf(&b, "    iifname \"%s\" oifname \"%s\" accept\n", cfg.LanIface, cfg.WanIface)
	fmt.Fprintf(&b, "    iifname \"%s\" oifname \"%s\" accept\n", cfg.LanIface, cfg.LanIface)
	fmt.Fprintf(&b, "    iifname \"%s\" oifname \"wg*\" accept\n", cfg.LanIface)
	fmt.Fprintf(&b, "    iifname \"wg*\" oifname \"%s\" accept\n", cfg.LanIface)
	fmt.Fprintf(&b, "    iifname \"wg*\" oifname \"%s\" accept\n", cfg.WanIface)
	b.WriteString("    iifname \"wg*\" oifname \"wg*\" accept\n")
	for _, pf := range cfg.PortForwards {
		for _, pr := range expandProtos(pf.Proto) {
			fmt.Fprintf(&b, "    iifname \"%s\" oifname \"%s\" ip daddr %s %s dport %d ct status dnat accept\n",
				cfg.WanIface, cfg.LanIface, pf.IntIP, pr, pf.IntPort)
		}
	}
	b.WriteString("  }\n")

	b.WriteString("  chain prerouting {\n")
	b.WriteString("    type nat hook prerouting priority dstnat; policy accept;\n")
	for _, pf := range cfg.PortForwards {
		for _, pr := range expandProtos(pf.Proto) {
			fmt.Fprintf(&b, "    iifname \"%s\" %s dport %d dnat ip to %s:%d\n",
				cfg.WanIface, pr, pf.ExtPort, pf.IntIP, pf.IntPort)
		}
	}
	b.WriteString("  }\n")

	b.WriteString("  chain postrouting {\n")
	b.WriteString("    type nat hook postrouting priority srcnat; policy accept;\n")
	fmt.Fprintf(&b, "    meta nfproto ipv4 oifname \"%s\" masquerade\n", cfg.WanIface)
	b.WriteString("  }\n")
	b.WriteString("}\n")
	return b.String()
}

// disableBondLocked requiere netMu en poder del llamador.
func disableBondLocked() {
	b := loadBondConf()
	wasEnabled := b.Enabled
	if b.Enabled {
		b.Enabled = false
		_ = saveJSON("bond.json", b)
	}
	_ = os.Remove(sysPath("/etc/systemd/network/05-bond0.netdev"))
	_ = os.Remove(sysPath("/etc/systemd/network/06-bond0.network"))
	for _, slave := range physEthIfaces() {
		txt := readSys(networkFile(slave))
		if strings.Contains(txt, "Bond=bond0") {
			def := fmt.Sprintf("# JecoNAS %s\n[Match]\nName=%s\n\n[Link]\nRequiredForOnline=no\n\n[Network]\nDHCP=ipv4\nIPv6AcceptRA=no\nLinkLocalAddressing=no\n", slave, slave)
			_ = writeSys(networkFile(slave), def, 0o644)
		}
	}
	if !mock && wasEnabled {
		_, _ = run("ip", "link", "del", "bond0")
	}
}

// disableBridgeLocked requiere netMu en poder del llamador.
func disableBridgeLocked() {
	br := loadBridgeConf()
	wasEnabled := br.Enabled
	if br.Enabled {
		br.Enabled = false
		_ = saveJSON("bridge.json", br)
	}
	brFiles := []string{
		"/etc/systemd/network/05-br0.netdev",
		"/etc/systemd/network/06-br0.network",
	}
	for _, slave := range physEthIfaces() {
		brFiles = append(brFiles, "/etc/systemd/network/07-br0-"+slave+".network")
	}
	for _, p := range brFiles {
		_ = os.Remove(sysPath(p))
	}
	if !mock && wasEnabled {
		_, _ = run("ip", "link", "del", "br0")
	}
}

// disableRouterLocked requiere netMu en poder del llamador.
func disableRouterLocked() {
	rc := loadRouterConf()
	if rc.Enabled {
		rc.Enabled = false
		_ = saveJSON("router.json", rc)
	}
	_ = os.Remove(sysPath("/etc/systemd/network/07-router-lan.network"))
	_ = os.RemoveAll(sysPath("/etc/systemd/network/07-router-lan.network.d"))
	_ = os.Remove(sysPath("/etc/sysctl.d/98-jeconas-router.conf"))
	_ = os.Remove(sysPath("/etc/jeconas/router.nft"))
	if !mock {
		_, _ = run("nft", "delete", "table", "inet", "jeconas_router")
		if !anyActiveWGNat() {
			_, _ = run("sysctl", "-w", "net.ipv4.ip_forward=0")
		}
	}
}

func checkForwardWGCollision(pf PortForward, cfg RouterConf, wgPorts []int) error {
	if !boolOrTrue(cfg.BlockWanInput) || !boolOrTrue(cfg.AllowWGWan) {
		return nil
	}
	if pf.Proto != "udp" && pf.Proto != "both" {
		return nil
	}
	for _, wp := range wgPorts {
		if pf.ExtPort == wp {
			return bad("el puerto WAN UDP %d está reservado para WireGuard en este servidor", wp)
		}
	}
	return nil
}

func validateRouterNftSyntax(nftTxt string) error {
	if mock {
		return nil
	}
	for _, m := range []string{"nf_tables", "nft_ct", "nft_nat", "nft_masq", "nft_chain_nat"} {
		_, _ = run("modprobe", m)
	}
	if _, err := runIn(nftTxt, "nft", "-c", "-f", "-"); err != nil {
		return fmt.Errorf("reglas nftables inválidas: %w", err)
	}
	return nil
}

func applyRouterNftOnlyLocked(cfg RouterConf) error {
	nftTxt := renderRouterNft(cfg, activeWGListenPorts())
	if err := writeSys("/etc/jeconas/router.nft", nftTxt, 0o600); err != nil {
		return err
	}
	if !mock {
		for _, m := range []string{"nf_tables", "nft_ct", "nft_nat", "nft_masq", "nft_chain_nat"} {
			_, _ = run("modprobe", m)
		}
		_, _ = run("sysctl", "-w", "net.ipv4.ip_forward=1")
		if _, err := run("nft", "-f", "/etc/jeconas/router.nft"); err != nil {
			return fmt.Errorf("error cargando firewall nftables: %w", err)
		}
	}
	return nil
}

func applyRouterLocked(cfg RouterConf, pppoe PPPoEConfig) error {
	pfx, _, err := validateRouterConf(&cfg, pppoe)
	if err != nil {
		return err
	}
	if !mock {
		nftTxt := renderRouterNft(cfg, activeWGListenPorts())
		if err := validateRouterNftSyntax(nftTxt); err != nil {
			return err
		}
	}
	var bn strings.Builder
	bn.WriteString("# Generado por JecoNAS (Modo Router LAN)\n")
	fmt.Fprintf(&bn, "[Match]\nName=%s\n\n[Link]\nRequiredForOnline=no\n\n[Network]\nDHCP=no\nAddress=%s/%d\nConfigureWithoutCarrier=yes\nIPv6AcceptRA=no\nLinkLocalAddressing=no\n",
		cfg.LanIface, cfg.LanIP, pfx)
	if boolOrTrue(cfg.DHCPEnabled) {
		bn.WriteString("DHCPServer=yes\n\n[DHCPServer]\n")
		fmt.Fprintf(&bn, "PoolOffset=%d\nPoolSize=%d\nDefaultLeaseTimeSec=12h\nMaxLeaseTimeSec=24h\nEmitDNS=yes\nDNS=%s\nEmitRouter=yes\nPersistLeases=yes\n",
			cfg.DHCPStart, cfg.DHCPSize, strings.Join(cfg.DNS, " "))
	}
	if err := writeSys("/etc/systemd/network/07-router-lan.network", bn.String(), 0o644); err != nil {
		return err
	}
	if err := writeSys("/etc/sysctl.d/98-jeconas-router.conf", "# Generado por JecoNAS (Modo Router)\nnet.ipv4.ip_forward = 1\n", 0o644); err != nil {
		return err
	}
	if err := applyRouterNftOnlyLocked(cfg); err != nil {
		return err
	}
	if !mock {
		_, _ = run("networkctl", "reload")
		_, _ = run("networkctl", append([]string{"reconfigure"}, physEthIfaces()...)...)
	}
	return nil
}

func refreshRouterNftIfEnabled() {
	netMu.Lock()
	defer netMu.Unlock()
	cfg := loadRouterConf()
	if !cfg.Enabled {
		return
	}
	_ = applyRouterNftOnlyLocked(cfg)
}

func initRouterOnBoot() {
	if mock {
		return
	}
	pppoeMu.Lock()
	pc := loadPPPoEConfig()
	pppoeMu.Unlock()
	netMu.Lock()
	defer netMu.Unlock()
	cfg := loadRouterConf()
	if !cfg.Enabled {
		return
	}
	_ = applyRouterLocked(cfg, pc)
}

func postBridge(r *http.Request) (any, error) {
	defer invalidateHomeCache()
	var req BridgeConf
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	if err := validateBridgeConf(&req); err != nil {
		return nil, err
	}
	if req.Enabled && len(physEthIfaces()) < 2 {
		return nil, bad("Modo Bridge requiere al menos 2 interfaces Ethernet físicas")
	}
	pppoeMu.Lock()
	ppEnabled := loadPPPoEConfig().Enabled
	pppoeMu.Unlock()
	if req.Enabled && ppEnabled {
		return nil, bad("desactiva el Cliente PPPoE antes de habilitar el Modo Bridge (br0)")
	}

	netMu.Lock()
	defer netMu.Unlock()

	if req.Enabled {
		disableBondLocked()
		disableRouterLocked()
	}
	if !req.Enabled {
		prev := loadBridgeConf()
		prev.Enabled = false
		if err := saveJSON("bridge.json", prev); err != nil {
			return nil, err
		}
	} else if err := saveJSON("bridge.json", req); err != nil {
		return nil, err
	}

	if req.Enabled {
		stpVal := "no"
		extra := ""
		if req.STP {
			stpVal = "yes"
			extra = "ForwardDelaySec=2s\n"
		}
		netdev := fmt.Sprintf("# JecoNAS Bridge br0\n[NetDev]\nName=br0\nKind=bridge\n\n[Bridge]\nSTP=%s\n%s", stpVal, extra)
		if err := writeSys("/etc/systemd/network/05-br0.netdev", netdev, 0o644); err != nil {
			return nil, err
		}

		var bn strings.Builder
		brIPv6 := boolOrFalse(req.IPv6)
		bn.WriteString("# JecoNAS br0\n[Match]\nName=br0\n\n[Link]\nRequiredForOnline=no\n\n[Network]\nConfigureWithoutCarrier=yes\n")
		if req.DHCP {
			if brIPv6 {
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
			for _, d := range req.DNS {
				fmt.Fprintf(&bn, "DNS=%s\n", d)
			}
		}
		if brIPv6 {
			bn.WriteString("IPv6AcceptRA=yes\nLinkLocalAddressing=ipv6\n")
		} else {
			bn.WriteString("IPv6AcceptRA=no\nLinkLocalAddressing=no\n")
		}
		if err := writeSys("/etc/systemd/network/06-br0.network", bn.String(), 0o644); err != nil {
			return nil, err
		}
		phys := physEthIfaces()
		for _, slave := range phys {
			sl := fmt.Sprintf("# Esclavo bridge br0\n[Match]\nName=%s\n\n[Link]\nRequiredForOnline=no\n\n[Network]\nBridge=br0\n", slave)
			if err := writeSys("/etc/systemd/network/07-br0-"+slave+".network", sl, 0o644); err != nil {
				return nil, err
			}
			clearActiveFallback(slave)
		}
		allBr := append([]string{"br0"}, phys...)
		for _, ifc := range allBr {
			setIPv6RescueState(ifc, false)
			_ = os.Remove(sysPath(ipv6RescueDropinPath(ifc)))
		}
		if !mock {
			_, _ = run("modprobe", "bridge")
			_, _ = run("networkctl", "reload")
			_, _ = run("networkctl", append([]string{"reconfigure"}, allBr...)...)
			dis := "0"
			if !brIPv6 {
				dis = "1"
			}
			_, _ = run("sysctl", "-w", "net.ipv6.conf.br0.disable_ipv6="+dis)
			for _, slave := range phys {
				_, _ = run("sysctl", "-w", "net.ipv6.conf."+slave+".disable_ipv6="+dis)
			}
			notifyDiscoveryTopologyChanged()
			go sendWSDDHello()
		}
	} else {
		disableBridgeLocked()
		phys := physEthIfaces()
		allBr := append([]string{"br0"}, phys...)
		for _, ifc := range allBr {
			setIPv6RescueState(ifc, false)
			_ = os.Remove(sysPath(ipv6RescueDropinPath(ifc)))
		}
		if !mock {
			for _, ifc := range phys {
				if !ifaceIPv6SavedEnabled(ifc) {
					_, _ = run("sysctl", "-w", "net.ipv6.conf."+ifc+".disable_ipv6=1")
				}
			}
			_, _ = run("networkctl", "reload")
			_, _ = run("networkctl", append([]string{"reconfigure"}, phys...)...)
			notifyDiscoveryTopologyChanged()
			go sendWSDDHello()
		}
	}
	return H{"ok": true, "bridge": req}, nil
}

func postRouter(r *http.Request) (any, error) {
	defer invalidateHomeCache()
	var req RouterConf
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}

	pppoeMu.Lock()
	pc := loadPPPoEConfig()
	pppoeMu.Unlock()

	netMu.Lock()
	defer netMu.Unlock()

	cur := loadRouterConf()
	// Si el formulario general omite portForwards, conservar las reglas configuradas en Router
	if req.PortForwards == nil && len(cur.PortForwards) > 0 {
		req.PortForwards = cur.PortForwards
	}

	savedForwards := req.PortForwards
	req.PortForwards = nil
	_, lanNet, err := validateRouterConf(&req, pc)
	if err != nil {
		return nil, err
	}
	if req.Enabled && len(physEthIfaces()) < 2 {
		return nil, bad("Modo Router requiere al menos 2 interfaces Ethernet físicas")
	}
	lanIP := net.ParseIP(req.LanIP).To4()
	wgPorts := activeWGListenPorts()
	var kept []PortForward
	for _, pf := range savedForwards {
		c := pf
		if c.ID == "" {
			c.ID = newID()
		}
		if err := validatePortForward(&c, lanIP, lanNet); err == nil {
			if cerr := checkForwardWGCollision(c, req, wgPorts); cerr != nil {
				return nil, cerr
			}
			kept = append(kept, c)
		}
	}
	if len(kept) > 64 {
		return nil, bad("límite máximo de 64 reglas de reenvío de puertos")
	}
	if err := checkDuplicateForwards(kept); err != nil {
		return nil, err
	}
	req.PortForwards = kept

	if req.Enabled {
		if err := validateRouterNftSyntax(renderRouterNft(req, wgPorts)); err != nil {
			return nil, err
		}
		disableBondLocked()
		disableBridgeLocked()
		for _, ifc := range physEthIfaces() {
			clearActiveFallback(ifc)
		}
		if err := applyRouterLocked(req, pc); err != nil {
			return nil, err
		}
		notifyDiscoveryTopologyChanged()
		if !mock {
			go sendWSDDHello()
		}
	} else {
		disableRouterLocked()
		notifyDiscoveryTopologyChanged()
		if !mock {
			_, _ = run("networkctl", "reload")
			_, _ = run("networkctl", append([]string{"reconfigure"}, physEthIfaces()...)...)
			go sendWSDDHello()
		}
	}
	if err := saveJSON("router.json", req); err != nil {
		return nil, err
	}
	return H{"ok": true, "router": req, "clients": readRouterClients(req)}, nil
}

func postRouterForwardAdd(r *http.Request) (any, error) {
	var pf PortForward
	if err := readJSON(r, &pf); err != nil {
		return nil, err
	}
	pppoeMu.Lock()
	pc := loadPPPoEConfig()
	pppoeMu.Unlock()

	netMu.Lock()
	defer netMu.Unlock()

	cfg := loadRouterConf()
	_, lanNet, err := validateRouterConf(&cfg, pc)
	if err != nil {
		return nil, err
	}
	if len(cfg.PortForwards) >= 64 {
		return nil, bad("límite máximo de 64 reglas de reenvío alcanzado")
	}
	if err := validatePortForward(&pf, net.ParseIP(cfg.LanIP).To4(), lanNet); err != nil {
		return nil, err
	}
	if err := checkForwardWGCollision(pf, cfg, activeWGListenPorts()); err != nil {
		return nil, err
	}
	pf.ID = newID()
	cfg.PortForwards = append(cfg.PortForwards, pf)
	if err := checkDuplicateForwards(cfg.PortForwards); err != nil {
		return nil, err
	}
	if err := saveJSON("router.json", cfg); err != nil {
		return nil, err
	}
	if cfg.Enabled {
		if err := applyRouterNftOnlyLocked(cfg); err != nil {
			return nil, err
		}
	}
	return H{"ok": true, "forward": pf, "portForwards": cfg.PortForwards}, nil
}

func postRouterForwardDel(r *http.Request) (any, error) {
	var req struct {
		ID string `json:"id"`
	}
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	netMu.Lock()
	defer netMu.Unlock()

	cfg := loadRouterConf()
	var keep []PortForward
	found := false
	for _, pf := range cfg.PortForwards {
		if pf.ID == req.ID {
			found = true
		} else {
			keep = append(keep, pf)
		}
	}
	if !found {
		return nil, bad("regla de puerto no encontrada")
	}
	cfg.PortForwards = keep
	if err := saveJSON("router.json", cfg); err != nil {
		return nil, err
	}
	if cfg.Enabled {
		if err := applyRouterNftOnlyLocked(cfg); err != nil {
			return nil, err
		}
	}
	return H{"ok": true, "portForwards": cfg.PortForwards}, nil
}

func getRouterClients(r *http.Request) (any, error) {
	return H{"clients": readRouterClients(loadRouterConf())}, nil
}

func parseNetworkctlLeaseIP(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case []any:
		if len(t) == 4 {
			b := make([]byte, 4)
			for i := 0; i < 4; i++ {
				n, ok := t[i].(float64)
				if !ok || n < 0 || n > 255 {
					return ""
				}
				b[i] = byte(n)
			}
			return net.IP(b).String()
		}
	}
	return ""
}

func formatMACBytes(v any) string {
	switch t := v.(type) {
	case string:
		return strings.ToLower(t)
	case []any:
		// RFC 2132 DHCPv4 Ethernet ClientId es [0x01, mac0..mac5] (7 bytes)
		if len(t) == 7 {
			if typ, ok := t[0].(float64); ok && int(typ) == 1 {
				t = t[1:]
			}
		}
		if len(t) >= 6 {
			parts := make([]string, 6)
			for i := 0; i < 6; i++ {
				n, ok := t[i].(float64)
				if !ok || n < 0 || n > 255 {
					return ""
				}
				parts[i] = fmt.Sprintf("%02x", byte(n))
			}
			return strings.Join(parts, ":")
		}
	}
	return ""
}

func readRouterClients(cfg RouterConf) []RouterClient {
	if !cfg.Enabled {
		return []RouterClient{}
	}
	if mock {
		base := "192.168.50."
		if ip := net.ParseIP(cfg.LanIP).To4(); ip != nil {
			base = fmt.Sprintf("%d.%d.%d.", ip[0], ip[1], ip[2])
		}
		return []RouterClient{
			{IP: base + "101", MAC: "d8:bb:c1:42:9a:10", Hostname: "workstation-pc", State: "REACHABLE", Source: "DHCP"},
			{IP: base + "102", MAC: "00:e0:4c:68:1f:22", Hostname: "switch-salon", State: "STALE", Source: "ARP"},
		}
	}

	byIP := map[string]*RouterClient{}
	if out, err := run("networkctl", "status", cfg.LanIface, "--json=short"); err == nil {
		var st map[string]any
		if json.Unmarshal([]byte(out), &st) == nil {
			if ds, ok := st["DHCPServer"].(map[string]any); ok {
				if leases, ok := ds["Leases"].([]any); ok {
					for _, raw := range leases {
						lm, ok := raw.(map[string]any)
						if !ok {
							continue
						}
						ip := parseNetworkctlLeaseIP(lm["Address"])
						if ip == "" {
							continue
						}
						mac := formatMACBytes(lm["HardwareAddress"])
						if mac == "" {
							mac = formatMACBytes(lm["ClientId"])
						}
						byIP[ip] = &RouterClient{
							IP:     ip,
							MAC:    mac,
							State:  "ACTIVE",
							Source: "DHCP",
						}
					}
				}
			}
		}
	}

	if out, err := run("ip", "-j", "neigh", "show", "dev", cfg.LanIface); err == nil {
		var neigh []struct {
			Dst    string   `json:"dst"`
			Lladdr string   `json:"lladdr"`
			State  []string `json:"state"`
		}
		if json.Unmarshal([]byte(out), &neigh) == nil {
			for _, n := range neigh {
				if n.Dst == "" || strings.Contains(n.Dst, ":") || n.Lladdr == "" {
					continue
				}
				state := strings.Join(n.State, ",")
				if state == "FAILED" {
					continue
				}
				if existing, ok := byIP[n.Dst]; ok {
					if existing.MAC == "" {
						existing.MAC = strings.ToLower(n.Lladdr)
					}
					if state != "" {
						existing.State = state
					}
				} else {
					byIP[n.Dst] = &RouterClient{
						IP:     n.Dst,
						MAC:    strings.ToLower(n.Lladdr),
						State:  state,
						Source: "ARP",
					}
				}
			}
		}
	}

	out := make([]RouterClient, 0, len(byIP))
	for _, c := range byIP {
		out = append(out, *c)
	}
	sort.Slice(out, func(i, j int) bool {
		a := net.ParseIP(out[i].IP).To4()
		b := net.ParseIP(out[j].IP).To4()
		if a != nil && b != nil {
			return binary.BigEndian.Uint32(a) < binary.BigEndian.Uint32(b)
		}
		return out[i].IP < out[j].IP
	})
	return out
}
