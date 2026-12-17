package main

// Descubrimiento en red local sin paquetes externos (Go puro):
//   - WS-Discovery (UDP 239.255.255.250:3702 + HTTP :5357) para aparecer en Red de Windows 10/11
//   - mDNS / DNS-SD (UDP 224.0.0.251:5353) para <hostname>.local, SMB (_smb._tcp) y Time Machine (_adisk._tcp)

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"net"
	"net/http"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type DiscoveryConfig struct {
	WSDD       bool `json:"wsdd"`
	MDNS       bool `json:"mdns"`
	SilentMode bool `json:"silentMode"`
}

var (
	discGen      atomic.Uint64
	discMu       sync.Mutex
	discCfg      DiscoveryConfig
	discLoaded   bool
	reMsgID      = regexp.MustCompile(`(?is)<(?:[a-z0-9_-]+:)?MessageID[^>]*>([^<]{1,128})</`)
	reProbeTag   = regexp.MustCompile(`(?is)<(?:[a-z0-9_-]+:)?Probe[\s>]`)
	reResolveTag = regexp.MustCompile(`(?is)<(?:[a-z0-9_-]+:)?Resolve[\s>]`)
)

func loadDiscoveryConfig() DiscoveryConfig {
	discMu.Lock()
	defer discMu.Unlock()
	if !discLoaded {
		discLoaded = true
		if err := loadJSON("discovery.json", &discCfg); err != nil {
			discCfg = DiscoveryConfig{WSDD: true, MDNS: true}
		}
	}
	return discCfg
}

func getDiscovery(r *http.Request) (any, error) {
	return loadDiscoveryConfig(), nil
}

func postDiscovery(r *http.Request) (any, error) {
	var req DiscoveryConfig
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	discMu.Lock()
	discLoaded = true
	discCfg = req
	err := saveJSON("discovery.json", req)
	discMu.Unlock()
	if err != nil {
		return nil, err
	}
	if !mock && req.WSDD && !req.SilentMode {
		go sendWSDDHello()
	}
	return H{"ok": true, "discovery": req}, nil
}

func ifaceFirstIPv4(ifc *net.Interface) net.IP {
	if ifc == nil || ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 {
		return nil
	}
	addrs, _ := ifc.Addrs()
	for _, a := range addrs {
		if ipn, ok := a.(*net.IPNet); ok {
			if v4 := ipn.IP.To4(); v4 != nil && !v4.IsLoopback() && !v4.IsLinkLocalUnicast() {
				return v4
			}
		}
	}
	return nil
}

func primaryLANIfaceAndIP() (*net.Interface, net.IP) {
	ifs, err := net.Interfaces()
	if err != nil {
		return nil, nil
	}
	var preferred []string
	if rc := loadRouterConf(); rc.Enabled && rc.LanIface != "" {
		preferred = append(preferred, rc.LanIface)
	}
	preferred = append(preferred, "br0", "bond0", "eth0", "eth1")
	for _, pname := range preferred {
		for i := range ifs {
			if ifs[i].Name == pname {
				if v4 := ifaceFirstIPv4(&ifs[i]); v4 != nil {
					return &ifs[i], v4
				}
			}
		}
	}
	for i := range ifs {
		ifc := &ifs[i]
		if strings.HasPrefix(ifc.Name, "wg") || strings.HasPrefix(ifc.Name, "docker") || strings.HasPrefix(ifc.Name, "sit") || strings.HasPrefix(ifc.Name, "ppp") {
			continue
		}
		if v4 := ifaceFirstIPv4(ifc); v4 != nil {
			return ifc, v4
		}
	}
	return nil, nil
}

func primaryLANIPv4() net.IP {
	_, ip := primaryLANIfaceAndIP()
	return ip
}

