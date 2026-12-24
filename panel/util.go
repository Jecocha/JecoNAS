package main

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

type H map[string]any

// ---------------------------------------------------------------- HTTP / JSON

type apiErr struct {
	code int
	msg  string
}

func (e apiErr) Error() string { return e.msg }

func bad(format string, a ...any) error { return apiErr{400, fmt.Sprintf(format, a...)} }

func api(fn func(r *http.Request) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(15 * time.Second))
		v, err := fn(r)
		if err != nil {
			code := 500
			var ae apiErr
			if errors.As(err, &ae) {
				code = ae.code
			}
			if devLogEnabled() {
				lvl := "WARN"
				if code >= 500 {
					lvl = "ERROR"
				}
				devLogAdd("SRV", lvl, "API", fmt.Sprintf("%s %s -> %d", r.Method, r.URL.Path, code), err.Error())
			}
			writeJSON(w, code, H{"error": err.Error()})
			return
		}
		if v == nil {
			v = H{"ok": true}
		}
		writeJSON(w, 200, v)
	}
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func readJSON(r *http.Request, v any) error {
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 1<<20))
	if err := dec.Decode(v); err != nil {
		return bad("JSON inválido: %v", err)
	}
	return nil
}

// ---------------------------------------------------------------- comandos

var cmdLog = struct {
	sync.Mutex
	lines []string
}{}

func logCmd(s string) {
	cmdLog.Lock()
	cmdLog.lines = append(cmdLog.lines, time.Now().Format("15:04:05 ")+s)
	if len(cmdLog.lines) > 200 {
		cmdLog.lines = cmdLog.lines[len(cmdLog.lines)-200:]
	}
	cmdLog.Unlock()
}

// run ejecuta un comando del sistema (o su simulacion en modo mock).
func run(name string, args ...string) (string, error) { return runIn("", name, args...) }

func runIn(stdin string, name string, args ...string) (string, error) {
	return runCtx(30*time.Second, stdin, name, args...)
}

