package finderlib

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	DiscoverPort = 57750
	MdnsPort     = 5353
)

type NASDevice struct {
	Product     string `json:"product"`
	Version     string `json:"version"`
	FullVersion string `json:"fullVersion"`
	Hostname    string `json:"hostname"`
	Model       string `json:"model"`
	Platform    string `json:"platform"`
	Arch        string `json:"arch"`
	IP          string `json:"ip"`
	MAC         string `json:"mac"`
	HTTPPort    int    `json:"httpPort"`
	HTTPSPort   int    `json:"httpsPort"`
	Mode            string `json:"mode"`   // panel | installer
	Status          string `json:"status"` // Listo | Sin inicializar | Disco sin SO (Instalador) | ...
	Via             string `json:"via"`    // udp | mdns
	LatestAvailable string `json:"latestAvailable,omitempty"`
	UpdateAvailable bool   `json:"updateAvailable,omitempty"`
}

var RePingTime = regexp.MustCompile(`(?i)(?:tiempo|time)\s*([=<])\s*(\d+(?:[.,]\d+)?)\s*ms`)

func IsValidPrivateIPv4(s string) (net.IP, bool) {
	ip := net.ParseIP(strings.TrimSpace(s))
	if ip == nil {
		return nil, false
	}
	v4 := ip.To4()
	if v4 == nil || v4.IsLoopback() || v4.IsUnspecified() || v4.IsMulticast() {
		return nil, false
	}
	return v4, v4.IsPrivate() || v4.IsLinkLocalUnicast()
}

func LANBroadcastTargets() []string {
	seen := map[string]bool{"255.255.255.255": true}
	out := []string{"255.255.255.255"}
	ifaces, err := net.Interfaces()
	if err != nil {
		return out
	}
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 || ifc.Flags&net.FlagPointToPoint != 0 {
			continue
		}
		addrs, err := ifc.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			ipn, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			v4 := ipn.IP.To4()
			if v4 == nil || v4.IsLoopback() || len(ipn.Mask) != 4 {
				continue
			}
			ones, bits := ipn.Mask.Size()
			if bits != 32 || ones >= 31 {
				continue
			}
			bcast := make(net.IP, 4)
			for i := 0; i < 4; i++ {
				bcast[i] = v4[i] | ^ipn.Mask[i]
			}
			bs := bcast.String()
			if !seen[bs] {
				seen[bs] = true
				out = append(out, bs)
			}
		}
	}
	return out
}

func EncodeMDNSQuery(name string, qtype uint16) []byte {
	var b bytes.Buffer
	_ = binary.Write(&b, binary.BigEndian, uint16(0))
	_ = binary.Write(&b, binary.BigEndian, uint16(0))
	_ = binary.Write(&b, binary.BigEndian, uint16(1))
	_ = binary.Write(&b, binary.BigEndian, uint16(0))
	_ = binary.Write(&b, binary.BigEndian, uint16(0))
	_ = binary.Write(&b, binary.BigEndian, uint16(0))
	for _, lbl := range strings.Split(strings.TrimSuffix(name, "."), ".") {
		if len(lbl) == 0 || len(lbl) > 63 {
			continue
		}
		b.WriteByte(byte(len(lbl)))
		b.WriteString(lbl)
	}
	b.WriteByte(0)
	_ = binary.Write(&b, binary.BigEndian, qtype)
	_ = binary.Write(&b, binary.BigEndian, uint16(1))
	return b.Bytes()
}

func DecodeDNSName(pkt []byte, off int) (string, int, bool) {
	var labels []string
	visited := 0
	origNext := 0
	jumped := false
	for off < len(pkt) && visited < 64 {
		visited++
		l := int(pkt[off])
		if l == 0 {
			if !jumped {
				origNext = off + 1
			}
			return strings.Join(labels, "."), origNext, true
		}
		if l&0xC0 == 0xC0 {
			if off+1 >= len(pkt) {
				return "", 0, false
			}
			ptr := int(binary.BigEndian.Uint16(pkt[off:off+2]) & 0x3FFF)
			if !jumped {
				origNext = off + 2
				jumped = true
			}
			off = ptr
			continue
		}
		off++
		if off+l > len(pkt) {
			return "", 0, false
		}
		labels = append(labels, string(pkt[off:off+l]))
		off += l
	}
	return "", 0, false
}

