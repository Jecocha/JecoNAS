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
	"time"
)

func TestV210LoginInfoHostnameAndNoLeak(t *testing.T) {
	oldMock, oldData, oldAuth := mock, dataDir, auth
	defer func() {
		mock, dataDir, auth = oldMock, oldData, oldAuth
	}()
	mock = true
	dataDir = t.TempDir()
	auth = authConf{User: "admin", MustChange: false, SetupDone: true}
	h := secHeadersMW(authMW(buildAppMux()))

	rec := doAuditReq(h, http.MethodGet, "/api/login-info", "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("bad json: %v", err)
	}
	if hn, ok := body["hostname"].(string); !ok || hn == "" {
		t.Fatalf("expected non-empty hostname, got %#v", body)
	}
	for _, forbidden := range []string{"user", "defaultUser", "defaultPass", "password", "version", "token", "secret"} {
		if _, exists := body[forbidden]; exists {
			t.Fatalf("login-info leaked forbidden field %q", forbidden)
		}
	}
}

func TestV210CustomWebhookSecretAntiExfiltrationAndHMAC(t *testing.T) {
	oldData := dataDir
	defer func() { dataDir = oldData }()
	dataDir = t.TempDir()

	cfg1 := AlertConfig{
		Enabled:        true,
		WebhookEnabled: true,
		WebhookURL:     "https://hooks.example.com/a",
		WebhookSecret:  "supersecret123",
	}
	prepped, err := validateAndPrepareAlertConfig(cfg1)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if err := saveAlertConfigInternal(prepped); err != nil {
		t.Fatalf("save failed: %v", err)
	}
	// Same URL with empty secret keeps existing secret
	sameURL := cfg1
	sameURL.WebhookSecret = ""
	preppedSame, err := validateAndPrepareAlertConfig(sameURL)
	if err != nil || preppedSame.WebhookSecret != "supersecret123" {
		t.Fatalf("expected secret retained on same URL, got %q err=%v", preppedSame.WebhookSecret, err)
	}
	// Changed URL with empty secret MUST NOT forward old secret (anti-exfiltration)
	newURL := cfg1
	newURL.WebhookURL = "https://other.example.com/b"
	newURL.WebhookSecret = ""
	preppedNew, err := validateAndPrepareAlertConfig(newURL)
	if err != nil || preppedNew.WebhookSecret != "" {
		t.Fatalf("expected secret cleared when URL changed, got %q err=%v", preppedNew.WebhookSecret, err)
	}
	// SSRF rejected
	ssrf := cfg1
	ssrf.WebhookURL = "https://127.0.0.1/hook"
	if _, err := validateAndPrepareAlertConfig(ssrf); err == nil {
		t.Fatalf("expected SSRF error for loopback webhook")
	}
	// HMAC signature format
	sig := signWebhookPayload([]byte(`{"hello":"world"}`), "k")
	if !strings.HasPrefix(sig, "sha256=") || len(sig) != 71 {
		t.Fatalf("unexpected HMAC signature: %q", sig)
	}
}

func TestV210ConfigBackupScheduleAndRetention(t *testing.T) {
	oldMock, oldData, oldRoot := mock, dataDir, fsRoot
	defer func() {
		mock, dataDir, fsRoot = oldMock, oldData, oldRoot
	}()
	mock = true
	tmp := t.TempDir()
	dataDir = filepath.Join(tmp, "etc")
	fsRoot = filepath.Join(tmp, "root")
	_ = os.MkdirAll(dataDir, 0o700)
	_ = os.MkdirAll(filepath.Join(fsRoot, "data"), 0o755)
	_ = os.WriteFile(filepath.Join(dataDir, "sample.json"), []byte(`{"ok":true}`), 0o600)

	sched := ConfigBackupSchedule{
		Enabled:   true,
		Freq:      "daily",
		Weekday:   0,
		Hour:      3,
		DestMount: "/data",
		Subdir:    ".jeconas-config-backups",
		Retention: 2,
	}
	_ = saveJSON("config_backup_schedule.json", sched)

	base := time.Date(2026, 12, 24, 3, 0, 0, 0, time.UTC)
	for i := 0; i < 3; i++ {
		if _, err := runConfigBackupNow(base.Add(time.Duration(i) * time.Minute)); err != nil {
			t.Fatalf("runConfigBackupNow %d failed: %v", i, err)
		}
	}
	files := listConfigBackupsFor(loadConfigBackupSchedule())
	if len(files) != 2 {
		t.Fatalf("expected retention to keep 2 files, got %d: %+v", len(files), files)
	}
	// Traversal rejection
	if _, err := validConfigBackupDest("/data", "../etc"); err == nil {
		t.Fatalf("expected subdir traversal rejected")
	}
	if _, err := validConfigBackupDest("/", ".backups"); err == nil {
		t.Fatalf("expected root mount rejected")
	}
}

