package main

// JecoNAS Sync — servidor ligero de sincronización estilo Synology Drive / ShareSync
// Integrado en jeconas-panel (0 MB extra en NAND, ~3-5 MB RAM, HTTPS + Bearer token + SHA-256).

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

type DriveFolder struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Path        string   `json:"path"`
	ReadOnly    bool     `json:"readOnly"`
	MaxVersions int      `json:"maxVersions"`
	Excludes    []string `json:"excludes,omitempty"`
}

type DriveDevice struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	TokenHash string `json:"tokenHash"` // SHA-256 hex, nunca se guarda el token en claro
	LastIP    string `json:"lastIP"`
	LastSeen  string `json:"lastSeen"`
	CreatedAt string `json:"createdAt"`
}

type DriveConfig struct {
	Enabled bool          `json:"enabled"`
	Folders []DriveFolder `json:"folders"`
	Devices []DriveDevice `json:"devices"`
	Peers   []DrivePeer   `json:"peers,omitempty"`
}

type DriveEvent struct {
	Time   string `json:"time"`
	Device string `json:"device"`
	Folder string `json:"folder"`
	Action string `json:"action"` // upload | download | delete
	Path   string `json:"path"`
	Size   int64  `json:"size"`
}

type DriveManifestEntry struct {
	Rel    string `json:"rel"`
	Size   int64  `json:"size"`
	Mtime  int64  `json:"mtime"`
	SHA256 string `json:"sha256"`
}

type hashCacheEntry struct {
	size  int64
	mtime int64
	sha   string
}

type driveDevRuntime struct {
	LastIP   string `json:"lastIP"`
	LastSeen string `json:"lastSeen"`
}

// SyncClientVersion permite desacoplar la versión del cliente Windows JecoNAS Sync
// respecto a la versión del OS (-ldflags "-X main.SyncClientVersion=...") o mediante sidecar.
var SyncClientVersion = ""

var (
	driveMu        sync.Mutex
	driveEvents    []DriveEvent
	driveDevStatus = map[string]driveDevRuntime{}
	driveHashMu    sync.Mutex
	driveHashCache = map[string]hashCacheEntry{}
	driveFailMu    sync.Mutex
	driveFailMap   = map[string][]time.Time{}
	reDriveName    = regexp.MustCompile(`^[a-zA-Z0-9._ -]{1,48}$`)
)

func loadDriveConfigLocked() DriveConfig {
	var c DriveConfig
	if err := loadJSON("drive.json", &c); err != nil {
		c = DriveConfig{Enabled: false}
	}
	return c
}

func saveDriveConfigLocked(c DriveConfig) error {
	return saveJSON("drive.json", c)
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func randomDriveToken() (string, error) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return "jn_" + hex.EncodeToString(b), nil
}

func serverCertFingerprint() string {
	certFile := "tls.crt"
	if loadACMEConfig().Enabled {
		if _, err := os.Stat(filepath.Join(dataDir, "acme.crt")); err == nil {
			certFile = "acme.crt"
		}
	}
	pemBytes, err := os.ReadFile(filepath.Join(dataDir, certFile))
	if err != nil {
		return ""
	}
	blk, _ := pem.Decode(pemBytes)
	if blk == nil {
		return ""
	}
	sum := sha256.Sum256(blk.Bytes)
	parts := make([]string, len(sum))
	for i, b := range sum {
		parts[i] = fmt.Sprintf("%02X", b)
	}
	return strings.Join(parts, ":")
}

func recordDriveEvent(device, folder, action, rel string, size int64) {
	driveMu.Lock()
	defer driveMu.Unlock()
	driveEvents = append([]DriveEvent{{
		Time:   time.Now().Format("2006-01-02 15:04:05"),
		Device: device,
		Folder: folder,
		Action: action,
		Path:   rel,
		Size:   size,
	}}, driveEvents...)
	if len(driveEvents) > 100 {
		driveEvents = driveEvents[:100]
	}
}

func isValidDriveFolderPath(p string) bool {
	p = filepath.Clean(p)
	if !strings.HasPrefix(p, "/") || p == "/" || strings.Contains(p, "..") {
		return false
	}
	if mock {
		return true
	}
	// Evitar directorios críticos del sistema / NAND raíz
	for _, badPfx := range []string{"/etc", "/bin", "/sbin", "/usr", "/lib", "/proc", "/sys", "/dev", "/run", "/boot", "/root", "/var"} {
		if p == badPfx || strings.HasPrefix(p, badPfx+"/") {
			return false
		}
	}
	return isOnNonRootMount(p)
}

