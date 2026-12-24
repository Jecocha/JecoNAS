package finderlib

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestNormalizeMACAndMagicPacket(t *testing.T) {
	norm, mac, err := NormalizeMAC("AA-BB-CC-11-22-33")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if norm != "aa:bb:cc:11:22:33" {
		t.Fatalf("expected aa:bb:cc:11:22:33, got %s", norm)
	}
	pkt := BuildMagicPacket(mac)
	if len(pkt) != 102 {
		t.Fatalf("expected 102 bytes, got %d", len(pkt))
	}
	if !bytes.Equal(pkt[:6], []byte{0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF}) {
		t.Fatalf("magic packet header invalid")
	}
	for i := 0; i < 16; i++ {
		off := 6 + i*6
		if !bytes.Equal(pkt[off:off+6], mac[:]) {
			t.Fatalf("repetition %d mismatch", i)
		}
	}
	for _, bad := range []string{"", "00:00:00:00:00:00", "ff:ff:ff:ff:ff:ff", "01:00:5e:00:00:01", "aa:bb-cc:dd:ee:ff", "not-a-mac", "aa:bb:cc:dd:ee"} {
		if _, _, err := NormalizeMAC(bad); err == nil {
			t.Fatalf("expected error for %q", bad)
		}
	}
}

func TestLatestGitHubVersionForce(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"tag_name":   "v2.1.0",
			"draft":      false,
			"prerelease": false,
		})
	}))
	defer srv.Close()

	oldURL := ghLatestURL
	ghLatestURL = srv.URL
	defer func() {
		ghLatestURL = oldURL
		ghLatestMu.Lock()
		ghLatestTag = ""
		ghLatestChecked = time.Time{}
		ghLatestMu.Unlock()
	}()

	ghLatestMu.Lock()
	ghLatestTag = "2.0.0"
	ghLatestChecked = time.Now()
	ghLatestMu.Unlock()

	if v := LatestGitHubVersionForce(true); v != "2.1.0" {
		t.Fatalf("expected 2.1.0 on force refresh, got %q", v)
	}
	if hits.Load() != 1 {
		t.Fatalf("expected 1 HTTP hit, got %d", hits.Load())
	}
	// Cached call should not hit server again
	if v := LatestGitHubVersionForce(false); v != "2.1.0" {
		t.Fatalf("expected cached 2.1.0, got %q", v)
	}
	if hits.Load() != 1 {
		t.Fatalf("expected cache reuse (1 hit), got %d", hits.Load())
	}
	// Force call must bypass cache
	if v := LatestGitHubVersionForce(true); v != "2.1.0" {
		t.Fatalf("expected 2.1.0 on second force refresh, got %q", v)
	}
	if hits.Load() != 2 {
		t.Fatalf("expected 2 HTTP hits after force, got %d", hits.Load())
	}
}
