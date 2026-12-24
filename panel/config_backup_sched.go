package main

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
)

// ConfigBackupSchedule configures periodic automatic exports of the NAS configuration
// into a chosen mounted POSIX data volume (never to NAND root or FAT/NTFS/RO mounts).
type ConfigBackupSchedule struct {
	Enabled    bool   `json:"enabled"`
	Freq       string `json:"freq"`      // daily | weekly
	Weekday    int    `json:"weekday"`   // 0=Dom..6=Sab
	Hour       int    `json:"hour"`      // 0..23
	DestMount  string `json:"destMount"` // mounted POSIX data volume root (e.g. /data)
	Subdir     string `json:"subdir"`    // relative subfolder (default .jeconas-config-backups)
	Retention  int    `json:"retention"` // 1..30 copies
	LastRun    string `json:"lastRun,omitempty"`
	LastStatus string `json:"lastStatus,omitempty"`
	LastFile   string `json:"lastFile,omitempty"`
}

var (
	cfgBkpMu       sync.Mutex
	cfgBkpRunMu    sync.Mutex
	reCfgBkpFile   = regexp.MustCompile(`^jeconas-config-[0-9]{8}-[0-9]{6}(?:-[0-9]+)?\.tar\.gz$`)
	reCfgBkpSubdir = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)
)

func isPOSIXWritableDataMount(mountPath string) (bool, string) {
	if mock {
		return true, ""
	}
	for _, v := range volumes() {
		if !v.Mounted || v.Mount != mountPath {
			continue
		}
		if v.ReadOnly {
			return false, "el volumen está montado en solo lectura"
		}
		fs := strings.ToLower(strings.TrimSpace(v.Fstype))
		switch fs {
		case "ext4", "ext3", "btrfs", "xfs", "f2fs":
			return true, ""
		default:
			return false, fmt.Sprintf("sistema de archivos no POSIX (%s); usa ext4/btrfs/xfs/f2fs", fs)
		}
	}
	return false, "el volumen destino no está montado: " + mountPath
}

func loadConfigBackupScheduleLocked() ConfigBackupSchedule {
	var c ConfigBackupSchedule
	if err := loadJSON("config_backup_schedule.json", &c); err != nil {
		c = ConfigBackupSchedule{
			Enabled:   false,
			Freq:      "weekly",
			Weekday:   0,
			Hour:      3,
			Subdir:    ".jeconas-config-backups",
			Retention: 7,
		}
	}
	if c.Freq != "daily" && c.Freq != "weekly" {
		c.Freq = "weekly"
	}
	if c.Weekday < 0 || c.Weekday > 6 {
		c.Weekday = 0
	}
	if c.Hour < 0 || c.Hour > 23 {
		c.Hour = 3
	}
	if c.Subdir == "" {
		c.Subdir = ".jeconas-config-backups"
	}
	if c.Retention < 1 || c.Retention > 30 {
		c.Retention = 7
	}
	return c
}

func loadConfigBackupSchedule() ConfigBackupSchedule {
	cfgBkpMu.Lock()
	defer cfgBkpMu.Unlock()
	return loadConfigBackupScheduleLocked()
}

func validConfigBackupDest(destMount, subdir string) (string, error) {
	destMount = filepath.Clean(strings.TrimSpace(destMount))
	if destMount == "" || destMount == "/" || destMount == "." || !strings.HasPrefix(destMount, "/") || strings.Contains(destMount, "..") {
		return "", bad("volumen destino inválido")
	}
	if ok, reason := isPOSIXWritableDataMount(destMount); !ok {
		return "", bad("%s", reason)
	}
	subdir = strings.TrimSpace(subdir)
	if subdir == "" {
		subdir = ".jeconas-config-backups"
	}
	if !reCfgBkpSubdir.MatchString(subdir) || subdir == "." || subdir == ".." {
		return "", bad("nombre de subcarpeta inválido")
	}
	base := sysPath(destMount)
	if mock {
		_ = os.MkdirAll(base, 0o755)
	}
	target := filepath.Join(base, subdir)
	if fi, err := os.Lstat(target); err == nil && fi.Mode()&os.ModeSymlink != 0 {
		return "", bad("la subcarpeta de destino no puede ser un enlace simbólico")
	}
	if err := os.MkdirAll(target, 0o700); err != nil {
		return "", fmt.Errorf("no se pudo crear directorio de backup: %w", err)
	}
	realBase, err := filepath.EvalSymlinks(base)
	if err != nil {
		return "", err
	}
	realTarget, err := filepath.EvalSymlinks(target)
	if err != nil {
		return "", err
	}
	if !strings.HasPrefix(realTarget, realBase+string(os.PathSeparator)) {
		return "", bad("la ruta de destino escapa fuera del volumen seleccionado")
	}
	_ = os.Chmod(realTarget, 0o700)
	return realTarget, nil
}

