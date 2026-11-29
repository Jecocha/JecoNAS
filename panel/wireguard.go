package main

// WireGuard estilo WinBox / RouterOS v7.
// Persistencia: /etc/wireguard/<if>.conf (formato wg-quick) + <data>/wireguard.json (metadatos:
// comentarios, deshabilitados, datos de cliente). Cambios en caliente con 'wg set'.

import (
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"net"
	"net/http"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	qrcode "github.com/skip2/go-qrcode"
)

type WGIface struct {
	Name          string `json:"name"`
	ListenPort    int    `json:"listenPort"`
	MTU           int    `json:"mtu"`
	PrivateKey    string `json:"privateKey"`
	HasPrivateKey bool   `json:"hasPrivateKey,omitempty"`
	PublicKey     string `json:"publicKey"`
	Address       string `json:"address"` // p.ej. 10.10.0.1/24 (puede ser lista separada por comas)
	Nat           bool   `json:"nat"`
	NatIface      string `json:"natIface"` // p.ej. eth0
	Disabled      bool   `json:"disabled"`
	Comment       string `json:"comment"`
}

type WGPeer struct {
	ID                  string `json:"id"`
	Interface           string `json:"interface"`
	Name                string `json:"name"`
	PublicKey           string `json:"publicKey"`
	PresharedKey        string `json:"presharedKey"`
	HasPsk              bool   `json:"hasPsk,omitempty"`
	EndpointAddress     string `json:"endpointAddress"`
	EndpointPort        int    `json:"endpointPort"`
	AllowedAddress      string `json:"allowedAddress"`
	PersistentKeepalive int    `json:"persistentKeepalive"`
	Disabled            bool   `json:"disabled"`
	Comment             string `json:"comment"`
	// datos para generar la configuracion del cliente
	ClientPrivateKey string `json:"clientPrivateKey"`
	HasClientKey     bool   `json:"hasClientKey,omitempty"`
	ClientAddress    string `json:"clientAddress"`
	ClientDNS        string `json:"clientDNS"`
	ClientAllowed    string `json:"clientAllowed"`
	ClientEndpoint   string `json:"clientEndpoint"`
}

type WGState struct {
	Interfaces []WGIface `json:"interfaces"`
	Peers      []WGPeer  `json:"peers"`
}

var (
	wgMu sync.Mutex
	wg   WGState
	wgLoaded bool
)

func wgLoad() {
	if wgLoaded {
		return
	}
	wgLoaded = true
	if err := loadJSON("wireguard.json", &wg); err != nil {
		wg = WGState{}
		wgImportConfs()
	}
}

// wgImportConfs: si no hay metadatos, importa /etc/wireguard/*.conf existentes
func wgImportConfs() {
	if mock {
		return
	}
	files, _ := filepath.Glob("/etc/wireguard/*.conf")
	for _, f := range files {
		name := strings.TrimSuffix(filepath.Base(f), ".conf")
		if !reWGName.MatchString(name) {
			continue
		}
		ifc, peers := parseWGQuick(name, readSys(f))
		ifc.PublicKey, _ = wgPub(ifc.PrivateKey)
		wg.Interfaces = append(wg.Interfaces, ifc)
		wg.Peers = append(wg.Peers, peers...)
	}
}

