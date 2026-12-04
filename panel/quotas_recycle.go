package main

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// ================================================================ CUOTAS BTRFS / SMB + PURGA PAPELERA SMB

type QuotaShareEntry struct {
	Name    string `json:"name"`
	Path    string `json:"path"`
	QuotaGB int    `json:"quotaGB"`
	UsedMB  int64  `json:"usedMB"`
	Btrfs   bool   `json:"btrfsQgroup"`
}

type QuotaVolumeStatus struct {
	Mount   string `json:"mount"`
	Enabled bool   `json:"enabled"`
}

type RecyclePolicy struct {
	Enabled         bool   `json:"enabled"`
	MaxAgeDays      int    `json:"maxAgeDays"`
	MaxSizeMB       int64  `json:"maxSizeMB"` // 0 = sin límite de tamaño
	LastRun         string `json:"lastRun"`
	LastPurgedFiles int    `json:"lastPurgedFiles"`
	LastFreedBytes  int64  `json:"lastFreedBytes"`
}

var (
	recycleMu sync.Mutex
	quotasMu  sync.Mutex
)

const dfreeScriptContent = `#!/bin/sh
# JecoNAS dfree helper for Samba per-share quotas (POSIX /bin/sh + awk + du, sin python3)
RAW_DIR="$1"
DIR=$(cd -- "$RAW_DIR" 2>/dev/null && pwd -P || printf '%s' "$RAW_DIR")
QFILE="/run/jeconas/quotas.tsv"
if [ -r "$QFILE" ] && [ -n "$DIR" ]; then
  BEST_PATH=""
  BEST_QGB=0
  while IFS='	' read -r QPATH QGB; do
    [ -z "$QPATH" ] && continue
    case "$DIR" in
      "$QPATH"|"$QPATH"/*)
        if [ "${#QPATH}" -gt "${#BEST_PATH}" ]; then
          BEST_PATH="$QPATH"
          BEST_QGB="$QGB"
        fi
        ;;
    esac
  done < "$QFILE"
  if [ "$BEST_QGB" -gt 0 ] 2>/dev/null && [ -d "$BEST_PATH" ]; then
    USED_KB=$(du -sk "$BEST_PATH" 2>/dev/null | awk '{print $1}')
    [ -z "$USED_KB" ] && USED_KB=0
    TOTAL_KB=$(awk -v g="$BEST_QGB" 'BEGIN {printf "%.0f", g * 1048576}')
    AVAIL_KB=$(awk -v t="$TOTAL_KB" -v u="$USED_KB" 'BEGIN {a=t-u; if(a<0)a=0; printf "%.0f", a}')
    echo "$TOTAL_KB $AVAIL_KB"
    exit 0
  fi
fi
df -kP "$DIR" | awk 'NR==2 {print $2, $4}'
`

func quotasTSVPath() string {
	return sysPath("/run/jeconas/quotas.tsv")
}

func syncQuotasAndDfreeHelperLocked() error {
	quotasMu.Lock()
	defer quotasMu.Unlock()
	var list []QuotaShareEntry
	var tsv strings.Builder
	for _, s := range shares {
		if s.QuotaGB > 0 {
			list = append(list, QuotaShareEntry{
				Name:    s.Name,
				Path:    s.Path,
				QuotaGB: s.QuotaGB,
			})
			fmt.Fprintf(&tsv, "%s\t%d\n", s.Path, s.QuotaGB)
		}
	}
	if err := saveJSON("quotas.json", list); err != nil {
		return err
	}
	qPath := quotasTSVPath()
	_ = os.MkdirAll(filepath.Dir(qPath), 0o755)
	_ = os.Chmod(filepath.Dir(qPath), 0o755)
	if err := writeFileAtomic(qPath, []byte(tsv.String()), 0o644); err != nil {
		return err
	}
	_ = writeSys("/usr/local/sbin/jeconas-dfree", dfreeScriptContent, 0o755)
	return nil
}

func isBtrfsQuotaEnabled(mount string) bool {
	if mock {
		var m map[string]bool
		if loadJSON("mock-qgroups.json", &m) == nil {
			return m[mount]
		}
		return false
	}
	out, err := run("btrfs", "qgroup", "show", mount)
	if err != nil {
		return false
	}
	return strings.Contains(out, "0/")
}

func applyBtrfsQgroupLimit(path string, quotaGB int) {
	if mock {
		return
	}
	// Solo aplica si path es subvolumen Btrfs y qgroups están activos
	if _, err := run("btrfs", "subvolume", "show", path); err != nil {
		return
	}
	if quotaGB <= 0 {
		_, _ = run("btrfs", "qgroup", "limit", "none", path)
		return
	}
	_, _ = run("btrfs", "qgroup", "limit", fmt.Sprintf("%dG", quotaGB), path)
}