func TestV210DockerArchGateAndSecurity(t *testing.T) {
	oldMock, oldData, oldOVR := mock, dataDir, dockerArchOVR
	defer func() {
		mock, dataDir, dockerArchOVR = oldMock, oldData, oldOVR
	}()
	mock = true
	dataDir = t.TempDir()

	// armhf MUST be rejected with HTTP 501
	dockerArchOVR = "arm"
	if isDockerSupported() {
		t.Fatalf("expected docker unsupported on arm")
	}
	_, err := getDockerStatus(httptest.NewRequest("GET", "/api/docker/status", nil))
	if ae, ok := err.(apiErr); !ok || ae.code != http.StatusNotImplemented {
		t.Fatalf("expected 501 on arm, got %#v", err)
	}

	// amd64 enabled
	dockerArchOVR = "amd64"
	if !isDockerSupported() {
		t.Fatalf("expected docker supported on amd64")
	}
	// Reject invalid stack names & traversal
	for _, bad := range []string{"../evil", "UPPER", "bad name", "-lead", "a/b"} {
		if _, err := dockerSafeStackDir(bad); err == nil {
			t.Fatalf("expected invalid stack name %q rejected", bad)
		}
	}
	// Reject invalid container IDs
	reqBad := httptest.NewRequest("POST", "/api/docker/container", bytes.NewBufferString(`{"id":"abc; rm -rf /","action":"stop"}`))
	if _, err := postDockerContainer(reqBad); err == nil {
		t.Fatalf("expected command injection container ID rejected")
	}
	// Verify Immich template uses matching DB_PASSWORD and POSTGRES_PASSWORD
	tpls := dockerTemplates("/data")
	var immichYAML string
	for _, tpl := range tpls {
		if tpl["id"] == "immich" {
			immichYAML = tpl["yaml"].(string)
		}
	}
	var dbPw, pgPw string
	for _, line := range strings.Split(immichYAML, "\n") {
		tr := strings.TrimSpace(line)
		if strings.HasPrefix(tr, "DB_PASSWORD:") {
			dbPw = strings.TrimSpace(strings.TrimPrefix(tr, "DB_PASSWORD:"))
		}
		if strings.HasPrefix(tr, "POSTGRES_PASSWORD:") {
			pgPw = strings.TrimSpace(strings.TrimPrefix(tr, "POSTGRES_PASSWORD:"))
		}
	}
	if dbPw == "" || dbPw != pgPw {
		t.Fatalf("immich DB_PASSWORD (%q) != POSTGRES_PASSWORD (%q)", dbPw, pgPw)
	}
	// Verify daemon.json generation rejects root
	if _, err := buildDockerDaemonJSON("/"); err == nil {
		t.Fatalf("expected / rejected for docker data-root")
	}
	dj, err := buildDockerDaemonJSON("/data")
	if err != nil || !strings.Contains(dj, "/data/.docker") {
		t.Fatalf("unexpected daemon.json: %q err=%v", dj, err)
	}
}

