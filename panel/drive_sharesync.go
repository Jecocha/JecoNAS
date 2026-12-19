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
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

type DrivePeer struct {
	ID               string   `json:"id"`
	Name             string   `json:"name"`
	RemoteURL        string   `json:"remoteURL"`
	Token            string   `json:"token"`
	Fingerprint      string   `json:"fingerprint"`
	LocalFolderID    string   `json:"localFolderID"`
	RemoteFolderID   string   `json:"remoteFolderID"`
	RemoteFolderName string   `json:"remoteFolderName"`
	Mode             string   `json:"mode"` // bidirectional | backup | download
	IntervalMin      int      `json:"intervalMin"`
	Excludes         []string `json:"excludes,omitempty"`
	Enabled          bool     `json:"enabled"`
	LastRun          string   `json:"lastRun"`
	LastStatus       string   `json:"lastStatus"`
}

var (
	peerRunMu      sync.Mutex
	peerRunning    = map[string]bool{}
	peerStateMu    sync.Mutex
	shareSyncState = map[string]map[string]DriveManifestEntry{}
)

func loadShareSyncStateLocked() {
	if len(shareSyncState) > 0 {
		return
	}
	_ = loadJSON("sharesync-state.json", &shareSyncState)
	if shareSyncState == nil {
		shareSyncState = map[string]map[string]DriveManifestEntry{}
	}
}

func saveShareSyncStateLocked() {
	_ = saveJSON("sharesync-state.json", shareSyncState)
}

func cleanExcludes(raw []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, item := range raw {
		for _, tok := range strings.FieldsFunc(item, func(r rune) bool { return r == ',' || r == ';' || r == '\n' }) {
			t := strings.TrimSpace(tok)
			if t == "" || len(t) > 64 {
				continue
			}
			low := strings.ToLower(t)
			if !seen[low] {
				seen[low] = true
				out = append(out, t)
			}
		}
	}
	if len(out) > 64 {
		out = out[:64]
	}
	return out
}

func matchesDriveExclude(rel string, excludes []string) bool {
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
		for _, s := range segs {
			if s == pat {
				return true
			}
			if ok, _ := filepath.Match(pat, s); ok {
				return true
			}
		}
	}
	return false
}

func archiveDriveVersion(rootReal, fullPath, rel string, maxVersions int) {
	if maxVersions <= 0 {
		return
	}
	st, err := os.Stat(fullPath)
	if err != nil || !st.Mode().IsRegular() {
		return
	}
	verDir := filepath.Join(rootReal, ".jbd-versions", filepath.Dir(filepath.FromSlash(rel)))
	if err := os.MkdirAll(verDir, 0o775); err != nil {
		return
	}
	base := filepath.Base(fullPath)
	dst := filepath.Join(verDir, base+".v"+time.Now().Format("20060102-150405.000"))
	srcF, err := os.Open(fullPath)
	if err != nil {
		return
	}
	dstF, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o664)
	if err != nil {
		_ = srcF.Close()
		return
	}
	_, _ = io.Copy(dstF, srcF)
	_ = srcF.Close()
	_ = dstF.Close()

	entries, err := os.ReadDir(verDir)
	if err != nil {
		return
	}
	pfx := base + ".v"
	var vers []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasPrefix(e.Name(), pfx) {
			vers = append(vers, e.Name())
		}
	}
	sort.Strings(vers)
	for len(vers) > maxVersions {
		_ = os.Remove(filepath.Join(verDir, vers[0]))
		vers = vers[1:]
	}
}

func publicDrivePeers(peers []DrivePeer) []H {
	out := make([]H, 0, len(peers))
	for _, p := range peers {
		out = append(out, H{
			"id": p.ID, "name": p.Name, "remoteURL": p.RemoteURL, "hasToken": p.Token != "",
			"fingerprint": p.Fingerprint, "localFolderID": p.LocalFolderID,
			"remoteFolderID": p.RemoteFolderID, "remoteFolderName": p.RemoteFolderName,
			"mode": p.Mode, "intervalMin": p.IntervalMin, "excludes": p.Excludes,
			"enabled": p.Enabled, "lastRun": p.LastRun, "lastStatus": p.LastStatus,
		})
	}
	return out
}

func isDisallowedPeerIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	return ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified()
}

