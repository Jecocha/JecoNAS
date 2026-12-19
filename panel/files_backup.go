package main

// Explorador de Archivos Web (streaming multipart/serveContent confinado a volúmenes montados)
// y Tareas de Copia de Seguridad Programadas (local / USB / Rsync remoto) con planificación automática.

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// ================================================================ EXPLORADOR DE ARCHIVOS WEB

type FileEntry struct {
	Name    string `json:"name"`
	Path    string `json:"path"`
	IsDir   bool   `json:"isDir"`
	Size    int64  `json:"size"`
	ModTime string `json:"modTime"`
	Ext     string `json:"ext"`
}

var reFileEntryName = regexp.MustCompile(`^[^/\x00\r\n\\]{1,128}$`)

func validEntryName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if !reFileEntryName.MatchString(name) || name == "." || name == ".." || name == ".snapshots" || name == ".recycle" {
		return "", bad("nombre inválido")
	}
	return name, nil
}

func resolveSafeDataPath(raw string, allowMountRoot bool) (logicalClean, hostPath string, err error) {
	return resolveSafeDataPathInMounts(raw, allowMountRoot, dataMounts())
}

func resolveSafeReadableDataPath(raw string, allowMountRoot bool) (logicalClean, hostPath string, err error) {
	return resolveSafeDataPathInMounts(raw, allowMountRoot, readableDataMounts())
}

// resolveSafeDataPathInMounts garantiza que la ruta pertenezca a un volumen de datos montado en mounts,
// no contenga traversal/symlinks y no escape fuera del punto de montaje mediante enlaces previos.
func resolveSafeDataPathInMounts(raw string, allowMountRoot bool, mounts []string) (logicalClean, hostPath string, err error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.ContainsAny(raw, "\r\n\x00") || !filepath.IsAbs(raw) {
		return "", "", bad("ruta inválida")
	}
	clean := filepath.Clean(raw)
	if clean == "/" || strings.Contains(clean, "..") || hasSnapshotsSegment(clean) {
		return "", "", bad("ruta no permitida")
	}

	var matchedMount string
	for _, m := range mounts {
		cm := filepath.Clean(m)
		if allowMountRoot && clean == cm {
			matchedMount = cm
			break
		}
		if strings.HasPrefix(clean, cm+"/") {
			matchedMount = cm
			break
		}
	}
	if matchedMount == "" {
		if allowMountRoot {
			return "", "", bad("la ruta '%s' debe estar dentro de un volumen de datos montado", clean)
		}
		return "", "", bad("no se permite esta operación sobre la raíz del volumen")
	}

	hostPath = sysPath(clean)
	if hasSymlinkComponent(fsRoot, hostPath) {
		return "", "", bad("no se permiten enlaces simbólicos en la ruta")
	}

	mountHost := sysPath(matchedMount)
	if realMount, err := filepath.EvalSymlinks(mountHost); err == nil {
		cur := hostPath
		for {
			if realCur, e := filepath.EvalSymlinks(cur); e == nil {
				if realCur != realMount && !strings.HasPrefix(realCur, realMount+string(os.PathSeparator)) {
					return "", "", bad("la ruta escapa del volumen montado")
				}
				break
			}
			parent := filepath.Dir(cur)
			if parent == cur {
				break
			}
			cur = parent
		}
	}
	return clean, hostPath, nil
}

