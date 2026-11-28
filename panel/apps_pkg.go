package main

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
)

// ================================================================ GESTOR DE PAQUETES DE APPS (.japp) EN VOLUMEN DE DATOS

type AppPackageCatalogItem struct {
	ID             string            `json:"id"`
	Name           string            `json:"name"`
	Version        string            `json:"version"`
	Arch           string            `json:"arch"`
	Category       string            `json:"category"`
	Description    string            `json:"description"`
	RamEst         string            `json:"ramEst"`
	DiskEst        string            `json:"diskEst"`
	Ports          string            `json:"ports"`
	UpstreamURL    string            `json:"-"`
	UpstreamSHA256 string            `json:"sha256"`
	UpstreamFormat string            `json:"-"` // tar.gz | zip
	RequiredBins   map[string]string `json:"-"` // relPath -> pinned SHA256 for catalog version
}

type InstalledApp struct {
	ID          string `json:"id"`
	Version     string `json:"version"`
	Volume      string `json:"volume"`
	InstallDir  string `json:"installDir"`
	BinDir      string `json:"binDir"`
	InstalledAt string `json:"installedAt"`
	Source      string `json:"source"` // online | japp
}

type JappManifest struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Version     string `json:"version"`
	Arch        string `json:"arch"`
	Description string `json:"description"`
	Binaries    []struct {
		Path   string `json:"path"`
		SHA256 string `json:"sha256"`
	} `json:"binaries"`
}

var (
	pkgOpMu      sync.Mutex
	pkgRegMu     sync.Mutex
	reSafeAppVer = regexp.MustCompile(`^[0-9A-Za-z._-]{1,32}$`)
)

type LiveTaskProgress struct {
	Op      string `json:"op"`
	Running bool   `json:"running"`
	Percent int    `json:"percent"`
	Stage   string `json:"stage"`
	Updated int64  `json:"updated"`
}

var (
	taskProgMu  sync.Mutex
	taskProgMap = map[string]LiveTaskProgress{}
)

func setTaskProgress(op string, pct int, stage string) {
	if pct < 0 {
		pct = 0
	}
	if pct > 100 {
		pct = 100
	}
	taskProgMu.Lock()
	taskProgMap[op] = LiveTaskProgress{
		Op:      op,
		Running: true,
		Percent: pct,
		Stage:   stage,
		Updated: time.Now().UnixMilli(),
	}
	taskProgMu.Unlock()
}

func clearTaskProgress(op string) {
	taskProgMu.Lock()
	delete(taskProgMap, op)
	taskProgMu.Unlock()
}

func getTaskProgress(r *http.Request) (any, error) {
	taskProgMu.Lock()
	defer taskProgMu.Unlock()
	out := make(map[string]LiveTaskProgress, len(taskProgMap))
	for k, v := range taskProgMap {
		out[k] = v
	}
	return H{"tasks": out}, nil
}

func removeDirWithProgress(root, op string, startPct, endPct int, stage string) error {
	var paths []string
	_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err == nil {
			paths = append(paths, p)
		}
		return nil
	})
	total := len(paths)
	if total == 0 {
		setTaskProgress(op, endPct, stage)
		return nil
	}
	lastPct := -1
	var firstErr error
	for idx := len(paths) - 1; idx >= 0; idx-- {
		done := len(paths) - idx
		pct := startPct + ((endPct - startPct) * done / total)
		if pct != lastPct {
			setTaskProgress(op, pct, fmt.Sprintf("%s (%d/%d)", stage, done, total))
			lastPct = pct
		}
		if err := os.Remove(paths[idx]); err != nil && !os.IsNotExist(err) && firstErr == nil {
			if rerr := os.RemoveAll(paths[idx]); rerr != nil {
				firstErr = rerr
			}
		}
	}
	setTaskProgress(op, endPct, stage)
	return firstErr
}

type progReader struct {
	r       io.Reader
	total   int64
	read    int64
	op      string
	start   int
	end     int
	stage   string
	lastPct int
}

func (pr *progReader) Read(p []byte) (int, error) {
	n, err := pr.r.Read(p)
	if n > 0 {
		pr.read += int64(n)
		pct := pr.start
		if pr.total > 0 {
			pct = pr.start + int(int64(pr.end-pr.start)*pr.read/pr.total)
		} else {
			mb := int(pr.read >> 20)
			if pr.start+mb < pr.end {
				pct = pr.start + mb
			} else {
				pct = pr.end - 1
			}
		}
		if pct > pr.end {
			pct = pr.end
		}
		if pct != pr.lastPct {
			pr.lastPct = pct
			setTaskProgress(pr.op, pct, pr.stage)
		}
	}
	return n, err
}