func parseWGQuick(name, txt string) (WGIface, []WGPeer) {
	ifc := WGIface{Name: name}
	var peers []WGPeer
	var cur *WGPeer
	for _, l := range strings.Split(txt, "\n") {
		l = strings.TrimSpace(l)
		if l == "[Peer]" {
			peers = append(peers, WGPeer{ID: newID(), Interface: name})
			cur = &peers[len(peers)-1]
			continue
		}
		p := strings.SplitN(l, "=", 2)
		if len(p) != 2 || strings.HasPrefix(l, "#") {
			continue
		}
		k, v := strings.TrimSpace(p[0]), strings.TrimSpace(p[1])
		if cur == nil {
			switch k {
			case "PrivateKey":
				ifc.PrivateKey = v
			case "ListenPort":
				ifc.ListenPort, _ = strconv.Atoi(v)
			case "MTU":
				ifc.MTU, _ = strconv.Atoi(v)
			case "Address":
				ifc.Address = v
			}
			continue
		}
		switch k {
		case "PublicKey":
			cur.PublicKey = v
		case "PresharedKey":
			cur.PresharedKey = v
		case "AllowedIPs":
			cur.AllowedAddress = v
		case "PersistentKeepalive":
			cur.PersistentKeepalive, _ = strconv.Atoi(v)
		case "Endpoint":
			if h, port, err := net.SplitHostPort(v); err == nil {
				cur.EndpointAddress = h
				cur.EndpointPort, _ = strconv.Atoi(port)
			}
		}
	}
	return ifc, peers
}

func newID() string {
	b := make([]byte, 6)
	rand.Read(b)
	return fmt.Sprintf("%x", b)
}

// ---------------------------------------------------------------- claves (X25519)

func wgGenKey() (priv, pub string) {
	k, _ := ecdh.X25519().GenerateKey(rand.Reader)
	return base64.StdEncoding.EncodeToString(k.Bytes()), base64.StdEncoding.EncodeToString(k.PublicKey().Bytes())
}

func wgPub(priv string) (string, error) {
	if !validKey(priv) {
		return "", bad("clave privada invalida")
	}
	b, err := base64.StdEncoding.DecodeString(priv)
	if err != nil || len(b) != 32 {
		return "", bad("clave privada invalida")
	}
	// clamping RFC 7748 (como 'wg pubkey')
	b[0] &= 248
	b[31] = (b[31] & 127) | 64
	k, err := ecdh.X25519().NewPrivateKey(b)
	if err != nil {
		return "", bad("clave privada invalida")
	}
	return base64.StdEncoding.EncodeToString(k.PublicKey().Bytes()), nil
}

func validKey(k string) bool {
	if len(k) != 44 || strings.ContainsAny(k, "\r\n \t") {
		return false
	}
	b, err := base64.StdEncoding.DecodeString(k)
	return err == nil && len(b) == 32 && base64.StdEncoding.EncodeToString(b) == k
}

func genPSK() string {
	b := make([]byte, 32)
	rand.Read(b)
	return base64.StdEncoding.EncodeToString(b)
}

// ---------------------------------------------------------------- persistencia

func cleanWGLine(s string) string {
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	return strings.TrimSpace(s)
}

func wgConfText(ifc WGIface) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Generado por JecoNAS panel - %s\n# %s\n[Interface]\nPrivateKey = %s\n", time.Now().Format(time.RFC3339), cleanWGLine(ifc.Comment), ifc.PrivateKey)
	if ifc.Address != "" {
		fmt.Fprintf(&b, "Address = %s\n", ifc.Address)
	}
	if ifc.ListenPort > 0 {
		fmt.Fprintf(&b, "ListenPort = %d\n", ifc.ListenPort)
	}
	if ifc.MTU > 0 {
		fmt.Fprintf(&b, "MTU = %d\n", ifc.MTU)
	}
	if ifc.Nat {
		outIf := ifc.NatIface
		if !reIface.MatchString(outIf) && outIf != "ppp0" {
			outIf = "eth0"
		}
		fmt.Fprintf(&b, "PostUp = sysctl -w net.ipv4.ip_forward=1 >/dev/null || true; nft delete table inet wg_%s 2>/dev/null || true; nft add table inet wg_%s; nft add chain inet wg_%s postrouting '{ type nat hook postrouting priority srcnat; policy accept; }'; nft add rule inet wg_%s postrouting meta nfproto ipv4 iifname \"%s\" oifname \"%s\" masquerade\n", ifc.Name, ifc.Name, ifc.Name, ifc.Name, ifc.Name, outIf)
		fmt.Fprintf(&b, "PostDown = nft delete table inet wg_%s || true\n", ifc.Name)
	}
	for _, p := range wg.Peers {
		if p.Interface != ifc.Name || p.Disabled || p.PublicKey == "" {
			continue
		}
		fmt.Fprintf(&b, "\n[Peer]\n# %s %s\nPublicKey = %s\n", cleanWGLine(p.Name), cleanWGLine(p.Comment), p.PublicKey)
		if p.PresharedKey != "" {
			fmt.Fprintf(&b, "PresharedKey = %s\n", p.PresharedKey)
		}
		if p.AllowedAddress != "" {
			fmt.Fprintf(&b, "AllowedIPs = %s\n", p.AllowedAddress)
		}
		if ep := peerEndpoint(p); ep != "" {
			fmt.Fprintf(&b, "Endpoint = %s\n", ep)
		}
		if p.PersistentKeepalive > 0 {
			fmt.Fprintf(&b, "PersistentKeepalive = %d\n", p.PersistentKeepalive)
		}
	}
	return b.String()
}

