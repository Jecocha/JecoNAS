package main

import (
	"crypto/tls"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// setupSecurityAuditPanel prepara el servidor HTTP completo con middlewares en un entorno aislado.
func setupSecurityAuditPanel(t *testing.T) (http.Handler, string) {
	t.Helper()
	origData := dataDir
	origFS := fsRoot
	origMock := mock
	origHostname := mockHostname

	authMu.Lock()
	origAuth := auth
	origSessions := make(map[string]sessionRec, len(sessions))
	for k, v := range sessions {
		origSessions[k] = v
	}
	clear(sessions)
	authMu.Unlock()

	loginFails.Lock()
	origFails := loginFails.m
	loginFails.m = make(map[string][]time.Time)
	loginFails.Unlock()

	tmp := t.TempDir()
	dataDir = tmp
	mock = true
	fsRoot = filepath.Join(tmp, "mockroot")
	mockInit()
	mockHostname = "jeconas"
	authInit()
	if err := setAdminCredentials("admin", "AuditPass!2026", false); err != nil {
		t.Fatalf("setAdminCredentials: %v", err)
	}
	if err := markSetupDone(); err != nil {
		t.Fatalf("markSetupDone: %v", err)
	}

	t.Cleanup(func() {
		authMu.Lock()
		auth = origAuth
		clear(sessions)
		for k, v := range origSessions {
			sessions[k] = v
		}
		authMu.Unlock()

		loginFails.Lock()
		loginFails.m = origFails
		loginFails.Unlock()

		dataDir = origData
		fsRoot = origFS
		mock = origMock
		mockHostname = origHostname
	})

	return secHeadersMW(authMW(buildAppMux())), tmp
}

// doAuditReq ejecuta una petición HTTP sintética con Host local válido y cabeceras opcionales.
func doAuditReq(h http.Handler, method, path, body string, headers map[string]string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "https://localhost"+path, strings.NewReader(body))
	req.Host = "localhost"
	req.RemoteAddr = "198.51.100.10:40001"
	req.TLS = &tls.ConnectionState{}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// loginAuditSession autentica como admin en el servidor de pruebas y devuelve la cookie de sesión.
func loginAuditSession(t *testing.T, h http.Handler) *http.Cookie {
	t.Helper()
	rec := doAuditReq(h, http.MethodPost, "/api/login", `{"user":"admin","password":"AuditPass!2026"}`, map[string]string{
		"Content-Type": "application/json",
		"X-JN":         "1",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("login válido devolvió %d: %s", rec.Code, rec.Body.String())
	}
	for _, c := range rec.Result().Cookies() {
		if c.Name == "jnsid" {
			return c
		}
	}
	t.Fatalf("el login válido no emitió cookie jnsid")
	return nil
}

func TestSecurityAudit_AuthMWAndCSRF(t *testing.T) {
	h, _ := setupSecurityAuditPanel(t)

	// 1. Rutas protegidas sin sesión ni cookie o con cookie falsificada deben devolver 401
	protectedGET := []string{"/api/session", "/api/home", "/api/storage", "/api/users", "/api/network", "/api/system/ca.crt"}
	for _, p := range protectedGET {
		if rec := doAuditReq(h, http.MethodGet, p, "", nil); rec.Code != http.StatusUnauthorized {
			t.Fatalf("GET %s sin sesión devolvió %d (esperado 401)", p, rec.Code)
		}
		forged := &http.Cookie{Name: "jnsid", Value: "0000000000000000000000000000000000000000000000000000000000000000"}
		if rec := doAuditReq(h, http.MethodGet, p, "", nil, forged); rec.Code != http.StatusUnauthorized {
			t.Fatalf("GET %s con cookie falsificada devolvió %d (esperado 401)", p, rec.Code)
		}
	}

	// 2. /api/login-info solo puede exponer firstBoot, hostname y (opcional) smtpRecovery tras el asistente
	infoRec := doAuditReq(h, http.MethodGet, "/api/login-info", "", nil)
	if infoRec.Code != http.StatusOK {
		t.Fatalf("GET /api/login-info devolvió %d", infoRec.Code)
	}
	var infoBody map[string]any
	if err := json.Unmarshal(infoRec.Body.Bytes(), &infoBody); err != nil {
		t.Fatalf("JSON inválido en login-info: %v", err)
	}
	if first, _ := infoBody["firstBoot"].(bool); first {
		t.Fatalf("/api/login-info devolvió firstBoot=true tras setup: %+v", infoBody)
	}
	if hn, ok := infoBody["hostname"].(string); !ok || hn == "" {
		t.Fatalf("/api/login-info no incluyó hostname válido: %+v", infoBody)
	}
	for k := range infoBody {
		if k != "firstBoot" && k != "hostname" && k != "smtpRecovery" {
			t.Fatalf("/api/login-info filtró campo inesperado %q tras setup: %+v", k, infoBody)
		}
	}

	// 3. Defensas CSRF: Sec-Fetch-Site cross-site, Origin ajeno y POST sin X-JN
	sid := loginAuditSession(t, h)
	csrfCases := []struct {
		name    string
		method  string
		path    string
		headers map[string]string
	}{
		{"Sec-Fetch-Site cross-site GET", http.MethodGet, "/api/home", map[string]string{"Sec-Fetch-Site": "cross-site"}},
		{"Sec-Fetch-Site cross-site POST", http.MethodPost, "/api/network/hostname", map[string]string{"Sec-Fetch-Site": "cross-site", "X-JN": "1"}},
		{"Origin externo", http.MethodPost, "/api/network/hostname", map[string]string{"Origin": "https://evil.example", "X-JN": "1"}},
		{"Origin malformado", http.MethodPost, "/api/network/hostname", map[string]string{"Origin": "://bad-url", "X-JN": "1"}},
		{"POST sin X-JN", http.MethodPost, "/api/network/hostname", map[string]string{"Origin": "https://localhost"}},
		{"Login POST sin X-JN", http.MethodPost, "/api/login", map[string]string{"Content-Type": "application/json"}},
	}
	for _, tc := range csrfCases {
		rec := doAuditReq(h, tc.method, tc.path, `{"hostname":"test"}`, tc.headers, sid)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("%s devolvió %d (esperado 403): %s", tc.name, rec.Code, rec.Body.String())
		}
	}

	// 4. Host header no autorizado debe rechazarse con 421 Misdirected Request
	badHostReq := httptest.NewRequest(http.MethodGet, "https://evil.example/", nil)
	badHostReq.Host = "evil.example"
	badHostRec := httptest.NewRecorder()
	h.ServeHTTP(badHostRec, badHostReq)
	if badHostRec.Code != http.StatusMisdirectedRequest {
		t.Fatalf("Host evil.example devolvió %d (esperado 421)", badHostRec.Code)
	}
}

func TestSecurityAudit_LoginBruteForceAndCookieFlags(t *testing.T) {
	h, _ := setupSecurityAuditPanel(t)

	// Cookie emitida tras login válido debe llevar HttpOnly, SameSite=Strict y Secure sobre HTTPS
	sid := loginAuditSession(t, h)
	if !sid.HttpOnly || sid.SameSite != http.SameSiteStrictMode || !sid.Secure {
		t.Fatalf("atributos inseguros en cookie de sesión: %+v", sid)
	}

	// 8 intentos fallidos -> la IP queda bloqueada (getLoginBlockedIPs() reporta >= 8 intentos)
	headers := map[string]string{"Content-Type": "application/json", "X-JN": "1"}
	for i := 0; i < 8; i++ {
		rec := doAuditReq(h, http.MethodPost, "/api/login", `{"user":"admin","password":"wrong-password"}`, headers)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("intento fallido %d devolvió %d (esperado 401)", i+1, rec.Code)
		}
	}
	blocked := getLoginBlockedIPs()
	if len(blocked) != 1 || blocked[0].IP != "198.51.100.10" || blocked[0].Attempts != 8 {
		t.Fatalf("se esperaba IP 198.51.100.10 bloqueada tras 8 fallos, obtenido: %+v", blocked)
	}
	// Desbloquear explícitamente y comprobar que el login válido vuelve a aceptarse
	clearLoginFailIP("198.51.100.10")
	if rec := doAuditReq(h, http.MethodPost, "/api/login", `{"user":"admin","password":"AuditPass!2026","force":true}`, headers); rec.Code != http.StatusOK {
		t.Fatalf("login tras clearLoginFailIP devolvió %d (esperado 200)", rec.Code)
	}
}