func ParseMDNSResponse(pkt []byte, srcIP string) *NASDevice {
	if len(pkt) < 12 {
		return nil
	}
	flags := binary.BigEndian.Uint16(pkt[2:4])
	if flags&0x8000 == 0 {
		return nil
	}
	qd := int(binary.BigEndian.Uint16(pkt[4:6]))
	an := int(binary.BigEndian.Uint16(pkt[6:8]))
	ar := int(binary.BigEndian.Uint16(pkt[10:12]))
	off := 12
	for i := 0; i < qd && off < len(pkt); i++ {
		_, next, ok := DecodeDNSName(pkt, off)
		if !ok || next+4 > len(pkt) {
			return nil
		}
		off = next + 4
	}
	var dev NASDevice
	matched := false
	totalRR := an + int(binary.BigEndian.Uint16(pkt[8:10])) + ar
	for i := 0; i < totalRR && off < len(pkt); i++ {
		name, next, ok := DecodeDNSName(pkt, off)
		if !ok || next+10 > len(pkt) {
			break
		}
		rtype := binary.BigEndian.Uint16(pkt[next : next+2])
		rdlen := int(binary.BigEndian.Uint16(pkt[next+8 : next+10]))
		rdataOff := next + 10
		if rdataOff+rdlen > len(pkt) {
			break
		}
		rdata := pkt[rdataOff : rdataOff+rdlen]
		off = rdataOff + rdlen
		nl := strings.ToLower(name)
		if strings.Contains(nl, "_jeconas._tcp") {
			matched = true
			if rtype == 12 {
				if inst, _, ok := DecodeDNSName(pkt, rdataOff); ok {
					parts := strings.SplitN(inst, ".", 2)
					if parts[0] != "" {
						dev.Hostname = parts[0]
					}
				}
			} else if rtype == 33 && len(rdata) >= 6 {
				port := int(binary.BigEndian.Uint16(rdata[4:6]))
				if port == 80 {
					dev.HTTPPort = 80
				} else {
					dev.HTTPSPort = port
				}
			} else if rtype == 16 {
				p := 0
				for p < len(rdata) {
					l := int(rdata[p])
					p++
					if p+l > len(rdata) {
						break
					}
					kv := string(rdata[p : p+l])
					p += l
					if k, v, ok := strings.Cut(kv, "="); ok {
						switch k {
						case "ver":
							dev.FullVersion = v
						case "model":
							dev.Model = v
						case "platform":
							dev.Platform = v
						case "arch":
							dev.Arch = v
						}
					}
				}
			}
		} else if rtype == 1 && len(rdata) == 4 && matched {
			dev.IP = net.IP(rdata).String()
		}
	}
	if !matched {
		return nil
	}
	if dev.IP == "" {
		dev.IP = srcIP
	}
	if _, ok := IsValidPrivateIPv4(dev.IP); !ok {
		return nil
	}
	if dev.Product == "" {
		dev.Product = "JecoNAS"
	}
	if dev.HTTPSPort == 0 && dev.HTTPPort == 0 {
		dev.HTTPSPort = 443
	}
	if dev.Mode == "" {
		dev.Mode = "panel"
	}
	if dev.Status == "" {
		dev.Status = "Listo (mDNS)"
	}
	dev.Via = "mdns"
	return &dev
}