func peerEndpoint(p WGPeer) string {
	if p.EndpointAddress == "" || p.EndpointPort == 0 {
		return ""
	}
	return net.JoinHostPort(p.EndpointAddress, strconv.Itoa(p.EndpointPort))
}

func wgSave(ifname string) error {
	if err := saveJSON("wireguard.json", wg); err != nil {
		return err
	}
	for _, i := range wg.Interfaces {
		if ifname == "" || i.Name == ifname {
			if err := writeSys("/etc/wireguard/"+i.Name+".conf", wgConfText(i), 0o600); err != nil {
				return err
			}
		}
	}
	return nil
}

func findIface(name string) *WGIface {
	for i := range wg.Interfaces {
		if wg.Interfaces[i].Name == name {
			return &wg.Interfaces[i]
		}
	}
	return nil
}

func findPeer(id string) *WGPeer {
	for i := range wg.Peers {
		if wg.Peers[i].ID == id {
			return &wg.Peers[i]
		}
	}
	return nil
}

// ---------------------------------------------------------------- estado en vivo (wg show all dump)

type wgLiveIf struct {
	Running    bool   `json:"running"`
	PublicKey  string `json:"publicKey"`
	ListenPort int    `json:"listenPort"`
}

type wgLivePeer struct {
	Endpoint  string `json:"endpoint"`
	Handshake int64  `json:"handshake"`
	Rx        uint64 `json:"rx"`
	Tx        uint64 `json:"tx"`
	Allowed   string `json:"allowed"`
}

func wgDump() (map[string]wgLiveIf, map[string]wgLivePeer) {
	ifs := map[string]wgLiveIf{}
	peers := map[string]wgLivePeer{}
	var out string
	if mock {
		out = mockWGDump()
	} else {
		out, _ = run("wg", "show", "all", "dump")
	}
	for _, l := range strings.Split(out, "\n") {
		f := strings.Split(l, "\t")
		switch len(f) {
		case 5: // interfaz: if priv pub port fwmark
			port, _ := strconv.Atoi(f[3])
			ifs[f[0]] = wgLiveIf{Running: true, PublicKey: f[2], ListenPort: port}
		case 9: // peer: if pub psk endpoint allowed handshake rx tx keepalive
			hs, _ := strconv.ParseInt(f[5], 10, 64)
			rx, _ := strconv.ParseUint(f[6], 10, 64)
			tx, _ := strconv.ParseUint(f[7], 10, 64)
			ep := f[3]
			if ep == "(none)" {
				ep = ""
			}
			peers[f[0]+"|"+f[1]] = wgLivePeer{Endpoint: ep, Handshake: hs, Rx: rx, Tx: tx, Allowed: f[4]}
		}
	}
	return ifs, peers
}

func ifaceRunning(name string) bool {
	if mock {
		i := findIface(name)
		return i != nil && !i.Disabled
	}
	_, err := run("wg", "show", name, "public-key")
	return err == nil
}

