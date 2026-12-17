package main

import (
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDiscoverySilentModeAndUninitializedStatus(t *testing.T) {
	origData := dataDir
	origMock := mock
	authMu.Lock()
	origAuth := auth
	authMu.Unlock()
	discMu.Lock()
	origDisc := discCfg
	origLoaded := discLoaded
	discLoaded = false
	discMu.Unlock()

	t.Cleanup(func() {
		dataDir = origData
		mock = origMock
		authMu.Lock()
		auth = origAuth
		authMu.Unlock()
		discMu.Lock()
		discCfg = origDisc
		discLoaded = origLoaded
		discMu.Unlock()
	})

	dataDir = t.TempDir()
	mock = true
	auth = authConf{User: "admin", MustChange: true, SetupDone: false}

	b, err := buildDiscoveryBeaconJSON()
	if err != nil {
		t.Fatalf("buildDiscoveryBeaconJSON: %v", err)
	}
	var payload map[string]any
	if err := json.Unmarshal(b, &payload); err != nil {
		t.Fatalf("Unmarshal beacon: %v", err)
	}
	if payload["status"] != "Sin inicializar" {
		t.Fatalf("esperado status 'Sin inicializar', obtenido %v", payload["status"])
	}

	auth.MustChange = false
	auth.SetupDone = true
	b2, _ := buildDiscoveryBeaconJSON()
	_ = json.Unmarshal(b2, &payload)
	if payload["status"] != "Listo" {
		t.Fatalf("esperado status 'Listo', obtenido %v", payload["status"])
	}

	req := httptest.NewRequest(http.MethodPost, "/api/shares/discovery", strings.NewReader(`{"wsdd":true,"mdns":false,"silentMode":true}`))
	if _, err := postDiscovery(req); err != nil {
		t.Fatalf("postDiscovery: %v", err)
	}
	got, _ := getDiscovery(httptest.NewRequest(http.MethodGet, "/api/shares/discovery", nil))
	cfg := got.(DiscoveryConfig)
	if !cfg.SilentMode || cfg.MDNS {
		t.Fatalf("DiscoveryConfig inesperado: %+v", cfg)
	}
}

func TestPublicLinkTokenRateLimit(t *testing.T) {
	origData := dataDir
	dataDir = t.TempDir()
	linkFailMu.Lock()
	origFails := linkFails
	linkFails = map[string][]time.Time{}
	linkFailMu.Unlock()
	t.Cleanup(func() {
		dataDir = origData
		linkFailMu.Lock()
		linkFails = origFails
		linkFailMu.Unlock()
	})

	mux := buildAppMux()
	for i := 0; i < 12; i++ {
		req := httptest.NewRequest(http.MethodGet, "/s/token_inexistente_12345", nil)
		req.RemoteAddr = "198.51.100.44:45001"
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("intento %d devolvió %d (esperado 404)", i+1, rec.Code)
		}
	}
	reqBlocked := httptest.NewRequest(http.MethodGet, "/s/token_inexistente_12345", nil)
	reqBlocked.RemoteAddr = "198.51.100.44:45001"
	recBlocked := httptest.NewRecorder()
	mux.ServeHTTP(recBlocked, reqBlocked)
	if recBlocked.Code != http.StatusTooManyRequests {
		t.Fatalf("13.º intento devolvió %d (esperado 429)", recBlocked.Code)
	}
}

func TestResetAdminPassPreservingSetupAndMarker(t *testing.T) {
	origData := dataDir
	origMock := mock
	authMu.Lock()
	origAuth := auth
	authMu.Unlock()
	t.Cleanup(func() {
		dataDir = origData
		mock = origMock
		authMu.Lock()
		auth = origAuth
		authMu.Unlock()
	})

	dataDir = t.TempDir()
	mock = true
	auth = authConf{User: "customadmin", SetupDone: true, TOTPEnabled: true, TOTPSecret: "SECRET"}
	authMu.Lock()
	_ = setAdminCredentials("customadmin", "OldStrongPass!1", false)
	authMu.Unlock()

	if err := resetAdminPassPreservingSetup(); err != nil {
		t.Fatalf("resetAdminPassPreservingSetup: %v", err)
	}
	if auth.User != "admin" || !auth.MustChange || !auth.SetupDone || auth.TOTPEnabled {
		t.Fatalf("estado post-reset inesperado: %+v", auth)
	}
	if !checkPassword("admin", "password") {
		t.Fatalf("checkPassword('admin','password') debería devolver true tras reset")
	}

	// Probar marcador .reset_admin_pass al arrancar authInit()
	authMu.Lock()
	_ = setAdminCredentials("admin", "ChangedPass!2026", false)
	authMu.Unlock()
	marker := filepath.Join(dataDir, ".reset_admin_pass")
	if err := os.WriteFile(marker, []byte{}, 0o600); err != nil {
		t.Fatalf("write marker: %v", err)
	}
	authInit()
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("el marcador .reset_admin_pass debería eliminarse tras authInit()")
	}
	if !auth.MustChange || !checkPassword("admin", "password") {
		t.Fatalf("authInit con marcador no restauró password inicial")
	}
}