func getFilesList(r *http.Request) (any, error) {
	mounts := readableDataMounts()
	reqPath := strings.TrimSpace(r.URL.Query().Get("path"))
	allowFallback := r.URL.Query().Get("fallback") == "1"
	if reqPath == "" {
		if len(mounts) == 0 {
			return H{"mounts": mounts, "current": "", "entries": []FileEntry{}}, nil
		}
		reqPath = mounts[0]
	}

	clean, hostDir, err := resolveSafeReadableDataPath(reqPath, true)
	if err != nil {
		if allowFallback && !strings.Contains(reqPath, "..") && !strings.ContainsRune(reqPath, '\x00') {
			if len(mounts) == 0 {
				return H{"mounts": mounts, "current": "", "entries": []FileEntry{}}, nil
			}
			clean, hostDir, err = resolveSafeReadableDataPath(mounts[0], true)
		}
		if err != nil {
			return nil, err
		}
	}
	fi, err := os.Lstat(hostDir)
	if (err != nil || !fi.IsDir() || fi.Mode()&os.ModeSymlink != 0) && allowFallback && len(mounts) > 0 && clean != filepath.Clean(mounts[0]) {
		if clean2, host2, err2 := resolveSafeReadableDataPath(mounts[0], true); err2 == nil {
			clean, hostDir = clean2, host2
			fi, err = os.Lstat(hostDir)
		}
	}
	if err != nil || !fi.IsDir() || fi.Mode()&os.ModeSymlink != 0 {
		return nil, bad("carpeta no encontrada")
	}
	readOnly := true
	for _, rw := range dataMounts() {
		cm := filepath.Clean(rw)
		if clean == cm || strings.HasPrefix(clean, cm+"/") {
			readOnly = false
			break
		}
	}

	des, err := os.ReadDir(hostDir)
	if err != nil {
		return nil, err
	}
	var entries []FileEntry
	for _, d := range des {
		nm := d.Name()
		if nm == ".snapshots" || strings.HasPrefix(nm, ".jn-") || d.Type()&os.ModeSymlink != 0 {
			continue
		}
		info, err := d.Info()
		if err != nil {
			continue
		}
		ext := ""
		if !info.IsDir() {
			ext = strings.TrimPrefix(strings.ToLower(filepath.Ext(nm)), ".")
		}
		entries = append(entries, FileEntry{
			Name:    nm,
			Path:    filepath.ToSlash(filepath.Join(clean, nm)),
			IsDir:   info.IsDir(),
			Size:    info.Size(),
			ModTime: info.ModTime().Format("2006-01-02 15:04"),
			Ext:     ext,
		})
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].IsDir != entries[j].IsDir {
			return entries[i].IsDir
		}
		return strings.ToLower(entries[i].Name) < strings.ToLower(entries[j].Name)
	})
	return H{"mounts": mounts, "current": clean, "readOnly": readOnly, "entries": entries}, nil
}

func postFilesMkdir(r *http.Request) (any, error) {
	var req struct {
		Parent string `json:"parent"`
		Name   string `json:"name"`
	}
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	_, hostParent, err := resolveSafeDataPath(req.Parent, true)
	if err != nil {
		return nil, err
	}
	name, err := validEntryName(req.Name)
	if err != nil {
		return nil, err
	}
	target := filepath.Join(hostParent, name)
	if _, err := os.Lstat(target); err == nil {
		return nil, bad("ya existe una carpeta o archivo con ese nombre")
	}
	if err := os.Mkdir(target, 0o775); err != nil {
		return nil, err
	}
	if !mock {
		if gid := lookupGID("users"); gid > 0 {
			_ = os.Chown(target, 0, gid)
		}
		_ = os.Chmod(target, 0o2775)
	}
	return H{"ok": true}, nil
}

func postFilesRename(r *http.Request) (any, error) {
	var req struct {
		Path    string `json:"path"`
		NewName string `json:"newName"`
	}
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	clean, hostSrc, err := resolveSafeDataPath(req.Path, false)
	if err != nil {
		return nil, err
	}
	if filepath.Base(clean) == ".recycle" {
		return nil, bad("no se puede renombrar la papelera de reciclaje")
	}
	newName, err := validEntryName(req.NewName)
	if err != nil {
		return nil, err
	}
	if _, err := os.Lstat(hostSrc); err != nil {
		return nil, bad("archivo o carpeta no encontrado")
	}
	hostDst := filepath.Join(filepath.Dir(hostSrc), newName)
	if _, err := os.Lstat(hostDst); err == nil {
		return nil, bad("ya existe '%s' en esta carpeta", newName)
	}
	if err := os.Rename(hostSrc, hostDst); err != nil {
		return nil, err
	}
	return H{"ok": true}, nil
}

