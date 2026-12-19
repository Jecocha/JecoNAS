package main

import (
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ================================================================ GESTOR DE FIREWALL (NFTABLES) + IPS BLOQUEADAS

type FirewallRule struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Enabled bool   `json:"enabled"`
	Proto   string `json:"proto"`   // tcp | udp | tcpudp
	Port    string `json:"port"`    // ej: 22 o 21115-21119
	SrcCIDR string `json:"srcCidr"` // vacío = cualquiera, o IP/CIDR
	Action  string `json:"action"`  // accept | drop
}

type BlockedIP struct {
	IP        string `json:"ip"`
	Reason    string `json:"reason"`
	CreatedAt string `json:"createdAt"`
}

type FirewallConfig struct {
	Enabled         bool           `json:"enabled"`
	DefaultPolicy   string         `json:"defaultPolicy"` // drop | accept
	AllowLAN        bool           `json:"allowLan"`
	AllowPanelPorts bool           `json:"allowPanelPorts"`
	Rules           []FirewallRule `json:"rules"`
	BlockedIPs      []BlockedIP    `json:"blockedIps"`
}

var (
	netFwMu  sync.Mutex
	reFWPort = regexp.MustCompile(`^[0-9]{1,5}(-[0-9]{1,5})?$`)
)

func loadFirewallConfig() FirewallConfig {
	var c FirewallConfig
	if err := loadJSON("firewall.json", &c); err != nil {
		return FirewallConfig{
			Enabled:         false,
			DefaultPolicy:   "drop",
			AllowLAN:        true,
			AllowPanelPorts: true,
			Rules:           []FirewallRule{},
			BlockedIPs:      []BlockedIP{},
		}
	}
	if c.DefaultPolicy != "accept" && c.DefaultPolicy != "drop" {
		c.DefaultPolicy = "drop"
	}
	return c
}

func saveFirewallConfig(c FirewallConfig) error {
	return saveJSON("firewall.json", c)
}

func validateFWPort(p string) (string, error) {
	p = strings.TrimSpace(p)
	if !reFWPort.MatchString(p) {
		return "", bad("puerto inválido (usa número 1-65535 o rango inicio-fin)")
	}
	parts := strings.Split(p, "-")
	a, _ := strconv.Atoi(parts[0])
	if a < 1 || a > 65535 {
		return "", bad("puerto fuera de rango (1-65535)")
	}
	if len(parts) == 2 {
		b, _ := strconv.Atoi(parts[1])
		if b < a || b > 65535 {
			return "", bad("rango de puertos inválido")
		}
	}
	return p, nil
}

func validateFWRule(r *FirewallRule) error {
	r.Name = strings.TrimSpace(r.Name)
	if len(r.Name) < 1 || len(r.Name) > 48 || strings.ContainsAny(r.Name, "\r\n\x00\"") {
		return bad("nombre de regla inválido (1-48 caracteres)")
	}
	r.Proto = strings.ToLower(strings.TrimSpace(r.Proto))
	if r.Proto != "tcp" && r.Proto != "udp" && r.Proto != "tcpudp" {
		return bad("protocolo inválido (tcp, udp o tcpudp)")
	}
	p, err := validateFWPort(r.Port)
	if err != nil {
		return err
	}
	r.Port = p
	r.SrcCIDR = strings.TrimSpace(r.SrcCIDR)
	if r.SrcCIDR != "" {
		if _, _, err := net.ParseCIDR(r.SrcCIDR); err != nil {
			ip := net.ParseIP(r.SrcCIDR)
			if ip == nil {
				return bad("origen IP/CIDR inválido: %s", r.SrcCIDR)
			}
			r.SrcCIDR = ip.String()
		}
	}
	r.Action = strings.ToLower(strings.TrimSpace(r.Action))
	if r.Action != "accept" && r.Action != "drop" {
		return bad("acción de regla inválida (accept o drop)")
	}
	return nil
}