// ---------------------------------------------------------------- ADMIN WEB API

func getDriveAdmin(r *http.Request) (any, error) {
	driveMu.Lock()
	cfg := loadDriveConfigLocked()
	evs := append([]DriveEvent(nil), driveEvents...)
	rtSnap := make(map[string]driveDevRuntime, len(driveDevStatus))
	for k, v := range driveDevStatus {
		rtSnap[k] = v
	}
	driveMu.Unlock()

	pubDevs := make([]H, 0, len(cfg.Devices))
	for _, d := range cfg.Devices {
		lastIP, lastSeen := d.LastIP, d.LastSeen
		if rt, ok := rtSnap[d.ID]; ok {
			if rt.LastIP != "" {
				lastIP = rt.LastIP
			}
			if rt.LastSeen != "" {
				lastSeen = rt.LastSeen
			}
		}
		pubDevs = append(pubDevs, H{
			"id":        d.ID,
			"name":      d.Name,
			"lastIP":    lastIP,
			"lastSeen":  lastSeen,
			"createdAt": d.CreatedAt,
		})
	}
	return H{
		"enabled":     cfg.Enabled,
		"folders":     cfg.Folders,
		"devices":     pubDevs,
		"peers":       publicDrivePeers(cfg.Peers),
		"events":      evs,
		"fingerprint": serverCertFingerprint(),
		"winClient":   driveWinClientInfo(),
		"hostname":    getHostname(),
	}, nil
}

func postDriveToggle(r *http.Request) (any, error) {
	var req struct {
		Enabled bool `json:"enabled"`
	}
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	driveMu.Lock()
	defer driveMu.Unlock()
	cfg := loadDriveConfigLocked()
	cfg.Enabled = req.Enabled
	if err := saveDriveConfigLocked(cfg); err != nil {
		return nil, err
	}
	logCmd(fmt.Sprintf("JecoNAS Sync %s", map[bool]string{true: "activado", false: "desactivado"}[req.Enabled]))
	return H{"ok": true, "enabled": cfg.Enabled}, nil
}

func postDriveFolderSave(r *http.Request) (any, error) {
	var req struct {
		ID          string   `json:"id"`
		Name        string   `json:"name"`
		Path        string   `json:"path"`
		ReadOnly    bool     `json:"readOnly"`
		MaxVersions int      `json:"maxVersions"`
		Excludes    []string `json:"excludes"`
	}
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	req.Name = strings.TrimSpace(req.Name)
	req.Path = filepath.Clean(strings.TrimSpace(req.Path))
	if !reDriveName.MatchString(req.Name) {
		return nil, bad("nombre de carpeta inválido (usa letras, números, espacios, _, -, .)")
	}
	if !isValidDriveFolderPath(req.Path) {
		return nil, bad("ruta inválida o fuera de un volumen de datos montado")
	}
	if !mock {
		st, err := os.Stat(req.Path)
		if err != nil || !st.IsDir() {
			return nil, bad("la carpeta no existe en el NAS: %s", req.Path)
		}
	}
	if req.MaxVersions < 0 || req.MaxVersions > 50 {
		return nil, bad("versiones fuera de rango (0-50)")
	}
	excl := cleanExcludes(req.Excludes)
	driveMu.Lock()
	defer driveMu.Unlock()
	cfg := loadDriveConfigLocked()
	updated := false
	for i := range cfg.Folders {
		if req.ID != "" && cfg.Folders[i].ID == req.ID {
			cfg.Folders[i].Name = req.Name
			cfg.Folders[i].Path = req.Path
			cfg.Folders[i].ReadOnly = req.ReadOnly
			cfg.Folders[i].MaxVersions = req.MaxVersions
			cfg.Folders[i].Excludes = excl
			updated = true
			break
		}
	}
	if !updated {
		if len(cfg.Folders) >= 32 {
			return nil, bad("máximo 32 carpetas sincronizadas")
		}
		cfg.Folders = append(cfg.Folders, DriveFolder{
			ID:          "fld_" + newID(),
			Name:        req.Name,
			Path:        req.Path,
			ReadOnly:    req.ReadOnly,
			MaxVersions: req.MaxVersions,
			Excludes:    excl,
		})
	}
	if err := saveDriveConfigLocked(cfg); err != nil {
		return nil, err
	}
	return H{"ok": true, "folders": cfg.Folders}, nil
}

