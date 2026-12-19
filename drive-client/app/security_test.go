package main

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSafeLocalSyncPathSecurity(t *testing.T) {
	root := t.TempDir()
	bad := []string{
		"",
		".",
		"..",
		"../../Startup/malware.bat",
		"/etc/passwd",
		"sub\\..\\..\\evil.exe",
		"C:evil.txt",
		"a\x00b.txt",
		"CON",
		"CON .txt",
		"NUL.txt",
		"NUL .",
		"docs/COM1",
		"docs/LPT9.log",
	}
	for _, b := range bad {
		if _, _, err := safeLocalSyncPath(root, b); err == nil {
			t.Fatalf("safeLocalSyncPath unexpectedly allowed %q", b)
		}
	}
	full, rel, err := safeLocalSyncPath(root, "fotos/2026/verano.jpg")
	if err != nil {
		t.Fatalf("valid path rejected: %v", err)
	}
	if rel != "fotos/2026/verano.jpg" || !strings.HasPrefix(full, filepath.Clean(root)) {
		t.Fatalf("unexpected path: %s (%s)", full, rel)
	}
}

func TestNormalizeServerURLAndExcludes(t *testing.T) {
	if _, err := normalizeServerURL("http://192.168.1.50"); err == nil {
		t.Fatalf("cleartext http:// must be rejected")
	}
	u, err := normalizeServerURL("https://192.168.1.50/")
	if err != nil || u != "https://192.168.1.50" {
		t.Fatalf("expected clean https URL, got %q err=%v", u, err)
	}
	if !matchesExclude("sub/video.MKV", []string{"*.mkv", ".tmp"}) {
		t.Fatalf("expected *.mkv to match video.MKV")
	}
	if matchesExclude("sub/doc.pdf", []string{"*.mkv", ".tmp"}) {
		t.Fatalf("doc.pdf should not be excluded")
	}
}

func TestMigrateLegacyConfigDir(t *testing.T) {
	base := t.TempDir()
	oldDir := filepath.Join(base, "JecoBackUpDrive")
	newDir := filepath.Join(base, "JecoNASSync")
	if err := os.MkdirAll(oldDir, 0o700); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(oldDir, "config.json"), []byte(`{"serverUrl":"https://nas.local"}`), 0o600)
	_ = os.WriteFile(filepath.Join(oldDir, "state.json"), []byte(`{"pairs":{}}`), 0o600)
	_ = os.MkdirAll(newDir, 0o700)

	migrateLegacyConfigDir(base, newDir)
	got, err := os.ReadFile(filepath.Join(newDir, "config.json"))
	if err != nil || !strings.Contains(string(got), "nas.local") {
		t.Fatalf("expected migrated config.json, got err=%v body=%s", err, string(got))
	}
	if _, err := os.Stat(filepath.Join(newDir, "state.json")); err != nil {
		t.Fatalf("expected migrated state.json: %v", err)
	}
}

func TestIsNewerVersionSemVer(t *testing.T) {
	if !isNewerVersion("1.15.0", "1.14.1") {
		t.Fatal("1.15.0 should be newer than 1.14.1")
	}
	if !isNewerVersion("v2.0.0+amd64", "1.15.0") {
		t.Fatal("v2.0.0+amd64 should be newer than 1.15.0")
	}
	if isNewerVersion("1.15.0", "1.15.0") {
		t.Fatal("equal versions should not trigger update")
	}
	if isNewerVersion("1.14.1", "1.15.0") {
		t.Fatal("older version should not trigger update")
	}
	if isNewerVersion("invalid", "1.15.0") {
		t.Fatal("invalid remote version must fail closed")
	}
}

func TestDownloadFileRejectsCorruptSHA256(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("corrupt-payload-bytes"))
	}))
	defer srv.Close()

	badWant := sha256.Sum256([]byte("expected-different-content"))
	dst := filepath.Join(t.TempDir(), "file.bin")
	err := downloadFile(srv.Client(), srv.URL, "jn_testtoken", "fld_1", "file.bin", dst, FileMeta{
		SHA256: hex.EncodeToString(badWant[:]),
	})
	if err == nil || !strings.Contains(err.Error(), "SHA-256") {
		t.Fatalf("expected SHA-256 mismatch error, got %v", err)
	}
	if _, statErr := os.Stat(dst); !os.IsNotExist(statErr) {
		t.Fatal("corrupt download must not remain at destination path")
	}

	goodSum := sha256.Sum256([]byte("corrupt-payload-bytes"))
	if err := downloadFile(srv.Client(), srv.URL, "jn_testtoken", "fld_1", "file.bin", dst, FileMeta{
		SHA256: hex.EncodeToString(goodSum[:]),
	}); err != nil {
		t.Fatalf("valid SHA-256 download failed: %v", err)
	}

	// Empty SHA-256 must fail closed
	dst2 := filepath.Join(t.TempDir(), "empty-sha.bin")
	if err := downloadFile(srv.Client(), srv.URL, "jn_testtoken", "fld_1", "empty-sha.bin", dst2, FileMeta{}); err == nil {
		t.Fatal("expected downloadFile to reject empty remote SHA-256")
	}
}

func TestMakeHTTPClientFailClosedWithoutFingerprint(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("server must not receive request or Bearer token when fingerprint is empty")
		w.WriteHeader(200)
	}))
	defer srv.Close()

	if _, _, _, err := apiInfo(srv.URL, "jn_secret", ""); err == nil {
		t.Fatal("apiInfo must fail closed when fingerprint is empty")
	}
	hc, _, closeIdle := makeHTTPClient("")
	defer closeIdle()
	req, _ := http.NewRequest("GET", srv.URL, nil)
	req.Header.Set("Authorization", "Bearer jn_secret")
	if _, err := hc.Do(req); err == nil {
		t.Fatal("makeHTTPClient with empty fingerprint must refuse TLS handshake")
	}
	// TLS-only probe succeeds without sending Authorization header
	fp, err := probeTLSFingerprint(srv.URL)
	if err != nil || len(strings.Split(fp, ":")) != 32 {
		t.Fatalf("probeTLSFingerprint failed: fp=%q err=%v", fp, err)
	}
}

func TestCleanupStaleUpdaterDirs(t *testing.T) {
	appDir := t.TempDir()
	tempDir := t.TempDir()
	legacy := filepath.Join(appDir, "JecoNAS-Sync-Setup-update.exe")
	_ = os.WriteFile(legacy, []byte("old"), 0o600)
	updDir := filepath.Join(tempDir, "jeconas-upd-12345")
	_ = os.MkdirAll(updDir, 0o700)
	_ = os.WriteFile(filepath.Join(updDir, "JecoNAS-Sync-Setup-update.exe"), []byte("new"), 0o600)
	otherDir := filepath.Join(tempDir, "keep-me")
	_ = os.MkdirAll(otherDir, 0o700)

	cleanupStaleUpdaterDirs(appDir, tempDir)
	if _, err := os.Stat(legacy); !os.IsNotExist(err) {
		t.Fatal("legacy updater exe should be removed")
	}
	if _, err := os.Stat(updDir); !os.IsNotExist(err) {
		t.Fatal("jeconas-upd-* dir should be removed")
	}
	if _, err := os.Stat(otherDir); err != nil {
		t.Fatalf("unrelated temp dir should remain: %v", err)
	}
}
