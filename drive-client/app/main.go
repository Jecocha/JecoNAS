//go:build windows

package main

import (
	"crypto/rand"
	"crypto/subtle"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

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
			writeJSON(w, 403, map[string]string{"error": "peticion cross-site bloqueada"})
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
			writeJSON(w, 403, map[string]string{"error": "token CSRF invalido"})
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
		cfgMu.Unlock()
		hasTok := c.Token != ""
		c.Token = "" // Nunca exponer el token Bearer en claro por HTTP
		logMu.Lock()
		ls := append([]LogEntry(nil), syncLogs...)
		logMu.Unlock()
		writeJSON(w, 200, map[string]any{
			"config": c, "hasToken": hasTok, "status": st, "lastRun": lr, "paused": ps, "logs": ls,
		})
	})
	mux.HandleFunc("POST /api/test", func(w http.ResponseWriter, r *http.Request) {
		if !checkCSRF(w, r) {
			return
		}
		var req struct{ ServerURL, Token, Fingerprint string }
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, 400, map[string]string{"error": "JSON invalido"})
			return
		}
		tok := strings.TrimSpace(req.Token)
		if tok == "" {
			cfgMu.Lock()
			tok = appCfg.Token
			cfgMu.Unlock()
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
			writeJSON(w, 400, map[string]string{"error": "JSON invalido"})
			return
		}
		base, err := normalizeServerURL(req.ServerURL)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		if req.IntervalSec < 5 {
			req.IntervalSec = 15
		}
		cfgMu.Lock()
		appCfg.ServerURL = base
		if strings.TrimSpace(req.Token) != "" {
			appCfg.Token = strings.TrimSpace(req.Token)
		}
		appCfg.Fingerprint = strings.ToUpper(strings.TrimSpace(req.Fingerprint))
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
			writeJSON(w, 400, map[string]string{"error": "JSON invalido"})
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
		ps := `Add-Type -AssemblyName System.Windows.Forms; $f = New-Object System.Windows.Forms.FolderBrowserDialog; $f.Description = 'Selecciona la carpeta local para JecoBackUp Drive'; $f.ShowNewFolderButton = $true; $top = New-Object System.Windows.Forms.Form; $top.TopMost = $true; if ($f.ShowDialog($top) -eq 'OK') { [Console]::Out.Write($f.SelectedPath) }`
		cmd := exec.Command(sys32Exe(`WindowsPowerShell\v1.0\powershell.exe`), "-NoProfile", "-STA", "-ExecutionPolicy", "Bypass", "-Command", ps)
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
		out, _ := cmd.Output()
		writeJSON(w, 200, map[string]string{"path": strings.TrimSpace(string(out))})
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
	_ = srv.Serve(ln)
}

func main() {
	if !ensureSingleInstance() {
		openBrowser(localUIURL)
		return
	}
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
