//go:build windows

package main

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"jeconas-finderlib"
)

var (
	pendingTabMu sync.Mutex
	pendingTab   string
	localHTTPSrv *http.Server
	localSrvMu   sync.Mutex
)

func shutdownLocalUIAndExit() {
	localSrvMu.Lock()
	srv := localHTTPSrv
	localSrvMu.Unlock()
	if srv != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 800*time.Millisecond)
		_ = srv.Shutdown(ctx)
		cancel()
	}
	os.Exit(0)
}

func configuredNASHostAndMAC() (string, string) {
	cfgMu.Lock()
	srv := appCfg.ServerURL
	mac := appCfg.ServerMAC
	known := append([]KnownNAS(nil), appCfg.KnownNAS...)
	cfgMu.Unlock()
	host := ""
	if u, err := url.Parse(strings.TrimSpace(srv)); err == nil {
		host = u.Hostname()
	}
	if mac == "" && host != "" {
		for _, k := range known {
			if k.IP == host && k.MAC != "" {
				mac = k.MAC
				break
			}
		}
	}
	return host, mac
}

func setPendingUITab(tab string) {
	pendingTabMu.Lock()
	pendingTab = tab
	pendingTabMu.Unlock()
}

func takePendingUITab() string {
	pendingTabMu.Lock()
	t := pendingTab
	pendingTab = ""
	pendingTabMu.Unlock()
	return t
}

const (
	localUIAddr = "127.0.0.1:47890"
	localUIURL  = "http://127.0.0.1:47890"
)

var uiCSRF string

func genCSRF() string {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func localSecMW(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Anti-DNS-Rebinding: exigir Host exactamente 127.0.0.1:47890
		if r.Host != localUIAddr {
			http.Error(w, "Host no autorizado", http.StatusForbidden)
			return
		}
		if sfs := strings.ToLower(r.Header.Get("Sec-Fetch-Site")); sfs == "cross-site" {
			writeJSON(w, 403, map[string]string{"error": "petición cross-site bloqueada"})
			return
		}
		if orig := r.Header.Get("Origin"); orig != "" && orig != localUIURL {
			writeJSON(w, 403, map[string]string{"error": "origen no autorizado"})
			return
		}
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'")
		next.ServeHTTP(w, r)
	})
}

