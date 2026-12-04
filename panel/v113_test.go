package main

import (
	"archive/zip"
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func setupV113TestEnv(t *testing.T) func() {
	t.Helper()
	origData, origRoot, origMock := dataDir, fsRoot, mock
	tmp := t.TempDir()
	dataDir = filepath.Join(tmp, "data")
	fsRoot = filepath.Join(tmp, "root")
	mock = true
	_ = os.MkdirAll(dataDir, 0o700)
	_ = os.MkdirAll(filepath.Join(fsRoot, "data", "shared"), 0o755)
	_ = os.MkdirAll(filepath.Join(fsRoot, "etc", "systemd", "network"), 0o755)
	_ = os.MkdirAll(filepath.Join(fsRoot, "etc", "samba"), 0o755)
	_ = os.MkdirAll(filepath.Join(fsRoot, "etc", "ssh", "sshd_config.d"), 0o755)
	return func() {
		dataDir, fsRoot, mock = origData, origRoot, origMock
	}
}

func TestIfaceIPChangeResponse(t *testing.T) {
	defer setupV113TestEnv(t)()

	_ = writeSys(networkFile("eth0"), "[Match]\nName=eth0\n[Network]\nDHCP=no\nAddress=192.168.1.50/24\n", 0o644)
	req := httptest.NewRequest("POST", "/api/network/iface", bytes.NewBufferString(`{"iface":"eth0","mode":"static","address":"192.168.1.77","netmask":"255.255.255.0","gateway":"192.168.1.1"}`))
	res, err := postIface(req)
	if err != nil {
		t.Fatalf("postIface failed: %v", err)
	}
	m := res.(H)
	if m["prevIP"] != "192.168.1.50" || m["newIP"] != "192.168.1.77" {
		t.Fatalf("expected prevIP=192.168.1.50 newIP=192.168.1.77, got %#v", m)
	}
}

func TestNonBtrfsMountAndReadableDataMounts(t *testing.T) {
	defer setupV113TestEnv(t)()

	procSample := strings.Join([]string{
		"/dev/md0 / btrfs rw,relatime 0 0",
		"/dev/md127 /data btrfs rw,relatime 0 0",
		"/dev/sdb1 /disco_ntfs ntfs3 ro,nosuid,nodev 0 0",
		"/dev/sdc1 /disco_exfat exfat ro,nosuid,nodev 0 0",
		"/dev/sdd1 /disco_ext2 ext2 rw,relatime 0 0",
	}, "\n")
	rwMounts := parseDataMountsFromProc(procSample)
	if len(rwMounts) != 2 || rwMounts[0] != "/data" || rwMounts[1] != "/disco_ext2" {
		t.Fatalf("unexpected rwMounts: %#v", rwMounts)
	}
	allReadable := parseReadableDataMountsFromProc(procSample)
	if len(allReadable) != 4 {
		t.Fatalf("expected 4 readable mounts including RO ntfs3/exfat, got %#v", allReadable)
	}

	// Verificar detección volumesFrom() con NTFS / ext4 / exFAT / vfat
	devs := []lsblkDev{
		{
			Name: "sdb", Type: "disk", Tran: "usb",
			Children: []lsblkDev{
				{Name: "sdb1", Type: "part", Fstype: "ntfs", Label: "WIN_USB", UUID: "ABCD-1234", Size: json.Number("1000000000")},
				{Name: "sdb2", Type: "part", Fstype: "vfat", Label: "EFI", UUID: "EFI-1"},
			},
		},
	}
	origMock := mock
	mock = false
	vols := volumesFrom(devs)
	mock = origMock
	if len(vols) != 1 || vols[0].Fstype != "ntfs" || vols[0].IsBtrfs || !vols[0].Removable {
		t.Fatalf("expected 1 removable ntfs volume (skipping unmounted EFI), got %#v", vols)
	}
}

func TestBtrfsVolumeAddDiskAndMdArrayGrow(t *testing.T) {
	defer setupV113TestEnv(t)()
	origVols := append([]Volume(nil), mockVols...)
	origArrays := append([]mockArraySpec(nil), mockArrays...)
	defer func() {
		mockMu.Lock()
		mockVols = origVols
		mockArrays = origArrays
		mockMu.Unlock()
	}()

	// Mock volume add disk: preparar un disco libre temporal
	mockMu.Lock()
	mockArrays = []mockArraySpec{{
		Name: "md127", Level: "raid1",
		Devices: []MdDev{{Name: "sda", Role: "0"}, {Name: "sdb", Role: "1"}},
		Blocks:  4000000,
	}}
	mockMu.Unlock()

	reqAdd := httptest.NewRequest("POST", "/api/storage/volume/add-disk", bytes.NewBufferString(`{"mount":"/data","device":"sdc","profile":"meta-raid1","confirm":"sdc"}`))
	if _, err := postVolumeAddDisk(reqAdd); err != nil {
		t.Fatalf("postVolumeAddDisk failed: %v", err)
	}

	// Protección de array del sistema md0
	reqSys := httptest.NewRequest("POST", "/api/storage/array/grow", bytes.NewBufferString(`{"array":"md0","action":"expand","confirm":"md0"}`))
	if _, err := postArrayGrow(reqSys); err == nil {
		t.Fatal("expected md0 array grow to be rejected")
	}

	// Migración raid1 -> raid5 en mock
	reqMig := httptest.NewRequest("POST", "/api/storage/array/grow", bytes.NewBufferString(`{"array":"md127","action":"migrate","targetLevel":"raid5","device":"sdd","confirm":"md127"}`))
	if _, err := postArrayGrow(reqMig); err != nil {
		t.Fatalf("postArrayGrow migrate raid1->raid5 failed: %v", err)
	}
	// Expand size=max
	mockMu.Lock()
	mockArrays[0].Action = ""
	mockMu.Unlock()
	reqExp := httptest.NewRequest("POST", "/api/storage/array/grow", bytes.NewBufferString(`{"array":"md127","action":"expand","confirm":"md127"}`))
	if _, err := postArrayGrow(reqExp); err != nil {
		t.Fatalf("postArrayGrow expand failed: %v", err)
	}
}

func TestQuotasAndRecycleAutoPurge(t *testing.T) {
	defer setupV113TestEnv(t)()

	sharesMu.Lock()
	sharesLoaded = true
	shares = []ShareFolder{{
		Name:    "docs",
		Path:    "/data/shared",
		QuotaGB: 50,
		SMB:     ShareProtocol{Enabled: true, Recycle: true},
	}}
	_ = syncShareConfigs()
	sharesMu.Unlock()

	if smb := readSys("/etc/samba/smb.conf"); !strings.Contains(smb, "dfree command = /usr/local/sbin/jeconas-dfree") {
		t.Fatalf("expected dfree command in smb.conf, got:\n%s", smb)
	}
	if _, err := os.Stat(sysPath("/run/jeconas/quotas.tsv")); err != nil {
		t.Fatalf("expected /run/jeconas/quotas.tsv generated: %v", err)
	}

	// Crear papelera .recycle con un fichero antiguo (40 días), uno reciente (1 día) y un symlink hacia fuera
	recHost := sysPath("/data/shared/.recycle")
	outside := filepath.Join(fsRoot, "outside-secret.txt")
	_ = os.WriteFile(outside, []byte("keep-me"), 0o644)
	_ = os.MkdirAll(filepath.Join(recHost, "sub"), 0o755)
	oldFile := filepath.Join(recHost, "sub", "viejo.txt")
	newFile := filepath.Join(recHost, "nuevo.txt")
	_ = os.WriteFile(oldFile, []byte("old-data"), 0o644)
	_ = os.WriteFile(newFile, []byte("new-data"), 0o644)
	oldTime := time.Now().Add(-40 * 24 * time.Hour)
	_ = os.Chtimes(oldFile, oldTime, oldTime)
	_ = os.Symlink(outside, filepath.Join(recHost, "evil-link"))

	purged, freed := purgeShareRecycleBin("/data/shared", 30, 0, time.Now())
	if purged != 1 || freed != 8 {
		t.Fatalf("expected 1 purged file (8 bytes), got purged=%d freed=%d", purged, freed)
	}
	if _, err := os.Stat(oldFile); !os.IsNotExist(err) {
		t.Fatal("expected oldFile to be deleted")
	}
	if _, err := os.Stat(newFile); err != nil {
		t.Fatal("expected newFile to remain")
	}
	if _, err := os.Stat(outside); err != nil {
		t.Fatal("expected symlink target outside .recycle to remain untouched")
	}
}

func TestRcloneObscureConfigAndCloudJobValidation(t *testing.T) {
	defer setupV113TestEnv(t)()

	obs, err := rcloneObscure("MiClaveSecreta123")
	if err != nil || obs == "" || obs == "MiClaveSecreta123" {
		t.Fatalf("unexpected rcloneObscure output: %q err=%v", obs, err)
	}

	cloudMu.Lock()
	cloudLoaded = true
	cloudState = cloudBackupState{}
	cloudMu.Unlock()

	remBody := `{"name":"b2_main","provider":"b2","bucket":"nas-bak","accessKey":"acc123","secretKey":"sec456","cryptEnabled":true,"cryptPass":"ClaveCrypt99!"}`
	if _, err := postCloudRemoteSave(httptest.NewRequest("POST", "/api/backups/cloud/remote/save", bytes.NewBufferString(remBody))); err != nil {
		t.Fatalf("postCloudRemoteSave failed: %v", err)
	}
	confBytes, err := os.ReadFile(filepath.Join(dataDir, "rclone.conf"))
	if err != nil {
		t.Fatalf("missing rclone.conf: %v", err)
	}
	confTxt := string(confBytes)
	if !strings.Contains(confTxt, "[b2_main]") || !strings.Contains(confTxt, "[b2_main_crypt]") || strings.Contains(confTxt, "ClaveCrypt99!") {
		t.Fatalf("unexpected rclone.conf content:\n%s", confTxt)
	}

	// GET debe redactar secretos
	res, _ := getCloudBackups(httptest.NewRequest("GET", "/api/backups/cloud", nil))
	rems := res.(H)["remotes"].([]CloudRemote)
	if len(rems) != 1 || rems[0].SecretKey != "" || rems[0].CryptPass != "" || !rems[0].HasSecret {
		t.Fatalf("secrets leaked in getCloudBackups: %+v", rems)
	}
}

func TestPanelPortsValidationAndReservedConflicts(t *testing.T) {
	if err := validatePanelPorts(80, 443, 5006); err != nil {
		t.Fatalf("expected 80/443 valid: %v", err)
	}
	if err := validatePanelPorts(8080, 8443, 5006); err != nil {
		t.Fatalf("expected 8080/8443 valid: %v", err)
	}
	if err := validatePanelPorts(8080, 8080, 5006); err == nil {
		t.Fatal("expected equal HTTP/HTTPS ports to fail")
	}
	if err := validatePanelPorts(80, 445, 5006); err == nil {
		t.Fatal("expected reserved SMB port 445 to fail")
	}
	if err := validatePanelPorts(80, 5006, 5006); err == nil {
		t.Fatal("expected active WebDAV port conflict to fail")
	}
}

func TestACMEv2FlowMockServerAndHotSwap(t *testing.T) {
	defer setupV113TestEnv(t)()

	caKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	var srvURL string
	var csrPub any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Replay-Nonce", "nonce-123")
		switch r.URL.Path {
		case "/directory":
			_ = json.NewEncoder(w).Encode(map[string]string{
				"newNonce":   srvURL + "/new-nonce",
				"newAccount": srvURL + "/new-acct",
				"newOrder":   srvURL + "/new-order",
			})
		case "/new-nonce":
			w.WriteHeader(204)
		case "/new-acct":
			w.Header().Set("Location", srvURL+"/acct/1")
			w.WriteHeader(201)
			_, _ = w.Write([]byte(`{"status":"valid"}`))
		case "/new-order":
			w.Header().Set("Location", srvURL+"/order/1")
			w.WriteHeader(201)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status":         "pending",
				"authorizations": []string{srvURL + "/authz/1"},
				"finalize":       srvURL + "/finalize/1",
			})
		case "/authz/1":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": "valid",
				"challenges": []map[string]string{
					{"type": "http-01", "url": srvURL + "/chall/1", "token": "tok123"},
				},
			})
		case "/chall/1":
			_, _ = w.Write([]byte(`{"status":"valid"}`))
		case "/finalize/1":
			var env struct {
				Payload string `json:"payload"`
			}
			_ = json.NewDecoder(r.Body).Decode(&env)
			if pb, err := base64.RawURLEncoding.DecodeString(env.Payload); err == nil {
				var pay struct {
					CSR string `json:"csr"`
				}
				if json.Unmarshal(pb, &pay) == nil {
					if cb, err2 := base64.RawURLEncoding.DecodeString(pay.CSR); err2 == nil {
						if csr, err3 := x509.ParseCertificateRequest(cb); err3 == nil {
							csrPub = csr.PublicKey
						}
					}
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status":      "valid",
				"certificate": srvURL + "/cert/1",
			})
		case "/cert/1":
			serial, _ := rand.Int(rand.Reader, big.NewInt(1<<60))
			tpl := x509.Certificate{
				SerialNumber: serial,
				Subject:      pkix.Name{CommonName: "nas.example.org"},
				NotBefore:    time.Now().Add(-time.Hour),
				NotAfter:     time.Now().Add(90 * 24 * time.Hour),
				DNSNames:     []string{"nas.example.org"},
			}
			pub := csrPub
			if pub == nil {
				pub = &caKey.PublicKey
			}
			der, _ := x509.CreateCertificate(rand.Reader, &tpl, &tpl, pub, caKey)
			_, _ = w.Write(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	origProd := acmeDirectoryProd
	acmeDirectoryProd = srvURL + "/directory"
	defer func() { acmeDirectoryProd = origProd }()

	req := httptest.NewRequest("POST", "/api/system/acme/issue", bytes.NewBufferString(`{"domain":"nas.example.org","email":"a@example.org","challengeType":"http-01","staging":false}`))
	if _, err := postACMEIssue(req); err != nil {
		t.Fatalf("postACMEIssue failed: %v", err)
	}
	if !isAllowedACMERequestHost("nas.example.org") {
		t.Fatal("expected ACME domain allowed in validRequestHost")
	}
	if _, ok := loadACMECertIfValid(); !ok {
		t.Fatal("expected stored ACME certificate to be valid")
	}
}