func normalizeSHA256Fingerprint(raw string) (string, bool) {
	s := strings.ToUpper(strings.TrimSpace(raw))
	if s == "" {
		return "", false
	}
	hexOnly := strings.ReplaceAll(s, ":", "")
	hexOnly = strings.ReplaceAll(hexOnly, "-", "")
	hexOnly = strings.ReplaceAll(hexOnly, " ", "")
	if len(hexOnly) != 64 {
		return "", false
	}
	for i := 0; i < len(hexOnly); i++ {
		c := hexOnly[i]
		if !((c >= '0' && c <= '9') || (c >= 'A' && c <= 'F')) {
			return "", false
		}
	}
	parts := make([]string, 32)
	for i := 0; i < 32; i++ {
		parts[i] = hexOnly[i*2 : i*2+2]
	}
	return strings.Join(parts, ":"), true
}

func drivePeerHTTPClient(pinnedFP string, allowTOFU bool) (*http.Client, func() string, func()) {
	want, wantOK := normalizeSHA256Fingerprint(pinnedFP)
	var fpMu sync.Mutex
	detected := ""
	dialer := &net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}
	tr := &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
			if err != nil || len(ips) == 0 {
				return nil, errors.New("no se pudo resolver el host del NAS remoto")
			}
			for _, ia := range ips {
				if isDisallowedPeerIP(ia.IP) {
					return nil, fmt.Errorf("destino bloqueado por seguridad SSRF (%s)", ia.IP.String())
				}
			}
			return dialer.DialContext(ctx, network, net.JoinHostPort(ips[0].IP.String(), port))
		},
		TLSClientConfig: &tls.Config{
			InsecureSkipVerify: true, // Pinning SHA-256 manual en VerifyPeerCertificate
			MinVersion:         tls.VersionTLS12,
			VerifyPeerCertificate: func(rawCerts [][]byte, _ [][]*x509.Certificate) error {
				if len(rawCerts) == 0 {
					return errors.New("el NAS remoto no envió certificado TLS")
				}
				cert, err := x509.ParseCertificate(rawCerts[0])
				if err != nil {
					return err
				}
				sum := sha256.Sum256(cert.Raw)
				parts := make([]string, len(sum))
				for i, b := range sum {
					parts[i] = fmt.Sprintf("%02X", b)
				}
				got := strings.Join(parts, ":")
				fpMu.Lock()
				detected = got
				fpMu.Unlock()
				if !wantOK || want == "" {
					if allowTOFU {
						return nil
					}
					return errors.New("huella TLS SHA-256 obligatoria para JecoNAS Mirror")
				}
				if got != want {
					return fmt.Errorf("huella TLS remota no coincide")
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
	getFP := func() string {
		fpMu.Lock()
		defer fpMu.Unlock()
		return detected
	}
	return hc, getFP, tr.CloseIdleConnections
}

func validPeerURL(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return "", bad("la URL del NAS remoto debe usar https:// (ej: https://192.168.1.50)")
	}
	host := u.Hostname()
	if strings.EqualFold(host, "localhost") {
		return "", bad("destino localhost bloqueado por seguridad SSRF")
	}
	if ip := net.ParseIP(host); ip != nil && isDisallowedPeerIP(ip) {
		return "", bad("IP de destino bloqueada por seguridad SSRF")
	}
	return strings.TrimRight(u.Scheme+"://"+u.Host, "/"), nil
}

func fetchPeerCertFingerprint(baseURL string) (string, error) {
	u, err := url.Parse(baseURL)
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
	ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil || len(ips) == 0 {
		return "", errors.New("no se pudo resolver el host del NAS remoto")
	}
	for _, ia := range ips {
		if isDisallowedPeerIP(ia.IP) {
			return "", fmt.Errorf("destino bloqueado por seguridad SSRF (%s)", ia.IP.String())
		}
	}
	tlsCfg := &tls.Config{
		InsecureSkipVerify: true, // Solo handshake TLS sin enviar credenciales para leer huella SHA-256
		MinVersion:         tls.VersionTLS12,
	}
	if net.ParseIP(host) == nil {
		tlsCfg.ServerName = host
	}
	d := &tls.Dialer{
		NetDialer: &net.Dialer{Timeout: 10 * time.Second},
		Config:    tlsCfg,
	}
	conn, err := d.DialContext(ctx, "tcp", net.JoinHostPort(ips[0].IP.String(), port))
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
		return "", errors.New("el NAS remoto no envió certificado TLS")
	}
	sum := sha256.Sum256(st.PeerCertificates[0].Raw)
	parts := make([]string, len(sum))
	for i, b := range sum {
		parts[i] = fmt.Sprintf("%02X", b)
	}
	return strings.Join(parts, ":"), nil
}