func startLocalUI() {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write([]byte(strings.ReplaceAll(uiHTML, "__CSRF__", uiCSRF)))
	})
	checkCSRF := func(w http.ResponseWriter, r *http.Request) bool {
		got := r.Header.Get("X-JBD")
		if len(got) != len(uiCSRF) || subtle.ConstantTimeCompare([]byte(got), []byte(uiCSRF)) != 1 {
			writeJSON(w, 403, map[string]string{"error": "token CSRF inválido"})
			return false
		}
		return true
	}
	mux.HandleFunc("GET /api/state", func(w http.ResponseWriter, r *http.Request) {
		if !checkCSRF(w, r) {
			return
		}
		cfgMu.Lock()
		c, st, lr, ps := appCfg, syncStatus, syncLastRun, syncPaused
		cVer, lVer, updAvail := clientVersion, latestClientVer, updateAvailable
		cfgMu.Unlock()
		hasTok := c.Token != ""
		c.Token = "" // Nunca exponer el token Bearer en claro por HTTP
		logMu.Lock()
		ls := append([]LogEntry(nil), syncLogs...)
		logMu.Unlock()
		writeJSON(w, 200, map[string]any{
			"config": c, "hasToken": hasTok, "status": st, "lastRun": lr, "paused": ps, "logs": ls,
			"clientVersion": cVer, "latestClientVersion": lVer, "updateAvailable": updAvail,
			"switchTab": takePendingUITab(),
		})
	})
	mux.HandleFunc("POST /api/update", func(w http.ResponseWriter, r *http.Request) {
		if !checkCSRF(w, r) {
			return
		}
		if err := installUpdateFromNAS(); err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true})
	})
	mux.HandleFunc("POST /api/test", func(w http.ResponseWriter, r *http.Request) {
		if !checkCSRF(w, r) {
			return
		}
		var req struct{ ServerURL, Token, Fingerprint string }
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, 400, map[string]string{"error": "JSON inválido"})
			return
		}
		if strings.TrimSpace(req.Fingerprint) == "" {
			fp, err := probeTLSFingerprint(req.ServerURL)
			if err != nil {
				writeJSON(w, 400, map[string]string{"error": err.Error()})
				return
			}
			writeJSON(w, 200, map[string]any{"ok": true, "fingerprintOnly": true, "fingerprint": fp})
			return
		}
		tok := strings.TrimSpace(req.Token)
		if tok == "" {
			normReq, nerr := normalizeServerURL(req.ServerURL)
			cfgMu.Lock()
			sameTarget := nerr == nil && normReq == appCfg.ServerURL && strings.EqualFold(strings.TrimSpace(req.Fingerprint), appCfg.Fingerprint)
			if sameTarget {
				tok = appCfg.Token
			}
			cfgMu.Unlock()
			if tok == "" {
				writeJSON(w, 400, map[string]string{"error": "Has cambiado la URL o huella del NAS: introduce el token de vinculación de nuevo"})
				return
			}
		}
		info, folders, fp, err := apiInfo(req.ServerURL, tok, req.Fingerprint)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "info": info, "folders": folders, "fingerprint": fp})
	})
	mux.HandleFunc("POST /api/config", func(w http.ResponseWriter, r *http.Request) {
		if !checkCSRF(w, r) {
			return
		}
		var req ClientConfig
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, 400, map[string]string{"error": "JSON inválido"})
			return
		}
		base, err := normalizeServerURL(req.ServerURL)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		fp := strings.ToUpper(strings.TrimSpace(req.Fingerprint))
		if fp == "" {
			writeJSON(w, 400, map[string]string{"error": "huella TLS SHA-256 obligatoria: pulsa primero 'Probar conexión'"})
			return
		}
		if req.IntervalSec < 5 {
			req.IntervalSec = 15
		}
		cfgMu.Lock()
		prevURL := appCfg.ServerURL
		urlChanged := base != prevURL
		appCfg.ServerURL = base
		if strings.TrimSpace(req.ServerMAC) != "" {
			if nm, _, merr := finderlib.NormalizeMAC(req.ServerMAC); merr == nil {
				appCfg.ServerMAC = nm
			} else {
				cfgMu.Unlock()
				writeJSON(w, 400, map[string]string{"error": merr.Error()})
				return
			}
		} else {
			if urlChanged {
				appCfg.ServerMAC = ""
			}
			if appCfg.ServerMAC == "" {
				if u, uerr := url.Parse(base); uerr == nil {
					h := u.Hostname()
					for _, k := range appCfg.KnownNAS {
						if k.IP == h && k.MAC != "" {
							appCfg.ServerMAC = k.MAC
							break
						}
					}
				}
			}
		}
		if strings.TrimSpace(req.Token) != "" {
			appCfg.Token = strings.TrimSpace(req.Token)
		} else if urlChanged && appCfg.Token != "" {
			cfgMu.Unlock()
			writeJSON(w, 400, map[string]string{"error": "Has cambiado la URL del NAS: introduce el token de vinculación de nuevo"})
			return
		}
		appCfg.Fingerprint = fp
		appCfg.IntervalSec = req.IntervalSec
		err = saveClientConfigLocked()
		cfgMu.Unlock()
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		triggerSyncNow()
		writeJSON(w, 200, map[string]any{"ok": true})
	})
	mux.HandleFunc("POST /api/pair/add", func(w http.ResponseWriter, r *http.Request) {
		if !checkCSRF(w, r) {
			return
		}
		var req SyncPair
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, 400, map[string]string{"error": "JSON inválido"})
			return
		}
		if req.FolderID == "" || strings.TrimSpace(req.LocalPath) == "" {
			writeJSON(w, 400, map[string]string{"error": "selecciona carpeta NAS y ruta local"})
			return
		}
		if req.Mode != "bidirectional" && req.Mode != "backup" && req.Mode != "download" {
			req.Mode = "bidirectional"
		}
		req.ID = fmt.Sprintf("pair_%d", time.Now().UnixNano())
		req.Enabled = true
		cfgMu.Lock()
		appCfg.Pairs = append(appCfg.Pairs, req)
		err := saveClientConfigLocked()
		cfgMu.Unlock()
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		triggerSyncNow()
		writeJSON(w, 200, map[string]any{"ok": true})
	})
	mux.HandleFunc("POST /api/pair/delete", func(w http.ResponseWriter, r *http.Request) {
		if !checkCSRF(w, r) {
			return
		}
		var req struct{ ID string }
		_ = json.NewDecoder(r.Body).Decode(&req)
		cfgMu.Lock()
		var out []SyncPair
		for _, p := range appCfg.Pairs {
			if p.ID != req.ID {
				out = append(out, p)
			}
		}
		appCfg.Pairs = out
		_ = saveClientConfigLocked()
		cfgMu.Unlock()
		syncMu.Lock()
		delete(syncState.Pairs, req.ID)
		saveSyncState()
		syncMu.Unlock()
		writeJSON(w, 200, map[string]any{"ok": true})
	})
	mux.HandleFunc("POST /api/browse", func(w http.ResponseWriter, r *http.Request) {
		if !checkCSRF(w, r) {
			return
		}
		p := pickFolderNative("Selecciona la carpeta local para JecoNAS Sync")
		writeJSON(w, 200, map[string]string{"path": p})
	})
	mux.HandleFunc("GET /api/finder/scan", func(w http.ResponseWriter, r *http.Request) {
		if !checkCSRF(w, r) {
			return
		}
		force := r.URL.Query().Get("force") == "1"
		devs := finderlib.DiscoverAll(1200 * time.Millisecond)
		finderlib.AnnotateLatestVersionForce(devs, force)
		for i := range devs {
			if devs[i].HTTPSPort > 0 && !finderlib.ProbeTCPPort(devs[i].IP, devs[i].HTTPSPort) {
				if devs[i].HTTPPort > 0 && finderlib.ProbeTCPPort(devs[i].IP, devs[i].HTTPPort) {
					devs[i].HTTPSPort = 0
				}
			}
		}
		seen := map[string]bool{}
		for _, d := range devs {
			if nm, _, merr := finderlib.NormalizeMAC(d.MAC); merr == nil {
				seen[nm] = true
			}
			if d.IP != "" {
				seen[d.IP] = true
			}
		}
		type finderRow struct {
			finderlib.NASDevice
			Online bool `json:"online"`
		}
		rows := make([]finderRow, 0, len(devs))
		for _, d := range devs {
			rows = append(rows, finderRow{NASDevice: d, Online: true})
		}
		cfgMu.Lock()
		if len(devs) > 0 {
			mergeKnownNASLocked(devs)
			_ = saveClientConfigLocked()
		}
		for _, k := range appCfg.KnownNAS {
			if (k.MAC != "" && seen[strings.ToLower(k.MAC)]) || (k.IP != "" && seen[k.IP]) {
				continue
			}
			rows = append(rows, finderRow{
				NASDevice: finderlib.NASDevice{
					Product:     "JecoNAS",
					Hostname:    k.Hostname,
					Model:       k.Model,
					Platform:    k.Platform,
					Arch:        k.Arch,
					IP:          k.IP,
					MAC:         k.MAC,
					FullVersion: k.Version,
					HTTPSPort:   443,
					Mode:        "panel",
					Status:      "Apagado / Sin respuesta",
					Via:         "cache",
				},
				Online: false,
			})
		}
		cfgMu.Unlock()
		writeJSON(w, 200, map[string]any{"devices": rows})
	})
	mux.HandleFunc("POST /api/finder/wol", func(w http.ResponseWriter, r *http.Request) {
		if !checkCSRF(w, r) {
			return
		}
		var req struct{ MAC string }
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, 400, map[string]string{"error": "JSON inválido"})
			return
		}
		nm, _, err := finderlib.NormalizeMAC(req.MAC)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		if err := finderlib.SendWakeOnLAN(nm); err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		addLog("-", "INFO", nm, "Paquete Wake-on-LAN enviado (UDP puerto 9)")
		writeJSON(w, 200, map[string]any{"ok": true, "mac": nm})
	})
	mux.HandleFunc("GET /api/finder/ping", func(w http.ResponseWriter, r *http.Request) {
		if !checkCSRF(w, r) {
			return
		}
		ip, ok := finderlib.IsValidPrivateIPv4(r.URL.Query().Get("ip"))
		if !ok {
			writeJSON(w, 400, map[string]string{"error": "IP privada inválida"})
			return
		}
		port := 443
		if p, err := strconv.Atoi(r.URL.Query().Get("port")); err == nil && p > 0 && p <= 65535 {
			port = p
		}
		online, ms := finderlib.PingHostOnce(ip.String())
		panelUp := finderlib.ProbeTCPPort(ip.String(), port)
		if !panelUp && port != 443 && finderlib.ProbeTCPPort(ip.String(), 443) {
			panelUp = true
			port = 443
		}
		if !panelUp && port != 80 && finderlib.ProbeTCPPort(ip.String(), 80) {
			panelUp = true
			port = 80
		}
		scheme := "https"
		if port == 80 {
			scheme = "http"
		}
		panelURL := fmt.Sprintf("%s://%s:%d", scheme, ip.String(), port)
		if (scheme == "https" && port == 443) || (scheme == "http" && port == 80) {
			panelURL = fmt.Sprintf("%s://%s", scheme, ip.String())
		}
		smbUp := finderlib.ProbeTCPPort(ip.String(), 445)
		writeJSON(w, 200, map[string]any{
			"ip": ip.String(), "online": online, "latencyMs": ms,
			"panelUp": panelUp, "panelURL": panelURL, "panelPort": port, "smbUp": smbUp,
		})
	})
	mux.HandleFunc("POST /api/finder/open-smb", func(w http.ResponseWriter, r *http.Request) {
		if !checkCSRF(w, r) {
			return
		}
		var req struct{ IP string }
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, 400, map[string]string{"error": "JSON inválido"})
			return
		}
		ip, ok := finderlib.IsValidPrivateIPv4(req.IP)
		if !ok {
			writeJSON(w, 400, map[string]string{"error": "IP privada inválida"})
			return
		}
		if err := finderlib.OpenSMB(ip.String()); err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true})
	})
	mux.HandleFunc("POST /api/finder/open-url", func(w http.ResponseWriter, r *http.Request) {
		if !checkCSRF(w, r) {
			return
		}
		var req struct{ URL string }
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, 400, map[string]string{"error": "JSON inválido"})
			return
		}
		cleanURL, ok := finderlib.ValidatePrivatePanelURL(req.URL)
		if !ok {
			writeJSON(w, 400, map[string]string{"error": "URL de panel inválida"})
			return
		}
		if err := finderlib.OpenDefaultBrowser(cleanURL); err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true})
	})
	mux.HandleFunc("POST /api/action", func(w http.ResponseWriter, r *http.Request) {
		if !checkCSRF(w, r) {
			return
		}
		var req struct{ Action string }
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.Action == "sync" {
			triggerSyncNow()
		} else if req.Action == "pause" {
			togglePause()
		}
		writeJSON(w, 200, map[string]any{"ok": true})
	})
	ln, err := net.Listen("tcp", localUIAddr)
	if err != nil {
		return
	}
	srv := &http.Server{Handler: localSecMW(mux), ReadHeaderTimeout: 10 * time.Second, MaxHeaderBytes: 1 << 16}
	localSrvMu.Lock()
	localHTTPSrv = srv
	localSrvMu.Unlock()
	_ = srv.Serve(ln)
}

func cleanupStaleUpdater() {
	cleanupStaleUpdaterDirs(appDataDir(), os.TempDir())
}

func main() {
	if !ensureSingleInstance() {
		signalExistingInstance()
		return
	}
	go cleanupStaleUpdater()
	uiCSRF = genCSRF()
	loadClientConfig()
	go startLocalUI()
	go syncLoop()
	for _, arg := range os.Args[1:] {
		if arg == "--open" {
			time.Sleep(400 * time.Millisecond)
			openBrowser(localUIURL)
		}
	}
	runTrayLoop()
}

//go:embed ui.html
var uiHTML string
