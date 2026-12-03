package finderlib

import (
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// ValidatePrivatePanelURL validates a local LAN JecoNAS panel URL (http/https on a private IPv4 host)
// with no credentials, path, query, or fragment, and returns its canonical URL.
func ValidatePrivatePanelURL(raw string) (string, bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return "", false
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", false
	}
	if u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return "", false
	}
	ip, ok := IsValidPrivateIPv4(u.Hostname())
	if !ok {
		return "", false
	}
	portStr := u.Port()
	if portStr == "" {
		return scheme + "://" + ip.String(), true
	}
	p, err := strconv.Atoi(portStr)
	if err != nil || p < 1 || p > 65535 {
		return "", false
	}
	if (scheme == "http" && p == 80) || (scheme == "https" && p == 443) {
		return scheme + "://" + ip.String(), true
	}
	return scheme + "://" + ip.String() + ":" + strconv.Itoa(p), true
}

func ensureSubMap(root map[string]any, key string) map[string]any {
	if existing, ok := root[key].(map[string]any); ok {
		return existing
	}
	m := map[string]any{}
	root[key] = m
	return m
}

// CleanBrowserAppSessions clears accumulated Edge/Chrome app-mode session tabs and resets Preferences
// so launching --app never reopens dozens of stale tabs.
func CleanBrowserAppSessions(profDir string) error {
	if strings.TrimSpace(profDir) == "" {
		return nil
	}
	defDir := filepath.Join(profDir, "Default")
	if err := os.MkdirAll(defDir, 0o700); err != nil {
		return err
	}
	for _, rel := range []string{
		"Sessions",
		"Session Storage",
		"Current Session",
		"Current Tabs",
		"Last Session",
		"Last Tabs",
	} {
		_ = os.RemoveAll(filepath.Join(defDir, rel))
	}
	prefPath := filepath.Join(defDir, "Preferences")
	prefs := map[string]any{}
	if raw, err := os.ReadFile(prefPath); err == nil {
		var parsed map[string]any
		if json.Unmarshal(raw, &parsed) == nil && parsed != nil {
			prefs = parsed
		}
	}
	ensureSubMap(prefs, "session")["restore_on_startup"] = 5
	profMap := ensureSubMap(prefs, "profile")
	profMap["exit_type"] = "Normal"
	profMap["exited_cleanly"] = true
	ensureSubMap(prefs, "background_mode")["enabled"] = false

	data, err := json.Marshal(prefs)
	if err != nil {
		return err
	}
	tmpPath := prefPath + ".tmp"
	if err := os.WriteFile(tmpPath, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmpPath, prefPath)
}