func postFilesDelete(r *http.Request) (any, error) {
	var req struct {
		Path string `json:"path"`
	}
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	clean, hostTarget, err := resolveSafeDataPath(req.Path, false)
	if err != nil {
		return nil, err
	}
	if filepath.Base(clean) == ".recycle" {
		return nil, bad("usa 'Vaciar papelera' en Recursos compartidos")
	}
	fi, err := os.Lstat(hostTarget)
	if err != nil {
		return nil, bad("elemento no encontrado")
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return nil, bad("no se permite operar sobre enlaces simbólicos")
	}
	if err := os.RemoveAll(hostTarget); err != nil {
		return nil, err
	}
	return H{"ok": true}, nil
}

func handleFilesUpload(w http.ResponseWriter, r *http.Request) {
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(15 * time.Minute))
	r.Body = http.MaxBytesReader(w, r.Body, 4<<30)

	mr, err := r.MultipartReader()
	if err != nil {
		writeJSON(w, 400, H{"error": "Petición multipart inválida"})
		return
	}

	dirParam := strings.TrimSpace(r.URL.Query().Get("dir"))
	uploaded := 0

	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			writeJSON(w, 400, H{"error": "Error leyendo subida: " + err.Error()})
			return
		}
		formName := part.FormName()
		if formName == "dir" {
			b, _ := io.ReadAll(io.LimitReader(part, 1024))
			part.Close()
			if dirParam == "" {
				dirParam = strings.TrimSpace(string(b))
			}
			continue
		}
		if formName != "file" {
			part.Close()
			continue
		}

		_, hostDir, err := resolveSafeDataPath(dirParam, true)
		if err != nil {
			part.Close()
			writeJSON(w, 400, H{"error": err.Error()})
			return
		}
		if fi, e := os.Lstat(hostDir); e != nil || !fi.IsDir() || fi.Mode()&os.ModeSymlink != 0 {
			part.Close()
			writeJSON(w, 400, H{"error": "Carpeta destino no disponible"})
			return
		}

		baseName := filepath.Base(strings.ReplaceAll(part.FileName(), "\\", "/"))
		safeName, err := validEntryName(baseName)
		if err != nil {
			part.Close()
			writeJSON(w, 400, H{"error": "Nombre de archivo inválido"})
			return
		}

		tmpFile, err := os.CreateTemp(hostDir, ".jn-up-*")
		if err != nil {
			part.Close()
			writeJSON(w, 500, H{"error": "Error creando archivo temporal: " + err.Error()})
			return
		}
		tmpPath := tmpFile.Name()
		_, cpErr := io.Copy(tmpFile, part)
		part.Close()
		clErr := tmpFile.Close()
		if cpErr != nil || clErr != nil {
			_ = os.Remove(tmpPath)
			writeJSON(w, 400, H{"error": "Error guardando archivo subido"})
			return
		}
		if !mock {
			if gid := lookupGID("users"); gid > 0 {
				_ = os.Chown(tmpPath, 0, gid)
			}
		}
		_ = os.Chmod(tmpPath, 0o664)
		finalPath := filepath.Join(hostDir, safeName)
		if err := os.Rename(tmpPath, finalPath); err != nil {
			_ = os.Remove(tmpPath)
			writeJSON(w, 500, H{"error": "Error guardando archivo final: " + err.Error()})
			return
		}
		uploaded++
	}

	if uploaded == 0 {
		writeJSON(w, 400, H{"error": "No se recibió ningún archivo 'file'"})
		return
	}
	writeJSON(w, 200, H{"ok": true, "uploaded": uploaded})
}