var appCatalog = []AppPackageCatalogItem{
	{
		ID:             "rustdesk",
		Name:           "RustDesk Server",
		Version:        "1.1.16",
		Arch:           "armhf",
		Category:       "Acceso Remoto",
		Description:    "Servidor propio ID/Rendezvous (hbbs) y Relay (hbbr) en Rust con cifrado Ed25519 y clave obligatoria.",
		RamEst:         "15–40 MB",
		DiskEst:        "~10 MB",
		Ports:          "21115–21117 TCP, 21116 UDP",
		UpstreamURL:    "https://github.com/rustdesk/rustdesk-server/releases/download/1.1.16/rustdesk-server-linux-armv7.zip",
		UpstreamSHA256: "2e832e901680bc4eb8d5d17df867e2bc9731c0bdf064b27c35084494fc279be2",
		UpstreamFormat: "zip",
		RequiredBins: map[string]string{
			"hbbs": "0e5cbdc5cb02aee8c5796f0d0fd0ea937b042d83b164a21eafa8bba91249a453",
			"hbbr": "9db69c9ec147924216b9ccdd2eae76c771fc4abd14714e7fbf5256f3a6923d04",
		},
	},
	{
		ID:             "airdcpp",
		Name:           "AirDC++ Web Client",
		Version:        "2.14.0",
		Arch:           "armhf",
		Category:       "P2P / DC++",
		Description:    "Cliente web Direct Connect (ADC/NMDC) ARMv7 VFPv3-D16 sin NEON.",
		RamEst:         "80–280 MB",
		DiskEst:        "~34 MB",
		Ports:          "5600 HTTP (+ P2P)",
		UpstreamURL:    "https://web-builds.airdcpp.net/stable/airdcpp_2.14.0_webui-2.14.0_armhf_portable.tar.gz",
		UpstreamSHA256: "7ed56200762c23dc5a86881dfd4972706018ff268561873cf002adcefe333176",
		UpstreamFormat: "tar.gz",
		RequiredBins: map[string]string{
			"airdcppd": "c62b31db4ce8e1892417c199b950e6e45e30b650be55f8ff0d8156b90141514d",
		},
	},
}

var appCatalogAMD64 = []AppPackageCatalogItem{
	{
		ID:             "rustdesk",
		Name:           "RustDesk Server",
		Version:        "1.1.16",
		Arch:           "amd64",
		Category:       "Acceso Remoto",
		Description:    "Servidor propio ID/Rendezvous (hbbs) y Relay (hbbr) en Rust con cifrado Ed25519 y clave obligatoria.",
		RamEst:         "15–40 MB",
		DiskEst:        "~10 MB",
		Ports:          "21115–21117 TCP, 21116 UDP",
		UpstreamURL:    "https://github.com/rustdesk/rustdesk-server/releases/download/1.1.16/rustdesk-server-linux-amd64.zip",
		UpstreamSHA256: "0565c41affe6c3f409b0bddfaf5a24ccbf3f64f5f8e3fec250b69a0d5f6bdbcf",
		UpstreamFormat: "zip",
		RequiredBins: map[string]string{
			"hbbs": "374c821722b04f6d7ef063c78bc5b4db7109b8b9613508822d803e31fdc5b625",
			"hbbr": "3ad04953242db5a9a78d45d41d13b9c6ecff651881e3a7f594f8b36a321e2457",
		},
	},
	{
		ID:             "airdcpp",
		Name:           "AirDC++ Web Client",
		Version:        "2.14.0",
		Arch:           "amd64",
		Category:       "P2P / DC++",
		Description:    "Cliente web Direct Connect (ADC/NMDC) para x86-64 (64-bit).",
		RamEst:         "80–280 MB",
		DiskEst:        "~38 MB",
		Ports:          "5600 HTTP (+ P2P)",
		UpstreamURL:    "https://web-builds.airdcpp.net/stable/airdcpp_2.14.0_webui-2.14.0_64-bit_portable.tar.gz",
		UpstreamSHA256: "fe89c40d1bbb11350e5e175f60ca9de325dbc6e5a778024429ba1bdf633bad1a",
		UpstreamFormat: "tar.gz",
		RequiredBins: map[string]string{
			"airdcppd": "211acc2a6113cef59d2e0368af216092b850a8006331ed7ede1e0725d7162492",
		},
	},
}

func nativeAppArch() string {
	if mock || runtime.GOARCH == "arm" {
		return "armhf"
	}
	return "amd64"
}

func activeAppCatalog() []AppPackageCatalogItem {
	if nativeAppArch() == "amd64" {
		return appCatalogAMD64
	}
	return appCatalog
}

func findCatalogApp(id string) (AppPackageCatalogItem, bool) {
	for _, a := range activeAppCatalog() {
		if a.ID == id {
			return a, true
		}
	}
	return AppPackageCatalogItem{}, false
}

func loadInstalledApps() map[string]InstalledApp {
	pkgRegMu.Lock()
	defer pkgRegMu.Unlock()
	m := map[string]InstalledApp{}
	_ = loadJSON("apps-installed.json", &m)
	return m
}

func saveInstalledApps(m map[string]InstalledApp) error {
	pkgRegMu.Lock()
	defer pkgRegMu.Unlock()
	return saveJSON("apps-installed.json", m)
}

func getInstalledApp(id string) (InstalledApp, bool) {
	m := loadInstalledApps()
	a, ok := m[id]
	return a, ok
}

func randomHex8() string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func validateInstallVolume(vol string) (string, error) {
	vol = strings.TrimSpace(vol)
	if vol == "" || !strings.HasPrefix(vol, "/") {
		return "", bad("volumen de destino inválido")
	}
	clean := filepath.Clean(vol)
	if clean == "/" || strings.Contains(clean, "..") || isForbiddenSystemPrefix(clean) || !reAirDirPath.MatchString(clean) {
		return "", bad("el volumen de apps debe ser un disco de datos montado, nunca la NAND raíz")
	}
	mounts := dataMounts()
	if mock {
		if clean == "/data" {
			return clean, nil
		}
		for _, m := range mounts {
			if filepath.Clean(m) == clean {
				return clean, nil
			}
		}
		return "", bad("volumen simulado inválido: %s", clean)
	}
	matched := false
	for _, m := range mounts {
		if filepath.Clean(m) == clean {
			matched = true
			break
		}
	}
	if !matched || !isOnNonRootMount(clean) {
		return "", bad("el directorio '%s' no es un volumen de datos montado en disco", clean)
	}
	if hasSymlinkComponent("/", clean) {
		return "", bad("la ruta de volumen no puede contener enlaces simbólicos")
	}
	return clean, nil
}