func recordConfigBackupStatus(now time.Time, status, filename string) {
	cfgBkpMu.Lock()
	c := loadConfigBackupScheduleLocked()
	c.LastRun = now.Format("2006-01-02 15:04:05")
	c.LastStatus = status
	if filename != "" {
		c.LastFile = filename
	}
	if err := saveJSON("config_backup_schedule.json", c); err != nil {
		logCmd("Error guardando estado backup config: " + err.Error())
	}
	cfgBkpMu.Unlock()
}

func runConfigBackupNow(now time.Time) (string, error) {
	if !cfgBkpRunMu.TryLock() {
		return "", bad("ya hay un backup de configuración en ejecución")
	}
	defer cfgBkpRunMu.Unlock()

	cfgBkpMu.Lock()
	c := loadConfigBackupScheduleLocked()
	cfgBkpMu.Unlock()

	fail := func(err error) (string, error) {
		recordConfigBackupStatus(now, "ERROR: "+err.Error(), "")
		notifyAlert("cfg-backup-fail", "Error en backup automático de configuración", err.Error())
		return "", err
	}

	dir, err := validConfigBackupDest(c.DestMount, c.Subdir)
	if err != nil {
		return fail(err)
	}
	baseName := fmt.Sprintf("jeconas-config-%s", now.Format("20060102-150405"))
	filename := baseName + ".tar.gz"
	finalPath := filepath.Join(dir, filename)
	for seq := 1; ; seq++ {
		if _, statErr := os.Lstat(finalPath); os.IsNotExist(statErr) {
			break
		}
		filename = fmt.Sprintf("%s-%d.tar.gz", baseName, seq)
		finalPath = filepath.Join(dir, filename)
	}
	tmpFile, err := os.CreateTemp(dir, ".jeconas-cfg-*.tmp")
	if err != nil {
		return fail(err)
	}
	tmpPath := tmpFile.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if err := tmpFile.Chmod(0o600); err != nil {
		_ = tmpFile.Close()
		return fail(err)
	}
	if err := writeConfigBackupTarGz(tmpFile); err != nil {
		_ = tmpFile.Close()
		return fail(err)
	}
	if err := tmpFile.Sync(); err != nil {
		_ = tmpFile.Close()
		return fail(err)
	}
	if err := tmpFile.Close(); err != nil {
		return fail(err)
	}
	if err := os.Rename(tmpPath, finalPath); err != nil {
		return fail(err)
	}
	cleanup = false

	pruneConfigBackups(dir, c.Retention)
	recordConfigBackupStatus(now, "OK", filename)
	logCmd("Backup automático de configuración guardado: " + filename)
	return filename, nil
}

func pruneConfigBackups(dir string, retention int) {
	if retention < 1 {
		retention = 7
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() && reCfgBkpFile.MatchString(e.Name()) {
			names = append(names, e.Name())
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(names)))
	for i := retention; i < len(names); i++ {
		_ = os.Remove(filepath.Join(dir, names[i]))
	}
}

func listConfigBackupsFor(c ConfigBackupSchedule) []H {
	if c.DestMount == "" {
		return nil
	}
	dir, err := validConfigBackupDest(c.DestMount, c.Subdir)
	if err != nil {
		return nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []H
	for _, e := range entries {
		if e.IsDir() || !reCfgBkpFile.MatchString(e.Name()) {
			continue
		}
		fi, err := e.Info()
		if err != nil || !fi.Mode().IsRegular() {
			continue
		}
		out = append(out, H{
			"name":    e.Name(),
			"size":    fi.Size(),
			"modTime": fi.ModTime().Format("2006-01-02 15:04:05"),
		})
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i]["name"].(string) > out[j]["name"].(string)
	})
	return out
}

func getConfigBackupSchedule(r *http.Request) (any, error) {
	c := loadConfigBackupSchedule()
	mounts := dataMounts()
	if mock && len(mounts) == 0 {
		mounts = []string{"/data"}
	}
	return H{"config": c, "volumes": mounts, "files": listConfigBackupsFor(c)}, nil
}