func handleFilesDownload(w http.ResponseWriter, r *http.Request) {
	_, hostPath, err := resolveSafeReadableDataPath(r.URL.Query().Get("path"), false)
	if err != nil {
		writeJSON(w, 400, H{"error": err.Error()})
		return
	}
	fi, err := os.Lstat(hostPath)
	if err != nil || fi.Mode()&os.ModeSymlink != 0 || fi.IsDir() {
		writeJSON(w, 404, H{"error": "Archivo no encontrado"})
		return
	}
	f, err := os.Open(hostPath)
	if err != nil {
		writeJSON(w, 404, H{"error": "No se puede abrir el archivo"})
		return
	}
	defer f.Close()

	base := filepath.Base(hostPath)
	safeDisp := strings.Map(func(c rune) rune {
		if c < 32 || c == '"' || c == '\\' || c == ';' {
			return '_'
		}
		return c
	}, base)
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", safeDisp))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(w, r, safeDisp, fi.ModTime(), f)
}

// ================================================================ TAREAS DE COPIA DE SEGURIDAD

type BackupJob struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Enabled    bool   `json:"enabled"`
	Src        string `json:"src"`
	DestType   string `json:"destType"` // local | usb | rsync
	Dest       string `json:"dest"`
	Mode       string `json:"mode"`     // copy | sync
	Schedule   string `json:"schedule"` // manual | hourly | daily | weekly
	Time       string `json:"time"`     // HH:MM
	LastRun    string `json:"lastRun"`
	LastStatus string `json:"lastStatus"` // idle | running | ok | error
	LastMsg    string `json:"lastMsg"`
}

var (
	backupMu      sync.Mutex
	usbMountMu    sync.Mutex
	backupJobs    []BackupJob
	backupLoaded  bool
	backupRunning = map[string]bool{}
	reUSBSubdir   = regexp.MustCompile(`^[a-zA-Z0-9._-]{1,64}$`)
	reRsyncDest   = regexp.MustCompile(`^([a-zA-Z0-9._-]+@)?[a-zA-Z0-9._:-]+::?[a-zA-Z0-9._/-]+$`)
)

func loadBackupJobsLocked() {
	if backupLoaded {
		return
	}
	backupLoaded = true
	if err := loadJSON("backup-jobs.json", &backupJobs); err != nil {
		backupJobs = []BackupJob{}
	}
}

func saveBackupJobsLocked() error {
	return saveJSON("backup-jobs.json", backupJobs)
}

func backupJobsCount() int {
	backupMu.Lock()
	defer backupMu.Unlock()
	loadBackupJobsLocked()
	n := 0
	for _, j := range backupJobs {
		if j.Enabled {
			n++
		}
	}
	return n
}

func getBackups(r *http.Request) (any, error) {
	backupMu.Lock()
	defer backupMu.Unlock()
	loadBackupJobsLocked()
	out := make([]BackupJob, len(backupJobs))
	copy(out, backupJobs)
	return H{"jobs": out, "mounts": dataMounts()}, nil
}

func validateBackupJob(j *BackupJob) error {
	j.Name = strings.TrimSpace(j.Name)
	if len(j.Name) < 1 || len(j.Name) > 48 || strings.ContainsAny(j.Name, "\r\n\x00") {
		return bad("nombre de tarea inválido (1-48 caracteres)")
	}
	srcClean, _, err := resolveSafeReadableDataPath(j.Src, true)
	if err != nil {
		return bad("origen inválido: %v", err)
	}
	j.Src = srcClean

	if j.Mode == "" {
		j.Mode = "copy"
	}
	if j.Mode != "copy" && j.Mode != "sync" {
		return bad("modo de copia inválido (usa 'copy' o 'sync')")
	}
	if j.Schedule == "" {
		j.Schedule = "manual"
	}
	if j.Schedule != "manual" && j.Schedule != "hourly" && j.Schedule != "daily" && j.Schedule != "weekly" {
		return bad("programación inválida (manual, hourly, daily o weekly)")
	}
	if j.Time == "" {
		j.Time = "03:00"
	}
	if !reHHMM.MatchString(j.Time) {
		return bad("hora de programación inválida (formato HH:MM)")
	}

	j.Dest = strings.TrimSpace(j.Dest)
	switch j.DestType {
	case "local":
		dstClean, _, err := resolveSafeDataPath(j.Dest, false)
		if err != nil {
			return bad("destino local inválido: %v", err)
		}
		if dstClean == srcClean || strings.HasPrefix(dstClean, srcClean+"/") {
			return bad("el destino local no puede ser igual ni subcarpeta del origen")
		}
		if j.Mode == "sync" && strings.HasPrefix(srcClean, dstClean+"/") {
			return bad("en modo espejo (sync --delete) el destino local no puede ser carpeta padre del origen")
		}
		j.Dest = dstClean
	case "usb":
		if j.Dest == "" {
			j.Dest = "jeconas-backup"
		}
		if !reUSBSubdir.MatchString(j.Dest) || j.Dest == "." || j.Dest == ".." {
			return bad("subcarpeta USB inválida (usa letras, números, . _ -)")
		}
	case "rsync":
		if strings.HasPrefix(j.Dest, "-") || strings.Contains(j.Dest, "..") ||
			strings.ContainsAny(j.Dest, "\r\n\x00;|&$`\"'\\") || !reRsyncDest.MatchString(j.Dest) {
			return bad("destino Rsync remoto inválido (ej: usuario@192.168.1.20:/backup)")
		}
	default:
		return bad("tipo de destino inválido (local, usb o rsync)")
	}
	return nil
}

