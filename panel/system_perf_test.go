package main

import (
	"testing"
	"time"
)

func TestParseSystemdShowOutput(t *testing.T) {
	sample := "Id=airdcppd.service\nActiveState=active\nUnitFileState=enabled\nMemoryCurrent=52428800\n\n" +
		"Id=smbd.service\nActiveState=inactive\nUnitFileState=disabled\nMemoryCurrent=[not set]\n"

	got := parseSystemdShowOutput(sample)
	if len(got) < 4 {
		t.Fatalf("esperaba entradas por Id y nombre corto, got %d", len(got))
	}
	air, ok := got["airdcppd.service"]
	if !ok || air.ActiveState != "active" || air.UnitFileState != "enabled" || !air.HasMemory || air.MemoryCurrent != 52428800 {
		t.Fatalf("airdcppd parseado inesperado: %+v", air)
	}
	smb := got["smbd"]
	if smb.ActiveState != "inactive" || smb.HasMemory {
		t.Fatalf("smbd parseado inesperado: %+v", smb)
	}
}

func TestHomeCacheHitAndInvalidate(t *testing.T) {
	origBuilder := homeAppsBuilderFn
	defer func() {
		homeAppsBuilderFn = origBuilder
		invalidateHomeCache()
	}()

	calls := 0
	homeAppsBuilderFn = func() []H {
		calls++
		return []H{{"id": "smb", "calls": calls}}
	}
	invalidateHomeCache()

	r1 := getHomeAppsSummaryCached()
	r2 := getHomeAppsSummaryCached()
	if calls != 1 || r1[0]["calls"] != 1 || r2[0]["calls"] != 1 {
		t.Fatalf("homeCache debería reusar primera llamada (calls=%d, r1=%v, r2=%v)", calls, r1, r2)
	}

	invalidateHomeCache()
	r3 := getHomeAppsSummaryCached()
	if calls != 2 || r3[0]["calls"] != 2 {
		t.Fatalf("invalidateHomeCache debería forzar recálculo (calls=%d, r3=%v)", calls, r3)
	}
}

func TestSmartCacheStaleWhileRevalidate(t *testing.T) {
	origFn := smartProbeFn
	defer func() {
		smartProbeFn = origFn
		smartCache.Lock()
		smartCache.m = map[string]smartRes{}
		smartCache.refreshing = map[string]bool{}
		smartCache.Unlock()
	}()

	done := make(chan struct{}, 1)
	probes := 0
	smartProbeFn = func(dev string) map[string]any {
		probes++
		select {
		case done <- struct{}{}:
		default:
		}
		return map[string]any{"temp": 36.0}
	}

	smartCache.Lock()
	smartCache.m["sdtest"] = smartRes{
		at:  time.Now().Add(-(smartCacheTTL + 5*time.Second)),
		raw: map[string]any{"temp": 34.0},
	}
	smartCache.refreshing = map[string]bool{}
	smartCache.Unlock()

	got := smart("sdtest", false)
	if got["temp"] != 34.0 {
		t.Fatalf("debía devolver valor previo inmediato sin bloquear (got=%v)", got)
	}
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatalf("no se lanzó refresco asíncrono en segundo plano")
	}
	if probes != 1 {
		t.Fatalf("esperaba 1 probe asíncrono, got %d", probes)
	}
}

func TestParseServicesShowOutput(t *testing.T) {
	sample := "Id=smbd.service\nLoadState=loaded\nActiveState=active\nSubState=running\nDescription=Samba SMB Daemon\nUnitFileState=enabled\n\n" +
		"Id=nfs-server.service\nLoadState=loaded\nActiveState=inactive\nSubState=dead\nDescription=NFS server\nUnitFileState=disabled\n"

	got := parseServicesShowOutput(sample)
	smb, ok := got["smbd"]
	if !ok || smb.ActiveState != "active" || !smb.Enabled || smb.Description != "Samba SMB Daemon" {
		t.Fatalf("smbd parseado inesperado: %+v", smb)
	}
	nfs, ok := got["nfs-server.service"]
	if !ok || nfs.ActiveState != "inactive" || nfs.Enabled {
		t.Fatalf("nfs parseado inesperado: %+v", nfs)
	}
}
