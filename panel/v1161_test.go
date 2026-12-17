package main

import (
	"testing"
	"time"
)

func TestReloadLocalTimezone(t *testing.T) {
	orig := time.Local
	t.Cleanup(func() { time.Local = orig })

	if err := reloadLocalTimezone("Europe/Madrid"); err != nil {
		t.Fatalf("reloadLocalTimezone Europe/Madrid: %v", err)
	}
	if time.Local.String() != "Europe/Madrid" {
		t.Fatalf("esperado time.Local=Europe/Madrid, obtenido %s", time.Local.String())
	}
	if err := reloadLocalTimezone("Zona/Inexistente_123"); err == nil {
		t.Fatalf("se esperaba error con zona inexistente")
	}
}

func TestComputeAutoFanPWMAndConfig(t *testing.T) {
	if got := computeAutoFanPWM(32, 27); got != 70 {
		t.Fatalf("baja temp -> esperado PWM 70, obtenido %d", got)
	}
	if got := computeAutoFanPWM(40, 35); got != 110 {
		t.Fatalf("temp media -> esperado PWM 110, obtenido %d", got)
	}
	if got := computeAutoFanPWM(44, 42); got != 155 {
		t.Fatalf("disco 42C (+8=50) -> esperado PWM 155, obtenido %d", got)
	}
	if got := computeAutoFanPWM(56, 40); got != 205 {
		t.Fatalf("CPU 56C -> esperado PWM 205, obtenido %d", got)
	}
	if got := computeAutoFanPWM(65, 45); got != 255 {
		t.Fatalf("temp alta -> esperado PWM 255, obtenido %d", got)
	}

	origData := dataDir
	dataDir = t.TempDir()
	t.Cleanup(func() { dataDir = origData })
	if err := saveFanConfig(FanConfig{Mode: "manual", PWM: 145}); err != nil {
		t.Fatalf("saveFanConfig: %v", err)
	}
	cfg := loadFanConfig()
	if cfg.Mode != "manual" || cfg.PWM != 145 {
		t.Fatalf("FanConfig inesperado: %+v", cfg)
	}
}

func TestDiskStandbyDetectionOutput(t *testing.T) {
	if !isDiskStandbyOutput("\n/dev/sdc:\n drive state is:  standby\n") {
		t.Fatalf("debería detectar standby")
	}
	if isDiskStandbyOutput("\n/dev/sda:\n drive state is:  active/idle\n") {
		t.Fatalf("no debería marcar active/idle como standby")
	}
}
