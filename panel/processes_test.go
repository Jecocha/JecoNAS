package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestParseProcStatLineWithSpacesAndParens(t *testing.T) {
	line := "1234 (kworker/0:1 (events_freezable)) S 2 0 0 0 -1 69238880 0 0 0 0 125 45 0 0 20 0 1 0 123 0 0"
	comm, state, ut, st, ok := parseProcStatLine(line)
	if !ok {
		t.Fatal("parseProcStatLine failed on parens in comm")
	}
	if comm != "kworker/0:1 (events_freezable)" || state != "S" || ut != 125 || st != 45 {
		t.Fatalf("unexpected parse result: comm=%q state=%q ut=%d st=%d", comm, state, ut, st)
	}
}

func TestGetProcessesMockAndLive(t *testing.T) {
	prevMock := mock
	mock = true
	t.Cleanup(func() { mock = prevMock })

	resCPU, err := getProcesses(httptest.NewRequest(http.MethodGet, "/api/processes?sort=cpu&limit=5", nil))
	if err != nil {
		t.Fatalf("getProcesses cpu mock failed: %v", err)
	}
	m := resCPU.(H)
	items := m["items"].([]ProcItem)
	if len(items) < 2 || items[0].CPUPct < items[1].CPUPct {
		t.Fatalf("expected CPU descending order, got %#v", items)
	}

	resMem, err := getProcesses(httptest.NewRequest(http.MethodGet, "/api/processes?sort=mem&limit=10", nil))
	if err != nil {
		t.Fatalf("getProcesses mem mock failed: %v", err)
	}
	mMem := resMem.(H)
	memItems := mMem["items"].([]ProcItem)
	if len(memItems) < 2 || memItems[0].RSSMB < memItems[1].RSSMB {
		t.Fatalf("expected RSS descending order, got %#v", memItems)
	}

	// Live /proc test on Linux host
	mock = false
	resLive, err := getProcesses(httptest.NewRequest(http.MethodGet, "/api/processes?sort=cpu&limit=20", nil))
	if err != nil {
		t.Fatalf("getProcesses live failed: %v", err)
	}
	mLive := resLive.(H)
	if total, _ := mLive["total"].(int); total <= 0 {
		t.Fatalf("expected >0 live processes from /proc, got %v", mLive["total"])
	}
}