func TestSMTPRecoveryFlow(t *testing.T) {
	origData := dataDir
	origMock := mock
	authMu.Lock()
	origAuth := auth
	authMu.Unlock()
	recoverMu.Lock()
	recoverMu.codeHash = nil
	recoverMu.attempts = 0
	recoverMu.reqIPs = nil
	recoverMu.Unlock()
	t.Cleanup(func() {
		dataDir = origData
		mock = origMock
		authMu.Lock()
		auth = origAuth
		authMu.Unlock()
		recoverMu.Lock()
		recoverMu.codeHash = nil
		recoverMu.attempts = 0
		recoverMu.reqIPs = nil
		recoverMu.Unlock()
	})

	dataDir = t.TempDir()
	mock = true
	authMu.Lock()
	auth = authConf{User: "admin", SetupDone: true}
	_ = setAdminCredentials("admin", "InitialPass!2026", false)
	authMu.Unlock()
	if err := saveJSON("alerts.json", AlertConfig{
		Enabled:  true,
		Host:     "198.51.100.25",
		Port:     587,
		Security: "starttls",
		To:       "admin@example.com",
	}); err != nil {
		t.Fatalf("saveJSON alerts: %v", err)
	}

	h := secHeadersMW(authMW(buildAppMux()))
	infoRec := doAuditReq(h, http.MethodGet, "/api/login-info", "", nil)
	if infoRec.Code != http.StatusOK || !strings.Contains(infoRec.Body.String(), `"smtpRecovery":true`) {
		t.Fatalf("esperado smtpRecovery:true en login-info, obtenido %d: %s", infoRec.Code, infoRec.Body.String())
	}

	headers := map[string]string{"Content-Type": "application/json", "X-JN": "1"}
	reqRec := doAuditReq(h, http.MethodPost, "/api/auth/recover/request", `{}`, headers)
	if reqRec.Code != http.StatusOK {
		t.Fatalf("recover/request falló (%d): %s", reqRec.Code, reqRec.Body.String())
	}

	// Inyectar código conocido tras validar que request lo generó y envío SMTP simulado pasó
	knownCode := "654321"
	sum := sha256.Sum256([]byte("jeconas-recover:" + knownCode))
	recoverMu.Lock()
	if len(recoverMu.codeHash) == 0 {
		recoverMu.Unlock()
		t.Fatalf("recover/request no almacenó codeHash")
	}
	recoverMu.codeHash = sum[:]
	recoverMu.expires = time.Now().Add(5 * time.Minute)
	recoverMu.attempts = 0
	recoverMu.Unlock()

	badRec := doAuditReq(h, http.MethodPost, "/api/auth/recover/confirm", `{"code":"000000","newPassword":"NewStrongPass!9"}`, headers)
	if badRec.Code != http.StatusUnauthorized {
		t.Fatalf("código incorrecto devolvió %d (esperado 401)", badRec.Code)
	}

	okRec := doAuditReq(h, http.MethodPost, "/api/auth/recover/confirm", `{"code":"654321","newPassword":"NewStrongPass!9"}`, headers)
	if okRec.Code != http.StatusOK {
		t.Fatalf("confirmación válida devolvió %d: %s", okRec.Code, okRec.Body.String())
	}
	if !checkPassword("admin", "NewStrongPass!9") {
		t.Fatalf("la nueva contraseña no quedó activa tras recuperación SMTP")
	}

	// Reutilizar el código debe fallar (un solo uso)
	reuseRec := doAuditReq(h, http.MethodPost, "/api/auth/recover/confirm", `{"code":"654321","newPassword":"AnotherPass!123"}`, headers)
	if reuseRec.Code == http.StatusOK {
		t.Fatalf("no debería permitir reutilizar el mismo código")
	}

	// Límite de 3 solicitudes cada 15 min por IP (ya van 1, faltan 2 -> la 4.ª da 429)
	_ = doAuditReq(h, http.MethodPost, "/api/auth/recover/request", `{}`, headers)
	_ = doAuditReq(h, http.MethodPost, "/api/auth/recover/request", `{}`, headers)
	rlRec := doAuditReq(h, http.MethodPost, "/api/auth/recover/request", `{}`, headers)
	if rlRec.Code != http.StatusTooManyRequests {
		t.Fatalf("4.ª solicitud de recuperación devolvió %d (esperado 429)", rlRec.Code)
	}
}