func nasUUID() string {
	seed := readFileTrim("/etc/machine-id")
	if seed == "" {
		seed = getHostname() + "-jeconas-rn104"
	}
	sum := sha256.Sum256([]byte("jeconas-wsdd:" + seed))
	sum[6] = (sum[6] & 0x0f) | 0x40
	sum[8] = (sum[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x", sum[0:4], sum[4:6], sum[6:8], sum[8:10], sum[10:16])
}

func notifyDiscoveryTopologyChanged() {
	discGen.Add(1)
}

func isPrivateOrLinkIP(ip net.IP) bool {
	if ip == nil {
		return false
	}
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast()
}

func startDiscoveryServices() {
	_ = loadDiscoveryConfig()
	if mock {
		return
	}
	go runWSDDServer()
	go runMDNSServer()
	go runJecoNASDiscoverUDP()
}

// ---------------------------------------------------------------- WS-Discovery (Windows Red)

func wsddMetadataXML(host, uuid, relatesTo string) string {
	var hEsc, uEsc, rEsc bytes.Buffer
	_ = xml.EscapeText(&hEsc, []byte(host))
	_ = xml.EscapeText(&uEsc, []byte(uuid))
	_ = xml.EscapeText(&rEsc, []byte(relatesTo))
	hs, us := hEsc.String(), uEsc.String()
	wsddMfr, wsddModel := "NETGEAR / JecoNAS", "ReadyNAS RN104"
	if platformName() == "pc" {
		wsddMfr, wsddModel = "JecoNAS", "JecoNAS x86-64"
	}
	var relHdr string
	if relatesTo != "" {
		relHdr = fmt.Sprintf("\n    <wsa:RelatesTo>%s</wsa:RelatesTo>", rEsc.String())
	}
	return fmt.Sprintf(`<?xml version="1.0" encoding="utf-8"?>
<soap:Envelope xmlns:soap="http://www.w3.org/2003/05/soap-envelope"
  xmlns:wsa="http://schemas.xmlsoap.org/ws/2004/08/addressing"
  xmlns:wsx="http://schemas.xmlsoap.org/ws/2004/09/mex"
  xmlns:wsdp="http://schemas.xmlsoap.org/ws/2006/02/devprof"
  xmlns:pnpx="http://schemas.microsoft.com/windows/pnpx/2005/10"
  xmlns:pub="http://schemas.microsoft.com/windows/pub/2005/07">
  <soap:Header>
    <wsa:Action>http://schemas.xmlsoap.org/ws/2004/09/transfer/GetResponse</wsa:Action>
    <wsa:To>http://schemas.xmlsoap.org/ws/2004/08/addressing/role/anonymous</wsa:To>%s
  </soap:Header>
  <soap:Body>
    <wsx:Metadata>
      <wsx:MetadataSection Dialect="http://schemas.xmlsoap.org/ws/2006/02/devprof/ThisDevice">
        <wsdp:ThisDevice>
          <wsdp:FriendlyName>JecoNAS (%s)</wsdp:FriendlyName>
          <wsdp:FirmwareVersion>%s</wsdp:FirmwareVersion>
        </wsdp:ThisDevice>
      </wsx:MetadataSection>
      <wsx:MetadataSection Dialect="http://schemas.xmlsoap.org/ws/2006/02/devprof/ThisModel">
        <wsdp:ThisModel>
          <wsdp:Manufacturer>%s</wsdp:Manufacturer>
          <wsdp:ModelName>%s</wsdp:ModelName>
        </wsdp:ThisModel>
      </wsx:MetadataSection>
      <wsx:MetadataSection Dialect="http://schemas.xmlsoap.org/ws/2006/02/devprof/Relationship">
        <wsdp:Relationship Type="http://schemas.xmlsoap.org/ws/2006/02/devprof/host">
          <wsdp:Host>
            <wsa:EndpointReference><wsa:Address>urn:uuid:%s</wsa:Address></wsa:EndpointReference>
            <wsdp:Types>pub:Computer</wsdp:Types>
            <wsdp:ServiceId>urn:uuid:%s</wsdp:ServiceId>
            <pub:Computer>%s/Workgroup:WORKGROUP</pub:Computer>
          </wsdp:Host>
        </wsdp:Relationship>
      </wsx:MetadataSection>
    </wsx:Metadata>
  </soap:Body>
</soap:Envelope>`, relHdr, hs, Version, wsddMfr, wsddModel, us, us, hs)
}

func wsddEnvelope(action, relatesTo, xaddr, uuid, bodyTag string) []byte {
	var aEsc, rEsc, xEsc, uEsc bytes.Buffer
	_ = xml.EscapeText(&aEsc, []byte(action))
	_ = xml.EscapeText(&rEsc, []byte(relatesTo))
	_ = xml.EscapeText(&xEsc, []byte(xaddr))
	_ = xml.EscapeText(&uEsc, []byte(uuid))
	var relHdr string
	if relatesTo != "" {
		relHdr = fmt.Sprintf(`<wsa:RelatesTo>%s</wsa:RelatesTo>`, rEsc.String())
	}
	msg := fmt.Sprintf(`<?xml version="1.0" encoding="utf-8"?>
<soap:Envelope xmlns:soap="http://www.w3.org/2003/05/soap-envelope"
  xmlns:wsa="http://schemas.xmlsoap.org/ws/2004/08/addressing"
  xmlns:wsd="http://schemas.xmlsoap.org/ws/2005/04/discovery"
  xmlns:wsdp="http://schemas.xmlsoap.org/ws/2006/02/devprof"
  xmlns:pub="http://schemas.microsoft.com/windows/pub/2005/07">
  <soap:Header>
    <wsa:Action>%s</wsa:Action>
    <wsa:MessageID>urn:uuid:%s</wsa:MessageID>
    <wsa:To>http://schemas.xmlsoap.org/ws/2004/08/addressing/role/anonymous</wsa:To>
    %s
  </soap:Header>
  <soap:Body>
    <%s>
      <wsa:EndpointReference><wsa:Address>urn:uuid:%s</wsa:Address></wsa:EndpointReference>
      <wsd:Types>wsdp:Device pub:Computer</wsd:Types>
      <wsd:XAddrs>%s</wsd:XAddrs>
      <wsd:MetadataVersion>1</wsd:MetadataVersion>
    </%s>
  </soap:Body>
</soap:Envelope>`, aEsc.String(), newID()+"-"+newID(), relHdr, bodyTag, uEsc.String(), xEsc.String(), bodyTag)
	return []byte(msg)
}

func sendWSDDHello() {
	cfg := loadDiscoveryConfig()
	if cfg.SilentMode || !cfg.WSDD {
		return
	}
	ip := primaryLANIPv4()
	if ip == nil {
		return
	}
	uuid := nasUUID()
	xaddr := fmt.Sprintf("http://%s:5357/%s", ip.String(), uuid)
	pkt := wsddEnvelope("http://schemas.xmlsoap.org/ws/2005/04/discovery/Hello", "", xaddr, uuid, "wsd:Hello")
	c, err := net.DialUDP("udp4", &net.UDPAddr{IP: ip, Port: 0}, &net.UDPAddr{IP: net.IPv4(239, 255, 255, 250), Port: 3702})
	if err != nil {
		return
	}
	defer c.Close()
	_, _ = c.Write(pkt)
}

func runWSDDServer() {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
			if rip := net.ParseIP(strings.Trim(host, "[]")); rip != nil && !isPrivateOrLinkIP(rip) {
				http.Error(w, "Forbidden", http.StatusForbidden)
				return
			}
		}
		cfg := loadDiscoveryConfig()
		if cfg.SilentMode || !cfg.WSDD {
			http.Error(w, "disabled", http.StatusNotFound)
			return
		}
		body, _ := io.ReadAll(io.LimitReader(r.Body, 64<<10))
		rel := ""
		if m := reMsgID.FindSubmatch(body); len(m) == 2 {
			rel = strings.TrimSpace(string(m[1]))
		}
		w.Header().Set("Content-Type", "application/soap+xml; charset=utf-8")
		_, _ = io.WriteString(w, wsddMetadataXML(getHostname(), nasUUID(), rel))
	})
	httpSrv := &http.Server{
		Addr:              ":5357",
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       10 * time.Second,
		MaxHeaderBytes:    1 << 15,
	}
	go func() {
		_ = httpSrv.ListenAndServe()
	}()

	maddr := &net.UDPAddr{IP: net.IPv4(239, 255, 255, 250), Port: 3702}
	var conn *net.UDPConn
	var boundIfc string
	var boundGen uint64
	openWSDD := func() {
		if conn != nil {
			_ = conn.Close()
			conn = nil
		}
		for {
			curGen := discGen.Load()
			if ifc, ip := primaryLANIfaceAndIP(); ifc != nil && ip != nil {
				if c, err := net.ListenMulticastUDP("udp4", ifc, maddr); err == nil {
					conn = c
					boundIfc = ifc.Name
					boundGen = curGen
					return
				}
			}
			time.Sleep(5 * time.Second)
		}
	}
	openWSDD()
	defer func() {
		if conn != nil {
			_ = conn.Close()
		}
	}()

	go func() {
		time.Sleep(2 * time.Second)
		sendWSDDHello()
	}()

	buf := make([]byte, 8192)
	wsWinStart := time.Now()
	wsWinCount := 0
	for {
		if discGen.Load() != boundGen {
			if ifc, ip := primaryLANIfaceAndIP(); ifc != nil && ip != nil && ifc.Name != boundIfc {
				openWSDD()
				go sendWSDDHello()
			} else {
				boundGen = discGen.Load()
			}
		}
		_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
		n, src, err := conn.ReadFromUDP(buf)
		if err != nil {
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				continue
			}
			time.Sleep(2 * time.Second)
			openWSDD()
			continue
		}
		cfg := loadDiscoveryConfig()
		if cfg.SilentMode || !cfg.WSDD || src == nil || !isPrivateOrLinkIP(src.IP) {
			continue
		}
		if time.Since(wsWinStart) > 5*time.Second {
			wsWinStart = time.Now()
			wsWinCount = 0
		}
		wsWinCount++
		if wsWinCount > 15 {
			continue
		}
		msg := string(buf[:n])
		isProbe := reProbeTag.MatchString(msg)
		isResolve := reResolveTag.MatchString(msg)
		if !isProbe && !isResolve {
			continue
		}
		ip := primaryLANIPv4()
		if ip == nil {
			continue
		}
		uuid := nasUUID()
		rel := ""
		if m := reMsgID.FindStringSubmatch(msg); len(m) == 2 {
			rel = strings.TrimSpace(m[1])
		}
		xaddr := fmt.Sprintf("http://%s:5357/%s", ip.String(), uuid)
		var resp []byte
		if isProbe {
			resp = wsddEnvelope("http://schemas.xmlsoap.org/ws/2005/04/discovery/ProbeMatches", rel, xaddr, uuid, "wsd:ProbeMatches><wsd:ProbeMatch")
			resp = bytes.Replace(resp, []byte("</wsd:ProbeMatches><wsd:ProbeMatch>"), []byte("</wsd:ProbeMatch></wsd:ProbeMatches>"), 1)
		} else {
			resp = wsddEnvelope("http://schemas.xmlsoap.org/ws/2005/04/discovery/ResolveMatches", rel, xaddr, uuid, "wsd:ResolveMatches><wsd:ResolveMatch")
			resp = bytes.Replace(resp, []byte("</wsd:ResolveMatches><wsd:ResolveMatch>"), []byte("</wsd:ResolveMatch></wsd:ResolveMatches>"), 1)
		}
		_, _ = conn.WriteToUDP(resp, src)
	}
}

