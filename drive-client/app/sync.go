package main

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"jeconas-finderlib"
)

const clientVersion = "2.1.0"

var (
	latestClientVer string
	latestClientSha string
	updateAvailable bool
	lastUpdateCheck time.Time
)

func parseSemVerParts(v string) ([3]int, bool) {
	var out [3]int
	v = strings.TrimSpace(v)
	v = strings.TrimPrefix(v, "v")
	if i := strings.IndexAny(v, "+-"); i >= 0 {
		v = v[:i]
	}
	parts := strings.Split(v, ".")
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

func isNewerVersion(remote, local string) bool {
	rp, okR := parseSemVerParts(remote)
	lp, okL := parseSemVerParts(local)
	if !okR || !okL {
		return false
	}
	for i := 0; i < 3; i++ {
		if rp[i] != lp[i] {
			return rp[i] > lp[i]
		}
	}
	return false
}

func updateClientVersionInfo(ver, sha string) {
	cfgMu.Lock()
	defer cfgMu.Unlock()
	latestClientVer = strings.TrimSpace(ver)
	latestClientSha = strings.ToLower(strings.TrimSpace(sha))
	updateAvailable = isNewerVersion(latestClientVer, clientVersion) && len(latestClientSha) == 64
	lastUpdateCheck = time.Now()
}

type SyncPair struct {
	ID         string   `json:"id"`
	FolderID   string   `json:"folderID"`
	FolderName string   `json:"folderName"`
	LocalPath  string   `json:"localPath"`
	Mode       string   `json:"mode"` // bidirectional | backup | download
	Excludes   []string `json:"excludes,omitempty"`
	Enabled    bool     `json:"enabled"`
}

type KnownNAS struct {
	Hostname string `json:"hostname"`
	IP       string `json:"ip"`
	MAC      string `json:"mac"`
	Model    string `json:"model"`
	Platform string `json:"platform"`
	Arch     string `json:"arch,omitempty"`
	Version  string `json:"version,omitempty"`
	LastSeen string `json:"lastSeen,omitempty"`
}

type ClientConfig struct {
	ServerURL   string     `json:"serverURL"`
	ServerMAC   string     `json:"serverMAC,omitempty"`
	Token       string     `json:"token"`
	Fingerprint string     `json:"fingerprint"`
	IntervalSec int        `json:"intervalSec"`
	Pairs       []SyncPair `json:"pairs"`
	KnownNAS    []KnownNAS `json:"knownNAS,omitempty"`
}

type FileMeta struct {
	Size   int64  `json:"size"`
	Mtime  int64  `json:"mtime"`
	SHA256 string `json:"sha256"`
}

type SyncState struct {
	Pairs map[string]map[string]FileMeta `json:"pairs"`
}

type LogEntry struct {
	Time   string `json:"time"`
	Pair   string `json:"pair"`
	Action string `json:"action"`
	Path   string `json:"path"`
	Detail string `json:"detail"`
}

type RemoteFolder struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Path     string `json:"path"`
	ReadOnly bool   `json:"readOnly"`
}

type RemoteManifestEntry struct {
	Rel    string `json:"rel"`
	Size   int64  `json:"size"`
	Mtime  int64  `json:"mtime"`
	SHA256 string `json:"sha256"`
}

var (
	cfgMu         sync.Mutex
	appCfg        ClientConfig
	syncState     = SyncState{Pairs: map[string]map[string]FileMeta{}}
	syncMu        sync.Mutex
	syncPaused    bool
	syncStatus    = "Listo"
	syncLastRun   = ""
	syncTriggerCh = make(chan struct{}, 1)
	logMu         sync.Mutex
	syncLogs      []LogEntry
	lastPeerFP    string
)

func migrateLegacyConfigDir(base, newDir string) {
	if base == "" || newDir == "" {
		return
	}
	newCfg := filepath.Join(newDir, "config.json")
	if _, err := os.Stat(newCfg); err == nil {
		return
	}
	legacyDirs := []string{filepath.Join(base, "JecoBackUpDrive")}
	if appData := os.Getenv("APPDATA"); appData != "" && appData != base {
		legacyDirs = append(legacyDirs, filepath.Join(appData, "JecoBackUpDrive"))
	}
	for _, oldDir := range legacyDirs {
		oldCfg := filepath.Join(oldDir, "config.json")
		data, err := os.ReadFile(oldCfg)
		if err != nil {
			continue
		}
		_ = os.MkdirAll(newDir, 0o700)
		if err := os.WriteFile(newCfg, data, 0o600); err == nil {
			if stData, err2 := os.ReadFile(filepath.Join(oldDir, "state.json")); err2 == nil {
				_ = os.WriteFile(filepath.Join(newDir, "state.json"), stData, 0o600)
			}
		}
		break
	}
}