func TestSecurityAudit_PublicTokenAndPathTraversal(t *testing.T) {
	h, _ := setupSecurityAuditPanel(t)
	sid := loginAuditSession(t, h)

	// 1. Rutas /s/{token} inválidas o traversal deben devolver 404 (o 301 limpiado cuyo destino da 404)
	assertNotFoundOrSafeRedirect := func(p string) {
		t.Helper()
		rec := doAuditReq(h, http.MethodGet, p, "", nil)
		if rec.Code == http.StatusMovedPermanently {
			loc := rec.Header().Get("Location")
			rec2 := doAuditReq(h, http.MethodGet, loc, "", nil)
			if rec2.Code != http.StatusNotFound {
				t.Fatalf("GET %s -> 301 %s devolvió %d (esperado 404)", p, loc, rec2.Code)
			}
			return
		}
		if rec.Code != http.StatusNotFound {
			t.Fatalf("GET %s devolvió %d (esperado 404)", p, rec.Code)
		}
	}
	for _, p := range []string{"/s/token-inexistente", "/s/..%2f..%2fetc%2fpasswd", "/s/../../etc/passwd"} {
		assertNotFoundOrSafeRedirect(p)
	}

	// 2. /api/drive/sync/* sin token o con token falso debe rechazar con 401
	if rec := doAuditReq(h, http.MethodGet, "/api/drive/sync/info", "", nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("/api/drive/sync/info sin token devolvió %d (esperado 401)", rec.Code)
	}
	if rec := doAuditReq(h, http.MethodGet, "/api/drive/sync/info", "", map[string]string{"Authorization": "Bearer token-falso-123"}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("/api/drive/sync/info con token falso devolvió %d (esperado 401)", rec.Code)
	}

	// 3. Path traversal en explorador web (/api/files/list) y PXE (/pxe/iso/, /pxe/win/)
	for _, badFilePath := range []string{"/etc/passwd", "/media/data/../../etc/passwd", "/media/data/sub%00evil"} {
		rec := doAuditReq(h, http.MethodGet, "/api/files/list?path="+badFilePath, "", nil, sid)
		if rec.Code == http.StatusOK {
			t.Fatalf("/api/files/list sin fallback permitió ruta fuera de almacenamiento: %q -> %s", badFilePath, rec.Body.String())
		}
	}
	// Con fallback=1, cualquier '..' o null-byte sigue rechazado, y '/etc/passwd' redirige solo a la raíz segura '/data'
	if rec := doAuditReq(h, http.MethodGet, "/api/files/list?path=/media/data/../../etc/passwd&fallback=1", "", nil, sid); rec.Code == http.StatusOK {
		t.Fatalf("/api/files/list con fallback=1 permitió '..'")
	}
	if rec := doAuditReq(h, http.MethodGet, "/api/files/list?path=/etc/passwd&fallback=1", "", nil, sid); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"current":"/data"`) {
		t.Fatalf("fallback=1 ante ruta inexistente debería devolver raíz segura '/data', recibido %d: %s", rec.Code, rec.Body.String())
	}
	for _, pxePath := range []string{"/pxe/iso/..%2f..%2fetc%2fpasswd", "/pxe/win/../../etc/shadow"} {
		assertNotFoundOrSafeRedirect(pxePath)
	}

	// 4. Symlink escape dentro de resolveSafeReadableDataPath no debe poder abrirse en getFilesList
	mediaDir := filepath.Join(fsRoot, "media", "data")
	_ = os.MkdirAll(mediaDir, 0o755)
	outside := t.TempDir()
	_ = os.WriteFile(filepath.Join(outside, "secreto.txt"), []byte("topsecret"), 0o600)
	_ = os.Symlink(outside, filepath.Join(mediaDir, "escape"))
	symRec := doAuditReq(h, http.MethodGet, "/api/files/list?path=/media/data/escape", "", nil, sid)
	if symRec.Code == http.StatusOK {
		t.Fatalf("getFilesList permitió seguir symlink fuera del montaje: %s", symRec.Body.String())
	}
}

func TestSecurityAudit_CommandInjectionGuards(t *testing.T) {
	h, _ := setupSecurityAuditPanel(t)
	sid := loginAuditSession(t, h)
	headers := map[string]string{"Content-Type": "application/json", "X-JN": "1"}

	injectionPayloads := []string{
		"bad;id",
		"bad|cat",
		"$(whoami)",
		"bad\nline",
		"bad\x00byte",
		"../root",
	}

	for _, payload := range injectionPayloads {
		uBody, _ := json.Marshal(map[string]any{"username": payload, "password": "ValidUserPass!123"})
		if rec := doAuditReq(h, http.MethodPost, "/api/users/add", string(uBody), headers, sid); rec.Code == http.StatusOK {
			t.Fatalf("/api/users/add aceptó payload peligroso %q", payload)
		}

		hBody, _ := json.Marshal(map[string]any{"hostname": payload})
		if rec := doAuditReq(h, http.MethodPost, "/api/network/hostname", string(hBody), headers, sid); rec.Code == http.StatusOK {
			t.Fatalf("/api/network/hostname aceptó payload peligroso %q", payload)
		}

		sBody, _ := json.Marshal(map[string]any{"name": payload, "path": "/media/data/shared"})
		if rec := doAuditReq(h, http.MethodPost, "/api/shares/save", string(sBody), headers, sid); rec.Code == http.StatusOK {
			t.Fatalf("/api/shares/save aceptó nombre peligroso %q", payload)
		}
	}

	// Validar también comentario Samba con salto de línea / inyección de sección [global]
	badShare, _ := json.Marshal(map[string]any{
		"name":    "datos",
		"path":    "/media/data/datos",
		"comment": "hola\n[evil]\npath = /",
	})
	if rec := doAuditReq(h, http.MethodPost, "/api/shares/save", string(badShare), headers, sid); rec.Code == http.StatusOK {
		t.Fatalf("/api/shares/save aceptó comentario con inyección Samba")
	}
}

func TestSecurityAudit_SecurityHeaders(t *testing.T) {
	h, _ := setupSecurityAuditPanel(t)
	rec := doAuditReq(h, http.MethodGet, "/", "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET / devolvió %d", rec.Code)
	}
	expected := map[string]string{
		"X-Content-Type-Options":    "nosniff",
		"X-Frame-Options":           "DENY",
		"Referrer-Policy":           "no-referrer",
		"Strict-Transport-Security": "max-age=31536000",
	}
	for k, want := range expected {
		if got := rec.Header().Get(k); got != want {
			t.Fatalf("cabecera %s = %q (esperado %q)", k, got, want)
		}
	}
	csp := rec.Header().Get("Content-Security-Policy")
	for _, dir := range []string{"default-src 'self'", "object-src 'none'", "frame-ancestors 'none'", "base-uri 'none'"} {
		if !strings.Contains(csp, dir) {
			t.Fatalf("CSP incompleta (%q), falta %q", csp, dir)
		}
	}
}
