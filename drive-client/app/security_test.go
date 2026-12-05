package main

import (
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
