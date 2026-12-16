package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func resetFWCheckState(t *testing.T) func() {
	t.Helper()
	origData, origMock, origVer := dataDir, mock, Version
	fwOnlineMu.Lock()
	origLast := fwOnlineLast
	origLoaded, origDir, origCfg := fwCheckLoaded, fwCheckDataDir, fwCheckCfg
	fwOnlineLast = nil
	fwCheckLoaded = false
	fwCheckDataDir = ""
	fwCheckCfg = FWCheckConfig{}
	fwOnlineMu.Unlock()

	dataDir = t.TempDir()
	mock = true
	Version = "1.15.1"

	return func() {
		fwOnlineMu.Lock()
		fwOnlineLast = origLast
		fwCheckLoaded = origLoaded
		fwCheckDataDir = origDir
		fwCheckCfg = origCfg
		fwOnlineMu.Unlock()
		dataDir = origData
		mock = origMock
		Version = origVer
	}
}

func TestFWAutoCheckDefaultMondayZeroZero(t *testing.T) {
	cleanup := resetFWCheckState(t)
	defer cleanup()

	fwOnlineMu.Lock()
	cfg := loadFWCheckConfigLocked()
	fwOnlineMu.Unlock()

	if cfg.Frequency != "weekly" || cfg.Weekday != 1 || cfg.Time != "00:00" || !cfg.NotifyAlerts {
		t.Fatalf("unexpected default FWCheckConfig: %+v", cfg)
	}

	// Monday 2026-12-21 00:00 matches weekly Monday 00:00
	monMidnight := time.Date(2026, 12, 21, 0, 0, 10, 0, time.Local)
	if !shouldRunFWAutoCheck(cfg, monMidnight) {
		t.Fatalf("expected Monday 00:00 to trigger weekly check")
	}

	// Tuesday 00:00 must NOT match
	tueMidnight := time.Date(2026, 12, 22, 0, 0, 10, 0, time.Local)
	if shouldRunFWAutoCheck(cfg, tueMidnight) {
		t.Fatalf("expected Tuesday 00:00 NOT to trigger Monday schedule")
	}

	// Already ran same date must NOT re-trigger
	cfgRan := cfg
	cfgRan.LastRunDate = "2026-12-21"
	if shouldRunFWAutoCheck(cfgRan, monMidnight) {
		t.Fatalf("expected LastRunDate dedup to prevent second run same day")
	}

	// Disabled must NOT trigger
	cfgDis := cfg
	cfgDis.Frequency = "disabled"
	if shouldRunFWAutoCheck(cfgDis, monMidnight) {
		t.Fatalf("expected disabled schedule not to trigger")
	}

	// Daily & Monthly checks
	if !shouldRunFWAutoCheck(FWCheckConfig{Frequency: "daily", Time: "00:00"}, tueMidnight) {
		t.Fatal("expected daily 00:00 to trigger on Tuesday")
	}
	if !shouldRunFWAutoCheck(FWCheckConfig{Frequency: "monthly", MonthDay: 22, Time: "00:00"}, tueMidnight) {
		t.Fatal("expected monthly day 22 00:00 to trigger on 2026-12-22")
	}

	// Next check label from Wednesday 2026-12-16 22:30 -> Lun 2026-12-21 00:00
	wed := time.Date(2026, 12, 16, 22, 30, 0, 0, time.Local)
	if nxt := nextFWAutoCheckLabel(cfg, wed); nxt != "Lun 2026-12-21 00:00" {
		t.Fatalf("expected next check 'Lun 2026-12-21 00:00', got %q", nxt)
	}
}

func TestPostFWOnlineConfigValidationAndExecuteAutoCheck(t *testing.T) {
	cleanup := resetFWCheckState(t)
	defer cleanup()

	// Reject invalid frequency, weekday, monthDay, time
	for _, body := range []string{
		`{"frequency":"hourly","weekday":1,"monthDay":1,"time":"00:00"}`,
		`{"frequency":"weekly","weekday":9,"monthDay":1,"time":"00:00"}`,
		`{"frequency":"monthly","weekday":1,"monthDay":31,"time":"00:00"}`,
		`{"frequency":"daily","weekday":1,"monthDay":1,"time":"25:99"}`,
	} {
		if _, err := postFWOnlineConfig(httptest.NewRequest("POST", "/api/firmware/online/config", strings.NewReader(body))); err == nil {
			t.Fatalf("expected invalid config %s to be rejected", body)
		}
	}

	// Valid config saves and preserves fields
	res, err := postFWOnlineConfig(httptest.NewRequest("POST", "/api/firmware/online/config",
		strings.NewReader(`{"frequency":"monthly","weekday":1,"monthDay":15,"time":"03:30","notifyAlerts":true}`)))
	if err != nil {
		t.Fatalf("postFWOnlineConfig valid failed: %v", err)
	}
	resMap := res.(H)
	saved := resMap["config"].(FWCheckConfig)
	if saved.Frequency != "monthly" || saved.MonthDay != 15 || saved.Time != "03:30" {
		t.Fatalf("unexpected saved config: %+v", saved)
	}

	// Mock GitHub API returning v9.9.9
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"tag_name":     "v9.9.9",
			"name":         "JecoNAS OS v9.9.9",
			"published_at": "2026-12-21T00:00:00Z",
			"html_url":     "https://github.com/Jecocha/JecoNAS/releases/tag/v9.9.9",
			"body":         "Nueva versión de prueba",
			"assets": []map[string]any{
				{"name": "JecoNAS-9.9.9-arm.img", "size": 80000000, "browser_download_url": "https://github.com/Jecocha/JecoNAS/releases/download/v9.9.9/JecoNAS-9.9.9-arm.img"},
				{"name": "SHA256SUMS.txt", "size": 128, "browser_download_url": "https://github.com/Jecocha/JecoNAS/releases/download/v9.9.9/SHA256SUMS.txt"},
			},
		})
	}))
	defer srv.Close()

	executeFWAutoCheck(srv.URL, true, time.Now())

	avail, tag := fwOnlineUpdateSummary()
	if !avail || tag != "v9.9.9" {
		t.Fatalf("expected fwOnlineUpdateSummary (true, v9.9.9), got (%v, %q)", avail, tag)
	}

	fwOnlineMu.Lock()
	notified := loadFWCheckConfigLocked().LastNotifiedTag
	fwOnlineMu.Unlock()
	if notified != "v9.9.9" {
		t.Fatalf("expected LastNotifiedTag v9.9.9, got %q", notified)
	}
}