func dirSizeLimited(root string, maxFiles int) int64 {
	var total int64
	count := 0
	var walk func(dir string, depth int)
	walk = func(dir string, depth int) {
		if depth > 8 || count >= maxFiles {
			return
		}
		des, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		for _, d := range des {
			if d.Type()&os.ModeSymlink != 0 {
				continue
			}
			full := filepath.Join(dir, d.Name())
			if d.IsDir() {
				walk(full, depth+1)
				continue
			}
			if fi, err := d.Info(); err == nil {
				total += fi.Size()
			}
			count++
			if count >= maxFiles {
				return
			}
		}
	}
	walk(root, 0)
	return total
}

func getQuotas(r *http.Request) (any, error) {
	sharesMu.Lock()
	loadShares()
	shCopy := append([]ShareFolder(nil), shares...)
	sharesMu.Unlock()

	var vols []QuotaVolumeStatus
	for _, v := range volumes() {
		if v.Mounted && v.IsBtrfs && v.Mount != "/" {
			vols = append(vols, QuotaVolumeStatus{
				Mount:   v.Mount,
				Enabled: isBtrfsQuotaEnabled(v.Mount),
			})
		}
	}

	var entries []QuotaShareEntry
	for _, s := range shCopy {
		usedB := int64(0)
		if st, err := os.Lstat(sysPath(s.Path)); err == nil && st.IsDir() {
			usedB = dirSizeLimited(sysPath(s.Path), 20000)
		}
		entries = append(entries, QuotaShareEntry{
			Name:    s.Name,
			Path:    s.Path,
			QuotaGB: s.QuotaGB,
			UsedMB:  usedB >> 20,
		})
	}
	return H{"volumes": vols, "shares": entries}, nil
}

func postQuotasToggle(r *http.Request) (any, error) {
	var req struct {
		Mount   string `json:"mount"`
		Enabled bool   `json:"enabled"`
	}
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	var found bool
	for _, v := range volumes() {
		if v.Mounted && v.IsBtrfs && v.Mount == req.Mount && v.Mount != "/" {
			found = true
			break
		}
	}
	if !found {
		return nil, bad("volumen Btrfs montado no encontrado: %s", req.Mount)
	}
	if mock {
		m := map[string]bool{}
		_ = loadJSON("mock-qgroups.json", &m)
		m[req.Mount] = req.Enabled
		_ = saveJSON("mock-qgroups.json", m)
		return H{"ok": true, "mount": req.Mount, "enabled": req.Enabled}, nil
	}
	act := "disable"
	if req.Enabled {
		act = "enable"
	}
	if _, err := run("btrfs", "quota", act, req.Mount); err != nil {
		return nil, fmt.Errorf("error ejecutando btrfs quota %s %s: %w", act, req.Mount, err)
	}
	return H{"ok": true, "mount": req.Mount, "enabled": req.Enabled}, nil
}

func postQuotaSet(r *http.Request) (any, error) {
	var req struct {
		ShareName string `json:"shareName"`
		QuotaGB   int    `json:"quotaGB"`
	}
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	if req.QuotaGB < 0 || req.QuotaGB > 1000000 {
		return nil, bad("cuota fuera de rango (0 = sin límite, o 1 - 1.000.000 GB)")
	}
	sharesMu.Lock()
	defer sharesMu.Unlock()
	loadShares()
	idx := -1
	for i := range shares {
		if shares[i].Name == req.ShareName {
			idx = i
			break
		}
	}
	if idx < 0 {
		return nil, bad("carpeta compartida no encontrada: %s", req.ShareName)
	}
	shares[idx].QuotaGB = req.QuotaGB
	if err := saveJSON("shares.json", shares); err != nil {
		return nil, err
	}
	_ = syncShareConfigs()
	applyBtrfsQgroupLimit(shares[idx].Path, req.QuotaGB)
	return H{"ok": true, "share": shares[idx].Name, "quotaGB": req.QuotaGB}, nil
}

// ================================================================ PURGA AUTOMÁTICA DE PAPELERA SMB

func loadRecyclePolicyLocked() RecyclePolicy {
	var p RecyclePolicy
	if err := loadJSON("recycle-policy.json", &p); err != nil {
		p = RecyclePolicy{Enabled: false, MaxAgeDays: 30, MaxSizeMB: 0}
	}
	if p.MaxAgeDays <= 0 {
		p.MaxAgeDays = 30
	}
	return p
}

func getRecyclePolicy(r *http.Request) (any, error) {
	recycleMu.Lock()
	p := loadRecyclePolicyLocked()
	recycleMu.Unlock()
	return H{"policy": p}, nil
}