func postDrivePeerTest(r *http.Request) (any, error) {
	var req struct {
		RemoteURL   string `json:"remoteURL"`
		Token       string `json:"token"`
		Fingerprint string `json:"fingerprint"`
	}
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	base, err := validPeerURL(req.RemoteURL)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(req.Fingerprint) == "" {
		// Sin huella confirmada: solo handshake TLS sin enviar Bearer token (evita fuga a MITM)
		fp, err := fetchPeerCertFingerprint(base)
		if err != nil {
			return nil, err
		}
		return H{"ok": true, "fingerprintOnly": true, "fingerprint": fp}, nil
	}
	fp, ok := normalizeSHA256Fingerprint(req.Fingerprint)
	if !ok {
		return nil, bad("huella TLS SHA-256 inválida (déjala vacía y pulsa 'Probar' para detectarla)")
	}
	hc, getFP, closeIdle := drivePeerHTTPClient(fp, false)
	defer closeIdle()
	hreq, err := http.NewRequest("GET", base+"/api/drive/sync/info", nil)
	if err != nil {
		return nil, err
	}
	hreq.Header.Set("Authorization", "Bearer "+strings.TrimSpace(req.Token))
	resp, err := hc.Do(hreq)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var out struct {
		OK       bool          `json:"ok"`
		Hostname string        `json:"hostname"`
		Device   string        `json:"device"`
		Folders  []DriveFolder `json:"folders"`
		Error    string        `json:"error"`
	}
	_ = json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&out)
	if resp.StatusCode != 200 || !out.OK {
		if out.Error != "" {
			return nil, bad("%s", out.Error)
		}
		return nil, bad("error HTTP %d desde NAS remoto", resp.StatusCode)
	}
	return H{"ok": true, "hostname": out.Hostname, "device": out.Device, "folders": out.Folders, "fingerprint": getFP()}, nil
}

func postDrivePeerSave(r *http.Request) (any, error) {
	var req DrivePeer
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	req.Name = strings.TrimSpace(req.Name)
	if !reDriveName.MatchString(req.Name) {
		return nil, bad("nombre de tarea JecoNAS Mirror inválido")
	}
	base, err := validPeerURL(req.RemoteURL)
	if err != nil {
		return nil, err
	}
	req.RemoteURL = base
	req.Token = strings.TrimSpace(req.Token)
	fp, fpOK := normalizeSHA256Fingerprint(req.Fingerprint)
	if !fpOK {
		return nil, bad("huella TLS SHA-256 obligatoria o inválida (pulsa 'Probar' para obtenerla)")
	}
	req.Fingerprint = fp
	if req.Token == "" || req.LocalFolderID == "" || req.RemoteFolderID == "" {
		return nil, bad("faltan datos obligatorios (token, carpeta local o remota)")
	}
	if req.Mode != "bidirectional" && req.Mode != "backup" && req.Mode != "download" {
		req.Mode = "bidirectional"
	}
	if req.IntervalMin < 1 || req.IntervalMin > 1440 {
		req.IntervalMin = 15
	}
	req.Excludes = cleanExcludes(req.Excludes)
	req.Enabled = true

	driveMu.Lock()
	defer driveMu.Unlock()
	cfg := loadDriveConfigLocked()
	if _, ok := findDriveFolder(cfg, req.LocalFolderID); !ok {
		return nil, bad("carpeta local no encontrada en JecoNAS Sync")
	}
	if len(cfg.Peers) >= 16 {
		return nil, bad("máximo 16 tareas JecoNAS Mirror NAS↔NAS")
	}
	req.ID = "peer_" + newID()
	cfg.Peers = append(cfg.Peers, req)
	return H{"ok": true, "id": req.ID}, saveDriveConfigLocked(cfg)
}