func getWG(r *http.Request) (any, error) {
	wgMu.Lock()
	defer wgMu.Unlock()
	wgLoad()
	// Redactar claves privadas y PSK en la vista de tabla (solo se descargan en /api/wg/client)
	pubIfs := make([]WGIface, len(wg.Interfaces))
	for i, ifc := range wg.Interfaces {
		ifc.HasPrivateKey = ifc.PrivateKey != ""
		ifc.PrivateKey = ""
		pubIfs[i] = ifc
	}
	pubPeers := make([]WGPeer, len(wg.Peers))
	for i, p := range wg.Peers {
		p.HasPsk = p.PresharedKey != ""
		p.HasClientKey = p.ClientPrivateKey != ""
		p.PresharedKey = ""
		p.ClientPrivateKey = ""
		pubPeers[i] = p
	}
	return H{"interfaces": pubIfs, "peers": pubPeers, "hostIPs": hostIPv4s()}, nil
}

func getWGLive(r *http.Request) (any, error) {
	wgMu.Lock()
	defer wgMu.Unlock()
	wgLoad()
	ifs, peers := wgDump()
	pp := map[string]wgLivePeer{}
	for _, p := range wg.Peers {
		if lp, ok := peers[p.Interface+"|"+p.PublicKey]; ok {
			pp[p.ID] = lp
		}
	}
	return H{"interfaces": ifs, "peers": pp, "now": time.Now().Unix()}, nil
}

func hostIPv4s() []string {
	var out []string
	for _, a := range ifAddrs() {
		for _, ad := range a.Addrs {
			if ip, _, err := net.ParseCIDR(ad); err == nil && ip.To4() != nil {
				out = append(out, ip.String())
			}
		}
	}
	return out
}

// ---------------------------------------------------------------- aplicar en caliente

func wgUp(name string) error {
	_, err := run("systemctl", "enable", "--now", "wg-quick@"+name)
	return err
}

func wgDown(name string) error {
	_, err := run("systemctl", "disable", "--now", "wg-quick@"+name)
	return err
}

func cidrs(s string) []string {
	var out []string
	for _, c := range strings.Split(s, ",") {
		c = strings.TrimSpace(c)
		if c != "" {
			out = append(out, c)
		}
	}
	return out
}

func validCIDRList(s string) error {
	if strings.ContainsAny(s, "\r\n") {
		return bad("caracteres de salto de linea no permitidos en direcciones")
	}
	for _, c := range cidrs(s) {
		if _, _, err := net.ParseCIDR(c); err != nil {
			return bad("direccion invalida: %s (usa formato CIDR, p.ej. 10.10.0.2/32)", c)
		}
	}
	return nil
}

// wgApplyPeer: wg set <if> peer <pub> ... + rutas para Allowed Addresses
func wgApplyPeer(p WGPeer) error {
	if !ifaceRunning(p.Interface) {
		return nil
	}
	if p.Disabled {
		return wgRemovePeer(p)
	}
	args := []string{"set", p.Interface, "peer", p.PublicKey}
	stdin := ""
	if p.PresharedKey != "" {
		args = append(args, "preshared-key", "/dev/stdin")
		stdin = p.PresharedKey + "\n"
	} else {
		args = append(args, "preshared-key", "/dev/null")
	}
	if ep := peerEndpoint(p); ep != "" {
		args = append(args, "endpoint", ep)
	}
	args = append(args, "persistent-keepalive", strconv.Itoa(p.PersistentKeepalive))
	args = append(args, "allowed-ips", strings.Join(cidrs(p.AllowedAddress), ","))
	if _, err := runIn(stdin, "wg", args...); err != nil {
		return err
	}
	for _, c := range cidrs(p.AllowedAddress) {
		if strings.HasSuffix(c, "/0") {
			continue // no secuestrar la ruta por defecto en caliente
		}
		fam := "-4"
		if strings.Contains(c, ":") {
			fam = "-6"
		}
		run("ip", fam, "route", "replace", c, "dev", p.Interface)
	}
	return nil
}

