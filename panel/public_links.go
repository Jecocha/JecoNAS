package main

import (
	"archive/zip"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"html"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// ================================================================ ENLACES TEMPORALES DE DESCARGA (/s/{token})

type PublicLink struct {
	ID           string `json:"id"`
	Path         string `json:"path"`
	Name         string `json:"name"`
	IsDir        bool   `json:"isDir"`
	CreatedAt    string `json:"createdAt"`
	ExpiresAt    string `json:"expiresAt,omitempty"`
	MaxDownloads int    `json:"maxDownloads"`
	Downloads    int    `json:"downloads"`
	HasPassword  bool   `json:"hasPassword"`
	PassSalt     string `json:"passSalt,omitempty"`
	PassHash     string `json:"passHash,omitempty"`
}

type linkRangeGrant struct {
	exp    time.Time
	budget int64
	used   int64
}

var (
	linksMu     sync.Mutex
	linksLoaded bool
	publicLinks []PublicLink
	reLinkToken = regexp.MustCompile(`^[a-f0-9]{32}$`)

	linkFailMu      sync.Mutex
	linkFails       = map[string][]time.Time{}
	linkRangeGrants = map[string]linkRangeGrant{}
)

func parseSingleRangeLen(hdr string, fileSize int64) (start int64, reqLen int64, isRange bool) {
	s := strings.ToLower(strings.TrimSpace(hdr))
	if !strings.HasPrefix(s, "bytes=") || strings.Contains(s, ",") {
		return 0, fileSize, false
	}
	spec := strings.TrimPrefix(s, "bytes=")
	parts := strings.SplitN(spec, "-", 2)
	if len(parts) != 2 || parts[0] == "" {
		return 0, fileSize, false
	}
	st, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || st < 0 || st >= fileSize {
		return 0, fileSize, false
	}
	end := fileSize - 1
	if parts[1] != "" {
		e, err := strconv.ParseInt(parts[1], 10, 64)
		if err != nil || e < st {
			return 0, fileSize, false
		}
		if e < end {
			end = e
		}
	}
	return st, (end - st) + 1, true
}

func isContinuationRange(hdr string) bool {
	s := strings.ToLower(strings.TrimSpace(hdr))
	if !strings.HasPrefix(s, "bytes=") || strings.Contains(s, ",") {
		return false
	}
	spec := strings.TrimPrefix(s, "bytes=")
	parts := strings.SplitN(spec, "-", 2)
	if len(parts) != 2 || parts[0] == "" {
		return false
	}
	start, err := strconv.ParseInt(parts[0], 10, 64)
	return err == nil && start > 0
}

func pruneRangeGrantsLocked(token string, now time.Time) {
	if token != "" {
		pfx := token + "|"
		for k := range linkRangeGrants {
			if strings.HasPrefix(k, pfx) {
				delete(linkRangeGrants, k)
			}
		}
	}
	for k, g := range linkRangeGrants {
		if now.After(g.exp) {
			delete(linkRangeGrants, k)
		}
	}
}

func loadLinksLocked() {
	if linksLoaded {
		return
	}
	linksLoaded = true
	if err := loadJSON("public-links.json", &publicLinks); err != nil {
		publicLinks = []PublicLink{}
	}
}

func saveLinksLocked() error {
	if err := saveJSON("public-links.json", publicLinks); err != nil {
		return err
	}
	_ = os.Chmod(filepath.Join(dataDir, "public-links.json"), 0o600)
	return nil
}

func redactLinks(list []PublicLink) []PublicLink {
	out := make([]PublicLink, len(list))
	for i, l := range list {
		c := l
		c.PassSalt = ""
		c.PassHash = ""
		out[i] = c
	}
	return out
}

func isLinkExpired(l PublicLink, now time.Time) bool {
	if l.ExpiresAt == "" {
		return false
	}
	t, err := time.Parse(time.RFC3339, l.ExpiresAt)
	if err != nil {
		return false
	}
	return now.After(t)
}

func getPublicLinks(r *http.Request) (any, error) {
	linksMu.Lock()
	loadLinksLocked()
	out := redactLinks(publicLinks)
	linksMu.Unlock()
	return H{"links": out, "ddnsHostname": currentDDNSHost()}, nil
}

func postPublicLinkCreate(r *http.Request) (any, error) {
	var req struct {
		Path         string `json:"path"`
		ExpireHours  int    `json:"expireHours"`  // 0 = sin caducidad, 1..8760
		MaxDownloads int    `json:"maxDownloads"` // 0 = ilimitado
		Password     string `json:"password"`
	}
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	clean, hostPath, err := resolveSafeReadableDataPath(req.Path, false)
	if err != nil {
		return nil, err
	}
	fi, err := os.Lstat(hostPath)
	if err != nil || fi.Mode()&os.ModeSymlink != 0 {
		return nil, bad("archivo o carpeta no encontrado")
	}
	if req.ExpireHours < 0 || req.ExpireHours > 8760 {
		return nil, bad("caducidad fuera de rango (0 - 8760 horas)")
	}
	if req.MaxDownloads < 0 || req.MaxDownloads > 100000 {
		return nil, bad("límite de descargas inválido")
	}

	tokB := make([]byte, 16)
	if _, err := rand.Read(tokB); err != nil {
		return nil, err
	}
	now := time.Now()
	expStr := ""
	if req.ExpireHours > 0 {
		expStr = now.Add(time.Duration(req.ExpireHours) * time.Hour).UTC().Format(time.RFC3339)
	}
	lnk := PublicLink{
		ID:           hex.EncodeToString(tokB),
		Path:         clean,
		Name:         filepath.Base(clean),
		IsDir:        fi.IsDir(),
		CreatedAt:    now.Format("2006-01-02 15:04"),
		ExpiresAt:    expStr,
		MaxDownloads: req.MaxDownloads,
	}
	if strings.TrimSpace(req.Password) != "" {
		if len(req.Password) < 4 || len(req.Password) > 128 {
			return nil, bad("la contraseña del enlace debe tener entre 4 y 128 caracteres")
		}
		salt := make([]byte, 16)
		_, _ = rand.Read(salt)
		lnk.HasPassword = true
		lnk.PassSalt = hex.EncodeToString(salt)
		lnk.PassHash = hex.EncodeToString(pbkdf2SHA256([]byte(req.Password), salt, 60000, 32))
	}

	linksMu.Lock()
	loadLinksLocked()
	if len(publicLinks) >= 200 {
		linksMu.Unlock()
		return nil, bad("máximo de 200 enlaces activos alcanzado; limpia enlaces caducados")
	}
	publicLinks = append(publicLinks, lnk)
	err = saveLinksLocked()
	linksMu.Unlock()
	if err != nil {
		return nil, err
	}
	lnk.PassSalt = ""
	lnk.PassHash = ""
	return H{"ok": true, "link": lnk}, nil
}

func postPublicLinkDelete(r *http.Request) (any, error) {
	var req struct {
		ID string `json:"id"`
	}
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	linksMu.Lock()
	defer linksMu.Unlock()
	loadLinksLocked()
	var keep []PublicLink
	found := false
	for _, l := range publicLinks {
		if l.ID == req.ID {
			found = true
		} else {
			keep = append(keep, l)
		}
	}
	if !found {
		return nil, bad("enlace no encontrado")
	}
	publicLinks = keep
	pruneRangeGrantsLocked(req.ID, time.Now())
	if err := saveLinksLocked(); err != nil {
		return nil, err
	}
	return H{"ok": true}, nil
}

func postPublicLinkPrune(r *http.Request) (any, error) {
	now := time.Now()
	linksMu.Lock()
	defer linksMu.Unlock()
	loadLinksLocked()
	var keep []PublicLink
	removed := 0
	for _, l := range publicLinks {
		exhausted := l.MaxDownloads > 0 && l.Downloads >= l.MaxDownloads
		if isLinkExpired(l, now) || exhausted {
			pruneRangeGrantsLocked(l.ID, now)
			removed++
			continue
		}
		keep = append(keep, l)
	}
	publicLinks = keep
	if err := saveLinksLocked(); err != nil {
		return nil, err
	}
	return H{"ok": true, "removed": removed}, nil
}

func renderLinkPasswordPage(w http.ResponseWriter, token, name, errMsg string, code int) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	errHTML := ""
	if errMsg != "" {
		errHTML = `<div style="background:#7f1d1d;color:#fecaca;padding:8px 10px;border-radius:4px;margin-bottom:12px;font-size:13px;">` + html.EscapeString(errMsg) + `</div>`
	}
	fmt.Fprintf(w, `<!doctype html><html lang="es"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>Descarga protegida — JecoNAS</title>
<style>body{margin:0;min-height:100vh;display:flex;align-items:center;justify-content:center;background:#0f172a;color:#e2e8f0;font-family:system-ui,Segoe UI,sans-serif;}
.card{background:#1e293b;border:1px solid #334155;border-radius:8px;padding:24px;width:90%%;max-width:380px;box-shadow:0 10px 30px rgba(0,0,0,.4);}
h2{margin:0 0 8px;font-size:18px;color:#38bdf8;}p{margin:0 0 16px;font-size:13px;color:#94a3b8;}
input{width:100%%;box-sizing:border-box;padding:10px;border-radius:5px;border:1px solid #475569;background:#0f172a;color:#f8fafc;margin-bottom:12px;}
button{width:100%%;padding:10px;border:0;border-radius:5px;background:#0284c7;color:#fff;font-weight:600;cursor:pointer;}</style></head>
<body><div class="card"><h2>Enlace protegido — JecoNAS</h2><p>Archivo/Carpeta: <b>%s</b></p>%s
<form method="POST" action="/s/%s"><input type="password" name="password" placeholder="Introduce la contraseña" required autofocus><button type="submit">Descargar</button></form>
</div></body></html>`, html.EscapeString(name), errHTML, html.EscapeString(token))
}