func postConfigBackupSchedule(r *http.Request) (any, error) {
	var req ConfigBackupSchedule
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	if req.Freq != "daily" && req.Freq != "weekly" {
		return nil, bad("frecuencia inválida (daily o weekly)")
	}
	if req.Weekday < 0 || req.Weekday > 6 {
		return nil, bad("día semanal inválido (0-6)")
	}
	if req.Hour < 0 || req.Hour > 23 {
		return nil, bad("hora inválida (0-23)")
	}
	if req.Retention < 1 || req.Retention > 30 {
		return nil, bad("retención inválida (1-30 copias)")
	}
	req.Subdir = strings.TrimSpace(req.Subdir)
	if req.Subdir == "" {
		req.Subdir = ".jeconas-config-backups"
	}
	if req.Enabled || strings.TrimSpace(req.DestMount) != "" {
		if _, err := validConfigBackupDest(req.DestMount, req.Subdir); err != nil {
			return nil, err
		}
	}
	cfgBkpMu.Lock()
	cur := loadConfigBackupScheduleLocked()
	req.LastRun = cur.LastRun
	req.LastStatus = cur.LastStatus
	req.LastFile = cur.LastFile
	err := saveJSON("config_backup_schedule.json", req)
	cfgBkpMu.Unlock()
	if err != nil {
		return nil, err
	}
	return H{"ok": true, "config": req}, nil
}

func postConfigBackupRun(r *http.Request) (any, error) {
	fn, err := runConfigBackupNow(time.Now())
	if err != nil {
		return nil, err
	}
	c := loadConfigBackupSchedule()
	return H{"ok": true, "file": fn, "config": c, "files": listConfigBackupsFor(c)}, nil
}

func getConfigBackupList(r *http.Request) (any, error) {
	c := loadConfigBackupSchedule()
	return H{"files": listConfigBackupsFor(c)}, nil
}

func handleConfigBackupDownload(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSpace(r.URL.Query().Get("file"))
	if !reCfgBkpFile.MatchString(name) {
		writeJSON(w, 400, H{"error": "nombre de backup inválido"})
		return
	}
	c := loadConfigBackupSchedule()
	dir, err := validConfigBackupDest(c.DestMount, c.Subdir)
	if err != nil {
		writeJSON(w, 400, H{"error": err.Error()})
		return
	}
	p := filepath.Join(dir, name)
	f, err := os.OpenFile(p, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		writeJSON(w, 404, H{"error": "backup no encontrado"})
		return
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() {
		writeJSON(w, 404, H{"error": "backup inválido"})
		return
	}
	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	http.ServeContent(w, r, name, fi.ModTime(), f)
}

func postConfigBackupDelete(r *http.Request) (any, error) {
	var req struct{ File string }
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	name := strings.TrimSpace(req.File)
	if !reCfgBkpFile.MatchString(name) {
		return nil, bad("nombre de backup inválido")
	}
	c := loadConfigBackupSchedule()
	dir, err := validConfigBackupDest(c.DestMount, c.Subdir)
	if err != nil {
		return nil, err
	}
	p := filepath.Join(dir, name)
	fi, err := os.Lstat(p)
	if err != nil || fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
		return nil, bad("backup no encontrado")
	}
	if err := os.Remove(p); err != nil {
		return nil, err
	}
	return H{"ok": true, "files": listConfigBackupsFor(c)}, nil
}

func configBackupSchedulerLoop() {
	if mock {
		return
	}
	time.Sleep(2 * time.Minute)
	var lastSlot string
	var lastAttemptSlot string
	t := time.NewTicker(60 * time.Second)
	defer t.Stop()
	for range t.C {
		c := loadConfigBackupSchedule()
		if !c.Enabled || c.DestMount == "" {
			continue
		}
		now := time.Now()
		if now.Hour() != c.Hour {
			continue
		}
		if c.Freq == "weekly" && int(now.Weekday()) != c.Weekday {
			continue
		}
		slot := now.Format("2006-01-02-15")
		if slot == lastSlot || slot == lastAttemptSlot {
			continue
		}
		// Skip duplicate backup if we already succeeded in this hour (e.g. across panel restart)
		if c.LastStatus == "OK" && strings.HasPrefix(c.LastRun, now.Format("2006-01-02 15:")) {
			lastSlot = slot
			continue
		}
		if _, err := runConfigBackupNow(now); err == nil {
			lastSlot = slot
		} else {
			lastAttemptSlot = slot
		}
	}
}