func TestTOTPGenerationVerificationReplayAndRecovery(t *testing.T) {
	defer setupV113TestEnv(t)()
	authMu.Lock()
	clear(sessions)
	auth = authConf{User: "admin"}
	_ = setAdminPassword("ClaveSegura123", false)
	authMu.Unlock()

	setupRes, err := post2FASetup(httptest.NewRequest("POST", "/api/auth/2fa/setup", nil))
	if err != nil {
		t.Fatalf("post2FASetup failed: %v", err)
	}
	sec := setupRes.(H)["secret"].(string)
	codeNow, ok := totpCodeAt(sec, time.Now().Unix()/30)
	if !ok {
		t.Fatal("totpCodeAt failed")
	}

	enReq := httptest.NewRequest("POST", "/api/auth/2fa/enable", bytes.NewBufferString(`{"password":"ClaveSegura123","code":"`+codeNow+`"}`))
	enRes, err := post2FAEnable(enReq)
	if err != nil {
		t.Fatalf("post2FAEnable failed: %v", err)
	}
	recCodes := enRes.(H)["recoveryCodes"].([]string)
	if len(recCodes) != 8 {
		t.Fatalf("expected 8 recovery codes, got %d", len(recCodes))
	}

	// Mismo código TOTP en el mismo paso debe fallar por anti-replay
	if verifyAndConsumeTOTPOrRecovery(codeNow) {
		t.Fatal("expected TOTP replay within same step to be rejected")
	}

	// Login sin totp devuelve 401 totpRequired=true
	w1 := httptest.NewRecorder()
	r1 := httptest.NewRequest("POST", "/api/login", bytes.NewBufferString(`{"user":"admin","password":"ClaveSegura123"}`))
	r1.RemoteAddr = "192.168.1.99:40000"
	handleLogin(w1, r1)
	if w1.Code != 401 || !strings.Contains(w1.Body.String(), `"totpRequired":true`) {
		t.Fatalf("expected 401 totpRequired=true, got %d %s", w1.Code, w1.Body.String())
	}

	// Login con código de recuperación de un solo uso triunfa y luego ese mismo código falla
	w2 := httptest.NewRecorder()
	r2 := httptest.NewRequest("POST", "/api/login", bytes.NewBufferString(`{"user":"admin","password":"ClaveSegura123","totp":"`+recCodes[0]+`"}`))
	r2.RemoteAddr = "192.168.1.99:40001"
	handleLogin(w2, r2)
	if w2.Code != 200 {
		t.Fatalf("expected 200 login with recovery code, got %d %s", w2.Code, w2.Body.String())
	}
	if verifyAndConsumeTOTPOrRecovery(recCodes[0]) {
		t.Fatal("expected recovery code to be single-use")
	}
}

