package main

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func withTempPanelState(t *testing.T, useMock bool, fn func()) {
	t.Helper()
	prevData := dataDir
	prevMock := mock
	prevFS := fsRoot
	prevLoaded := sharesLoaded
	prevShares := shares

	tmp := t.TempDir()
	dataDir = tmp
	mock = useMock
	if useMock {
		fsRoot = filepath.Join(tmp, "mockroot")
		_ = os.MkdirAll(fsRoot, 0o755)
		mockInit()
	} else {
		fsRoot = "/"
	}
	sharesLoaded = false
	shares = nil

	t.Cleanup(func() {
		dataDir = prevData
		mock = prevMock
		fsRoot = prevFS
		sharesLoaded = prevLoaded
		shares = prevShares
	})
	fn()
}

func TestLoadSharesEmptyByDefault(t *testing.T) {
	withTempPanelState(t, false, func() {
		sharesMu.Lock()
		loadShares()
		got := append([]ShareFolder(nil), shares...)
		sharesMu.Unlock()
		if len(got) != 0 {
			t.Fatalf("expected 0 default shares when shares.json is missing, got %+v", got)
		}
	})
}

func TestNextPartitionName(t *testing.T) {
	if got := nextPartitionName("sda", 3); got != "sda3" {
		t.Fatalf("want sda3, got %s", got)
	}
	if got := nextPartitionName("nvme0n1", 3); got != "nvme0n1p3" {
		t.Fatalf("want nvme0n1p3, got %s", got)
	}
}

func TestExternalPortsAndHomeIOPS(t *testing.T) {
	withTempPanelState(t, true, func() {
		ports := externalPortsSummary()
		if len(ports) != 4 {
			t.Fatalf("expected 4 RN104 external port slots in mock mode, got %d", len(ports))
		}
		res, err := getHome(httptest.NewRequest("GET", "/api/home", nil))
		if err != nil {
			t.Fatalf("getHome error: %v", err)
		}
		m, ok := res.(H)
		if !ok {
			t.Fatalf("expected H response")
		}
		if iv, _ := m["sampleIntervalSec"].(int); iv != 2 {
			t.Fatalf("expected sampleIntervalSec=2, got %v", m["sampleIntervalSec"])
		}
		ds, ok := m["diskSeries"].(map[string]H)
		if !ok || ds["all"] == nil {
			t.Fatalf("missing diskSeries.all in getHome")
		}
		if _, ok := ds["all"]["readIops"]; !ok {
			t.Fatalf("missing readIops in diskSeries.all")
		}
		if _, ok := ds["all"]["writeIops"]; !ok {
			t.Fatalf("missing writeIops in diskSeries.all")
		}
	})
}