func appDataDir() string {
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		base, _ = os.UserConfigDir()
	}
	dir := filepath.Join(base, "JecoNASSync")
	_ = os.MkdirAll(dir, 0o700)
	migrateLegacyConfigDir(base, dir)
	return dir
}

func loadClientConfig() {
	cfgMu.Lock()
	defer cfgMu.Unlock()
	if b, err := os.ReadFile(filepath.Join(appDataDir(), "config.json")); err == nil {
		_ = json.Unmarshal(b, &appCfg)
	}
	if appCfg.IntervalSec < 5 {
		appCfg.IntervalSec = 15
	}
	if sb, err := os.ReadFile(filepath.Join(appDataDir(), "state.json")); err == nil {
		_ = json.Unmarshal(sb, &syncState)
	}
	if syncState.Pairs == nil {
		syncState.Pairs = map[string]map[string]FileMeta{}
	}
}

func saveClientConfigLocked() error {
	b, err := json.MarshalIndent(appCfg, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(appDataDir(), "config.json"), b, 0o600)
}

func saveSyncState() {
	if b, err := json.Marshal(syncState); err == nil {
		_ = os.WriteFile(filepath.Join(appDataDir(), "state.json"), b, 0o600)
	}
}

func addLog(pair, action, path, detail string) {
	logMu.Lock()
	defer logMu.Unlock()
	syncLogs = append([]LogEntry{{Time: time.Now().Format("15:04:05"), Pair: pair, Action: action, Path: path, Detail: detail}}, syncLogs...)
	if len(syncLogs) > 100 {
		syncLogs = syncLogs[:100]
	}
}

func isPaused() bool { cfgMu.Lock(); defer cfgMu.Unlock(); return syncPaused }

func togglePause() {
	cfgMu.Lock()
	syncPaused = !syncPaused
	p := syncPaused
	syncStatus = map[bool]string{true: "Pausado", false: "Listo"}[p]
	cfgMu.Unlock()
	addLog("-", "INFO", "-", map[bool]string{true: "Sincronización pausada", false: "Sincronización reanudada"}[p])
	if !p {
		triggerSyncNow()
	}
}

func triggerSyncNow() {
	select {
	case syncTriggerCh <- struct{}{}:
	default:
	}
}

func certSHA256Colon(cert *x509.Certificate) string {
	sum := sha256.Sum256(cert.Raw)
	parts := make([]string, len(sum))
	for i, b := range sum {
		parts[i] = fmt.Sprintf("%02X", b)
	}
	return strings.Join(parts, ":")
}

func normalizeServerURL(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return "", errors.New("la URL del NAS debe usar https:// (ej: https://192.168.1.50)")
	}
	return strings.TrimRight(u.Scheme+"://"+u.Host, "/"), nil
}

func probeTLSFingerprint(serverURL string) (string, error) {
	base, err := normalizeServerURL(serverURL)
	if err != nil {
		return "", err
	}
	u, err := url.Parse(base)
	if err != nil {
		return "", err
	}
	port := u.Port()
	if port == "" {
		port = "443"
	}
	host := u.Hostname()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cfg := &tls.Config{
		InsecureSkipVerify: true, // Solo handshake TLS sin enviar credenciales para detectar huella SHA-256
		MinVersion:         tls.VersionTLS12,
	}
	if net.ParseIP(host) == nil {
		cfg.ServerName = host
	}
	d := &tls.Dialer{
		NetDialer: &net.Dialer{Timeout: 10 * time.Second},
		Config:    cfg,
	}
	conn, err := d.DialContext(ctx, "tcp", net.JoinHostPort(host, port))
	if err != nil {
		return "", err
	}
	defer conn.Close()
	tconn, ok := conn.(*tls.Conn)
	if !ok {
		return "", errors.New("conexión TLS inválida")
	}
	st := tconn.ConnectionState()
	if len(st.PeerCertificates) == 0 {
		return "", errors.New("el servidor no envió certificado TLS")
	}
	return certSHA256Colon(st.PeerCertificates[0]), nil
}

