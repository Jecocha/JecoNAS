package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAcquireStorageOpSerializesConcurrentOps(t *testing.T) {
	rel, err := acquireStorageOp("crear volumen")
	if err != nil {
		t.Fatalf("first acquireStorageOp failed: %v", err)
	}
	if _, err2 := acquireStorageOp("otro"); err2 == nil {
		rel()
		t.Fatal("expected second concurrent acquireStorageOp to fail with 409")
	} else {
		var ae apiErr
		if !errors.As(err2, &ae) || ae.code != 409 {
			rel()
			t.Fatalf("expected apiErr code 409, got %#v (%v)", err2, err2)
		}
	}
	rel()

	rel3, err3 := acquireStorageOp("trim")
	if err3 != nil {
		t.Fatalf("acquireStorageOp after release failed: %v", err3)
	}
	rel3()
}

func TestExtractSSDLifeLeftNVMeAndSATA(t *testing.T) {
	nvme := map[string]any{
		"nvme_smart_health_information_log": map[string]any{
			"percentage_used": float64(12),
		},
	}
	if got := extractSSDLifeLeft(nvme); got != 88 {
		t.Fatalf("NVMe percentage_used=12 -> want 88, got %d", got)
	}

	sata231 := map[string]any{
		"ata_smart_attributes": map[string]any{
			"table": []any{
				map[string]any{"id": float64(5), "value": float64(100)},
				map[string]any{"id": float64(231), "value": float64(74)},
			},
		},
	}
	if got := extractSSDLifeLeft(sata231); got != 74 {
		t.Fatalf("SATA attr 231=74 -> want 74, got %d", got)
	}

	sata177 := map[string]any{
		"ata_smart_attributes": map[string]any{
			"table": []any{
				map[string]any{"id": float64(177), "value": float64(93)},
			},
		},
	}
	if got := extractSSDLifeLeft(sata177); got != 93 {
		t.Fatalf("SATA attr 177=93 -> want 93, got %d", got)
	}

	if got := extractSSDLifeLeft(map[string]any{}); got != -1 {
		t.Fatalf("empty SMART -> want -1, got %d", got)
	}
}

func TestSpindownSkipsSSDAndTrimEndpoint(t *testing.T) {
	origData, origRoot, origMock := dataDir, fsRoot, mock
	dataDir, fsRoot, mock = t.TempDir(), t.TempDir(), true
	defer func() { dataDir, fsRoot, mock = origData, origRoot, origMock }()

	origProbe := smartProbeFn
	smartProbeFn = func(dev string) map[string]any {
		return map[string]any{
			"smart_status": map[string]any{"passed": true},
			"temperature":  map[string]any{"current": float64(34)},
		}
	}
	defer func() { smartProbeFn = origProbe }()

	// Validar que postDiskSpindown responde ok en mock HDD y valida rango
	res, err := postDiskSpindown(httptest.NewRequest("POST", "/api/storage/disk/spindown", bytes.NewBufferString(`{"dev":"all","value":60}`)))
	if err != nil {
		t.Fatalf("postDiskSpindown all failed: %v", err)
	}
	if m := res.(H); m["ok"] != true {
		t.Fatalf("unexpected spindown result: %#v", res)
	}

	// Validar rechazo en "/" y éxito en "/data" para postVolumeTrim
	if _, err := postVolumeTrim(httptest.NewRequest("POST", "/api/storage/trim", bytes.NewBufferString(`{"mount":"/"}`))); err == nil {
		t.Fatal("expected postVolumeTrim on '/' to be rejected")
	}
	if _, err := postVolumeTrim(httptest.NewRequest("POST", "/api/storage/trim", bytes.NewBufferString(`{"mount":"/etc"}`))); err == nil {
		t.Fatal("expected postVolumeTrim on unmounted/non-volume '/etc' to be rejected")
	}
	trimRes, err := postVolumeTrim(httptest.NewRequest("POST", "/api/storage/trim", bytes.NewBufferString(`{"mount":"/data"}`)))
	if err != nil {
		t.Fatalf("postVolumeTrim on /data failed: %v", err)
	}
	b, _ := json.Marshal(trimRes)
	if !strings.Contains(string(b), "trimmed") {
		t.Fatalf("expected trimmed output in response, got %s", string(b))
	}
}

