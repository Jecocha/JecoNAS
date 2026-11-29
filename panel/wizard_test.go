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

func setupWizardTestEnv(t *testing.T, useMock bool, pass string, mustChange, setupDone bool) {
	t.Helper()
	prevData := dataDir
	prevMock := mock
	prevFS := fsRoot
	prevAuth := auth
	prevSessions := sessions
	prevTZ, prevNTP := mockTZ, mockNTP
	prevHost := mockHostname

	tmp := t.TempDir()
	dataDir = tmp
	mock = useMock
	if useMock {
		fsRoot = filepath.Join(tmp, "mockroot")
		_ = os.MkdirAll(fsRoot, 0o755)
		mockInit()
	} else {
		fsRoot = "/"
	}

	authMu.Lock()
	sessions = map[string]sessionRec{}
	auth = authConf{User: "admin"}
	if err := setAdminPassword(pass, mustChange); err != nil {
		authMu.Unlock()
		t.Fatalf("setAdminPassword failed: %v", err)
	}
	auth.SetupDone = setupDone
	_ = saveJSON("auth.json", auth)
	authMu.Unlock()

	t.Cleanup(func() {
		authMu.Lock()
		auth = prevAuth
		sessions = prevSessions
		authMu.Unlock()
		mockMu.Lock()
		mockTZ, mockNTP = prevTZ, prevNTP
		mockHostname = prevHost
		mockMu.Unlock()
		dataDir = prevData
		mock = prevMock
		fsRoot = prevFS
	})
}

func issueTestCookie(t *testing.T, handler http.Handler) *http.Cookie {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/api/session", nil)
	authMu.Lock()
	issueSessionLocked(rec, req)
	authMu.Unlock()
	_ = handler
	res := rec.Result()
	defer res.Body.Close()
	for _, c := range res.Cookies() {
		if c.Name == "jnsid" {
			return c
		}
	}
	t.Fatalf("expected jnsid cookie")
	return nil
}

func TestWizardNeedsWizardTruthTable(t *testing.T) {
	cases := []struct {
		name       string
		mustChange bool
		setupDone  bool
		want       bool
	}{
		{"fresh install", true, false, true},
		{"upgraded existing NAS", false, false, false},
		{"completed wizard", false, true, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setupWizardTestEnv(t, true, "password", tc.mustChange, tc.setupDone)
			res, err := getSession(httptest.NewRequest("GET", "/api/session", nil))
			if err != nil {
				t.Fatalf("getSession error: %v", err)
			}
			m := res.(H)
			if got, _ := m["needsWizard"].(bool); got != tc.want {
				t.Fatalf("needsWizard=%v want %v", got, tc.want)
			}
		})
	}
}

func TestWizardAuthMWEnforcement(t *testing.T) {
	setupWizardTestEnv(t, false, "password", true, false)
	h := authMW(buildAppMux())
	ck := issueTestCookie(t, h)

	// 1. /api/wizard/state allowed when MustChange=true
	req1 := httptest.NewRequest("GET", "/api/wizard/state", nil)
	req1.AddCookie(ck)
	rec1 := httptest.NewRecorder()
	h.ServeHTTP(rec1, req1)
	if rec1.Code != 200 {
		t.Fatalf("GET /api/wizard/state status=%d body=%s", rec1.Code, rec1.Body.String())
	}

	// 2. /api/wizard/apply without X-JN blocked (CSRF protection)
	req2 := httptest.NewRequest("POST", "/api/wizard/apply", strings.NewReader("{}"))
	req2.AddCookie(ck)
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, req2)
	if rec2.Code != 403 {
		t.Fatalf("POST /api/wizard/apply without X-JN status=%d want 403", rec2.Code)
	}

	// 3. Regular API endpoints blocked with 403 mustChange=true
	for _, path := range []string{"/api/storage", "/api/home"} {
		req := httptest.NewRequest("GET", path, nil)
		req.AddCookie(ck)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != 403 {
			t.Fatalf("GET %s status=%d want 403", path, rec.Code)
		}
		var body map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &body)
		if must, _ := body["mustChange"].(bool); !must {
			t.Fatalf("expected mustChange=true for %s, got %+v", path, body)
		}
	}
}