func wgRemovePeer(p WGPeer) error {
	if !ifaceRunning(p.Interface) || p.PublicKey == "" {
		return nil
	}
	_, err := run("wg", "set", p.Interface, "peer", p.PublicKey, "remove")
	for _, c := range cidrs(p.AllowedAddress) {
		if !strings.HasSuffix(c, "/0") {
			fam := "-4"
			if strings.Contains(c, ":") {
				fam = "-6"
			}
			run("ip", fam, "route", "del", c, "dev", p.Interface)
		}
	}
	return err
}

func wgApplyIface(old, ifc WGIface) error {
	if ifc.Disabled {
		return wgDown(ifc.Name)
	}
	if old.Name == "" || old.Disabled || !ifaceRunning(ifc.Name) {
		return wgUp(ifc.Name)
	}
	// Si cambia la configuración NAT (PostUp/PostDown), limpiar tabla previa y reiniciar wg-quick
	if ifc.Nat != old.Nat || ifc.NatIface != old.NatIface {
		_ = wgDown(ifc.Name)
		if !mock {
			_, _ = run("nft", "delete", "table", "inet", "wg_"+ifc.Name)
		}
		return wgUp(ifc.Name)
	}
	// en caliente
	args := []string{"set", ifc.Name, "private-key", "/dev/stdin"}
	if ifc.ListenPort > 0 {
		args = append(args, "listen-port", strconv.Itoa(ifc.ListenPort))
	}
	if _, err := runIn(ifc.PrivateKey+"\n", "wg", args...); err != nil {
		return err
	}
	if ifc.MTU > 0 && ifc.MTU != old.MTU {
		run("ip", "link", "set", "dev", ifc.Name, "mtu", strconv.Itoa(ifc.MTU))
	}
	if ifc.Address != old.Address {
		run("ip", "addr", "flush", "dev", ifc.Name)
		for _, a := range cidrs(ifc.Address) {
			run("ip", "addr", "add", a, "dev", ifc.Name)
		}
	}
	return nil
}

// ---------------------------------------------------------------- handlers

