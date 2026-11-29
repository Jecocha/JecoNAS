package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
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
	"sync/atomic"
	"time"
)

const discoverPort = 57750
const mdnsPort = 5353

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
	Mode        string `json:"mode"`   // panel | installer
	Status      string `json:"status"` // Listo | Disco sin SO (Instalador) | ...
	Via         string `json:"via"`    // udp | mdns
}

func isValidPrivateIPv4(s string) (net.IP, bool) {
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

func lanBroadcastTargets() []string {
	seen := map[string]bool{"255.255.255.255": true}
	out := []string{"255.255.255.255"}
	ifaces, err := net.Interfaces()
	if err != nil {
		return out
	}
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 {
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

func encodeMDNSQuery(name string, qtype uint16) []byte {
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

func decodeDNSName(pkt []byte, off int) (string, int, bool) {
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

func parseMDNSResponse(pkt []byte, srcIP string) *NASDevice {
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
		_, next, ok := decodeDNSName(pkt, off)
		if !ok || next+4 > len(pkt) {
			return nil
		}
		off = next + 4
	}
	var dev NASDevice
	matched := false
	totalRR := an + int(binary.BigEndian.Uint16(pkt[8:10])) + ar
	for i := 0; i < totalRR && off < len(pkt); i++ {
		name, next, ok := decodeDNSName(pkt, off)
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
				if inst, _, ok := decodeDNSName(pkt, rdataOff); ok {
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
	if _, ok := isValidPrivateIPv4(dev.IP); !ok {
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

func discoverAll(timeout time.Duration) []NASDevice {
	var mu sync.Mutex
	byKey := map[string]NASDevice{}
	upsert := func(d NASDevice) {
		if _, ok := isValidPrivateIPv4(d.IP); !ok {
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
	// 1. Direct UDP broadcast probe on :57750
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
		for _, target := range lanBroadcastTargets() {
			_, _ = uc.WriteToUDP(payload, &net.UDPAddr{IP: net.ParseIP(target), Port: discoverPort})
		}
		time.AfterFunc(80*time.Millisecond, func() {
			for _, target := range lanBroadcastTargets() {
				_, _ = uc.WriteToUDP(payload, &net.UDPAddr{IP: net.ParseIP(target), Port: discoverPort})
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

	// 2. Fallback mDNS PTR query for _jeconas._tcp.local
	wg.Add(1)
	go func() {
		defer wg.Done()
		pc, err := net.ListenPacket("udp4", ":0")
		if err != nil {
			return
		}
		defer pc.Close()
		uc := pc.(*net.UDPConn)
		q := encodeMDNSQuery("_jeconas._tcp.local", 12)
		maddr := &net.UDPAddr{IP: net.IPv4(224, 0, 0, 251), Port: mdnsPort}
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
			if d := parseMDNSResponse(buf[:n], srcIP); d != nil {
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

func finderAppProfileDir() string {
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		base = os.TempDir()
	}
	dir := filepath.Join(base, "JecoNASFinder", "edge-app")
	_ = os.MkdirAll(dir, 0o700)
	return dir
}

func openBrowserWindow(url string) {
	if runtime.GOOS != "windows" {
		return
	}
	profDir := finderAppProfileDir()
	args := []string{
		"--user-data-dir=" + profDir,
		"--app=" + url,
		"--window-size=840,460",
		"--no-first-run",
		"--no-default-browser-check",
	}
	edgePaths := []string{
		`C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe`,
		`C:\Program Files\Microsoft\Edge\Application\msedge.exe`,
	}
	for _, ep := range edgePaths {
		if _, err := os.Stat(ep); err == nil {
			if err := exec.Command(ep, args...).Start(); err == nil {
				return
			}
		}
	}
	chromePaths := []string{
		`C:\Program Files\Google\Chrome\Application\chrome.exe`,
		`C:\Program Files (x86)\Google\Chrome\Application\chrome.exe`,
	}
	for _, cp := range chromePaths {
		if _, err := os.Stat(cp); err == nil {
			if err := exec.Command(cp, args...).Start(); err == nil {
				return
			}
		}
	}
	_ = exec.Command("rundll32", "url.dll,FileProtocolHandler", url).Start()
}

const finderHTML = `<!DOCTYPE html>
<html lang="es">
<head>
<meta charset="UTF-8">
<title>JecoNAS Finder — Descubridor de Red</title>
<link rel="icon" href="data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 64 64'%3E%3Crect x='4' y='8' width='56' height='48' rx='8' fill='%230f172a' stroke='%230ea5e9' stroke-width='3'/%3E%3Crect x='11' y='16' width='8' height='30' rx='2' fill='%231e293b'/%3E%3Crect x='22' y='16' width='8' height='30' rx='2' fill='%231e293b'/%3E%3Crect x='33' y='16' width='8' height='30' rx='2' fill='%231e293b'/%3E%3Crect x='44' y='16' width='9' height='30' rx='2' fill='%231e293b'/%3E%3Ccircle cx='15' cy='50.5' r='2.5' fill='%2322c55e'/%3E%3C/svg%3E">
<style>
  *{box-sizing:border-box}
  body{margin:0;padding:18px;background:#0b111b;color:#e2e8f0;font-family:system-ui,-apple-system,Segoe UI,sans-serif;font-size:13px}
  .top{display:flex;justify-content:space-between;align-items:center;margin-bottom:14px;padding-bottom:12px;border-bottom:1px solid #1e293b}
  .brand{display:flex;align-items:center;gap:10px}
  .brand h1{margin:0;font-size:18px;color:#f8fafc}
  .sub{font-size:11px;color:#94a3b8}
  .card{background:#111a28;border:1px solid #1e293b;border-radius:8px;overflow:hidden}
  table{width:100%;border-collapse:collapse}
  th,td{padding:10px 12px;text-align:left;border-bottom:1px solid #1e293b}
  th{background:#0f172a;color:#94a3b8;font-size:11px;text-transform:uppercase;letter-spacing:.4px}
  tr:hover td{background:rgba(56,189,248,.05)}
  code{font-family:Consolas,monospace;color:#38bdf8;font-size:12px}
  .btn{padding:6px 11px;border-radius:5px;border:1px solid #334155;background:#1e293b;color:#e2e8f0;cursor:pointer;font-size:12px;font-weight:600;text-decoration:none;display:inline-flex;align-items:center;gap:5px}
  .btn:hover{border-color:#0ea5e9;color:#fff}
  .prim{background:#0284c7;border-color:#0ea5e9;color:#fff}
  .prim:hover{background:#0369a1}
  .danger-btn{background:#991b1b;border-color:#ef4444;color:#fff}
  .warn{background:rgba(245,158,11,.15);border:1px solid #f59e0b;color:#fbbf24;padding:2px 7px;border-radius:4px;font-size:11px;font-weight:600}
  .ok{background:rgba(34,197,94,.14);border:1px solid #22c55e;color:#4ade80;padding:2px 7px;border-radius:4px;font-size:11px;font-weight:600}
  .bad{background:rgba(239,68,68,.15);border:1px solid #ef4444;color:#fca5a5;padding:2px 7px;border-radius:4px;font-size:11px;font-weight:600}
  .empty{padding:36px 20px;text-align:center;color:#94a3b8}
  #msg{font-size:11px;color:#94a3b8;margin-top:10px;display:flex;justify-content:space-between}
  .ping-card{margin-top:14px;background:#111a28;border:1px solid #1e293b;border-radius:8px;padding:12px 14px;display:none}
  .ping-hdr{display:flex;justify-content:space-between;align-items:center;gap:8px;flex-wrap:wrap;margin-bottom:8px}
  .ping-log{background:#090d16;border:1px solid #1e293b;border-radius:6px;padding:8px 10px;font-family:Consolas,monospace;font-size:11px;max-height:140px;overflow-y:auto;line-height:1.5;user-select:text}
</style>
</head>
<body>
  <div class="top">
    <div class="brand">
      <svg width="32" height="32" viewBox="0 0 64 64"><rect x="4" y="8" width="56" height="48" rx="8" fill="#0f172a" stroke="#0ea5e9" stroke-width="3"/><rect x="11" y="16" width="8" height="30" rx="2" fill="#1e293b" stroke="#334155" stroke-width="1.5"/><rect x="22" y="16" width="8" height="30" rx="2" fill="#1e293b" stroke="#334155" stroke-width="1.5"/><rect x="33" y="16" width="8" height="30" rx="2" fill="#1e293b" stroke="#334155" stroke-width="1.5"/><rect x="44" y="16" width="9" height="30" rx="2" fill="#1e293b" stroke="#334155" stroke-width="1.5"/><circle cx="15" cy="50.5" r="2.5" fill="#22c55e"/></svg>
      <div>
        <h1>JecoNAS Finder</h1>
        <div class="sub">Descubridor instantáneo de red local (UDP 57750 + mDNS)</div>
      </div>
    </div>
    <button class="btn prim" id="btn-scan" onclick="scan()">↻ Buscar de nuevo</button>
  </div>
  <div class="card">
    <table>
      <thead><tr><th>Equipo / Modelo</th><th>IP</th><th>Versión</th><th>MAC</th><th>Estado</th><th>Acciones</th></tr></thead>
      <tbody id="rows"><tr><td colspan="6" class="empty">Escaneando red local...</td></tr></tbody>
    </table>
  </div>
  <div id="msg"><span id="st">Listo</span><span>Si acabas de encender el NAS, espera ~20 s y pulsa Buscar de nuevo.</span></div>
  <div class="ping-card" id="ping-card">
    <div class="ping-hdr">
      <div style="display:flex;align-items:center;gap:8px;flex-wrap:wrap;">
        <b id="ping-target">Monitor Ping</b>
        <span id="ping-pill" class="warn">Iniciando...</span>
        <span class="sub" id="ping-stats"></span>
      </div>
      <div style="display:flex;gap:6px;">
        <a id="ping-open-btn" class="btn prim" href="#" target="_blank" style="display:none;">🌐 Abrir Panel</a>
        <button class="btn danger-btn" onclick="stopPing()">⏹ Detener</button>
      </div>
    </div>
    <div class="ping-log" id="ping-log"></div>
  </div>
<script>
function esc(s){return String(s||'').replace(/[&<>"']/g,c=>({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[c]));}
let pingTimer=null, pingCfg=null, pingLastState=null, pingOk=0, pingFail=0;
async function scan(){
  const b=document.getElementById('btn-scan');
  const st=document.getElementById('st');
  b.disabled=true; b.innerText='Buscando...';
  st.innerText='Enviando broadcast en tu red local...';
  try{
    const r=await fetch('/api/scan');
    const devs=await r.json();
    const tb=document.getElementById('rows');
    if(!devs.length){
      tb.innerHTML='<tr><td colspan="6" class="empty">No se encontró ningún JecoNAS en la red local.<br>Verifica el cable Ethernet o desactiva temporalmente la VPN del PC si bloquea broadcasts LAN.</td></tr>';
      st.innerText='0 dispositivos encontrados';
      return;
    }
    tb.innerHTML=devs.map(d=>{
      const webUrl=(d.mode==='installer'||!d.httpsPort)?('http://'+d.ip+(d.httpPort&&d.httpPort!==80?':'+d.httpPort:'')):('https://'+d.ip+(d.httpsPort&&d.httpsPort!==443?':'+d.httpsPort:''));
      const badge=d.mode==='installer'?'<span class="warn">'+esc(d.status)+'</span>':'<span class="ok">'+esc(d.status)+'</span>';
      const smbBtn=d.mode==='installer'?'':'<button class="btn" onclick="openSMB(\''+esc(d.ip)+'\')">📂 Carpeta Red</button>';
      const hp=Number(d.httpsPort||0), htp=Number(d.httpPort||80);
      return '<tr>'+
        '<td><b>'+esc(d.hostname||'jeconas')+'</b><div class="sub">'+esc(d.model||d.platform)+'</div></td>'+
        '<td><code>'+esc(d.ip)+'</code></td>'+
        '<td><code>'+esc(d.fullVersion||d.version)+'</code></td>'+
        '<td><code>'+esc(d.mac||'-')+'</code></td>'+
        '<td>'+badge+'</td>'+
        '<td style="display:flex;gap:6px;flex-wrap:wrap;">'+
          '<a class="btn prim" href="'+esc(webUrl)+'" target="_blank">🌐 Abrir Panel</a>'+
          '<button class="btn" onclick="startPing(\''+esc(d.ip)+'\',\''+esc(d.hostname||'jeconas')+'\','+hp+','+htp+',\''+esc(webUrl)+'\')">📡 Ping</button>'+
          smbBtn+
          '<button class="btn" onclick="copyIP(\''+esc(d.ip)+'\')">📋 Copiar IP</button>'+
        '</td></tr>';
    }).join('');
    st.innerText=devs.length+' dispositivo(s) encontrado(s)';
  }catch(e){
    document.getElementById('st').innerText='Error al escanear: '+e.message;
  }finally{
    b.disabled=false; b.innerText='↻ Buscar de nuevo';
  }
}
function appendPingLog(line){
  const el=document.getElementById('ping-log');
  const atB=(el.scrollHeight-el.scrollTop-el.clientHeight)<28;
  const div=document.createElement('div');
  div.innerHTML=line;
  el.appendChild(div);
  while(el.children.length>80) el.removeChild(el.firstChild);
  if(atB) el.scrollTop=el.scrollHeight;
}
function startPing(ip, host, httpsPort, httpPort, webUrl){
  stopPing();
  pingCfg={ip, host, httpsPort, httpPort, webUrl};
  pingLastState=null; pingOk=0; pingFail=0;
  document.getElementById('ping-card').style.display='block';
  document.getElementById('ping-target').innerText='📡 Ping continuo → '+host+' ('+ip+')';
  document.getElementById('ping-pill').className='warn';
  document.getElementById('ping-pill').innerText='Comprobando...';
  document.getElementById('ping-stats').innerText='';
  document.getElementById('ping-log').innerHTML='';
  const ob=document.getElementById('ping-open-btn');
  if(webUrl){ ob.href=webUrl; ob.style.display='inline-flex'; } else { ob.style.display='none'; }
  runPingTick();
  pingTimer=setInterval(runPingTick, 1500);
}
function stopPing(){
  if(pingTimer){ clearInterval(pingTimer); pingTimer=null; }
  if(!pingCfg) return;
  document.getElementById('ping-pill').className='warn';
  document.getElementById('ping-pill').innerText='Detenido';
}
async function runPingTick(){
  if(!pingCfg) return;
  const cfg=pingCfg;
  try{
    const r=await fetch('/api/host-ping?ip='+encodeURIComponent(cfg.ip)+'&httpsPort='+cfg.httpsPort+'&httpPort='+cfg.httpPort);
    const d=await r.json();
    if(pingCfg!==cfg) return;
    const pill=document.getElementById('ping-pill');
    const stKey=d.icmpOk?(d.panelUp?'panel':'icmp'):'down';
    if(d.icmpOk){ pingOk++; } else { pingFail++; }
    document.getElementById('ping-stats').innerText='OK: '+pingOk+' · Perdidos: '+pingFail;
    const msStr=d.icmpMs>=0?(d.icmpMs+' ms'):'<1 ms';
    if(stKey==='panel'){
      pill.className='ok';
      pill.innerText='🟢 ONLINE ('+msStr+') · Panel :'+d.panelPort+' listo';
    }else if(stKey==='icmp'){
      pill.className='warn';
      pill.innerText='🟡 ICMP OK ('+msStr+') · Esperando Panel...';
    }else{
      pill.className='bad';
      pill.innerText='🔴 SIN RESPUESTA · Reiniciando / Apagado';
    }
    const prev=pingLastState;
    pingLastState=stKey;
    if(prev===null || prev!==stKey){
      if(stKey==='down') appendPingLog('<span style="color:#fca5a5">['+esc(d.time)+'] 🔴 Caída detectada — '+esc(cfg.ip)+' no responde (reiniciando o apagado)</span>');
      else if(stKey==='icmp') appendPingLog('<span style="color:#fbbf24">['+esc(d.time)+'] 🟡 Responde al ping ('+esc(msStr)+'), esperando a que arranque el Panel Web...</span>');
      else appendPingLog('<span style="color:#4ade80">['+esc(d.time)+'] 🟢 '+esc(prev==='down'||prev==='icmp'?'¡Volvió online! ':'Conectado — ')+esc(cfg.ip)+' ('+esc(msStr)+') · Panel :'+d.panelPort+' activo</span>');
    }else if(stKey==='down'){
      appendPingLog('<span style="color:#94a3b8">['+esc(d.time)+'] ··· sin respuesta ('+esc(cfg.ip)+')</span>');
    }else{
      appendPingLog('<span style="color:#94a3b8">['+esc(d.time)+'] ✓ Respuesta desde '+esc(cfg.ip)+': '+esc(msStr)+(d.panelUp?' · Panel OK':' · Panel iniciando...')+'</span>');
    }
  }catch(e){}
}
async function copyIP(ip){
  try{await navigator.clipboard.writeText(ip); document.getElementById('st').innerText='IP copiada: '+ip;}
  catch(_){prompt('Copia la IP:', ip);}
}
async function openSMB(ip){
  await fetch('/api/open-smb?ip='+encodeURIComponent(ip),{method:'POST'});
}
try{ const ka=new EventSource('/api/keepalive'); ka.onerror=()=>{}; }catch(_){}
setInterval(()=>{fetch('/api/ping').catch(()=>{});}, 5000);
window.addEventListener('beforeunload', ()=>{navigator.sendBeacon('/api/bye');});
scan();
</script>
</body>
</html>`

var rePingTime = regexp.MustCompile(`(?i)(?:tiempo|time)\s*([=<])\s*(\d+(?:[.,]\d+)?)\s*ms`)

func pingHostOnce(ip string) (bool, int) {
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = hiddenCommand("ping.exe", "-n", "1", "-w", "900", ip)
	} else {
		cmd = hiddenCommand("ping", "-c", "1", "-W", "1", ip)
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return false, -1
	}
	if m := rePingTime.FindStringSubmatch(string(out)); len(m) == 3 {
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

func probeTCPPort(ip string, port int) bool {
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

func runGUI() error {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	var lastPing atomic.Int64
	var activeConns atomic.Int32
	lastPing.Store(time.Now().Unix())
	doneCh := make(chan struct{})
	var closeOnce sync.Once
	shutdown := func() { closeOnce.Do(func() { close(doneCh) }) }

	mux := http.NewServeMux()
	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		lastPing.Store(time.Now().Unix())
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, finderHTML)
	})
	mux.HandleFunc("GET /api/keepalive", func(w http.ResponseWriter, r *http.Request) {
		fl, ok := w.(http.Flusher)
		if !ok {
			http.Error(w, "stream unsupported", 500)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		activeConns.Add(1)
		defer activeConns.Add(-1)
		lastPing.Store(time.Now().Unix())
		_, _ = io.WriteString(w, ": ok\n\n")
		fl.Flush()
		<-r.Context().Done()
	})
	mux.HandleFunc("GET /api/scan", func(w http.ResponseWriter, r *http.Request) {
		lastPing.Store(time.Now().Unix())
		devs := discoverAll(1100 * time.Millisecond)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(devs)
	})
	mux.HandleFunc("GET /api/host-ping", func(w http.ResponseWriter, r *http.Request) {
		lastPing.Store(time.Now().Unix())
		ip, ok := isValidPrivateIPv4(r.URL.Query().Get("ip"))
		if !ok {
			http.Error(w, "invalid ip", 400)
			return
		}
		httpsPort, _ := strconv.Atoi(r.URL.Query().Get("httpsPort"))
		httpPort, _ := strconv.Atoi(r.URL.Query().Get("httpPort"))
		if httpPort <= 0 {
			httpPort = 80
		}
		icmpOk, icmpMs := pingHostOnce(ip.String())
		panelUp := false
		panelPort := 0
		if httpsPort > 0 && probeTCPPort(ip.String(), httpsPort) {
			panelUp = true
			panelPort = httpsPort
		} else if probeTCPPort(ip.String(), httpPort) {
			panelUp = true
			panelPort = httpPort
		} else if httpsPort == 0 && probeTCPPort(ip.String(), 443) {
			panelUp = true
			panelPort = 443
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ip":        ip.String(),
			"icmpOk":    icmpOk,
			"icmpMs":    icmpMs,
			"panelUp":   panelUp,
			"panelPort": panelPort,
			"time":      time.Now().Format("15:04:05"),
		})
	})
	mux.HandleFunc("POST /api/open-smb", func(w http.ResponseWriter, r *http.Request) {
		lastPing.Store(time.Now().Unix())
		ip, ok := isValidPrivateIPv4(r.URL.Query().Get("ip"))
		if !ok {
			http.Error(w, "invalid ip", 400)
			return
		}
		if runtime.GOOS == "windows" {
			_ = exec.Command("explorer.exe", `\\`+ip.String()).Start()
		}
		w.WriteHeader(204)
	})
	mux.HandleFunc("GET /api/ping", func(w http.ResponseWriter, r *http.Request) {
		lastPing.Store(time.Now().Unix())
		w.WriteHeader(204)
	})
	mux.HandleFunc("POST /api/bye", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(204)
		go func() {
			time.Sleep(250 * time.Millisecond)
			if activeConns.Load() <= 0 {
				shutdown()
			}
		}()
	})

	srv := &http.Server{Handler: mux}
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			shutdown()
		}
	}()
	go func() {
		// Wait until window closes (SSE disconnects) + 20s idle grace
		time.Sleep(20 * time.Second)
		for {
			select {
			case <-doneCh:
				return
			case <-time.After(3 * time.Second):
				if activeConns.Load() <= 0 && time.Now().Unix()-lastPing.Load() > 20 {
					shutdown()
					return
				}
			}
		}
	}()

	url := "http://" + ln.Addr().String() + "/"
	openBrowserWindow(url)
	<-doneCh
	_ = srv.Close()
	return nil
}

func main() {
	cli := flag.Bool("cli", false, "Salida JSON/consola y salir")
	waitMs := flag.Int("timeout-ms", 1100, "Tiempo de espera de respuesta en ms")
	flag.Parse()

	if *cli {
		devs := discoverAll(time.Duration(*waitMs) * time.Millisecond)
		enc := json.NewEncoder(flag.CommandLine.Output())
		enc.SetIndent("", "  ")
		_ = enc.Encode(devs)
		return
	}
	if err := runGUI(); err != nil {
		fmt.Println("Error JecoNAS Finder:", err)
	}
}
