package main

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"os"
	"testing"
)

func TestLoginInfoAndMultiSessionConflict(t *testing.T) {
	origData, origMock := dataDir, mock
	dataDir, mock = t.TempDir(), true
	defer func() {
		dataDir, mock = origData, origMock
		authMu.Lock()
		clear(sessions)
		authMu.Unlock()
	}()

	authMu.Lock()
	clear(sessions)
	auth = authConf{}
	authInit()
	authMu.Unlock()

	// 1. Before setup: /api/login-info returns firstBoot: true
	req := httptest.NewRequest("GET", "/api/login-info", nil)
	res, err := getLoginInfo(req)
	if err != nil {
		t.Fatalf("getLoginInfo failed: %v", err)
	}
	m := res.(H)
	if m["firstBoot"] != true || m["defaultUser"] != "admin" {
		t.Fatalf("expected firstBoot=true & defaultUser=admin, got %#v", m)
	}

	// 2. Login PC1 succeeds (200)
	h := authMW(buildAppMux())
	r1 := httptest.NewRequest("POST", "/api/login", bytes.NewBufferString(`{"user":"admin","password":"password"}`))
	r1.RemoteAddr = "192.168.10.10:50001"
	r1.Header.Set("X-JN", "1")
	w1 := httptest.NewRecorder()
	h.ServeHTTP(w1, r1)
	if w1.Code != 200 {
		t.Fatalf("PC1 login expected 200, got %d (%s)", w1.Code, w1.Body.String())
	}

	// 3. Login PC2 without force returns 409 conflict
	r2 := httptest.NewRequest("POST", "/api/login", bytes.NewBufferString(`{"user":"admin","password":"password"}`))
	r2.RemoteAddr = "192.168.10.20:50002"
	r2.Header.Set("X-JN", "1")
	w2 := httptest.NewRecorder()
	h.ServeHTTP(w2, r2)
	if w2.Code != 409 {
		t.Fatalf("PC2 login expected 409 conflict, got %d (%s)", w2.Code, w2.Body.String())
	}
	var cBody map[string]any
	_ = json.Unmarshal(w2.Body.Bytes(), &cBody)
	if cBody["conflict"] != true || cBody["activeIP"] != "192.168.10.10" {
		t.Fatalf("unexpected conflict payload: %#v", cBody)
	}

	// 4. Login PC2 with force=true clears PC1 and succeeds (200)
	r3 := httptest.NewRequest("POST", "/api/login", bytes.NewBufferString(`{"user":"admin","password":"password","force":true}`))
	r3.RemoteAddr = "192.168.10.20:50003"
	r3.Header.Set("X-JN", "1")
	w3 := httptest.NewRecorder()
	h.ServeHTTP(w3, r3)
	if w3.Code != 200 {
		t.Fatalf("PC2 forced login expected 200, got %d (%s)", w3.Code, w3.Body.String())
	}
	authMu.Lock()
	cnt := len(sessions)
	authMu.Unlock()
	if cnt != 1 {
		t.Fatalf("expected exactly 1 session after forced login, got %d", cnt)
	}
}

func TestWizardAdminRenameAndValidation(t *testing.T) {
	origData, origMock := dataDir, mock
	dataDir, mock = t.TempDir(), true
	defer func() {
		dataDir, mock = origData, origMock
		authMu.Lock()
		clear(sessions)
		authMu.Unlock()
	}()

	if _, err := validateAdminUsername("root"); err == nil {
		t.Fatal("expected root username to be rejected")
	}
	if _, err := validateAdminUsername("Admin!"); err == nil {
		t.Fatal("expected invalid chars username to be rejected")
	}
	if u, err := validateAdminUsername("jeco_nas"); err != nil || u != "jeco_nas" {
		t.Fatalf("expected valid username jeco_nas, got %q err=%v", u, err)
	}

	authMu.Lock()
	clear(sessions)
	auth = authConf{}
	authInit()
	authMu.Unlock()

	body := `{
		"password":{"user":"jeco_adm","old":"password","new":"NuevaClave123!"},
		"system":{"hostname":"nas-casa","timezone":"UTC","ntp":true,"ntpServers":"0.es.pool.ntp.org"},
		"network":{"mode":"keep"},
		"storage":{"mode":"skip"},
		"alerts":{"skip":true}
	}`
	req := httptest.NewRequest("POST", "/api/wizard/apply", bytes.NewBufferString(body))
	w := httptest.NewRecorder()
	handleWizardApply(w, req)
	if w.Code != 200 {
		t.Fatalf("handleWizardApply rename failed: %d %s", w.Code, w.Body.String())
	}
	if !checkPassword("jeco_adm", "NuevaClave123!") {
		t.Fatal("expected new username jeco_adm and password to authenticate")
	}
	resInfo, _ := getLoginInfo(httptest.NewRequest("GET", "/api/login-info", nil))
	if resInfo.(H)["firstBoot"] != false {
		t.Fatalf("expected firstBoot=false after setup wizard, got %#v", resInfo)
	}
}

func TestDefaultSpindownAndMirrorHelper(t *testing.T) {
	origData, origMock := dataDir, mock
	dataDir, mock = t.TempDir(), true
	defer func() { dataDir, mock = origData, origMock }()

	_ = os.Remove(dataDir + "/spindown.json")
	sp := loadSpindownMap()
	if sp["sda"] != defaultSpindown {
		t.Fatalf("expected default spindown %d for sda, got %d", defaultSpindown, sp["sda"])
	}

	part, err := prepareRN104DiskMirror("sdb")
	if err != nil || part != "sdb3" {
		t.Fatalf("expected mock prepareRN104DiskMirror(sdb)=sdb3, got %q err=%v", part, err)
	}
	if _, err := prepareRN104DiskMirror("../evil"); err == nil {
		t.Fatal("expected error for invalid device name")
	}
}

func TestMockHomeBaysNotEmpty(t *testing.T) {
	origMock := mock
	mock = true
	defer func() { mock = origMock }()
	homeCache.mu.Lock()
	homeCache.hwAt = homeCache.hwAt.Add(-999)
	homeCache.bays = nil
	homeCache.mu.Unlock()

	bays, _, _ := getHomeHardwareSummaryCached()
	if len(bays) == 0 || bays[0]["present"] != true {
		t.Fatalf("expected mock home bays populated, got %#v", bays)
	}
}