var (
	reWGName = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_-]{0,14}$`)
	reWGHost = regexp.MustCompile(`^[a-zA-Z0-9._-]{1,128}$`)
)

func validWGEndpointHost(h string) bool {
	if h == "" {
		return true
	}
	if strings.ContainsAny(h, "\r\n") {
		return false
	}
	if net.ParseIP(h) != nil {
		return true
	}
	return reWGHost.MatchString(h) && !strings.HasPrefix(h, "-")
}

func validWGDNSList(s string) error {
	if strings.ContainsAny(s, "\r\n") {
		return bad("caracteres de salto de linea no permitidos en DNS")
	}
	for _, tok := range cidrs(s) {
		if net.ParseIP(tok) == nil {
			return bad("DNS cliente invalido: %s", tok)
		}
	}
	return nil
}

func postWGIface(r *http.Request) (any, error) {
	defer invalidateHomeCache()
	var req struct {
		Orig string `json:"orig"`
		WGIface
	}
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	wgMu.Lock()
	defer wgMu.Unlock()
	wgLoad()
	ifc := req.WGIface
	ifc.Comment = cleanWGLine(ifc.Comment)
	if !reWGName.MatchString(ifc.Name) {
		return nil, bad("nombre invalido (empieza por letra, max. 15 caracteres: letras, numeros, _ -)")
	}
	if ifc.NatIface != "" && !reIface.MatchString(ifc.NatIface) && ifc.NatIface != "ppp0" {
		return nil, bad("interfaz NAT invalida")
	}
	if ifc.ListenPort < 0 || ifc.ListenPort > 65535 {
		return nil, bad("puerto invalido")
	}
	if ifc.MTU != 0 && (ifc.MTU < 1280 || ifc.MTU > 9000) {
		return nil, bad("MTU invalido (1280-9000)")
	}
	if err := validCIDRList(ifc.Address); err != nil {
		return nil, err
	}
	ifc.Address = strings.Join(cidrs(ifc.Address), ", ")
	var old WGIface
	if req.Orig == "" {
		if findIface(ifc.Name) != nil {
			return nil, bad("ya existe la interfaz %s", ifc.Name)
		}
		if ifc.PrivateKey == "" {
			ifc.PrivateKey, _ = wgGenKey()
		}
		pub, err := wgPub(ifc.PrivateKey)
		if err != nil {
			return nil, err
		}
		ifc.PublicKey = pub
		if ifc.ListenPort == 0 {
			ifc.ListenPort = 13231 // como RouterOS
		}
		wg.Interfaces = append(wg.Interfaces, ifc)
	} else {
		p := findIface(req.Orig)
		if p == nil {
			return nil, bad("interfaz no encontrada")
		}
		if req.Orig != ifc.Name {
			return nil, bad("no se puede renombrar una interfaz; crea una nueva")
		}
		old = *p
		if ifc.PrivateKey == "" {
			ifc.PrivateKey = old.PrivateKey
		}
		pub, err := wgPub(ifc.PrivateKey)
		if err != nil {
			return nil, err
		}
		ifc.PublicKey = pub
		ifc.Disabled = old.Disabled
		// Bajar la interfaz antes de sobreescribir el .conf si cambia NAT para ejecutar PostDown anterior
		if !old.Disabled && (ifc.Nat != old.Nat || ifc.NatIface != old.NatIface) {
			_ = wgDown(ifc.Name)
		}
		*p = ifc
	}
	if err := wgSave(ifc.Name); err != nil {
		return nil, err
	}
	redacted := ifc
	redacted.HasPrivateKey = redacted.PrivateKey != ""
	redacted.PrivateKey = ""
	err := wgApplyIface(old, ifc)
	if err == nil {
		go refreshRouterNftIfEnabled()
	}
	return redacted, err
}

func postWGPeer(r *http.Request) (any, error) {
	var p WGPeer
	if err := readJSON(r, &p); err != nil {
		return nil, err
	}
	wgMu.Lock()
	defer wgMu.Unlock()
	wgLoad()
	p.Name = cleanWGLine(p.Name)
	p.Comment = cleanWGLine(p.Comment)
	p.EndpointAddress = strings.TrimSpace(p.EndpointAddress)
	p.ClientEndpoint = strings.TrimSpace(p.ClientEndpoint)
	if findIface(p.Interface) == nil {
		return nil, bad("interfaz inexistente: %s", p.Interface)
	}
	if !validKey(p.PublicKey) {
		return nil, bad("Public Key invalida (base64 de 32 bytes)")
	}
	if !validWGEndpointHost(p.EndpointAddress) || !validWGEndpointHost(p.ClientEndpoint) {
		return nil, bad("direccion de endpoint invalida")
	}
	if err := validWGDNSList(p.ClientDNS); err != nil {
		return nil, err
	}
	p.ClientDNS = strings.Join(cidrs(p.ClientDNS), ", ")
	if p.ClientAllowed != "" {
		if err := validCIDRList(p.ClientAllowed); err != nil {
			return nil, err
		}
		p.ClientAllowed = strings.Join(cidrs(p.ClientAllowed), ", ")
	}
	if p.ID != "" {
		if cur := findPeer(p.ID); cur != nil {
			if p.PresharedKey == "" {
				p.PresharedKey = cur.PresharedKey
			}
			if p.ClientPrivateKey == "" {
				p.ClientPrivateKey = cur.ClientPrivateKey
			}
		}
	}
	if p.PresharedKey != "" && !validKey(p.PresharedKey) {
		return nil, bad("Preshared Key invalida")
	}
	if err := validCIDRList(p.AllowedAddress); err != nil {
		return nil, err
	}
	p.AllowedAddress = strings.Join(cidrs(p.AllowedAddress), ", ")
	if p.ClientAddress != "" {
		if err := validCIDRList(p.ClientAddress); err != nil {
			return nil, err
		}
		p.ClientAddress = strings.Join(cidrs(p.ClientAddress), ", ")
	}
	if p.EndpointPort < 0 || p.EndpointPort > 65535 || p.PersistentKeepalive < 0 || p.PersistentKeepalive > 65535 {
		return nil, bad("puerto/keepalive fuera de rango")
	}
	if p.ClientPrivateKey != "" {
		if pub, err := wgPub(p.ClientPrivateKey); err != nil || pub != p.PublicKey {
			p.ClientPrivateKey = "" // ya no corresponde con la Public Key
		}
	}
	for _, o := range wg.Peers {
		if o.ID != p.ID && o.Interface == p.Interface && o.PublicKey == p.PublicKey {
			return nil, bad("ya existe un peer con esa Public Key en %s", p.Interface)
		}
	}
	if p.ID == "" {
		p.ID = newID()
		wg.Peers = append(wg.Peers, p)
	} else {
		cur := findPeer(p.ID)
		if cur == nil {
			return nil, bad("peer no encontrado")
		}
		old := *cur
		p.Disabled = old.Disabled
		if old.PublicKey != p.PublicKey || old.Interface != p.Interface {
			wgRemovePeer(old)
		}
		*cur = p
		if old.Interface != p.Interface {
			wgSave(old.Interface)
		}
	}
	if err := wgSave(p.Interface); err != nil {
		return nil, err
	}
	redacted := p
	redacted.HasPsk = redacted.PresharedKey != ""
	redacted.HasClientKey = redacted.ClientPrivateKey != ""
	redacted.PresharedKey = ""
	redacted.ClientPrivateKey = ""
	return redacted, wgApplyPeer(p)
}

// postWGAction: barra de herramientas [+] [-] [✓] [✗] [Comment]
func postWGAction(r *http.Request) (any, error) {
	defer invalidateHomeCache()
	var req struct {
		Kind    string   `json:"kind"` // iface | peer
		Action  string   `json:"action"` // remove | enable | disable | comment
		IDs     []string `json:"ids"` // nombres de interfaz o IDs de peer
		Comment string   `json:"comment"`
	}
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	wgMu.Lock()
	defer wgMu.Unlock()
	wgLoad()
	var errs []string
	changed := false
	for _, id := range req.IDs {
		var err error
		if req.Kind == "iface" {
			err = wgIfaceAction(id, req.Action, req.Comment)
		} else {
			err = wgPeerAction(id, req.Action, req.Comment)
		}
		if err != nil {
			errs = append(errs, id+": "+err.Error())
		} else {
			changed = true
		}
	}
	if req.Kind == "iface" && changed {
		go refreshRouterNftIfEnabled()
	}
	if len(errs) > 0 {
		return nil, fmt.Errorf("%s", strings.Join(errs, "; "))
	}
	return nil, nil
}

func wgIfaceAction(name, action, comment string) error {
	p := findIface(name)
	if p == nil {
		return bad("no existe")
	}
	switch action {
	case "comment":
		p.Comment = cleanWGLine(comment)
		return wgSave(name)
	case "enable", "disable":
		old := *p
		p.Disabled = action == "disable"
		if err := wgSave(name); err != nil {
			return err
		}
		return wgApplyIface(old, *p)
	case "remove":
		wgDown(name)
		var keep []WGPeer
		for _, pr := range wg.Peers {
			if pr.Interface != name {
				keep = append(keep, pr)
			}
		}
		wg.Peers = keep
		var ki []WGIface
		for _, i := range wg.Interfaces {
			if i.Name != name {
				ki = append(ki, i)
			}
		}
		wg.Interfaces = ki
		run("rm", "-f", sysPath("/etc/wireguard/"+name+".conf"))
		return saveJSON("wireguard.json", wg)
	}
	return bad("accion invalida")
}

func wgPeerAction(id, action, comment string) error {
	p := findPeer(id)
	if p == nil {
		return bad("no existe")
	}
	switch action {
	case "comment":
		p.Comment = cleanWGLine(comment)
		return wgSave(p.Interface)
	case "enable", "disable":
		p.Disabled = action == "disable"
		if err := wgSave(p.Interface); err != nil {
			return err
		}
		return wgApplyPeer(*p)
	case "remove":
		old := *p
		var keep []WGPeer
		for _, pr := range wg.Peers {
			if pr.ID != id {
				keep = append(keep, pr)
			}
		}
		wg.Peers = keep
		wgRemovePeer(old)
		return wgSave(old.Interface)
	}
	return bad("accion invalida")
}

func postWGGenKey(r *http.Request) (any, error) {
	priv, pub := wgGenKey()
	return H{"privateKey": priv, "publicKey": pub, "presharedKey": genPSK()}, nil
}

func postWGPubKey(r *http.Request) (any, error) {
	var req struct{ PrivateKey string }
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	pub, err := wgPub(req.PrivateKey)
	return H{"publicKey": pub}, err
}

// getWGClient: configuracion wg-quick para el cliente + QR PNG
func getWGClient(r *http.Request) (any, error) {
	wgMu.Lock()
	defer wgMu.Unlock()
	wgLoad()
	p := findPeer(r.URL.Query().Get("id"))
	if p == nil {
		return nil, bad("peer no encontrado")
	}
	ifc := findIface(p.Interface)
	if ifc == nil {
		return nil, bad("interfaz no encontrada")
	}
	priv := p.ClientPrivateKey
	if priv == "" {
		priv = "<CLAVE_PRIVADA_DEL_CLIENTE>"
	}
	addr := p.ClientAddress
	if addr == "" {
		addr = p.AllowedAddress
	}
	allowed := p.ClientAllowed
	if allowed == "" {
		allowed = "0.0.0.0/0, ::/0"
	}
	host := p.ClientEndpoint
	if host == "" {
		if ips := hostIPv4s(); len(ips) > 0 {
			host = ips[0]
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "[Interface]\n# %s (%s)\nPrivateKey = %s\nAddress = %s\n", cleanWGLine(p.Name), ifc.Name, priv, addr)
	if p.ClientDNS != "" {
		fmt.Fprintf(&b, "DNS = %s\n", p.ClientDNS)
	}
	if ifc.MTU > 0 {
		fmt.Fprintf(&b, "MTU = %d\n", ifc.MTU)
	}
	fmt.Fprintf(&b, "\n[Peer]\nPublicKey = %s\n", ifc.PublicKey)
	if p.PresharedKey != "" {
		fmt.Fprintf(&b, "PresharedKey = %s\n", p.PresharedKey)
	}
	fmt.Fprintf(&b, "Endpoint = %s\nAllowedIPs = %s\n", net.JoinHostPort(host, strconv.Itoa(ifc.ListenPort)), allowed)
	ka := p.PersistentKeepalive
	if ka == 0 {
		ka = 25
	}
	fmt.Fprintf(&b, "PersistentKeepalive = %d\n", ka)
	cfg := b.String()
	png, err := qrcode.Encode(cfg, qrcode.Medium, 320)
	if err != nil {
		return nil, err
	}
	return H{"config": cfg, "qr": "data:image/png;base64," + base64.StdEncoding.EncodeToString(png), "filename": ifc.Name + "-" + safeName(p.Name) + ".conf", "hasPrivate": p.ClientPrivateKey != ""}, nil
}

func safeName(s string) string {
	s = regexp.MustCompile(`[^a-zA-Z0-9_-]+`).ReplaceAllString(s, "_")
	if s == "" {
		return "peer"
	}
	return s
}

var _ = sort.Strings
