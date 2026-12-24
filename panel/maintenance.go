package main

import (
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"
)

type MaintenanceConfig struct {
	SmartEnabled     bool   `json:"smartEnabled"`
	SmartDay         int    `json:"smartDay"`  // 0=Dom..6=Sab
	SmartHour        string `json:"smartHour"` // HH:MM
	SmartMode        string `json:"smartMode"` // short | long
	SmartSkipStandby bool   `json:"smartSkipStandby"`
	LastSmartRun     string `json:"lastSmartRun,omitempty"`
	LastSmartSummary string `json:"lastSmartSummary,omitempty"`

	ScrubEnabled     bool   `json:"scrubEnabled"`
	ScrubDayOfMonth  int    `json:"scrubDayOfMonth"` // 1..28
	ScrubHour        string `json:"scrubHour"`       // HH:MM
	ScrubMount       string `json:"scrubMount"`      // "" = todos los btrfs montados
	LastScrubRun     string `json:"lastScrubRun,omitempty"`
	LastScrubSummary string `json:"lastScrubSummary,omitempty"`
}

var maintMu sync.Mutex

func loadMaintConfigLocked() MaintenanceConfig {
	var c MaintenanceConfig
	if err := loadJSON("maintenance.json", &c); err != nil {
		c = MaintenanceConfig{
			SmartEnabled:     false,
			SmartDay:         0,
			SmartHour:        "03:00",
			SmartMode:        "short",
			SmartSkipStandby: true,
			ScrubEnabled:     false,
			ScrubDayOfMonth:  1,
			ScrubHour:        "04:00",
		}
	}
	if c.SmartHour == "" {
		c.SmartHour = "03:00"
	}
	if c.SmartMode != "short" && c.SmartMode != "long" {
		c.SmartMode = "short"
	}
	if c.ScrubDayOfMonth < 1 || c.ScrubDayOfMonth > 28 {
		c.ScrubDayOfMonth = 1
	}
	if c.ScrubHour == "" {
		c.ScrubHour = "04:00"
	}
	return c
}

func loadMaintConfig() MaintenanceConfig {
	maintMu.Lock()
	defer maintMu.Unlock()
	return loadMaintConfigLocked()
}

func getMaintenance(r *http.Request) (any, error) {
	return H{"config": loadMaintConfig()}, nil
}

func postMaintenance(r *http.Request) (any, error) {
	var req MaintenanceConfig
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	if req.SmartDay < 0 || req.SmartDay > 6 {
		return nil, bad("día semanal SMART inválido (0-6)")
	}
	if !reHHMM.MatchString(req.SmartHour) || !reHHMM.MatchString(req.ScrubHour) {
		return nil, bad("hora inválida (usa formato HH:MM)")
	}
	if req.SmartMode != "short" && req.SmartMode != "long" {
		return nil, bad("modo SMART inválido (short o long)")
	}
	if req.ScrubDayOfMonth < 1 || req.ScrubDayOfMonth > 28 {
		return nil, bad("día del mes para Scrub fuera de rango (1-28)")
	}
	req.ScrubMount = strings.TrimSpace(req.ScrubMount)
	if req.ScrubMount != "" && (!strings.HasPrefix(req.ScrubMount, "/") || strings.Contains(req.ScrubMount, "..")) {
		return nil, bad("punto de montaje inválido para Scrub")
	}
	if req.ScrubEnabled && req.ScrubMount != "" && !mountedBtrfsVolume(req.ScrubMount) {
		return nil, bad("selecciona un volumen Btrfs montado para Scrub")
	}

	maintMu.Lock()
	cur := loadMaintConfigLocked()
	req.LastSmartRun = cur.LastSmartRun
	req.LastSmartSummary = cur.LastSmartSummary
	req.LastScrubRun = cur.LastScrubRun
	req.LastScrubSummary = cur.LastScrubSummary
	err := saveJSON("maintenance.json", req)
	maintMu.Unlock()
	if err != nil {
		return nil, err
	}
	return H{"ok": true, "config": req}, nil
}