func postDrivePeerDelete(r *http.Request) (any, error) {
	var req struct{ ID string `json:"id"` }
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	driveMu.Lock()
	cfg := loadDriveConfigLocked()
	var out []DrivePeer
	for _, p := range cfg.Peers {
		if p.ID != req.ID {
			out = append(out, p)
		}
	}
	cfg.Peers = out
	err := saveDriveConfigLocked(cfg)
	driveMu.Unlock()

	peerStateMu.Lock()
	loadShareSyncStateLocked()
	delete(shareSyncState, req.ID)
	saveShareSyncStateLocked()
	peerStateMu.Unlock()
	return H{"ok": true}, err
}

func postDrivePeerRun(r *http.Request) (any, error) {
	var req struct{ ID string `json:"id"` }
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	go runShareSyncPeerByID(req.ID)
	return H{"ok": true, "message": "Sincronización NAS↔NAS iniciada"}, nil
}

func driveShareSyncLoop() {
	if mock {
		return
	}
	lastExec := map[string]time.Time{}
	t := time.NewTicker(60 * time.Second)
	defer t.Stop()
	for range t.C {
		driveMu.Lock()
		cfg := loadDriveConfigLocked()
		driveMu.Unlock()
		if !cfg.Enabled || len(cfg.Peers) == 0 {
			continue
		}
		for _, p := range cfg.Peers {
			if !p.Enabled {
				continue
			}
			iv := time.Duration(max(1, p.IntervalMin)) * time.Minute
			if time.Since(lastExec[p.ID]) >= iv {
				lastExec[p.ID] = time.Now()
				go runShareSyncPeerByID(p.ID)
			}
		}
	}
}