func postDriveFolderDelete(r *http.Request) (any, error) {
	var req struct {
		ID string `json:"id"`
	}
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	driveMu.Lock()
	defer driveMu.Unlock()
	cfg := loadDriveConfigLocked()
	var out []DriveFolder
	for _, f := range cfg.Folders {
		if f.ID != req.ID {
			out = append(out, f)
		}
	}
	cfg.Folders = out
	if err := saveDriveConfigLocked(cfg); err != nil {
		return nil, err
	}
	return H{"ok": true}, nil
}

func postDriveDeviceCreate(r *http.Request) (any, error) {
	var req struct {
		Name string `json:"name"`
	}
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	req.Name = strings.TrimSpace(req.Name)
	if !reDriveName.MatchString(req.Name) {
		return nil, bad("nombre de dispositivo inválido")
	}
	tok, err := randomDriveToken()
	if err != nil {
		return nil, err
	}
	dev := DriveDevice{
		ID:        "dev_" + newID(),
		Name:      req.Name,
		TokenHash: sha256Hex(tok),
		CreatedAt: time.Now().Format("2006-01-02 15:04"),
	}
	driveMu.Lock()
	defer driveMu.Unlock()
	cfg := loadDriveConfigLocked()
	if len(cfg.Devices) >= 32 {
		return nil, bad("máximo 32 dispositivos vinculados")
	}
	cfg.Devices = append(cfg.Devices, dev)
	if err := saveDriveConfigLocked(cfg); err != nil {
		return nil, err
	}
	logCmd("JecoNAS Sync: nuevo dispositivo vinculado: " + req.Name)
	return H{
		"ok":          true,
		"id":          dev.ID,
		"name":        dev.Name,
		"token":       tok,
		"fingerprint": serverCertFingerprint(),
	}, nil
}

func postDriveDeviceRevoke(r *http.Request) (any, error) {
	var req struct {
		ID string `json:"id"`
	}
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	driveMu.Lock()
	defer driveMu.Unlock()
	cfg := loadDriveConfigLocked()
	var out []DriveDevice
	for _, d := range cfg.Devices {
		if d.ID != req.ID {
			out = append(out, d)
		}
	}
	cfg.Devices = out
	delete(driveDevStatus, req.ID)
	if err := saveDriveConfigLocked(cfg); err != nil {
		return nil, err
	}
	return H{"ok": true}, nil
}

// ---------------------------------------------------------------- SYNC CLIENT PROTOCOL (Bearer token)

func driveRateLimited(ip string) bool {
	driveFailMu.Lock()
	defer driveFailMu.Unlock()
	cut := time.Now().Add(-5 * time.Minute)
	var recent []time.Time
	for _, ts := range driveFailMap[ip] {
		if ts.After(cut) {
			recent = append(recent, ts)
		}
	}
	if len(recent) == 0 {
		delete(driveFailMap, ip)
		return false
	}
	driveFailMap[ip] = recent
	return len(recent) >= 15
}

func recordDriveAuthFail(ip string) {
	driveFailMu.Lock()
	defer driveFailMu.Unlock()
	if len(driveFailMap) > 1024 {
		cut := time.Now().Add(-5 * time.Minute)
		for k, list := range driveFailMap {
			if len(list) == 0 || list[len(list)-1].Before(cut) {
				delete(driveFailMap, k)
			}
		}
		if len(driveFailMap) > 1024 {
			driveFailMap = map[string][]time.Time{}
		}
	}
	driveFailMap[ip] = append(driveFailMap[ip], time.Now())
}

