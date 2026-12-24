package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/md5"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

type SystemdUnit struct {
	Name        string `json:"name"`
	LoadState   string `json:"loadState"`
	ActiveState string `json:"activeState"`
	SubState    string `json:"subState"`
	Description string `json:"description"`
	Enabled     bool   `json:"enabled"`
}

var keyServices = []string{
	"jeconas-panel",
	"smbd",
	"nmbd",
	"nfs-server",
	"vsftpd",
	"rsync",
	"ssh",
	"systemd-timesyncd",
	"systemd-resolved",
	"smartmontools",
	"mdmonitor",
	"jeconas-pppoe",
	"jeconas-router",
	"rustdesk-hbbs",
	"rustdesk-hbbr",
	"airdcppd",
	"transmission-daemon",
}

func parseServicesShowOutput(out string) map[string]SystemdUnit {
	res := map[string]SystemdUnit{}
	norm := strings.ReplaceAll(out, "\r\n", "\n")
	for _, block := range strings.Split(norm, "\n\n") {
		block = strings.TrimSpace(block)
		if block == "" {
			continue
		}
		var u SystemdUnit
		id := ""
		for _, line := range strings.Split(block, "\n") {
			parts := strings.SplitN(strings.TrimSpace(line), "=", 2)
			if len(parts) != 2 {
				continue
			}
			switch parts[0] {
			case "Id":
				id = strings.TrimSpace(parts[1])
			case "LoadState":
				u.LoadState = strings.TrimSpace(parts[1])
			case "ActiveState":
				u.ActiveState = strings.TrimSpace(parts[1])
			case "SubState":
				u.SubState = strings.TrimSpace(parts[1])
			case "Description":
				u.Description = strings.TrimSpace(parts[1])
			case "UnitFileState":
				u.Enabled = strings.TrimSpace(parts[1]) == "enabled"
			}
		}
		if id != "" {
			res[id] = u
			res[strings.TrimSuffix(id, ".service")] = u
		}
	}
	return res
}

func normalizeRouterServiceState(u *SystemdUnit, hasRouterNft bool) {
	if !hasRouterNft {
		u.ActiveState = "inactive"
		u.SubState = "dead"
	}
}

func getServices(r *http.Request) (any, error) {
	if mock {
		return H{"services": mockServices()}, nil
	}
	unitArgs := make([]string, 0, 3+len(keyServices))
	unitArgs = append(unitArgs, "show", "--no-pager", "--property=Id,LoadState,ActiveState,SubState,Description,UnitFileState")
	for _, svc := range keyServices {
		unitName := svc
		if !strings.Contains(svc, ".") {
			unitName += ".service"
		}
		unitArgs = append(unitArgs, unitName)
	}
	out, _ := run("systemctl", unitArgs...)
	parsed := parseServicesShowOutput(out)
	_, errRouter := os.Stat(sysPath("/etc/jeconas/router.nft"))
	hasRouterNft := errRouter == nil
	units := make([]SystemdUnit, 0, len(keyServices))
	for _, svc := range keyServices {
		u, ok := parsed[svc]
		if !ok {
			u = parsed[svc+".service"]
		}
		u.Name = svc
		if svc == "jeconas-router" {
			normalizeRouterServiceState(&u, hasRouterNft)
		}
		units = append(units, u)
	}
	return H{"services": units}, nil
}

func postService(r *http.Request) (any, error) {
	defer invalidateHomeCache()
	var req struct {
		Name   string `json:"name"`
		Action string `json:"action"` // start, stop, restart, enable, disable
	}
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}

	validAction := map[string]bool{"start": true, "stop": true, "restart": true, "enable": true, "disable": true}
	if !validAction[req.Action] {
		return nil, bad("Acción inválida")
	}
	allowedSvc := false
	for _, s := range keyServices {
		if s == req.Name {
			allowedSvc = true
			break
		}
	}
	if !allowedSvc {
		return nil, bad("Servicio no permitido: %s", req.Name)
	}
	if req.Name == "jeconas-panel" && (req.Action == "stop" || req.Action == "disable") {
		return nil, bad("No se puede detener ni deshabilitar jeconas-panel desde la web")
	}

	if mock {
		mockServiceAction(req.Name, req.Action)
		return H{"ok": true}, nil
	}

	unit := req.Name
	if !strings.Contains(unit, ".") {
		unit += ".service"
	}

	var err error
	_ = withRaidResyncThrottled(func() error {
		_, err = runCtx(120*time.Second, "", "systemctl", req.Action, "--", unit)
		if req.Name == "nfs-server" && (req.Action == "stop" || req.Action == "disable") {
			stopNFSCompanionServices()
		}
		return err
	})
	return H{"ok": err == nil}, err
}

var logStreamSem = make(chan struct{}, 4)

// Logs en vivo con SSE (Server-Sent Events), acotado a 4 sesiones simultáneas
func handleLogStream(w http.ResponseWriter, r *http.Request) {
	select {
	case logStreamSem <- struct{}{}:
		defer func() { <-logStreamSem }()
	default:
		http.Error(w, "Demasiados visores de logs activos (máx. 4)", http.StatusTooManyRequests)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "Streaming no soportado", http.StatusInternalServerError)
		return
	}

	flusher.Flush()

	if mock {
		lines := []string{
			"kernel: [0.000000] Booting Linux 6.18.63-jeconas on physical CPU 0x0 (Marvell Armada 370)",
			"systemd[1]: Reached target System Initialization.",
			"jeconas-panel[382]: JecoNAS panel " + Version + " escuchando en :80 (mock=true)",
			"smbd[412]: daemon started -- Samba 4.22",
			"wireguard: wg0 interface ready",
			"smartd[420]: Device: /dev/sda, [WDC WD40EFRX-68N], SMART health PASSED",
			"btrfs: volume /data scrub complete: 0 errors verified",
		}
		for _, l := range lines {
			fmt.Fprintf(w, "data: %s\n\n", l)
		}
		flusher.Flush()

		ticker := time.NewTicker(4 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-r.Context().Done():
				return
			case t := <-ticker.C:
				fmt.Fprintf(w, "data: %s jeconas-panel: heartbeat ok, thermal nominal\n\n", t.Format("15:04:05"))
				flusher.Flush()
			}
		}
	}

	ctx := r.Context()
	cmd := exec.CommandContext(ctx, "journalctl", "-f", "-n", "100", "-o", "short-iso")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		fmt.Fprintf(w, "data: Error iniciando journalctl: %v\n\n", err)
		flusher.Flush()
		return
	}

	if err := cmd.Start(); err != nil {
		fmt.Fprintf(w, "data: Error ejecutando journalctl: %v\n\n", err)
		flusher.Flush()
		return
	}
	defer func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}()

	buf := make([]byte, 4096)
	for {
		select {
		case <-ctx.Done():
			return
		default:
			n, err := stdout.Read(buf)
			if n > 0 {
				lines := strings.Split(string(buf[:n]), "\n")
				for _, line := range lines {
					if line != "" {
						fmt.Fprintf(w, "data: %s\n\n", line)
					}
				}
				flusher.Flush()
			}
			if err != nil {
				return
			}
		}
	}
}

type limitedBuffer struct {
	buf       bytes.Buffer
	max       int
	truncated bool
}

func (l *limitedBuffer) Write(p []byte) (int, error) {
	rem := l.max - l.buf.Len()
	if rem > 0 {
		if len(p) > rem {
			l.buf.Write(p[:rem])
			l.truncated = true
		} else {
			l.buf.Write(p)
		}
	} else {
		l.truncated = true
	}
	return len(p), nil
}