func postBackupSave(r *http.Request) (any, error) {
	defer invalidateHomeCache()
	var req BackupJob
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	if err := validateBackupJob(&req); err != nil {
		return nil, err
	}

	backupMu.Lock()
	defer backupMu.Unlock()
	loadBackupJobsLocked()

	if req.ID == "" {
		if len(backupJobs) >= 32 {
			return nil, bad("máximo de 32 tareas de backup alcanzado")
		}
		req.ID = newID()
		req.LastStatus = "idle"
		backupJobs = append(backupJobs, req)
	} else {
		found := false
		for i, cur := range backupJobs {
			if cur.ID == req.ID {
				req.LastRun = cur.LastRun
				req.LastStatus = cur.LastStatus
				req.LastMsg = cur.LastMsg
				backupJobs[i] = req
				found = true
				break
			}
		}
		if !found {
			return nil, bad("tarea de backup no encontrada")
		}
	}
	if err := saveBackupJobsLocked(); err != nil {
		return nil, err
	}
	return H{"ok": true, "job": req}, nil
}

func postBackupDelete(r *http.Request) (any, error) {
	defer invalidateHomeCache()
	var req struct {
		ID string `json:"id"`
	}
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	backupMu.Lock()
	defer backupMu.Unlock()
	loadBackupJobsLocked()
	if backupRunning[req.ID] {
		return nil, bad("la tarea está ejecutándose actualmente")
	}
	var keep []BackupJob
	found := false
	for _, j := range backupJobs {
		if j.ID == req.ID {
			found = true
		} else {
			keep = append(keep, j)
		}
	}
	if !found {
		return nil, bad("tarea de backup no encontrada")
	}
	backupJobs = keep
	if err := saveBackupJobsLocked(); err != nil {
		return nil, err
	}
	return H{"ok": true}, nil
}

func hasRunningBackup() bool {
	backupMu.Lock()
	defer backupMu.Unlock()
	return len(backupRunning) > 0
}

func updateBackupJobResult(id, status, msg, lastRun string) {
	backupMu.Lock()
	defer backupMu.Unlock()
	delete(backupRunning, id)
	loadBackupJobsLocked()
	for i := range backupJobs {
		if backupJobs[i].ID == id {
			if lastRun != "" {
				backupJobs[i].LastRun = lastRun
			}
			backupJobs[i].LastStatus = status
			backupJobs[i].LastMsg = msg
			break
		}
	}
	_ = saveBackupJobsLocked()
}