func TestWizardApplyValidationAtomicity(t *testing.T) {
	setupWizardTestEnv(t, true, "password", true, false)
	h := authMW(buildAppMux())
	ck := issueTestCookie(t, h)

	badPayloads := []string{
		`{"password":{"old":"wrongpass","new":"ValidPass123!"},"system":{"hostname":"nas1","timezone":"UTC","ntp":true},"network":{"mode":"keep"},"storage":{"mode":"skip"},"alerts":{"skip":true}}`,
		`{"password":{"old":"password","new":"short"},"system":{"hostname":"nas1","timezone":"UTC","ntp":true},"network":{"mode":"keep"},"storage":{"mode":"skip"},"alerts":{"skip":true}}`,
		`{"password":{"old":"password","new":"ValidPass123!"},"system":{"hostname":"nas1","timezone":"UTC","ntp":true},"network":{"mode":"static","iface":"eth0","address":"999.1.1.1","netmask":"255.255.255.0"},"storage":{"mode":"skip"},"alerts":{"skip":true}}`,
		`{"password":{"old":"password","new":"ValidPass123!"},"system":{"hostname":"nas1","timezone":"UTC","ntp":true},"network":{"mode":"keep"},"storage":{"mode":"create","name":"data","level":"single","devices":["sda"],"confirm":"wrong"},"alerts":{"skip":true}}`,
	}

	for i, bp := range badPayloads {
		req := httptest.NewRequest("POST", "/api/wizard/apply", strings.NewReader(bp))
		req.Header.Set("X-JN", "1")
		req.Header.Set("Content-Type", "application/json")
		req.AddCookie(ck)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != 400 {
			t.Fatalf("case %d: status=%d want 400 body=%s", i, rec.Code, rec.Body.String())
		}
		authMu.Lock()
		mc, sd := auth.MustChange, auth.SetupDone
		authMu.Unlock()
		if !mc || sd {
			t.Fatalf("case %d: expected MustChange=true SetupDone=false unchanged, got mc=%v sd=%v", i, mc, sd)
		}
	}
}

func TestWizardApplyFirstBootHappyPathAndRelaunch(t *testing.T) {
	setupWizardTestEnv(t, true, "password", true, false)
	h := authMW(buildAppMux())
	ck := issueTestCookie(t, h)

	payload := map[string]any{
		"password": map[string]string{"old": "password", "new": "JecoNAS2026!"},
		"system":   map[string]any{"hostname": "jeco-test", "timezone": "Europe/Madrid", "ntp": true, "ntpServers": "0.es.pool.ntp.org"},
		"network":  map[string]any{"mode": "keep"},
		"storage":  map[string]any{"mode": "skip"},
		"alerts":   map[string]any{"skip": true},
	}
	b, _ := json.Marshal(payload)
	req := httptest.NewRequest("POST", "/api/wizard/apply", bytes.NewReader(b))
	req.Header.Set("X-JN", "1")
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(ck)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("happy path status=%d body=%s", rec.Code, rec.Body.String())
	}

	// Verify fresh session cookie re-issued and old password replaced
	var newCK *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name == "jnsid" && c.Value != "" {
			newCK = c
		}
	}
	if newCK == nil {
		t.Fatalf("expected re-issued jnsid cookie after password change")
	}
	if !checkPassword("admin", "JecoNAS2026!") {
		t.Fatalf("expected password updated")
	}
	authMu.Lock()
	mc, sd := auth.MustChange, auth.SetupDone
	authMu.Unlock()
	if mc || !sd {
		t.Fatalf("expected MustChange=false SetupDone=true, got mc=%v sd=%v", mc, sd)
	}

	// Follow-up GET /api/home using the newly issued cookie succeeds
	reqHome := httptest.NewRequest("GET", "/api/home", nil)
	reqHome.AddCookie(newCK)
	recHome := httptest.NewRecorder()
	h.ServeHTTP(recHome, reqHome)
	if recHome.Code != 200 {
		t.Fatalf("follow-up /api/home failed status=%d body=%s", recHome.Code, recHome.Body.String())
	}

	// Manual relaunch without changing password, configuring Telegram alerts
	relaunch := map[string]any{
		"system":  map[string]any{"hostname": "jeco-test", "timezone": "UTC", "ntp": true},
		"network": map[string]any{"mode": "keep"},
		"storage": map[string]any{"mode": "skip"},
		"alerts": map[string]any{
			"skip": false,
			"config": map[string]any{
				"tgEnabled":  true,
				"tgBotToken": "123456:ABC-DEF",
				"tgChatId":   "987654321",
				"onSmart":    true,
				"onRaid":     true,
				"onUps":      true,
				"maxTempC":   60,
			},
		},
	}
	rb, _ := json.Marshal(relaunch)
	reqRel := httptest.NewRequest("POST", "/api/wizard/apply", bytes.NewReader(rb))
	reqRel.Header.Set("X-JN", "1")
	reqRel.Header.Set("Content-Type", "application/json")
	reqRel.AddCookie(newCK)
	recRel := httptest.NewRecorder()
	h.ServeHTTP(recRel, reqRel)
	if recRel.Code != 200 {
		t.Fatalf("relaunch status=%d body=%s", recRel.Code, recRel.Body.String())
	}
	if !checkPassword("admin", "JecoNAS2026!") {
		t.Fatalf("expected password preserved on relaunch")
	}
	al := loadAlertConfig()
	if !al.TgEnabled || al.TgChatID != "987654321" || al.MaxTempC != 60 {
		t.Fatalf("expected Telegram alerts saved, got %+v", al)
	}
}
