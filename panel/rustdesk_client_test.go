package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestRustDeskClientConfigAndWinSetupDownload(t *testing.T) {
	prevData, prevMock, prevRoot := dataDir, mock, fsRoot
	tmp := t.TempDir()
	dataDir = tmp
	mock = true
	fsRoot = filepath.Join(tmp, "mockroot")
	_ = os.MkdirAll(filepath.Join(fsRoot, "data", "rustdesk"), 0o755)
	mockInit()
	t.Cleanup(func() { dataDir = prevData; mock = prevMock; fsRoot = prevRoot })

	pubVal := "AbCdEfGhIjKlMnOpQrStUvWxYz0123456789+/ABCD="
	if err := os.WriteFile(filepath.Join(fsRoot, "data", "rustdesk", "id_ed25519.pub"), []byte(pubVal+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	tTrue := true
	if err := saveJSON("rustdesk.json", RustDeskConfig{
		Enabled:    true,
		DataDir:    "/data/rustdesk",
		IDPort:     21116,
		RelayPort:  21117,
		RequireKey: &tTrue,
		MemMaxMB:   96,
	}); err != nil {
		t.Fatal(err)
	}

	// 1. JSON client-config + QR PNG
	reqCfg := httptest.NewRequest(http.MethodGet, "/api/apps/rustdesk/client-config?host=192.168.1.50", nil)
	res, err := getRustDeskClientConfig(reqCfg)
	if err != nil {
		t.Fatalf("getRustDeskClientConfig failed: %v", err)
	}
	m := res.(H)
	if m["idServer"] != "192.168.1.50" || m["relayServer"] != "192.168.1.50" || m["publicKey"] != pubVal {
		t.Fatalf("unexpected client config: %#v", m)
	}
	if cfgStr, _ := m["configString"].(string); cfgStr == "" {
		t.Fatal("expected non-empty configString")
	}
	if qr, _ := m["qr"].(string); !strings.HasPrefix(qr, "data:image/png;base64,") {
		t.Fatalf("expected PNG QR data URI, got: %v", qr)
	}

	// 2. Host validation rejects unsafe input
	badReq := httptest.NewRequest(http.MethodGet, "/api/apps/rustdesk/client-config?host=bad%3Bhost", nil)
	if _, err := getRustDeskClientConfig(badReq); err == nil {
		t.Fatal("expected invalid host error")
	}

	// 3. Executable download with embedded JNRD_CFG trailer
	dlReq := httptest.NewRequest(http.MethodGet, "/api/apps/rustdesk/client-setup.exe?host=192.168.1.50", nil)
	dlRec := httptest.NewRecorder()
	handleRustDeskWinSetupDownload(dlRec, dlReq)
	if dlRec.Code != 200 {
		t.Fatalf("expected 200, got %d (%s)", dlRec.Code, dlRec.Body.String())
	}
	if !strings.Contains(dlRec.Header().Get("Content-Disposition"), "JecoNAS-RustDesk-Setup-192.168.1.50.exe") {
		t.Fatalf("unexpected Content-Disposition: %s", dlRec.Header().Get("Content-Disposition"))
	}
	body := dlRec.Body.Bytes()
	idxBegin := bytes.Index(body, []byte("\nJNRD_CFG_BEGIN\n"))
	idxEnd := bytes.LastIndex(body, []byte("\nJNRD_CFG_END:"))
	if idxBegin < 0 || idxEnd <= idxBegin {
		t.Fatalf("missing JNRD_CFG trailer in download body")
	}
	jsonPart := body[idxBegin+len("\nJNRD_CFG_BEGIN\n") : idxEnd]
	hexPart := strings.TrimSpace(string(body[idxEnd+len("\nJNRD_CFG_END:"):]))
	n, err := strconv.ParseInt(hexPart, 16, 32)
	if err != nil || int(n) != len(jsonPart) {
		t.Fatalf("trailer length mismatch: hex=%q parsed=%d actual=%d err=%v", hexPart, n, len(jsonPart), err)
	}
	var parsed struct {
		Host         string `json:"host"`
		Relay        string `json:"relay"`
		Key          string `json:"key"`
		ConfigString string `json:"configString"`
	}
	if err := json.Unmarshal(jsonPart, &parsed); err != nil {
		t.Fatalf("trailer JSON decode failed: %v", err)
	}
	if parsed.Host != "192.168.1.50" || parsed.Key != pubVal || parsed.ConfigString == "" {
		t.Fatalf("unexpected trailer JSON: %#v", parsed)
	}
}

func TestRustDeskPrivateIPCheckAndExternalCheck(t *testing.T) {
	if !isPrivateIPv4OrLAN("192.168.1.50") || !isPrivateIPv4OrLAN("10.0.0.5") || !isPrivateIPv4OrLAN("100.64.5.1") || !isPrivateIPv4OrLAN("jeconas.local") {
		t.Fatalf("debería detectar IPs privadas / CGNAT / .local")
	}
	if isPrivateIPv4OrLAN("203.0.113.42") || isPrivateIPv4OrLAN("mi-nas.duckdns.org") {
		t.Fatalf("no debería marcar IP pública ni dominio DDNS como IP privada")
	}

	prevDial := rdTCPDialFn
	prevData, prevMock, prevRoot := dataDir, mock, fsRoot
	defer func() {
		rdTCPDialFn = prevDial
		dataDir, mock, fsRoot = prevData, prevMock, prevRoot
	}()
	tmp := t.TempDir()
	dataDir = tmp
	mock = true
	fsRoot = tmp
	mockInit()
	_ = saveJSON("rustdesk.json", RustDeskConfig{
		Enabled:   true,
		DataDir:   "/data/rustdesk",
		RelayHost: "mi-nas.duckdns.org",
		IDPort:    21116,
		RelayPort: 21117,
	})

	rdTCPDialFn = func(addr string, _ time.Duration) bool {
		return strings.HasPrefix(addr, "mi-nas.duckdns.org:")
	}

	req := httptest.NewRequest(http.MethodPost, "/api/apps/rustdesk/check", strings.NewReader(`{"host":"mi-nas.duckdns.org","mode":"internet"}`))
	out, err := postRustDeskCheck(req)
	if err != nil {
		t.Fatalf("postRustDeskCheck falló: %v", err)
	}
	m := out.(H)
	if m["relayHostSynced"] != true || m["isPrivateHost"] != false {
		t.Fatalf("diagnóstico inesperado: %#v", m)
	}
	ext := m["externalTCP"].(H)
	if ext["id"] != true || ext["relay"] != true {
		t.Fatalf("esperaba TCP externo OK en stub: %#v", ext)
	}
}