func TestFirewallNftSyntaxAndBlockedIPsUnblock(t *testing.T) {
	defer setupV113TestEnv(t)()

	cfg := FirewallConfig{
		Enabled:         true,
		DefaultPolicy:   "drop",
		AllowLAN:        true,
		AllowPanelPorts: true,
		Rules: []FirewallRule{
			{ID: "r1", Name: "RustDesk", Enabled: true, Proto: "tcpudp", Port: "21115-21119", Action: "accept"},
		},
		BlockedIPs: []BlockedIP{
			{IP: "203.0.113.77", Reason: "Test", CreatedAt: "2026-12-03"},
		},
	}
	nftTxt := renderFirewallNft(cfg, PanelPortsConf{HTTPPort: 80, HTTPSPort: 443})
	cleanTxt := strings.Replace(nftTxt, "delete table inet jeconas_fw\n", "", 1)
	nftFile := filepath.Join(dataDir, "test-fw.nft")
	_ = os.WriteFile(nftFile, []byte(cleanTxt), 0o644)
	if out, err := exec.Command("nft", "-c", "-f", nftFile).CombinedOutput(); err != nil {
		t.Fatalf("nft -c -f failed: %v\n%s\nRuleset:\n%s", err, string(out), cleanTxt)
	}

	// Anti-autolockout
	blkReq := httptest.NewRequest("POST", "/api/network/firewall/block", bytes.NewBufferString(`{"ip":"192.168.1.44"}`))
	blkReq.RemoteAddr = "192.168.1.44:50000"
	if _, err := postFirewallBlockIP(blkReq); err == nil {
		t.Fatal("expected blocking own IP to fail")
	}

	// Bloqueo y desbloqueo unificado (loginFails + firewall)
	loginFails.Lock()
	loginFails.m["198.51.100.5"] = make([]time.Time, 8)
	for i := range loginFails.m["198.51.100.5"] {
		loginFails.m["198.51.100.5"][i] = time.Now()
	}
	loginFails.Unlock()
	if len(getLoginBlockedIPs()) == 0 {
		t.Fatal("expected login blocked IP reported")
	}
	if _, err := postFirewallUnblockIP(httptest.NewRequest("POST", "/api/network/firewall/unblock", bytes.NewBufferString(`{"ip":"198.51.100.5"}`))); err != nil {
		t.Fatalf("postFirewallUnblockIP failed: %v", err)
	}
	if len(getLoginBlockedIPs()) != 0 {
		t.Fatal("expected login blocked IP cleared")
	}
}