func safeJoinExtract(dstDir, relPath string) (string, error) {
	rel := strings.TrimSpace(relPath)
	rel = strings.TrimPrefix(rel, "./")
	if rel == "" || rel == "." || strings.HasPrefix(rel, "/") || strings.Contains(rel, "\\") {
		return "", bad("ruta de archivo insegura dentro del paquete: %s", relPath)
	}
	if hasControlOrNewline(rel) {
		return "", bad("caracteres inválidos en ruta del paquete")
	}
	for _, seg := range strings.Split(rel, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return "", bad("segmento de ruta prohibido en paquete: %s", relPath)
		}
	}
	baseAbs := filepath.Clean(dstDir)
	target := filepath.Join(baseAbs, filepath.FromSlash(rel))
	if target != baseAbs && !strings.HasPrefix(target, baseAbs+string(os.PathSeparator)) {
		return "", bad("traversal detectado en paquete: %s", relPath)
	}
	return target, nil
}

func isValidARMELF(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	var hdr [20]byte
	if _, err := io.ReadFull(f, hdr[:]); err != nil {
		return false
	}
	// \x7fELF, ELFCLASS32 (1), ELFDATA2LSB (1), EM_ARM (40)
	if hdr[0] != 0x7f || hdr[1] != 'E' || hdr[2] != 'L' || hdr[3] != 'F' {
		return false
	}
	if hdr[4] != 1 || hdr[5] != 1 {
		return false
	}
	machine := binary.LittleEndian.Uint16(hdr[18:20])
	return machine == 40
}

func isValidNativeELF(path string) bool {
	if nativeAppArch() == "armhf" {
		return isValidARMELF(path)
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	var hdr [20]byte
	if _, err := io.ReadFull(f, hdr[:]); err != nil {
		return false
	}
	return isValidAMD64ELFBytes(hdr[:])
}

func isValidAMD64ELFBytes(hdr []byte) bool {
	if len(hdr) < 20 {
		return false
	}
	// \x7fELF, ELFCLASS64 (2), ELFDATA2LSB (1), EM_X86_64 (62)
	if hdr[0] != 0x7f || hdr[1] != 'E' || hdr[2] != 'L' || hdr[3] != 'F' {
		return false
	}
	if hdr[4] != 2 || hdr[5] != 1 {
		return false
	}
	return binary.LittleEndian.Uint16(hdr[18:20]) == 62
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func extractTarGzSafe(archivePath, dstDir string, stripComponents int, maxTotalBytes int64) error {
	f, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return bad("archivo tar.gz corrupto: %v", err)
	}
	defer gz.Close()

	maxCompStream := maxTotalBytes + (16 << 20)
	if maxTotalBytes > math.MaxInt64-(16<<20) {
		maxCompStream = maxTotalBytes
	}
	tr := tar.NewReader(io.LimitReader(gz, maxCompStream))
	var totalBytes int64
	var filesCount int
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return bad("error leyendo tar.gz: %v", err)
		}
		filesCount++
		if filesCount > 4096 {
			return bad("el paquete supera el límite de 4096 ficheros")
		}
		if hdr.Typeflag == tar.TypeXHeader || hdr.Typeflag == tar.TypeXGlobalHeader || hdr.Typeflag == tar.TypeGNULongName || hdr.Typeflag == tar.TypeGNULongLink {
			continue
		}
		if hdr.Typeflag != tar.TypeDir && hdr.Typeflag != tar.TypeReg {
			return bad("tipo de entrada prohibido en paquete (symlink/dispositivo/FIFO): %s", hdr.Name)
		}
		rawSlash := filepath.ToSlash(hdr.Name)
		if strings.HasPrefix(rawSlash, "/") || strings.Contains(rawSlash, "\\") {
			return bad("ruta absoluta prohibida en tar: %s", hdr.Name)
		}
		cleanRel := strings.TrimPrefix(rawSlash, "./")
		for _, seg := range strings.Split(strings.TrimSuffix(cleanRel, "/"), "/") {
			if seg == ".." {
				return bad("traversal prohibido en tar: %s", hdr.Name)
			}
		}
		parts := strings.Split(strings.TrimSuffix(cleanRel, "/"), "/")
		if len(parts) <= stripComponents {
			continue
		}
		rel := strings.Join(parts[stripComponents:], "/")
		if rel == "" {
			continue
		}
		outPath, err := safeJoinExtract(dstDir, rel)
		if err != nil {
			return err
		}
		if hdr.Typeflag == tar.TypeDir {
			if err := os.MkdirAll(outPath, 0o755); err != nil {
				return err
			}
			continue
		}
		if hdr.Size < 0 || hdr.Size > maxTotalBytes-totalBytes {
			return bad("el paquete excede el tamaño máximo descomprimido permitido")
		}
		if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
			return err
		}
		mode := os.FileMode(0o644)
		if hdr.Mode&0o111 != 0 {
			mode = 0o755
		}
		of, err := os.OpenFile(outPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
		if err != nil {
			return err
		}
		n, copyErr := io.CopyN(of, tr, hdr.Size)
		closeErr := of.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeErr != nil {
			return closeErr
		}
		totalBytes += n
	}
	return nil
}