func authenticateDriveClient(w http.ResponseWriter, r *http.Request) (*DriveDevice, DriveConfig, bool) {
	ip := driveClientIP(r)
	if driveRateLimited(ip) {
		writeJSON(w, 429, H{"error": "demasiados intentos fallidos"})
		return nil, DriveConfig{}, false
	}
	authz := r.Header.Get("Authorization")
	if !strings.HasPrefix(authz, "Bearer ") {
		recordDriveAuthFail(ip)
		writeJSON(w, 401, H{"error": "token Bearer requerido"})
		return nil, DriveConfig{}, false
	}
	tok := strings.TrimSpace(strings.TrimPrefix(authz, "Bearer "))
	if len(tok) < 16 || len(tok) > 128 {
		recordDriveAuthFail(ip)
		writeJSON(w, 401, H{"error": "token inválido"})
		return nil, DriveConfig{}, false
	}
	wantHash := sha256Hex(tok)

	driveMu.Lock()
	cfg := loadDriveConfigLocked()
	if !cfg.Enabled {
		driveMu.Unlock()
		writeJSON(w, 503, H{"error": "JecoNAS Sync está desactivado en el NAS"})
		return nil, DriveConfig{}, false
	}
	var matched *DriveDevice
	for i := range cfg.Devices {
		if subtle.ConstantTimeCompare([]byte(cfg.Devices[i].TokenHash), []byte(wantHash)) == 1 {
			nowStr := time.Now().Format("2006-01-02 15:04:05")
			// Mantener LastIP/LastSeen en RAM/tmpfs sin reescribir drive.json en NAND cada minuto
			rt := driveDevStatus[cfg.Devices[i].ID]
			if rt.LastIP != ip || rt.LastSeen[:min(16, len(rt.LastSeen))] != nowStr[:16] {
				rt = driveDevRuntime{LastIP: ip, LastSeen: nowStr}
				driveDevStatus[cfg.Devices[i].ID] = rt
				if !mock {
					_ = os.MkdirAll("/run/jeconas", 0o755)
					if raw, err := json.Marshal(driveDevStatus); err == nil {
						_ = os.WriteFile("/run/jeconas/drive-status.json", raw, 0o600)
					}
				}
			}
			d := cfg.Devices[i]
			d.LastIP = rt.LastIP
			d.LastSeen = rt.LastSeen
			matched = &d
			break
		}
	}
	driveMu.Unlock()

	if matched == nil {
		recordDriveAuthFail(ip)
		writeJSON(w, 401, H{"error": "token revocado o inválido"})
		return nil, DriveConfig{}, false
	}
	return matched, cfg, true
}

func findDriveFolder(cfg DriveConfig, id string) (*DriveFolder, bool) {
	for i := range cfg.Folders {
		if cfg.Folders[i].ID == id {
			f := cfg.Folders[i]
			return &f, true
		}
	}
	return nil, false
}

func isIgnoredRelPath(rel string) bool {
	parts := strings.Split(rel, "/")
	for _, seg := range parts {
		if seg == "" || seg == "." || seg == ".." ||
			seg == ".recycle" || seg == ".snapshots" || seg == ".#snapshot" || seg == ".jbd-versions" ||
			strings.HasPrefix(seg, ".jbd.") || strings.HasSuffix(seg, ".jbd.tmp") {
			return true
		}
	}
	return false
}

func resolveDriveFile(rootPath, rel string) (string, string, error) {
	if rel == "" || strings.HasPrefix(rel, "/") || strings.Contains(rel, "\x00") || strings.Contains(rel, "\\") {
		return "", "", errors.New("ruta relativa inválida")
	}
	for _, seg := range strings.Split(rel, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return "", "", errors.New("path traversal o segmento inválido")
		}
	}
	cleanRel := filepath.ToSlash(filepath.Clean("/" + rel))
	cleanRel = strings.TrimPrefix(cleanRel, "/")
	if cleanRel == "" || cleanRel == "." || isIgnoredRelPath(cleanRel) {
		return "", "", errors.New("ruta relativa prohibida")
	}
	rootReal, err := filepath.EvalSymlinks(rootPath)
	if err != nil {
		return "", "", errors.New("carpeta raíz no accesible")
	}
	full := filepath.Join(rootReal, filepath.FromSlash(cleanRel))
	if full != rootReal && !strings.HasPrefix(full, rootReal+string(os.PathSeparator)) {
		return "", "", errors.New("ruta fuera de la carpeta sincronizada")
	}
	// Verificar que ningún componente existente sea un symlink fuera de rootReal
	cur := full
	for {
		if st, err := os.Lstat(cur); err == nil {
			if st.Mode()&os.ModeSymlink != 0 {
				return "", "", errors.New("enlaces simbólicos no permitidos")
			}
			realCur, err := filepath.EvalSymlinks(cur)
			if err != nil || (realCur != rootReal && !strings.HasPrefix(realCur, rootReal+string(os.PathSeparator))) {
				return "", "", errors.New("escape de ruta detectado")
			}
			break
		}
		parent := filepath.Dir(cur)
		if parent == cur || parent == rootReal {
			break
		}
		cur = parent
	}
	return full, cleanRel, nil
}