// postConsoleExec: ejecuta comandos de consola desde el panel (con cwd persistente, timeout 30s y tope 64 KB RAM)
func postConsoleExec(r *http.Request) (any, error) {
	var req struct {
		Cmd string `json:"cmd"`
		Cwd string `json:"cwd"`
	}
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	cmdline := strings.TrimSpace(req.Cmd)
	if cmdline == "" {
		return H{"output": "", "cwd": req.Cwd, "code": 0}, nil
	}
	cwd := req.Cwd
	if cwd == "" || !filepath.IsAbs(cwd) {
		cwd = "/root"
	}
	logCmd("console: " + cmdline)

	if mock {
		return mockConsoleExec(cmdline, cwd), nil
	}

	// Manejar 'cd <ruta>' solo si es un comando simple sin encadenar (&&, ||, ;, |)
	if (cmdline == "cd" || strings.HasPrefix(cmdline, "cd ")) && !strings.ContainsAny(cmdline, "&;|`\n") {
		target := strings.TrimSpace(strings.TrimPrefix(cmdline, "cd"))
		if target == "" || target == "~" {
			target = "/root"
		} else if !filepath.IsAbs(target) {
			target = filepath.Clean(filepath.Join(cwd, target))
		}
		if st, err := os.Stat(target); err != nil || !st.IsDir() {
			return H{"output": fmt.Sprintf("bash: cd: %s: No existe el directorio\n", target), "cwd": cwd, "code": 1}, nil
		}
		return H{"output": "", "cwd": target, "code": 0}, nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/bin/bash", "-c", cmdline)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process != nil {
			return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
		return nil
	}
	cmd.WaitDelay = 2 * time.Second
	cmd.Dir = cwd
	cmd.Env = append(os.Environ(), "TERM=dumb", "LC_ALL=C")
	out := &limitedBuffer{max: 65536}
	cmd.Stdout = out
	cmd.Stderr = out
	err := cmd.Run()
	code := 0
	if err != nil {
		code = 1
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		}
	}
	res := out.buf.String()
	if out.truncated {
		res += "\n... [salida truncada a 64 KB]\n"
	}
	return H{"output": res, "cwd": cwd, "code": code}, nil
}

// ---------------------------------------------------------------- Actualización de Firmware (.img / .tar.gz en PC)

type pcUpdateManifest struct {
	Product        string `json:"product"`
	Version        string `json:"version"`
	Arch           string `json:"arch"`
	Descr          string `json:"descr"`
	Time           int64  `json:"time"`
	PanelSha256    string `json:"panelSha256"`
	WinDriveSha256    string `json:"winDriveSha256"`
	WinRustDeskSha256 string `json:"winRustDeskSha256,omitempty"`
	WinSyncVersion    string `json:"winSyncVersion,omitempty"`
}