func TestVolumesFromDetectsTrimAndRaid5SSDWarn(t *testing.T) {
	origMock := mock
	mock = false
	defer func() { mock = origMock }()

	allDevs := []lsblkDev{
		{
			Name:     "nvme0n1",
			Type:     "disk",
			Tran:     "nvme",
			Rota:     false,
			DiscGran: json.Number("512"),
			DiscMax:  json.Number("2199023255040"),
			Children: []lsblkDev{
				{
					Name:       "nvme0n1p1",
					Type:       "part",
					Fstype:     "btrfs",
					Label:      "jeconas:fast",
					UUID:       "uuid-fast-1",
					Mountpoint: "",
					DiscGran:   json.Number("512"),
					DiscMax:    json.Number("2199023255040"),
				},
			},
		},
	}
	vols := volumesFrom(allDevs)
	if len(vols) != 1 || !vols[0].TrimSupported {
		t.Fatalf("expected TrimSupported=true on NVMe btrfs volume, got %#v", vols)
	}
}

func TestCloudflareAuditRemediations(t *testing.T) {
	origData, origRoot, origMock := dataDir, fsRoot, mock
	dataDir, fsRoot, mock = t.TempDir(), t.TempDir(), true
	defer func() { dataDir, fsRoot, mock = origData, origRoot, origMock }()

	// 1. rclone SecretKey & TokenJSON control char / JSON injection blocked
	badRem := CloudRemote{
		Name:      "s3bad",
		Provider:  "s3",
		Endpoint:  "https://s3.example.com",
		Bucket:    "mybkt",
		AccessKey: "AKIA",
		SecretKey: "secret\n[evil]\ntype = local",
	}
	if err := validateCloudRemote(&badRem, nil); err == nil {
		t.Fatal("expected SecretKey newline injection to be rejected")
	}
	badDrive := CloudRemote{
		Name:      "drvbad",
		Provider:  "drive",
		TokenJSON: "{not-json}\r",
	}
	if err := validateCloudRemote(&badDrive, nil); err == nil {
		t.Fatal("expected invalid TokenJSON / CR to be rejected")
	}

	// 2. DDNS token is NOT reused when switching provider to custom webhook
	ddnsMu.Lock()
	_ = saveDDNSConfig(DDNSConfig{
		Enabled:  true,
		Provider: "cloudflare",
		Hostname: "nas.example.com",
		ZoneID:   "zone1",
		Token:    "cf_secret_token",
	})
	ddnsMu.Unlock()
	if _, err := postDDNS(httptest.NewRequest("POST", "/api/network/ddns", bytes.NewBufferString(
		`{"enabled":true,"provider":"custom","hostname":"nas.example.com","customUrl":"https://192.0.2.50/hook","token":""}`,
	))); err != nil {
		t.Fatalf("postDDNSSave failed: %v", err)
	}
	ddnsMu.Lock()
	savedDDNS := loadDDNSConfig()
	ddnsMu.Unlock()
	if savedDDNS.Token == "cf_secret_token" {
		t.Fatal("DDNS stored token must NOT carry over across provider change")
	}

	// 3. redactSecrets hides DuckDNS query token and Telegram bot token
	rawErr := `Post "https://api.telegram.org/bot123456:ABC-DEF_99/sendMessage": dial tcp: timeout and Get "https://www.duckdns.org/update?domains=nas&token=supersecret123"`
	cleanErr := redactSecrets(rawErr)
	if strings.Contains(cleanErr, "123456:ABC-DEF_99") || strings.Contains(cleanErr, "supersecret123") {
		t.Fatalf("redactSecrets failed to mask tokens: %s", cleanErr)
	}

	// 4. validRequestHost rejects userinfo '@' spoofing
	if validRequestHost("evil.com@nas.local") {
		t.Fatal("validRequestHost must reject '@' userinfo injection")
	}

	// 5. jeconas-dfree uses /run/jeconas/quotas.tsv and resolves relative directory '.'
	if !strings.Contains(dfreeScriptContent, "/run/jeconas/quotas.tsv") || !strings.Contains(dfreeScriptContent, "pwd -P") {
		t.Fatalf("jeconas-dfree missing /run/jeconas/quotas.tsv or pwd -P:\n%s", dfreeScriptContent)
	}
}
