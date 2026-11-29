package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func setupDevLogTestEnv(t *testing.T) {
	t.Helper()
	prevData := dataDir
	prevMock := mock
	prevFS := fsRoot
	prevEnabled := devEnabled.Load()

	devLog.Lock()
	prevConf := devLog.conf
	prevSeq := devLog.seq
	prevEntries := append([]devEntry(nil), devLog.entries...)
	prevFilePath := devLog.filePath
	devLog.conf = devModeConf{}
	devLog.seq = 0
	devLog.entries = nil
	devLog.filePath = ""
	devLog.Unlock()

	tmp := t.TempDir()
	dataDir = tmp
	mock = true
	fsRoot = filepath.Join(tmp, "mockroot")
	_ = os.MkdirAll(fsRoot, 0o755)
	mockInit()
	devEnabled.Store(false)
	devLogInit()

	t.Cleanup(func() {
		devLog.Lock()
		devLog.conf = prevConf
		devLog.seq = prevSeq
		devLog.entries = prevEntries
		devLog.filePath = prevFilePath
		devLog.Unlock()
		devEnabled.Store(prevEnabled)
		dataDir = prevData
		mock = prevMock
		fsRoot = prevFS
	})
}

func TestDevLogSanitizeAndCmd(t *testing.T) {
	in := `{"user":"admin","password":"MiClaveSecreta123","old":"vieja","new":"nueva","token":"jb_secret_999","webhook":"https://discord.com/api/webhooks/1/abc","safe":"ok"}`
	out := sanitizeDevText(in)
	for _, secret := range []string{"MiClaveSecreta123", "vieja", "nueva", "jb_secret_999", "https://discord.com/api/webhooks/1/abc"} {
		if strings.Contains(out, secret) {
			t.Fatalf("secret %q leaked in sanitizeDevText: %s", secret, out)
		}
	}
	if !strings.Contains(out, `"user":"admin"`) || !strings.Contains(out, `"safe":"ok"`) {
		t.Fatalf("non-secret fields altered: %s", out)
	}

	kvOut := sanitizeDevText("Authorization: Bearer abc.def.ghi token=myTok123\nline2")
	if strings.Contains(kvOut, "abc.def.ghi") || strings.Contains(kvOut, "myTok123") || strings.Contains(kvOut, "\n") {
		t.Fatalf("unexpected leak or newline in kvOut: %q", kvOut)
	}

	if got := sanitizeCmdForDevLog("/usr/sbin/chpasswd", []string{"-c", "SHA512"}); got != "chpasswd [ARGS REDACTED]" {
		t.Fatalf("chpasswd not redacted: %s", got)
	}
	if got := sanitizeCmdForDevLog("smbpasswd", []string{"-a", "usuario"}); got != "smbpasswd [ARGS REDACTED]" {
		t.Fatalf("smbpasswd not redacted: %s", got)
	}
	ssl := sanitizeCmdForDevLog("openssl", []string{"pkcs12", "-passout", "pass:s3cr3t", "-in", "cert.pem"})
	if strings.Contains(ssl, "s3cr3t") {
		t.Fatalf("openssl passout leaked: %s", ssl)
	}
	kvCmd := sanitizeCmdForDevLog("curl", []string{"--data", "token=supersecret99", "https://example.com"})
	if strings.Contains(kvCmd, "supersecret99") {
		t.Fatalf("curl token leaked: %s", kvCmd)
	}
}

