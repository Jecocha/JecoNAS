package main

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"io"
	"log"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

// ================================================================ WEBDAV NATIVO (RFC 4918) + SFTP (OPENSSH)

type WebDAVConfig struct {
	Enabled     bool   `json:"enabled"`
	Port        int    `json:"port"`
	TLS         bool   `json:"tls"`
	RootPath    string `json:"rootPath"`
	ReadOnly    bool   `json:"readOnly"`
	Username    string `json:"username"`
	Password    string `json:"password,omitempty"`
	PassSalt    string `json:"passSalt,omitempty"`
	PassHash    string `json:"passHash,omitempty"`
	HasPassword bool   `json:"hasPassword,omitempty"`
}

type SFTPConfig struct {
	Enabled       bool   `json:"enabled"`
	ChrootEnabled bool   `json:"chrootEnabled"`
	RootPath      string `json:"rootPath"`
	AllowUsers    string `json:"allowUsers"`
}

var (
	wdMu      sync.Mutex
	wdSrv     *http.Server
	wdLn      net.Listener
	wdRunning bool
	wdErr     string

	sftpMu sync.Mutex
)

func loadWebDAVConfig() WebDAVConfig {
	var c WebDAVConfig
	if err := loadJSON("webdav.json", &c); err != nil {
		return WebDAVConfig{Port: 5006, TLS: true, ReadOnly: false, Username: "admin"}
	}
	if c.Port == 0 {
		c.Port = 5006
	}
	if c.Username == "" {
		c.Username = "admin"
	}
	return c
}

func saveWebDAVConfig(c WebDAVConfig) error {
	c.Password = ""
	if err := saveJSON("webdav.json", c); err != nil {
		return err
	}
	_ = os.Chmod(filepath.Join(dataDir, "webdav.json"), 0o600)
	return nil
}

func checkWebDAVBasicAuth(c WebDAVConfig, r *http.Request) bool {
	hdr := r.Header.Get("Authorization")
	if !strings.HasPrefix(hdr, "Basic ") {
		return false
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(strings.TrimPrefix(hdr, "Basic ")))
	if err != nil {
		return false
	}
	parts := strings.SplitN(string(raw), ":", 2)
	if len(parts) != 2 {
		return false
	}
	u, p := parts[0], parts[1]
	if subtle.ConstantTimeCompare([]byte(u), []byte(c.Username)) != 1 {
		return false
	}
	if c.PassHash != "" && c.PassSalt != "" {
		salt, _ := hex.DecodeString(c.PassSalt)
		want, _ := hex.DecodeString(c.PassHash)
		got := pbkdf2SHA256([]byte(p), salt, 60000, 32)
		return subtle.ConstantTimeCompare(got, want) == 1
	}
	return checkPassword(u, p)
}

func resolveSafeWebDAVPath(reqPath, rootLogical string) (hostPath string, cleanRel string, err error) {
	if strings.ContainsAny(reqPath, "\x00\r\n\\") {
		return "", "", bad("ruta inválida")
	}
	rel := filepath.ToSlash(filepath.Clean("/" + reqPath))
	if strings.Contains(rel, "..") || hasSnapshotsSegment(rel) {
		return "", "", bad("ruta no permitida")
	}
	_, rootHost, err := resolveSafeDataPath(rootLogical, true)
	if err != nil {
		// Permitir lectura si es volumen RO cuando WebDAV está en modo solo lectura
		_, rootHost, err = resolveSafeReadableDataPath(rootLogical, true)
		if err != nil {
			return "", "", err
		}
	}
	target := rootHost
	if rel != "/" {
		target = filepath.Join(rootHost, filepath.FromSlash(strings.TrimPrefix(rel, "/")))
	}
	if hasSymlinkComponent(fsRoot, target) {
		return "", "", bad("enlaces simbólicos no permitidos")
	}
	if realRoot, e1 := filepath.EvalSymlinks(rootHost); e1 == nil {
		cur := target
		for {
			if realCur, e2 := filepath.EvalSymlinks(cur); e2 == nil {
				if realCur != realRoot && !strings.HasPrefix(realCur, realRoot+string(os.PathSeparator)) {
					return "", "", bad("ruta fuera de raíz WebDAV")
				}
				break
			}
			par := filepath.Dir(cur)
			if par == cur {
				break
			}
			cur = par
		}
	}
	return target, rel, nil
}

