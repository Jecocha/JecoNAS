package main

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDriveSyncInfoClientMetaAndAuth(t *testing.T) {
	origData := dataDir
	origMock := mock
	origVer := Version
	dataDir = t.TempDir()
	mock = true
	Version = "1.15.0"
	defer func() {
		dataDir = origData
		mock = origMock
		Version = origVer
	}()

	tok := "jb_test_client_update_token_123456"
	driveMu.Lock()
	_ = saveDriveConfigLocked(DriveConfig{
		Enabled: true,
		Devices: []DriveDevice{{ID: "d1", Name: "PC-Win", TokenHash: sha256Hex(tok)}},
	})
	driveMu.Unlock()

	// Unauthenticated download must be rejected
	reqUnauth := httptest.NewRequest("GET", "/api/drive/sync/client", nil)
	rrUnauth := httptest.NewRecorder()
	handleDriveSyncClient(rrUnauth, reqUnauth)
	if rrUnauth.Code != 401 {
		t.Fatalf("expected 401 without token, got %d", rrUnauth.Code)
	}

	// Authenticated /info includes clientVersion and clientSha256 key
	reqInfo := httptest.NewRequest("GET", "/api/drive/sync/info", nil)
	reqInfo.Header.Set("Authorization", "Bearer "+tok)
	rrInfo := httptest.NewRecorder()
	handleDriveSyncInfo(rrInfo, reqInfo)
	if rrInfo.Code != 200 {
		t.Fatalf("expected 200 for /info, got %d (%s)", rrInfo.Code, rrInfo.Body.String())
	}
	var info map[string]any
	if err := json.Unmarshal(rrInfo.Body.Bytes(), &info); err != nil {
		t.Fatalf("decode info: %v", err)
	}
	if info["clientVersion"] != "1.15.0" {
		t.Fatalf("expected clientVersion 1.15.0, got %#v", info["clientVersion"])
	}
	if _, ok := info["clientSha256"]; !ok {
		t.Fatalf("expected clientSha256 field in /info")
	}

	// Authenticated download serves Windows installer
	reqDL := httptest.NewRequest("GET", "/api/drive/sync/client", nil)
	reqDL.Header.Set("Authorization", "Bearer "+tok)
	rrDL := httptest.NewRecorder()
	handleDriveSyncClient(rrDL, reqDL)
	if rrDL.Code != 200 || !strings.Contains(rrDL.Body.String(), "MZ-mock") {
		t.Fatalf("expected 200 mock exe body, got %d body=%q", rrDL.Code, rrDL.Body.String())
	}
}

func TestPXEValidationAndIPXEMenu(t *testing.T) {
	origData := dataDir
	origFS := fsRoot
	origMock := mock
	tmp := t.TempDir()
	dataDir = filepath.Join(tmp, "data")
	fsRoot = filepath.Join(tmp, "root")
	mock = false
	defer func() {
		dataDir = origData
		fsRoot = origFS
		mock = origMock
	}()

	isoDir := filepath.Join(fsRoot, "data", "ISOs")
	_ = os.MkdirAll(isoDir, 0o755)
	_ = os.WriteFile(filepath.Join(isoDir, "debian-netinst.iso"), []byte("iso-data"), 0o644)
	_ = os.WriteFile(filepath.Join(isoDir, "notes.txt"), []byte("ignore"), 0o644)
	_ = os.Symlink("/etc/passwd", filepath.Join(isoDir, "evil.iso"))

	if _, err := validatePXEConfig(PXEConfig{Enabled: true, ISODir: "/etc"}); err == nil {
		t.Fatal("expected /etc ISODir to be rejected")
	}
	if _, err := validatePXEConfig(PXEConfig{Enabled: true, ISODir: "/data/../etc"}); err == nil {
		t.Fatal("expected traversal ISODir to be rejected")
	}
	if _, err := validatePXEConfig(PXEConfig{Enabled: true, ISODir: "/data/ISOs", WinSMBShare: "share;rm -rf"}); err == nil {
		t.Fatal("expected shell metachar WinSMBShare to be rejected")
	}

	cfg, err := validatePXEConfig(PXEConfig{
		Enabled:     true,
		Iface:       "eth0",
		ISODir:      "/data/ISOs",
		WinSMBShare: "ISOs/Windows",
	})
	if err != nil {
		t.Fatalf("valid PXE config rejected: %v", err)
	}
	pxeMu.Lock()
	_ = savePXEConfigLocked(cfg)
	pxeMu.Unlock()

	dm := renderPXEDnsmasqConf("192.0.2.10", cfg)
	if !strings.Contains(dm, "port=0") || !strings.Contains(dm, "dhcp-range=192.0.2.10,proxy") {
		t.Fatalf("unexpected dnsmasq proxy-DHCP config:\n%s", dm)
	}

	isos := listPXEISOs(cfg.ISODir)
	if len(isos) != 1 || isos[0].Name != "debian-netinst.iso" {
		t.Fatalf("expected only debian-netinst.iso (no txt/symlink), got %#v", isos)
	}
	menu := renderIPXEMenu("192.0.2.10", isos, cfg)
	if !strings.Contains(menu, "#!ipxe") || !strings.Contains(menu, "/pxe/iso/debian-netinst.iso") {
		t.Fatalf("unexpected iPXE menu:\n%s", menu)
	}

	// ISO download rejects traversal and symlink
	for _, path := range []string{"/pxe/iso/../etc/passwd.iso", "/pxe/iso/evil.iso", "/pxe/iso/notes.txt"} {
		rr := httptest.NewRecorder()
		handlePXEISODownload(rr, httptest.NewRequest("GET", path, nil))
		if rr.Code != 404 {
			t.Fatalf("expected 404 for %q, got %d", path, rr.Code)
		}
	}
	rrOK := httptest.NewRecorder()
	handlePXEISODownload(rrOK, httptest.NewRequest("GET", "/pxe/iso/debian-netinst.iso", nil))
	if rrOK.Code != 200 || rrOK.Body.String() != "iso-data" {
		t.Fatalf("expected 200 iso-data, got %d %q", rrOK.Code, rrOK.Body.String())
	}
}