func postRecyclePolicy(r *http.Request) (any, error) {
	var req RecyclePolicy
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	if req.MaxAgeDays < 1 || req.MaxAgeDays > 3650 {
		return nil, bad("antigüedad máxima inválida (1 - 3650 días)")
	}
	if req.MaxSizeMB < 0 || req.MaxSizeMB > 100000000 {
		return nil, bad("límite de tamaño inválido")
	}
	recycleMu.Lock()
	prev := loadRecyclePolicyLocked()
	req.LastRun = prev.LastRun
	req.LastPurgedFiles = prev.LastPurgedFiles
	req.LastFreedBytes = prev.LastFreedBytes
	err := saveJSON("recycle-policy.json", req)
	recycleMu.Unlock()
	if err != nil {
		return nil, err
	}
	return H{"ok": true, "policy": req}, nil
}

type recycleFileRec struct {
	path    string
	size    int64
	modTime time.Time
}

func purgeShareRecycleBin(sharePath string, maxAgeDays int, maxSizeMB int64, now time.Time) (purgedFiles int, freedBytes int64) {
	cleanShare := filepath.Clean(sharePath)
	recLogical := filepath.Join(cleanShare, ".recycle")
	recHost := sysPath(recLogical)
	if hasSymlinkComponent(fsRoot, recHost) {
		return 0, 0
	}
	fi, err := os.Lstat(recHost)
	if err != nil || !fi.IsDir() || fi.Mode()&os.ModeSymlink != 0 {
		return 0, 0
	}

	cutoff := now.Add(-time.Duration(maxAgeDays) * 24 * time.Hour)
	var remaining []recycleFileRec
	var totalRemaining int64

	var walk func(dir string, depth int)
	walk = func(dir string, depth int) {
		if depth > 24 {
			return
		}
		des, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		for _, d := range des {
			if d.Type()&os.ModeSymlink != 0 {
				continue
			}
			full := filepath.Join(dir, d.Name())
			lfi, err := os.Lstat(full)
			if err != nil || lfi.Mode()&os.ModeSymlink != 0 {
				continue
			}
			if lfi.IsDir() {
				walk(full, depth+1)
				if sub, err := os.ReadDir(full); err == nil && len(sub) == 0 {
					_ = os.Remove(full)
				}
				continue
			}
			if maxAgeDays > 0 && lfi.ModTime().Before(cutoff) {
				if os.Remove(full) == nil {
					purgedFiles++
					freedBytes += lfi.Size()
				}
				continue
			}
			remaining = append(remaining, recycleFileRec{path: full, size: lfi.Size(), modTime: lfi.ModTime()})
			totalRemaining += lfi.Size()
		}
	}
	walk(recHost, 0)

	if maxSizeMB > 0 {
		limitBytes := maxSizeMB * 1024 * 1024
		if totalRemaining > limitBytes {
			sort.Slice(remaining, func(i, j int) bool {
				return remaining[i].modTime.Before(remaining[j].modTime)
			})
			for _, rec := range remaining {
				if totalRemaining <= limitBytes {
					break
				}
				if os.Remove(rec.path) == nil {
					purgedFiles++
					freedBytes += rec.size
					totalRemaining -= rec.size
				}
			}
		}
	}
	return purgedFiles, freedBytes
}

func purgeAllRecycleBinsNow(now time.Time) (RecyclePolicy, error) {
	sharesMu.Lock()
	loadShares()
	shCopy := append([]ShareFolder(nil), shares...)
	sharesMu.Unlock()

	recycleMu.Lock()
	defer recycleMu.Unlock()
	p := loadRecyclePolicyLocked()
	var totalFiles int
	var totalBytes int64
	for _, s := range shCopy {
		if !s.SMB.Enabled || !s.SMB.Recycle {
			continue
		}
		f, b := purgeShareRecycleBin(s.Path, p.MaxAgeDays, p.MaxSizeMB, now)
		totalFiles += f
		totalBytes += b
	}
	p.LastRun = now.Format("2006-01-02 15:04:05")
	p.LastPurgedFiles = totalFiles
	p.LastFreedBytes = totalBytes
	err := saveJSON("recycle-policy.json", p)
	return p, err
}

func postRecyclePurge(r *http.Request) (any, error) {
	p, err := purgeAllRecycleBinsNow(time.Now())
	if err != nil {
		return nil, err
	}
	return H{"ok": true, "policy": p}, nil
}

func recyclePurgeLoop() {
	if mock {
		return
	}
	time.Sleep(3 * time.Minute)
	var lastDay string
	for {
		recycleMu.Lock()
		p := loadRecyclePolicyLocked()
		recycleMu.Unlock()
		today := time.Now().Format("2006-01-02")
		if p.Enabled && lastDay != today {
			lastDay = today
			_, _ = purgeAllRecycleBinsNow(time.Now())
		}
		time.Sleep(1 * time.Hour)
	}
}
