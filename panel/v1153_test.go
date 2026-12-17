package main

import (
	"crypto/tls"
	"crypto/x509"
	"net"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCertCoversIPv4sAndDynamicGetCertificate(t *testing.T) {
	origData := dataDir
	origMock := mock
	dataDir = t.TempDir()
	mock = false
	defer func() {
		dataDir = origData
		mock = origMock
		tlsCertMu.Lock()
		activeCert = nil
		tlsCertMu.Unlock()
	}()

	ca, caKey, err := loadOrCreateCA()
	if err != nil {
		t.Fatalf("loadOrCreateCA: %v", err)
	}
	c, err := generateLeafCertSignedByCA(ca, caKey)
	if err != nil {
		t.Fatalf("generateLeafCertSignedByCA: %v", err)
	}
	leaf, err := x509.ParseCertificate(c.Certificate[0])
	if err != nil {
		t.Fatalf("ParseCertificate: %v", err)
	}
	if !certCoversIPv4s(leaf, []net.IP{net.ParseIP("127.0.0.1")}) {
		t.Fatalf("expected loopback covered")
	}
	if certCoversIPv4s(leaf, []net.IP{net.ParseIP("198.51.100.77")}) {
		t.Fatalf("did not expect unconfigured TEST-NET-2 IP covered")
	}
	// Invocar getActiveCertificate sin SNI (como acceso directo por IP)
	got, err := getActiveCertificate(&tls.ClientHelloInfo{})
	if err != nil || got == nil || len(got.Certificate) == 0 {
		t.Fatalf("getActiveCertificate sin SNI falló: err=%v", err)
	}
	// Simular regeneración posterior: debe actualizar activeCert al instante sin reiniciar
	c2, err := generateLeafCertSignedByCA(ca, caKey)
	if err != nil {
		t.Fatalf("regen failed: %v", err)
	}
	got2, err := getActiveCertificate(&tls.ClientHelloInfo{})
	if err != nil || got2 == nil {
		t.Fatalf("getActiveCertificate post-regen failed: %v", err)
	}
	if string(got2.Certificate[0]) != string(c2.Certificate[0]) {
		t.Fatalf("expected dynamic activeCert update without SNI")
	}
}

func TestParseBtrfsShowDevicesAndHasActiveRaidResync(t *testing.T) {
	sample := `Label: 'jeconas:qa1'  uuid: 0ad7f520-be47-4fcc-b43b-3c12156a1a98
	Total devices 2 FS bytes used 144.00KiB
	devid    1 size 927.01GiB used 2.02GiB path /dev/sdc3
	devid    2 size 927.01GiB used 2.03GiB path /dev/sdd3
`
	devs := parseBtrfsShowDevices(sample)
	if len(devs) != 2 || devs[0] != "/dev/sdc3" || devs[1] != "/dev/sdd3" {
		t.Fatalf("unexpected btrfs devices: %#v", devs)
	}
	mdResync := `md127 : active raid1 sdd3[1] sdc3[0]
      [>....................]  resync =  1.2% (11520/971923456) finish=89.1min speed=164000K/sec`
	if !hasActiveRaidResync(mdResync) {
		t.Fatalf("expected resync detection")
	}
	mdClean := `md0 : active raid1 sdd1[3] sdc1[2] sda1[1]
      4190208 blocks super 1.2 [3/3] [UUU]`
	if hasActiveRaidResync(mdClean) {
		t.Fatalf("did not expect resync on clean array")
	}
}

func TestGetFilesListFallbackAndTraversalGuard(t *testing.T) {
	origData := dataDir
	origFS := fsRoot
	origMock := mock
	dataDir = t.TempDir()
	fsRoot = dataDir
	mock = true
	defer func() {
		dataDir = origData
		fsRoot = origFS
		mock = origMock
	}()

	mnt := filepath.Join(dataDir, "data")
	if err := os.MkdirAll(filepath.Join(mnt, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}

	// Sin fallback=1, una ruta inexistente sigue dando 400
	reqNoFb := httptest.NewRequest("GET", "/api/files/list?path=%2Fmissingvol", nil)
	if _, err := getFilesList(reqNoFb); err == nil {
		t.Fatalf("expected error without fallback=1 for missing volume")
	}
	// Con fallback=1 y ruta limpia inexistente, cae con éxito al primer volumen montado (/data)
	reqFb := httptest.NewRequest("GET", "/api/files/list?path=%2Fmissingvol&fallback=1", nil)
	res, err := getFilesList(reqFb)
	if err != nil {
		t.Fatalf("expected fallback to /data, got err: %v", err)
	}
	m, ok := res.(H)
	if !ok || m["current"] != "/data" {
		t.Fatalf("expected current=/data, got %#v", res)
	}
	// Con fallback=1 en una subcarpeta borrada de un volumen montado, cae a la raíz (/data)
	reqSub := httptest.NewRequest("GET", "/api/files/list?path=%2Fdata%2Fdeleted_sub&fallback=1", nil)
	resSub, err := getFilesList(reqSub)
	if err != nil {
		t.Fatalf("expected fallback to /data on missing subfolder, got err: %v", err)
	}
	if m2, ok := resSub.(H); !ok || m2["current"] != "/data" {
		t.Fatalf("expected current=/data for deleted subfolder, got %#v", resSub)
	}
	// Con fallback=1 pero path traversal, debe seguir bloqueado
	reqEvil := httptest.NewRequest("GET", "/api/files/list?path=..%2Fetc%2Fpasswd&fallback=1", nil)
	if _, err := getFilesList(reqEvil); err == nil {
		t.Fatalf("expected traversal path to remain rejected even with fallback=1")
	}
}

func TestPruneOrphanedSharesForMount(t *testing.T) {
	origData := dataDir
	origMock := mock
	dataDir = t.TempDir()
	mock = true
	defer func() {
		dataDir = origData
		mock = origMock
		sharesMu.Lock()
		shares = nil
		sharesLoaded = false
		sharesMu.Unlock()
	}()

	sharesMu.Lock()
	sharesLoaded = true
	shares = []ShareFolder{
		{Name: "Pruebas", Path: "/data/Pruebas"},
		{Name: "RootData", Path: "/data"},
		{Name: "Fotos", Path: "/data2/Fotos"},
	}
	_ = saveJSON("shares.json", shares)
	sharesMu.Unlock()

	n := pruneOrphanedSharesForMount("/data")
	if n != 2 {
		t.Fatalf("expected 2 orphaned shares removed for /data, got %d", n)
	}
	sharesMu.Lock()
	rem := append([]ShareFolder(nil), shares...)
	sharesMu.Unlock()
	if len(rem) != 1 || rem[0].Name != "Fotos" || !strings.HasPrefix(rem[0].Path, "/data2/") {
		t.Fatalf("unexpected remaining shares: %#v", rem)
	}
}

func TestNormalizeRouterServiceState(t *testing.T) {
	u := SystemdUnit{Name: "jeconas-router", ActiveState: "active", SubState: "exited", Enabled: true}
	normalizeRouterServiceState(&u, false)
	if u.ActiveState != "inactive" || u.SubState != "dead" {
		t.Fatalf("expected inactive/dead when router.nft absent, got %#v", u)
	}
	u2 := SystemdUnit{Name: "jeconas-router", ActiveState: "active", SubState: "exited", Enabled: true}
	normalizeRouterServiceState(&u2, true)
	if u2.ActiveState != "active" {
		t.Fatalf("expected active preserved when router.nft exists, got %#v", u2)
	}
}