func makeHTTPClient(pinnedFP string) (*http.Client, func() string, func()) {
	want := strings.ToUpper(strings.TrimSpace(pinnedFP))
	var fpMu sync.Mutex
	detected := ""
	tr := &http.Transport{
		TLSClientConfig: &tls.Config{
			InsecureSkipVerify: true, // Pinning SHA-256 manual fail-closed en VerifyPeerCertificate
			MinVersion:         tls.VersionTLS12,
			VerifyPeerCertificate: func(rawCerts [][]byte, _ [][]*x509.Certificate) error {
				if want == "" {
					return errors.New("huella TLS SHA-256 obligatoria (fija y verifica el certificado antes de enviar credenciales)")
				}
				if len(rawCerts) == 0 {
					return errors.New("el servidor no envió certificado TLS")
				}
				cert, err := x509.ParseCertificate(rawCerts[0])
				if err != nil {
					return err
				}
				got := certSHA256Colon(cert)
				fpMu.Lock()
				detected = got
				fpMu.Unlock()
				if got != want {
					return fmt.Errorf("huella TLS no coincide (esperada %s, recibida %s)", want, got)
				}
				return nil
			},
		},
	}
	hc := &http.Client{
		Transport: tr,
		Timeout:   5 * time.Minute,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	getFP := func() string { fpMu.Lock(); defer fpMu.Unlock(); return detected }
	return hc, getFP, tr.CloseIdleConnections
}

func apiInfo(serverURL, token, fp string) (string, []RemoteFolder, string, error) {
	base, err := normalizeServerURL(serverURL)
	if err != nil {
		return "", nil, "", err
	}
	if strings.TrimSpace(fp) == "" {
		return "", nil, "", errors.New("huella TLS SHA-256 obligatoria antes de enviar el token")
	}
	req, err := http.NewRequest("GET", base+"/api/drive/sync/info", nil)
	if err != nil {
		return "", nil, "", err
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(token))
	hc, getFP, closeIdle := makeHTTPClient(fp)
	defer closeIdle()
	resp, err := hc.Do(req)
	if err != nil {
		return "", nil, "", err
	}
	defer resp.Body.Close()
	var res struct {
		OK            bool           `json:"ok"`
		Hostname      string         `json:"hostname"`
		Device        string         `json:"device"`
		ClientVersion string         `json:"clientVersion"`
		ClientSha256  string         `json:"clientSha256"`
		Folders       []RemoteFolder `json:"folders"`
		Error         string         `json:"error"`
	}
	_ = json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&res)
	if resp.StatusCode != 200 || !res.OK {
		if res.Error != "" {
			return "", nil, "", errors.New(res.Error)
		}
		return "", nil, "", fmt.Errorf("error HTTP %d", resp.StatusCode)
	}
	if res.ClientVersion != "" {
		updateClientVersionInfo(res.ClientVersion, res.ClientSha256)
	}
	return res.Hostname + " (" + res.Device + ")", res.Folders, getFP(), nil
}

func installUpdateFromNAS() error {
	cfgMu.Lock()
	srvURL := appCfg.ServerURL
	tok := appCfg.Token
	fp := appCfg.Fingerprint
	wantSha := latestClientSha
	cfgMu.Unlock()
	if srvURL == "" || strings.TrimSpace(tok) == "" {
		return errors.New("configura y guarda primero la conexión con tu JecoNAS")
	}
	if fp == "" {
		return errors.New("por seguridad, fija y verifica la huella TLS SHA-256 del NAS antes de auto-actualizar")
	}
	if wantSha == "" {
		if _, _, _, err := apiInfo(srvURL, tok, fp); err != nil {
			return err
		}
		cfgMu.Lock()
		wantSha = latestClientSha
		cfgMu.Unlock()
	}
	if len(wantSha) != 64 {
		return errors.New("el NAS no proporciona el hash SHA-256 del instalador")
	}
	base, err := normalizeServerURL(srvURL)
	if err != nil {
		return err
	}
	req, err := http.NewRequest("GET", base+"/api/drive/sync/client", nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(tok))
	hc, _, closeIdle := makeHTTPClient(fp)
	defer closeIdle()
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("error descargando actualización (HTTP %d)", resp.StatusCode)
	}
	tmpDir, err := os.MkdirTemp("", "jeconas-upd-*")
	if err != nil {
		return err
	}
	tmpExe := filepath.Join(tmpDir, "JecoNAS-Sync-Setup-update.exe")
	f, err := os.OpenFile(tmpExe, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o700)
	if err != nil {
		_ = os.RemoveAll(tmpDir)
		return err
	}
	h := sha256.New()
	_, copyErr := io.Copy(io.MultiWriter(f, h), io.LimitReader(resp.Body, 64<<20))
	closeErr := f.Close()
	if copyErr != nil {
		_ = os.RemoveAll(tmpDir)
		return copyErr
	}
	if closeErr != nil {
		_ = os.RemoveAll(tmpDir)
		return closeErr
	}
	gotSha := hex.EncodeToString(h.Sum(nil))
	if !strings.EqualFold(gotSha, wantSha) {
		_ = os.RemoveAll(tmpDir)
		return fmt.Errorf("verificación SHA-256 fallida (%s != %s)", gotSha[:12], wantSha[:12])
	}
	if err := exec.Command(tmpExe, "--silent").Start(); err != nil {
		_ = os.RemoveAll(tmpDir)
		return err
	}
	return nil
}

