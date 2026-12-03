package finderlib

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestCleanBrowserAppSessions(t *testing.T) {
	profDir := t.TempDir()
	defDir := filepath.Join(profDir, "Default")
	sessDir := filepath.Join(defDir, "Sessions")
	if err := os.MkdirAll(sessDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sessDir, "Tabs_1"), []byte("tabs"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(defDir, "Last Tabs"), []byte("last"), 0o600); err != nil {
		t.Fatal(err)
	}
	prefPath := filepath.Join(defDir, "Preferences")
	initPref := `{"keep":true,"profile":{"exit_type":"Crashed"}}`
	if err := os.WriteFile(prefPath, []byte(initPref), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := CleanBrowserAppSessions(profDir); err != nil {
		t.Fatalf("CleanBrowserAppSessions failed: %v", err)
	}
	if _, err := os.Stat(sessDir); !os.IsNotExist(err) {
		t.Fatalf("expected Sessions dir removed, stat err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(defDir, "Last Tabs")); !os.IsNotExist(err) {
		t.Fatalf("expected Last Tabs removed, stat err=%v", err)
	}
	raw, err := os.ReadFile(prefPath)
	if err != nil {
		t.Fatalf("read Preferences: %v", err)
	}
	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("parse Preferences: %v", err)
	}
	if got["keep"] != true {
		t.Fatalf("expected custom preference preserved: %#v", got)
	}
	sess := got["session"].(map[string]any)
	if sess["restore_on_startup"] != float64(5) {
		t.Fatalf("expected restore_on_startup=5, got %#v", sess["restore_on_startup"])
	}
	prof := got["profile"].(map[string]any)
	if prof["exit_type"] != "Normal" || prof["exited_cleanly"] != true {
		t.Fatalf("unexpected profile map: %#v", prof)
	}
	bgm := got["background_mode"].(map[string]any)
	if bgm["enabled"] != false {
		t.Fatalf("expected background_mode.enabled=false, got %#v", bgm["enabled"])
	}
}

func TestValidatePrivatePanelURL(t *testing.T) {
	cases := []struct {
		in   string
		want string
		ok   bool
	}{
		{"https://192.168.1.50/", "https://192.168.1.50", true},
		{"http://10.0.0.5:8080", "http://10.0.0.5:8080", true},
		{"https://172.16.0.10:443", "https://172.16.0.10", true},
		{"javascript:alert(1)", "", false},
		{"https://8.8.8.8", "", false},
		{"https://example.com", "", false},
		{"file:///C:/Windows", "", false},
		{"https://192.168.1.50/evil?x=1", "", false},
		{"http://192.168.1.50:99999", "", false},
	}
	for _, tc := range cases {
		got, ok := ValidatePrivatePanelURL(tc.in)
		if ok != tc.ok || got != tc.want {
			t.Fatalf("ValidatePrivatePanelURL(%q) = (%q, %v), want (%q, %v)", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}