func newWebDAVHandler(cfg WebDAVConfig) http.Handler {
	var failMu sync.Mutex
	fails := map[string][]time.Time{}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ip := clientIP(r)
		now := time.Now()
		failMu.Lock()
		for k, ts := range fails {
			if len(ts) == 0 || now.Sub(ts[len(ts)-1]) > 30*time.Minute {
				delete(fails, k)
			}
		}
		var recent []time.Time
		for _, t := range fails[ip] {
			if now.Sub(t) < 2*time.Minute {
				recent = append(recent, t)
			}
		}
		if len(recent) >= 12 {
			fails[ip] = recent
			failMu.Unlock()
			http.Error(w, "Too Many Requests", http.StatusTooManyRequests)
			return
		}
		failMu.Unlock()

		if !checkWebDAVBasicAuth(cfg, r) {
			failMu.Lock()
			fails[ip] = append(fails[ip], now)
			failMu.Unlock()
			w.Header().Set("WWW-Authenticate", `Basic realm="JecoNAS WebDAV"`)
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}

		w.Header().Set("DAV", "1, 2")
		w.Header().Set("MS-Author-Via", "DAV")
		w.Header().Set("X-Content-Type-Options", "nosniff")

		if r.Method == "OPTIONS" {
			w.Header().Set("Allow", "OPTIONS, GET, HEAD, PUT, DELETE, MKCOL, COPY, MOVE, PROPFIND, LOCK, UNLOCK")
			w.WriteHeader(http.StatusOK)
			return
		}

		if cfg.ReadOnly {
			switch r.Method {
			case "PUT", "DELETE", "MKCOL", "COPY", "MOVE", "LOCK", "UNLOCK", "PROPPATCH":
				http.Error(w, "WebDAV en modo solo lectura", http.StatusForbidden)
				return
			}
		}

		hostPath, cleanRel, err := resolveSafeWebDAVPath(r.URL.Path, cfg.RootPath)
		if err != nil {
			http.Error(w, err.Error(), http.StatusForbidden)
			return
		}

		switch r.Method {
		case "GET", "HEAD":
			fi, err := os.Lstat(hostPath)
			if err != nil || fi.Mode()&os.ModeSymlink != 0 {
				http.NotFound(w, r)
				return
			}
			if fi.IsDir() {
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				if r.Method == "HEAD" {
					w.WriteHeader(http.StatusOK)
					return
				}
				des, _ := os.ReadDir(hostPath)
				var b strings.Builder
				b.WriteString("<!doctype html><meta charset=utf-8><title>JecoNAS WebDAV</title><h3>" + davXMLEscape(cleanRel) + "</h3><ul>")
				if cleanRel != "/" {
					b.WriteString(`<li><a href="../">..</a></li>`)
				}
				for _, d := range des {
					if d.Type()&os.ModeSymlink != 0 || d.Name() == ".snapshots" {
						continue
					}
					nm := d.Name()
					if d.IsDir() {
						nm += "/"
					}
					fmt.Fprintf(&b, `<li><a href="%s">%s</a></li>`, url.PathEscape(strings.TrimSuffix(nm, "/"))+func() string {
						if d.IsDir() {
							return "/"
						}
						return ""
					}(), davXMLEscape(nm))
				}
				b.WriteString("</ul>")
				_, _ = w.Write([]byte(b.String()))
				return
			}
			if !fi.Mode().IsRegular() {
				http.NotFound(w, r)
				return
			}
			f, err := os.OpenFile(hostPath, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
			if err != nil {
				http.NotFound(w, r)
				return
			}
			defer f.Close()
			if st, sErr := f.Stat(); sErr != nil || !st.Mode().IsRegular() {
				http.NotFound(w, r)
				return
			}
			http.ServeContent(w, r, filepath.Base(hostPath), fi.ModTime(), f)

		case "PROPFIND":
			if r.Body != nil {
				_, _ = io.ReadAll(io.LimitReader(r.Body, 256<<10))
			}
			fi, err := os.Lstat(hostPath)
			if err != nil || fi.Mode()&os.ModeSymlink != 0 {
				http.NotFound(w, r)
				return
			}
			depth := strings.ToLower(strings.TrimSpace(r.Header.Get("Depth")))
			if depth == "" {
				depth = "1"
			}
			type davItem struct {
				href string
				fi   os.FileInfo
			}
			hrefFor := func(rel string, isDir bool) string {
				segs := strings.Split(strings.Trim(rel, "/"), "/")
				var esc []string
				for _, s := range segs {
					if s != "" {
						esc = append(esc, url.PathEscape(s))
					}
				}
				h := "/" + strings.Join(esc, "/")
				if isDir && !strings.HasSuffix(h, "/") {
					h += "/"
				}
				return h
			}
			items := []davItem{{href: hrefFor(cleanRel, fi.IsDir()), fi: fi}}
			if fi.IsDir() && depth != "0" {
				des, _ := os.ReadDir(hostPath)
				for _, d := range des {
					if d.Type()&os.ModeSymlink != 0 || d.Name() == ".snapshots" {
						continue
					}
					subFi, err := d.Info()
					if err != nil {
						continue
					}
					subRel := strings.TrimRight(cleanRel, "/") + "/" + d.Name()
					items = append(items, davItem{href: hrefFor(subRel, subFi.IsDir()), fi: subFi})
				}
			}
			var xb strings.Builder
			xb.WriteString(`<?xml version="1.0" encoding="utf-8"?><D:multistatus xmlns:D="DAV:">`)
			for _, it := range items {
				xb.WriteString("<D:response><D:href>")
				xb.WriteString(davXMLEscape(it.href))
				xb.WriteString("</D:href><D:propstat><D:prop>")
				fmt.Fprintf(&xb, "<D:getlastmodified>%s</D:getlastmodified>", it.fi.ModTime().UTC().Format(http.TimeFormat))
				if it.fi.IsDir() {
					xb.WriteString("<D:resourcetype><D:collection/></D:resourcetype>")
				} else {
					xb.WriteString("<D:resourcetype/>")
					fmt.Fprintf(&xb, "<D:getcontentlength>%d</D:getcontentlength>", it.fi.Size())
					ct := mime.TypeByExtension(filepath.Ext(it.fi.Name()))
					if ct == "" {
						ct = "application/octet-stream"
					}
					fmt.Fprintf(&xb, "<D:getcontenttype>%s</D:getcontenttype>", davXMLEscape(ct))
				}
				xb.WriteString("</D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>")
			}
			xb.WriteString("</D:multistatus>")
			w.Header().Set("Content-Type", "application/xml; charset=utf-8")
			w.WriteHeader(http.StatusMultiStatus)
			_, _ = w.Write([]byte(xb.String()))

		case "MKCOL":
			if cleanRel == "/" {
				http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
				return
			}
			if _, err := os.Lstat(hostPath); err == nil {
				http.Error(w, "Already Exists", http.StatusMethodNotAllowed)
				return
			}
			if err := os.Mkdir(hostPath, 0o775); err != nil {
				http.Error(w, err.Error(), http.StatusConflict)
				return
			}
			w.WriteHeader(http.StatusCreated)

		case "PUT":
			if cleanRel == "/" {
				http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
				return
			}
			_, existedErr := os.Lstat(hostPath)
			tmp, err := os.CreateTemp(filepath.Dir(hostPath), ".jn-dav-*")
			if err != nil {
				http.Error(w, err.Error(), http.StatusConflict)
				return
			}
			tmpPath := tmp.Name()
			const maxDavPutBytes = int64(8) << 30
			n, err := io.Copy(tmp, io.LimitReader(r.Body, maxDavPutBytes+1))
			if err != nil {
				_ = tmp.Close()
				_ = os.Remove(tmpPath)
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			if n > maxDavPutBytes {
				_ = tmp.Close()
				_ = os.Remove(tmpPath)
				http.Error(w, "Payload Too Large", http.StatusRequestEntityTooLarge)
				return
			}
			_ = tmp.Chmod(0o664)
			if err := tmp.Close(); err != nil {
				_ = os.Remove(tmpPath)
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			if err := os.Rename(tmpPath, hostPath); err != nil {
				_ = os.Remove(tmpPath)
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			if existedErr == nil {
				w.WriteHeader(http.StatusNoContent)
			} else {
				w.WriteHeader(http.StatusCreated)
			}

		case "DELETE":
			if cleanRel == "/" {
				http.Error(w, "Forbidden", http.StatusForbidden)
				return
			}
			if err := os.RemoveAll(hostPath); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			w.WriteHeader(http.StatusNoContent)

		case "MOVE", "COPY":
			dstHdr := strings.TrimSpace(r.Header.Get("Destination"))
			du, err := url.Parse(dstHdr)
			if err != nil || du.Path == "" {
				http.Error(w, "Bad Destination", http.StatusBadRequest)
				return
			}
			dstHost, dstRel, err := resolveSafeWebDAVPath(du.Path, cfg.RootPath)
			if err != nil || dstRel == "/" {
				http.Error(w, "Forbidden Destination", http.StatusForbidden)
				return
			}
			if r.Method == "MOVE" {
				if err := os.Rename(hostPath, dstHost); err != nil {
					http.Error(w, err.Error(), http.StatusInternalServerError)
					return
				}
			} else {
				srcF, err := os.OpenFile(hostPath, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
				if err != nil {
					http.NotFound(w, r)
					return
				}
				defer srcF.Close()
				st, sErr := srcF.Stat()
				if sErr != nil || !st.Mode().IsRegular() {
					http.Error(w, "Solo se pueden copiar archivos regulares", http.StatusForbidden)
					return
				}
				dstF, err := os.OpenFile(dstHost, os.O_CREATE|os.O_WRONLY|os.O_TRUNC|syscall.O_NOFOLLOW, 0o664)
				if err != nil {
					http.Error(w, err.Error(), http.StatusConflict)
					return
				}
				const maxDavCopy = int64(8) << 30
				n, cErr := io.Copy(dstF, io.LimitReader(srcF, maxDavCopy+1))
				clErr := dstF.Close()
				if cErr != nil || n > maxDavCopy || clErr != nil {
					_ = os.Remove(dstHost)
					if n > maxDavCopy {
						http.Error(w, "Archivo demasiado grande", http.StatusRequestEntityTooLarge)
					} else if cErr != nil {
						http.Error(w, cErr.Error(), http.StatusInternalServerError)
					} else {
						http.Error(w, clErr.Error(), http.StatusInternalServerError)
					}
					return
				}
			}
			w.WriteHeader(http.StatusCreated)

		case "LOCK":
			tok := "urn:uuid:jeconas-" + newID()
			w.Header().Set("Lock-Token", "<"+tok+">")
			w.Header().Set("Content-Type", "application/xml; charset=utf-8")
			_, _ = fmt.Fprintf(w, `<?xml version="1.0" encoding="utf-8"?><D:prop xmlns:D="DAV:"><D:lockdiscovery><D:activelock><D:locktype><D:write/></D:locktype><D:lockscope><D:exclusive/></D:lockscope><D:depth>0</D:depth><D:timeout>Second-3600</D:timeout><D:locktoken><D:href>%s</D:href></D:locktoken></D:activelock></D:lockdiscovery></D:prop>`, tok)

		case "UNLOCK":
			w.WriteHeader(http.StatusNoContent)

		default:
			http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		}
	})
}

func davXMLEscape(s string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

func stopWebDAVLocked() {
	if wdSrv != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = wdSrv.Shutdown(ctx)
		cancel()
		wdSrv = nil
	}
	if wdLn != nil {
		_ = wdLn.Close()
		wdLn = nil
	}
	wdRunning = false
}

func startOrReloadWebDAV() {
	wdMu.Lock()
	defer wdMu.Unlock()
	stopWebDAVLocked()
	wdErr = ""
	cfg := loadWebDAVConfig()
	if !cfg.Enabled || mock {
		return
	}
	if cfg.RootPath == "" {
		mounts := readableDataMounts()
		if len(mounts) > 0 {
			cfg.RootPath = mounts[0]
		}
	}
	if cfg.RootPath == "" {
		wdErr = "sin volumen de datos disponible"
		return
	}
	addr := fmt.Sprintf(":%d", cfg.Port)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		wdErr = err.Error()
		log.Printf("WebDAV no pudo escuchar en %s: %v", addr, err)
		return
	}
	srv := &http.Server{
		Handler:           newWebDAVHandler(cfg),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	if cfg.TLS {
		srv.TLSConfig = &tls.Config{GetCertificate: getActiveCertificate, MinVersion: tls.VersionTLS12}
	}
	wdLn = ln
	wdSrv = srv
	wdRunning = true
	go func() {
		var serveErr error
		if cfg.TLS {
			serveErr = srv.ServeTLS(ln, "", "")
		} else {
			serveErr = srv.Serve(ln)
		}
		if serveErr != nil && serveErr != http.ErrServerClosed {
			wdMu.Lock()
			wdErr = serveErr.Error()
			wdRunning = false
			wdMu.Unlock()
		}
	}()
}

func getWebDAV(r *http.Request) (any, error) {
	wdMu.Lock()
	c := loadWebDAVConfig()
	runState := wdRunning
	errStr := wdErr
	wdMu.Unlock()
	hasPass := c.PassHash != ""
	c.PassHash = ""
	c.PassSalt = ""
	c.Password = ""
	return H{
		"config":      c,
		"hasPassword": hasPass,
		"running":     runState || (mock && c.Enabled),
		"error":       errStr,
		"mounts":      readableDataMounts(),
	}, nil
}

func postWebDAV(r *http.Request) (any, error) {
	var req WebDAVConfig
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	if req.Port < 1024 || req.Port > 65535 {
		return nil, bad("puerto WebDAV inválido (usa 1024 - 65535)")
	}
	if svc, conflict := reservedNasPorts[req.Port]; conflict {
		return nil, bad("el puerto %d está reservado para %s", req.Port, svc)
	}
	pCfg := loadPanelPorts()
	if req.Port == pCfg.HTTPPort || req.Port == pCfg.HTTPSPort {
		return nil, bad("el puerto %d está en uso por el panel web", req.Port)
	}
	req.Username = strings.TrimSpace(req.Username)
	if !reUsername.MatchString(req.Username) {
		return nil, bad("usuario WebDAV inválido")
	}
	if req.Enabled {
		if req.ReadOnly {
			clean, _, err := resolveSafeReadableDataPath(req.RootPath, true)
			if err != nil {
				return nil, bad("carpeta raíz WebDAV inválida: %v", err)
			}
			req.RootPath = clean
		} else {
			clean, _, err := resolveSafeDataPath(req.RootPath, true)
			if err != nil {
				return nil, bad("carpeta raíz WebDAV inválida: %v", err)
			}
			req.RootPath = clean
		}
	}

	wdMu.Lock()
	prev := loadWebDAVConfig()
	if req.Password != "" {
		if len(req.Password) < 6 || len(req.Password) > 128 {
			wdMu.Unlock()
			return nil, bad("la contraseña WebDAV debe tener entre 6 y 128 caracteres")
		}
		salt := make([]byte, 16)
		_, _ = rand.Read(salt)
		req.PassSalt = hex.EncodeToString(salt)
		req.PassHash = hex.EncodeToString(pbkdf2SHA256([]byte(req.Password), salt, 60000, 32))
	} else {
		req.PassSalt = prev.PassSalt
		req.PassHash = prev.PassHash
	}
	if err := saveWebDAVConfig(req); err != nil {
		wdMu.Unlock()
		return nil, err
	}
	wdMu.Unlock()

	startOrReloadWebDAV()
	return getWebDAV(r)
}

// ================================================================ SFTP (OPENSSH INTERNAL-SFTP)

func loadSFTPConfig() SFTPConfig {
	var c SFTPConfig
	if err := loadJSON("sftp.json", &c); err != nil {
		return SFTPConfig{Enabled: false, ChrootEnabled: false, RootPath: "/data"}
	}
	return c
}

func getSFTP(r *http.Request) (any, error) {
	sftpMu.Lock()
	c := loadSFTPConfig()
	sftpMu.Unlock()
	sshActive := false
	if mock {
		sshActive, _ = mockServiceState("ssh")
	} else {
		out, _ := run("systemctl", "is-active", "ssh")
		sshActive = strings.TrimSpace(out) == "active"
	}
	return H{"config": c, "sshActive": sshActive, "mounts": dataMounts()}, nil
}

func sshdConfigDefinesSFTPSubsystem() bool {
	raw := readSys("/etc/ssh/sshd_config")
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) >= 2 && strings.EqualFold(fields[0], "Subsystem") && strings.EqualFold(fields[1], "sftp") {
			return true
		}
	}
	return false
}

func validateSFTPChrootOwnership(cleanPath string) error {
	cur := filepath.Clean(cleanPath)
	for {
		hostP := sysPath(cur)
		fi, err := os.Lstat(hostP)
		if err != nil {
			return bad("ruta Chroot SFTP inaccesible (%s): %v", cur, err)
		}
		if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
			return bad("ChrootDirectory %s debe ser un directorio real (sin enlaces simbólicos)", cur)
		}
		if st, ok := fi.Sys().(*syscall.Stat_t); ok && st.Uid != 0 {
			return bad("OpenSSH ChrootDirectory exige propietario root:root en toda la ruta (falla %s con UID %d)", cur, st.Uid)
		}
		if fi.Mode().Perm()&0o022 != 0 {
			return bad("OpenSSH ChrootDirectory exige permisos sin escritura de grupo ni terceros (<= 0755) en %s", cur)
		}
		if cur == "/" {
			break
		}
		next := filepath.Dir(cur)
		if next == cur {
			break
		}
		cur = next
	}
	return nil
}