func extractZipSafe(archivePath, dstDir string, stripPrefix string, allowFiles map[string]bool, maxTotalBytes int64) error {
	zr, err := zip.OpenReader(archivePath)
	if err != nil {
		return bad("archivo zip corrupto: %v", err)
	}
	defer zr.Close()

	var totalBytes int64
	if len(zr.File) > 4096 {
		return bad("el zip supera el límite de 4096 entradas")
	}
	for _, zf := range zr.File {
		if zf.Mode()&os.ModeSymlink != 0 {
			return bad("enlace simbólico prohibido en zip: %s", zf.Name)
		}
		if zf.FileInfo().IsDir() {
			continue
		}
		rel := strings.TrimPrefix(filepath.ToSlash(zf.Name), "./")
		if stripPrefix != "" {
			if !strings.HasPrefix(rel, stripPrefix) {
				continue
			}
			rel = strings.TrimPrefix(rel, stripPrefix)
		}
		if len(allowFiles) > 0 && !allowFiles[rel] {
			continue
		}
		outPath, err := safeJoinExtract(dstDir, rel)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
			return err
		}
		if hasSymlinkComponent(dstDir, filepath.Dir(outPath)) {
			return bad("enlace simbólico detectado en extracción zip")
		}
		rc, err := zf.Open()
		if err != nil {
			return err
		}
		of, err := os.OpenFile(outPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC|syscall.O_NOFOLLOW, 0o755)
		if err != nil {
			rc.Close()
			return err
		}
		lr := io.LimitReader(rc, maxTotalBytes-totalBytes+1)
		n, copyErr := io.Copy(of, lr)
		rc.Close()
		closeErr := of.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeErr != nil {
			return closeErr
		}
		totalBytes += n
		if totalBytes > maxTotalBytes {
			return bad("contenido zip excede el tamaño máximo permitido")
		}
	}
	return nil
}

func appsRootDir(volume string) string {
	return sysPath(filepath.Join(volume, ".jeconas-apps"))
}

func ensureChmodTreeRX(root string) {
	_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			_ = os.Chmod(path, 0o755)
		} else {
			if info, e := d.Info(); e == nil && info.Mode()&0o111 != 0 {
				_ = os.Chmod(path, 0o755)
			} else {
				_ = os.Chmod(path, 0o644)
			}
		}
		return nil
	})
}

func finalizeAppInstall(cat AppPackageCatalogItem, version, volume, payloadDir, source string) (InstalledApp, error) {
	if cat.ID == "airdcpp" {
		airMu.Lock()
		defer airMu.Unlock()
	} else if cat.ID == "rustdesk" {
		rdMu.Lock()
		defer rdMu.Unlock()
	}

	installDirRel := filepath.Join(volume, ".jeconas-apps", cat.ID)
	binDirRel := filepath.Join(installDirRel, "bin")
	realAppDir := sysPath(installDirRel)
	realBinDir := sysPath(binDirRel)
	backupDir := realAppDir + ".old-" + randomHex8()

	if hasSymlinkComponent(fsRoot, appsRootDir(volume)) {
		return InstalledApp{}, bad("ruta base de apps contiene enlaces simbólicos")
	}
	if err := os.MkdirAll(realAppDir, 0o755); err != nil {
		return InstalledApp{}, err
	}
	_ = os.Chmod(appsRootDir(volume), 0o755)
	_ = os.Chmod(realAppDir, 0o755)
	if hasSymlinkComponent(fsRoot, realAppDir) {
		return InstalledApp{}, bad("directorio destino contiene enlaces simbólicos")
	}
	ensureChmodTreeRX(payloadDir)

	if !mock {
		if cat.ID == "airdcpp" {
			_, _ = run("systemctl", "stop", "airdcppd")
		} else if cat.ID == "rustdesk" {
			_, _ = run("systemctl", "stop", "rustdesk-hbbs", "rustdesk-hbbr")
		}
	}

	hadOld := false
	if _, err := os.Lstat(realBinDir); err == nil {
		if err := os.Rename(realBinDir, backupDir); err != nil {
			return InstalledApp{}, err
		}
		hadOld = true
	}
	if err := os.Rename(payloadDir, realBinDir); err != nil {
		if hadOld {
			_ = os.Rename(backupDir, realBinDir)
		}
		return InstalledApp{}, err
	}
	if hadOld {
		_ = os.RemoveAll(backupDir)
	}
	// Binarios propiedad root:root (0755/0644) para que el demonio no pueda sobrescribir su propio ejecutable
	if !mock {
		_, _ = run("chown", "-Rh", "0:0", appsRootDir(volume))
	}

	all := loadInstalledApps()
	prevInst := all[cat.ID]
	inst := InstalledApp{
		ID:          cat.ID,
		Version:     version,
		Volume:      volume,
		InstallDir:  installDirRel,
		BinDir:      binDirRel,
		InstalledAt: time.Now().Format("2006-01-02 15:04:05"),
		Source:      source,
	}
	all[cat.ID] = inst
	if err := saveInstalledApps(all); err != nil {
		return InstalledApp{}, err
	}
	if prevInst.BinDir != "" && prevInst.BinDir != binDirRel && strings.Contains(prevInst.BinDir, "/.jeconas-apps/") && !hasSymlinkComponent(fsRoot, sysPath(prevInst.BinDir)) {
		_ = os.RemoveAll(sysPath(prevInst.BinDir))
		_ = os.Remove(sysPath(prevInst.InstallDir))
	}

	if cat.ID == "airdcpp" {
		_ = ensureTraverseAncestors(binDirRel)
		cfg := loadAirDCPPConfig()
		_ = writeAirDCPPUnit(binDirRel, cfg)
		if !mock {
			_, _ = run("systemctl", "daemon-reload")
			if cfg.Enabled {
				_ = applyAirDCPP(cfg, "", false)
			}
		}
	} else if cat.ID == "rustdesk" {
		_ = ensureTraverseAncestors(binDirRel)
		cfg := loadRustDeskConfig()
		_ = writeRustDeskUnits(cfg, binDirRel)
		if !mock {
			_, _ = run("systemctl", "daemon-reload")
			if cfg.Enabled {
				_ = applyRustDesk(cfg)
			}
		}
	}
	return inst, nil
}

