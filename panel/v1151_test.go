package main

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func buildUploadReq(targetURL, dirField, fileName string, content []byte) (*bytes.Buffer, string) {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	if dirField != "" {
		_ = mw.WriteField("dir", dirField)
	}
	part, _ := mw.CreateFormFile("file", fileName)
	_, _ = part.Write(content)
	_ = mw.Close()
	return &buf, mw.FormDataContentType()
}

func TestPXECustomPortWimbootUploadAndDelete(t *testing.T) {
	origData, origFS, origMock := dataDir, fsRoot, mock
	tmp := t.TempDir()
	dataDir = filepath.Join(tmp, "data")
	fsRoot = filepath.Join(dataDir, "mockroot")
	mock = true
	defer func() {
		dataDir, fsRoot, mock = origData, origFS, origMock
	}()

	_ = os.MkdirAll(dataDir, 0o700)
	_ = os.MkdirAll(filepath.Join(fsRoot, "data", "ISOs", "Windows", "Boot"), 0o755)
	_ = os.MkdirAll(filepath.Join(fsRoot, "data", "ISOs", "Windows", "Sources"), 0o755)
	_ = os.WriteFile(filepath.Join(fsRoot, "data", "ISOs", "Windows", "Boot", "BCD"), []byte("bcd-data"), 0o644)
	_ = os.WriteFile(filepath.Join(fsRoot, "data", "ISOs", "Windows", "Boot", "boot.sdi"), []byte("sdi-data"), 0o644)
	_ = os.WriteFile(filepath.Join(fsRoot, "data", "ISOs", "Windows", "Sources", "boot.wim"), []byte("wim-data"), 0o644)

	// Custom HTTP port test (mock=false uses panel-ports.json)
	mock = false
	_ = saveJSON("panel-ports.json", PanelPortsConf{HTTPPort: 8080, HTTPSPort: 8443})
	if got := pxeHTTPBase("192.0.2.10"); got != "http://192.0.2.10:8080" {
		t.Fatalf("expected http://192.0.2.10:8080, got %s", got)
	}
	_ = saveJSON("panel-ports.json", PanelPortsConf{HTTPPort: 80, HTTPSPort: 443})
	if got := pxeHTTPBase("192.0.2.10"); got != "http://192.0.2.10" {
		t.Fatalf("expected http://192.0.2.10, got %s", got)
	}
	mock = true

	// Wimboot upload rejects invalid magic
	badBuf, badCT := buildUploadReq("/api/pxe/wimboot/upload", "", "wimboot", []byte("not-a-pe-binary"))
	reqBadWim := httptest.NewRequest("POST", "/api/pxe/wimboot/upload", badBuf)
	reqBadWim.Header.Set("Content-Type", badCT)
	rrBadWim := httptest.NewRecorder()
	handlePXEWimbootUpload(rrBadWim, reqBadWim)
	if rrBadWim.Code != 400 {
		t.Fatalf("expected 400 for non-MZ wimboot, got %d", rrBadWim.Code)
	}

	// Wimboot upload accepts MZ PE binary
	mzPayload := append([]byte("MZ"), bytes.Repeat([]byte{0x90}, 128)...)
	okWimBuf, okWimCT := buildUploadReq("/api/pxe/wimboot/upload", "", "wimboot", mzPayload)
	reqOKWim := httptest.NewRequest("POST", "/api/pxe/wimboot/upload", okWimBuf)
	reqOKWim.Header.Set("Content-Type", okWimCT)
	rrOKWim := httptest.NewRecorder()
	handlePXEWimbootUpload(rrOKWim, reqOKWim)
	if rrOKWim.Code != 200 {
		t.Fatalf("expected 200 uploading valid wimboot, got %d: %s", rrOKWim.Code, rrOKWim.Body.String())
	}

	// ISO upload rejects non-iso extension
	badIsoBuf, badIsoCT := buildUploadReq("/api/pxe/upload", "/data/ISOs", "payload.sh", []byte("#!/bin/sh\nid\n"))
	reqBadIso := httptest.NewRequest("POST", "/api/pxe/upload", badIsoBuf)
	reqBadIso.Header.Set("Content-Type", badIsoCT)
	rrBadIso := httptest.NewRecorder()
	handlePXEISOUpload(rrBadIso, reqBadIso)
	if rrBadIso.Code != 400 {
		t.Fatalf("expected 400 for .sh upload, got %d", rrBadIso.Code)
	}

	// ISO upload accepts .iso
	okIsoBuf, okIsoCT := buildUploadReq("/api/pxe/upload", "/data/ISOs", "debian.iso", []byte("iso-content"))
	reqOKIso := httptest.NewRequest("POST", "/api/pxe/upload", okIsoBuf)
	reqOKIso.Header.Set("Content-Type", okIsoCT)
	rrOKIso := httptest.NewRecorder()
	handlePXEISOUpload(rrOKIso, reqOKIso)
	if rrOKIso.Code != 200 {
		t.Fatalf("expected 200 for .iso upload, got %d: %s", rrOKIso.Code, rrOKIso.Body.String())
	}

	// Configure PXE enabled + WinSMBShare
	cfg := PXEConfig{Enabled: true, Iface: "eth0", ISODir: "/data/ISOs", WinSMBShare: "ISOs/Windows"}
	pxeMu.Lock()
	_ = savePXEConfigLocked(cfg)
	pxeMu.Unlock()

	menu := renderIPXEMenu("192.0.2.10", listPXEISOs("/data/ISOs"), cfg)
	if !strings.Contains(menu, "item win_setup") ||
		!strings.Contains(menu, "kernel ${nas_base}/pxe/wimboot") ||
		!strings.Contains(menu, "initrd --name boot.wim ${nas_base}/pxe/win/boot.wim boot.wim") {
		t.Fatalf("expected wimboot win_setup entry in menu:\n%s", menu)
	}

	// Serving wimboot and /pxe/win/* allowlist
	rrWimDL := httptest.NewRecorder()
	handlePXEWimbootDownload(rrWimDL, httptest.NewRequest("GET", "/pxe/wimboot", nil))
	if rrWimDL.Code != 200 || !bytes.Equal(rrWimDL.Body.Bytes(), mzPayload) {
		t.Fatalf("expected 200 serving wimboot, got %d", rrWimDL.Code)
	}

	rrWimFile := httptest.NewRecorder()
	handlePXEWinFileDownload(rrWimFile, httptest.NewRequest("GET", "/pxe/win/boot.wim", nil))
	if rrWimFile.Code != 200 || rrWimFile.Body.String() != "wim-data" {
		t.Fatalf("expected 200 serving boot.wim, got %d %q", rrWimFile.Code, rrWimFile.Body.String())
	}
	for _, badWin := range []string{"/pxe/win/evil.exe", "/pxe/win/../etc/passwd", "/pxe/win/"} {
		rrDeny := httptest.NewRecorder()
		handlePXEWinFileDownload(rrDeny, httptest.NewRequest("GET", badWin, nil))
		if rrDeny.Code != 404 {
			t.Fatalf("expected 404 for %s, got %d", badWin, rrDeny.Code)
		}
	}

	// Delete ISO rejects traversal and deletes valid debian.iso
	if _, err := postPXEISODelete(httptest.NewRequest("POST", "/api/pxe/delete", strings.NewReader(`{"name":"../evil.iso"}`))); err == nil {
		t.Fatal("expected traversal ISO delete to fail")
	}
	if _, err := postPXEISODelete(httptest.NewRequest("POST", "/api/pxe/delete", strings.NewReader(`{"name":"debian.iso"}`))); err != nil {
		t.Fatalf("expected valid ISO delete to succeed, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(fsRoot, "data", "ISOs", "debian.iso")); !os.IsNotExist(err) {
		t.Fatal("expected debian.iso to be removed")
	}
}

func TestFirewallPXEPortsAndWGButtonIfaces(t *testing.T) {
	origData, origMock := dataDir, mock
	dataDir = t.TempDir()
	mock = true
	defer func() { dataDir, mock = origData, origMock }()

	fwCfg := FirewallConfig{Enabled: true, DefaultPolicy: "drop", AllowPanelPorts: true}
	ports := PanelPortsConf{HTTPPort: 80, HTTPSPort: 443}

	pxeMu.Lock()
	_ = savePXEConfigLocked(PXEConfig{Enabled: false, ISODir: "/data"})
	pxeMu.Unlock()
	if nftOff := renderFirewallNft(fwCfg, ports); strings.Contains(nftOff, "4011") {
		t.Fatalf("did not expect PXE ports when PXE disabled:\n%s", nftOff)
	}

	pxeMu.Lock()
	_ = savePXEConfigLocked(PXEConfig{Enabled: true, Iface: "eth0", ISODir: "/data"})
	pxeMu.Unlock()
	if nftOn := renderFirewallNft(fwCfg, ports); !strings.Contains(nftOn, `iifname "eth0" udp dport { 67, 69, 4011 } accept`) {
		t.Fatalf("expected interface-scoped PXE UDP ports when PXE enabled:\n%s", nftOn)
	}
	upsMu.Lock()
	_ = saveJSON("ups.json", UPSConfig{Mode: "usb", ExposeLAN: true})
	upsMu.Unlock()
	if nftUPS := renderFirewallNft(fwCfg, ports); !strings.Contains(nftUPS, "tcp dport 3493 accept") {
		t.Fatalf("expected NUT TCP 3493 rule when ExposeLAN=true:\n%s", nftUPS)
	}
	upsMu.Lock()
	_ = saveJSON("ups.json", UPSConfig{Mode: "usb", ExposeLAN: false})
	upsMu.Unlock()

	wgMu.Lock()
	wgLoaded = true
	wg = WGState{Interfaces: []WGIface{{Name: "wg1"}, {Name: "wg0"}}}
	wgMu.Unlock()
	defer func() {
		wgMu.Lock()
		wgLoaded = false
		wg = WGState{}
		wgMu.Unlock()
	}()

	res, err := getLCDButtonConfig(httptest.NewRequest("GET", "/api/lcd/config", nil))
	if err != nil {
		t.Fatalf("getLCDButtonConfig error: %v", err)
	}
	hMap := res.(H)
	ifaces, _ := hMap["wgIfaces"].([]string)
	if len(ifaces) != 2 || ifaces[0] != "wg0" || ifaces[1] != "wg1" {
		t.Fatalf("expected sorted wgIfaces [wg0 wg1], got %#v", ifaces)
	}
}

func TestUPSDetectExposeLANAndShutdown(t *testing.T) {
	origData, origFS, origMock := dataDir, fsRoot, mock
	tmp := t.TempDir()
	dataDir = filepath.Join(tmp, "data")
	fsRoot = filepath.Join(tmp, "root")
	mock = false
	defer func() { dataDir, fsRoot, mock = origData, origFS, origMock }()

	usbDir := filepath.Join(fsRoot, "sys", "bus", "usb", "devices", "1-1")
	_ = os.MkdirAll(usbDir, 0o755)
	_ = os.WriteFile(filepath.Join(usbDir, "idVendor"), []byte("051d\n"), 0o644)
	_ = os.WriteFile(filepath.Join(usbDir, "idProduct"), []byte("0002\n"), 0o644)
	_ = os.WriteFile(filepath.Join(usbDir, "manufacturer"), []byte("APC\n"), 0o644)
	_ = os.WriteFile(filepath.Join(usbDir, "product"), []byte("Back-UPS XS\n"), 0o644)

	devs := detectUSBUPSDevices()
	if len(devs) != 1 || devs[0].SuggestedDriver != "usbhid-ups" || devs[0].VendorID != "051d" {
		t.Fatalf("unexpected detected UPS devices: %#v", devs)
	}

	// Test ExposeLAN writes LISTEN 0.0.0.0 3493 in mock mode
	mock = true
	fsRoot = filepath.Join(dataDir, "mockroot")
	_ = os.MkdirAll(dataDir, 0o700)
	_ = os.MkdirAll(filepath.Join(fsRoot, "etc", "nut"), 0o755)
	reqBody := `{"mode":"usb","driver":"usbhid-ups","upsName":"ups","user":"monuser","password":"secret12","minBattery":20,"autoOff":true,"exposeLan":true}`
	if _, err := postUPS(httptest.NewRequest("POST", "/api/power/ups", strings.NewReader(reqBody))); err != nil {
		t.Fatalf("postUPS exposeLan failed: %v", err)
	}
	upsdBytes, err := os.ReadFile(sysPath("/etc/nut/upsd.conf"))
	if err != nil || !strings.Contains(string(upsdBytes), "LISTEN 0.0.0.0 3493") {
		t.Fatalf("expected LISTEN 0.0.0.0 3493 in upsd.conf, got %q err=%v", string(upsdBytes), err)
	}

	// Shutdown trigger test
	uc := UPSConfig{Mode: "usb", AutoOff: true, MinBattery: 20}
	if !shouldTriggerUPSShutdown(uc, UPSStatus{Connected: true, Status: "OB LB", BatteryCharge: 0}) {
		t.Fatal("expected LB status to trigger shutdown even with BatteryCharge 0")
	}
	if !shouldTriggerUPSShutdown(uc, UPSStatus{Connected: true, Status: "OB", BatteryCharge: 15}) {
		t.Fatal("expected OB <= MinBattery to trigger shutdown")
	}
	if shouldTriggerUPSShutdown(uc, UPSStatus{Connected: true, Status: "OL", BatteryCharge: 10}) {
		t.Fatal("expected OL status not to trigger shutdown")
	}
}

func TestMetrics24hRingDownsampleAndRace(t *testing.T) {
	origData, origMock := dataDir, mock
	dataDir = t.TempDir()
	mock = false
	defer func() {
		dataDir, mock = origData, origMock
		metricsInit()
	}()

	metricsMu.Lock()
	metricsHist = nil
	metricsSaveTick = 0
	metricsMu.Unlock()

	baseTS := time.Now().Unix() - 1500*60
	for i := 0; i < 1500; i++ {
		cpuTemp := 45.0
		diskTemp := 35.0
		if i == 1495 {
			cpuTemp = 79.5
			diskTemp = 54.0
		}
		metricsRecordMinute(MetricsPoint{
			TS:          baseTS + int64(i)*60,
			CPU:         10.0,
			RAM:         30.0,
			NetRxKB:     500.0,
			CPUTempC:    cpuTemp,
			MaxDiskTemp: diskTemp,
		})
	}

	metricsMu.Lock()
	cnt := len(metricsHist)
	metricsMu.Unlock()
	if cnt != metrics24hMaxPoints {
		t.Fatalf("expected ring buffer capped at %d, got %d", metrics24hMaxPoints, cnt)
	}

	h24, err := queryMetricsHistory("24h")
	if err != nil {
		t.Fatalf("queryMetricsHistory(24h) failed: %v", err)
	}
	if h24["pointCount"] != 144 {
		t.Fatalf("expected 144 bucketed points for 24h, got %#v", h24["pointCount"])
	}
	ct24 := h24["cpuTemp"].([]float64)
	if ct24[len(ct24)-1] != 79.5 {
		t.Fatalf("expected max thermal peak 79.5 preserved, got %v", ct24[len(ct24)-1])
	}

	if _, err := queryMetricsHistory("7d"); err == nil {
		t.Fatal("expected invalid range 7d to fail")
	}

	// Concurrent stress under -race
	var wg sync.WaitGroup
	for g := 0; g < 6; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				metricsRecordMinute(MetricsPoint{TS: baseTS + int64(id*100+j), CPU: float64(j)})
				_, _ = queryMetricsHistory("1h")
			}
		}(g)
	}
	wg.Wait()

	// Ensure JSON response encodes cleanly
	raw, err := json.Marshal(h24)
	if err != nil || len(raw) == 0 {
		t.Fatalf("failed marshaling metrics response: %v", err)
	}
}