func TestTimeMachineSmbConfigWebDAVAndSFTP(t *testing.T) {
	defer setupV113TestEnv(t)()

	sharesMu.Lock()
	sharesLoaded = true
	shares = []ShareFolder{{
		Name: "TimeMachine",
		Path: "/data/shared",
		SMB:  ShareProtocol{Enabled: true, TimeMachine: true, TimeMachineMaxSize: 500},
	}}
	_ = syncShareConfigs()
	sharesMu.Unlock()

	smb := readSys("/etc/samba/smb.conf")
	if !strings.Contains(smb, "fruit:time machine = yes") || !strings.Contains(smb, "fruit:time machine max size = 500G") {
		t.Fatalf("missing Time Machine vfs_fruit directives in smb.conf:\n%s", smb)
	}

	authMu.Lock()
	auth = authConf{User: "admin"}
	_ = setAdminPassword("ClaveWebDAV1", false)
	authMu.Unlock()

	h := newWebDAVHandler(WebDAVConfig{Enabled: true, RootPath: "/data/shared", Username: "admin"})

	// PUT archivo
	putReq := httptest.NewRequest("PUT", "/nota.txt", bytes.NewBufferString("hola webdav"))
	putReq.SetBasicAuth("admin", "ClaveWebDAV1")
	wPut := httptest.NewRecorder()
	h.ServeHTTP(wPut, putReq)
	if wPut.Code != 201 && wPut.Code != 204 {
		t.Fatalf("WebDAV PUT expected 201/204, got %d %s", wPut.Code, wPut.Body.String())
	}

	// PROPFIND Depth 1
	pfReq := httptest.NewRequest("PROPFIND", "/", nil)
	pfReq.Header.Set("Depth", "1")
	pfReq.SetBasicAuth("admin", "ClaveWebDAV1")
	wPF := httptest.NewRecorder()
	h.ServeHTTP(wPF, pfReq)
	if wPF.Code != 207 || !strings.Contains(wPF.Body.String(), "nota.txt") {
		t.Fatalf("WebDAV PROPFIND expected 207 with nota.txt, got %d %s", wPF.Code, wPF.Body.String())
	}

	// Path traversal rechazado
	badReq := httptest.NewRequest("GET", "/../../etc/passwd", nil)
	badReq.SetBasicAuth("admin", "ClaveWebDAV1")
	wBad := httptest.NewRecorder()
	h.ServeHTTP(wBad, badReq)
	if wBad.Code == 200 {
		t.Fatal("WebDAV allowed path traversal!")
	}

	// SFTP chroot config
	sftpReq := httptest.NewRequest("POST", "/api/shares/sftp", bytes.NewBufferString(`{"enabled":true,"chrootEnabled":true,"rootPath":"/data","allowUsers":"usuario"}`))
	if _, err := postSFTP(sftpReq); err != nil {
		t.Fatalf("postSFTP failed: %v", err)
	}
	if cfg := readSys("/etc/ssh/sshd_config.d/jeconas-sftp.conf"); !strings.Contains(cfg, "ChrootDirectory /data") {
		t.Fatalf("missing SFTP chroot directive:\n%s", cfg)
	}
}