// ---------------------------------------------------------------- mDNS / DNS-SD (.local + SMB + Time Machine)

func encodeDNSName(name string) []byte {
	var b bytes.Buffer
	for _, lbl := range strings.Split(strings.TrimSuffix(name, "."), ".") {
		if lbl == "" || len(lbl) > 63 {
			continue
		}
		b.WriteByte(byte(len(lbl)))
		b.WriteString(lbl)
	}
	b.WriteByte(0)
	return b.Bytes()
}

func decodeDNSName(pkt []byte, off int) (string, int, bool) {
	var labels []string
	cur := off
	jumped := false
	nextOff := off
	for steps := 0; steps < 64 && cur < len(pkt); steps++ {
		l := int(pkt[cur])
		if l == 0 {
			if !jumped {
				nextOff = cur + 1
			}
			return strings.Join(labels, "."), nextOff, true
		}
		if l&0xc0 == 0xc0 {
			if cur+1 >= len(pkt) {
				return "", 0, false
			}
			ptr := ((l & 0x3f) << 8) | int(pkt[cur+1])
			if !jumped {
				nextOff = cur + 2
			}
			cur = ptr
			jumped = true
			continue
		}
		cur++
		if cur+l > len(pkt) {
			return "", 0, false
		}
		labels = append(labels, string(pkt[cur:cur+l]))
		cur += l
	}
	return "", 0, false
}