func TestPXEPhase3SecurityRegressions(t *testing.T) {
	origData, origFS, origMock := dataDir, fsRoot, mock
	tmp := t.TempDir()
	dataDir = filepath.Join(tmp, "data")
	fsRoot = filepath.Join(tmp, "root")
	mock = false
	defer func() {
		dataDir, fsRoot, mock = origData, origFS, origMock
	}()

	_ = os.MkdirAll(dataDir, 0o700)
	_ = os.MkdirAll(filepath.Join(fsRoot, "data", "ISOs"), 0o755)

	// 1. Boundary prefix rejection (/data_extra, /mnt_evil)
	for _, badDir := range []string{"/data_extra", "/mnt_evil/isos", "/etc"} {
		if _, err := pxeCleanSafeISODir(badDir); err == nil {
			t.Fatalf("expected boundary prefix %q to be rejected", badDir)
		}
		if _, err := validatePXEConfig(PXEConfig{Enabled: true, ISODir: badDir}); err == nil {
			t.Fatalf("expected validatePXEConfig(%q) to fail", badDir)
		}
	}

	// 2. iPXE command injection via ISO filename rejected & omitted
	evilName := "linux; chain http://evil #.iso"
	_ = os.WriteFile(filepath.Join(fsRoot, "data", "ISOs", evilName), []byte("iso"), 0o644)
	if isos := listPXEISOs("/data/ISOs"); len(isos) != 0 {
		t.Fatalf("expected malicious ISO filename to be filtered out, got %#v", isos)
	}
	menu := renderIPXEMenu("192.0.2.10", []PXEISOInfo{{Name: evilName, SizeBytes: 1024, URLPath: "/pxe/iso/x.iso"}}, PXEConfig{Enabled: true})
	if strings.Contains(menu, "chain http://evil") {
		t.Fatalf("expected iPXE injection to be blocked from boot.ipxe:\n%s", menu)
	}
	mock = true
	fsRoot = filepath.Join(dataDir, "mockroot")
	_ = os.MkdirAll(filepath.Join(fsRoot, "data", "ISOs"), 0o755)
	evBuf, evCT := buildUploadReq("/api/pxe/upload", "/data/ISOs", evilName, []byte("iso"))
	rrEv := httptest.NewRecorder()
	reqEv := httptest.NewRequest("POST", "/api/pxe/upload", evBuf)
	reqEv.Header.Set("Content-Type", evCT)
	handlePXEISOUpload(rrEv, reqEv)
	if rrEv.Code != 400 {
		t.Fatalf("expected 400 uploading ISO with iPXE metachars, got %d", rrEv.Code)
	}
	mock = false
	fsRoot = filepath.Join(tmp, "root")

	// 3. Wimboot > 4 MiB rejected (no silent truncation)
	bigMZ := append([]byte("MZ"), bytes.Repeat([]byte{0x90}, (4<<20)+1024)...)
	bigBuf, bigCT := buildUploadReq("/api/pxe/wimboot/upload", "", "wimboot", bigMZ)
	rrBig := httptest.NewRecorder()
	reqBig := httptest.NewRequest("POST", "/api/pxe/wimboot/upload", bigBuf)
	reqBig.Header.Set("Content-Type", bigCT)
	handlePXEWimbootUpload(rrBig, reqBig)
	if rrBig.Code != 400 {
		t.Fatalf("expected 400 for oversized wimboot > 4MiB, got %d", rrBig.Code)
	}

	// 4. Background poll path includes /api/metrics/history
	if !isBackgroundPollPath("/api/metrics/history") {
		t.Fatal("expected /api/metrics/history to be a background poll path")
	}

	// 5. postPXEConfig fails closed without saving Enabled: true when dnsmasq missing
	pxeMu.Lock()
	_ = savePXEConfigLocked(PXEConfig{Enabled: false, ISODir: "/data/ISOs"})
	pxeMu.Unlock()
	if _, err := postPXEConfig(httptest.NewRequest("POST", "/api/pxe/config", strings.NewReader(`{"enabled":true,"isoDir":"/data/ISOs"}`))); err == nil {
		t.Fatal("expected postPXEConfig to fail when dnsmasq missing")
	}
	pxeMu.Lock()
	saved := loadPXEConfigLocked()
	pxeMu.Unlock()
	if saved.Enabled {
		t.Fatal("expected failed postPXEConfig not to persist Enabled=true")
	}
}

func TestDefaultUpdatesPolicyAutoSecurity(t *testing.T) {
	origData := dataDir
	dataDir = t.TempDir()
	aptMu.Lock()
	origLoaded, origCfg := aptCfgLoaded, aptCfg
	aptCfgLoaded = false
	aptCfg = UpdatesConfig{}
	cfg := loadUpdatesCfgLocked()
	aptCfgLoaded, aptCfg = origLoaded, origCfg
	aptMu.Unlock()
	dataDir = origData

	if cfg.Mode != "auto-security" {
		t.Fatalf("expected default Mode auto-security, got %q", cfg.Mode)
	}
	if cfg.Time != "04:00" {
		t.Fatalf("expected default Time 04:00, got %q", cfg.Time)
	}
	if !cfg.AutoCheck {
		t.Fatal("expected AutoCheck true for auto-security")
	}
	if cfg.NotifyEmail {
		t.Fatal("expected NotifyEmail false by default")
	}
}