func TestDevLogTogglePersistenceAndLifecycle(t *testing.T) {
	setupDevLogTestEnv(t)

	if devLogEnabled() {
		t.Fatal("expected devLog disabled by default")
	}

	// Enable via handler
	req := httptest.NewRequest(http.MethodPost, "/api/devlog/toggle", strings.NewReader(`{"enabled":true}`))
	res, err := postDevLogToggle(req)
	if err != nil {
		t.Fatalf("postDevLogToggle on failed: %v", err)
	}
	m := res.(H)
	if m["enabled"] != true {
		t.Fatalf("expected enabled=true, got %#v", m["enabled"])
	}
	if !devLogEnabled() {
		t.Fatal("expected devLogEnabled() == true")
	}

	// Re-init simulates restart
	devEnabled.Store(false)
	devLog.Lock()
	devLog.entries = nil
	devLog.Unlock()
	devLogInit()
	if !devLogEnabled() {
		t.Fatal("expected devLogEnabled() restored from devmode.json after devLogInit()")
	}

	// Client batch ingestion (including secret redaction)
	clientBody := `{"events":[{"ts":"2026-11-29 12:00:00.000","level":"ERROR","cat":"JS","msg":"Fallo en test","detail":"{\"password\":\"SuperSecret\"}"}]}`
	cReq := httptest.NewRequest(http.MethodPost, "/api/devlog/client", strings.NewReader(clientBody))
	if _, err := postDevLogClient(cReq); err != nil {
		t.Fatalf("postDevLogClient failed: %v", err)
	}

	// Pull only SRV entries
	pReq := httptest.NewRequest(http.MethodGet, "/api/devlog/pull?since=0&src=SRV", nil)
	pRes, err := getDevLogPull(pReq)
	if err != nil {
		t.Fatalf("getDevLogPull failed: %v", err)
	}
	pMap := pRes.(H)
	entries := pMap["entries"].([]devEntry)
	if len(entries) == 0 {
		t.Fatal("expected SRV entries in pull")
	}
	for _, e := range entries {
		if e.Src != "SRV" {
			t.Fatalf("expected src=SRV filter, got %s", e.Src)
		}
	}

	// Download snapshot & verify header + no leaked secret
	dReq := httptest.NewRequest(http.MethodGet, "/api/devlog/download", nil)
	dRec := httptest.NewRecorder()
	handleDevLogDownload(dRec, dReq)
	if dRec.Code != 200 {
		t.Fatalf("download expected 200, got %d", dRec.Code)
	}
	if !strings.Contains(dRec.Header().Get("Content-Disposition"), "jeconas-dev-") {
		t.Fatalf("unexpected Content-Disposition: %s", dRec.Header().Get("Content-Disposition"))
	}
	body := dRec.Body.String()
	if !strings.Contains(body, "JecoNAS OS - Registro de Modo Desarrollo") || !strings.Contains(body, "Fallo en test") {
		t.Fatalf("download body missing expected content:\n%s", body)
	}
	if strings.Contains(body, "SuperSecret") {
		t.Fatalf("secret leaked in downloaded log:\n%s", body)
	}

	// Clear
	clReq := httptest.NewRequest(http.MethodPost, "/api/devlog/clear", strings.NewReader(`{}`))
	if _, err := postDevLogClear(clReq); err != nil {
		t.Fatalf("postDevLogClear failed: %v", err)
	}
	rawFile, _ := os.ReadFile(filepath.Join(dataDir, "dev-debug.log"))
	if strings.Contains(string(rawFile), "Fallo en test") {
		t.Fatalf("expected old entries cleared from file, got:\n%s", string(rawFile))
	}

	// Disable
	offReq := httptest.NewRequest(http.MethodPost, "/api/devlog/toggle", strings.NewReader(`{"enabled":false}`))
	if _, err := postDevLogToggle(offReq); err != nil {
		t.Fatalf("postDevLogToggle off failed: %v", err)
	}
	if devLogEnabled() {
		t.Fatal("expected devLogEnabled() == false after disable")
	}
}

func TestDevLogMiddlewareAndPanicRecovery(t *testing.T) {
	setupDevLogTestEnv(t)

	_, err := postDevLogToggle(httptest.NewRequest(http.MethodPost, "/api/devlog/toggle", strings.NewReader(`{"enabled":true,"clear":true}`)))
	if err != nil {
		t.Fatalf("enable failed: %v", err)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/home", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, H{"ok": true})
	})
	mux.HandleFunc("POST /api/storage/test", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 400, H{"error": "bad disk"})
	})
	mux.HandleFunc("GET /api/boom", func(w http.ResponseWriter, r *http.Request) {
		panic("boom-devlog")
	})

	h := logMW(mux)

	// 1. Noisy 200 GET /api/home should be skipped
	rec1 := httptest.NewRecorder()
	h.ServeHTTP(rec1, httptest.NewRequest(http.MethodGet, "/api/home", nil))
	if rec1.Code != 200 {
		t.Fatalf("expected 200, got %d", rec1.Code)
	}

	// 2. Mutating 400 should be recorded as WARN
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, httptest.NewRequest(http.MethodPost, "/api/storage/test", bytes.NewReader([]byte(`{}`))))
	if rec2.Code != 400 {
		t.Fatalf("expected 400, got %d", rec2.Code)
	}

	// 3. Panic should recover cleanly with 500 JSON and log PANIC
	rec3 := httptest.NewRecorder()
	h.ServeHTTP(rec3, httptest.NewRequest(http.MethodGet, "/api/boom", nil))
	if rec3.Code != 500 {
		t.Fatalf("expected 500 after panic, got %d", rec3.Code)
	}
	var errResp map[string]any
	if err := json.Unmarshal(rec3.Body.Bytes(), &errResp); err != nil || errResp["error"] == nil {
		t.Fatalf("expected JSON error body after panic, got: %s", rec3.Body.String())
	}

	devLog.Lock()
	entries := append([]devEntry(nil), devLog.entries...)
	devLog.Unlock()

	var sawHome, sawWarnPost, sawPanic bool
	for _, e := range entries {
		if strings.Contains(e.Msg, "/api/home") {
			sawHome = true
		}
		if e.Cat == "HTTP" && e.Level == "WARN" && strings.Contains(e.Msg, "/api/storage/test -> 400") {
			sawWarnPost = true
		}
		if e.Cat == "PANIC" && e.Level == "ERROR" && strings.Contains(e.Msg, "boom-devlog") {
			sawPanic = true
		}
	}
	if sawHome {
		t.Fatal("routine 200 /api/home should not be logged")
	}
	if !sawWarnPost {
		t.Fatal("expected WARN HTTP log for 400 POST /api/storage/test")
	}
	if !sawPanic {
		t.Fatal("expected ERROR PANIC log for /api/boom")
	}
}