var (
	reSHA256Hex = regexp.MustCompile(`^[0-9a-fA-F]{64}$`)
	reSemVer    = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+([+-][0-9A-Za-z.-]+)?$`)
)

func atomicInstallFile(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dst + ".new"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := out.Chmod(mode); err != nil {
		out.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := out.Sync(); err != nil {
		out.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, dst)
}

func verifyPCUpdateArchive(tgzPath, extractDir string) (*pcUpdateManifest, []string, error) {
	f, err := os.Open(tgzPath)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return nil, nil, bad("Paquete .jup inválido: %v", err)
	}
	defer gz.Close()

	tr := tar.NewReader(gz)
	var man *pcUpdateManifest
	seen := map[string]bool{}
	var files []string
	var panelHead []byte
	var panelSha, exeSha, rdExeSha string
	var hasPanel bool
	const maxEntry = 48 << 20

	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, nil, bad("Contenido tar.gz corrupto: %v", err)
		}
		if strings.HasPrefix(hdr.Name, "/") || strings.Contains(hdr.Name, "..") {
			return nil, nil, bad("Ruta inválida en el paquete: %s", hdr.Name)
		}
		if hdr.Typeflag == tar.TypeDir {
			continue
		}
		if hdr.Typeflag != tar.TypeReg {
			return nil, nil, bad("Tipo de entrada no permitido en paquete: %s", hdr.Name)
		}
		if hdr.Size <= 0 || hdr.Size > maxEntry {
			return nil, nil, bad("Tamaño inválido para %s", hdr.Name)
		}
		base := filepath.Base(hdr.Name)
		if seen[base] {
			return nil, nil, bad("Entrada duplicada en paquete: %s", base)
		}
		seen[base] = true
		files = append(files, base)

		switch base {
		case "manifest.json":
			b, err := io.ReadAll(io.LimitReader(tr, 64<<10))
			if err != nil {
				return nil, nil, bad("Error leyendo manifest.json")
			}
			var m pcUpdateManifest
			if err := json.Unmarshal(b, &m); err != nil {
				return nil, nil, bad("manifest.json inválido: %v", err)
			}
			man = &m
		case "jeconas-panel", "JecoNAS-Sync-Setup.exe", "JecoBackUpDrive-Setup.exe", "JecoNAS-RustDesk-Setup.exe":
			h := sha256.New()
			var dst *os.File
			if extractDir != "" {
				mode := os.FileMode(0o644)
				if base == "jeconas-panel" {
					mode = 0o755
				}
				dst, err = os.OpenFile(filepath.Join(extractDir, base), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
				if err != nil {
					return nil, nil, err
				}
			}
			var head [64]byte
			hn := 0
			buf := make([]byte, 32*1024)
			for {
				nr, rerr := tr.Read(buf)
				if nr > 0 {
					chunk := buf[:nr]
					if hn < len(head) {
						cp := copy(head[hn:], chunk)
						hn += cp
					}
					_, _ = h.Write(chunk)
					if dst != nil {
						if _, werr := dst.Write(chunk); werr != nil {
							dst.Close()
							return nil, nil, werr
						}
					}
				}
				if rerr == io.EOF {
					break
				}
				if rerr != nil {
					if dst != nil {
						dst.Close()
					}
					return nil, nil, bad("Error leyendo %s: %v", base, rerr)
				}
			}
			if dst != nil {
				_ = dst.Sync()
				dst.Close()
			}
			sum := hex.EncodeToString(h.Sum(nil))
			switch base {
			case "jeconas-panel":
				hasPanel = true
				panelHead = head[:hn]
				panelSha = sum
			case "JecoNAS-Sync-Setup.exe", "JecoBackUpDrive-Setup.exe":
				exeSha = sum
			case "JecoNAS-RustDesk-Setup.exe":
				rdExeSha = sum
			}
		default:
			if _, err := io.Copy(io.Discard, io.LimitReader(tr, maxEntry)); err != nil {
				return nil, nil, err
			}
		}
	}

	if man == nil {
		return nil, nil, bad("Falta manifest.json en el paquete")
	}
	if man.Product != "JecoNAS" {
		return nil, nil, bad("Producto incompatible: %s", man.Product)
	}
	if man.Arch != "amd64" {
		return nil, nil, bad("Arquitectura incompatible: %s (se requiere 'amd64')", man.Arch)
	}
	if !reSemVer.MatchString(man.Version) {
		return nil, nil, bad("Versión inválida en manifest.json: %s", man.Version)
	}
	if !reSHA256Hex.MatchString(man.PanelSha256) {
		return nil, nil, bad("panelSha256 inválido en manifest.json")
	}
	if !hasPanel {
		return nil, nil, bad("Falta el binario 'jeconas-panel' en el paquete")
	}
	if !isValidAMD64ELFBytes(panelHead) {
		return nil, nil, bad("El binario 'jeconas-panel' no es un ELF x86-64 válido")
	}
	if !strings.EqualFold(panelSha, man.PanelSha256) {
		return nil, nil, bad("SHA-256 de jeconas-panel inválido: esperado=%s, calculado=%s", man.PanelSha256, panelSha)
	}
	if man.WinDriveSha256 != "" {
		if exeSha == "" || !strings.EqualFold(exeSha, man.WinDriveSha256) {
			return nil, nil, bad("SHA-256 de JecoNAS-Sync-Setup.exe inválido o archivo ausente")
		}
	}
	if man.WinRustDeskSha256 != "" {
		if rdExeSha == "" || !strings.EqualFold(rdExeSha, man.WinRustDeskSha256) {
			return nil, nil, bad("SHA-256 de JecoNAS-RustDesk-Setup.exe inválido o archivo ausente")
		}
	}
	return man, files, nil
}

type FWHeader struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	Time    int64  `json:"time"`
	Size    int64  `json:"size"`
	MD5     string `json:"md5"`
	Arch    string `json:"arch"`
	Descr   string `json:"descr"`
}

type FWStagedInfo struct {
	Header        FWHeader `json:"header"`
	CalculatedMD5 string   `json:"calculatedMd5"`
	ValidMD5      bool     `json:"validMd5"`
	TotalSize     int64    `json:"totalSize"`
	TarFiles      []string `json:"tarFiles"`
	Ready         bool     `json:"ready"`
	UploadedAt    string   `json:"uploadedAt"`
}

var (
	fwMu     sync.Mutex
	fwStaged *FWStagedInfo
)

var (
	reFWVal  = regexp.MustCompile(`^[A-Za-z0-9._ -]{1,64}$`)
	reMD5Hex = regexp.MustCompile(`^[0-9a-fA-F]{32}$`)
)

func parseNetgearHeader(b []byte) (*FWHeader, error) {
	if len(b) < 16384 {
		return nil, bad("Cabecera incompleta (<16KB)")
	}
	idx := bytes.IndexByte(b, 0)
	if idx < 0 || idx > 1024 {
		idx = 1024
	}
	txt := string(b[:idx])
	if !strings.HasPrefix(txt, "info::") {
		return nil, bad("Formato de cabecera Netgear inválido (falta 'info::')")
	}

	h := &FWHeader{}
	pairs := strings.Split(strings.TrimPrefix(txt, "info::"), ",")
	for _, p := range pairs {
		kv := strings.SplitN(strings.TrimSpace(p), "=", 2)
		if len(kv) == 2 {
			k, v := kv[0], kv[1]
			switch k {
			case "name":
				h.Name = v
			case "version":
				h.Version = v
			case "time":
				h.Time, _ = strconv.ParseInt(v, 10, 64)
			case "size":
				h.Size, _ = strconv.ParseInt(v, 10, 64)
			case "md5sum":
				h.MD5 = v
			case "arch":
				h.Arch = v
			case "descr":
				h.Descr = v
			}
		}
	}

	// Version real JecoNAS (1.x.x) en linea aparte: la de info:: es la fija de compatibilidad (7.0.0)
	if j := bytes.Index(b[:2048], []byte("jeconas::version=")); j >= 0 {
		rest := b[j+len("jeconas::version=") : 2048]
		if e := bytes.IndexAny(rest, "\n\x00,"); e > 0 {
			if v := string(rest[:e]); reFWVal.MatchString(v) {
				h.Version = v
			}
		}
	}
	if h.Version == "" || !reMD5Hex.MatchString(h.MD5) {
		return nil, bad("Cabecera corrupta o MD5 inválido")
	}
	if !reFWVal.MatchString(h.Version) || (h.Name != "" && !reFWVal.MatchString(h.Name)) || (h.Descr != "" && !reFWVal.MatchString(h.Descr)) || (h.Arch != "" && !reFWVal.MatchString(h.Arch)) {
		return nil, bad("Caracteres no permitidos en la cabecera del firmware")
	}
	return h, nil
}

func handleFWUpload(w http.ResponseWriter, r *http.Request) {
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(10 * time.Minute))
	fwMu.Lock()
	defer fwMu.Unlock()

	// Limite estricto 128 MiB y lectura en streaming (cero buffering de 160 MiB en RAM)
	r.Body = http.MaxBytesReader(w, r.Body, 128<<20)
	mr, err := r.MultipartReader()
	if err != nil {
		writeJSON(w, 400, H{"error": "Petición multipart inválida"})
		return
	}
	var part io.ReadCloser
	var origName string
	for {
		p, e := mr.NextPart()
		if e == io.EOF {
			break
		}
		if e != nil {
			writeJSON(w, 400, H{"error": "Error leyendo subida: " + e.Error()})
			return
		}
		if p.FormName() == "firmware" {
			part = p
			origName = p.FileName()
			break
		}
		p.Close()
	}
	if part == nil {
		writeJSON(w, 400, H{"error": "No se recibió archivo 'firmware'"})
		return
	}
	defer part.Close()
	clearStagedFWLocked()

	lcdFlashMessage("Firmware .img", "Subiendo...", 10*time.Minute)
	fwOK := false
	defer func() {
		if !fwOK {
			lcdFlashMessage("Firmware ERROR", "Imagen invalida", 15*time.Second)
		}
	}()

	if platformName() == "pc" {
		tmp, err := os.CreateTemp(dataDir, ".pc-up-*.tar.gz")
		if err != nil {
			writeJSON(w, 500, H{"error": "Error creando archivo temporal: " + err.Error()})
			return
		}
		tmpPath := tmp.Name()
		_ = tmp.Chmod(0o600)
		written, err := io.Copy(tmp, io.LimitReader(part, 64<<20))
		_ = tmp.Sync()
		tmp.Close()
		if err != nil || written == 0 {
			os.Remove(tmpPath)
			writeJSON(w, 400, H{"error": "Error recibiendo paquete .tar.gz"})
			return
		}
		man, files, err := verifyPCUpdateArchive(tmpPath, "")
		if err != nil {
			os.Remove(tmpPath)
			writeJSON(w, 400, H{"error": err.Error()})
			return
		}
		destTGZ := filepath.Join(dataDir, "staged_update.tar.gz")
		if err := os.Rename(tmpPath, destTGZ); err != nil {
			os.Remove(tmpPath)
			writeJSON(w, 500, H{"error": "Error guardando paquete staged: " + err.Error()})
			return
		}
		fwStaged = &FWStagedInfo{
			Header: FWHeader{
				Name:    man.Product,
				Version: man.Version,
				Time:    man.Time,
				Size:    written,
				MD5:     man.PanelSha256,
				Arch:    man.Arch,
				Descr:   man.Descr,
			},
			CalculatedMD5: man.PanelSha256,
			ValidMD5:      true,
			TotalSize:     written,
			TarFiles:      files,
			Ready:         true,
			UploadedAt:    time.Now().Format("2006-01-02 15:04:05"),
		}
		fwOK = true
		writeJSON(w, 200, H{"ok": true, "filename": filepath.Base(origName), "staged": fwStaged})
		return
	}

	dest, err := os.CreateTemp(dataDir, ".fw-upload-*.tmp")
	if err != nil {
		writeJSON(w, 500, H{"error": "Error creando archivo temporal: " + err.Error()})
		return
	}
	tmpPath := dest.Name()
	_ = dest.Chmod(0o600)
	cleanupTmp := func() {
		dest.Close()
		os.Remove(tmpPath)
	}

	headerBytes := make([]byte, 16384)
	n, err := io.ReadFull(part, headerBytes)
	if err != nil || n < 16384 {
		cleanupTmp()
		writeJSON(w, 400, H{"error": "La imagen es menor que la cabecera requerida de 16 KB"})
		return
	}

	fwHdr, err := parseNetgearHeader(headerBytes)
	if err != nil {
		cleanupTmp()
		writeJSON(w, 400, H{"error": err.Error()})
		return
	}

	if fwHdr.Arch != "arm" {
		cleanupTmp()
		writeJSON(w, 400, H{"error": fmt.Sprintf("Arquitectura incompatible: %s (se requiere 'arm')", fwHdr.Arch)})
		return
	}

	if _, err := dest.Write(headerBytes); err != nil {
		cleanupTmp()
		writeJSON(w, 500, H{"error": err.Error()})
		return
	}

	h := md5.New()
	mw := io.MultiWriter(dest, h)
	payloadSize, err := io.Copy(mw, part)
	if err != nil {
		cleanupTmp()
		writeJSON(w, 400, H{"error": "Error escribiendo payload (o tamaño excede 128 MiB): " + err.Error()})
		return
	}
	if err := dest.Sync(); err != nil {
		cleanupTmp()
		writeJSON(w, 500, H{"error": "Error sincronizando firmware temporal: " + err.Error()})
		return
	}
	if err := dest.Close(); err != nil {
		os.Remove(tmpPath)
		writeJSON(w, 500, H{"error": "Error cerrando firmware temporal: " + err.Error()})
		return
	}

	totalSize := int64(16384) + payloadSize
	calcMD5 := hex.EncodeToString(h.Sum(nil))
	validMD5 := strings.EqualFold(calcMD5, fwHdr.MD5)

	if !validMD5 {
		os.Remove(tmpPath)
		writeJSON(w, 400, H{
			"error": fmt.Sprintf("Firma MD5 inválida: esperado=%s, calculado=%s", fwHdr.MD5, calcMD5),
		})
		return
	}

	if fwHdr.Size <= 0 || fwHdr.Size != totalSize {
		os.Remove(tmpPath)
		writeJSON(w, 400, H{
			"error": fmt.Sprintf("Tamaño de imagen inconsistente: cabecera=%d, recibido=%d", fwHdr.Size, totalSize),
		})
		return
	}

	lcdFlashMessage("Firmware .img", "Verificando...", 5*time.Minute)
	staged, code, err := validateAndStageRN104FileWith(tmpPath, fwHdr, calcMD5, totalSize)
	if err != nil {
		os.Remove(tmpPath)
		writeJSON(w, code, H{"error": err.Error()})
		return
	}
	fwStaged = staged

	fwOK = true
	lcdFlashMessage("FW "+fwHdr.Version, "Listo instalar", 20*time.Second)

	writeJSON(w, 200, H{
		"ok":       true,
		"filename": filepath.Base(origName),
		"staged":   fwStaged,
	})
}

// validateAndStageRN104Image valida cabecera 16 KB, MD5, payload tar, csums.md5 y límites NAND de un .img RN104 y lo mueve a staged_update.img.
func validateAndStageRN104Image(imgPath string) (*FWStagedInfo, int, error) {
	f, err := os.Open(imgPath)
	if err != nil {
		return nil, 500, fmt.Errorf("error abriendo imagen %s: %w", imgPath, err)
	}
	headerBytes := make([]byte, 16384)
	n, err := io.ReadFull(f, headerBytes)
	if err != nil || n < 16384 {
		f.Close()
		return nil, 400, bad("La imagen es menor que la cabecera requerida de 16 KB")
	}
	fwHdr, err := parseNetgearHeader(headerBytes)
	if err != nil {
		f.Close()
		return nil, 400, err
	}
	if fwHdr.Arch != "arm" {
		f.Close()
		return nil, 400, bad("Arquitectura incompatible: %s (se requiere 'arm')", fwHdr.Arch)
	}
	h := md5.New()
	payloadSize, err := io.Copy(h, f)
	f.Close()
	if err != nil {
		return nil, 500, fmt.Errorf("error leyendo payload: %w", err)
	}
	totalSize := int64(16384) + payloadSize
	calcMD5 := hex.EncodeToString(h.Sum(nil))
	if !strings.EqualFold(calcMD5, fwHdr.MD5) {
		return nil, 400, bad("Firma MD5 inválida: esperado=%s, calculado=%s", fwHdr.MD5, calcMD5)
	}
	if fwHdr.Size <= 0 || fwHdr.Size != totalSize {
		return nil, 400, bad("Tamaño de imagen inconsistente: cabecera=%d, recibido=%d", fwHdr.Size, totalSize)
	}
	return validateAndStageRN104FileWith(imgPath, fwHdr, calcMD5, totalSize)
}

func validateAndStageRN104FileWith(tmpPath string, fwHdr *FWHeader, calcMD5 string, totalSize int64) (*FWStagedInfo, int, error) {
	destPath := filepath.Join(dataDir, "staged_update.img")
	var tarFiles []string
	fileMD5 := map[string]string{}
	fileSize := map[string]int64{}
	fileType := map[string]byte{}
	hardlinks := map[string]string{}
	var csumsTxt string

	fReopen, err := os.Open(tmpPath)
	if err != nil {
		return nil, 500, bad("Error verificando payload")
	}
	if _, err := fReopen.Seek(16384, io.SeekStart); err != nil {
		fReopen.Close()
		return nil, 500, bad("Error leyendo cabecera del payload")
	}
	tr := tar.NewReader(fReopen)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			fReopen.Close()
			return nil, 400, bad("Payload tar corrupto")
		}
		if strings.HasPrefix(hdr.Name, "/") || strings.Contains(hdr.Name, "..") {
			fReopen.Close()
			return nil, 400, bad("Ruta inválida dentro del payload tar")
		}
		if hdr.Typeflag != tar.TypeReg && hdr.Typeflag != tar.TypeLink {
			continue
		}
		cleanName := filepath.Base(hdr.Name)
		if _, dup := fileType[cleanName]; dup {
			fReopen.Close()
			return nil, 400, bad("Entrada duplicada en el payload tar: %s", cleanName)
		}
		fileType[cleanName] = hdr.Typeflag
		tarFiles = append(tarFiles, cleanName)
		if hdr.Typeflag == tar.TypeLink {
			hardlinks[cleanName] = filepath.Base(hdr.Linkname)
			continue
		}
		fileSize[cleanName] = hdr.Size
		if cleanName == "csums.md5" {
			b, err := io.ReadAll(io.LimitReader(tr, 64<<10))
			if err != nil {
				fReopen.Close()
				return nil, 400, bad("Error leyendo csums.md5 interno")
			}
			csumsTxt = string(b)
		} else {
			fh := md5.New()
			if _, err := io.Copy(fh, tr); err != nil {
				fReopen.Close()
				return nil, 400, bad("Error verificando integridad de %s", cleanName)
			}
			fileMD5[cleanName] = hex.EncodeToString(fh.Sum(nil))
		}
	}
	fReopen.Close()

	// Resolver hardlinks legítimos (ej. kernel.arm -> kernel)
	for name, target := range hardlinks {
		if md, ok := fileMD5[target]; ok {
			fileMD5[name] = md
			fileSize[name] = fileSize[target]
		}
	}

	for _, reqF := range []string{"csums.md5", "kernel", "initrd.gz", "root.tlz"} {
		if fileType[reqF] != tar.TypeReg || fileSize[reqF] <= 0 {
			return nil, 400, bad("Payload incompleto o inválido: '%s' ausente o vacío", reqF)
		}
	}
	if fileSize["kernel"] > 4*1024*1024 || fileSize["initrd.gz"] > 4*1024*1024 {
		return nil, 400, bad("kernel o initrd.gz supera el límite de 4 MiB del U-Boot RN104")
	}
	csumChecked := map[string]bool{}
	for _, line := range strings.Split(csumsTxt, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		f := strings.Fields(line)
		if len(f) != 2 || !reMD5Hex.MatchString(f[0]) {
			return nil, 400, bad("Formato inválido en csums.md5 interno")
		}
		expHash, fname := strings.ToLower(f[0]), filepath.Base(f[1])
		got, ok := fileMD5[fname]
		if !ok || got != expHash {
			return nil, 400, bad("Checksum interno csums.md5 inválido o ausente para %s", fname)
		}
		csumChecked[fname] = true
	}
	for _, reqF := range []string{"kernel", "initrd.gz", "root.tlz"} {
		if !csumChecked[reqF] {
			return nil, 400, bad("csums.md5 interno no incluye verificación para %s", reqF)
		}
	}
	if err := os.Rename(tmpPath, destPath); err != nil {
		return nil, 500, fmt.Errorf("Error finalizando imagen staged: %w", err)
	}
	return &FWStagedInfo{
		Header:        *fwHdr,
		CalculatedMD5: calcMD5,
		ValidMD5:      true,
		TotalSize:     totalSize,
		TarFiles:      tarFiles,
		Ready:         true,
		UploadedAt:    time.Now().Format("2006-01-02 15:04:05"),
	}, 200, nil
}

func getFWStatus(r *http.Request) (any, error) {
	fwMu.Lock()
	defer fwMu.Unlock()
	return H{"staged": fwStaged, "currentVersion": Version}, nil
}

func clearStagedFWLocked() {
	_ = os.Remove(filepath.Join(dataDir, "staged_update.img"))
	_ = os.Remove(filepath.Join(dataDir, "staged_update.tar.gz"))
	for _, pat := range []string{".fw-upload-*.tmp", ".pc-up-*.tar.gz", ".fw-online-*.tmp"} {
		if globs, _ := filepath.Glob(filepath.Join(dataDir, pat)); len(globs) > 0 {
			for _, g := range globs {
				_ = os.Remove(g)
			}
		}
	}
	fwStaged = nil
}

func postFWDiscard(r *http.Request) (any, error) {
	fwMu.Lock()
	defer fwMu.Unlock()
	clearStagedFWLocked()
	return H{"ok": true}, nil
}

// postFWApply: prepara la actualización compatible con el initrd y la NAND del ReadyNAS RN104.
// Si existen /dev/mtd2 y /dev/mtd3 y el initrd del RN104 busca /etc/.flash_update:
//  1. Copia la imagen verificada a /var/backups/current_os.img y apunta /etc/.flash_update hacia ella
//     (mecanismo nativo del initrd de Netgear RN104, que valida csums.md5 y flashea mtd2/mtd3/ubifs en arranque limpio).
//  2. Crea /.os_update, sincroniza discos y reinicia.
func postFWApply(r *http.Request) (any, error) {
	fwMu.Lock()
	defer fwMu.Unlock()
	if fwStaged == nil || !fwStaged.Ready {
		return nil, bad("No hay ninguna actualización válida cargada")
	}

	aptMu.Lock()
	aptBusy := aptState.Running
	aptMu.Unlock()
	if aptBusy {
		return nil, apiErr{409, "hay una operación de apt en curso"}
	}

	ver := fwStaged.Header.Version
	if platformName() == "pc" {
		stagedTGZ := filepath.Join(dataDir, "staged_update.tar.gz")
		exDir, err := os.MkdirTemp("/tmp", "jeconas-up-*")
		if err != nil {
			return nil, err
		}
		defer os.RemoveAll(exDir)
		man, _, err := verifyPCUpdateArchive(stagedTGZ, exDir)
		if err != nil {
			return nil, err
		}
		if err := atomicInstallFile(filepath.Join(exDir, "jeconas-panel"), "/usr/local/bin/jeconas-panel", 0o755); err != nil {
			return nil, fmt.Errorf("error instalando jeconas-panel: %w", err)
		}
		for _, candidate := range []string{"JecoNAS-Sync-Setup.exe", "JecoBackUpDrive-Setup.exe"} {
			exeSrc := filepath.Join(exDir, candidate)
			if _, err := os.Stat(exeSrc); err == nil {
				_ = os.MkdirAll("/usr/share/jeconas", 0o755)
				if err := atomicInstallFile(exeSrc, "/usr/share/jeconas/JecoNAS-Sync-Setup.exe", 0o644); err != nil {
					return nil, fmt.Errorf("error actualizando JecoNAS-Sync-Setup.exe: %w", err)
				}
				_ = os.Remove("/usr/share/jeconas/JecoBackUpDrive-Setup.exe")
				if reSemVer.MatchString(man.WinSyncVersion) {
					_ = writeFileAtomic(driveWinClientVersionPath, []byte(man.WinSyncVersion+"\n"), 0o644)
				}
				break
			}
		}
		rdSrc := filepath.Join(exDir, "JecoNAS-RustDesk-Setup.exe")
		if _, err := os.Stat(rdSrc); err == nil {
			_ = os.MkdirAll("/usr/share/jeconas", 0o755)
			if err := atomicInstallFile(rdSrc, "/usr/share/jeconas/JecoNAS-RustDesk-Setup.exe", 0o644); err != nil {
				return nil, fmt.Errorf("error actualizando JecoNAS-RustDesk-Setup.exe: %w", err)
			}
		}
		osRel := fmt.Sprintf("PRETTY_NAME=\"JecoNAS %s+amd64 (Debian 13 trixie)\"\nNAME=\"JecoNAS\"\nVERSION_ID=\"%s\"\nVERSION=\"%s+amd64\"\nID=jeconas\nID_LIKE=debian\nHOME_URL=\"https://github.com/Jecocha/JecoNAS\"\n", man.Version, man.Version, man.Version)
		_ = os.WriteFile("/etc/os-release", []byte(osRel), 0o644)
		_ = os.Remove(stagedTGZ)
		fwStaged = nil
		logCmd("Actualización x86-64 aplicada (v" + man.Version + "); reiniciando jeconas-panel.service")
		go func() {
			_, _ = run("sync")
			time.Sleep(1500 * time.Millisecond)
			_, _ = run("systemctl", "restart", "--no-block", "jeconas-panel.service")
		}()
		return H{"ok": true, "mode": "panel_restart", "msg": "Actualización JecoNAS " + man.Version + "+amd64 instalada. Reiniciando panel web (~5 s)..."}, nil
	}

	stagedFile := filepath.Join(dataDir, "staged_update.img")
	lcdFlashMessage("Instalando FW", "v"+ver+" Reinicio", 5*time.Minute)
	if mock {
		logCmd("Flasheo simulado RN104 (/etc/.flash_update) para firmware " + ver)
		return H{"ok": true, "msg": "Actualización " + ver + " programada en /etc/.flash_update (simulación). Reiniciando sistema..."}, nil
	}

	// Copiar y verificar errores de forma síncrona ANTES de escribir /etc/.flash_update y reiniciar
	if err := os.MkdirAll("/var/backups", 0o755); err != nil {
		return nil, fmt.Errorf("error creando /var/backups: %w", err)
	}
	targetImg := "/var/backups/current_os.img"
	if err := os.Rename(stagedFile, targetImg); err != nil {
		in, e1 := os.Open(stagedFile)
		if e1 != nil {
			return nil, fmt.Errorf("imagen staged no disponible: %w", e1)
		}
		out, e2 := os.OpenFile(targetImg, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
		if e2 != nil {
			in.Close()
			return nil, fmt.Errorf("error creando %s: %w", targetImg, e2)
		}
		_, e3 := io.Copy(out, in)
		e4 := out.Sync()
		e5 := out.Close()
		in.Close()
		if e3 != nil || e4 != nil || e5 != nil {
			os.Remove(targetImg)
			return nil, fmt.Errorf("error copiando firmware (posible falta de espacio): %v %v %v", e3, e4, e5)
		}
		_ = os.Remove(stagedFile)
	}
	if err := os.WriteFile("/etc/.flash_update", []byte(targetImg+"\n"), 0o644); err != nil {
		return nil, fmt.Errorf("error escribiendo /etc/.flash_update: %w", err)
	}
	if err := os.WriteFile("/.os_update", []byte("1\n"), 0o644); err != nil {
		_ = os.Remove("/etc/.flash_update")
		return nil, fmt.Errorf("error escribiendo /.os_update: %w", err)
	}
	fwStaged = nil
	logCmd("Actualización RN104 programada en /etc/.flash_update para firmware " + ver)

	go func() {
		_, _ = run("sync")
		time.Sleep(2 * time.Second)
		_, _ = run("systemctl", "reboot")
	}()

	return H{"ok": true, "msg": "Actualización " + ver + " verificada y programada en /etc/.flash_update. El NAS se reiniciará ahora."}, nil
}

func postSystemReset(r *http.Request) (any, error) {
	if platformName() == "pc" {
		return nil, bad("En PC x86-64 la reinstalación del sistema se realiza arrancando desde el USB instalador (.iso)")
	}
	var req struct {
		Mode    string `json:"mode"`    // os_reinstall | factory_reset
		Confirm string `json:"confirm"` // REINSTALAR | BORRAR TODO
	}
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	var flagFile, msg string
	switch req.Mode {
	case "os_reinstall":
		if req.Confirm != "REINSTALAR" {
			return nil, bad("confirmación inválida: debes escribir REINSTALAR")
		}
		flagFile = "/.os_reinstall"
		msg = "Reinstalación de sistema (/.os_reinstall) programada. Tus datos se conservarán; el NAS se reiniciará ahora."
	case "factory_reset":
		if req.Confirm != "BORRAR TODO" {
			return nil, bad("confirmación inválida: debes escribir BORRAR TODO")
		}
		flagFile = "/.os_install"
		msg = "Restablecimiento de fábrica (/.os_install) programado. Se borrarán todos los discos y RAIDs al reiniciar."
	default:
		return nil, bad("modo de restablecimiento inválido")
	}

	if !fwMu.TryLock() {
		return nil, apiErr{409, "hay una operación de firmware en curso"}
	}
	defer fwMu.Unlock()

	aptMu.Lock()
	aptBusy := aptState.Running
	aptMu.Unlock()
	if aptBusy {
		return nil, apiErr{409, "hay una operación de apt en curso"}
	}

	if req.Mode == "os_reinstall" {
		lcdFlashMessage("OS Reinstall", "Reiniciando...", 5*time.Minute)
	} else {
		lcdFlashMessage("Factory Reset", "Reiniciando...", 5*time.Minute)
	}

	if mock {
		logCmd("Restablecimiento simulado (" + req.Mode + " -> " + flagFile + ")")
		return H{"ok": true, "mode": req.Mode, "msg": msg + " (simulación)"}, nil
	}

	if err := os.WriteFile(flagFile, []byte("1\n"), 0o644); err != nil {
		return nil, fmt.Errorf("error escribiendo %s: %w", flagFile, err)
	}
	if req.Mode == "os_reinstall" {
		for _, jf := range []string{
			"auth.json", "bridge.json", "router.json", "router.nft",
			"firewall.json", "firewall.nft", "wireguard.json", "wg.json",
			"panel-ports.json", "ports.json", "rsyncd.secrets",
			"apps-installed.json", "rustdesk.json", "airdcpp.json", "transmission.json", "pppoe.json", "bond.json",
		} {
			_ = os.Remove(filepath.Join(dataDir, jf))
		}
		for _, sf := range []string{
			"/etc/systemd/system/airdcppd.service",
			"/etc/systemd/system/transmission-daemon.service",
			"/etc/systemd/system/rustdesk-hbbs.service",
			"/etc/systemd/system/rustdesk-hbbr.service",
			"/etc/systemd/system/multi-user.target.wants/jeconas-pppoe.service",
			"/etc/systemd/system/multi-user.target.wants/airdcppd.service",
			"/etc/systemd/system/multi-user.target.wants/transmission-daemon.service",
			"/etc/systemd/system/multi-user.target.wants/rustdesk-hbbs.service",
			"/etc/systemd/system/multi-user.target.wants/rustdesk-hbbr.service",
			"/etc/systemd/network/05-bond0.netdev",
			"/etc/systemd/network/06-bond0.network",
			"/etc/systemd/network/05-br0.netdev",
			"/etc/systemd/network/06-br0.network",
			"/etc/systemd/network/07-br0-eth0.network",
			"/etc/systemd/network/07-br0-eth1.network",
			"/etc/systemd/network/07-router-lan.network",
			"/etc/sysctl.d/98-jeconas-router.conf",
			"/etc/ppp/peers/jeconas-pppoe",
			"/etc/ppp/pap-secrets",
			"/etc/ppp/chap-secrets",
			"/etc/ppp/ip-up.d/98-jeconas-dns",
			"/etc/ppp/ip-down.d/98-jeconas-dns",
			"/etc/ppp/ip-up.d/99-jeconas-mss",
			"/etc/ppp/ip-down.d/99-jeconas-mss",
		} {
			_ = os.Remove(sf)
		}
		_ = os.RemoveAll("/etc/systemd/system/airdcppd.service.d")
		_, _ = run("nft", "delete", "table", "inet", "jeconas_fw")
		_, _ = run("nft", "delete", "table", "inet", "jeconas_router")
		_, _ = run("nft", "delete", "table", "inet", "jeconas_pppoe")
		for _, pat := range []string{"/etc/systemd/network/10-pppoe-vlan.*", "/etc/systemd/system/multi-user.target.wants/wg-quick@*.service", "/etc/wireguard/*.conf"} {
			if globs, _ := filepath.Glob(pat); len(globs) > 0 {
				for _, g := range globs {
					_ = os.Remove(g)
				}
			}
		}
		if dirs, _ := filepath.Glob("/etc/systemd/network/*.network.d"); len(dirs) > 0 {
			for _, d := range dirs {
				_ = os.RemoveAll(d)
			}
		}
	}
	logCmd("Restablecimiento programado: " + req.Mode + " (" + flagFile + ")")

	go func() {
		for _, svc := range []string{"rustdesk-hbbs", "rustdesk-hbbr", "airdcppd", "transmission-daemon", "smbd", "nmbd", "nfs-server", "vsftpd", "rsync"} {
			_, _ = run("systemctl", "stop", svc)
		}
		_, _ = run("sync")
		time.Sleep(2 * time.Second)
		_, _ = run("systemctl", "reboot")
	}()

	return H{"ok": true, "mode": req.Mode, "msg": msg}, nil
}

// ---------------------------------------------------------------- Backup / Restauración de Configuración

var backupPaths = []string{
	"/etc/jeconas",
	"/etc/wireguard",
	"/etc/samba/smb.conf",
	"/etc/exports",
	"/etc/rsyncd.conf",
	"/etc/vsftpd.conf",
	"/etc/systemd/network",
	"/etc/nut",
	"/etc/ppp",
}

func handleConfigBackup(w http.ResponseWriter, r *http.Request) {
	filename := fmt.Sprintf("jeconas-backup-%s.tar.gz", time.Now().Format("20060102-150405"))
	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Disposition", `attachment; filename="`+filename+`"`)
	_ = writeConfigBackupTarGz(w)
}

func writeConfigBackupTarGz(w io.Writer) error {
	gz := gzip.NewWriter(w)
	tw := tar.NewWriter(gz)

	addFile := func(realPath, tarName string) {
		info, err := os.Lstat(realPath)
		if err != nil || info.IsDir() || info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			return
		}
		base := filepath.Base(realPath)
		if base == "staged_update.img" || base == "staged_update.tar.gz" || base == "firewall.nft.check" ||
			(strings.HasPrefix(base, ".fw-upload-") && strings.HasSuffix(base, ".tmp")) ||
			(strings.HasPrefix(base, ".fw-online-") && strings.HasSuffix(base, ".tmp")) ||
			(strings.HasPrefix(base, ".pc-up-") && strings.HasSuffix(base, ".tar.gz")) {
			return
		}
		f, err := os.Open(realPath)
		if err != nil {
			return
		}
		defer f.Close()
		hdr, err := tar.FileInfoHeader(info, "")
		if err != nil {
			return
		}
		hdr.Name = strings.TrimPrefix(tarName, "/")
		if err := tw.WriteHeader(hdr); err == nil {
			_, _ = io.Copy(tw, f)
		}
	}

	// 1. Directorio de datos del panel (dataDir)
	_ = filepath.Walk(dataDir, func(p string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() || strings.Contains(p, "mockroot") {
			return nil
		}
		rel, _ := filepath.Rel(dataDir, p)
		addFile(p, filepath.ToSlash(filepath.Join("etc/jeconas", rel)))
		return nil
	})

	// 2. Ficheros de sistema
	for _, bp := range backupPaths[1:] {
		sp := sysPath(bp)
		info, err := os.Lstat(sp)
		if err != nil || info.Mode()&os.ModeSymlink != 0 {
			continue
		}
		if !info.IsDir() {
			addFile(sp, bp)
			continue
		}
		_ = filepath.Walk(sp, func(p string, fi os.FileInfo, err error) error {
			if err != nil || fi.IsDir() {
				return nil
			}
			rel, _ := filepath.Rel(sp, p)
			addFile(p, filepath.ToSlash(filepath.Join(bp, rel)))
			return nil
		})
	}
	if err := tw.Close(); err != nil {
		_ = gz.Close()
		return err
	}
	return gz.Close()
}

func safeRestoreMode(clean string) os.FileMode {
	switch {
	case strings.HasPrefix(clean, "/etc/jeconas/button-action.sh"):
		return 0o700
	case strings.HasPrefix(clean, "/etc/ppp/ip-up.d/"), strings.HasPrefix(clean, "/etc/ppp/ip-down.d/"):
		return 0o755
	case strings.HasPrefix(clean, "/etc/jeconas/"), strings.HasPrefix(clean, "/etc/wireguard/"),
		strings.HasSuffix(clean, "-secrets"):
		return 0o600
	case strings.HasPrefix(clean, "/etc/nut/"):
		return 0o640
	default:
		return 0o644
	}
}

func hasSymlinkComponent(root, target string) bool {
	cur := filepath.Clean(target)
	rootClean := filepath.Clean(root)
	for {
		if fi, err := os.Lstat(cur); err == nil && fi.Mode()&os.ModeSymlink != 0 {
			return true
		}
		if cur == rootClean || cur == "/" || cur == "." {
			break
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	return false
}

func handleConfigRestore(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 16<<20)
	if err := r.ParseMultipartForm(4 << 20); err != nil {
		writeJSON(w, 400, H{"error": "Archivo de backup inválido o demasiado grande (máx. 16 MB)"})
		return
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}
	file, _, err := r.FormFile("backup")
	if err != nil {
		writeJSON(w, 400, H{"error": "No se recibió el archivo 'backup'"})
		return
	}
	defer file.Close()

	gz, err := gzip.NewReader(file)
	if err != nil {
		writeJSON(w, 400, H{"error": "El archivo no es un .tar.gz válido"})
		return
	}
	defer gz.Close()

	const maxFiles = 200
	const maxEntries = 1000
	const maxTotalBytes int64 = 16 << 20
	// Limitar el flujo descomprimido ANTES de tar.NewReader para neutralizar bombas gzip en entradas omitidas
	tr := tar.NewReader(io.LimitReader(gz, maxTotalBytes+1))
	restored := 0
	inspected := 0
	var totalBytes int64
	authRestored := false
	dlnaRestored := false
	webdavRestored := false
	fwRestored := false
	tlsRestored := false
	devmodeRestored := false
	smbRestored := false
	nfsRestored := false
	ftpRestored := false
	rsyncRestored := false
	nutRestored := false
	netRestored := false

	for {
		inspected++
		if inspected > maxEntries {
			writeJSON(w, 400, H{"error": "Backup rechazado: demasiadas entradas en el archivo tar"})
			return
		}
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			writeJSON(w, 400, H{"error": "Error leyendo tar (o excede 16 MB descomprimidos): " + err.Error()})
			return
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		if restored >= maxFiles {
			writeJSON(w, 400, H{"error": "Backup rechazado: excede el máximo de archivos permitidos"})
			return
		}
		clean := filepath.Clean("/" + hdr.Name)
		allowed := false
		for _, p := range backupPaths {
			if clean == p || strings.HasPrefix(clean, p+"/") {
				allowed = true
				break
			}
		}
		if !allowed || strings.HasSuffix(clean, "staged_update.img") || strings.HasSuffix(clean, "staged_update.tar.gz") {
			continue
		}
		var dst, baseRoot string
		dirMode := os.FileMode(0o755)
		if strings.HasPrefix(clean, "/etc/jeconas/") {
			dst = filepath.Join(dataDir, strings.TrimPrefix(clean, "/etc/jeconas/"))
			baseRoot = dataDir
			dirMode = 0o700
		} else {
			dst = sysPath(clean)
			baseRoot = fsRoot
			if strings.HasPrefix(clean, "/etc/wireguard/") {
				dirMode = 0o700
			}
		}
		if hasSymlinkComponent(baseRoot, dst) {
			continue
		}
		_ = os.MkdirAll(filepath.Dir(dst), dirMode)
		b, err := io.ReadAll(io.LimitReader(tr, (2<<20)+1))
		if err != nil || len(b) > (2<<20) {
			continue
		}
		totalBytes += int64(len(b))
		if totalBytes > maxTotalBytes {
			writeJSON(w, 400, H{"error": "Backup rechazado: excede el límite total descomprimido (16 MB)"})
			return
		}
		mode := safeRestoreMode(clean)
		if err := os.WriteFile(dst, b, mode); err == nil {
			_ = os.Chmod(dst, mode)
			if !mock && strings.HasPrefix(clean, "/etc/nut/") {
				chownNutFile(dst)
			}
			switch clean {
			case "/etc/jeconas/auth.json":
				authRestored = true
			case "/etc/jeconas/dlna.json":
				dlnaRestored = true
			case "/etc/jeconas/webdav.json":
				webdavRestored = true
			case "/etc/jeconas/firewall.json", "/etc/jeconas/panel-ports.json":
				fwRestored = true
			case "/etc/jeconas/tls.crt", "/etc/jeconas/tls.key", "/etc/jeconas/acme.crt", "/etc/jeconas/acme.key", "/etc/jeconas/acme.json":
				tlsRestored = true
			case "/etc/jeconas/devmode.json":
				devmodeRestored = true
			case "/etc/samba/smb.conf":
				smbRestored = true
			case "/etc/exports":
				nfsRestored = true
			case "/etc/vsftpd.conf":
				ftpRestored = true
			case "/etc/rsyncd.conf":
				rsyncRestored = true
			}
			if strings.HasPrefix(clean, "/etc/nut/") {
				nutRestored = true
			}
			if strings.HasPrefix(clean, "/etc/systemd/network/") {
				netRestored = true
			}
			restored++
		}
	}
	// Recargar cachés en memoria (y credenciales/servicios si fueron restaurados)
	wgMu.Lock()
	wgLoaded = false
	wgMu.Unlock()
	sharesMu.Lock()
	sharesLoaded = false
	sharesMu.Unlock()
	backupMu.Lock()
	backupLoaded = false
	backupMu.Unlock()
	aptMu.Lock()
	aptCfgLoaded = false
	aptMu.Unlock()
	discMu.Lock()
	discLoaded = false
	discMu.Unlock()
	linksMu.Lock()
	linksLoaded = false
	publicLinks = nil
	clear(linkRangeGrants)
	linksMu.Unlock()
	cloudMu.Lock()
	cloudLoaded = false
	cloudState = cloudBackupState{}
	cloudMu.Unlock()
	fwOnlineMu.Lock()
	fwCheckLoaded = false
	fwCheckDataDir = ""
	fwOnlineLast = nil
	fwOnlineMu.Unlock()
	peerStateMu.Lock()
	shareSyncState = map[string]map[string]DriveManifestEntry{}
	peerStateMu.Unlock()
	driveMu.Lock()
	driveDevStatus = map[string]driveDevRuntime{}
	driveMu.Unlock()
	ddnsInit()
	if devmodeRestored {
		devLogInit()
	}
	invalidateHomeCache()

	if authRestored {
		authMu.Lock()
		_ = loadJSON("auth.json", &auth)
		clear(sessions)
		authMu.Unlock()
	}
	if tlsRestored {
		tlsCertMu.Lock()
		activeCert = nil
		tlsCertMu.Unlock()
		if !mock {
			_, _ = loadOrCreateCert()
		}
	}
	if dlnaRestored {
		dlnaOpMu.Lock()
		_ = restartDLNAService()
		dlnaOpMu.Unlock()
	}
	if webdavRestored {
		startOrReloadWebDAV()
	}
	if fwRestored {
		netFwMu.Lock()
		_ = applyFirewallLocked(loadFirewallConfig())
		netFwMu.Unlock()
	}
	if !mock {
		go func() {
			if smbRestored {
				_, _ = run("systemctl", "try-reload-or-restart", "smbd", "nmbd")
			}
			if nfsRestored {
				_, _ = run("exportfs", "-ra")
			}
			if ftpRestored {
				_, _ = run("systemctl", "try-reload-or-restart", "vsftpd")
			}
			if rsyncRestored {
				_, _ = run("systemctl", "try-reload-or-restart", "rsync")
			}
			if nutRestored {
				_, _ = run("systemctl", "try-reload-or-restart", "nut-server", "nut-monitor")
			}
			if netRestored {
				time.Sleep(1500 * time.Millisecond)
				_, _ = run("networkctl", "reload")
			}
		}()
	}

	writeJSON(w, 200, H{"ok": true, "restored": restored})
}

// ---------------------------------------------------------------- Zona Horaria & NTP

var commonTimezones = []string{
	"UTC",
	"Europe/Madrid",
	"Europe/London",
	"Europe/Paris",
	"Europe/Berlin",
	"Atlantic/Canary",
	"America/New_York",
	"America/Chicago",
	"America/Denver",
	"America/Los_Angeles",
	"America/Mexico_City",
	"America/Bogota",
	"America/Argentina/Buenos_Aires",
	"America/Santiago",
	"Asia/Tokyo",
}

var mockTZ = "Europe/Madrid"
var mockNTP = true
var mockNTPServers = "0.es.pool.ntp.org 1.es.pool.ntp.org"
var mockManualTime = ""

func getTimezone(r *http.Request) (any, error) {
	mockMu.Lock()
	tz := mockTZ
	ntp := mockNTP
	ntpServers := mockNTPServers
	manualTime := mockManualTime
	mockMu.Unlock()
	nowStr := time.Now().Format("2006-01-02 15:04:05 MST")
	nowISO := time.Now().Format("2006-01-02T15:04")
	if mock && manualTime != "" {
		nowStr = manualTime + " (manual)"
		nowISO = strings.Replace(manualTime[:16], " ", "T", 1)
	}
	if !mock {
		out, _ := run("timedatectl", "show", "-p", "Timezone", "-p", "NTP", "--value")
		lines := strings.Split(strings.TrimSpace(out), "\n")
		if len(lines) >= 1 && lines[0] != "" {
			tz = lines[0]
		}
		if len(lines) >= 2 {
			ntp = lines[1] == "yes"
		}
		if cfg := readSys("/etc/systemd/timesyncd.conf.d/jeconas.conf"); cfg != "" {
			for _, l := range strings.Split(cfg, "\n") {
				if strings.HasPrefix(l, "NTP=") {
					ntpServers = strings.TrimPrefix(l, "NTP=")
				}
			}
		}
	}
	return H{
		"timezone":   tz,
		"ntp":        ntp,
		"ntpServers": ntpServers,
		"time":       nowStr,
		"isoTime":    nowISO,
		"timezones":  commonTimezones,
	}, nil
}

var (
	reTZ       = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_+-]*(/[A-Za-z0-9_+-]+)*$`)
	reDateTime = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}[ T]\d{2}:\d{2}(:\d{2})?$`)
	reNTPToken = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.:-]{0,127}$`)
)