func cachedFileSHA256(fullPath string, size, mtime int64) (string, error) {
	driveHashMu.Lock()
	if e, ok := driveHashCache[fullPath]; ok && e.size == size && e.mtime == mtime {
		driveHashMu.Unlock()
		return e.sha, nil
	}
	driveHashMu.Unlock()

	f, err := os.OpenFile(fullPath, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	sum := hex.EncodeToString(h.Sum(nil))

	driveHashMu.Lock()
	if len(driveHashCache) > 50000 {
		driveHashCache = map[string]hashCacheEntry{}
	}
	driveHashCache[fullPath] = hashCacheEntry{size: size, mtime: mtime, sha: sum}
	driveHashMu.Unlock()
	return sum, nil
}

func effectiveSyncClientVersion() string {
	if v := strings.TrimSpace(SyncClientVersion); v != "" {
		return v
	}
	if !mock {
		if v := readFileTrim(driveWinClientVersionPath); v != "" {
			return v
		}
	}
	return Version
}

func handleDriveSyncInfo(w http.ResponseWriter, r *http.Request) {
	dev, cfg, ok := authenticateDriveClient(w, r)
	if !ok {
		return
	}
	clientSha, _ := driveWinClientInfo()["sha256"].(string)
	writeJSON(w, 200, H{
		"ok":            true,
		"product":       "JecoNAS Sync",
		"version":       Version,
		"clientVersion": effectiveSyncClientVersion(),
		"clientSha256":  clientSha,
		"hostname":      getHostname(),
		"device":        dev.Name,
		"folders":       cfg.Folders,
	})
}

func handleDriveSyncClient(w http.ResponseWriter, r *http.Request) {
	if _, _, ok := authenticateDriveClient(w, r); !ok {
		return
	}
	handleDriveWinClientDownload(w, r)
}

func handleDriveSyncManifest(w http.ResponseWriter, r *http.Request) {
	_, cfg, ok := authenticateDriveClient(w, r)
	if !ok {
		return
	}
	fld, ok := findDriveFolder(cfg, r.URL.Query().Get("folder"))
	if !ok {
		writeJSON(w, 404, H{"error": "carpeta no encontrada"})
		return
	}
	rootReal, err := filepath.EvalSymlinks(fld.Path)
	if err != nil {
		writeJSON(w, 404, H{"error": "carpeta no montada"})
		return
	}
	var entries []DriveManifestEntry
	_ = filepath.WalkDir(rootReal, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if path == rootReal {
			return nil
		}
		rel, err := filepath.Rel(rootReal, path)
		if err != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if isIgnoredRelPath(rel) || matchesDriveExclude(rel, fld.Excludes) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		sha, err := cachedFileSHA256(path, info.Size(), info.ModTime().Unix())
		if err != nil {
			return nil
		}
		entries = append(entries, DriveManifestEntry{
			Rel:    rel,
			Size:   info.Size(),
			Mtime:  info.ModTime().Unix(),
			SHA256: sha,
		})
		return nil
	})
	sort.Slice(entries, func(i, j int) bool { return entries[i].Rel < entries[j].Rel })
	writeJSON(w, 200, H{"folder": fld.ID, "entries": entries})
}

func handleDriveSyncFileGet(w http.ResponseWriter, r *http.Request) {
	dev, cfg, ok := authenticateDriveClient(w, r)
	if !ok {
		return
	}
	fld, ok := findDriveFolder(cfg, r.URL.Query().Get("folder"))
	if !ok {
		writeJSON(w, 404, H{"error": "carpeta no encontrada"})
		return
	}
	full, rel, err := resolveDriveFile(fld.Path, r.URL.Query().Get("rel"))
	if err != nil {
		writeJSON(w, 400, H{"error": err.Error()})
		return
	}
	if matchesDriveExclude(rel, fld.Excludes) {
		writeJSON(w, 403, H{"error": "archivo excluido por filtro de carpeta"})
		return
	}
	f, err := os.Open(full)
	if err != nil {
		writeJSON(w, 404, H{"error": "archivo no encontrado"})
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		writeJSON(w, 404, H{"error": "archivo no válido"})
		return
	}
	recordDriveEvent(dev.Name, fld.Name, "download", rel, st.Size())
	w.Header().Set("X-Drive-Mtime", strconv.FormatInt(st.ModTime().Unix(), 10))
	http.ServeContent(w, r, filepath.Base(full), st.ModTime(), f)
}