func postSFTP(r *http.Request) (any, error) {
	var req SFTPConfig
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	var cleanUsers []string
	if strings.TrimSpace(req.AllowUsers) != "" {
		for _, u := range strings.FieldsFunc(req.AllowUsers, func(ch rune) bool { return ch == ',' || ch == ' ' || ch == '\t' }) {
			if !reUsername.MatchString(u) || u == "root" {
				return nil, bad("usuario SFTP inválido: %s", u)
			}
			cleanUsers = append(cleanUsers, u)
		}
	}
	req.AllowUsers = strings.Join(cleanUsers, ",")
	if req.ChrootEnabled {
		clean, _, err := resolveSafeDataPath(req.RootPath, true)
		if err != nil {
			return nil, bad("ruta Chroot SFTP inválida: %v", err)
		}
		req.RootPath = clean
		if len(cleanUsers) == 0 {
			return nil, bad("indica al menos un usuario permitido para activar Chroot SFTP")
		}
		if req.Enabled && !mock {
			if err := validateSFTPChrootOwnership(req.RootPath); err != nil {
				return nil, err
			}
		}
	}

	sftpMu.Lock()

	var b strings.Builder
	b.WriteString("# Generado por JecoNAS OS (SFTP)\n")
	if req.Enabled {
		if !sshdConfigDefinesSFTPSubsystem() {
			b.WriteString("Subsystem sftp internal-sftp\n")
		}
		if req.ChrootEnabled && req.RootPath != "" && len(cleanUsers) > 0 {
			fmt.Fprintf(&b, "Match User %s\n", req.AllowUsers)
			fmt.Fprintf(&b, "  ChrootDirectory %s\n", req.RootPath)
			b.WriteString("  ForceCommand internal-sftp\n  AllowTcpForwarding no\n  X11Forwarding no\n")
		}
	}
	if err := writeSys("/etc/ssh/sshd_config.d/jeconas-sftp.conf", b.String(), 0o644); err != nil {
		sftpMu.Unlock()
		return nil, err
	}
	if !mock {
		if keys, _ := filepath.Glob(sysPath("/etc/ssh/ssh_host_*_key")); len(keys) == 0 {
			if _, err := run("ssh-keygen", "-A"); err != nil {
				sftpMu.Unlock()
				return nil, fmt.Errorf("no se pudieron generar las claves del servidor SSH: %w", err)
			}
		}
		if _, err := run("sshd", "-t"); err != nil {
			_ = os.Remove(sysPath("/etc/ssh/sshd_config.d/jeconas-sftp.conf"))
			sftpMu.Unlock()
			return nil, fmt.Errorf("configuración sshd inválida: %w", err)
		}
		if req.Enabled {
			_, _ = run("systemctl", "enable", "--now", "ssh")
			_, _ = run("systemctl", "reload-or-restart", "ssh")
		} else if _, activeErr := run("systemctl", "is-active", "--quiet", "ssh"); activeErr == nil {
			_, _ = run("systemctl", "reload", "ssh")
		}
	}
	if err := saveJSON("sftp.json", req); err != nil {
		sftpMu.Unlock()
		return nil, err
	}
	sftpMu.Unlock()
	return getSFTP(r)
}