func validateTimezoneReq(tz, ntpServers, dateTime string) (string, string, error) {
	if tz != "" && !reTZ.MatchString(tz) {
		return "", "", bad("zona horaria inválida")
	}
	var cleanNTP []string
	for _, tok := range strings.Fields(ntpServers) {
		if !reNTPToken.MatchString(tok) {
			return "", "", bad("servidor NTP inválido: %s", tok)
		}
		cleanNTP = append(cleanNTP, tok)
	}
	ntpLine := strings.Join(cleanNTP, " ")
	dt := strings.ReplaceAll(strings.TrimSpace(dateTime), "T", " ")
	if dt != "" {
		if !reDateTime.MatchString(dt) {
			return "", "", bad("formato de fecha/hora inválido (YYYY-MM-DD HH:MM)")
		}
		if len(dt) == 16 {
			dt += ":00"
		}
	}
	return ntpLine, dt, nil
}

// reloadLocalTimezone actualiza time.Local en caliente para que los planificadores respeten el cambio sin reiniciar.
func reloadLocalTimezone(tz string) error {
	tz = strings.TrimSpace(tz)
	if tz == "" {
		return nil
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return err
	}
	time.Local = loc
	return nil
}

func applyTimezoneInternal(tz string, ntp bool, ntpLine, dt string) (string, bool, error) {
	if tz != "" {
		_ = reloadLocalTimezone(tz)
	}
	if mock {
		mockMu.Lock()
		if tz != "" {
			mockTZ = tz
		}
		mockNTP = ntp
		if ntpLine != "" {
			mockNTPServers = ntpLine
		}
		if !ntp && dt != "" {
			mockManualTime = dt
		} else if ntp {
			mockManualTime = ""
		}
		resTZ, resNTP := mockTZ, mockNTP
		mockMu.Unlock()
		return resTZ, resNTP, nil
	}
	if tz != "" {
		if _, err := run("timedatectl", "set-timezone", "--", tz); err != nil {
			return tz, ntp, err
		}
	}
	if ntpLine != "" {
		txt := fmt.Sprintf("# JecoNAS NTP\n[Time]\nNTP=%s\n", ntpLine)
		_ = writeSys("/etc/systemd/timesyncd.conf.d/jeconas.conf", txt, 0o644)
	}
	if ntp {
		_, err := run("timedatectl", "set-ntp", "true")
		_, _ = run("systemctl", "restart", "systemd-timesyncd")
		return tz, true, err
	}
	_, _ = run("timedatectl", "set-ntp", "false")
	if dt != "" {
		if _, err := run("timedatectl", "set-time", dt); err != nil {
			return tz, false, err
		}
		_, _ = run("hwclock", "--systohc", "--utc")
		_, _ = run("hwclock", "--systohc")
	}
	return tz, false, nil
}