func appendRR(buf *bytes.Buffer, name string, rtype, rclass uint16, ttl uint32, rdata []byte) {
	buf.Write(encodeDNSName(name))
	_ = binary.Write(buf, binary.BigEndian, rtype)
	_ = binary.Write(buf, binary.BigEndian, rclass)
	_ = binary.Write(buf, binary.BigEndian, ttl)
	_ = binary.Write(buf, binary.BigEndian, uint16(len(rdata)))
	buf.Write(rdata)
}

func encodeTXTRecord(strs []string) []byte {
	var b bytes.Buffer
	for _, s := range strs {
		if len(s) > 250 {
			s = s[:250]
		}
		b.WriteByte(byte(len(s)))
		b.WriteString(s)
	}
	return b.Bytes()
}

func encodeSRVRecord(port uint16, target string) []byte {
	var b bytes.Buffer
	_ = binary.Write(&b, binary.BigEndian, uint16(0))
	_ = binary.Write(&b, binary.BigEndian, uint16(0))
	_ = binary.Write(&b, binary.BigEndian, port)
	b.Write(encodeDNSName(target))
	return b.Bytes()
}

func timeMachineSharesList() []string {
	sharesMu.Lock()
	defer sharesMu.Unlock()
	loadShares()
	var tm []string
	for _, s := range shares {
		if s.SMB.Enabled && s.SMB.TimeMachine {
			tm = append(tm, s.Name)
		}
	}
	return tm
}