func verifyInstalledPayload(cat AppPackageCatalogItem, version, payloadDir string, manifestHashes map[string]string) error {
	for binRel, pinnedHash := range cat.RequiredBins {
		fp, err := safeJoinExtract(payloadDir, binRel)
		if err != nil {
			return err
		}
		info, err := os.Stat(fp)
		if err != nil || !info.Mode().IsRegular() {
			return bad("falta binario obligatorio '%s' en el paquete", binRel)
		}
		if !isValidNativeELF(fp) {
			return bad("el binario '%s' no es ELF válido para arquitectura %s", binRel, nativeAppArch())
		}
		actual, err := fileSHA256(fp)
		if err != nil {
			return err
		}
		if manifestHashes != nil {
			mh, ok := manifestHashes[binRel]
			if !ok || !strings.EqualFold(mh, actual) {
				return bad("el SHA-256 de '%s' no coincide con manifest.json", binRel)
			}
		}
		if !strings.EqualFold(version, cat.Version) || !strings.EqualFold(actual, pinnedHash) {
			return bad("el binario '%s' (v%s) no coincide con la versión y SHA-256 oficiales fijados (esperado %s)", binRel, version, cat.Version)
		}
	}
	if cat.ID == "airdcpp" {
		wr := filepath.Join(payloadDir, "web-resources")
		if info, err := os.Stat(wr); err != nil || !info.IsDir() {
			return bad("falta carpeta web-resources en paquete AirDC++")
		}
	}
	return nil
}

func installFromJappFile(jappPath, volume string) (InstalledApp, error) {
	vol, err := validateInstallVolume(volume)
	if err != nil {
		return InstalledApp{}, err
	}
	baseApps := appsRootDir(vol)
	if hasSymlinkComponent(fsRoot, baseApps) {
		return InstalledApp{}, bad("ruta de apps inválida (symlink detectado)")
	}
	if err := os.MkdirAll(baseApps, 0o755); err != nil {
		return InstalledApp{}, err
	}
	_ = os.Chmod(baseApps, 0o755)
	if hasSymlinkComponent(fsRoot, baseApps) {
		return InstalledApp{}, bad("ruta de apps inválida (symlink detectado)")
	}
	staging := filepath.Join(baseApps, ".staging-"+randomHex8())
	if err := os.MkdirAll(staging, 0o755); err != nil {
		return InstalledApp{}, err
	}
	defer os.RemoveAll(staging)

	if err := extractTarGzSafe(jappPath, staging, 0, 128<<20); err != nil {
		return InstalledApp{}, err
	}
	manPath := filepath.Join(staging, "manifest.json")
	mInfo, merr := os.Lstat(manPath)
	if merr != nil || !mInfo.Mode().IsRegular() || mInfo.Size() > (64<<10) {
		return InstalledApp{}, bad("manifest.json faltante, inválido o mayor de 64 KiB")
	}
	mf, merr := os.Open(manPath)
	if merr != nil {
		return InstalledApp{}, bad("error abriendo manifest.json: %v", merr)
	}
	mb, merr := io.ReadAll(io.LimitReader(mf, 64<<10))
	_ = mf.Close()
	if merr != nil {
		return InstalledApp{}, bad("error leyendo manifest.json: %v", merr)
	}
	var man JappManifest
	if err := json.Unmarshal(mb, &man); err != nil {
		return InstalledApp{}, bad("manifest.json inválido: %v", err)
	}
	cat, ok := findCatalogApp(strings.TrimSpace(man.ID))
	if !ok {
		return InstalledApp{}, bad("aplicación no permitida en .japp: %s", man.ID)
	}
	expectedArch := nativeAppArch()
	if man.Arch != expectedArch {
		return InstalledApp{}, bad("arquitectura incompatible en .japp (%s, se requiere %s)", man.Arch, expectedArch)
	}
	if !reSafeAppVer.MatchString(man.Version) {
		return InstalledApp{}, bad("versión inválida en manifest.json")
	}
	mHashes := map[string]string{}
	for _, b := range man.Binaries {
		mHashes[strings.TrimSpace(b.Path)] = strings.ToLower(strings.TrimSpace(b.SHA256))
	}
	payloadDir := filepath.Join(staging, "payload")
	if err := verifyInstalledPayload(cat, man.Version, payloadDir, mHashes); err != nil {
		return InstalledApp{}, err
	}
	return finalizeAppInstall(cat, man.Version, vol, payloadDir, "japp")
}