func isIgnoredLocal(rel string) bool {
	for _, seg := range strings.Split(rel, "/") {
		if seg == "" || seg == "." || seg == ".." || seg == ".recycle" || seg == ".snapshots" ||
			seg == "desktop.ini" || seg == "Thumbs.db" || strings.HasPrefix(seg, ".jbd.") ||
			strings.HasSuffix(seg, ".jbd.tmp") || strings.HasPrefix(seg, "~$") {
			return true
		}
	}
	return false
}

func fileSHA256(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func scanLocal(root string, prev map[string]FileMeta, excludes []string) (map[string]FileMeta, error) {
	res := map[string]FileMeta{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || p == root {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if isIgnoredLocal(rel) || matchesExclude(rel, excludes) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() || !d.Type().IsRegular() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		sz, mt := info.Size(), info.ModTime().Unix()
		if old, ok := prev[rel]; ok && old.Size == sz && old.Mtime == mt && old.SHA256 != "" {
			res[rel] = old
			return nil
		}
		sha, err := fileSHA256(p)
		if err != nil {
			return nil
		}
		res[rel] = FileMeta{Size: sz, Mtime: mt, SHA256: sha}
		return nil
	})
	return res, err
}

func fetchRemoteManifest(hc *http.Client, baseURL, token, folderID string) (map[string]FileMeta, error) {
	req, err := http.NewRequest("GET", baseURL+"/api/drive/sync/manifest?folder="+url.QueryEscape(folderID), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("manifest HTTP %d", resp.StatusCode)
	}
	var out struct {
		Entries []RemoteManifestEntry `json:"entries"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	m := map[string]FileMeta{}
	for _, e := range out.Entries {
		m[e.Rel] = FileMeta{Size: e.Size, Mtime: e.Mtime, SHA256: e.SHA256}
	}
	return m, nil
}

func uploadFile(hc *http.Client, baseURL, token, folderID, rel, localPath string, mtime int64) (FileMeta, error) {
	f, err := os.Open(localPath)
	if err != nil {
		return FileMeta{}, err
	}
	defer f.Close()
	u := fmt.Sprintf("%s/api/drive/sync/file?folder=%s&rel=%s&mtime=%d", baseURL, url.QueryEscape(folderID), url.QueryEscape(rel), mtime)
	req, err := http.NewRequest("PUT", u, f)
	if err != nil {
		return FileMeta{}, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := hc.Do(req)
	if err != nil {
		return FileMeta{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return FileMeta{}, fmt.Errorf("subida HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	var res struct {
		Size   int64  `json:"size"`
		Mtime  int64  `json:"mtime"`
		SHA256 string `json:"sha256"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&res)
	return FileMeta{Size: res.Size, Mtime: res.Mtime, SHA256: res.SHA256}, nil
}

func downloadFile(hc *http.Client, baseURL, token, folderID, rel, localPath string, remoteMeta FileMeta) error {
	u := fmt.Sprintf("%s/api/drive/sync/file?folder=%s&rel=%s", baseURL, url.QueryEscape(folderID), url.QueryEscape(rel))
	req, err := http.NewRequest("GET", u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("descarga HTTP %d", resp.StatusCode)
	}
	parent := filepath.Dir(localPath)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(parent, ".jbd.tmp.*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	h := sha256.New()
	if _, err := io.Copy(io.MultiWriter(tmp, h), resp.Body); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	want := strings.TrimSpace(remoteMeta.SHA256)
	if want == "" {
		return fmt.Errorf("el NAS no envió hash SHA-256 para verificar %s", rel)
	}
	got := hex.EncodeToString(h.Sum(nil))
	if !strings.EqualFold(got, want) {
		return fmt.Errorf("verificación SHA-256 fallida al descargar %s (%s != %s)", rel, got[:min(12, len(got))], want[:min(12, len(want))])
	}
	mt := remoteMeta.Mtime
	if hdr := resp.Header.Get("X-Drive-Mtime"); hdr != "" {
		if v, err := strconv.ParseInt(hdr, 10, 64); err == nil {
			mt = v
		}
	}
	if mt > 0 {
		t := time.Unix(mt, 0)
		_ = os.Chtimes(tmpPath, t, t)
	}
	if err := os.Rename(tmpPath, localPath); err != nil {
		_ = os.Chmod(localPath, 0o666)
		if err2 := os.Rename(tmpPath, localPath); err2 != nil {
			return err2
		}
	}
	cleanup = false
	return nil
}

func deleteRemoteFile(hc *http.Client, baseURL, token, folderID, rel string) error {
	u := fmt.Sprintf("%s/api/drive/sync/file?folder=%s&rel=%s", baseURL, url.QueryEscape(folderID), url.QueryEscape(rel))
	req, err := http.NewRequest("DELETE", u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("borrado remoto HTTP %d", resp.StatusCode)
	}
	return nil
}

func isNetworkRelocateErr(err error) bool {
	if err == nil {
		return false
	}
	var ne net.Error
	if errors.As(err, &ne) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "connection refused") ||
		strings.Contains(msg, "no route to host") ||
		strings.Contains(msg, "host is down") ||
		strings.Contains(msg, "network is unreachable") ||
		strings.Contains(msg, "dial tcp") ||
		strings.Contains(msg, "i/o timeout")
}

func relocateServerByMAC(currentURL, rawMAC, token, pinnedFP string) (string, bool) {
	wantMAC, _, err := finderlib.NormalizeMAC(rawMAC)
	if err != nil {
		return "", false
	}
	if strings.TrimSpace(pinnedFP) == "" || strings.TrimSpace(token) == "" {
		return "", false
	}
	u, err := url.Parse(strings.TrimSpace(currentURL))
	if err != nil || u.Scheme != "https" {
		return "", false
	}
	oldHost := u.Hostname()
	port := u.Port()
	devs := finderlib.DiscoverAll(1500 * time.Millisecond)
	for _, d := range devs {
		gotMAC, _, merr := finderlib.NormalizeMAC(d.MAC)
		if merr != nil || gotMAC != wantMAC {
			continue
		}
		if _, ok := finderlib.IsValidPrivateIPv4(d.IP); !ok || d.IP == oldHost {
			continue
		}
		newHost := d.IP
		if port != "" && port != "443" {
			newHost = net.JoinHostPort(d.IP, port)
		}
		newURL := "https://" + newHost
		// Verify pinned TLS fingerprint + API auth BEFORE persisting new ServerURL!
		if _, _, _, verr := apiInfo(newURL, token, pinnedFP); verr != nil {
			addLog("-", "WARN", newURL, fmt.Sprintf("Candidato MAC (%s) rechazado por verificación TLS: %s", wantMAC, verr.Error()))
			continue
		}
		cfgMu.Lock()
		appCfg.ServerURL = newURL
		mergeKnownNASLocked([]finderlib.NASDevice{d})
		_ = saveClientConfigLocked()
		cfgMu.Unlock()
		addLog("-", "INFO", newURL, fmt.Sprintf("IP del NAS actualizada automáticamente por MAC (%s): %s -> %s", wantMAC, oldHost, d.IP))
		return newURL, true
	}
	return "", false
}

func mergeKnownNASLocked(devs []finderlib.NASDevice) {
	now := time.Now().Format("2006-01-02 15:04")
	byKey := map[string]int{}
	for i, k := range appCfg.KnownNAS {
		key := strings.ToLower(strings.TrimSpace(k.MAC))
		if key == "" {
			key = strings.TrimSpace(k.IP)
		}
		if key != "" {
			byKey[key] = i
		}
	}
	for _, d := range devs {
		mac := ""
		if nm, _, err := finderlib.NormalizeMAC(d.MAC); err == nil {
			mac = nm
		}
		key := mac
		if key == "" {
			key = strings.TrimSpace(d.IP)
		}
		if key == "" {
			continue
		}
		ver := d.FullVersion
		if ver == "" {
			ver = d.Version
		}
		entry := KnownNAS{
			Hostname: d.Hostname,
			IP:       d.IP,
			MAC:      mac,
			Model:    d.Model,
			Platform: d.Platform,
			Arch:     d.Arch,
			Version:  ver,
			LastSeen: now,
		}
		if idx, ok := byKey[key]; ok {
			if entry.MAC == "" {
				entry.MAC = appCfg.KnownNAS[idx].MAC
			}
			if entry.Hostname == "" {
				entry.Hostname = appCfg.KnownNAS[idx].Hostname
			}
			appCfg.KnownNAS[idx] = entry
		} else {
			byKey[key] = len(appCfg.KnownNAS)
			appCfg.KnownNAS = append(appCfg.KnownNAS, entry)
		}
	}
	if len(appCfg.KnownNAS) > 32 {
		appCfg.KnownNAS = appCfg.KnownNAS[len(appCfg.KnownNAS)-32:]
	}
}

func syncAllPairs() {
	if !syncMu.TryLock() {
		return
	}
	defer syncMu.Unlock()

	cfgMu.Lock()
	if syncPaused || appCfg.ServerURL == "" || appCfg.Token == "" || len(appCfg.Pairs) == 0 {
		cfgMu.Unlock()
		return
	}
	cfg := appCfg
	pairs := append([]SyncPair(nil), appCfg.Pairs...)
	needUpdCheck := lastUpdateCheck.IsZero() || time.Since(lastUpdateCheck) > 10*time.Minute
	syncStatus = "Sincronizando..."
	cfgMu.Unlock()

	hadErr := false
	relocated := false
	defer func() {
		cfgMu.Lock()
		if !syncPaused {
			if hadErr {
				syncStatus = "Error"
			} else {
				syncStatus = "Sincronizado"
			}
		}
		syncLastRun = time.Now().Format("15:04:05")
		cfgMu.Unlock()
	}()

	if needUpdCheck {
		if _, _, _, err := apiInfo(cfg.ServerURL, cfg.Token, cfg.Fingerprint); err != nil && isNetworkRelocateErr(err) && cfg.ServerMAC != "" && !relocated {
			relocated = true
			if newURL, ok := relocateServerByMAC(cfg.ServerURL, cfg.ServerMAC, cfg.Token, cfg.Fingerprint); ok {
				cfg.ServerURL = newURL
			}
		}
	}

	baseURL, err := normalizeServerURL(cfg.ServerURL)
	if err != nil {
		hadErr = true
		addLog("-", "ERROR", cfg.ServerURL, err.Error())
		return
	}
	hc, getFP, closeIdle := makeHTTPClient(cfg.Fingerprint)
	defer closeIdle()

	for _, pair := range pairs {
		if !pair.Enabled || pair.LocalPath == "" || pair.FolderID == "" {
			continue
		}
		if err := os.MkdirAll(pair.LocalPath, 0o755); err != nil {
			hadErr = true
			addLog(pair.FolderName, "ERROR", pair.LocalPath, err.Error())
			continue
		}
		prev := syncState.Pairs[pair.ID]
		if prev == nil {
			prev = map[string]FileMeta{}
		}
		loc, err := scanLocal(pair.LocalPath, prev, pair.Excludes)
		if err != nil {
			hadErr = true
			addLog(pair.FolderName, "ERROR", pair.LocalPath, err.Error())
			continue
		}
		remRaw, err := fetchRemoteManifest(hc, baseURL, cfg.Token, pair.FolderID)
		if err != nil && isNetworkRelocateErr(err) && cfg.ServerMAC != "" && !relocated {
			relocated = true
			if newURL, ok := relocateServerByMAC(cfg.ServerURL, cfg.ServerMAC, cfg.Token, cfg.Fingerprint); ok {
				cfg.ServerURL = newURL
				baseURL = newURL
				remRaw, err = fetchRemoteManifest(hc, baseURL, cfg.Token, pair.FolderID)
			}
		}
		if err != nil {
			hadErr = true
			addLog(pair.FolderName, "ERROR", pair.FolderName, err.Error())
			continue
		}
		rem := map[string]FileMeta{}
		for k, v := range remRaw {
			if _, cleanRel, err := safeLocalSyncPath(pair.LocalPath, k); err == nil {
				if !isIgnoredLocal(cleanRel) && !matchesExclude(cleanRel, pair.Excludes) {
					rem[cleanRel] = v
				}
			}
		}
		nextState := map[string]FileMeta{}
		allKeys := map[string]bool{}
		for k := range loc {
			allKeys[k] = true
		}
		for k := range rem {
			allKeys[k] = true
		}
		for k := range prev {
			allKeys[k] = true
		}

		for rel := range allKeys {
			l, hasL := loc[rel]
			r, hasR := rem[rel]
			p, hasP := prev[rel]
			fullLocal, cleanRel, pathErr := safeLocalSyncPath(pair.LocalPath, rel)
			if pathErr != nil {
				addLog(pair.FolderName, "ERROR", rel, "Ruta bloqueada por seguridad: "+pathErr.Error())
				continue
			}
			rel = cleanRel

			switch pair.Mode {
			case "backup":
				if hasL && (!hasR || l.SHA256 != r.SHA256) {
					if m, err := uploadFile(hc, baseURL, cfg.Token, pair.FolderID, rel, fullLocal, l.Mtime); err != nil {
						hadErr = true
						addLog(pair.FolderName, "ERROR", rel, err.Error())
					} else {
						nextState[rel] = m
						addLog(pair.FolderName, "SUBIDA", rel, "Copia de seguridad al NAS")
					}
				} else if hasL && hasR {
					nextState[rel] = r
				}
			case "download":
				if hasR && (!hasL || l.SHA256 != r.SHA256) {
					if err := downloadFile(hc, baseURL, cfg.Token, pair.FolderID, rel, fullLocal, r); err != nil {
						hadErr = true
						addLog(pair.FolderName, "ERROR", rel, err.Error())
					} else {
						nextState[rel] = r
						addLog(pair.FolderName, "BAJADA", rel, "Descargado desde el NAS")
					}
				} else if !hasR && hasL && hasP {
					_ = os.Remove(fullLocal)
					addLog(pair.FolderName, "BORRADO", rel, "Eliminado localmente")
				} else if hasR {
					nextState[rel] = r
				}
			default: // bidirectional
				if hasL && hasR {
					if l.SHA256 == r.SHA256 {
						nextState[rel] = r
						continue
					}
					lChanged := !hasP || l.SHA256 != p.SHA256
					rChanged := !hasP || r.SHA256 != p.SHA256
					if lChanged && !rChanged {
						if m, err := uploadFile(hc, baseURL, cfg.Token, pair.FolderID, rel, fullLocal, l.Mtime); err != nil {
							hadErr = true
							addLog(pair.FolderName, "ERROR", rel, err.Error())
						} else {
							nextState[rel] = m
							addLog(pair.FolderName, "SUBIDA", rel, "Actualizado en NAS")
						}
					} else if rChanged && !lChanged {
						if err := downloadFile(hc, baseURL, cfg.Token, pair.FolderID, rel, fullLocal, r); err != nil {
							hadErr = true
							addLog(pair.FolderName, "ERROR", rel, err.Error())
						} else {
							nextState[rel] = r
							addLog(pair.FolderName, "BAJADA", rel, "Actualizado en PC")
						}
					} else {
						ext := filepath.Ext(fullLocal)
						baseNoExt := strings.TrimSuffix(fullLocal, ext)
						confPath := fmt.Sprintf("%s.conflict-%s%s", baseNoExt, time.Now().Format("20060102-150405"), ext)
						if err := os.Rename(fullLocal, confPath); err != nil {
							hadErr = true
							addLog(pair.FolderName, "ERROR", rel, "Conflicto aplazado (archivo en uso): "+err.Error())
							continue
						}
						if err := downloadFile(hc, baseURL, cfg.Token, pair.FolderID, rel, fullLocal, r); err == nil {
							nextState[rel] = r
						} else {
							hadErr = true
							addLog(pair.FolderName, "ERROR", rel, err.Error())
						}
						addLog(pair.FolderName, "CONFLICTO", rel, "Copia local: "+filepath.Base(confPath))
					}
				} else if hasL && !hasR {
					if hasP && l.SHA256 == p.SHA256 {
						_ = os.Remove(fullLocal)
						addLog(pair.FolderName, "BORRADO", rel, "Borrado en NAS -> eliminado en PC")
					} else {
						if m, err := uploadFile(hc, baseURL, cfg.Token, pair.FolderID, rel, fullLocal, l.Mtime); err != nil {
							hadErr = true
							addLog(pair.FolderName, "ERROR", rel, err.Error())
						} else {
							nextState[rel] = m
							addLog(pair.FolderName, "SUBIDA", rel, "Subido al NAS")
						}
					}
				} else if !hasL && hasR {
					if hasP && r.SHA256 == p.SHA256 {
						if err := deleteRemoteFile(hc, baseURL, cfg.Token, pair.FolderID, rel); err != nil {
							hadErr = true
							addLog(pair.FolderName, "ERROR", rel, err.Error())
							nextState[rel] = r
						} else {
							addLog(pair.FolderName, "BORRADO", rel, "Borrado en PC -> eliminado en NAS")
						}
					} else {
						if err := downloadFile(hc, baseURL, cfg.Token, pair.FolderID, rel, fullLocal, r); err != nil {
							hadErr = true
							addLog(pair.FolderName, "ERROR", rel, err.Error())
						} else {
							nextState[rel] = r
							addLog(pair.FolderName, "BAJADA", rel, "Descargado del NAS")
						}
					}
				}
			}
		}
		syncState.Pairs[pair.ID] = nextState
	}
	saveSyncState()
	if cfg.Fingerprint == "" {
		if det := getFP(); det != "" {
			cfgMu.Lock()
			if appCfg.Fingerprint == "" {
				appCfg.Fingerprint = det
				_ = saveClientConfigLocked()
			}
			cfgMu.Unlock()
		}
	}
}

func syncLoop() {
	for {
		cfgMu.Lock()
		iv := appCfg.IntervalSec
		cfgMu.Unlock()
		if iv < 5 {
			iv = 15
		}
		select {
		case <-syncTriggerCh:
			syncAllPairs()
		case <-time.After(time.Duration(iv) * time.Second):
			syncAllPairs()
		}
	}
}


func matchesExclude(rel string, excludes []string) bool {
	if len(excludes) == 0 {
		return false
	}
	lowRel := strings.ToLower(rel)
	base := strings.ToLower(filepath.Base(rel))
	segs := strings.Split(lowRel, "/")
	for _, raw := range excludes {
		pat := strings.ToLower(strings.TrimSpace(raw))
		if pat == "" {
			continue
		}
		if strings.HasPrefix(pat, ".") && !strings.ContainsAny(pat, "*?/") && strings.HasSuffix(base, pat) {
			return true
		}
		if ok, _ := filepath.Match(pat, base); ok {
			return true
		}
		if ok, _ := filepath.Match(pat, lowRel); ok {
			return true
		}
		for _, sg := range segs {
			if sg == pat {
				return true
			}
			if ok, _ := filepath.Match(pat, sg); ok {
				return true
			}
		}
	}
	return false
}


var winReservedNames = map[string]bool{
	"CON": true, "PRN": true, "AUX": true, "NUL": true,
	"COM1": true, "COM2": true, "COM3": true, "COM4": true, "COM5": true, "COM6": true, "COM7": true, "COM8": true, "COM9": true,
	"LPT1": true, "LPT2": true, "LPT3": true, "LPT4": true, "LPT5": true, "LPT6": true, "LPT7": true, "LPT8": true, "LPT9": true,
}

func safeLocalSyncPath(rootDir, rel string) (string, string, error) {
	if rel == "" || strings.HasPrefix(rel, "/") || strings.Contains(rel, "\x00") || strings.Contains(rel, "\\") || strings.Contains(rel, ":") {
		return "", "", errors.New("caracteres prohibidos en ruta relativa")
	}
	for _, seg := range strings.Split(rel, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return "", "", errors.New("path traversal detectado")
		}
	}
	cleanRel := strings.TrimPrefix(filepath.ToSlash(filepath.Clean("/"+rel)), "/")
	if cleanRel == "" || cleanRel == "." || strings.HasPrefix(cleanRel, "../") || cleanRel == ".." {
		return "", "", errors.New("path traversal detectado")
	}
	for _, seg := range strings.Split(cleanRel, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return "", "", errors.New("segmento inválido")
		}
		trimmed := strings.TrimRight(seg, " .")
		base := strings.ToUpper(strings.TrimRight(strings.TrimSuffix(trimmed, filepath.Ext(trimmed)), " ."))
		if trimmed == "" || winReservedNames[base] || winReservedNames[strings.ToUpper(trimmed)] {
			return "", "", errors.New("nombre reservado de Windows")
		}
	}
	rootClean := filepath.Clean(rootDir)
	full := filepath.Clean(filepath.Join(rootClean, filepath.FromSlash(cleanRel)))
	pfx := strings.ToLower(rootClean)
	if !strings.HasSuffix(pfx, string(os.PathSeparator)) {
		pfx += string(os.PathSeparator)
	}
	if !strings.HasPrefix(strings.ToLower(full), pfx) {
		return "", "", errors.New("escape fuera de la carpeta local")
	}
	return full, cleanRel, nil
}

func cleanupStaleUpdaterDirs(appDir, tempDir string) {
	legacy := filepath.Join(appDir, "JecoNAS-Sync-Setup-update.exe")
	for i := 0; i < 3; i++ {
		err := os.Remove(legacy)
		if err == nil || os.IsNotExist(err) {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	if tempDir == "" {
		return
	}
	matches, _ := filepath.Glob(filepath.Join(tempDir, "jeconas-upd-*"))
	for _, d := range matches {
		if fi, err := os.Lstat(d); err != nil || !fi.IsDir() {
			continue
		}
		for i := 0; i < 3; i++ {
			if err := os.RemoveAll(d); err == nil || os.IsNotExist(err) {
				break
			}
			time.Sleep(500 * time.Millisecond)
		}
	}
}