func TestV210PWAManifestServedUnauthenticated(t *testing.T) {
	oldMock, oldData := mock, dataDir
	defer func() { mock, dataDir = oldMock, oldData }()
	mock = true
	dataDir = t.TempDir()
	h := secHeadersMW(authMW(buildAppMux()))

	for _, p := range []string{"/manifest.json", "/icon-192.png", "/icon-512.png"} {
		rec := doAuditReq(h, http.MethodGet, p, "", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s returned %d (expected 200)", p, rec.Code)
		}
	}
}

func TestV210SecurityAuditRegressions(t *testing.T) {
	// 1. baseBlockName handles nvme, mmcblk, loop, nbd, sd
	cases := map[string]string{
		"nvme0n1p1": "nvme0n1",
		"mmcblk0p2": "mmcblk0",
		"sdb3":      "sdb",
		"loop0p1":   "loop0",
		"sda":       "sda",
	}
	for in, want := range cases {
		if got := baseBlockName(in); got != want {
			t.Fatalf("baseBlockName(%q) = %q, want %q", in, got, want)
		}
	}

	// 2. redactSecrets masks webhookSecret & webhookUrl
	raw := `{"webhookSecret":"s3cr3t","webhookUrl":"https://example.com/tok"}`
	red := redactSecrets(raw)
	if strings.Contains(red, "s3cr3t") || strings.Contains(red, "/tok") {
		t.Fatalf("redactSecrets failed to redact webhook fields: %s", red)
	}

	// 3. postAlertsTest rejects malformed JSON instead of firing saved config
	oldMock, oldData := mock, dataDir
	defer func() { mock, dataDir = oldMock, oldData }()
	mock = true
	dataDir = t.TempDir()
	req := httptest.NewRequest("POST", "/api/alerts/test", bytes.NewBufferString(`{bad json`))
	if _, err := postAlertsTest(req); err == nil {
		t.Fatalf("expected malformed JSON rejected by postAlertsTest")
	}

	// 4. Docker stack symlink rejection in postDockerStackSave
	oldOVR := dockerArchOVR
	defer func() { dockerArchOVR = oldOVR }()
	dockerArchOVR = "amd64"
	sdir, err := dockerSafeStackDir("symtest")
	if err != nil {
		t.Fatalf("dockerSafeStackDir failed: %v", err)
	}
	_ = os.MkdirAll(sdir, 0o700)
	target := filepath.Join(t.TempDir(), "evil.yml")
	_ = os.WriteFile(target, []byte("x"), 0o600)
	_ = os.Symlink(target, filepath.Join(sdir, "docker-compose.yml"))
	sreq := httptest.NewRequest("POST", "/api/docker/stack/save", bytes.NewBufferString(`{"name":"symtest","content":"services: {}"}`))
	if _, err := postDockerStackSave(sreq); err == nil {
		t.Fatalf("expected symlink docker-compose.yml rejected")
	}

	// 5. Config backup download rejects symlink via O_NOFOLLOW
	oldRoot := fsRoot
	defer func() { fsRoot = oldRoot }()
	fsRoot = filepath.Join(t.TempDir(), "root")
	_ = os.MkdirAll(filepath.Join(fsRoot, "data", ".jeconas-config-backups"), 0o700)
	_ = saveJSON("config_backup_schedule.json", ConfigBackupSchedule{
		Enabled: true, Freq: "daily", Hour: 3, DestMount: "/data", Subdir: ".jeconas-config-backups", Retention: 7,
	})
	secretFile := filepath.Join(t.TempDir(), "secret")
	_ = os.WriteFile(secretFile, []byte("TOPSECRET"), 0o600)
	_ = os.Symlink(secretFile, filepath.Join(fsRoot, "data", ".jeconas-config-backups", "jeconas-config-20261224-030000.tar.gz"))
	dlRec := httptest.NewRecorder()
	handleConfigBackupDownload(dlRec, httptest.NewRequest("GET", "/api/system/config-backup/download?file=jeconas-config-20261224-030000.tar.gz", nil))
	if dlRec.Code == http.StatusOK || strings.Contains(dlRec.Body.String(), "TOPSECRET") {
		t.Fatalf("O_NOFOLLOW failed: code=%d body=%q", dlRec.Code, dlRec.Body.String())
	}
}