func runMDNSServer() {
	maddr := &net.UDPAddr{IP: net.IPv4(224, 0, 0, 251), Port: 5353}
	var conn *net.UDPConn
	var boundIfc string
	var boundGen uint64
	openMDNS := func() {
		if conn != nil {
			_ = conn.Close()
			conn = nil
		}
		for {
			curGen := discGen.Load()
			if ifc, ip := primaryLANIfaceAndIP(); ifc != nil && ip != nil {
				if c, err := net.ListenMulticastUDP("udp4", ifc, maddr); err == nil {
					conn = c
					boundIfc = ifc.Name
					boundGen = curGen
					return
				}
			}
			time.Sleep(5 * time.Second)
		}
	}
	openMDNS()
	defer func() {
		if conn != nil {
			_ = conn.Close()
		}
	}()

	buf := make([]byte, 4096)
	for {
		if discGen.Load() != boundGen {
			if ifc, ip := primaryLANIfaceAndIP(); ifc != nil && ip != nil && ifc.Name != boundIfc {
				openMDNS()
			} else {
				boundGen = discGen.Load()
			}
		}
		_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
		n, src, err := conn.ReadFromUDP(buf)
		if err != nil {
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				continue
			}
			time.Sleep(2 * time.Second)
			openMDNS()
			continue
		}
		cfg := loadDiscoveryConfig()
		if cfg.SilentMode || !cfg.MDNS || n < 12 || src == nil || !isPrivateOrLinkIP(src.IP) {
			continue
		}
		pkt := buf[:n]
		flags := binary.BigEndian.Uint16(pkt[2:4])
		if flags&0x8000 != 0 { // ignore responses
			continue
		}
		qdCount := int(binary.BigEndian.Uint16(pkt[4:6]))
		if qdCount == 0 || qdCount > 16 {
			continue
		}

		host := getHostname()
		hostFQDN := host + ".local"
		instSMB := host + "._smb._tcp.local"
		instHTTPS := host + "._https._tcp.local"
		instJN := host + "._jeconas._tcp.local"
		instAdisk := host + "._adisk._tcp.local"
		hostFQDNLow := strings.ToLower(hostFQDN)

		type mdnsQ struct {
			ql    string
			qtype uint16
		}
		var parsedQ []mdnsQ
		off := 12
		needTM := false
		for q := 0; q < qdCount && off < n; q++ {
			qname, next, ok := decodeDNSName(pkt, off)
			if !ok || next+4 > n {
				break
			}
			qtype := binary.BigEndian.Uint16(pkt[next : next+2])
			off = next + 4
			ql := strings.ToLower(qname)
			if ql == hostFQDNLow || ql == "_services._dns-sd._udp.local" || ql == "_smb._tcp.local" || ql == "_https._tcp.local" || ql == "_jeconas._tcp.local" || ql == "_adisk._tcp.local" {
				parsedQ = append(parsedQ, mdnsQ{ql: ql, qtype: qtype})
				if ql == "_services._dns-sd._udp.local" || ql == "_adisk._tcp.local" {
					needTM = true
				}
			}
		}
		if len(parsedQ) == 0 {
			continue
		}
		ip := primaryLANIPv4()
		if ip == nil {
			continue
		}
		var tmShares []string
		if needTM {
			tmShares = timeMachineSharesList()
		}
		pCfg := loadPanelPorts()

		var ans bytes.Buffer
		var ansCount uint16
		for _, pq := range parsedQ {
			ql, qtype := pq.ql, pq.qtype
			switch ql {
			case strings.ToLower(hostFQDN):
				if qtype == 1 || qtype == 255 {
					appendRR(&ans, hostFQDN, 1, 0x8001, 120, ip)
					ansCount++
				}
			case "_services._dns-sd._udp.local":
				if qtype == 12 || qtype == 255 {
					appendRR(&ans, "_services._dns-sd._udp.local", 12, 1, 120, encodeDNSName("_smb._tcp.local"))
					appendRR(&ans, "_services._dns-sd._udp.local", 12, 1, 120, encodeDNSName("_https._tcp.local"))
					appendRR(&ans, "_services._dns-sd._udp.local", 12, 1, 120, encodeDNSName("_jeconas._tcp.local"))
					ansCount += 3
					if len(tmShares) > 0 {
						appendRR(&ans, "_services._dns-sd._udp.local", 12, 1, 120, encodeDNSName("_adisk._tcp.local"))
						ansCount++
					}
				}
			case "_smb._tcp.local":
				if qtype == 12 || qtype == 255 {
					appendRR(&ans, "_smb._tcp.local", 12, 1, 120, encodeDNSName(instSMB))
					appendRR(&ans, instSMB, 33, 0x8001, 120, encodeSRVRecord(445, hostFQDN))
					appendRR(&ans, hostFQDN, 1, 0x8001, 120, ip)
					ansCount += 3
				}
			case "_https._tcp.local":
				if qtype == 12 || qtype == 255 {
					appendRR(&ans, "_https._tcp.local", 12, 1, 120, encodeDNSName(instHTTPS))
					appendRR(&ans, instHTTPS, 33, 0x8001, 120, encodeSRVRecord(uint16(pCfg.HTTPSPort), hostFQDN))
					appendRR(&ans, hostFQDN, 1, 0x8001, 120, ip)
					ansCount += 3
				}
			case "_jeconas._tcp.local":
				if qtype == 12 || qtype == 255 {
					appendRR(&ans, "_jeconas._tcp.local", 12, 1, 120, encodeDNSName(instJN))
					appendRR(&ans, instJN, 33, 0x8001, 120, encodeSRVRecord(uint16(pCfg.HTTPSPort), hostFQDN))
					appendRR(&ans, instJN, 16, 0x8001, 120, encodeTXTRecord([]string{
						"ver=" + fullVersion(),
						"model=" + model(),
						"platform=" + platformName(),
						"arch=" + runtime.GOARCH,
					}))
					appendRR(&ans, hostFQDN, 1, 0x8001, 120, ip)
					ansCount += 4
				}
			case "_adisk._tcp.local":
				if len(tmShares) > 0 && (qtype == 12 || qtype == 255) {
					txts := []string{"sys=waMa=0,adVF=0x100"}
					for idx, sh := range tmShares {
						txts = append(txts, fmt.Sprintf("dk%d=adVN=%s,adVF=0x82", idx, sh))
					}
					appendRR(&ans, "_adisk._tcp.local", 12, 1, 120, encodeDNSName(instAdisk))
					appendRR(&ans, instAdisk, 33, 0x8001, 120, encodeSRVRecord(445, hostFQDN))
					appendRR(&ans, instAdisk, 16, 0x8001, 120, encodeTXTRecord(txts))
					appendRR(&ans, hostFQDN, 1, 0x8001, 120, ip)
					ansCount += 4
				}
			}
		}
		if ansCount > 0 {
			var resp bytes.Buffer
			_ = binary.Write(&resp, binary.BigEndian, uint16(0))
			_ = binary.Write(&resp, binary.BigEndian, uint16(0x8400))
			_ = binary.Write(&resp, binary.BigEndian, uint16(0))
			_ = binary.Write(&resp, binary.BigEndian, ansCount)
			_ = binary.Write(&resp, binary.BigEndian, uint16(0))
			_ = binary.Write(&resp, binary.BigEndian, uint16(0))
			resp.Write(ans.Bytes())
			_, _ = conn.WriteToUDP(resp.Bytes(), maddr)
		}
	}
}