func postTimezone(r *http.Request) (any, error) {
	var req struct {
		Timezone   string `json:"timezone"`
		NTP        bool   `json:"ntp"`
		NTPServers string `json:"ntpServers"`
		DateTime   string `json:"dateTime"`
	}
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	ntpLine, dt, err := validateTimezoneReq(req.Timezone, req.NTPServers, req.DateTime)
	if err != nil {
		return nil, err
	}
	resTZ, resNTP, err := applyTimezoneInternal(req.Timezone, req.NTP, ntpLine, dt)
	if err != nil {
		return nil, err
	}
	return H{"ok": true, "timezone": resTZ, "ntp": resNTP}, nil
}

func postSyncBrowserTime(r *http.Request) (any, error) {
	var req struct {
		EpochMs  int64  `json:"epochMs"`
		Timezone string `json:"timezone"`
	}
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	sec := req.EpochMs / 1000
	if sec < 1577836800 || sec > 4102444800 {
		return nil, bad("fecha/hora del navegador fuera de rango")
	}
	tz := strings.TrimSpace(req.Timezone)
	if mock {
		mockMu.Lock()
		if tz != "" && reTZ.MatchString(tz) {
			mockTZ = tz
		}
		mockNTP = false
		mockManualTime = time.Unix(sec, 0).Format("2006-01-02 15:04:05")
		mockMu.Unlock()
		return H{"ok": true, "time": time.Unix(sec, 0).Format("2006-01-02 15:04:05 MST")}, nil
	}
	if tz != "" && reTZ.MatchString(tz) {
		if _, err := os.Stat("/usr/share/zoneinfo/" + tz); err == nil {
			_, _ = run("timedatectl", "set-timezone", "--", tz)
		}
	}
	_, _ = run("timedatectl", "set-ntp", "false")
	if _, err := run("date", "-u", "-s", fmt.Sprintf("@%d", sec)); err != nil {
		return nil, fmt.Errorf("error ajustando reloj del sistema: %w", err)
	}
	_, _ = run("hwclock", "--systohc", "--utc")
	logCmd("Reloj del sistema y RTC sincronizados con el PC cliente (" + time.Unix(sec, 0).Format("2006-01-02 15:04:05") + ")")
	return H{"ok": true, "time": time.Now().Format("2006-01-02 15:04:05 MST")}, nil
}
