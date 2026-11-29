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
	"net"
	"net/http"
	"os"
	"os/exec"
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
	UpstreamFormat string            `json:"-"` // tar.gz | zip | deb-bundle
	UpstreamDebs   []UpstreamDebSpec `json:"-"`
	RequiredBins   map[string]string `json:"-"` // relPath -> pinned SHA256 for catalog version
}

type UpstreamDebSpec struct {
	URL     string
	SHA256  string
	Extract string // daemon | web | libs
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
	{
		ID:             "transmission",
		Name:           "Transmission BitTorrent",
		Version:        "4.1.4",
		Arch:           "armhf",
		Category:       "Descargas P2P",
		Description:    "Cliente BitTorrent ligero con WebUI oficial (compatible Armada 370 sin NEON).",
		RamEst:         "20–120 MB",
		DiskEst:        "~8 MB",
		Ports:          "9091 HTTP, 51413 TCP/UDP",
		UpstreamSHA256: "863c82c5e38bb969b21e5f105ddb7a979880ad0b1fc43155631ecd8271378290",
		UpstreamFormat: "deb-bundle",
		UpstreamDebs: []UpstreamDebSpec{
			{URL: "https://deb.debian.org/debian/pool/main/t/transmission/transmission-daemon_4.1.4+dfsg-1~bpo13+1_armhf.deb", SHA256: "b9e7c6111b0dc0685bc6a24fc826423e1a6ed1fa4299caa87bea055f6930ba7d", Extract: "daemon"},
			{URL: "https://deb.debian.org/debian/pool/main/t/transmission/transmission-common_4.1.4+dfsg-1~bpo13+1_armhf.deb", SHA256: "42e8764a2afb2019c6c11b3d19b37bc99804d19ae0a12f09b282108f528bfbb3", Extract: "web"},
			{URL: "https://deb.debian.org/debian/pool/main/libb/libb64/libb64-0d_1.2-5+b3_armhf.deb", SHA256: "83afb875f90ba10789f17ae2831040a66218b050c3c8eeb769e9c2ddcb46d04f", Extract: "libs"},
			{URL: "https://deb.debian.org/debian/pool/main/b/brotli/libbrotli1_1.1.0-2+deb13u1_armhf.deb", SHA256: "5fab89ce2678c4d9513694cf63ea9abb73f792090a7da9686916525e759011ed", Extract: "libs"},
			{URL: "https://deb.debian.org/debian/pool/main/c/curl/libcurl4t64_8.14.1-2+deb13u7_armhf.deb", SHA256: "f0f653aaa8909959fc32d3cd1237a8057a8f8411963c3ef76af33b5365a112d9", Extract: "libs"},
			{URL: "https://deb.debian.org/debian/pool/main/libd/libdeflate/libdeflate0_1.23-2_armhf.deb", SHA256: "8f49553f6210d33d81e79a07befd418e512bef37a687c7428622c6cfcd333baa", Extract: "libs"},
			{URL: "https://deb.debian.org/debian/pool/main/libe/libevent/libevent-core-2.1-7t64_2.1.13-stable-1~deb13u1_armhf.deb", SHA256: "0cc3bc7a099ba6199e24a1c9627d22bfc01446e89b2a418b821fe28b24f1b635", Extract: "libs"},
			{URL: "https://deb.debian.org/debian/pool/main/libe/libevent/libevent-extra-2.1-7t64_2.1.13-stable-1~deb13u1_armhf.deb", SHA256: "a45d1c17ca328f69e1193fb2ca2d4878c09b5fd19b105667c5379d66a82a5825", Extract: "libs"},
			{URL: "https://deb.debian.org/debian/pool/main/m/miniupnpc/libminiupnpc18_2.2.8-2+b2_armhf.deb", SHA256: "93992ebe5fbadd188b08718948441a1b15ba7dc7b9e7c99047632a6825477fed", Extract: "libs"},
			{URL: "https://deb.debian.org/debian/pool/main/libn/libnatpmp/libnatpmp1t64_20230423-1.2+b3_armhf.deb", SHA256: "df3a93b1d9c9e8868988855d1e7cbd9d8d23acdba37de4db3aad023a34d4f6eb", Extract: "libs"},
			{URL: "https://deb.debian.org/debian/pool/main/n/nghttp2/libnghttp2-14_1.64.0-1.1+deb13u2_armhf.deb", SHA256: "27dbaed244228aafdaaeae58eb52a775d0f670011d37df057073c9a6b500afde", Extract: "libs"},
			{URL: "https://deb.debian.org/debian/pool/main/n/nghttp3/libnghttp3-9_1.8.0-1_armhf.deb", SHA256: "3f6f5cfc72d45ec6a7265f177c830b367dce5fcfc2854419b99d3604204e6632", Extract: "libs"},
			{URL: "https://deb.debian.org/debian/pool/main/libp/libpsl/libpsl5t64_0.21.2-1.1+b1_armhf.deb", SHA256: "0dc5a9532b154c6ae848a8d90a6012ec9da4ea93d7959224c8a3dd64c8f00b4b", Extract: "libs"},
			{URL: "https://deb.debian.org/debian/pool/main/r/rtmpdump/librtmp1_2.4+20151223.gitfa8646d.1-2+b5_armhf.deb", SHA256: "49edacb8d45d35d614c7fcbc2e40de8a4ebd4bed92c5541fb3ee5ef84fe5bf57", Extract: "libs"},
		},
		RequiredBins: map[string]string{
			"transmission-daemon": "863c82c5e38bb969b21e5f105ddb7a979880ad0b1fc43155631ecd8271378290",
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
	{
		ID:             "transmission",
		Name:           "Transmission BitTorrent",
		Version:        "4.1.4",
		Arch:           "amd64",
		Category:       "Descargas P2P",
		Description:    "Cliente BitTorrent ligero con WebUI oficial para x86-64 (64-bit).",
		RamEst:         "25–256 MB",
		DiskEst:        "~10 MB",
		Ports:          "9091 HTTP, 51413 TCP/UDP",
		UpstreamSHA256: "0020dfb5e48dc1c5d629fd16b1f69d8cba6070525d8feb5a41b105228c4fb5ab",
		UpstreamFormat: "deb-bundle",
		UpstreamDebs: []UpstreamDebSpec{
			{URL: "https://deb.debian.org/debian/pool/main/t/transmission/transmission-daemon_4.1.4+dfsg-1~bpo13+1_amd64.deb", SHA256: "87f030db284cba5f20fa1dffe71faf72e84eabd7f3492c12fafcb0be9933b354", Extract: "daemon"},
			{URL: "https://deb.debian.org/debian/pool/main/t/transmission/transmission-common_4.1.4+dfsg-1~bpo13+1_amd64.deb", SHA256: "f38e51a569f7e65407c3369c659975aa3ecab040914aed4a94251e4928fa7781", Extract: "web"},
			{URL: "https://deb.debian.org/debian/pool/main/libb/libb64/libb64-0d_1.2-5+b3_amd64.deb", SHA256: "2eef02f6402a649d692181afe0eb26fce7b00b64092348284f7018420f8fbcde", Extract: "libs"},
			{URL: "https://deb.debian.org/debian/pool/main/b/brotli/libbrotli1_1.1.0-2+deb13u1_amd64.deb", SHA256: "db46824c60fee46aff3cc0be3e5f736bc606cae669b1fb17516a41e8073251a9", Extract: "libs"},
			{URL: "https://deb.debian.org/debian/pool/main/c/curl/libcurl4t64_8.14.1-2+deb13u7_amd64.deb", SHA256: "4f89bd3e7a33bbd8f7422817a8a8e2233c9e194fda9c331e33bf98705f525bfc", Extract: "libs"},
			{URL: "https://deb.debian.org/debian/pool/main/libd/libdeflate/libdeflate0_1.23-2_amd64.deb", SHA256: "5fe37fb79d53f5c91da6ba3ac4c1a8453e1f2b1ff0e0ea45189c5338bbfdbf82", Extract: "libs"},
			{URL: "https://deb.debian.org/debian/pool/main/libe/libevent/libevent-core-2.1-7t64_2.1.13-stable-1~deb13u1_amd64.deb", SHA256: "faa7d20cc8fa05ac3b0497065fa60bc920eacd3711ff039649d43a7aa34421ce", Extract: "libs"},
			{URL: "https://deb.debian.org/debian/pool/main/libe/libevent/libevent-extra-2.1-7t64_2.1.13-stable-1~deb13u1_amd64.deb", SHA256: "57ed9e9c63bd9f77633210d4abca21384439cac103cd1d430356f05ea3ec3278", Extract: "libs"},
			{URL: "https://deb.debian.org/debian/pool/main/m/miniupnpc/libminiupnpc18_2.2.8-2+b2_amd64.deb", SHA256: "40a88ddf25f4f0cab717c7cc56d32ba5a7c0f2ba0a465f3949284c6a3fab2450", Extract: "libs"},
			{URL: "https://deb.debian.org/debian/pool/main/libn/libnatpmp/libnatpmp1t64_20230423-1.2+b3_amd64.deb", SHA256: "bacf23fa77fc9c1d7481dbc74b065c002bef310f266b5f955994d0a2a91d86f7", Extract: "libs"},
			{URL: "https://deb.debian.org/debian/pool/main/n/nghttp2/libnghttp2-14_1.64.0-1.1+deb13u2_amd64.deb", SHA256: "a5c10b427f9dc625754a9f323b07f2a76932a10161888e6e040c8f9448c13f05", Extract: "libs"},
			{URL: "https://deb.debian.org/debian/pool/main/n/nghttp3/libnghttp3-9_1.8.0-1_amd64.deb", SHA256: "388e4c33b72829cbf0d098afdc8539fa5ba7458eddb077f5538fdb4d5538716b", Extract: "libs"},
			{URL: "https://deb.debian.org/debian/pool/main/libp/libpsl/libpsl5t64_0.21.2-1.1+b1_amd64.deb", SHA256: "59d42bb1f9ebc0d1776fe616efb08a7a8568b05982e00f70b03c63863db768ab", Extract: "libs"},
			{URL: "https://deb.debian.org/debian/pool/main/r/rtmpdump/librtmp1_2.4+20151223.gitfa8646d.1-2+b5_amd64.deb", SHA256: "93baa2004cbe6c8721b9e81beed078612540aef120970b4751305c51c6697368", Extract: "libs"},
		},
		RequiredBins: map[string]string{
			"transmission-daemon": "0020dfb5e48dc1c5d629fd16b1f69d8cba6070525d8feb5a41b105228c4fb5ab",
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
	} else if cat.ID == "transmission" {
		trMu.Lock()
		defer trMu.Unlock()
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
		} else if cat.ID == "transmission" {
			_, _ = run("systemctl", "stop", "transmission-daemon")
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
	} else if cat.ID == "transmission" {
		_ = ensureTraverseAncestors(binDirRel)
		cfg := loadTransmissionConfig()
		_ = writeTransmissionUnit(binDirRel, cfg)
		if !mock {
			_, _ = run("systemctl", "daemon-reload")
			if cfg.Enabled {
				_ = applyTransmission(cfg, "", false)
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
	} else if cat.ID == "transmission" {
		idx := filepath.Join(payloadDir, "web", "index.html")
		if info, err := os.Stat(idx); err != nil || !info.Mode().IsRegular() {
			return bad("falta interfaz web/index.html en paquete Transmission")
		}
		for _, soname := range transmissionRequiredLibs {
			lp := filepath.Join(payloadDir, "lib", soname)
			info, err := os.Lstat(lp)
			if err != nil || !info.Mode().IsRegular() {
				return bad("falta librería obligatoria '%s' en paquete Transmission", soname)
			}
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
	defer invalidateHomeCache()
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
		} else if cat.ID == "transmission" {
			_ = os.WriteFile(filepath.Join(payloadDir, "transmission-daemon"), []byte("mock-transmission-daemon"), 0o755)
			_ = os.MkdirAll(filepath.Join(payloadDir, "web"), 0o755)
			_ = os.WriteFile(filepath.Join(payloadDir, "web", "index.html"), []byte("<html></html>"), 0o644)
			_ = os.MkdirAll(filepath.Join(payloadDir, "lib"), 0o755)
			for _, soname := range transmissionRequiredLibs {
				_ = os.WriteFile(filepath.Join(payloadDir, "lib", soname), []byte("mock-so"), 0o644)
			}
		}
		inst, err := finalizeAppInstall(cat, cat.Version, vol, payloadDir, "online")
		if err != nil {
			return nil, err
		}
		return H{"ok": true, "app": inst}, nil
	}

	cli := &http.Client{
		Timeout: 5 * time.Minute,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12},
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 6 {
				return bad("demasiadas redirecciones descargando paquete")
			}
			if !strings.EqualFold(req.URL.Scheme, "https") {
				return bad("redirección HTTP insegura rechazada: %s", req.URL.Scheme)
			}
			host := strings.ToLower(strings.TrimSpace(req.URL.Hostname()))
			if host == "" || host == "localhost" || strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") {
				return bad("redirección a host local rechazada: %s", host)
			}
			if ip := net.ParseIP(strings.Trim(host, "[]")); ip != nil {
				if isPrivateOrLinkIP(ip) || ip.IsUnspecified() || ip.IsMulticast() || ip.IsLinkLocalMulticast() {
					return bad("redirección a IP privada o local rechazada: %s", ip.String())
				}
			}
			return nil
		},
	}
	if cat.UpstreamFormat == "deb-bundle" {
		allowedLibs := map[string]bool{}
		for _, libName := range transmissionRequiredLibs {
			allowedLibs[libName] = true
		}
		libTriplet := "arm-linux-gnueabihf"
		if cat.Arch == "amd64" {
			libTriplet = "x86_64-linux-gnu"
		}
		totalDebs := len(cat.UpstreamDebs)
		for idx, deb := range cat.UpstreamDebs {
			pStart := 10 + (idx * 55 / totalDebs)
			pEnd := 10 + ((idx + 1) * 55 / totalDebs)
			debPath := filepath.Join(staging, fmt.Sprintf("part-%02d.deb", idx))
			stage := fmt.Sprintf("Descargando %s (%d/%d)...", cat.Name, idx+1, totalDebs)
			if err := downloadAndVerifySHA256(cli, deb.URL, deb.SHA256, debPath, taskOp, pStart, pEnd, stage); err != nil {
				return nil, err
			}
			setTaskProgress(taskOp, 65+(idx*18/totalDebs), fmt.Sprintf("Extrayendo paquete %d/%d...", idx+1, totalDebs))
			if err := extractDebForPayload(debPath, deb.Extract, payloadDir, libTriplet, allowedLibs); err != nil {
				return nil, err
			}
			_ = os.Remove(debPath)
		}
	} else {
		dlFile := filepath.Join(staging, "download.pkg")
		setTaskProgress(taskOp, 10, "Conectando para descargar "+cat.Name+"...")
		if err := downloadAndVerifySHA256(cli, cat.UpstreamURL, cat.UpstreamSHA256, dlFile, taskOp, 12, 58, "Descargando "+cat.Name+"..."); err != nil {
			return nil, err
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
	defer invalidateHomeCache()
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
	} else if req.ID == "transmission" {
		trMu.Lock()
		if mock {
			mockServiceAction("transmission-daemon", "disable")
			mockServiceAction("transmission-daemon", "stop")
		} else {
			_, _ = run("systemctl", "disable", "--now", "transmission-daemon")
		}
		setTaskProgress(taskOp, 35, "Eliminando unidad systemd de Transmission...")
		_ = os.Remove(sysPath("/etc/systemd/system/transmission-daemon.service"))
		c := loadTransmissionConfig()
		c.Enabled = false
		_ = saveJSON("transmission.json", c)
		trMu.Unlock()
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
	if inst, ok := all["transmission"]; ok && inst.BinDir != "" {
		trMu.Lock()
		if _, err := os.Stat(filepath.Join(inst.BinDir, "transmission-daemon")); err == nil {
			_ = ensureTransmissionUser()
			cfg := loadTransmissionConfig()
			_ = ensureTraverseAncestors(inst.BinDir)
			_ = writeTransmissionUnit(inst.BinDir, cfg)
			if cfg.ConfigDir != "" && isOnNonRootMount(cfg.ConfigDir) && !hasSymlinkComponent("/", cfg.ConfigDir) {
				_, _ = run("chown", "-Rh", "transmission:transmission", cfg.ConfigDir)
			}
			changed = true
			if cfg.Enabled {
				_, _ = run("systemctl", "daemon-reload")
				_, _ = run("systemctl", "enable", "transmission-daemon")
				_, _ = run("systemctl", "restart", "transmission-daemon")
			}
		}
		trMu.Unlock()
	}
	if changed {
		_, _ = run("systemctl", "daemon-reload")
	}
}

func downloadAndVerifySHA256(cli *http.Client, url, expectedSHA, dstPath, taskOp string, pStart, pEnd int, stage string) error {
	httpReq, err := http.NewRequestWithContext(context.Background(), http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	httpReq.Header.Set("User-Agent", "JecoNAS/"+Version)
	resp, err := cli.Do(httpReq)
	if err != nil {
		return fmt.Errorf("error descargando %s: %w", filepath.Base(url), err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("servidor remoto devolvió HTTP %d para %s", resp.StatusCode, filepath.Base(url))
	}
	outF, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	h := sha256.New()
	pr := &progReader{r: io.LimitReader(resp.Body, (64<<20)+1), total: resp.ContentLength, op: taskOp, start: pStart, end: pEnd, stage: stage, lastPct: -1}
	n, copyErr := io.Copy(io.MultiWriter(outF, h), pr)
	_ = outF.Close()
	if copyErr != nil {
		return copyErr
	}
	if n > (64 << 20) {
		return bad("descarga excede el límite de 64 MiB")
	}
	gotHash := hex.EncodeToString(h.Sum(nil))
	if !strings.EqualFold(gotHash, expectedSHA) {
		return bad("SHA-256 descargado no coincide para %s (%s != %s); instalación abortada", filepath.Base(url), gotHash, expectedSHA)
	}
	return nil
}

func extractDebForPayload(debPath, mode, payloadDir, libTriplet string, allowedLibs map[string]bool) error {
	cmd := exec.Command("dpkg-deb", "--fsys-tarfile", debPath)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("ejecutando dpkg-deb: %w", err)
	}
	tr := tar.NewReader(io.LimitReader(stdout, 96<<20))
	libReg := map[string][]byte{}
	libLinks := map[string]string{}
	var parseErr error

	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			parseErr = fmt.Errorf("error leyendo tar de %s: %w", filepath.Base(debPath), err)
			break
		}
		rel := strings.TrimPrefix(filepath.ToSlash(hdr.Name), "./")
		rel = strings.TrimPrefix(rel, "/")
		if strings.Contains(rel, "..") {
			parseErr = bad("ruta inválida en .deb: %s", hdr.Name)
			break
		}
		switch mode {
		case "daemon":
			if hdr.Typeflag == tar.TypeReg && rel == "usr/bin/transmission-daemon" {
				dst, jerr := safeJoinExtract(payloadDir, "transmission-daemon")
				if jerr != nil {
					parseErr = jerr
					break
				}
				if err := writeTarRegFile(dst, tr, hdr.Size, 0o755); err != nil {
					parseErr = err
				}
			}
		case "web":
			const webPrefix = "usr/share/transmission/public_html/"
			if strings.HasPrefix(rel, webPrefix) {
				sub := strings.TrimPrefix(rel, webPrefix)
				if sub == "" || strings.HasSuffix(sub, ".map") {
					continue
				}
				dst, jerr := safeJoinExtract(filepath.Join(payloadDir, "web"), sub)
				if jerr != nil {
					parseErr = jerr
					break
				}
				if hdr.Typeflag == tar.TypeDir {
					if err := os.MkdirAll(dst, 0o755); err != nil {
						parseErr = err
					}
				} else if hdr.Typeflag == tar.TypeReg {
					if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
						parseErr = err
						break
					}
					if err := writeTarRegFile(dst, tr, hdr.Size, 0o644); err != nil {
						parseErr = err
					}
				}
			}
		case "libs":
			p1 := "usr/lib/" + libTriplet + "/"
			p2 := "lib/" + libTriplet + "/"
			var base string
			if strings.HasPrefix(rel, p1) {
				base = strings.TrimPrefix(rel, p1)
			} else if strings.HasPrefix(rel, p2) {
				base = strings.TrimPrefix(rel, p2)
			} else {
				continue
			}
			if base == "" || strings.Contains(base, "/") {
				continue
			}
			if hdr.Typeflag == tar.TypeReg {
				if hdr.Size < 0 || hdr.Size > (16<<20) {
					parseErr = bad("librería .so demasiado grande en .deb: %s", base)
					break
				}
				data, rerr := io.ReadAll(io.LimitReader(tr, hdr.Size))
				if rerr != nil {
					parseErr = rerr
					break
				}
				libReg[base] = data
			} else if hdr.Typeflag == tar.TypeSymlink {
				libLinks[base] = filepath.Base(filepath.ToSlash(hdr.Linkname))
			}
		}
		if parseErr != nil {
			break
		}
	}
	_, _ = io.Copy(io.Discard, stdout)
	waitErr := cmd.Wait()
	if parseErr != nil {
		return parseErr
	}
	if waitErr != nil {
		return fmt.Errorf("dpkg-deb falló en %s: %w", filepath.Base(debPath), waitErr)
	}
	if mode == "libs" {
		libOutDir := filepath.Join(payloadDir, "lib")
		if err := os.MkdirAll(libOutDir, 0o755); err != nil {
			return err
		}
		for name := range allowedLibs {
			cur := name
			for hop := 0; hop < 6; hop++ {
				if data, ok := libReg[cur]; ok {
					dst, jerr := safeJoinExtract(libOutDir, name)
					if jerr != nil {
						return jerr
					}
					if err := os.WriteFile(dst, data, 0o644); err != nil {
						return err
					}
					break
				}
				next, ok := libLinks[cur]
				if !ok || next == "" || next == cur {
					break
				}
				cur = next
			}
		}
	}
	return nil
}

func writeTarRegFile(dst string, r io.Reader, size int64, mode os.FileMode) error {
	if size < 0 || size > (64<<20) {
		return bad("archivo fuera de tamaño permitido en .deb")
	}
	of, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	_, cErr := io.CopyN(of, r, size)
	clErr := of.Close()
	if cErr != nil {
		return cErr
	}
	return clErr
}