func runBackupJob(id string) {
	backupMu.Lock()
	loadBackupJobsLocked()
	var job *BackupJob
	for i := range backupJobs {
		if backupJobs[i].ID == id {
			c := backupJobs[i]
			job = &c
			if backupRunning[id] {
				backupMu.Unlock()
				return
			}
			backupRunning[id] = true
			backupJobs[i].LastStatus = "running"
			backupJobs[i].LastMsg = "Ejecutando copia..."
			_ = saveBackupJobsLocked()
			break
		}
	}
	backupMu.Unlock()
	if job == nil {
		return
	}

	nowStr := time.Now().Format("2006-01-02 15:04")
	if mock {
		time.Sleep(1 * time.Second)
		logCmd("mock backup [" + job.Name + "]: " + job.Src + " -> " + job.Dest)
		updateBackupJobResult(id, "ok", "Copia simulada completada ("+job.Mode+")", nowStr)
		return
	}

	srcClean, srcHost, err := resolveSafeReadableDataPath(job.Src, true)
	if err != nil || !isOnNonRootMount(srcClean) || hasSymlinkComponent(fsRoot, srcHost) {
		updateBackupJobResult(id, "error", "Origen inválido o con enlaces simbólicos: "+job.Src, nowStr)
		return
	}
	srcFi, err := os.Lstat(srcHost)
	if err != nil || srcFi.Mode()&os.ModeSymlink != 0 || !srcFi.IsDir() {
		updateBackupJobResult(id, "error", "Origen inaccesible o no es un directorio real: "+job.Src, nowStr)
		return
	}
	srcReal, err := filepath.EvalSymlinks(srcHost)
	if err != nil {
		updateBackupJobResult(id, "error", "Origen inválido: "+err.Error(), nowStr)
		return
	}

	destTarget := job.Dest
	if job.DestType == "local" {
		dstClean, dstHost, err := resolveSafeDataPath(job.Dest, false)
		if err != nil || dstClean == srcClean || strings.HasPrefix(dstClean, srcClean+"/") || (job.Mode == "sync" && strings.HasPrefix(srcClean, dstClean+"/")) || hasSymlinkComponent(fsRoot, dstHost) {
			updateBackupJobResult(id, "error", "Destino local inválido: "+job.Dest, nowStr)
			return
		}
		if err := os.MkdirAll(dstHost, 0o775); err != nil {
			updateBackupJobResult(id, "error", err.Error(), nowStr)
			return
		}
		if hasSymlinkComponent(fsRoot, dstHost) {
			updateBackupJobResult(id, "error", "Destino local contiene enlace simbólico: "+job.Dest, nowStr)
			return
		}
		dstReal, err := filepath.EvalSymlinks(dstHost)
		if err != nil || dstReal == srcReal || strings.HasPrefix(dstReal, srcReal+string(os.PathSeparator)) || (job.Mode == "sync" && strings.HasPrefix(srcReal, dstReal+string(os.PathSeparator))) {
			updateBackupJobResult(id, "error", "Destino local inválido tras validación de ruta real: "+job.Dest, nowStr)
			return
		}
		destTarget = strings.TrimSuffix(dstReal, "/") + "/"
	} else if job.DestType == "usb" {
		if !reUSBSubdir.MatchString(job.Dest) || job.Dest == "." || job.Dest == ".." {
			updateBackupJobResult(id, "error", "Subcarpeta USB inválida: "+job.Dest, nowStr)
			return
		}
		usbMountMu.Lock()
		defer usbMountMu.Unlock()
		var part, existingMnt string
		for _, d := range lsblk() {
			if d.Tran != "usb" {
				continue
			}
			for _, ch := range d.Children {
				if ch.Fstype != "" && ch.Fstype != "swap" {
					part, existingMnt = "/dev/"+ch.Name, ch.Mountpoint
					break
				}
			}
			if part == "" && d.Fstype != "" && d.Fstype != "swap" {
				part, existingMnt = "/dev/"+d.Name, d.Mountpoint
			}
			if part != "" {
				break
			}
		}
		if part == "" {
			updateBackupJobResult(id, "error", "No hay disco USB conectado", nowStr)
			return
		}
		usbMnt := existingMnt
		if usbMnt == "" {
			usbMnt = "/mnt/usb-backup-job"
			_ = os.MkdirAll(usbMnt, 0o755)
			if _, err := run("mount", "-o", "rw,nosuid,nodev,noexec", part, usbMnt); err != nil {
				updateBackupJobResult(id, "error", "Error montando USB: "+err.Error(), nowStr)
				return
			}
			defer func() {
				_, _ = run("sync")
				_, _ = run("umount", usbMnt)
			}()
		}
		usbDst := filepath.Join(usbMnt, job.Dest)
		if hasSymlinkComponent(usbMnt, usbDst) {
			updateBackupJobResult(id, "error", "Destino USB contiene enlaces simbólicos no permitidos", nowStr)
			return
		}
		if err := os.MkdirAll(usbDst, 0o775); err != nil {
			updateBackupJobResult(id, "error", err.Error(), nowStr)
			return
		}
		if hasSymlinkComponent(usbMnt, usbDst) {
			updateBackupJobResult(id, "error", "Destino USB inválido tras crear directorio", nowStr)
			return
		}
		usbMntReal, err1 := filepath.EvalSymlinks(usbMnt)
		usbDstReal, err2 := filepath.EvalSymlinks(usbDst)
		if err1 != nil || err2 != nil || (usbDstReal != usbMntReal && !strings.HasPrefix(usbDstReal, usbMntReal+string(os.PathSeparator))) {
			updateBackupJobResult(id, "error", "Destino USB escapa del montaje USB", nowStr)
			return
		}
		destTarget = strings.TrimSuffix(usbDstReal, "/") + "/"
	} else if job.DestType == "rsync" {
		if strings.HasPrefix(job.Dest, "-") || strings.Contains(job.Dest, "..") ||
			strings.ContainsAny(job.Dest, "\r\n\x00;|&$`\"'\\") || !reRsyncDest.MatchString(job.Dest) {
			updateBackupJobResult(id, "error", "Destino Rsync remoto inválido: "+job.Dest, nowStr)
			return
		}
	}

	args := []string{"-rt", "--no-links", "--no-devices", "--no-specials"}
	if job.Mode == "sync" {
		args = append(args, "--delete")
	}
	args = append(args, "--", strings.TrimSuffix(srcReal, "/")+"/", destTarget)
	if _, err := runCtx(6*time.Hour, "", "rsync", args...); err != nil {
		updateBackupJobResult(id, "error", err.Error(), nowStr)
		return
	}
	logCmd("backup [" + job.Name + "] OK -> " + destTarget)
	updateBackupJobResult(id, "ok", "Completado ("+job.Mode+")", nowStr)
}