func getPackages(r *http.Request) (any, error) {
	inst := loadInstalledApps()
	mounts := dataMounts()
	if mock && len(mounts) == 0 {
		mounts = []string{"/data"}
	}
	var items []H
	for _, cat := range activeAppCatalog() {
		it := H{
			"id":          cat.ID,
			"name":        cat.Name,
			"version":     cat.Version,
			"arch":        cat.Arch,
			"category":    cat.Category,
			"description": cat.Description,
			"ramEst":      cat.RamEst,
			"diskEst":     cat.DiskEst,
			"ports":       cat.Ports,
			"sha256":      cat.UpstreamSHA256,
			"installed":   false,
		}
		if cur, ok := inst[cat.ID]; ok {
			it["installed"] = true
			it["installedVersion"] = cur.Version
			it["volume"] = cur.Volume
			it["installDir"] = cur.InstallDir
			it["binDir"] = cur.BinDir
			it["installedAt"] = cur.InstalledAt
			it["source"] = cur.Source
		} else if cat.ID == "airdcpp" && !mock {
			if _, err := os.Stat("/opt/airdcpp/airdcppd"); err == nil {
				it["installed"] = true
				it["installedVersion"] = "2.14.0 (rootfs)"
				it["installDir"] = "/opt/airdcpp"
				it["source"] = "legacy"
			}
		}
		items = append(items, it)
	}
	return H{"packages": items, "volumes": mounts}, nil
}

func postPackageInstall(r *http.Request) (any, error) {
	var req struct {
		ID     string `json:"id"`
		Volume string `json:"volume"`
	}
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	cat, ok := findCatalogApp(strings.TrimSpace(req.ID))
	if !ok {
		return nil, bad("paquete desconocido")
	}
	if !pkgOpMu.TryLock() {
		return nil, apiErr{409, "hay otra instalación o desinstalación de app en curso"}
	}
	defer pkgOpMu.Unlock()
	const taskOp = "/api/apps/packages/install"
	setTaskProgress(taskOp, 5, "Preparando volumen de destino...")
	defer clearTaskProgress(taskOp)

	vol, err := validateInstallVolume(req.Volume)
	if err != nil {
		return nil, err
	}
	baseApps := appsRootDir(vol)
	if err := os.MkdirAll(baseApps, 0o755); err != nil {
		return nil, err
	}
	_ = os.Chmod(baseApps, 0o755)
	staging := filepath.Join(baseApps, ".staging-"+randomHex8())
	payloadDir := filepath.Join(staging, "payload")
	if err := os.MkdirAll(payloadDir, 0o755); err != nil {
		return nil, err
	}
	defer os.RemoveAll(staging)

	if mock {
		if cat.ID == "rustdesk" {
			_ = os.WriteFile(filepath.Join(payloadDir, "hbbs"), []byte("mock-hbbs"), 0o755)
			_ = os.WriteFile(filepath.Join(payloadDir, "hbbr"), []byte("mock-hbbr"), 0o755)
		} else if cat.ID == "airdcpp" {
			_ = os.WriteFile(filepath.Join(payloadDir, "airdcppd"), []byte("mock-airdcppd"), 0o755)
			_ = os.MkdirAll(filepath.Join(payloadDir, "web-resources"), 0o755)
		}
		inst, err := finalizeAppInstall(cat, cat.Version, vol, payloadDir, "online")
		if err != nil {
			return nil, err
		}
		return H{"ok": true, "app": inst}, nil
	}

	dlFile := filepath.Join(staging, "download.pkg")
	cli := &http.Client{
		Timeout: 5 * time.Minute,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12},
		},
	}
	httpReq, err := http.NewRequestWithContext(context.Background(), http.MethodGet, cat.UpstreamURL, nil)
	if err != nil {
		return nil, err
	}
	setTaskProgress(taskOp, 10, "Conectando para descargar "+cat.Name+"...")
	httpReq.Header.Set("User-Agent", "JecoNAS/"+Version)
	resp, err := cli.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("error descargando %s: %w", cat.Name, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("servidor remoto devolvió HTTP %d", resp.StatusCode)
	}

	outF, err := os.OpenFile(dlFile, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return nil, err
	}
	h := sha256.New()
	pr := &progReader{r: io.LimitReader(resp.Body, (64<<20)+1), total: resp.ContentLength, op: taskOp, start: 12, end: 58, stage: "Descargando " + cat.Name + "...", lastPct: -1}
	n, copyErr := io.Copy(io.MultiWriter(outF, h), pr)
	_ = outF.Close()
	if copyErr != nil {
		return nil, copyErr
	}
	if n > (64 << 20) {
		return nil, bad("descarga excede el límite de 64 MiB")
	}
	gotHash := hex.EncodeToString(h.Sum(nil))
	if !strings.EqualFold(gotHash, cat.UpstreamSHA256) {
		return nil, bad("SHA-256 descargado no coincide (%s != %s); instalación abortada", gotHash, cat.UpstreamSHA256)
	}

	setTaskProgress(taskOp, 65, "Extrayendo archivos en volumen...")
	if cat.UpstreamFormat == "tar.gz" {
		if err := extractTarGzSafe(dlFile, payloadDir, 1, 96<<20); err != nil {
			return nil, err
		}
	} else {
		allow := map[string]bool{}
		for b := range cat.RequiredBins {
			allow[b] = true
		}
		zipPrefix := "armv7/"
		if cat.Arch == "amd64" {
			zipPrefix = "amd64/"
		}
		if err := extractZipSafe(dlFile, payloadDir, zipPrefix, allow, 32<<20); err != nil {
			return nil, err
		}
	}
	setTaskProgress(taskOp, 85, "Verificando binarios ELF y SHA-256...")
	if err := verifyInstalledPayload(cat, cat.Version, payloadDir, nil); err != nil {
		return nil, err
	}
	setTaskProgress(taskOp, 93, "Configurando servicio systemd...")
	inst, err := finalizeAppInstall(cat, cat.Version, vol, payloadDir, "online")
	if err != nil {
		return nil, err
	}
	return H{"ok": true, "app": inst}, nil
}