func DiscoverAll(timeout time.Duration) []NASDevice {
	var mu sync.Mutex
	byKey := map[string]NASDevice{}
	upsert := func(d NASDevice) {
		if _, ok := IsValidPrivateIPv4(d.IP); !ok {
			return
		}
		key := d.MAC
		if key == "" || key == "00:00:00:00:00:00" {
			key = d.IP
		}
		mu.Lock()
		prev, exists := byKey[key]
		if !exists || (prev.Via == "mdns" && d.Via == "udp") {
			byKey[key] = d
		}
		mu.Unlock()
	}

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		pc, err := net.ListenPacket("udp4", ":0")
		if err != nil {
			return
		}
		defer pc.Close()
		uc := pc.(*net.UDPConn)
		payload := []byte("JECONAS_DISCOVER\n")
		for _, target := range LANBroadcastTargets() {
			_, _ = uc.WriteToUDP(payload, &net.UDPAddr{IP: net.ParseIP(target), Port: DiscoverPort})
		}
		time.AfterFunc(80*time.Millisecond, func() {
			for _, target := range LANBroadcastTargets() {
				_, _ = uc.WriteToUDP(payload, &net.UDPAddr{IP: net.ParseIP(target), Port: DiscoverPort})
			}
		})
		_ = uc.SetReadDeadline(time.Now().Add(timeout))
		buf := make([]byte, 2048)
		for {
			n, src, err := uc.ReadFromUDP(buf)
			if err != nil {
				break
			}
			var d NASDevice
			if json.Unmarshal(buf[:n], &d) == nil && d.Product == "JecoNAS" {
				if d.IP == "" && src != nil {
					d.IP = src.IP.String()
				}
				d.Via = "udp"
				upsert(d)
			}
		}
	}()

	wg.Add(1)
	go func() {
		defer wg.Done()
		pc, err := net.ListenPacket("udp4", ":0")
		if err != nil {
			return
		}
		defer pc.Close()
		uc := pc.(*net.UDPConn)
		q := EncodeMDNSQuery("_jeconas._tcp.local", 12)
		maddr := &net.UDPAddr{IP: net.IPv4(224, 0, 0, 251), Port: MdnsPort}
		_, _ = uc.WriteToUDP(q, maddr)
		_ = uc.SetReadDeadline(time.Now().Add(timeout))
		buf := make([]byte, 4096)
		for {
			n, src, err := uc.ReadFromUDP(buf)
			if err != nil {
				break
			}
			srcIP := ""
			if src != nil {
				srcIP = src.IP.String()
			}
			if d := ParseMDNSResponse(buf[:n], srcIP); d != nil {
				upsert(*d)
			}
		}
	}()

	wg.Wait()
	out := make([]NASDevice, 0, len(byKey))
	for _, d := range byKey {
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Hostname != out[j].Hostname {
			return out[i].Hostname < out[j].Hostname
		}
		return out[i].IP < out[j].IP
	})
	return out
}

func PingHostOnce(ip string) (bool, int) {
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		pingExe := "ping.exe"
		if sr := strings.TrimSpace(os.Getenv("SystemRoot")); sr != "" {
			pingExe = filepath.Join(sr, "System32", "ping.exe")
		}
		cmd = hiddenCommand(pingExe, "-n", "1", "-w", "900", ip)
	} else {
		cmd = hiddenCommand("ping", "-c", "1", "-W", "1", ip)
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return false, -1
	}
	if m := RePingTime.FindStringSubmatch(string(out)); len(m) == 3 {
		if m[1] == "<" {
			return true, 0
		}
		valStr := strings.ReplaceAll(m[2], ",", ".")
		if f, err := strconv.ParseFloat(valStr, 64); err == nil {
			ms := int(f + 0.5)
			if ms < 1 && f > 0 {
				ms = 1
			}
			return true, ms
		}
	}
	return true, 0
}

func ProbeTCPPort(ip string, port int) bool {
	if port < 1 || port > 65535 {
		return false
	}
	c, err := net.DialTimeout("tcp", net.JoinHostPort(ip, strconv.Itoa(port)), 700*time.Millisecond)
	if err != nil {
		return false
	}
	_ = c.Close()
	return true
}