func postBackupRun(r *http.Request) (any, error) {
	var req struct {
		ID string `json:"id"`
	}
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	backupMu.Lock()
	loadBackupJobsLocked()
	var found bool
	for _, j := range backupJobs {
		if j.ID == req.ID {
			found = true
			break
		}
	}
	already := backupRunning[req.ID]
	backupMu.Unlock()
	if !found {
		return nil, bad("tarea de backup no encontrada")
	}
	if already {
		return nil, bad("esta tarea ya está en ejecución")
	}
	go runBackupJob(req.ID)
	return H{"ok": true, "msg": "Tarea de copia iniciada"}, nil
}

func backupSchedulerLoop() {
	if mock {
		return
	}
	for {
		time.Sleep(30 * time.Second)
		now := time.Now()
		hm := now.Format("15:04")
		today := now.Format("2006-01-02")
		thisHour := now.Format("2006-01-02 15")

		var toRun []string
		backupMu.Lock()
		loadBackupJobsLocked()
		for _, j := range backupJobs {
			if !j.Enabled || j.Schedule == "manual" || backupRunning[j.ID] {
				continue
			}
			due := false
			switch j.Schedule {
			case "hourly":
				if now.Minute() == 0 && !strings.HasPrefix(j.LastRun, thisHour) {
					due = true
				}
			case "daily":
				if hm == j.Time && !strings.HasPrefix(j.LastRun, today) {
					due = true
				}
			case "weekly":
				if now.Weekday() == time.Sunday && hm == j.Time && !strings.HasPrefix(j.LastRun, today) {
					due = true
				}
			}
			if due {
				toRun = append(toRun, j.ID)
			}
		}
		backupMu.Unlock()

		for _, id := range toRun {
			go runBackupJob(id)
		}
	}
}
