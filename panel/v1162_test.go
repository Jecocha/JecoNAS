package main

import (
	"errors"
	"testing"
)

func TestIsDiskInStandbyCachingBehavior(t *testing.T) {
	origFn := standbyProbeFn
	defer func() {
		standbyProbeFn = origFn
		standbyProbeMu.Lock()
		standbyProbeMap = map[string]standbyCacheEntry{}
		standbyProbeMu.Unlock()
	}()

	standbyProbeMu.Lock()
	standbyProbeMap = map[string]standbyCacheEntry{}
	standbyProbeMu.Unlock()

	calls := 0
	state := "drive state is:  active/idle"
	standbyProbeFn = func(dev string) string {
		calls++
		return state
	}

	if isDiskInStandby("sdd") {
		t.Fatalf("expected active/idle not to be standby")
	}
	if isDiskInStandby("sdd") {
		t.Fatalf("expected active/idle not to be standby on second call")
	}
	if calls != 2 {
		t.Fatalf("standby=false must not be cached: got %d probes, want 2", calls)
	}

	// Transition immediately to standby: must be noticed on very next probe
	state = "drive state is:  standby"
	if !isDiskInStandby("sdd") {
		t.Fatalf("expected standby=true immediately after spindown")
	}
	if calls != 3 {
		t.Fatalf("expected probe #3 on transition, got %d", calls)
	}

	// Subsequent call within 30s uses cached standby=true without calling hdparm again
	if !isDiskInStandby("sdd") {
		t.Fatalf("expected cached standby=true")
	}
	if calls != 3 {
		t.Fatalf("standby=true should be cached: got %d probes, want 3", calls)
	}
}

func TestIsBalanceNotRunningErr(t *testing.T) {
	cases := []struct {
		out  string
		err  error
		want bool
	}{
		{"", nil, false},
		{"ERROR: balance cancel on '/vol1' failed: Not in progress", errors.New("exit status 2"), true},
		{"No balance found on '/vol1'", errors.New("exit status 1"), true},
		{"some output", errors.New("exit status 2"), true},
		{"permission denied", errors.New("exit status 1"), false},
	}
	for _, tc := range cases {
		if got := isBalanceNotRunningErr(tc.out, tc.err); got != tc.want {
			t.Fatalf("isBalanceNotRunningErr(%q, %v) = %v, want %v", tc.out, tc.err, got, tc.want)
		}
	}
}