func handlePackageUpload(w http.ResponseWriter, r *http.Request) {
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(5 * time.Minute))
	if !pkgOpMu.TryLock() {
		writeJSON(w, 409, H{"error": "hay otra instalación o desinstalación de app en curso"})
		return
	}
	defer pkgOpMu.Unlock()
	const taskOp = "/api/apps/packages/upload"
	setTaskProgress(taskOp, 15, "Recibiendo archivo .japp...")
	defer clearTaskProgress(taskOp)

	r.Body = http.MaxBytesReader(w, r.Body, 64<<20)
	mr, err := r.MultipartReader()
	if err != nil {
		writeJSON(w, 400, H{"error": "Petición multipart inválida"})
		return
	}
	vol := strings.TrimSpace(r.URL.Query().Get("volume"))
	var upPath string
	defer func() {
		if upPath != "" {
			_ = os.Remove(upPath)
		}
	}()

	for {
		p, e := mr.NextPart()
		if e == io.EOF {
			break
		}
		if e != nil {
			writeJSON(w, 400, H{"error": "Error leyendo subida: " + e.Error()})
			return
		}
		if p.FormName() == "volume" {
			vb, _ := io.ReadAll(io.LimitReader(p, 512))
			_ = p.Close()
			vol = strings.TrimSpace(string(vb))
			continue
		}
		if p.FormName() != "package" {
			_ = p.Close()
			continue
		}
		if p.FormName() == "package" {
			cleanVol, verr := validateInstallVolume(vol)
			if verr != nil {
				writeJSON(w, 400, H{"error": verr.Error()})
				return
			}
			vol = cleanVol
			baseApps := appsRootDir(vol)
			if hasSymlinkComponent(fsRoot, baseApps) {
				_ = p.Close()
				writeJSON(w, 400, H{"error": "ruta de destino contiene enlaces simbólicos"})
				return
			}
			if err := os.MkdirAll(baseApps, 0o755); err != nil {
				_ = p.Close()
				writeJSON(w, 500, H{"error": err.Error()})
				return
			}
			_ = os.Chmod(baseApps, 0o755)
			upPath = filepath.Join(baseApps, ".upload-"+randomHex8()+".japp")
			f, cerr := os.OpenFile(upPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
			if cerr != nil {
				writeJSON(w, 500, H{"error": cerr.Error()})
				return
			}
			_, copyErr := io.Copy(f, p)
			_ = f.Close()
			if copyErr != nil {
				writeJSON(w, 400, H{"error": "Error guardando paquete: " + copyErr.Error()})
				return
			}
			break
		}
	}
	if upPath == "" {
		writeJSON(w, 400, H{"error": "falta el fichero .japp en la petición"})
		return
	}
	setTaskProgress(taskOp, 65, "Extrayendo e instalando paquete .japp...")
	inst, ierr := installFromJappFile(upPath, vol)
	if ierr != nil {
		writeJSON(w, 400, H{"error": ierr.Error()})
		return
	}
	writeJSON(w, 200, H{"ok": true, "app": inst})
}