var (
	ghLatestMu      sync.Mutex
	ghLatestTag     string
	ghLatestChecked time.Time
	ghLatestURL     = "https://api.github.com/repos/Jecocha/JecoNAS/releases/latest"
)

func parseSemVerTriple(v string) ([3]int, bool) {
	var out [3]int
	s := strings.TrimSpace(strings.TrimPrefix(strings.ToLower(v), "v"))
	if i := strings.IndexAny(s, "+-"); i >= 0 {
		s = s[:i]
	}
	parts := strings.Split(s, ".")
	if len(parts) < 2 || len(parts) > 3 {
		return out, false
	}
	for i := 0; i < len(parts); i++ {
		n, err := strconv.Atoi(parts[i])
		if err != nil || n < 0 {
			return out, false
		}
		out[i] = n
	}
	return out, true
}

// CompareSemVer devuelve -1 si a < b, 0 si a == b y 1 si a > b.
func CompareSemVer(a, b string) int {
	va, oka := parseSemVerTriple(a)
	vb, okb := parseSemVerTriple(b)
	if !oka || !okb {
		return 0
	}
	for i := 0; i < 3; i++ {
		if va[i] < vb[i] {
			return -1
		}
		if va[i] > vb[i] {
			return 1
		}
	}
	return 0
}

// LatestGitHubVersion consulta con caché (30 min) la última release publicada de JecoNAS OS en GitHub.
func LatestGitHubVersion() string {
	return LatestGitHubVersionForce(false)
}

// LatestGitHubVersionForce consulta la última release en GitHub; si force es true ignora la caché de 30 min.
func LatestGitHubVersionForce(force bool) string {
	ghLatestMu.Lock()
	if !force && !ghLatestChecked.IsZero() && time.Since(ghLatestChecked) < 30*time.Minute {
		v := ghLatestTag
		ghLatestMu.Unlock()
		return v
	}
	url := ghLatestURL
	ghLatestMu.Unlock()

	cli := &http.Client{Timeout: 3500 * time.Millisecond}
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return ""
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "JecoNAS-Finder/2.1.0")
	resp, err := cli.Do(req)
	var tag string
	if err == nil {
		defer resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			var rel struct {
				TagName    string `json:"tag_name"`
				Draft      bool   `json:"draft"`
				Prerelease bool   `json:"prerelease"`
			}
			if json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&rel) == nil && !rel.Draft && !rel.Prerelease {
				clean := strings.TrimPrefix(strings.TrimSpace(rel.TagName), "v")
				if _, ok := parseSemVerTriple(clean); ok {
					tag = clean
				}
			}
		}
	}
	ghLatestMu.Lock()
	if tag != "" {
		ghLatestTag = tag
		ghLatestChecked = time.Now()
	} else if !force {
		ghLatestChecked = time.Now()
	}
	v := ghLatestTag
	ghLatestMu.Unlock()
	return v
}

// AnnotateLatestVersion marca los dispositivos cuyo firmware está por debajo de la última release.
func AnnotateLatestVersion(devs []NASDevice) {
	AnnotateLatestVersionForce(devs, false)
}

// AnnotateLatestVersionForce marca los dispositivos usando la última release (forzando refresco si force es true).
func AnnotateLatestVersionForce(devs []NASDevice, force bool) {
	latest := LatestGitHubVersionForce(force)
	if latest == "" {
		return
	}
	AnnotateWithLatestVersion(devs, latest)
}

// AnnotateWithLatestVersion aplica el marcado de actualización usando una versión objetivo concreta.
func AnnotateWithLatestVersion(devs []NASDevice, latest string) {
	latest = strings.TrimPrefix(strings.TrimSpace(latest), "v")
	if latest == "" {
		return
	}
	for i := range devs {
		cur := devs[i].Version
		if cur == "" {
			cur = devs[i].FullVersion
		}
		if CompareSemVer(cur, latest) < 0 {
			devs[i].LatestAvailable = latest
			devs[i].UpdateAvailable = true
		}
	}
}