func handleDriveSyncFilePut(w http.ResponseWriter, r *http.Request) {
	dev, cfg, ok := authenticateDriveClient(w, r)
	if !ok {
		return
	}
	fld, ok := findDriveFolder(cfg, r.URL.Query().Get("folder"))
	if !ok {
		writeJSON(w, 404, H{"error": "carpeta no encontrada"})
		return
	}
	if fld.ReadOnly {
		writeJSON(w, 403, H{"error": "carpeta en modo solo lectura"})
		return
	}
	full, rel, err := resolveDriveFile(fld.Path, r.URL.Query().Get("rel"))
	if err != nil {
		writeJSON(w, 400, H{"error": err.Error()})
		return
	}
	if matchesDriveExclude(rel, fld.Excludes) {
		writeJSON(w, 403, H{"error": "archivo excluido por filtro de carpeta"})
		return
	}
	parent := filepath.Dir(full)
	if err := os.MkdirAll(parent, 0o775); err != nil {
		writeJSON(w, 500, H{"error": "no se pudo crear directorio"})
		return
	}
	tmp, err := os.CreateTemp(parent, ".jbd.tmp.*")
	if err != nil {
		writeJSON(w, 500, H{"error": "no se pudo crear archivo temporal"})
		return
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if !mock {
		var sf syscall.Statfs_t
		if err := syscall.Statfs(parent, &sf); err == nil {
			avail := sf.Bavail * uint64(sf.Bsize)
			if avail < 64<<20 {
				_ = tmp.Close()
				writeJSON(w, 507, H{"error": "espacio insuficiente en el volumen de destino"})
				return
			}
		}
	}
	const maxDriveUploadBytes = int64(4) << 30 // 4 GiB max por archivo
	r.Body = http.MaxBytesReader(w, r.Body, maxDriveUploadBytes)
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, h), r.Body)
	if err != nil {
		_ = tmp.Close()
		writeJSON(w, 500, H{"error": "error recibiendo archivo"})
		return
	}
	if err := tmp.Close(); err != nil {
		writeJSON(w, 500, H{"error": "error cerrando archivo"})
		return
	}
	_ = os.Chmod(tmpPath, 0o664)
	if ms := r.URL.Query().Get("mtime"); ms != "" {
		if sec, err := strconv.ParseInt(ms, 10, 64); err == nil && sec > 946684800 && sec < 4102444800 {
			mt := time.Unix(sec, 0)
			_ = os.Chtimes(tmpPath, mt, mt)
		}
	}
	if fld.MaxVersions > 0 {
		if rootReal, err := filepath.EvalSymlinks(fld.Path); err == nil {
			archiveDriveVersion(rootReal, full, rel, fld.MaxVersions)
		}
	}
	if err := os.Rename(tmpPath, full); err != nil {
		writeJSON(w, 500, H{"error": "error guardando archivo"})
		return
	}
	cleanup = false
	st, _ := os.Stat(full)
	mt := time.Now().Unix()
	if st != nil {
		mt = st.ModTime().Unix()
	}
	sum := hex.EncodeToString(h.Sum(nil))
	driveHashMu.Lock()
	driveHashCache[full] = hashCacheEntry{size: n, mtime: mt, sha: sum}
	driveHashMu.Unlock()

	recordDriveEvent(dev.Name, fld.Name, "upload", rel, n)
	writeJSON(w, 200, H{"ok": true, "size": n, "mtime": mt, "sha256": sum})
}

func handleDriveSyncFileDelete(w http.ResponseWriter, r *http.Request) {
	dev, cfg, ok := authenticateDriveClient(w, r)
	if !ok {
		return
	}
	fld, ok := findDriveFolder(cfg, r.URL.Query().Get("folder"))
	if !ok {
		writeJSON(w, 404, H{"error": "carpeta no encontrada"})
		return
	}
	if fld.ReadOnly {
		writeJSON(w, 403, H{"error": "carpeta en modo solo lectura"})
		return
	}
	full, rel, err := resolveDriveFile(fld.Path, r.URL.Query().Get("rel"))
	if err != nil {
		writeJSON(w, 400, H{"error": err.Error()})
		return
	}
	if matchesDriveExclude(rel, fld.Excludes) {
		writeJSON(w, 403, H{"error": "archivo excluido por filtro de carpeta"})
		return
	}
	if fld.MaxVersions > 0 {
		if rootReal, err := filepath.EvalSymlinks(fld.Path); err == nil {
			archiveDriveVersion(rootReal, full, rel, fld.MaxVersions)
		}
	}
	if err := os.Remove(full); err != nil && !os.IsNotExist(err) {
		writeJSON(w, 500, H{"error": "no se pudo eliminar el archivo"})
		return
	}
	driveHashMu.Lock()
	delete(driveHashCache, full)
	driveHashMu.Unlock()

	// Limpiar directorios padres vacíos sin tocar la raíz
	rootReal, _ := filepath.EvalSymlinks(fld.Path)
	for cur := filepath.Dir(full); cur != rootReal && strings.HasPrefix(cur, rootReal+string(os.PathSeparator)); cur = filepath.Dir(cur) {
		if err := os.Remove(cur); err != nil {
			break
		}
	}
	recordDriveEvent(dev.Name, fld.Name, "delete", rel, 0)
	writeJSON(w, 200, H{"ok": true})
}