func renderFirewallNft(cfg FirewallConfig, ports PanelPortsConf) string {
	var v4Blk, v6Blk []string
	for _, b := range cfg.BlockedIPs {
		ip := net.ParseIP(strings.TrimSpace(b.IP))
		if ip == nil {
			continue
		}
		if ip.To4() != nil {
			v4Blk = append(v4Blk, ip.To4().String())
		} else {
			v6Blk = append(v6Blk, ip.String())
		}
	}

	var b strings.Builder
	b.WriteString("# Generado por JecoNAS OS Firewall\n")
	b.WriteString("table inet jeconas_fw\n")
	b.WriteString("delete table inet jeconas_fw\n\n")
	if !cfg.Enabled && len(v4Blk) == 0 && len(v6Blk) == 0 {
		return b.String()
	}
	b.WriteString("table inet jeconas_fw {\n")
	if len(v4Blk) > 0 {
		fmt.Fprintf(&b, "  set blocked_v4 {\n    type ipv4_addr\n    elements = { %s }\n  }\n", strings.Join(v4Blk, ", "))
	}
	if len(v6Blk) > 0 {
		fmt.Fprintf(&b, "  set blocked_v6 {\n    type ipv6_addr\n    elements = { %s }\n  }\n", strings.Join(v6Blk, ", "))
	}
	pol := "accept"
	if cfg.Enabled && cfg.DefaultPolicy == "drop" {
		pol = "drop"
	}
	fmt.Fprintf(&b, "  chain input {\n    type filter hook input priority -5; policy %s;\n", pol)
	b.WriteString("    iif \"lo\" accept\n")
	if len(v4Blk) > 0 {
		b.WriteString("    ip saddr @blocked_v4 drop\n")
	}
	if len(v6Blk) > 0 {
		b.WriteString("    ip6 saddr @blocked_v6 drop\n")
	}
	if cfg.Enabled {
		b.WriteString("    ct state established,related accept\n")
		b.WriteString("    ct state invalid drop\n")
		b.WriteString("    ip protocol icmp icmp type { echo-request, echo-reply, destination-unreachable, time-exceeded } accept\n")
		b.WriteString("    ip6 nexthdr icmpv6 icmpv6 type { echo-request, echo-reply, destination-unreachable, packet-too-big, time-exceeded, parameter-problem, nd-router-advert, nd-neighbor-solicit, nd-neighbor-advert } accept\n")
		if cfg.AllowPanelPorts {
			fmt.Fprintf(&b, "    tcp dport { %d, %d } accept\n", ports.HTTPPort, ports.HTTPSPort)
		}
		if isPXEEnabled() {
			if pxeIf := pxeFirewallIface(); pxeIf != "" {
				fmt.Fprintf(&b, "    iifname %q udp dport { 67, 69, 4011 } accept\n", pxeIf)
				if !cfg.AllowPanelPorts && !cfg.AllowLAN {
					fmt.Fprintf(&b, "    iifname %q tcp dport %d accept\n", pxeIf, ports.HTTPPort)
				}
			} else {
				b.WriteString("    udp dport { 67, 69, 4011 } accept\n")
				if !cfg.AllowPanelPorts && !cfg.AllowLAN {
					fmt.Fprintf(&b, "    tcp dport %d accept\n", ports.HTTPPort)
				}
			}
		}
		if isUPSLanExposed() {
			b.WriteString("    tcp dport 3493 accept\n")
		}
		if cfg.AllowLAN {
			b.WriteString("    ip saddr { 10.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16 } accept\n")
			b.WriteString("    ip6 saddr fe80::/10 accept\n")
		}
		for _, r := range cfg.Rules {
			if !r.Enabled {
				continue
			}
			srcPart := ""
			if r.SrcCIDR != "" {
				if ip := net.ParseIP(strings.Split(r.SrcCIDR, "/")[0]); ip != nil && ip.To4() == nil {
					srcPart = "ip6 saddr " + r.SrcCIDR + " "
				} else {
					srcPart = "ip saddr " + r.SrcCIDR + " "
				}
			}
			for _, pr := range expandProtos(r.Proto) {
				fmt.Fprintf(&b, "    %s%s dport %s %s\n", srcPart, pr, r.Port, r.Action)
			}
		}
	}
	b.WriteString("  }\n}\n")
	return b.String()
}

