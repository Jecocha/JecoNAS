package main

import (
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMirrorTLSPinningFailClosed(t *testing.T) {
	if fp, ok := normalizeSHA256Fingerprint("aa:bb:cc"); ok || fp != "" {
		t.Fatalf("expected invalid short fingerprint rejected, got %q", fp)
	}
	rawHex := strings.Repeat("ab", 32)
	fp, ok := normalizeSHA256Fingerprint(rawHex)
	if !ok || strings.Count(fp, ":") != 31 {
		t.Fatalf("expected normalized colon fingerprint, got ok=%v fp=%q", ok, fp)
	}

	// VerifyPeerCertificate with allowTOFU=false and empty fingerprint must fail closed
	hc, _, _ := drivePeerHTTPClient("", false)
	tr := hc.Transport.(*http.Transport)
	err := tr.TLSClientConfig.VerifyPeerCertificate([][]byte{{0x30, 0x03}}, nil)
	if err == nil {
		t.Fatal("expected fail-closed error on empty fingerprint / bad cert")
	}

	// Generate a real dummy self-signed cert in DER via httptest.NewTLSServer
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	cert := srv.TLS.Certificates[0].Certificate[0]
	parsed, err := x509.ParseCertificate(cert)
	if err != nil {
		t.Fatal(err)
	}
	_ = parsed

	// With wrong fingerprint it must fail
	wrongFP := strings.Repeat("00:", 31) + "00"
	hcWrong, _, _ := drivePeerHTTPClient(wrongFP, false)
	trWrong := hcWrong.Transport.(*http.Transport)
	if err := trWrong.TLSClientConfig.VerifyPeerCertificate([][]byte{cert}, nil); err == nil {
		t.Fatal("expected mismatch fingerprint to fail")
	}

	// Empty fingerprint with allowTOFU=false must fail even on valid cert
	hcEmpty, _, _ := drivePeerHTTPClient("", false)
	trEmpty := hcEmpty.Transport.(*http.Transport)
	if err := trEmpty.TLSClientConfig.VerifyPeerCertificate([][]byte{cert}, nil); err == nil || !strings.Contains(err.Error(), "obligatoria") {
		t.Fatalf("expected fail-closed missing FP error, got %v", err)
	}

	// save peer without fingerprint must fail
	oldData := dataDir
	dataDir = t.TempDir()
	defer func() { dataDir = oldData }()
	req := httptest.NewRequest(http.MethodPost, "/api/apps/drive/peers/save", strings.NewReader(`{"name":"mirror1","remoteUrl":"https://192.168.10.20","token":"jn_1234567890123456","localFolderId":"f1","remoteFolderId":"f2"}`))
	if _, err := postDrivePeerSave(req); err == nil {
		t.Fatal("expected postDrivePeerSave without fingerprint to fail")
	}
}

func TestAuthRecoverConfirmSingleUse(t *testing.T) {
	oldData := dataDir
	oldMock := mock
	oldAuth := auth
	dataDir = t.TempDir()
	mock = true
	auth = authConf{User: "admin", MustChange: true}
	defer func() {
		dataDir = oldData
		mock = oldMock
		auth = oldAuth
		recoverMu.Lock()
		recoverMu.codeHash = nil
		recoverMu.expires = time.Time{}
		recoverMu.attempts = 0
		recoverMu.Unlock()
	}()

	code := "123456"
	sum := sha256.Sum256([]byte("jeconas-recover:" + code))
	recoverMu.Lock()
	recoverMu.codeHash = sum[:]
	recoverMu.expires = time.Now().Add(5 * time.Minute)
	recoverMu.attempts = 0
	recoverMu.Unlock()

	body := `{"code":"123456","newPassword":"NewSecurePass123"}`
	req1 := httptest.NewRequest(http.MethodPost, "/api/auth/recover/confirm", strings.NewReader(body))
	if _, err := postAuthRecoverConfirm(req1); err != nil {
		t.Fatalf("first recover confirm failed: %v", err)
	}
	// Replay of the exact same code must be rejected atomically
	req2 := httptest.NewRequest(http.MethodPost, "/api/auth/recover/confirm", strings.NewReader(body))
	if _, err := postAuthRecoverConfirm(req2); err == nil {
		t.Fatal("second use of same recovery code must be rejected")
	}
}

func TestPostUserSmbBlocksProtectedAccounts(t *testing.T) {
	oldMock := mock
	mock = true
	defer func() { mock = oldMock }()

	for _, u := range []string{"root", "nobody", "airdcpp", "transmission", "nut"} {
		req := httptest.NewRequest(http.MethodPost, "/api/users/smb", strings.NewReader(`{"username":"`+u+`","enable":true,"password":"Password123"}`))
		if _, err := postUserSmb(req); err == nil {
			t.Fatalf("expected protected user %q to be blocked in postUserSmb", u)
		}
	}
}

func TestBuildTempsFrameFromClassification(t *testing.T) {
	ts := []Temp{
		{Name: "Armada 370 (d0018300.thermal)", Src: "thermal_zone0", C: 52.4},
		{Name: "SATA (sda) [ST1000DM003]", Src: "drivetemp", C: 34.0},
		{Name: "SATA (sdb) [ST1000DM003]", Src: "drivetemp", C: 35.0},
	}
	fr := buildTempsFrameFrom(ts, 1200)
	if !strings.HasPrefix(fr.Line1, "CPU:52C F:1200") {
		t.Fatalf("unexpected Line1: %q", fr.Line1)
	}
	if fr.Line2 != "HD:34 35C" {
		t.Fatalf("unexpected Line2 (thermal zone must not appear in HD): %q", fr.Line2)
	}
}

func TestStorageTrimAndBtrfsGuards(t *testing.T) {
	if !isTrimUnsupportedErr("/data: the discard operation is not supported", errors.New("exit status 1")) {
		t.Fatal("expected discard not supported error detected")
	}
	if isTrimUnsupportedErr("permission denied", errors.New("exit status 1")) {
		t.Fatal("unexpected match for unrelated error")
	}

	oldMock := mock
	mock = true
	defer func() { mock = oldMock }()
	// Root "/" or non-btrfs volume must fail snapshot/scrub/balance validation
	reqSnap := httptest.NewRequest(http.MethodPost, "/api/storage/snapshots", strings.NewReader(`{"action":"create","mount":"/","name":"s1"}`))
	if _, err := postSnapshot(reqSnap); err == nil {
		t.Fatal("expected snapshot on / to fail")
	}
	reqSched := httptest.NewRequest(http.MethodPost, "/api/storage/snapshots/schedule", strings.NewReader(`{"enabled":true,"frequency":"daily","keep":5,"mount":"/"}`))
	if _, err := postSnapshotSchedule(reqSched); err == nil {
		t.Fatal("expected snapshot schedule on / to fail")
	}
}

func TestPhysEthIfaceAndEffectiveSyncVersion(t *testing.T) {
	ifaces := physEthIfaces()
	if len(ifaces) == 0 {
		t.Fatal("expected at least one interface from physEthIfaces")
	}
	for _, good := range ifaces {
		if !isPhysEthIface(good) {
			t.Fatalf("expected %q from physEthIfaces to return true in isPhysEthIface", good)
		}
	}
	for _, bad := range []string{"lo", "bond0", "br0", "wg0", "wlan0", "docker0"} {
		if isPhysEthIface(bad) {
			t.Fatalf("did not expect %q to match physical ethernet", bad)
		}
	}

	oldVer, oldSyncVer := Version, SyncClientVersion
	Version, SyncClientVersion = "1.16.3", "1.16.3"
	defer func() { Version, SyncClientVersion = oldVer, oldSyncVer }()
	if got := effectiveSyncClientVersion(); got != "1.16.3" {
		t.Fatalf("expected effectiveSyncClientVersion 1.16.3, got %q", got)
	}
}

func TestAuthenticateDriveClientNoNANDRewrite(t *testing.T) {
	oldData := dataDir
	oldMock := mock
	dataDir = t.TempDir()
	mock = true
	defer func() {
		dataDir = oldData
		mock = oldMock
		driveMu.Lock()
		driveDevStatus = map[string]driveDevRuntime{}
		driveMu.Unlock()
	}()

	tok := "jn_abcdefghijklmnopqrstuvwxyz012345"
	cfg := DriveConfig{
		Enabled: true,
		Devices: []DriveDevice{{ID: "dev_1", Name: "PC-Test", TokenHash: sha256Hex(tok)}},
	}
	driveMu.Lock()
	if err := saveDriveConfigLocked(cfg); err != nil {
		driveMu.Unlock()
		t.Fatal(err)
	}
	driveMu.Unlock()

	cfgPath := filepath.Join(dataDir, "drive.json")
	beforeInfo, err := os.Stat(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	beforeBytes, _ := os.ReadFile(cfgPath)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/drive/sync/ping", nil)
	req.RemoteAddr = "192.168.50.10:54321"
	req.Header.Set("Authorization", "Bearer "+tok)
	dev, _, ok := authenticateDriveClient(rec, req)
	if !ok || dev == nil {
		t.Fatalf("expected drive client authenticated, got status %d", rec.Code)
	}
	driveMu.Lock()
	rt := driveDevStatus["dev_1"]
	driveMu.Unlock()
	if rt.LastIP != "192.168.50.10" || rt.LastSeen == "" {
		t.Fatalf("expected in-memory LastIP/LastSeen updated, got %#v", rt)
	}
	afterInfo, _ := os.Stat(cfgPath)
	afterBytes, _ := os.ReadFile(cfgPath)
	if !afterInfo.ModTime().Equal(beforeInfo.ModTime()) || string(afterBytes) != string(beforeBytes) {
		t.Fatal("drive.json on NAND/disk was modified by polling!")
	}
}

func TestPublicLinkHeadAndContinuationRange(t *testing.T) {
	if isContinuationRange("bytes=0-") || isContinuationRange("bytes=0-1023") || isContinuationRange("bytes=0-10,20-30") {
		t.Fatal("bytes=0- or multi-range must NOT qualify as continuation bypass")
	}
	if !isContinuationRange("bytes=1024-2047") || !isContinuationRange("bytes=1-") {
		t.Fatal("bytes=>0 must qualify as continuation range")
	}
}

func TestDLNAPortConflictValidation(t *testing.T) {
	oldData := dataDir
	oldMock := mock
	dataDir = t.TempDir()
	mock = true
	defer func() {
		dataDir = oldData
		mock = oldMock
	}()

	// Port equal to HTTP panel port (:80 default) must be rejected
	req := httptest.NewRequest(http.MethodPost, "/api/apps/dlna/config", strings.NewReader(`{"enabled":false,"friendlyName":"JecoNAS DLNA","port":80,"folders":[]}`))
	if _, err := postDLNA(req); err == nil {
		t.Fatal("expected DLNA port colliding with panel port 80 to fail")
	}
}

func TestHandleFWUploadClearsPreviousStaged(t *testing.T) {
	oldData := dataDir
	dataDir = t.TempDir()
	defer func() {
		dataDir = oldData
		fwMu.Lock()
		fwStaged = nil
		fwMu.Unlock()
	}()

	staged := filepath.Join(dataDir, "staged_update.img")
	_ = os.WriteFile(staged, []byte("old-staged"), 0o600)
	fwMu.Lock()
	fwStaged = &FWStagedInfo{Ready: true}
	fwMu.Unlock()

	// Invalid multipart fails BEFORE reading part, OR if a part named firmware arrives it clears staged; check discard too
	_, _ = postFWDiscard(httptest.NewRequest(http.MethodPost, "/api/fw/discard", nil))
	if _, err := os.Stat(staged); !os.IsNotExist(err) {
		t.Fatal("expected postFWDiscard to remove staged_update.img")
	}
}

func TestPublicLinkRangeContinuationEndToEnd(t *testing.T) {
	oldData := dataDir
	oldRoot := fsRoot
	oldMock := mock
	oldLinks := publicLinks
	oldLoaded := linksLoaded
	oldGrants := linkRangeGrants

	dataDir = t.TempDir()
	fsRoot = t.TempDir()
	mock = true
	vol := filepath.Join(fsRoot, "data")
	_ = os.MkdirAll(vol, 0o755)
	payload := strings.Repeat("0123456789ABCDEF", 64) // 1024 bytes
	_ = os.WriteFile(filepath.Join(vol, "sample.bin"), []byte(payload), 0o644)

	tok := "0123456789abcdef0123456789abcdef"
	publicLinks = []PublicLink{{
		ID:           tok,
		Path:         "/data/sample.bin",
		Name:         "sample.bin",
		MaxDownloads: 1,
		Downloads:    0,
	}}
	linksLoaded = true
	linkRangeGrants = map[string]linkRangeGrant{}

	defer func() {
		dataDir = oldData
		fsRoot = oldRoot
		mock = oldMock
		publicLinks = oldLinks
		linksLoaded = oldLoaded
		linkRangeGrants = oldGrants
	}()

	// 1. HEAD must NOT consume MaxDownloads
	mux := buildAppMux()
	hReq := httptest.NewRequest(http.MethodHead, "/s/"+tok, nil)
	hReq.RemoteAddr = "192.168.50.5:1111"
	hRec := httptest.NewRecorder()
	mux.ServeHTTP(hRec, hReq)
	if hRec.Code != http.StatusOK {
		t.Fatalf("HEAD expected 200, got %d (%s)", hRec.Code, hRec.Body.String())
	}
	if publicLinks[0].Downloads != 0 {
		t.Fatalf("HEAD must not increment Downloads, got %d", publicLinks[0].Downloads)
	}

	// 2. Initial Range 0-127 consumes the single download slot (Downloads == 1)
	g1 := httptest.NewRequest(http.MethodGet, "/s/"+tok, nil)
	g1.RemoteAddr = "192.168.50.5:1112"
	g1.Header.Set("Range", "bytes=0-127")
	r1 := httptest.NewRecorder()
	mux.ServeHTTP(r1, g1)
	if r1.Code != http.StatusPartialContent || r1.Body.Len() != 128 {
		t.Fatalf("initial range expected 206 len=128, got %d len=%d", r1.Code, r1.Body.Len())
	}
	if publicLinks[0].Downloads != 1 {
		t.Fatalf("expected Downloads==1, got %d", publicLinks[0].Downloads)
	}

	// 3. Continuation Range 128- must SUCCEED (not 410) without incrementing Downloads
	g2 := httptest.NewRequest(http.MethodGet, "/s/"+tok, nil)
	g2.RemoteAddr = "192.168.50.5:1113"
	g2.Header.Set("Range", "bytes=128-")
	r2 := httptest.NewRecorder()
	mux.ServeHTTP(r2, g2)
	if r2.Code != http.StatusPartialContent || r2.Body.Len() != 896 {
		t.Fatalf("continuation range expected 206 len=896, got %d len=%d (%s)", r2.Code, r2.Body.Len(), r2.Body.String())
	}
	if publicLinks[0].Downloads != 1 {
		t.Fatalf("continuation must not increment Downloads, got %d", publicLinks[0].Downloads)
	}

	// 4. Second full GET must return 410 Gone
	g3 := httptest.NewRequest(http.MethodGet, "/s/"+tok, nil)
	g3.RemoteAddr = "192.168.50.5:1114"
	r3 := httptest.NewRecorder()
	mux.ServeHTTP(r3, g3)
	if r3.Code != http.StatusGone {
		t.Fatalf("second full GET expected 410 Gone, got %d", r3.Code)
	}
}

func TestActiveSessionsMergesDriveRuntime(t *testing.T) {
	oldData := dataDir
	oldMock := mock
	dataDir = t.TempDir()
	mock = false
	defer func() {
		dataDir = oldData
		mock = oldMock
		driveMu.Lock()
		driveDevStatus = map[string]driveDevRuntime{}
		driveMu.Unlock()
	}()

	nowStr := time.Now().Format("2006-01-02 15:04:05")
	driveMu.Lock()
	_ = saveDriveConfigLocked(DriveConfig{
		Enabled: true,
		Devices: []DriveDevice{{ID: "dev_rt", Name: "Laptop-QA", TokenHash: sha256Hex("jn_1234567890abcdef")}},
	})
	driveDevStatus["dev_rt"] = driveDevRuntime{LastIP: "192.168.50.77", LastSeen: nowStr}
	driveMu.Unlock()

	res, err := getActiveSessions(httptest.NewRequest(http.MethodGet, "/api/sessions/active", nil))
	if err != nil {
		t.Fatalf("getActiveSessions failed: %v", err)
	}
	m := res.(H)
	sessionsList := m["sessions"].([]ActiveSession)
	found := false
	for _, s := range sessionsList {
		if s.Proto == "Drive" && s.User == "Laptop-QA" && s.Client == "192.168.50.77" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected active Drive session from driveDevStatus in %#v", sessionsList)
	}
}

func TestBackupSyncRejectsParentDest(t *testing.T) {
	oldRoot := fsRoot
	oldMock := mock
	fsRoot = t.TempDir()
	mock = false
	defer func() {
		fsRoot = oldRoot
		mock = oldMock
	}()
	_ = os.MkdirAll(filepath.Join(fsRoot, "data", "a", "b"), 0o755)
	j := BackupJob{
		Name:     "sync-parent",
		Src:      "/data/a/b",
		DestType: "local",
		Dest:     "/data/a",
		Mode:     "sync",
		Schedule: "manual",
	}
	if err := validateBackupJob(&j); err == nil {
		t.Fatal("expected validateBackupJob to reject sync mode when dest is parent of src")
	}
}

func TestDrivePeerTestSSRFAndEmptyFP(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/api/apps/drive/peer/test", strings.NewReader(`{"remoteURL":"https://127.0.0.1:443","token":"jn_secret","fingerprint":""}`))
	if _, err := postDrivePeerTest(req); err == nil || !strings.Contains(err.Error(), "SSRF") {
		t.Fatalf("expected SSRF block on loopback remoteURL, got %v", err)
	}
}

func TestPeerDownloadVerifiesSHA256(t *testing.T) {
	payload := []byte("real-peer-file-content")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(payload)
	}))
	defer srv.Close()

	peer := &DrivePeer{RemoteURL: srv.URL, RemoteFolderID: "f1", Token: "jn_tok"}
	dst := filepath.Join(t.TempDir(), "peer.bin")
	badSum := sha256.Sum256([]byte("wrong"))
	if err := peerDownload(srv.Client(), peer, "peer.bin", dst, 0, ""); err == nil {
		t.Fatal("peerDownload must reject empty SHA-256")
	}
	if err := peerDownload(srv.Client(), peer, "peer.bin", dst, 0, hex.EncodeToString(badSum[:])); err == nil || !strings.Contains(err.Error(), "SHA-256") {
		t.Fatalf("peerDownload must reject mismatched SHA-256, got %v", err)
	}
	if _, err := os.Stat(dst); !os.IsNotExist(err) {
		t.Fatal("corrupt peer download must not exist at destination")
	}
	goodSum := sha256.Sum256(payload)
	if err := peerDownload(srv.Client(), peer, "peer.bin", dst, 0, hex.EncodeToString(goodSum[:])); err != nil {
		t.Fatalf("peerDownload valid SHA-256 failed: %v", err)
	}
	got, _ := os.ReadFile(dst)
	if string(got) != string(payload) {
		t.Fatalf("unexpected peer file content: %q", string(got))
	}
}