func postMaintenanceRun(r *http.Request) (any, error) {
	var req struct {
		Task string `json:"task"` // smart | scrub
	}
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	switch req.Task {
	case "smart":
		go runScheduledSmart(loadMaintConfig().SmartMode)
		return H{"ok": true, "message": "Test SMART iniciado en todos los discos SATA"}, nil
	case "scrub":
		go runScheduledScrub(loadMaintConfig().ScrubMount)
		return H{"ok": true, "message": "Btrfs Scrub iniciado en segundo plano"}, nil
	default:
		return nil, bad("tarea desconocida (smart o scrub)")
	}
}

func runScheduledSmart(mode string) {
	if mode != "long" {
		mode = "short"
	}
	skipStandby := loadMaintConfig().SmartSkipStandby
	ds := disks()
	started := 0
	skippedStandby := 0
	var warnings []string
	for _, d := range ds {
		if d.Health == "FAILED" || d.Realloc > 0 || d.Pending > 0 {
			warnings = append(warnings, fmt.Sprintf("%s (%s, realloc=%d, pending=%d)", d.Name, d.Health, d.Realloc, d.Pending))
		}
		if skipStandby && !mock && d.Rota && isDiskInStandby(d.Name) {
			skippedStandby++
			continue
		}
		if !mock {
			args := []string{"-t", mode, "--", "/dev/" + d.Name}
			if skipStandby && d.Rota {
				args = []string{"-n", "standby", "-t", mode, "--", "/dev/" + d.Name}
			}
			if _, err := run("smartctl", args...); err == nil {
				started++
			}
		} else {
			started++
		}
	}
	summary := fmt.Sprintf("Test %s lanzado en %d disco(s)", mode, started)
	if skippedStandby > 0 {
		summary += fmt.Sprintf(" (%d en reposo omitido(s))", skippedStandby)
	}
	if len(warnings) > 0 {
		summary += " — AVISO: " + strings.Join(warnings, "; ")
		notifyAlert("maint-smart", "Aviso SMART en mantenimiento programado", summary)
	}
	maintMu.Lock()
	c := loadMaintConfigLocked()
	c.LastSmartRun = time.Now().Format("2006-01-02 15:04")
	c.LastSmartSummary = summary
	_ = saveJSON("maintenance.json", c)
	maintMu.Unlock()
	logCmd("Mantenimiento SMART: " + summary)
}

func runScheduledScrub(targetMount string) {
	vols := lcdMountedVolumes()
	ran := 0
	var errs []string
	for _, v := range vols {
		if !v.Mounted || !v.IsBtrfs || v.Mount == "" || v.Mount == "/" {
			continue
		}
		if targetMount != "" && v.Mount != targetMount {
			continue
		}
		if !mock {
			out, err := run("btrfs", "scrub", "start", "-B", "--", v.Mount)
			if err != nil {
				errs = append(errs, v.Mount+": "+err.Error())
			} else {
				ran++
				low := strings.ToLower(out)
				if strings.Contains(low, "uncorrectable") || (strings.Contains(low, "errors:") && !strings.Contains(low, "no errors found") && !strings.Contains(low, "errors: 0")) {
					errs = append(errs, v.Mount+": errores detectados en Scrub")
				}
			}
		} else {
			ran++
		}
	}
	summary := fmt.Sprintf("Scrub completado en %d volumen(es)", ran)
	if len(errs) > 0 {
		summary = "Errores Scrub: " + strings.Join(errs, "; ")
		notifyAlert("maint-scrub", "Errores en Btrfs Scrub programado", summary)
	}
	maintMu.Lock()
	c := loadMaintConfigLocked()
	c.LastScrubRun = time.Now().Format("2006-01-02 15:04")
	c.LastScrubSummary = summary
	_ = saveJSON("maintenance.json", c)
	maintMu.Unlock()
	logCmd("Mantenimiento Btrfs Scrub: " + summary)
}