func applyFirewallLocked(cfg FirewallConfig) error {
	nftTxt := renderFirewallNft(cfg, loadPanelPorts())
	nftPath := filepath.Join(dataDir, "firewall.nft")
	if err := writeFileAtomic(nftPath, []byte(nftTxt), 0o644); err != nil {
		return err
	}
	if mock {
		return nil
	}
	if !cfg.Enabled && len(cfg.BlockedIPs) == 0 {
		_, _ = run("nft", "delete", "table", "inet", "jeconas_fw")
		return nil
	}
	// Asegurar que la tabla existe si delete table falla en la primera carga
	if _, err := run("nft", "-c", "-f", nftPath); err != nil {
		// Reintentar validación sin delete si la tabla no existía aún
		cleanCheck := strings.Replace(nftTxt, "delete table inet jeconas_fw\n", "", 1)
		tmpCheck := nftPath + ".check"
		_ = writeFileAtomic(tmpCheck, []byte(cleanCheck), 0o644)
		defer os.Remove(tmpCheck)
		_, err2 := run("nft", "-c", "-f", tmpCheck)
		if err2 != nil {
			return fmt.Errorf("error validando sintaxis nftables: %w", err2)
		}
	}
	// Crear tabla vacía antes de aplicar script con delete para hacerlo idempotente
	_, _ = run("nft", "add", "table", "inet", "jeconas_fw")
	if _, err := run("nft", "-f", nftPath); err != nil {
		return fmt.Errorf("error aplicando firewall nftables: %w", err)
	}
	return nil
}

func refreshFirewallIfEnabled() {
	netFwMu.Lock()
	cfg := loadFirewallConfig()
	if cfg.Enabled || len(cfg.BlockedIPs) > 0 {
		_ = applyFirewallLocked(cfg)
	}
	netFwMu.Unlock()
}

func initFirewallOnBoot() {
	if mock {
		return
	}
	netFwMu.Lock()
	cfg := loadFirewallConfig()
	if cfg.Enabled || len(cfg.BlockedIPs) > 0 {
		_ = applyFirewallLocked(cfg)
	}
	netFwMu.Unlock()
}

func getFirewall(r *http.Request) (any, error) {
	netFwMu.Lock()
	cfg := loadFirewallConfig()
	netFwMu.Unlock()
	return H{
		"config":          cfg,
		"loginBlockedIps": getLoginBlockedIPs(),
		"panelPorts":      loadPanelPorts(),
	}, nil
}

func postFirewallConfig(r *http.Request) (any, error) {
	var req struct {
		Enabled         bool   `json:"enabled"`
		DefaultPolicy   string `json:"defaultPolicy"`
		AllowLAN        bool   `json:"allowLan"`
		AllowPanelPorts bool   `json:"allowPanelPorts"`
	}
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	if req.DefaultPolicy != "drop" && req.DefaultPolicy != "accept" {
		return nil, bad("política por defecto inválida (drop o accept)")
	}
	if req.Enabled && req.DefaultPolicy == "drop" && !req.AllowPanelPorts && !req.AllowLAN {
		return nil, bad("no puedes bloquear todo sin permitir al menos el acceso LAN o los puertos del panel")
	}
	netFwMu.Lock()
	defer netFwMu.Unlock()
	cfg := loadFirewallConfig()
	cfg.Enabled = req.Enabled
	cfg.DefaultPolicy = req.DefaultPolicy
	cfg.AllowLAN = req.AllowLAN
	cfg.AllowPanelPorts = req.AllowPanelPorts
	if err := applyFirewallLocked(cfg); err != nil {
		return nil, err
	}
	if err := saveFirewallConfig(cfg); err != nil {
		return nil, err
	}
	return H{"ok": true, "config": cfg}, nil
}