func runShareSyncPeerByID(peerID string) {
	peerRunMu.Lock()
	if peerRunning[peerID] {
		peerRunMu.Unlock()
		return
	}
	peerRunning[peerID] = true
	peerRunMu.Unlock()
	defer func() {
		peerRunMu.Lock()
		delete(peerRunning, peerID)
		peerRunMu.Unlock()
	}()

	driveMu.Lock()
	cfg := loadDriveConfigLocked()
	var peer *DrivePeer
	for i := range cfg.Peers {
		if cfg.Peers[i].ID == peerID {
			cp := cfg.Peers[i]
			peer = &cp
			break
		}
	}
	driveMu.Unlock()
	if peer == nil {
		return
	}
	fld, ok := findDriveFolder(cfg, peer.LocalFolderID)
	if !ok {
		updatePeerStatus(peerID, "Error: carpeta local no encontrada")
		return
	}
	rootReal, err := filepath.EvalSymlinks(fld.Path)
	if err != nil {
		updatePeerStatus(peerID, "Error: carpeta local no montada")
		return
	}

	hc, _, closeIdle := drivePeerHTTPClient(peer.Fingerprint, false)
	defer closeIdle()

	mreq, err := http.NewRequest("GET", peer.RemoteURL+"/api/drive/sync/manifest?folder="+url.QueryEscape(peer.RemoteFolderID), nil)
	if err != nil {
		updatePeerStatus(peerID, "Error URL: "+err.Error())
		return
	}
	mreq.Header.Set("Authorization", "Bearer "+peer.Token)
	resp, err := hc.Do(mreq)
	if err != nil {
		updatePeerStatus(peerID, "Error red: "+err.Error())
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		updatePeerStatus(peerID, fmt.Sprintf("Error remoto HTTP %d", resp.StatusCode))
		return
	}
	var remOut struct {
		Entries []DriveManifestEntry `json:"entries"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(&remOut); err != nil {
		updatePeerStatus(peerID, "Error leyendo manifiesto remoto")
		return
	}
	remMap := map[string]DriveManifestEntry{}
	for _, e := range remOut.Entries {
		if _, cleanRel, err := resolveDriveFile(fld.Path, e.Rel); err == nil {
			if !matchesDriveExclude(cleanRel, peer.Excludes) && !matchesDriveExclude(cleanRel, fld.Excludes) {
				e.Rel = cleanRel
				remMap[cleanRel] = e
			}
		}
	}

	locMap := map[string]DriveManifestEntry{}
	_ = filepath.WalkDir(rootReal, func(path string, d fs.DirEntry, err error) error {
		if err != nil || path == rootReal {
			return nil
		}
		rel, err := filepath.Rel(rootReal, path)
		if err != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if isIgnoredRelPath(rel) || matchesDriveExclude(rel, peer.Excludes) || matchesDriveExclude(rel, fld.Excludes) {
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
		sha, err := cachedFileSHA256(path, info.Size(), info.ModTime().Unix())
		if err != nil {
			return nil
		}
		locMap[rel] = DriveManifestEntry{Rel: rel, Size: info.Size(), Mtime: info.ModTime().Unix(), SHA256: sha}
		return nil
	})

	peerStateMu.Lock()
	loadShareSyncStateLocked()
	prev := map[string]DriveManifestEntry{}
	for k, v := range shareSyncState[peerID] {
		prev[k] = v
	}
	peerStateMu.Unlock()

	next := map[string]DriveManifestEntry{}
	all := map[string]bool{}
	for k := range locMap {
		all[k] = true
	}
	for k := range remMap {
		all[k] = true
	}
	for k := range prev {
		all[k] = true
	}

	transferred := 0
	for rel := range all {
		fullLocal, cleanRel, err := resolveDriveFile(fld.Path, rel)
		if err != nil {
			continue
		}
		l, hasL := locMap[cleanRel]
		r, hasR := remMap[cleanRel]
		p, hasP := prev[cleanRel]

		switch peer.Mode {
		case "backup":
			if hasL && (!hasR || l.SHA256 != r.SHA256) {
				if peerUpload(hc, peer, cleanRel, fullLocal, l.Mtime) == nil {
					next[cleanRel] = l
					transferred++
					recordDriveEvent("Mirror:"+peer.Name, fld.Name, "upload", cleanRel, l.Size)
				}
			} else if hasL {
				next[cleanRel] = l
			}
		case "download":
			if hasR && (!hasL || l.SHA256 != r.SHA256) {
				if hasL && fld.MaxVersions > 0 {
					archiveDriveVersion(rootReal, fullLocal, cleanRel, fld.MaxVersions)
				}
				if peerDownload(hc, peer, cleanRel, fullLocal, r.Mtime, r.SHA256) == nil {
					next[cleanRel] = r
					transferred++
					recordDriveEvent("Mirror:"+peer.Name, fld.Name, "download", cleanRel, r.Size)
				}
			} else if !hasR && hasL && hasP {
				if fld.MaxVersions > 0 {
					archiveDriveVersion(rootReal, fullLocal, cleanRel, fld.MaxVersions)
				}
				_ = os.Remove(fullLocal)
				recordDriveEvent("Mirror:"+peer.Name, fld.Name, "delete", cleanRel, 0)
			} else if hasR {
				next[cleanRel] = r
			}
		default: // 3-way bidirectional with .conflict protection
			if hasL && hasR {
				if l.SHA256 == r.SHA256 {
					next[cleanRel] = r
					continue
				}
				lChg := !hasP || l.SHA256 != p.SHA256
				rChg := !hasP || r.SHA256 != p.SHA256
				if lChg && !rChg {
					if peerUpload(hc, peer, cleanRel, fullLocal, l.Mtime) == nil {
						next[cleanRel] = l
						transferred++
						recordDriveEvent("Mirror:"+peer.Name, fld.Name, "upload", cleanRel, l.Size)
					}
				} else if rChg && !lChg {
					if fld.MaxVersions > 0 {
						archiveDriveVersion(rootReal, fullLocal, cleanRel, fld.MaxVersions)
					}
					if peerDownload(hc, peer, cleanRel, fullLocal, r.Mtime, r.SHA256) == nil {
						next[cleanRel] = r
						transferred++
						recordDriveEvent("Mirror:"+peer.Name, fld.Name, "download", cleanRel, r.Size)
					}
				} else {
					ext := filepath.Ext(fullLocal)
					confPath := fmt.Sprintf("%s.conflict-%s%s", strings.TrimSuffix(fullLocal, ext), time.Now().Format("20060102-150405"), ext)
					if os.Rename(fullLocal, confPath) == nil {
						if peerDownload(hc, peer, cleanRel, fullLocal, r.Mtime, r.SHA256) == nil {
							next[cleanRel] = r
							transferred++
						}
						recordDriveEvent("Mirror:"+peer.Name, fld.Name, "conflict", cleanRel, l.Size)
					}
				}
			} else if hasL && !hasR {
				if hasP && l.SHA256 == p.SHA256 {
					if fld.MaxVersions > 0 {
						archiveDriveVersion(rootReal, fullLocal, cleanRel, fld.MaxVersions)
					}
					_ = os.Remove(fullLocal)
					recordDriveEvent("Mirror:"+peer.Name, fld.Name, "delete", cleanRel, 0)
				} else {
					if peerUpload(hc, peer, cleanRel, fullLocal, l.Mtime) == nil {
						next[cleanRel] = l
						transferred++
						recordDriveEvent("Mirror:"+peer.Name, fld.Name, "upload", cleanRel, l.Size)
					}
				}
			} else if !hasL && hasR {
				if hasP && r.SHA256 == p.SHA256 {
					if peerDeleteRemote(hc, peer, cleanRel) == nil {
						recordDriveEvent("Mirror:"+peer.Name, fld.Name, "delete", cleanRel, 0)
					} else {
						next[cleanRel] = r
					}
				} else {
					if peerDownload(hc, peer, cleanRel, fullLocal, r.Mtime, r.SHA256) == nil {
						next[cleanRel] = r
						transferred++
						recordDriveEvent("Mirror:"+peer.Name, fld.Name, "download", cleanRel, r.Size)
					}
				}
			}
		}
	}
	driveMu.Lock()
	stillExists := false
	for _, p := range loadDriveConfigLocked().Peers {
		if p.ID == peerID {
			stillExists = true
			break
		}
	}
	driveMu.Unlock()
	if !stillExists {
		return
	}
	peerStateMu.Lock()
	loadShareSyncStateLocked()
	shareSyncState[peerID] = next
	saveShareSyncStateLocked()
	peerStateMu.Unlock()

	updatePeerStatus(peerID, fmt.Sprintf("OK (%d transferidos)", transferred))
}

func peerUpload(hc *http.Client, p *DrivePeer, rel, fullLocal string, mtime int64) error {
	f, err := os.Open(fullLocal)
	if err != nil {
		return err
	}
	defer f.Close()
	u := fmt.Sprintf("%s/api/drive/sync/file?folder=%s&rel=%s&mtime=%d", p.RemoteURL, url.QueryEscape(p.RemoteFolderID), url.QueryEscape(rel), mtime)
	req, err := http.NewRequest("PUT", u, f)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+p.Token)
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return nil
}

func peerDeleteRemote(hc *http.Client, p *DrivePeer, rel string) error {
	u := fmt.Sprintf("%s/api/drive/sync/file?folder=%s&rel=%s", p.RemoteURL, url.QueryEscape(p.RemoteFolderID), url.QueryEscape(rel))
	req, err := http.NewRequest("DELETE", u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+p.Token)
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return nil
}

func peerDownload(hc *http.Client, p *DrivePeer, rel, fullLocal string, mtime int64, wantSHA string) error {
	want := strings.ToLower(strings.TrimSpace(wantSHA))
	if len(want) != 64 {
		return errors.New("el manifiesto remoto no incluye SHA-256 válido")
	}
	u := fmt.Sprintf("%s/api/drive/sync/file?folder=%s&rel=%s", p.RemoteURL, url.QueryEscape(p.RemoteFolderID), url.QueryEscape(rel))
	req, err := http.NewRequest("GET", u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+p.Token)
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	parent := filepath.Dir(fullLocal)
	if err := os.MkdirAll(parent, 0o775); err != nil {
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
	const maxPeerDownloadBytes = int64(4) << 30
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, h), io.LimitReader(resp.Body, maxPeerDownloadBytes+1))
	if err != nil {
		_ = tmp.Close()
		return err
	}
	if n > maxPeerDownloadBytes {
		_ = tmp.Close()
		return errors.New("archivo remoto excede el límite permitido (4 GiB)")
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	gotSHA := hex.EncodeToString(h.Sum(nil))
	if gotSHA != want {
		return fmt.Errorf("integridad SHA-256 inválida (%s != %s)", gotSHA[:12], want[:12])
	}
	if mtime > 0 {
		t := time.Unix(mtime, 0)
		_ = os.Chtimes(tmpPath, t, t)
	}
	if err := os.Rename(tmpPath, fullLocal); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func updatePeerStatus(peerID, status string) {
	driveMu.Lock()
	defer driveMu.Unlock()
	cfg := loadDriveConfigLocked()
	for i := range cfg.Peers {
		if cfg.Peers[i].ID == peerID {
			cfg.Peers[i].LastRun = time.Now().Format("2006-01-02 15:04")
			cfg.Peers[i].LastStatus = status
			_ = saveDriveConfigLocked(cfg)
			break
		}
	}
}