func runCtx(timeout time.Duration, stdin string, name string, args ...string) (string, error) {
	if mock {
		out, err := mockExec(stdin, name, args...)
		if devLogEnabled() {
			if err != nil {
				devLogAdd("SRV", "ERROR", "CMD", sanitizeCmdForDevLog(name, args), err.Error())
			} else if isMutating(name, args) {
				devLogAdd("SRV", "INFO", "CMD", sanitizeCmdForDevLog(name, args), "")
			}
		}
		return out, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = append(os.Environ(), "LC_ALL=C", "LANG=C")
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var out, errb bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errb
	err := cmd.Run()
	if isMutating(name, args) {
		logCmd(name + " " + strings.Join(args, " "))
	}
	if err != nil {
		msg := strings.TrimSpace(errb.String())
		if msg == "" {
			msg = strings.TrimSpace(out.String())
		}
		if devLogEnabled() {
			devLogAdd("SRV", "ERROR", "CMD", sanitizeCmdForDevLog(name, args), fmt.Sprintf("%v %s", err, msg))
		}
		return out.String(), fmt.Errorf("%s: %v %s", name, err, msg)
	}
	if devLogEnabled() && isMutating(name, args) {
		devLogAdd("SRV", "INFO", "CMD", sanitizeCmdForDevLog(name, args), "")
	}
	return out.String(), nil
}

func hasActiveRaidResync(mdstat string) bool {
	for _, line := range strings.Split(mdstat, "\n") {
		if strings.Contains(line, "resync") || strings.Contains(line, "recovery") || strings.Contains(line, "reshape") {
			return true
		}
	}
	return false
}

var (
	raidThrottleMu   sync.Mutex
	raidThrottleRef  int
	raidThrottleOrig string
)

// withRaidResyncThrottled limita temporalmente dev.raid.speed_limit_max durante resync
// para que systemctl/shares no sufran timeouts en el SoC mononúcleo Armada 370.
func withRaidResyncThrottled(fn func() error) error {
	if !mock {
		const sysPathMax = "/proc/sys/dev/raid/speed_limit_max"
		mdBytes, _ := os.ReadFile("/proc/mdstat")
		if hasActiveRaidResync(string(mdBytes)) {
			if curBytes, err := os.ReadFile(sysPathMax); err == nil {
				cur := strings.TrimSpace(string(curBytes))
				curVal, _ := strconv.Atoi(cur)
				raidThrottleMu.Lock()
				if curVal > 10000 {
					if raidThrottleRef == 0 {
						raidThrottleOrig = cur
						_ = os.WriteFile(sysPathMax, []byte("10000\n"), 0o644)
					}
					raidThrottleRef++
					defer func() {
						raidThrottleMu.Lock()
						raidThrottleRef--
						if raidThrottleRef == 0 && raidThrottleOrig != "" {
							_ = os.WriteFile(sysPathMax, []byte(raidThrottleOrig+"\n"), 0o644)
							raidThrottleOrig = ""
						}
						raidThrottleMu.Unlock()
					}()
				}
				raidThrottleMu.Unlock()
			}
		}
	}
	return fn()
}

func isMutating(name string, args []string) bool {
	switch name {
	case "smartctl", "lsblk", "findmnt", "ip", "ethtool", "wg", "journalctl", "pdbedit", "mdadm", "btrfs", "blkid":
		if len(args) > 0 && (args[0] == "set" || args[0] == "-t" || args[0] == "--create" || args[0] == "scrub" || args[0] == "link" || args[0] == "addr" || args[0] == "route" || args[0] == "-s") {
			return true
		}
		return false
	}
	return true
}

// ---------------------------------------------------------------- ficheros

func sysPath(p string) string {
	if fsRoot == "/" {
		return p
	}
	return filepath.Join(fsRoot, p)
}

func readSys(p string) string {
	b, err := os.ReadFile(sysPath(p))
	if err != nil {
		return ""
	}
	return string(b)
}

// writeSys escribe de forma atomica (temp unico + rename) un fichero de sistema.
func writeSys(p string, data string, mode os.FileMode) error {
	full := sysPath(p)
	dir := filepath.Dir(full)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".jn-tmp-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	if _, err := f.WriteString(data); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Chmod(mode); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	logCmd("write " + p)
	if err := os.Rename(tmp, full); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func readFileTrim(p string) string {
	b, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func loadJSON(name string, v any) error {
	b, err := os.ReadFile(filepath.Join(dataDir, name))
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

func saveJSON(name string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	p := filepath.Join(dataDir, name)
	f, err := os.CreateTemp(dataDir, ".jn-json-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	if _, err := f.Write(b); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Chmod(0o600); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, p); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func writeFileAtomic(p string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(p)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".jn-tmp-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	if _, err := f.Write(data); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Chmod(mode); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, p); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// ---------------------------------------------------------------- autenticacion

type authConf struct {
	User               string   `json:"user"`
	Salt               string   `json:"salt"`
	Hash               string   `json:"hash"`
	Iter               int      `json:"iter"`
	MustChange         bool     `json:"mustChange"`
	SetupDone          bool     `json:"setupDone,omitempty"`
	IdleTimeoutMin     *int     `json:"idleTimeoutMin,omitempty"`
	TOTPEnabled        bool     `json:"totpEnabled,omitempty"`
	TOTPSecret         string   `json:"totpSecret,omitempty"`
	TOTPPendingSecret  string   `json:"totpPendingSecret,omitempty"`
	TOTPLastStep       int64    `json:"totpLastStep,omitempty"`
	TOTPRecoveryHashes []string `json:"totpRecoveryHashes,omitempty"`
}

type sessionRec struct {
	created time.Time
	exp     time.Time
	ip      string
}

var reAdminUsername = regexp.MustCompile(`^[a-z][a-z0-9_-]{1,31}$`)

func validateAdminUsername(u string) (string, error) {
	u = strings.TrimSpace(u)
	if !reAdminUsername.MatchString(u) {
		return "", bad("nombre de usuario inválido (2-32 minúsculas, números, _ o -, empezando por letra)")
	}
	switch u {
	case "root", "nobody", "daemon", "bin", "sys", "www-data", "systemd-network", "systemd-resolve", "messagebus":
		return "", bad("el nombre '%s' está reservado por el sistema", u)
	}
	return u, nil
}

func clientIP(r *http.Request) string {
	if r == nil {
		return ""
	}
	ip, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return ip
}

var (
	authMu   sync.Mutex
	auth     authConf
	sessions = map[string]sessionRec{}
)

const (
	defaultIdleTimeoutMin = 5             // Cierre automático por inactividad por defecto (5 min)
	sessionMaxAge         = 8 * time.Hour // Vida máxima absoluta de sesión (salvo si se desactiva)
	maxSessions           = 64
)

func getIdleTimeoutMinLocked() int {
	if auth.IdleTimeoutMin == nil {
		return defaultIdleTimeoutMin
	}
	m := *auth.IdleTimeoutMin
	if m < 0 {
		return 0
	}
	if m > 1440 {
		return 1440
	}
	return m
}

func sessionTTLDurationLocked() time.Duration {
	m := getIdleTimeoutMinLocked()
	if m <= 0 {
		return 0
	}
	return time.Duration(m) * time.Minute
}

func isSessionExpiredLocked(s sessionRec, now time.Time) bool {
	ttl := sessionTTLDurationLocked()
	if ttl <= 0 {
		return false
	}
	maxAge := sessionMaxAge
	if ttl > maxAge {
		maxAge = ttl
	}
	return (!s.exp.IsZero() && now.After(s.exp)) || now.Sub(s.created) > maxAge
}

func pbkdf2SHA256(pass, salt []byte, iter, keyLen int) []byte {
	prf := hmac.New(sha256.New, pass)
	var out []byte
	for block := uint32(1); len(out) < keyLen; block++ {
		prf.Reset()
		prf.Write(salt)
		prf.Write([]byte{byte(block >> 24), byte(block >> 16), byte(block >> 8), byte(block)})
		u := prf.Sum(nil)
		t := append([]byte(nil), u...)
		for i := 1; i < iter; i++ {
			prf.Reset()
			prf.Write(u)
			u = prf.Sum(u[:0])
			for j := range t {
				t[j] ^= u[j]
			}
		}
		out = append(out, t...)
	}
	return out[:keyLen]
}

func setAdminCredentials(user, pass string, mustChange bool) error {
	next := auth
	if next.User == "" {
		next.User = "admin"
	}
	if strings.TrimSpace(user) != "" {
		cleanUser, err := validateAdminUsername(user)
		if err != nil {
			return err
		}
		next.User = cleanUser
	}
	if pass != "" {
		salt := make([]byte, 16)
		rand.Read(salt)
		next.Salt = hex.EncodeToString(salt)
		next.Iter = 60000
		next.Hash = hex.EncodeToString(pbkdf2SHA256([]byte(pass), salt, next.Iter, 32))
	}
	next.MustChange = mustChange
	if !mustChange {
		next.SetupDone = true
	}
	if err := saveJSON("auth.json", next); err != nil {
		return err
	}
	auth = next
	// Invalidar todas las sesiones existentes solo tras persistir credenciales
	clear(sessions)
	return nil
}

func setAdminPassword(pass string, mustChange bool) error {
	return setAdminCredentials("", pass, mustChange)
}

func markSetupDone() error {
	authMu.Lock()
	defer authMu.Unlock()
	next := auth
	next.SetupDone = true
	if err := saveJSON("auth.json", next); err != nil {
		return err
	}
	auth = next
	return nil
}

// resetAdminPassPreservingSetup restablece las credenciales admin a admin/password con cambio obligatorio sin perder red ni shares.
func resetAdminPassPreservingSetup() error {
	authMu.Lock()
	if err := loadJSON("auth.json", &auth); err != nil {
		auth = authConf{User: "admin", SetupDone: true}
	}
	setupDone := auth.SetupDone
	auth.TOTPEnabled = false
	auth.TOTPSecret = ""
	auth.TOTPRecoveryHashes = nil
	auth.TOTPPendingSecret = ""
	err := setAdminCredentials("admin", "password", true)
	if err == nil && setupDone && !auth.SetupDone {
		auth.SetupDone = true
		err = saveJSON("auth.json", auth)
	}
	authMu.Unlock()
	if !mock {
		_, _ = runIn("admin:password\n", "chpasswd")
		_, _ = runIn("password\npassword\n", "smbpasswd", "-a", "-s", "--", "admin")
	}
	return err
}

func authInit() {
	marker := filepath.Join(dataDir, ".reset_admin_pass")
	if _, merr := os.Stat(marker); merr == nil {
		_ = os.Remove(marker)
		if err := resetAdminPassPreservingSetup(); err != nil {
			log.Printf("error aplicando .reset_admin_pass: %v", err)
		} else {
			log.Printf("contraseña de administrador restablecida a 'password' mediante Boot Menu")
		}
		return
	}
	if err := loadJSON("auth.json", &auth); err != nil || auth.Hash == "" {
		auth = authConf{User: "admin"}
		if err := setAdminPassword("password", true); err != nil {
			log.Printf("no se pudo guardar auth.json: %v", err)
		}
		log.Printf("panel inicializado: cambia la contraseña por defecto en el primer acceso")
	}
}

func checkPassword(user, pass string) bool {
	if len(user) > 64 || len(pass) > 256 {
		return false
	}
	// Copiar credenciales bajo authMu y soltar el lock ANTES de PBKDF2 para evitar DoS
	authMu.Lock()
	u, saltHex, hashHex, iter := auth.User, auth.Salt, auth.Hash, auth.Iter
	authMu.Unlock()

	salt, _ := hex.DecodeString(saltHex)
	want, _ := hex.DecodeString(hashHex)
	got := pbkdf2SHA256([]byte(pass), salt, iter, 32)
	return subtle.ConstantTimeCompare([]byte(user), []byte(u)) == 1 && subtle.ConstantTimeCompare(got, want) == 1
}

var loginFails = struct {
	sync.Mutex
	m map[string][]time.Time
}{m: map[string][]time.Time{}}

type loginBlockedInfo struct {
	IP       string `json:"ip"`
	Attempts int    `json:"attempts"`
	Expires  string `json:"expires"`
}

func getLoginBlockedIPs() []loginBlockedInfo {
	now := time.Now()
	loginFails.Lock()
	defer loginFails.Unlock()
	var out []loginBlockedInfo
	for ip, list := range loginFails.m {
		var keep []time.Time
		for _, t := range list {
			if now.Sub(t) < 5*time.Minute {
				keep = append(keep, t)
			}
		}
		if len(keep) == 0 {
			delete(loginFails.m, ip)
			continue
		}
		loginFails.m[ip] = keep
		if len(keep) >= 8 {
			exp := keep[0].Add(5 * time.Minute)
			out = append(out, loginBlockedInfo{
				IP:       ip,
				Attempts: len(keep),
				Expires:  exp.Format("15:04:05"),
			})
		}
	}
	return out
}

func clearLoginFailIP(ip string) {
	loginFails.Lock()
	delete(loginFails.m, strings.TrimSpace(ip))
	loginFails.Unlock()
}

func issueSessionLocked(w http.ResponseWriter, r *http.Request) {
	now := time.Now()
	for k, s := range sessions {
		if isSessionExpiredLocked(s, now) {
			delete(sessions, k)
		}
	}
	if len(sessions) >= maxSessions {
		var oldestKey string
		var oldestTime time.Time
		for k, s := range sessions {
			if oldestKey == "" || s.created.Before(oldestTime) {
				oldestKey, oldestTime = k, s.created
			}
		}
		if oldestKey != "" {
			delete(sessions, oldestKey)
		}
	}
	tok := make([]byte, 32)
	rand.Read(tok)
	id := hex.EncodeToString(tok)
	var exp time.Time
	if ttl := sessionTTLDurationLocked(); ttl > 0 {
		exp = now.Add(ttl)
	}
	sessions[id] = sessionRec{created: now, exp: exp, ip: clientIP(r)}
	http.SetCookie(w, &http.Cookie{
		Name:     "jnsid",
		Value:    id,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
		Secure:   r.TLS != nil,
		MaxAge:   0,
	})
}

func handleLogin(w http.ResponseWriter, r *http.Request) {
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(15 * time.Second))
	ip, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		ip = r.RemoteAddr
	}
	now := time.Now()
	// Reservar el intento ANTES de PBKDF2 para cerrar la condición de carrera TOCTOU
	loginFails.Lock()
	if len(loginFails.m) > 1024 {
		for k, list := range loginFails.m {
			var keep []time.Time
			for _, t := range list {
				if now.Sub(t) < 5*time.Minute {
					keep = append(keep, t)
				}
			}
			if len(keep) == 0 {
				delete(loginFails.m, k)
			} else {
				loginFails.m[k] = keep
			}
		}
	}
	var recent []time.Time
	for _, t := range loginFails.m[ip] {
		if now.Sub(t) < 5*time.Minute {
			recent = append(recent, t)
		}
	}
	if len(recent) >= 8 {
		loginFails.m[ip] = recent
		loginFails.Unlock()
		go notifyAlert("login-bf-"+ip, "Intentos fallidos de acceso al panel", "IP bloqueada por múltiples contraseñas incorrectas: "+ip)
		writeJSON(w, 429, H{"error": "Demasiados intentos. Espera 5 minutos."})
		return
	}
	recent = append(recent, now)
	loginFails.m[ip] = recent
	loginFails.Unlock()

	var req struct {
		User     string `json:"user"`
		Password string `json:"password"`
		TOTP     string `json:"totp"`
		Force    bool   `json:"force"`
	}
	if err := readJSON(r, &req); err != nil {
		writeJSON(w, 400, H{"error": err.Error()})
		return
	}
	if !checkPassword(req.User, req.Password) {
		time.Sleep(700 * time.Millisecond)
		writeJSON(w, 401, H{"error": "Usuario o clave incorrectos"})
		return
	}
	authMu.Lock()
	totpOn := auth.TOTPEnabled && auth.TOTPSecret != ""
	authMu.Unlock()
	if totpOn {
		code := strings.TrimSpace(req.TOTP)
		if code == "" {
			// No consumir intento de fuerza bruta al solicitar el segundo factor
			loginFails.Lock()
			if list := loginFails.m[ip]; len(list) > 0 {
				loginFails.m[ip] = list[:len(list)-1]
			}
			loginFails.Unlock()
			writeJSON(w, 401, H{"totpRequired": true, "error": "Introduce tu código 2FA (6 dígitos) o un código de recuperación"})
			return
		}
		if !verifyAndConsumeTOTPOrRecovery(code) {
			time.Sleep(700 * time.Millisecond)
			writeJSON(w, 401, H{"totpRequired": true, "error": "Código 2FA inválido o ya utilizado"})
			return
		}
	}
	// Login correcto: limpiar fallos registrados para esta IP
	loginFails.Lock()
	delete(loginFails.m, ip)
	loginFails.Unlock()

	curCookie := ""
	if c, err := r.Cookie("jnsid"); err == nil {
		curCookie = c.Value
	}

	authMu.Lock()
	nowCheck := time.Now()
	otherIP := ""
	for k, s := range sessions {
		if isSessionExpiredLocked(s, nowCheck) {
			delete(sessions, k)
			continue
		}
		if k != curCookie && otherIP == "" {
			otherIP = s.ip
			if otherIP == "" {
				otherIP = "otro dispositivo"
			}
		}
	}
	if otherIP != "" && !req.Force {
		authMu.Unlock()
		writeJSON(w, 409, H{
			"conflict": true,
			"activeIP": otherIP,
			"error":    fmt.Sprintf("Ya existe una sesión activa en %s. ¿Deseas cerrar la otra sesión e iniciar aquí?", otherIP),
		})
		return
	}
	if req.Force {
		clear(sessions)
	}
	issueSessionLocked(w, r)
	authMu.Unlock()
	writeJSON(w, 200, H{"ok": true})
}

func handleLogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie("jnsid"); err == nil {
		authMu.Lock()
		delete(sessions, c.Value)
		authMu.Unlock()
	}
	http.SetCookie(w, &http.Cookie{
		Name:     "jnsid",
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
		Secure:   r.TLS != nil,
		MaxAge:   -1,
	})
	writeJSON(w, 200, H{"ok": true})
}

func isBackgroundPollPath(p string) bool {
	switch p {
	case "/api/topbar", "/api/home", "/api/metrics/history", "/api/session",
		"/api/logs/stream", "/api/updates/status", "/api/wg/live",
		"/api/sessions/active", "/api/tasks/progress":
		return true
	}
	return false
}

func validSession(r *http.Request) bool {
	c, err := r.Cookie("jnsid")
	if err != nil {
		return false
	}
	now := time.Now()
	authMu.Lock()
	defer authMu.Unlock()
	s, ok := sessions[c.Value]
	if !ok || isSessionExpiredLocked(s, now) {
		delete(sessions, c.Value)
		return false
	}
	// Solo renovar inactividad ante acciones reales del usuario, nunca por polling automático
	if ttl := sessionTTLDurationLocked(); ttl > 0 {
		if r.Method != http.MethodGet || !isBackgroundPollPath(r.URL.Path) {
			s.exp = now.Add(ttl)
			sessions[c.Value] = s
		}
	}
	return true
}

func authMW(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		if !strings.HasPrefix(p, "/api/") || strings.HasPrefix(p, "/api/drive/sync/") {
			next.ServeHTTP(w, r)
			return
		}
		// Bloquear peticiones cross-site (CSRF / Login-CSRF / Backup-GET)
		if sfs := strings.ToLower(r.Header.Get("Sec-Fetch-Site")); sfs == "cross-site" {
			writeJSON(w, 403, H{"error": "petición cross-site rechazada"})
			return
		}
		if orig := r.Header.Get("Origin"); orig != "" {
			u, err := url.Parse(orig)
			if err != nil || !strings.EqualFold(u.Host, r.Host) {
				writeJSON(w, 403, H{"error": "origen no autorizado"})
				return
			}
		}
		// Comprobar cabecera CSRF X-JN en TODOS los métodos no-GET (incluido /api/login)
		if r.Method != http.MethodGet && r.Header.Get("X-JN") != "1" {
			writeJSON(w, 403, H{"error": "falta cabecera X-JN"})
			return
		}
		if p == "/api/login" || p == "/api/login-info" || p == "/api/auth/recover/request" || p == "/api/auth/recover/confirm" {
			next.ServeHTTP(w, r)
			return
		}
		if !validSession(r) {
			writeJSON(w, 401, H{"error": "no autenticado"})
			return
		}
		// En hardware real, exigir cambio de contraseña inicial / asistente antes de operar el NAS
		if !mock && p != "/api/session" && p != "/api/logout" && p != "/api/auth/password" && p != "/api/session/ping" && p != "/api/session/timeout" && p != "/api/wizard/state" && p != "/api/wizard/apply" && !strings.HasPrefix(p, "/api/devlog/") {
			authMu.Lock()
			must := auth.MustChange
			authMu.Unlock()
			if must {
				writeJSON(w, 403, H{"error": "Debes cambiar la contraseña inicial antes de continuar", "mustChange": true})
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

var mockHostname = "jeconas"

func getHostname() string {
	if mock {
		mockMu.Lock()
		h := mockHostname
		mockMu.Unlock()
		return h
	}
	h, _ := os.Hostname()
	if h == "" {
		return "jeconas"
	}
	return h
}

func hasSMTPRecoveryConfig() bool {
	c := loadAlertConfig()
	return c.Enabled && strings.TrimSpace(c.Host) != "" && strings.TrimSpace(c.To) != ""
}

func getLoginInfo(r *http.Request) (any, error) {
	host := getHostname()
	authMu.Lock()
	firstBoot := auth.MustChange && !auth.SetupDone
	defUser := auth.User
	if defUser == "" {
		defUser = "admin"
	}
	authMu.Unlock()
	smtpOK := !firstBoot && hasSMTPRecoveryConfig()
	if !firstBoot {
		out := H{"firstBoot": false, "hostname": host}
		if smtpOK {
			out["smtpRecovery"] = true
		}
		return out, nil
	}
	return H{"firstBoot": true, "hostname": host, "defaultUser": defUser, "defaultPass": "password"}, nil
}

func getSession(r *http.Request) (any, error) {
	host := getHostname()
	authMu.Lock()
	defer authMu.Unlock()
	return H{
		"user":           auth.User,
		"mustChange":     auth.MustChange,
		"setupDone":      auth.SetupDone,
		"needsWizard":    auth.MustChange && !auth.SetupDone,
		"version":        Version,
		"fullVersion":    fullVersion(),
		"hostname":       host,
		"arch":           runtime.GOARCH,
		"platform":       platformName(),
		"mock":           mock,
		"devMode":        devLogEnabled(),
		"idleTimeoutMin": getIdleTimeoutMinLocked(),
		"totpEnabled":    auth.TOTPEnabled,
	}, nil
}

func postSessionTimeout(r *http.Request) (any, error) {
	var req struct {
		Minutes int `json:"minutes"`
	}
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	if req.Minutes < 0 || req.Minutes > 1440 {
		return nil, bad("tiempo de inactividad fuera de rango (0 = desactivado, o 1–1440 min)")
	}
	authMu.Lock()
	defer authMu.Unlock()
	next := auth
	m := req.Minutes
	next.IdleTimeoutMin = &m
	if err := saveJSON("auth.json", next); err != nil {
		return nil, err
	}
	auth = next
	now := time.Now()
	for k, s := range sessions {
		if m == 0 {
			s.exp = time.Time{}
		} else {
			s.exp = now.Add(time.Duration(m) * time.Minute)
		}
		sessions[k] = s
	}
	return H{"ok": true, "idleTimeoutMin": m}, nil
}

func postSessionPing(r *http.Request) (any, error) {
	authMu.Lock()
	defer authMu.Unlock()
	return H{"ok": true, "idleTimeoutMin": getIdleTimeoutMinLocked()}, nil
}

func postAdminPassword(r *http.Request) (any, error) {
	var req struct {
		Old, New string
	}
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	if strings.ContainsAny(req.New, "\r\n\x00") {
		return nil, bad("Caracteres inválidos en la contraseña")
	}
	authMu.Lock()
	uname := auth.User
	authMu.Unlock()
	if uname == "" {
		uname = "admin"
	}
	if !checkPassword(uname, req.Old) {
		time.Sleep(700 * time.Millisecond)
		return nil, bad("La clave actual no es correcta")
	}
	if err := applyNewAdminPassword(uname, req.New); err != nil {
		return nil, err
	}
	return H{"ok": true, "relogin": true}, nil
}

// validateNewAdminPassword comprueba requisitos mínimos de seguridad para la contraseña de administrador.
func validateNewAdminPassword(newPass string) error {
	if strings.ContainsAny(newPass, "\r\n\x00") {
		return bad("Caracteres inválidos en la contraseña")
	}
	if len(newPass) < 8 || len(newPass) > 256 {
		return bad("La nueva contraseña debe tener entre 8 y 256 caracteres")
	}
	if newPass == "password" {
		return bad("No puedes reutilizar la contraseña por defecto 'password'")
	}
	return nil
}

// applyNewAdminPassword valida, sincroniza SSH/Samba y persiste la nueva contraseña de administrador.
func applyNewAdminPassword(uname, newPass string) error {
	if err := validateNewAdminPassword(newPass); err != nil {
		return err
	}
	if !mock {
		if _, err := runIn(uname+":"+newPass+"\n", "chpasswd"); err != nil {
			return fmt.Errorf("no se pudo sincronizar la contraseña SSH de %s: %w", uname, err)
		}
		_, _ = runIn(newPass+"\n"+newPass+"\n", "smbpasswd", "-a", "-s", "--", uname)
	}
	authMu.Lock()
	err := setAdminPassword(newPass, false)
	authMu.Unlock()
	return err
}

var recoverMu struct {
	sync.Mutex
	codeHash []byte
	expires  time.Time
	attempts int
	reqIPs   map[string][]time.Time
}

func postAuthRecoverRequest(r *http.Request) (any, error) {
	if !hasSMTPRecoveryConfig() {
		return nil, apiErr{400, "La recuperación por correo requiere tener SMTP activado en Alertas"}
	}
	ip := clientIP(r)
	now := time.Now()
	recoverMu.Lock()
	if recoverMu.reqIPs == nil {
		recoverMu.reqIPs = map[string][]time.Time{}
	}
	var recent []time.Time
	for _, t := range recoverMu.reqIPs[ip] {
		if now.Sub(t) < 15*time.Minute {
			recent = append(recent, t)
		}
	}
	if len(recent) >= 3 {
		recoverMu.reqIPs[ip] = recent
		recoverMu.Unlock()
		return nil, apiErr{429, "Demasiadas solicitudes de recuperación. Espera 15 minutos."}
	}
	nBig, err := rand.Int(rand.Reader, big.NewInt(1000000))
	if err != nil {
		recoverMu.Unlock()
		return nil, err
	}
	code := fmt.Sprintf("%06d", nBig.Int64())
	sum := sha256.Sum256([]byte("jeconas-recover:" + code))
	recoverMu.reqIPs[ip] = append(recent, now)
	recoverMu.codeHash = sum[:]
	recoverMu.expires = now.Add(10 * time.Minute)
	recoverMu.attempts = 0
	recoverMu.Unlock()

	cfg := loadAlertConfig()
	body := fmt.Sprintf("Código temporal de recuperación para JecoNAS (%s): %s\n\nVálido durante 10 minutos y de un solo uso.\nSi no solicitaste este cambio, ignora este mensaje.", getHostname(), code)
	if err := sendSMTP(cfg, "JecoNAS - Código de recuperación de contraseña", body); err != nil {
		return nil, fmt.Errorf("no se pudo enviar el correo de recuperación: %w", err)
	}
	logCmd("Recuperación de contraseña SMTP solicitada desde " + ip)
	return H{"ok": true}, nil
}

func postAuthRecoverConfirm(r *http.Request) (any, error) {
	var req struct {
		Code        string `json:"code"`
		NewPassword string `json:"newPassword"`
	}
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	code := strings.TrimSpace(req.Code)
	if len(code) != 6 {
		time.Sleep(500 * time.Millisecond)
		return nil, apiErr{400, "El código debe tener 6 dígitos"}
	}
	if err := validateNewAdminPassword(req.NewPassword); err != nil {
		return nil, err
	}
	now := time.Now()
	sum := sha256.Sum256([]byte("jeconas-recover:" + code))

	recoverMu.Lock()
	if len(recoverMu.codeHash) == 0 || now.After(recoverMu.expires) {
		recoverMu.codeHash = nil
		recoverMu.Unlock()
		time.Sleep(500 * time.Millisecond)
		return nil, apiErr{400, "No hay código activo o ha caducado; solicita uno nuevo"}
	}
	if subtle.ConstantTimeCompare(sum[:], recoverMu.codeHash) != 1 {
		recoverMu.attempts++
		if recoverMu.attempts >= 5 {
			recoverMu.codeHash = nil
		}
		recoverMu.Unlock()
		time.Sleep(700 * time.Millisecond)
		return nil, apiErr{401, "Código de recuperación incorrecto"}
	}
	// Consumir atómicamente bajo recoverMu antes de aplicar el cambio (evita TOCTOU concurrente)
	recoverMu.codeHash = nil
	recoverMu.expires = time.Time{}
	recoverMu.attempts = 0
	recoverMu.Unlock()

	authMu.Lock()
	uname := auth.User
	authMu.Unlock()
	if uname == "" {
		uname = "admin"
	}
	if err := applyNewAdminPassword(uname, req.NewPassword); err != nil {
		return nil, err
	}
	logCmd("Contraseña admin restablecida mediante código de recuperación SMTP")
	return H{"ok": true}, nil
}

// ---------------------------------------------------------------- TLS autofirmado (con IP SANs locales y renovación automática)

var (
	tlsCertMu        sync.RWMutex
	activeCert       *tls.Certificate
	tlsCertIPCheckAt time.Time
)

func currentLocalNonLoopbackIPs() []net.IP {
	ips := []net.IP{net.ParseIP("127.0.0.1"), net.ParseIP("::1")}
	if addrs, e := net.InterfaceAddrs(); e == nil {
		for _, a := range addrs {
			if ipn, ok := a.(*net.IPNet); ok && !ipn.IP.IsLoopback() && !ipn.IP.IsLinkLocalUnicast() {
				ips = append(ips, ipn.IP)
			}
		}
	}
	return ips
}

func certCoversIPv4s(leaf *x509.Certificate, ips []net.IP) bool {
	if leaf == nil {
		return false
	}
	have := make(map[string]bool, len(leaf.IPAddresses))
	for _, ip := range leaf.IPAddresses {
		if v4 := ip.To4(); v4 != nil {
			have[v4.String()] = true
		}
	}
	for _, ip := range ips {
		if v4 := ip.To4(); v4 != nil && !v4.IsLoopback() && !have[v4.String()] {
			return false
		}
	}
	return true
}

func getActiveCertificate(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	now := time.Now()
	tlsCertMu.RLock()
	c := activeCert
	lastChk := tlsCertIPCheckAt
	tlsCertMu.RUnlock()
	if c != nil && (now.Sub(lastChk) < 15*time.Second || mock) {
		return c, nil
	}
	if c != nil && len(c.Certificate) > 0 {
		tlsCertMu.Lock()
		tlsCertIPCheckAt = now
		tlsCertMu.Unlock()
		if _, acmeOK := loadACMECertIfValid(); !acmeOK {
			if leaf, err := x509.ParseCertificate(c.Certificate[0]); err == nil {
				if time.Now().Add(30*24*time.Hour).Before(leaf.NotAfter) && certCoversIPv4s(leaf, currentLocalNonLoopbackIPs()) {
					return c, nil
				}
			}
		} else {
			return c, nil
		}
	}
	nc, err := loadOrCreateCert()
	if err != nil {
		if c != nil {
			return c, nil
		}
		return nil, err
	}
	return &nc, nil
}

func loadOrCreateCA() (*x509.Certificate, *ecdsa.PrivateKey, error) {
	caCrt := filepath.Join(dataDir, "ca.crt")
	caKey := filepath.Join(dataDir, "ca.key")
	if cb, err := os.ReadFile(caCrt); err == nil {
		if kb, err2 := os.ReadFile(caKey); err2 == nil {
			bc, _ := pem.Decode(cb)
			bk, _ := pem.Decode(kb)
			if bc != nil && bk != nil {
				cert, e1 := x509.ParseCertificate(bc.Bytes)
				pk, e2 := x509.ParseECPrivateKey(bk.Bytes)
				if e1 == nil && e2 == nil && cert.IsCA && time.Now().Add(30*24*time.Hour).Before(cert.NotAfter) {
					return cert, pk, nil
				}
			}
		}
	}
	pk, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	serial, err := rand.Int(rand.Reader, big.NewInt(1<<62))
	if err != nil {
		return nil, nil, err
	}
	tpl := x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: "JecoNAS Local Root CA", Organization: []string{"JecoNAS"}},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().AddDate(10, 0, 0),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
		MaxPathLen:            0,
	}
	der, err := x509.CreateCertificate(rand.Reader, &tpl, &tpl, &pk.PublicKey, pk)
	if err != nil {
		return nil, nil, err
	}
	kb, err := x509.MarshalECPrivateKey(pk)
	if err != nil {
		return nil, nil, err
	}
	if err := os.WriteFile(caCrt, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o644); err != nil {
		return nil, nil, err
	}
	if err := os.WriteFile(caKey, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kb}), 0o600); err != nil {
		return nil, nil, err
	}
	cert, err := x509.ParseCertificate(der)
	return cert, pk, err
}

func generateLeafCertSignedByCA(caCert *x509.Certificate, caKey *ecdsa.PrivateKey) (tls.Certificate, error) {
	crt := filepath.Join(dataDir, "tls.crt")
	key := filepath.Join(dataDir, "tls.key")
	pk, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, err
	}
	host := getHostname()
	serial, err := rand.Int(rand.Reader, big.NewInt(1<<62))
	if err != nil {
		return tls.Certificate{}, err
	}
	ips := currentLocalNonLoopbackIPs()
	tpl := x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: host, Organization: []string{"JecoNAS"}},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().AddDate(0, 0, 397),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:     []string{host, host + ".local", "localhost"},
		IPAddresses:  ips,
	}
	der, err := x509.CreateCertificate(rand.Reader, &tpl, caCert, &pk.PublicKey, caKey)
	if err != nil {
		return tls.Certificate{}, err
	}
	kb, err := x509.MarshalECPrivateKey(pk)
	if err != nil {
		return tls.Certificate{}, err
	}
	leafPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	if err := os.WriteFile(crt, leafPEM, 0o644); err != nil {
		return tls.Certificate{}, err
	}
	if err := os.WriteFile(key, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kb}), 0o600); err != nil {
		return tls.Certificate{}, err
	}
	c, err := tls.LoadX509KeyPair(crt, key)
	if err == nil {
		tlsCertMu.Lock()
		activeCert = &c
		tlsCertIPCheckAt = time.Now()
		tlsCertMu.Unlock()
	}
	return c, err
}