func postFirewallRuleSave(r *http.Request) (any, error) {
	var req FirewallRule
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	if err := validateFWRule(&req); err != nil {
		return nil, err
	}
	netFwMu.Lock()
	defer netFwMu.Unlock()
	cfg := loadFirewallConfig()
	if req.ID == "" {
		if len(cfg.Rules) >= 64 {
			return nil, bad("máximo de 64 reglas de firewall alcanzado")
		}
		req.ID = newID()
		cfg.Rules = append(cfg.Rules, req)
	} else {
		found := false
		for i, cur := range cfg.Rules {
			if cur.ID == req.ID {
				cfg.Rules[i] = req
				found = true
				break
			}
		}
		if !found {
			return nil, bad("regla de firewall no encontrada")
		}
	}
	if cfg.Enabled {
		if err := applyFirewallLocked(cfg); err != nil {
			return nil, err
		}
	}
	if err := saveFirewallConfig(cfg); err != nil {
		return nil, err
	}
	return H{"ok": true, "config": cfg}, nil
}

func postFirewallRuleDelete(r *http.Request) (any, error) {
	var req struct {
		ID string `json:"id"`
	}
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	netFwMu.Lock()
	defer netFwMu.Unlock()
	cfg := loadFirewallConfig()
	var keep []FirewallRule
	found := false
	for _, rl := range cfg.Rules {
		if rl.ID == req.ID {
			found = true
		} else {
			keep = append(keep, rl)
		}
	}
	if !found {
		return nil, bad("regla de firewall no encontrada")
	}
	cfg.Rules = keep
	if cfg.Enabled {
		if err := applyFirewallLocked(cfg); err != nil {
			return nil, err
		}
	}
	if err := saveFirewallConfig(cfg); err != nil {
		return nil, err
	}
	return H{"ok": true, "config": cfg}, nil
}

func postFirewallBlockIP(r *http.Request) (any, error) {
	var req struct {
		IP     string `json:"ip"`
		Reason string `json:"reason"`
	}
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	ip := net.ParseIP(strings.TrimSpace(req.IP))
	if ip == nil || ip.IsLoopback() || ip.IsUnspecified() || ip.IsMulticast() {
		return nil, bad("dirección IP inválida para bloqueo")
	}
	ipStr := ip.String()
	if curClient := clientIP(r); curClient != "" && curClient == ipStr {
		return nil, bad("no puedes bloquear tu propia IP actual (%s)", ipStr)
	}
	reason := strings.TrimSpace(req.Reason)
	if reason == "" {
		reason = "Bloqueo manual"
	}
	netFwMu.Lock()
	defer netFwMu.Unlock()
	cfg := loadFirewallConfig()
	for _, b := range cfg.BlockedIPs {
		if b.IP == ipStr {
			return nil, bad("la IP %s ya está bloqueada", ipStr)
		}
	}
	cfg.BlockedIPs = append(cfg.BlockedIPs, BlockedIP{
		IP:        ipStr,
		Reason:    reason,
		CreatedAt: time.Now().Format("2006-01-02 15:04:05"),
	})
	if err := applyFirewallLocked(cfg); err != nil {
		return nil, err
	}
	if err := saveFirewallConfig(cfg); err != nil {
		return nil, err
	}
	return H{"ok": true, "config": cfg}, nil
}

func postFirewallUnblockIP(r *http.Request) (any, error) {
	var req struct {
		IP string `json:"ip"`
	}
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	ipStr := strings.TrimSpace(req.IP)
	if ipStr == "" {
		return nil, bad("indica una IP para desbloquear")
	}
	clearLoginFailIP(ipStr)

	netFwMu.Lock()
	defer netFwMu.Unlock()
	cfg := loadFirewallConfig()
	var keep []BlockedIP
	changed := false
	for _, b := range cfg.BlockedIPs {
		if b.IP == ipStr {
			changed = true
		} else {
			keep = append(keep, b)
		}
	}
	if changed {
		cfg.BlockedIPs = keep
		if err := applyFirewallLocked(cfg); err != nil {
			return nil, err
		}
		if err := saveFirewallConfig(cfg); err != nil {
			return nil, err
		}
	}
	return H{"ok": true, "config": cfg, "loginBlockedIps": getLoginBlockedIPs()}, nil
}
