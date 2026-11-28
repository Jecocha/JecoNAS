package main

import (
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
		"NUL.txt",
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
	if _, err := normalizeServerURL("http://192.168.2.230"); err == nil {
		t.Fatalf("cleartext http:// must be rejected")
	}
	u, err := normalizeServerURL("https://192.168.2.230/")
	if err != nil || u != "https://192.168.2.230" {
		t.Fatalf("expected clean https URL, got %q err=%v", u, err)
	}
	if !matchesExclude("sub/video.MKV", []string{"*.mkv", ".tmp"}) {
		t.Fatalf("expected *.mkv to match video.MKV")
	}
	if matchesExclude("sub/doc.pdf", []string{"*.mkv", ".tmp"}) {
		t.Fatalf("doc.pdf should not be excluded")
	}
}