func driveClientIP(r *http.Request) string {
	if h, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return h
	}
	return r.RemoteAddr
}


// ---------------------------------------------------------------- VERSIONES DE ARCHIVO (EXPLORAR Y RESTAURAR)

type DriveVersionItem struct {
	VerRel  string `json:"verRel"`
	OrigRel string `json:"origRel"`
	Version string `json:"version"`
	Size    int64  `json:"size"`
	ModTime string `json:"modTime"`
}

func resolveDriveVersionPath(rootPath, verRel string) (string, string, error) {
	if verRel == "" || strings.HasPrefix(verRel, "/") || strings.Contains(verRel, "\x00") || strings.Contains(verRel, "\\") {
		return "", "", errors.New("ruta de versión inválida")
	}
	for _, seg := range strings.Split(verRel, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return "", "", errors.New("path traversal en versión")
		}
	}
	rootReal, err := filepath.EvalSymlinks(rootPath)
	if err != nil {
		return "", "", errors.New("carpeta no accesible")
	}
	verRoot := filepath.Join(rootReal, ".jbd-versions")
	full := filepath.Join(verRoot, filepath.FromSlash(verRel))
	if !strings.HasPrefix(full, verRoot+string(os.PathSeparator)) {
		return "", "", errors.New("escape de directorio de versiones")
	}
	st, err := os.Lstat(full)
	if err != nil || st.Mode()&os.ModeSymlink != 0 || !st.Mode().IsRegular() {
		return "", "", errors.New("versión no encontrada")
	}
	return full, rootReal, nil
}

func origRelFromVerRel(verRel string) string {
	dir := filepath.ToSlash(filepath.Dir(verRel))
	base := filepath.Base(verRel)
	if idx := strings.LastIndex(base, ".v"); idx > 0 {
		base = base[:idx]
	}
	if dir == "." || dir == "" {
		return base
	}
	return dir + "/" + base
}

func getDriveVersions(r *http.Request) (any, error) {
	fid := r.URL.Query().Get("folder")
	driveMu.Lock()
	cfg := loadDriveConfigLocked()
	driveMu.Unlock()
	fld, ok := findDriveFolder(cfg, fid)
	if !ok {
		return nil, bad("carpeta no encontrada")
	}
	rootReal, err := filepath.EvalSymlinks(fld.Path)
	if err != nil {
		return H{"folder": fld, "versions": []DriveVersionItem{}}, nil
	}
	verRoot := filepath.Join(rootReal, ".jbd-versions")
	var items []DriveVersionItem
	_ = filepath.WalkDir(verRoot, func(path string, d fs.DirEntry, err error) error {
		if err != nil || path == verRoot || d.IsDir() || d.Type()&os.ModeSymlink != 0 || !d.Type().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(verRoot, path)
		if err != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		info, err := d.Info()
		if err != nil {
			return nil
		}
		base := filepath.Base(rel)
		verTag := ""
		if idx := strings.LastIndex(base, ".v"); idx > 0 {
			verTag = base[idx+2:]
		}
		items = append(items, DriveVersionItem{
			VerRel:  rel,
			OrigRel: origRelFromVerRel(rel),
			Version: verTag,
			Size:    info.Size(),
			ModTime: info.ModTime().Format("2006-01-02 15:04:05"),
		})
		return nil
	})
	sort.Slice(items, func(i, j int) bool { return items[i].ModTime > items[j].ModTime })
	if len(items) > 200 {
		items = items[:200]
	}
	return H{"folder": fld, "versions": items}, nil
}