func maintenanceScheduleLoop() {
	if mock {
		return
	}
	var lastSmartDay, lastScrubMonth string
	t := time.NewTicker(45 * time.Second)
	defer t.Stop()
	for range t.C {
		c := loadMaintConfig()
		now := time.Now()
		hhmm := now.Format("15:04")
		dayKey := now.Format("2006-01-02")
		if c.SmartEnabled && int(now.Weekday()) == c.SmartDay && hhmm == c.SmartHour && lastSmartDay != dayKey {
			lastSmartDay = dayKey
			go runScheduledSmart(c.SmartMode)
		}
		monthKey := now.Format("2006-01")
		if c.ScrubEnabled && now.Day() == c.ScrubDayOfMonth && hhmm == c.ScrubHour && lastScrubMonth != monthKey {
			lastScrubMonth = monthKey
			go runScheduledScrub(c.ScrubMount)
		}
	}
}

// ---------------------------------------------------------------- MONITOR DE SESIONES ACTIVAS (SMB / SSH / DRIVE)

type ActiveSession struct {
	Proto  string `json:"proto"` // SMB | SSH | Drive
	User   string `json:"user"`
	Client string `json:"client"`
	Detail string `json:"detail"`
	Since  string `json:"since"`
}

func getActiveSessions(r *http.Request) (any, error) {
	var list []ActiveSession
	if mock {
		list = []ActiveSession{
			{Proto: "SMB", User: "admin", Client: "192.168.1.100", Detail: "SMB3_11 (AES-128-GCM)", Since: "Activo"},
			{Proto: "Drive", User: "PC-Sobremesa", Client: "192.168.1.100", Detail: "JecoNAS Sync", Since: time.Now().Format("15:04:05")},
		}
		return H{"sessions": list}, nil
	}

	// 1. Sesiones SMB activas (smbstatus -b, solo si smbd está activo)
	smbActive := batchSystemdUnits([]string{"smbd.service"})["smbd.service"].ActiveState == "active"
	if smbActive {
	if out, err := run("smbstatus", "-b"); err == nil {
		inTable := false
		for _, line := range strings.Split(out, "\n") {
			t := strings.TrimSpace(line)
			if strings.HasPrefix(t, "----") {
				inTable = true
				continue
			}
			if !inTable || t == "" {
				continue
			}
			f := strings.Fields(t)
			if len(f) >= 4 {
				proto := "SMB"
				if len(f) >= 5 {
					proto = f[4]
				}
				list = append(list, ActiveSession{
					Proto:  "SMB",
					User:   f[1],
					Client: f[3],
					Detail: proto + " (PID " + f[0] + ")",
					Since:  "Conectado",
				})
			}
		}
	}
	}

	// 2. Sesiones SSH activas (who)
	if out, err := run("who"); err == nil {
		for _, line := range strings.Split(out, "\n") {
			f := strings.Fields(line)
			if len(f) >= 4 {
				cl := ""
				if len(f) >= 5 {
					cl = strings.Trim(f[4], "()")
				}
				list = append(list, ActiveSession{
					Proto:  "SSH",
					User:   f[0],
					Client: cl,
					Detail: f[1],
					Since:  f[2] + " " + f[3],
				})
			}
		}
	}

	// 3. Dispositivos JecoNAS Sync activos en los últimos 10 min
	driveMu.Lock()
	dcfg := loadDriveConfigLocked()
	rtSnap := make(map[string]driveDevRuntime, len(driveDevStatus))
	for k, v := range driveDevStatus {
		rtSnap[k] = v
	}
	driveMu.Unlock()
	if dcfg.Enabled {
		cut := time.Now().Add(-10 * time.Minute)
		for _, d := range dcfg.Devices {
			lastSeen, lastIP := d.LastSeen, d.LastIP
			if rt, ok := rtSnap[d.ID]; ok {
				if rt.LastSeen != "" {
					lastSeen = rt.LastSeen
				}
				if rt.LastIP != "" {
					lastIP = rt.LastIP
				}
			}
			if lastSeen == "" {
				continue
			}
			if ts, err := time.ParseInLocation("2006-01-02 15:04:05", lastSeen, time.Local); err == nil && ts.After(cut) {
				list = append(list, ActiveSession{
					Proto:  "Drive",
					User:   d.Name,
					Client: lastIP,
					Detail: "JecoNAS Sync",
					Since:  lastSeen,
				})
			}
		}
	}
	return H{"sessions": list}, nil
}