// ---------------------------------------------------------------- JecoNAS Finder Beacon (UDP 57750)

func buildDiscoveryBeaconJSON() ([]byte, error) {
	ifc, ip := primaryLANIfaceAndIP()
	ipStr := ""
	macStr := ""
	if ip != nil {
		ipStr = ip.String()
	}
	if ifc != nil && len(ifc.HardwareAddr) > 0 {
		macStr = ifc.HardwareAddr.String()
	}
	pCfg := loadPanelPorts()
	authMu.Lock()
	uninitialized := auth.MustChange && !auth.SetupDone
	authMu.Unlock()
	status := "Listo"
	if uninitialized {
		status = "Sin inicializar"
	}
	payload := map[string]any{
		"product":     "JecoNAS",
		"version":     Version,
		"fullVersion": fullVersion(),
		"hostname":    getHostname(),
		"model":       model(),
		"platform":    platformName(),
		"arch":        runtime.GOARCH,
		"ip":          ipStr,
		"mac":         macStr,
		"httpPort":    pCfg.HTTPPort,
		"httpsPort":   pCfg.HTTPSPort,
		"mode":        "panel",
		"status":      status,
	}
	return json.Marshal(payload)
}

func runJecoNASDiscoverUDP() {
	for {
		pc, err := net.ListenPacket("udp4", ":57750")
		if err != nil {
			time.Sleep(5 * time.Second)
			continue
		}
		uc := pc.(*net.UDPConn)
		buf := make([]byte, 512)
		for {
			n, src, rerr := uc.ReadFromUDP(buf)
			if rerr != nil {
				break
			}
			if n < 16 || src == nil || !isPrivateOrLinkIP(src.IP) {
				continue
			}
			if loadDiscoveryConfig().SilentMode {
				continue
			}
			if strings.HasPrefix(string(buf[:n]), "JECONAS_DISCOVER") {
				if resp, jerr := buildDiscoveryBeaconJSON(); jerr == nil {
					_, _ = uc.WriteToUDP(resp, src)
				}
			}
		}
		_ = uc.Close()
		time.Sleep(2 * time.Second)
	}
}