func postPackageUninstall(r *http.Request) (any, error) {
	var req struct {
		ID        string `json:"id"`
		PurgeData bool   `json:"purgeData"`
	}
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	if _, ok := findCatalogApp(req.ID); !ok {
		return nil, bad("paquete desconocido")
	}
	if !pkgOpMu.TryLock() {
		return nil, apiErr{409, "hay otra operación de paquete en curso"}
	}
	defer pkgOpMu.Unlock()
	const taskOp = "/api/apps/packages/uninstall"
	setTaskProgress(taskOp, 10, "Deteniendo servicio de "+req.ID+"...")
	defer clearTaskProgress(taskOp)

	if req.ID == "airdcpp" {
		airMu.Lock()
		if mock {
			mockServiceAction("airdcppd", "disable")
			mockServiceAction("airdcppd", "stop")
		} else {
			_, _ = run("systemctl", "disable", "--now", "airdcppd")
			setTaskProgress(taskOp, 28, "Limpiando binarios heredados...")
			_, _ = run("rm", "-rf", "/opt/airdcpp")
		}
		setTaskProgress(taskOp, 35, "Eliminando unidad systemd de AirDC++...")
		_ = os.Remove(sysPath("/etc/systemd/system/airdcppd.service"))
		_ = os.RemoveAll(sysPath("/etc/systemd/system/airdcppd.service.d"))
		c := loadAirDCPPConfig()
		c.Enabled = false
		_ = saveJSON("airdcpp.json", c)
		airMu.Unlock()
	} else if req.ID == "rustdesk" {
		rdMu.Lock()
		if mock {
			mockServiceAction("rustdesk-hbbs", "disable")
			mockServiceAction("rustdesk-hbbs", "stop")
			mockServiceAction("rustdesk-hbbr", "disable")
			mockServiceAction("rustdesk-hbbr", "stop")
		} else {
			_, _ = run("systemctl", "disable", "--now", "rustdesk-hbbs", "rustdesk-hbbr")
			setTaskProgress(taskOp, 28, "Limpiando binarios heredados...")
			_, _ = run("rm", "-rf", "/opt/rustdesk")
		}
		setTaskProgress(taskOp, 35, "Eliminando unidades systemd de RustDesk...")
		_ = os.Remove(sysPath("/etc/systemd/system/rustdesk-hbbs.service"))
		_ = os.Remove(sysPath("/etc/systemd/system/rustdesk-hbbr.service"))
		c := loadRustDeskConfig()
		c.Enabled = false
		_ = saveJSON("rustdesk.json", c)
		rdMu.Unlock()
	}
	setTaskProgress(taskOp, 42, "Recargando systemd...")
	if !mock {
		_, _ = run("systemctl", "daemon-reload")
	}

	all := loadInstalledApps()
	if cur, ok := all[req.ID]; ok {
		safeAppDir := strings.Contains(cur.InstallDir, "/.jeconas-apps/"+req.ID)
		if safeAppDir && cur.BinDir != "" && !hasSymlinkComponent(fsRoot, sysPath(cur.BinDir)) {
			_ = removeDirWithProgress(sysPath(cur.BinDir), taskOp, 45, 88, "Eliminando archivos de "+req.ID)
		}
		if safeAppDir && cur.InstallDir != "" && !hasSymlinkComponent(fsRoot, sysPath(cur.InstallDir)) {
			if req.PurgeData {
				_ = removeDirWithProgress(sysPath(cur.InstallDir), taskOp, 88, 95, "Purgando datos de "+req.ID)
			} else {
				_ = os.Remove(sysPath(cur.InstallDir)) // solo borra si queda vacío
			}
		}
		setTaskProgress(taskOp, 97, "Actualizando registro de apps...")
		delete(all, req.ID)
		_ = saveInstalledApps(all)
	}
	setTaskProgress(taskOp, 100, "Paquete desinstalado")
	return H{"ok": true}, nil
}

func allNeededAppVolumesMounted(all map[string]InstalledApp) bool {
	mntSet := map[string]bool{}
	for _, m := range dataMounts() {
		mntSet[filepath.Clean(m)] = true
	}
	for _, inst := range all {
		if inst.Volume != "" && !mntSet[filepath.Clean(inst.Volume)] {
			return false
		}
	}
	return true
}

func initInstalledAppsOnBoot() {
	if mock {
		return
	}
	all := loadInstalledApps()
	if len(all) == 0 {
		return
	}
	// Esperar hasta que todos los volúmenes de datos donde residen las apps estén montados
	for i := 0; i < 45; i++ {
		if allNeededAppVolumesMounted(all) {
			break
		}
		time.Sleep(1 * time.Second)
	}
	pkgOpMu.Lock()
	defer pkgOpMu.Unlock()
	all = loadInstalledApps()
	changed := false
	if inst, ok := all["airdcpp"]; ok && inst.BinDir != "" {
		airMu.Lock()
		if _, err := os.Stat(filepath.Join(inst.BinDir, "airdcppd")); err == nil {
			cfg := loadAirDCPPConfig()
			_ = ensureTraverseAncestors(inst.BinDir)
			_ = writeAirDCPPUnit(inst.BinDir, cfg)
			if cfg.ConfigDir != "" && isOnNonRootMount(cfg.ConfigDir) && !hasSymlinkComponent("/", cfg.ConfigDir) {
				_ = os.MkdirAll(filepath.Join(cfg.ConfigDir, "Language"), 0o750)
				_ = os.MkdirAll(filepath.Join(cfg.ConfigDir, "tmp"), 0o750)
				_, _ = run("chown", "-Rh", "airdcpp:airdcpp", cfg.ConfigDir)
			}
			changed = true
			if cfg.Enabled {
				_, _ = run("systemctl", "daemon-reload")
				_, _ = run("systemctl", "enable", "airdcppd")
				_, _ = run("systemctl", "restart", "airdcppd")
			}
		}
		airMu.Unlock()
	}
	if inst, ok := all["rustdesk"]; ok && inst.BinDir != "" {
		rdMu.Lock()
		if _, err := os.Stat(filepath.Join(inst.BinDir, "hbbs")); err == nil {
			cfg := loadRustDeskConfig()
			_ = ensureTraverseAncestors(inst.BinDir)
			_ = writeRustDeskUnits(cfg, inst.BinDir)
			changed = true
			if cfg.Enabled {
				_ = applyRustDesk(cfg)
			}
		}
		rdMu.Unlock()
	}
	if changed {
		_, _ = run("systemctl", "daemon-reload")
	}
}