func loadOrCreateCert() (tls.Certificate, error) {
	if ac, ok := loadACMECertIfValid(); ok {
		tlsCertMu.Lock()
		activeCert = &ac
		tlsCertIPCheckAt = time.Now()
		tlsCertMu.Unlock()
		return ac, nil
	}
	caCert, caKey, err := loadOrCreateCA()
	if err != nil {
		return tls.Certificate{}, err
	}
	crt := filepath.Join(dataDir, "tls.crt")
	key := filepath.Join(dataDir, "tls.key")
	if c, err := tls.LoadX509KeyPair(crt, key); err == nil && len(c.Certificate) > 0 {
		if leaf, e := x509.ParseCertificate(c.Certificate[0]); e == nil {
			if time.Now().Add(30*24*time.Hour).Before(leaf.NotAfter) && leaf.CheckSignatureFrom(caCert) == nil && (mock || certCoversIPv4s(leaf, currentLocalNonLoopbackIPs())) {
				tlsCertMu.Lock()
				activeCert = &c
				tlsCertIPCheckAt = time.Now()
				tlsCertMu.Unlock()
				return c, nil
			}
			log.Printf("certificado TLS caducado, sin IP actual o no firmado por la CA local; regenerando...")
		}
	}
	return generateLeafCertSignedByCA(caCert, caKey)
}

func handleDownloadCA(w http.ResponseWriter, r *http.Request) {
	if _, _, err := loadOrCreateCA(); err != nil {
		writeJSON(w, 500, H{"error": "no se pudo generar la CA local"})
		return
	}
	b, err := os.ReadFile(filepath.Join(dataDir, "ca.crt"))
	if err != nil {
		writeJSON(w, 404, H{"error": "certificado CA no encontrado"})
		return
	}
	w.Header().Set("Content-Type", "application/x-x509-ca-cert")
	w.Header().Set("Content-Disposition", `attachment; filename="jeconas-ca.crt"`)
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(b)
}

func postRegenCert(r *http.Request) (any, error) {
	caCert, caKey, err := loadOrCreateCA()
	if err != nil {
		return nil, err
	}
	if _, err := generateLeafCertSignedByCA(caCert, caKey); err != nil {
		return nil, err
	}
	logCmd("Certificado HTTPS regenerado y firmado por la CA local con IPs actuales")
	return H{"ok": true, "fingerprint": serverCertFingerprint()}, nil
}