func checkPublicLinkRateLimit(ip string, now time.Time, maxAttempts int) bool {
	linkFailMu.Lock()
	defer linkFailMu.Unlock()
	for k, ts := range linkFails {
		if len(ts) == 0 || now.Sub(ts[len(ts)-1]) > 30*time.Minute {
			delete(linkFails, k)
		}
	}
	var rec []time.Time
	for _, t := range linkFails[ip] {
		if now.Sub(t) < 5*time.Minute {
			rec = append(rec, t)
		}
	}
	linkFails[ip] = rec
	return len(rec) >= maxAttempts
}

func recordPublicLinkFail(ip string, now time.Time) {
	linkFailMu.Lock()
	defer linkFailMu.Unlock()
	if len(linkFails) > 1024 {
		for k, ts := range linkFails {
			if len(ts) == 0 || now.Sub(ts[len(ts)-1]) > 5*time.Minute {
				delete(linkFails, k)
			}
		}
	}
	linkFails[ip] = append(linkFails[ip], now)
}

func handlePublicShareLink(w http.ResponseWriter, r *http.Request) {
	now := time.Now()
	ip := clientIP(r)
	if checkPublicLinkRateLimit(ip, now, 12) {
		http.Error(w, "Demasiados intentos incorrectos. Espera unos minutos.", http.StatusTooManyRequests)
		return
	}
	token := strings.TrimSpace(r.PathValue("token"))
	if !reLinkToken.MatchString(token) {
		recordPublicLinkFail(ip, now)
		http.NotFound(w, r)
		return
	}

	linksMu.Lock()
	loadLinksLocked()
	idx := -1
	for i := range publicLinks {
		if publicLinks[i].ID == token {
			idx = i
			break
		}
	}
	if idx < 0 {
		linksMu.Unlock()
		recordPublicLinkFail(ip, now)
		http.NotFound(w, r)
		return
	}
	lnk := publicLinks[idx]
	grantKey := token + "|" + ip
	gEarly, hasEarlyGrant := linkRangeGrants[grantKey]
	earlyCont := isContinuationRange(r.Header.Get("Range")) && hasEarlyGrant && !now.After(gEarly.exp)
	if isLinkExpired(lnk, now) || (!earlyCont && lnk.MaxDownloads > 0 && lnk.Downloads >= lnk.MaxDownloads) {
		linksMu.Unlock()
		http.Error(w, "Este enlace temporal ha caducado o alcanzó el máximo de descargas.", http.StatusGone)
		return
	}
	linksMu.Unlock()

	if lnk.HasPassword {
		if r.Method != http.MethodPost {
			renderLinkPasswordPage(w, token, lnk.Name, "", http.StatusOK)
			return
		}
		if checkPublicLinkRateLimit(ip, now, 8) {
			http.Error(w, "Demasiados intentos incorrectos. Espera unos minutos.", http.StatusTooManyRequests)
			return
		}

		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		_ = r.ParseForm()
		pass := r.FormValue("password")
		salt, _ := hex.DecodeString(lnk.PassSalt)
		want, _ := hex.DecodeString(lnk.PassHash)
		got := pbkdf2SHA256([]byte(pass), salt, 60000, 32)
		if subtle.ConstantTimeCompare(got, want) != 1 {
			linkFailMu.Lock()
			linkFails[ip] = append(linkFails[ip], now)
			linkFailMu.Unlock()
			time.Sleep(500 * time.Millisecond)
			renderLinkPasswordPage(w, token, lnk.Name, "Contraseña incorrecta.", http.StatusForbidden)
			return
		}
	} else if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}

	_, hostPath, err := resolveSafeReadableDataPath(lnk.Path, false)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	fi, err := os.Lstat(hostPath)
	if err != nil || fi.Mode()&os.ModeSymlink != 0 || (!fi.IsDir() && !fi.Mode().IsRegular()) {
		http.NotFound(w, r)
		return
	}

	// Incrementar contador atómicamente solo en descargas reales (nunca en HEAD ni continuaciones Range > 0 ya autorizadas)
	isHead := r.Method == http.MethodHead
	linksMu.Lock()
	loadLinksLocked()
	pruneRangeGrantsLocked("", now)
	curIdx := -1
	for i := range publicLinks {
		if publicLinks[i].ID == token {
			curIdx = i
			break
		}
	}
	if curIdx < 0 || isLinkExpired(publicLinks[curIdx], now) {
		linksMu.Unlock()
		http.Error(w, "Enlace no disponible o caducado.", http.StatusGone)
		return
	}
	grant, hasGrant := linkRangeGrants[grantKey]
	rStart, rLen, isSingleRange := parseSingleRangeLen(r.Header.Get("Range"), fi.Size())
	isCont := !isHead && !fi.IsDir() && isContinuationRange(r.Header.Get("Range")) && isSingleRange && rStart > 0 && hasGrant && !now.After(grant.exp) && (grant.used+rLen <= grant.budget)
	exhausted := publicLinks[curIdx].MaxDownloads > 0 && publicLinks[curIdx].Downloads >= publicLinks[curIdx].MaxDownloads
	if !isCont && exhausted {
		linksMu.Unlock()
		http.Error(w, "Enlace no disponible o límite alcanzado.", http.StatusGone)
		return
	}
	if !isHead {
		if isCont {
			grant.used += rLen
			linkRangeGrants[grantKey] = grant
		} else {
			publicLinks[curIdx].Downloads++
			if !fi.IsDir() {
				if len(linkRangeGrants) >= 1024 {
					linkRangeGrants = map[string]linkRangeGrant{}
				}
				linkRangeGrants[grantKey] = linkRangeGrant{
					exp:    now.Add(30 * time.Minute),
					budget: fi.Size() + 65536,
					used:   rLen,
				}
			}
			_ = saveLinksLocked()
		}
	}
	linksMu.Unlock()

	safeDisp := strings.Map(func(c rune) rune {
		if c < 32 || c == '"' || c == '\\' || c == ';' {
			return '_'
		}
		return c
	}, lnk.Name)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")

	if !fi.IsDir() {
		f, err := os.OpenFile(hostPath, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer f.Close()
		if fst, err := f.Stat(); err != nil || !fst.Mode().IsRegular() {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", safeDisp))
		http.ServeContent(w, r, safeDisp, fi.ModTime(), f)
		return
	}

	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", safeDisp+".zip"))
	if isHead {
		w.WriteHeader(http.StatusOK)
		return
	}
	zw := zip.NewWriter(w)
	defer zw.Close()

	entries := 0
	var addDir func(dirPath, zipRel string, depth int)
	addDir = func(dirPath, zipRel string, depth int) {
		if depth > 16 || entries >= 10000 {
			return
		}
		des, err := os.ReadDir(dirPath)
		if err != nil {
			return
		}
		for _, d := range des {
			if d.Type()&os.ModeSymlink != 0 || d.Name() == ".snapshots" || strings.HasPrefix(d.Name(), ".jn-") {
				continue
			}
			full := filepath.Join(dirPath, d.Name())
			lfi, err := os.Lstat(full)
			if err != nil || lfi.Mode()&os.ModeSymlink != 0 {
				continue
			}
			rel := d.Name()
			if zipRel != "" {
				rel = zipRel + "/" + d.Name()
			}
			if lfi.IsDir() {
				addDir(full, rel, depth+1)
				continue
			}
			if !lfi.Mode().IsRegular() {
				continue
			}
			entries++
			if entries > 10000 {
				return
			}
			hdr, err := zip.FileInfoHeader(lfi)
			if err != nil {
				continue
			}
			hdr.Name = rel
			hdr.Method = zip.Deflate
			wr, err := zw.CreateHeader(hdr)
			if err != nil {
				continue
			}
			f, err := os.Open(full)
			if err != nil {
				continue
			}
			_, _ = io.Copy(wr, f)
			_ = f.Close()
		}
	}
	addDir(hostPath, "", 0)
}
