package main

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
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
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"jeconas-finderlib"
)

type NASDevice = finderlib.NASDevice

var (
	rePingTime         = finderlib.RePingTime
	isValidPrivateIPv4 = finderlib.IsValidPrivateIPv4
	encodeMDNSQuery    = finderlib.EncodeMDNSQuery
	parseMDNSResponse  = finderlib.ParseMDNSResponse
	discoverAll        = finderlib.DiscoverAll
	pingHostOnce       = finderlib.PingHostOnce
	probeTCPPort       = finderlib.ProbeTCPPort
)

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
	_ = finderlib.CleanBrowserAppSessions(profDir)
	args := []string{
		"--user-data-dir=" + profDir,
		"--app=" + url,
		"--window-size=840,460",
		"--no-first-run",
		"--no-default-browser-check",
		"--disable-session-crashed-bubble",
		"--disable-background-mode",
		"--disable-features=msEdgeSidebarV2",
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
	sr := os.Getenv("SystemRoot")
	if sr == "" {
		sr = `C:\Windows`
	}
	_ = exec.Command(filepath.Join(sr, "System32", "rundll32.exe"), "url.dll,FileProtocolHandler", url).Start()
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
        <h1>JecoNAS Finder <span style="font-size:11px;color:#94a3b8;font-weight:400">v2.1.0</span></h1>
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
        <button type="button" id="ping-open-btn" class="btn prim" onclick="openPanel(this.dataset.url)" style="display:none;">🌐 Abrir Panel</button>
        <button class="btn danger-btn" onclick="stopPing()">⏹ Detener</button>
      </div>
    </div>
    <div class="ping-log" id="ping-log"></div>
  </div>
<script>
const CSRF='__CSRF__';
function esc(s){return String(s||'').replace(/[&<>"']/g,c=>({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[c]));}
let pingTimer=null, pingCfg=null, pingLastState=null, pingOk=0, pingFail=0;
async function apiFetch(u,o={}){o.headers=Object.assign({'X-JNF':CSRF},o.headers||{});return fetch(u,o);}
async function scan(){
  const b=document.getElementById('btn-scan');
  const st=document.getElementById('st');
  b.disabled=true; b.innerText='Buscando...';
  st.innerText='Enviando broadcast en tu red local...';
  try{
    const r=await apiFetch('/api/scan?force=1');
    if(!r.ok) throw new Error(await r.text() || ('HTTP '+r.status));
    const devs=await r.json();
    const tb=document.getElementById('rows');
    if(!devs.length){
      tb.innerHTML='<tr><td colspan="6" class="empty">No se encontró ningún JecoNAS en la red local.<br>Verifica el cable Ethernet o desactiva temporalmente la VPN del PC si bloquea broadcasts LAN.</td></tr>';
      st.innerText='0 dispositivos encontrados';
      return;
    }
    tb.innerHTML=devs.map(d=>{
      const webUrl=(d.mode==='installer'||!d.httpsPort)?('http://'+d.ip+(d.httpPort&&d.httpPort!==80?':'+d.httpPort:'')):('https://'+d.ip+(d.httpsPort&&d.httpsPort!==443?':'+d.httpsPort:''));
      const isWarn=(d.mode==='installer'||(d.status&&d.status.toLowerCase().indexOf('sin inicializar')>=0));
      const badge=isWarn?'<span class="warn">'+esc(d.status)+'</span>':'<span class="ok">'+esc(d.status)+'</span>';
      const updBadge=(d.updateAvailable&&d.latestAvailable)?' <span class="warn" title="Nueva versión oficial disponible en GitHub">⬆ '+esc(d.latestAvailable)+'</span>':'';
      const smbBtn=d.mode==='installer'?'':'<button type="button" class="btn" data-act="smb" data-ip="'+esc(d.ip)+'">📂 Carpeta Red</button>';
      const hp=Number(d.httpsPort||0), htp=Number(d.httpPort||80);
      return '<tr>'+
        '<td><b>'+esc(d.hostname||'jeconas')+'</b><div class="sub">'+esc(d.model||d.platform)+'</div></td>'+
        '<td><code>'+esc(d.ip)+'</code></td>'+
        '<td><code>'+esc(d.fullVersion||d.version)+'</code>'+updBadge+'</td>'+
        '<td><code>'+esc(d.mac||'-')+'</code></td>'+
        '<td>'+badge+'</td>'+
        '<td style="display:flex;gap:6px;flex-wrap:wrap;">'+
          '<button type="button" class="btn prim" data-act="panel" data-url="'+esc(webUrl)+'">🌐 Abrir Panel</button>'+
          '<button type="button" class="btn" data-act="ping" data-ip="'+esc(d.ip)+'" data-host="'+esc(d.hostname||'jeconas')+'" data-hp="'+hp+'" data-htp="'+htp+'" data-url="'+esc(webUrl)+'">📡 Ping</button>'+
          smbBtn+
          (d.mac?'<button type="button" class="btn" data-act="wol" data-mac="'+esc(d.mac)+'">⚡ WoL</button>':'')+
          '<button type="button" class="btn" data-act="copy" data-ip="'+esc(d.ip)+'">📋 Copiar IP</button>'+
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
  if(webUrl){ ob.dataset.url=webUrl; ob.style.display='inline-flex'; } else { ob.style.display='none'; }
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
    const r=await apiFetch('/api/host-ping?ip='+encodeURIComponent(cfg.ip)+'&httpsPort='+cfg.httpsPort+'&httpPort='+cfg.httpPort);
    if(!r.ok) return;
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
async function openPanel(u){
  if(!u) return;
  try{
    const r=await apiFetch('/api/open-url?url='+encodeURIComponent(u),{method:'POST'});
    if(!r.ok) document.getElementById('st').innerText='Error abriendo panel (HTTP '+r.status+')';
  }catch(e){document.getElementById('st').innerText='Error abriendo panel: '+e.message;}
}
async function openSMB(ip){
  if(!ip) return;
  try{
    const r=await apiFetch('/api/open-smb?ip='+encodeURIComponent(ip),{method:'POST'});
    if(!r.ok) document.getElementById('st').innerText='Error abriendo carpeta SMB (HTTP '+r.status+')';
  }catch(e){document.getElementById('st').innerText='Error abriendo carpeta SMB: '+e.message;}
}
async function sendWoL(mac){
  if(!mac) return;
  try{
    const r=await apiFetch('/api/wol?mac='+encodeURIComponent(mac),{method:'POST'});
    if(!r.ok) document.getElementById('st').innerText='Error WoL (HTTP '+r.status+')';
    else document.getElementById('st').innerText='⚡ Paquete Wake-on-LAN enviado a '+mac;
  }catch(e){document.getElementById('st').innerText='Error WoL: '+e.message;}
}
document.addEventListener('click',e=>{
  const b=e.target.closest('button[data-act]');
  if(!b) return;
  const act=b.dataset.act;
  if(act==='panel') openPanel(b.dataset.url||'');
  else if(act==='smb') openSMB(b.dataset.ip||'');
  else if(act==='wol') sendWoL(b.dataset.mac||'');
  else if(act==='copy') copyIP(b.dataset.ip||'');
  else if(act==='ping') startPing(b.dataset.ip||'', b.dataset.host||'jeconas', Number(b.dataset.hp||0), Number(b.dataset.htp||80), b.dataset.url||'');
});
try{ const ka=new EventSource('/api/keepalive'); ka.onerror=()=>{}; }catch(_){}
setInterval(()=>{fetch('/api/ping').catch(()=>{});}, 5000);
window.addEventListener('beforeunload', ()=>{navigator.sendBeacon('/api/bye?t='+encodeURIComponent(CSRF));});
scan();
</script>
</body>
</html>`

func genFinderCSRF() string {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func finderSecMW(boundAddr string, next http.Handler) http.Handler {
	baseOrigin := "http://" + boundAddr
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != boundAddr {
			http.Error(w, "Host no autorizado", http.StatusForbidden)
			return
		}
		if sfs := strings.ToLower(r.Header.Get("Sec-Fetch-Site")); sfs == "cross-site" {
			http.Error(w, "Cross-site bloqueado", http.StatusForbidden)
			return
		}
		if orig := r.Header.Get("Origin"); orig != "" && orig != baseOrigin {
			http.Error(w, "Origen no autorizado", http.StatusForbidden)
			return
		}
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'")
		next.ServeHTTP(w, r)
	})
}

func runGUI() error {
	if !finderlib.EnsureSingleInstance("Local\\JecoNASFinderSingleInstance") {
		finderlib.FocusWindowByTitle("JecoNAS Finder —")
		return nil
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	boundAddr := ln.Addr().String()
	csrf := genFinderCSRF()
	checkCSRF := func(w http.ResponseWriter, r *http.Request) bool {
		got := r.Header.Get("X-JNF")
		if len(got) != len(csrf) || subtle.ConstantTimeCompare([]byte(got), []byte(csrf)) != 1 {
			http.Error(w, "CSRF inválido", http.StatusForbidden)
			return false
		}
		return true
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
		w.Header().Set("Cache-Control", "no-store")
		_, _ = io.WriteString(w, strings.ReplaceAll(finderHTML, "__CSRF__", csrf))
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
		if !checkCSRF(w, r) {
			return
		}
		lastPing.Store(time.Now().Unix())
		force := r.URL.Query().Get("force") == "1"
		devs := discoverAll(1100 * time.Millisecond)
		finderlib.AnnotateLatestVersionForce(devs, force)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(devs)
	})
	mux.HandleFunc("POST /api/wol", func(w http.ResponseWriter, r *http.Request) {
		if !checkCSRF(w, r) {
			return
		}
		lastPing.Store(time.Now().Unix())
		nm, _, err := finderlib.NormalizeMAC(r.URL.Query().Get("mac"))
		if err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		if err := finderlib.SendWakeOnLAN(nm); err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		w.WriteHeader(204)
	})
	mux.HandleFunc("GET /api/host-ping", func(w http.ResponseWriter, r *http.Request) {
		if !checkCSRF(w, r) {
			return
		}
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
		if !checkCSRF(w, r) {
			return
		}
		lastPing.Store(time.Now().Unix())
		ip, ok := isValidPrivateIPv4(r.URL.Query().Get("ip"))
		if !ok {
			http.Error(w, "invalid ip", 400)
			return
		}
		if err := finderlib.OpenSMB(ip.String()); err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		w.WriteHeader(204)
	})
	mux.HandleFunc("POST /api/open-url", func(w http.ResponseWriter, r *http.Request) {
		if !checkCSRF(w, r) {
			return
		}
		lastPing.Store(time.Now().Unix())
		cleanURL, ok := finderlib.ValidatePrivatePanelURL(r.URL.Query().Get("url"))
		if !ok {
			http.Error(w, "invalid url", 400)
			return
		}
		if err := finderlib.OpenDefaultBrowser(cleanURL); err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		w.WriteHeader(204)
	})
	mux.HandleFunc("GET /api/ping", func(w http.ResponseWriter, r *http.Request) {
		lastPing.Store(time.Now().Unix())
		w.WriteHeader(204)
	})
	mux.HandleFunc("POST /api/bye", func(w http.ResponseWriter, r *http.Request) {
		got := r.Header.Get("X-JNF")
		if got == "" {
			got = r.URL.Query().Get("t")
		}
		if len(got) != len(csrf) || subtle.ConstantTimeCompare([]byte(got), []byte(csrf)) != 1 {
			http.Error(w, "CSRF inválido", http.StatusForbidden)
			return
		}
		w.WriteHeader(204)
		go func() {
			time.Sleep(250 * time.Millisecond)
			if activeConns.Load() <= 0 {
				shutdown()
			}
		}()
	})

	srv := &http.Server{Handler: finderSecMW(boundAddr, mux)}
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