func postDriveVersionRestore(r *http.Request) (any, error) {
	var req struct {
		FolderID string `json:"folderID"`
		VerRel   string `json:"verRel"`
	}
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	driveMu.Lock()
	cfg := loadDriveConfigLocked()
	driveMu.Unlock()
	fld, ok := findDriveFolder(cfg, req.FolderID)
	if !ok {
		return nil, bad("carpeta no encontrada")
	}
	srcFull, rootReal, err := resolveDriveVersionPath(fld.Path, req.VerRel)
	if err != nil {
		return nil, bad("%s", err.Error())
	}
	origRel := origRelFromVerRel(req.VerRel)
	dstFull, cleanOrig, err := resolveDriveFile(fld.Path, origRel)
	if err != nil {
		return nil, bad("%s", err.Error())
	}
	if err := os.MkdirAll(filepath.Dir(dstFull), 0o775); err != nil {
		return nil, err
	}
	if fld.MaxVersions > 0 {
		archiveDriveVersion(rootReal, dstFull, cleanOrig, fld.MaxVersions)
	}
	sf, err := os.Open(srcFull)
	if err != nil {
		return nil, err
	}
	defer sf.Close()
	tmp, err := os.CreateTemp(filepath.Dir(dstFull), ".jbd.tmp.*")
	if err != nil {
		return nil, err
	}
	tmpPath := tmp.Name()
	if _, err := io.Copy(tmp, sf); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return nil, err
	}
	_ = tmp.Chmod(0o664)
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return nil, err
	}
	if err := os.Rename(tmpPath, dstFull); err != nil {
		_ = os.Remove(tmpPath)
		return nil, err
	}
	recordDriveEvent("Panel Web", fld.Name, "restore", cleanOrig, 0)
	return H{"ok": true, "restored": cleanOrig}, nil
}

func postDriveVersionDelete(r *http.Request) (any, error) {
	var req struct {
		FolderID string `json:"folderID"`
		VerRel   string `json:"verRel"`
	}
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	driveMu.Lock()
	cfg := loadDriveConfigLocked()
	driveMu.Unlock()
	fld, ok := findDriveFolder(cfg, req.FolderID)
	if !ok {
		return nil, bad("carpeta no encontrada")
	}
	srcFull, _, err := resolveDriveVersionPath(fld.Path, req.VerRel)
	if err != nil {
		return nil, bad("%s", err.Error())
	}
	if err := os.Remove(srcFull); err != nil {
		return nil, err
	}
	return H{"ok": true}, nil
}

const (
	driveWinClientPath        = "/usr/share/jeconas/JecoNAS-Sync-Setup.exe"
	driveWinClientVersionPath = "/usr/share/jeconas/JecoNAS-Sync-Setup.version"
	driveWinClientLegacyPath  = "/usr/share/jeconas/JecoBackUpDrive-Setup.exe"
)

var (
	driveWinOnce sync.Once
	driveWinMeta H
)

func resolveDriveWinClientFile() string {
	for _, p := range []string{driveWinClientPath, driveWinClientLegacyPath} {
		info, err := os.Lstat(p)
		if err == nil && info.Mode()&os.ModeSymlink == 0 && info.Mode().IsRegular() {
			return p
		}
	}
	return ""
}

func driveWinClientInfo() H {
	driveWinOnce.Do(func() {
		if mock {
			driveWinMeta = H{
				"available": true,
				"filename":  "JecoNAS-Sync-Setup.exe",
				"size":      int64(8681472),
				"sha256":    "mock-sha256",
			}
			return
		}
		p := resolveDriveWinClientFile()
		if p == "" {
			driveWinMeta = H{"available": false}
			return
		}
		info, err := os.Lstat(p)
		if err != nil {
			driveWinMeta = H{"available": false}
			return
		}
		sum, err := fileSHA256(p)
		if err != nil {
			driveWinMeta = H{"available": false}
			return
		}
		driveWinMeta = H{
			"available": true,
			"filename":  "JecoNAS-Sync-Setup.exe",
			"version":   effectiveSyncClientVersion(),
			"size":      info.Size(),
			"sha256":    sum,
		}
	})
	return driveWinMeta
}

func handleDriveWinClientDownload(w http.ResponseWriter, r *http.Request) {
	if mock {
		w.Header().Set("Content-Type", "application/vnd.microsoft.portable-executable")
		w.Header().Set("Content-Disposition", `attachment; filename="JecoNAS-Sync-Setup.exe"`)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write([]byte("MZ-mock-JecoNAS-Sync-Setup"))
		return
	}
	p := resolveDriveWinClientFile()
	if p == "" {
		writeJSON(w, 404, H{"error": "instalador Windows no disponible en el firmware"})
		return
	}
	info, err := os.Lstat(p)
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		writeJSON(w, 404, H{"error": "instalador Windows no disponible en el firmware"})
		return
	}
	f, err := os.Open(p)
	if err != nil {
		writeJSON(w, 404, H{"error": "no se pudo abrir instalador Windows"})
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", "application/vnd.microsoft.portable-executable")
	w.Header().Set("Content-Disposition", `attachment; filename="JecoNAS-Sync-Setup.exe"`)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(w, r, "JecoNAS-Sync-Setup.exe", info.ModTime(), f)
}