func TestPublicTempLinksFileDirPasswordExpiry(t *testing.T) {
	defer setupV113TestEnv(t)()

	linksMu.Lock()
	linksLoaded = true
	publicLinks = nil
	linksMu.Unlock()

	_ = os.WriteFile(sysPath("/data/shared/hola.txt"), []byte("contenido-secreto"), 0o644)
	_ = os.MkdirAll(sysPath("/data/shared/carpeta"), 0o755)
	_ = os.WriteFile(sysPath("/data/shared/carpeta/uno.txt"), []byte("zip-1"), 0o644)

	// 1. Archivo protegido con contraseña y maxDownloads=1
	res, err := postPublicLinkCreate(httptest.NewRequest("POST", "/api/files/links/create",
		bytes.NewBufferString(`{"path":"/data/shared/hola.txt","expireHours":24,"maxDownloads":1,"password":"Pass99"}`)))
	if err != nil {
		t.Fatalf("postPublicLinkCreate file failed: %v", err)
	}
	tok := res.(H)["link"].(PublicLink).ID

	mux := buildAppMux()
	// GET sin clave muestra formulario HTML
	wGet := httptest.NewRecorder()
	mux.ServeHTTP(wGet, httptest.NewRequest("GET", "/s/"+tok, nil))
	if wGet.Code != 200 || !strings.Contains(wGet.Body.String(), "<form") {
		t.Fatalf("expected password HTML form, got %d", wGet.Code)
	}
	// POST clave incorrecta -> 403
	wWrong := httptest.NewRecorder()
	rWrong := httptest.NewRequest("POST", "/s/"+tok, strings.NewReader("password=bad"))
	rWrong.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	mux.ServeHTTP(wWrong, rWrong)
	if wWrong.Code != 403 {
		t.Fatalf("expected 403 for wrong link password, got %d", wWrong.Code)
	}
	// POST clave correcta -> 200 + descarga
	wOk := httptest.NewRecorder()
	rOk := httptest.NewRequest("POST", "/s/"+tok, strings.NewReader("password=Pass99"))
	rOk.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	mux.ServeHTTP(wOk, rOk)
	if wOk.Code != 200 || wOk.Body.String() != "contenido-secreto" {
		t.Fatalf("expected file download, got %d %q", wOk.Code, wOk.Body.String())
	}
	// Segundo intento supera maxDownloads=1 -> 410 Gone
	wGone := httptest.NewRecorder()
	mux.ServeHTTP(wGone, httptest.NewRequest("GET", "/s/"+tok, nil))
	if wGone.Code != 410 {
		t.Fatalf("expected 410 Gone after maxDownloads reached, got %d", wGone.Code)
	}

	// 2. Carpeta -> streaming ZIP al vuelo
	resDir, err := postPublicLinkCreate(httptest.NewRequest("POST", "/api/files/links/create",
		bytes.NewBufferString(`{"path":"/data/shared/carpeta","expireHours":1,"maxDownloads":0}`)))
	if err != nil {
		t.Fatalf("postPublicLinkCreate dir failed: %v", err)
	}
	tokDir := resDir.(H)["link"].(PublicLink).ID
	wZip := httptest.NewRecorder()
	mux.ServeHTTP(wZip, httptest.NewRequest("GET", "/s/"+tokDir, nil))
	if wZip.Code != 200 || !strings.Contains(wZip.Header().Get("Content-Type"), "application/zip") {
		t.Fatalf("expected ZIP stream, got %d ct=%s", wZip.Code, wZip.Header().Get("Content-Type"))
	}
	zr, err := zip.NewReader(bytes.NewReader(wZip.Body.Bytes()), int64(wZip.Body.Len()))
	if err != nil || len(zr.File) != 1 || zr.File[0].Name != "uno.txt" {
		t.Fatalf("unexpected ZIP contents: err=%v files=%v", err, zr)
	}
}

func TestRN104MirrorSfdiskScriptAndGrowLogic(t *testing.T) {
	sc := sfdiskScriptRN104Mirror()
	for _, want := range []string{
		"label: gpt",
		"4096M",
		"512M",
		"A19D880F-05FC-4D3B-A006-743F0F84911E",
		`name="root"`,
		`name="swap"`,
		`name="data"`,
	} {
		if !strings.Contains(sc, want) {
			t.Fatalf("sfdiskScriptRN104Mirror missing %q in:\n%s", want, sc)
		}
	}
	if shouldGrowMirrorAfterAdd(1, 2) {
		t.Fatal("degraded array should not grow raid-devices when replacing a missing disk")
	}
	if !shouldGrowMirrorAfterAdd(0, 1) || !shouldGrowMirrorAfterAdd(0, 2) {
		t.Fatal("healthy mirror should grow raid-devices when adding a new disk")
	}
}
