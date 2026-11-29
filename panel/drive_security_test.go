package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/json"
	"encoding/hex"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDriveResolvePathSecurity(t *testing.T) {
	tmp := t.TempDir()
	outside := t.TempDir()
	_ = os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("secret"), 0o600)
	_ = os.Symlink(outside, filepath.Join(tmp, "linkout"))

	badPaths := []string{
		"",
		".",
		"..",
		"../etc/passwd",
		"a/../../etc/passwd",
		"sub\\evil.txt",
		"null\x00byte.txt",
		".jbd-versions/foo.v1",
		".recycle/deleted.txt",
		".snapshots/s1/a.txt",
		"linkout/secret.txt",
	}
	for _, bp := range badPaths {
		if _, _, err := resolveDriveFile(tmp, bp); err == nil {
			t.Fatalf("resolveDriveFile unexpectedly allowed %q", bp)
		}
	}
	full, rel, err := resolveDriveFile(tmp, "docs/2026/factura.pdf")
	if err != nil {
		t.Fatalf("valid path rejected: %v", err)
	}
	if rel != "docs/2026/factura.pdf" || !strings.HasPrefix(full, tmp) {
		t.Fatalf("unexpected resolved path: full=%s rel=%s", full, rel)
	}
}

func TestDriveExcludesAndVersioning(t *testing.T) {
	excl := cleanExcludes([]string{"*.tmp, .log; *.MP4", "node_modules"})
	for _, shouldBlock := range []string{"a.tmp", "sub/debug.LOG", "videos/clip.mp4", "proj/node_modules/pkg/index.js"} {
		if !matchesDriveExclude(shouldBlock, excl) {
			t.Fatalf("expected %q to be excluded", shouldBlock)
		}
	}
	if matchesDriveExclude("docs/manual.pdf", excl) {
		t.Fatalf("manual.pdf should not be excluded")
	}

	tmp := t.TempDir()
	f := filepath.Join(tmp, "doc.txt")
	for i := 0; i < 4; i++ {
		_ = os.WriteFile(f, []byte("v"+string(rune('0'+i))), 0o644)
		archiveDriveVersion(tmp, f, "doc.txt", 2)
		time.Sleep(5 * time.Millisecond)
	}
	vers, err := os.ReadDir(filepath.Join(tmp, ".jbd-versions"))
	if err != nil || len(vers) != 2 {
		t.Fatalf("expected 2 pruned versions, got %d (err=%v)", len(vers), err)
	}
}

func TestShareSyncSSRFAndHTTPS(t *testing.T) {
	badURLs := []string{
		"http://192.168.2.231",
		"https://127.0.0.1",
		"https://localhost:443",
		"https://169.254.169.254",
		"https://[::1]:443",
		"ftp://192.168.2.231",
	}
	for _, u := range badURLs {
		if _, err := validPeerURL(u); err == nil {
			t.Fatalf("validPeerURL should reject %q", u)
		}
	}
	if _, err := validPeerURL("https://192.168.2.231"); err != nil {
		t.Fatalf("validPeerURL should accept LAN HTTPS: %v", err)
	}
	for _, ipStr := range []string{"127.0.0.1", "169.254.22.1", "::1", "0.0.0.0"} {
		if !isDisallowedPeerIP(net.ParseIP(ipStr)) {
			t.Fatalf("expected IP %s to be blocked", ipStr)
		}
	}
	if isDisallowedPeerIP(net.ParseIP("192.168.2.231")) {
		t.Fatalf("LAN IP 192.168.2.231 should be allowed")
	}
}

func TestDriveSyncHTTPAuthAndExcludes(t *testing.T) {
	origDataDir, origMock := dataDir, mock
	dataDir, mock = t.TempDir(), true
	defer func() { dataDir, mock = origDataDir, origMock }()

	syncRoot := t.TempDir()
	_ = os.WriteFile(filepath.Join(syncRoot, "secret.tmp"), []byte("tmp"), 0o644)
	_ = os.WriteFile(filepath.Join(syncRoot, "ok.txt"), []byte("hello"), 0o644)

	tok := "jb_0123456789abcdef0123456789abcdef0123456789abcdef"
	cfg := DriveConfig{
		Enabled: true,
		Folders: []DriveFolder{{ID: "f1", Name: "Docs", Path: syncRoot, Excludes: []string{"*.tmp"}, MaxVersions: 3}},
		Devices: []DriveDevice{{ID: "d1", Name: "PC1", TokenHash: sha256Hex(tok)}},
	}
	driveMu.Lock()
	_ = saveDriveConfigLocked(cfg)
	driveMu.Unlock()

	// 1. Missing token -> 401
	req := httptest.NewRequest("GET", "/api/drive/sync/info", nil)
	req.RemoteAddr = "192.168.2.50:12345"
	w := httptest.NewRecorder()
	handleDriveSyncInfo(w, req)
	if w.Code != 401 {
		t.Fatalf("expected 401 without token, got %d", w.Code)
	}

	// 2. Excluded file GET -> 403
	req2 := httptest.NewRequest("GET", "/api/drive/sync/file?folder=f1&rel=secret.tmp", nil)
	req2.RemoteAddr = "192.168.2.51:12345"
	req2.Header.Set("Authorization", "Bearer "+tok)
	w2 := httptest.NewRecorder()
	handleDriveSyncFileGet(w2, req2)
	if w2.Code != 403 {
		t.Fatalf("expected 403 on excluded GET, got %d", w2.Code)
	}

	// 3. Valid file PUT -> 200
	req3 := httptest.NewRequest("PUT", "/api/drive/sync/file?folder=f1&rel=new.txt", bytes.NewBufferString("content"))
	req3.RemoteAddr = "192.168.2.51:12345"
	req3.Header.Set("Authorization", "Bearer "+tok)
	w3 := httptest.NewRecorder()
	handleDriveSyncFilePut(w3, req3)
	if w3.Code != 200 {
		t.Fatalf("expected 200 on valid PUT, got %d (%s)", w3.Code, w3.Body.String())
	}

	// 4. Excluded file DELETE -> 403
	req4 := httptest.NewRequest("DELETE", "/api/drive/sync/file?folder=f1&rel=secret.tmp", nil)
	req4.RemoteAddr = "192.168.2.51:12345"
	req4.Header.Set("Authorization", "Bearer "+tok)
	w4 := httptest.NewRecorder()
	handleDriveSyncFileDelete(w4, req4)
	if w4.Code != 403 {
		t.Fatalf("expected 403 on excluded DELETE, got %d", w4.Code)
	}

	// 5. Brute-force rate limit -> 429 on 16th attempt
	for i := 0; i < 16; i++ {
		rb := httptest.NewRequest("GET", "/api/drive/sync/info", nil)
		rb.RemoteAddr = "192.168.2.99:55555"
		rb.Header.Set("Authorization", "Bearer jb_wrongtoken0000000000000000")
		wb := httptest.NewRecorder()
		handleDriveSyncInfo(wb, rb)
		if i == 15 && wb.Code != http.StatusTooManyRequests {
			t.Fatalf("expected 429 on 16th failed attempt, got %d", wb.Code)
		}
	}
}

func TestSessionIdleTimeoutNotRenewedByPolling(t *testing.T) {
	authMu.Lock()
	origAuth := auth
	auth.IdleTimeoutMin = nil // default 5 min
	sessions["tok_poll"] = sessionRec{created: time.Now().Add(-20 * time.Minute), exp: time.Now().Add(90 * time.Second)}
	authMu.Unlock()
	defer func() {
		authMu.Lock()
		auth = origAuth
		delete(sessions, "tok_poll")
		authMu.Unlock()
	}()

	// Polling /api/topbar and /api/tasks/progress must NOT extend exp
	for _, path := range []string{"/api/topbar", "/api/tasks/progress"} {
		rPoll := httptest.NewRequest("GET", path, nil)
		rPoll.AddCookie(&http.Cookie{Name: "jnsid", Value: "tok_poll"})
		if !validSession(rPoll) {
			t.Fatalf("valid session rejected on %s", path)
		}
		authMu.Lock()
		expAfterPoll := sessions["tok_poll"].exp
		authMu.Unlock()
		if time.Until(expAfterPoll) > 2*time.Minute {
			t.Fatalf("background polling (%s) unexpectedly extended session TTL: %v", path, time.Until(expAfterPoll))
		}
	}

	// Real user action or /api/session/ping MUST extend exp to ~5m default
	rAct := httptest.NewRequest("POST", "/api/session/ping", nil)
	rAct.AddCookie(&http.Cookie{Name: "jnsid", Value: "tok_poll"})
	if !validSession(rAct) {
		t.Fatalf("valid session rejected on /api/session/ping")
	}
	authMu.Lock()
	expAfterAct := sessions["tok_poll"].exp
	authMu.Unlock()
	if time.Until(expAfterAct) < 4*time.Minute {
		t.Fatalf("real user action failed to renew 5m session TTL: %v", time.Until(expAfterAct))
	}
}

func TestLocalCAAndCertFingerprint(t *testing.T) {
	orig := dataDir
	dataDir = t.TempDir()
	defer func() { dataDir = orig }()

	c, err := loadOrCreateCert()
	if err != nil || len(c.Certificate) == 0 {
		t.Fatalf("loadOrCreateCert failed: %v", err)
	}
	fp := serverCertFingerprint()
	if len(fp) < 90 || !strings.Contains(fp, ":") {
		t.Fatalf("invalid tls.crt fingerprint: %q", fp)
	}
}

func TestMobileWebhookAntiSSRF(t *testing.T) {
	for _, u := range []string{"http://ntfy.sh/test", "https://localhost/test", "https://127.0.0.1/x", "https://169.254.169.254/latest"} {
		if err := validateWebhookURL(u, false); err == nil {
			t.Fatalf("validateWebhookURL allowed unsafe URL %q", u)
		}
	}
	if err := validateWebhookURL("https://evil.com/api/webhooks/1/2", true); err == nil {
		t.Fatalf("discord webhook allowed non-discord host")
	}
	if err := validateWebhookURL("https://discord.com/api/webhooks/123/abc", true); err != nil {
		t.Fatalf("valid discord webhook rejected: %v", err)
	}
	if err := validateWebhookURL("https://ntfy.sh/jeconas-alerts", false); err != nil {
		t.Fatalf("valid ntfy URL rejected: %v", err)
	}
}

func TestDLNAAndDriveVersionPathSecurity(t *testing.T) {
	rootDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(rootDir, "movie.mp4"), []byte("mp4data"), 0o644)
	_ = os.WriteFile(filepath.Join(rootDir, "secret.json"), []byte("{}"), 0o644)
	cfg := DLNAConfig{Enabled: true, Folders: []string{rootDir}}

	if _, _, _, err := resolveDLNAObject(cfg, "1/../../etc/passwd"); err == nil {
		t.Fatalf("DLNA allowed path traversal")
	}
	if _, _, _, err := resolveDLNAObject(cfg, "9/movie.mp4"); err == nil {
		t.Fatalf("DLNA allowed out-of-range folder index")
	}
	if mime, _ := mediaMimeAndClass("secret.json"); mime != "" {
		t.Fatalf("DLNA should not serve .json files")
	}
	if _, full, _, err := resolveDLNAObject(cfg, "1/movie.mp4"); err != nil || !strings.HasSuffix(full, "movie.mp4") {
		t.Fatalf("DLNA rejected valid movie: %v", err)
	}

	if _, _, err := resolveDriveVersionPath(rootDir, "../movie.mp4"); err == nil {
		t.Fatalf("resolveDriveVersionPath allowed traversal out of .jbd-versions")
	}
}

func TestBridgeAndRouterValidationAndNft(t *testing.T) {
	// 1. Bridge validation
	brBad := BridgeConf{Enabled: true, DHCP: false, Address: "127.0.0.1", Netmask: "255.255.255.0"}
	if err := validateBridgeConf(&brBad); err == nil {
		t.Fatalf("bridge should reject loopback IP")
	}
	brBadMask := BridgeConf{Enabled: true, DHCP: false, Address: "192.168.1.50", Netmask: "255.255.255.254"}
	if err := validateBridgeConf(&brBadMask); err == nil {
		t.Fatalf("bridge should reject /31 mask")
	}
	brGood := BridgeConf{Enabled: true, DHCP: false, Address: "192.168.1.50", Netmask: "255.255.255.0", Gateway: "192.168.1.1", DNS: []string{"1.1.1.1"}}
	if err := validateBridgeConf(&brGood); err != nil {
		t.Fatalf("valid bridge rejected: %v", err)
	}

	// 2. Router validation + security rejections
	pppoeOff := PPPoEConfig{Enabled: false, Iface: "eth0"}
	pppoeOnEth0 := PPPoEConfig{Enabled: true, Iface: "eth0"}
	bTrue := true

	badRouters := []struct {
		name string
		cfg  RouterConf
		pp   PPPoEConfig
	}{
		{"same_wan_lan", RouterConf{Enabled: true, WanIface: "eth0", LanIface: "eth0", LanIP: "192.168.50.1", LanMask: "255.255.255.0", DHCPEnabled: &bTrue, DHCPStart: 100, DHCPSize: 100}, pppoeOff},
		{"pppoe_conflict", RouterConf{Enabled: true, WanIface: "ppp0", LanIface: "eth0", LanIP: "192.168.50.1", LanMask: "255.255.255.0", DHCPEnabled: &bTrue, DHCPStart: 100, DHCPSize: 100}, pppoeOnEth0},
		{"net_addr", RouterConf{Enabled: true, WanIface: "ppp0", LanIface: "eth1", LanIP: "192.168.50.0", LanMask: "255.255.255.0", DHCPEnabled: &bTrue, DHCPStart: 100, DHCPSize: 100}, pppoeOff},
		{"bcast_addr", RouterConf{Enabled: true, WanIface: "ppp0", LanIface: "eth1", LanIP: "192.168.50.255", LanMask: "255.255.255.0", DHCPEnabled: &bTrue, DHCPStart: 100, DHCPSize: 100}, pppoeOff},
		{"dhcp_pool_overflow", RouterConf{Enabled: true, WanIface: "ppp0", LanIface: "eth1", LanIP: "192.168.50.1", LanMask: "255.255.255.240", DHCPEnabled: &bTrue, DHCPStart: 10, DHCPSize: 10}, pppoeOff},
		{"bad_dns", RouterConf{Enabled: true, WanIface: "ppp0", LanIface: "eth1", LanIP: "192.168.50.1", LanMask: "255.255.255.0", DHCPEnabled: &bTrue, DHCPStart: 100, DHCPSize: 100, DNS: []string{"127.0.0.1"}}, pppoeOff},
		{"fwd_outside_subnet", RouterConf{Enabled: true, WanIface: "ppp0", LanIface: "eth1", LanIP: "192.168.50.1", LanMask: "255.255.255.0", DHCPEnabled: &bTrue, DHCPStart: 100, DHCPSize: 100, PortForwards: []PortForward{{ID: "1", Name: "Web", Proto: "tcp", ExtPort: 8080, IntIP: "10.0.0.5", IntPort: 80}}}, pppoeOff},
		{"fwd_router_self", RouterConf{Enabled: true, WanIface: "ppp0", LanIface: "eth1", LanIP: "192.168.50.1", LanMask: "255.255.255.0", DHCPEnabled: &bTrue, DHCPStart: 100, DHCPSize: 100, PortForwards: []PortForward{{ID: "1", Name: "Self", Proto: "tcp", ExtPort: 443, IntIP: "192.168.50.1", IntPort: 443}}}, pppoeOff},
		{"fwd_bad_proto", RouterConf{Enabled: true, WanIface: "ppp0", LanIface: "eth1", LanIP: "192.168.50.1", LanMask: "255.255.255.0", DHCPEnabled: &bTrue, DHCPStart: 100, DHCPSize: 100, PortForwards: []PortForward{{ID: "1", Name: "Inj", Proto: "tcp; drop", ExtPort: 80, IntIP: "192.168.50.20", IntPort: 80}}}, pppoeOff},
		{"fwd_dup_port", RouterConf{Enabled: true, WanIface: "ppp0", LanIface: "eth1", LanIP: "192.168.50.1", LanMask: "255.255.255.0", DHCPEnabled: &bTrue, DHCPStart: 100, DHCPSize: 100, PortForwards: []PortForward{{ID: "1", Name: "A", Proto: "both", ExtPort: 80, IntIP: "192.168.50.20", IntPort: 80}, {ID: "2", Name: "B", Proto: "udp", ExtPort: 80, IntIP: "192.168.50.21", IntPort: 80}}}, pppoeOff},
	}
	for _, tc := range badRouters {
		if _, _, err := validateRouterConf(&tc.cfg, tc.pp); err == nil {
			t.Fatalf("case %s unexpectedly accepted invalid router config", tc.name)
		}
	}

	// 3. Generate nftables rulesets and verify syntax via real /usr/sbin/nft -c
	variants := []RouterConf{
		{
			Enabled: true, WanIface: "ppp0", LanIface: "eth1", LanIP: "192.168.50.1", LanMask: "255.255.255.0",
			DHCPEnabled: &bTrue, DHCPStart: 100, DHCPSize: 100, DNS: []string{"1.1.1.1"},
			BlockWanInput: &bTrue, AllowWGWan: &bTrue,
			PortForwards: []PortForward{
				{ID: "1", Name: "Web", Proto: "tcp", ExtPort: 8080, IntIP: "192.168.50.20", IntPort: 80},
				{ID: "2", Name: "Game", Proto: "both", ExtPort: 27015, IntIP: "192.168.50.21", IntPort: 27015},
			},
		},
		{
			Enabled: true, WanIface: "eth0", LanIface: "eth1", LanIP: "10.10.0.1", LanMask: "255.255.255.0",
			DHCPEnabled: &bTrue, DHCPStart: 50, DHCPSize: 50, DNS: []string{"9.9.9.9"},
			BlockWanInput: &bTrue, AllowWGWan: &bTrue,
		},
	}
	for idx, cfg := range variants {
		if _, _, err := validateRouterConf(&cfg, pppoeOff); err != nil {
			t.Fatalf("valid variant %d failed: %v", idx, err)
		}
		ruleset := renderRouterNft(cfg, []int{51820})
		if strings.Contains(ruleset, "limit rate") {
			t.Fatalf("ruleset must not use nft_limit (absent in RN104 kernel)")
		}
		if !strings.Contains(ruleset, "meta nfproto ipv4") || !strings.Contains(ruleset, "masquerade") ||
			!strings.Contains(ruleset, "chain mssclamp") || !strings.Contains(ruleset, "tcp flags syn / syn,rst tcp option maxseg size set rt mtu") {
			t.Fatalf("ruleset missing hardened NAT/MSS rules:\n%s", ruleset)
		}
		if strings.Contains(ruleset, `    oifname "wg*" accept`) {
			t.Fatalf("ruleset still contains unconditional WAN->WG bypass")
		}
		if nftBin, err := exec.LookPath("nft"); err == nil {
			cmd := exec.Command(nftBin, "-c", "-f", "-")
			cmd.Stdin = strings.NewReader(ruleset)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("nft -c failed on variant %d: %v\n%s\nRuleset:\n%s", idx, err, string(out), ruleset)
			}
		}
	}

	// 4. Mutual exclusion across Bridge, Router, Bonding, and postIface
	origData, origMock, origRoot := dataDir, mock, fsRoot
	tmpDir := t.TempDir()
	dataDir, mock, fsRoot = tmpDir, true, filepath.Join(tmpDir, "mockroot")
	mockInit()
	defer func() { dataDir, mock, fsRoot = origData, origMock, origRoot }()

	// Enable Bridge
	reqBr := httptest.NewRequest("POST", "/api/network/bridge", bytes.NewBufferString(`{"enabled":true,"stp":true,"dhcp":true}`))
	if _, err := postBridge(reqBr); err != nil {
		t.Fatalf("postBridge enable failed: %v", err)
	}
	if !loadBridgeConf().Enabled {
		t.Fatalf("bridge should be enabled")
	}
	// Attempting individual eth0 edit while Bridge active must fail
	reqIf := httptest.NewRequest("POST", "/api/network/iface", bytes.NewBufferString(`{"iface":"eth0","mode":"dhcp"}`))
	if _, err := postIface(reqIf); err == nil {
		t.Fatalf("postIface should reject eth0 while br0 is active")
	}

	// Enable Router -> must automatically disable Bridge
	reqRt := httptest.NewRequest("POST", "/api/network/router", bytes.NewBufferString(`{"enabled":true,"wanIface":"ppp0","lanIface":"eth1","lanIp":"192.168.50.1","lanMask":"255.255.255.0","dhcpEnabled":true,"dhcpStart":100,"dhcpSize":100,"dns":["1.1.1.1"],"blockWanInput":true,"allowWgWan":true}`))
	if _, err := postRouter(reqRt); err != nil {
		t.Fatalf("postRouter enable failed: %v", err)
	}
	if loadBridgeConf().Enabled {
		t.Fatalf("enabling Router must disable Bridge")
	}
	if !loadRouterConf().Enabled {
		t.Fatalf("Router should be enabled")
	}
	if _, err := os.Stat(sysPath("/etc/jeconas/router.nft")); err != nil {
		t.Fatalf("router.nft should exist when Router is enabled: %v", err)
	}

	// Add and delete a PortForward rule via HTTP handlers
	reqAdd := httptest.NewRequest("POST", "/api/network/router/forward/add", bytes.NewBufferString(`{"name":"HTTP","proto":"tcp","extPort":8080,"intIp":"192.168.50.120","intPort":80}`))
	if _, err := postRouterForwardAdd(reqAdd); err != nil {
		t.Fatalf("postRouterForwardAdd failed: %v", err)
	}
	rcNow := loadRouterConf()
	if len(rcNow.PortForwards) != 1 {
		t.Fatalf("expected 1 port forward, got %d", len(rcNow.PortForwards))
	}
	reqDel := httptest.NewRequest("POST", "/api/network/router/forward/delete", bytes.NewBufferString(`{"id":"`+rcNow.PortForwards[0].ID+`"}`))
	if _, err := postRouterForwardDel(reqDel); err != nil {
		t.Fatalf("postRouterForwardDel failed: %v", err)
	}
	if len(loadRouterConf().PortForwards) != 0 {
		t.Fatalf("expected 0 port forwards after delete")
	}

	// Enable Bond -> must automatically disable Router
	reqBo := httptest.NewRequest("POST", "/api/network/bond", bytes.NewBufferString(`{"enabled":true,"mode":"802.3ad","dhcp":true}`))
	if _, err := postBond(reqBo); err != nil {
		t.Fatalf("postBond enable failed: %v", err)
	}
	if loadRouterConf().Enabled {
		t.Fatalf("enabling Bonding must disable Router")
	}
}

func makeDummyARMELF() []byte {
	b := make([]byte, 64)
	copy(b[0:4], []byte{0x7f, 'E', 'L', 'F'})
	b[4] = 1   // ELFCLASS32
	b[5] = 1   // ELFDATA2LSB
	b[6] = 1   // EV_CURRENT
	b[16] = 2  // ET_EXEC
	b[18] = 40 // EM_ARM (little endian)
	return b
}

func makeTestTarGz(t *testing.T, entries []struct {
	name  string
	typef byte
	body  []byte
	link  string
}) string {
	t.Helper()
	outPath := filepath.Join(t.TempDir(), "test.japp")
	f, err := os.Create(outPath)
	if err != nil {
		t.Fatal(err)
	}
	gw := gzip.NewWriter(f)
	tw := tar.NewWriter(gw)
	for _, e := range entries {
		hdr := &tar.Header{
			Name:     e.name,
			Typeflag: e.typef,
			Mode:     0o755,
			Size:     int64(len(e.body)),
			Linkname: e.link,
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if len(e.body) > 0 {
			if _, err := tw.Write(e.body); err != nil {
				t.Fatal(err)
			}
		}
	}
	_ = tw.Close()
	_ = gw.Close()
	_ = f.Close()
	return outPath
}

func TestAppPackagesAndRustDeskSecurity(t *testing.T) {
	// 1. Archive traversal / unsafe entry protections
	dst := t.TempDir()
	for _, badRel := range []string{"", ".", "..", "../evil", "/etc/passwd", `a\b`, "ok/\x00bad"} {
		if _, err := safeJoinExtract(dst, badRel); err == nil {
			t.Fatalf("safeJoinExtract should reject %q", badRel)
		}
	}

	malTar := makeTestTarGz(t, []struct {
		name  string
		typef byte
		body  []byte
		link  string
	}{
		{"evil_link", tar.TypeSymlink, nil, "/etc/passwd"},
	})
	if err := extractTarGzSafe(malTar, t.TempDir(), 0, 10<<20); err == nil {
		t.Fatalf("extractTarGzSafe should reject symlinks")
	}

	travTar := makeTestTarGz(t, []struct {
		name  string
		typef byte
		body  []byte
		link  string
	}{
		{"../../etc/cron.d/pwn", tar.TypeReg, []byte("x"), ""},
	})
	if err := extractTarGzSafe(travTar, t.TempDir(), 0, 10<<20); err == nil {
		t.Fatalf("extractTarGzSafe should reject path traversal")
	}

	// 2. .japp manifest + ARM ELF + SHA256 validation
	origData, origMock, origRoot := dataDir, mock, fsRoot
	tmpDir := t.TempDir()
	dataDir, mock, fsRoot = tmpDir, true, filepath.Join(tmpDir, "mockroot")
	mockInit()
	_ = os.MkdirAll(sysPath("/data"), 0o755)
	defer func() { dataDir, mock, fsRoot = origData, origMock, origRoot }()

	elfBytes := makeDummyARMELF()
	hSum := sha256.Sum256(elfBytes)
	elfHex := hex.EncodeToString(hSum[:])

	// Bad app ID -> rejected
	badID := makeTestTarGz(t, []struct {
		name  string
		typef byte
		body  []byte
		link  string
	}{
		{"manifest.json", tar.TypeReg, []byte(`{"id":"evilapp","version":"1.0","arch":"armhf","binaries":[{"path":"hbbs","sha256":"` + elfHex + `"}]}`), ""},
		{"payload/hbbs", tar.TypeReg, elfBytes, ""},
	})
	if _, err := installFromJappFile(badID, "/data"); err == nil {
		t.Fatalf("should reject unknown app id")
	}

	// Non-ARM ELF binary -> rejected
	nonArm := makeTestTarGz(t, []struct {
		name  string
		typef byte
		body  []byte
		link  string
	}{
		{"manifest.json", tar.TypeReg, []byte(`{"id":"rustdesk","version":"1.1.99","arch":"armhf","binaries":[{"path":"hbbs","sha256":"` + elfHex + `"}]}`), ""},
		{"payload/hbbs", tar.TypeReg, []byte("not-an-elf-binary"), ""},
		{"payload/hbbr", tar.TypeReg, elfBytes, ""},
	})
	if _, err := installFromJappFile(nonArm, "/data"); err == nil {
		t.Fatalf("should reject non-ARM ELF binary")
	}

	// Leading '/' tar entry even with stripComponents > 0 must be rejected
	absTar := makeTestTarGz(t, []struct {
		name  string
		typef byte
		body  []byte
		link  string
	}{
		{"/abs/etc/evil", tar.TypeReg, []byte("x"), ""},
	})
	if err := extractTarGzSafe(absTar, t.TempDir(), 1, 10<<20); err == nil {
		t.Fatalf("extractTarGzSafe should reject leading '/' paths")
	}

	// Unpinned version in .japp MUST be rejected (prevents unsigned ARM ELF execution!)
	unpinnedJapp := makeTestTarGz(t, []struct {
		name  string
		typef byte
		body  []byte
		link  string
	}{
		{"manifest.json", tar.TypeReg, []byte(`{"id":"rustdesk","name":"RustDesk","version":"1.1.99","arch":"armhf","binaries":[{"path":"hbbs","sha256":"` + elfHex + `"},{"path":"hbbr","sha256":"` + elfHex + `"}]}`), ""},
		{"payload/hbbs", tar.TypeReg, elfBytes, ""},
		{"payload/hbbr", tar.TypeReg, elfBytes, ""},
	})
	if _, err := installFromJappFile(unpinnedJapp, "/data"); err == nil {
		t.Fatalf("installFromJappFile must reject unpinned version 1.1.99")
	}

	// Online mock install -> registers app + writes hardened units, then uninstalls cleanly
	reqInst := httptest.NewRequest("POST", "/api/apps/packages/install", bytes.NewBufferString(`{"id":"rustdesk","volume":"/data"}`))
	if _, err := postPackageInstall(reqInst); err != nil {
		t.Fatalf("postPackageInstall mock failed: %v", err)
	}
	inst, ok := getInstalledApp("rustdesk")
	if !ok || inst.BinDir != "/data/.jeconas-apps/rustdesk/bin" {
		t.Fatalf("unexpected installed app: %+v ok=%v", inst, ok)
	}
	if _, err := os.Stat(sysPath("/etc/systemd/system/rustdesk-hbbs.service")); err != nil {
		t.Fatalf("expected rustdesk-hbbs.service unit to be written: %v", err)
	}

	// 3. RustDesk validation + symlink read protection + hardened units
	_ = os.MkdirAll(sysPath("/data/rustdesk"), 0o700)
	_ = os.Symlink("/etc/shadow", sysPath("/data/rustdesk/id_ed25519.pub"))
	if k := readRustDeskPublicKey("/data/rustdesk"); k != "" {
		t.Fatalf("readRustDeskPublicKey must refuse symlinks, got %q", k)
	}
	_ = os.Remove(sysPath("/data/rustdesk/id_ed25519.pub"))

	bTrue := true
	for _, badHost := range []string{"foo; id", "-k evil", "a b", "host:21117", "host\nExec=bad"} {
		badCfg := RustDeskConfig{Enabled: true, DataDir: "/data/rustdesk", RelayHost: badHost, IDPort: 21116, RelayPort: 21117, RequireKey: &bTrue, MemMaxMB: 96}
		if err := validateRustDeskConfig(&badCfg); err == nil {
			t.Fatalf("should reject unsafe RelayHost %q", badHost)
		}
	}
	colCfg := RustDeskConfig{Enabled: true, DataDir: "/data/rustdesk", IDPort: 21116, RelayPort: 21118, RequireKey: &bTrue, MemMaxMB: 96}
	if err := validateRustDeskConfig(&colCfg); err == nil {
		t.Fatalf("should reject colliding IDPort+2 and RelayPort")
	}
	sysDirCfg := RustDeskConfig{Enabled: true, DataDir: "/etc/rustdesk", IDPort: 21116, RelayPort: 21117, RequireKey: &bTrue, MemMaxMB: 96}
	if err := validateRustDeskConfig(&sysDirCfg); err == nil {
		t.Fatalf("should reject system dir /etc/rustdesk")
	}

	goodCfg := RustDeskConfig{Enabled: true, DataDir: "/data/rustdesk", RelayHost: "nas.example.com", IDPort: 21116, RelayPort: 21117, RequireKey: &bTrue, MemMaxMB: 100}
	if err := validateRustDeskConfig(&goodCfg); err != nil {
		t.Fatalf("valid RustDeskConfig rejected: %v", err)
	}
	u1, u2 := renderRustDeskUnits(goodCfg, inst.BinDir)
	if !strings.Contains(u1, "UMask=0077") || !strings.Contains(u1, "After=network-online.target local-fs.target jeconas-mount-btrfs.service rustdesk-hbbr.service") ||
		!strings.Contains(u1, " -r nas.example.com:21117 -k _") || !strings.Contains(u1, "MemoryMax=60M") || !strings.Contains(u2, "MemoryMax=40M") {
		t.Fatalf("hardening, ordering or split mem missing from units:\n%s\n%s", u1, u2)
	}

	// Uninstall cleans up binaries & unit files
	reqUn := httptest.NewRequest("POST", "/api/apps/packages/uninstall", bytes.NewBufferString(`{"id":"rustdesk","purgeData":false}`))
	if _, err := postPackageUninstall(reqUn); err != nil {
		t.Fatalf("postPackageUninstall failed: %v", err)
	}
	if rustDeskBinDir() != "" {
		t.Fatalf("rustDeskBinDir should be empty after uninstall")
	}

	// 4. Windows Drive client download headers
	reqWin := httptest.NewRequest("GET", "/api/apps/drive/client/windows", nil)
	wWin := httptest.NewRecorder()
	handleDriveWinClientDownload(wWin, reqWin)
	if wWin.Code != 200 || !strings.Contains(wWin.Header().Get("Content-Disposition"), "JecoBackUpDrive-Setup.exe") ||
		wWin.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("unexpected Drive Win client response: code=%d hdr=%v", wWin.Code, wWin.Header())
	}
}

func TestAdminRedirectAndNetwork709Defaults(t *testing.T) {
	origData, origMock, origRoot := dataDir, mock, fsRoot
	tmpDir := t.TempDir()
	dataDir, mock, fsRoot = tmpDir, true, filepath.Join(tmpDir, "mockroot")
	mockInit()
	defer func() { dataDir, mock, fsRoot = origData, origMock, origRoot }()

	// 1. /admin y /admin/ deben redirigir 302 a /
	mux := buildAppMux()
	for _, target := range []string{"/admin", "/admin/", "/admin/index.html"} {
		req := httptest.NewRequest("GET", target, nil)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/" {
			t.Fatalf("%s expected 302 -> /, got code=%d loc=%q", target, rec.Code, rec.Header().Get("Location"))
		}
	}

	// 2. IPv6 off por defecto en parseNetworkFile, loadBondConf, loadBridgeConf
	_ = writeSys(networkFile("eth0"), "[Match]\nName=eth0\n\n[Network]\nDHCP=ipv4\nIPv6AcceptRA=no\nLinkLocalAddressing=no\n", 0o644)
	if c := parseNetworkFile("eth0"); boolOrFalse(c.IPv6) {
		t.Fatalf("expected eth0 IPv6=false by default")
	}
	if b := loadBondConf(); boolOrFalse(b.IPv6) {
		t.Fatalf("expected bond0 IPv6=false by default")
	}
	if br := loadBridgeConf(); boolOrFalse(br.IPv6) {
		t.Fatalf("expected br0 IPv6=false by default")
	}

	// 3. postIface con ipv6=false escribe DHCP=ipv4 / LinkLocalAddressing=no; con ipv6=true escribe DHCP=yes / LinkLocalAddressing=ipv6
	reqOff := httptest.NewRequest("POST", "/api/network/iface", bytes.NewBufferString(`{"iface":"eth0","mode":"static","address":"192.168.2.230","netmask":"255.255.255.0","gateway":"192.168.2.1","ipv6":false}`))
	if _, err := postIface(reqOff); err != nil {
		t.Fatalf("postIface static ipv6=false failed: %v", err)
	}
	if txt := readSys(networkFile("eth0")); !strings.Contains(txt, "IPv6AcceptRA=no") || !strings.Contains(txt, "LinkLocalAddressing=no") {
		t.Fatalf("expected IPv6 off directives in 10-eth0.network, got:\n%s", txt)
	}

	// postBond disable cuando bond no estaba activo NO debe pisar la IP estatica de eth0
	reqBondOff := httptest.NewRequest("POST", "/api/network/bond", bytes.NewBufferString(`{"enabled":false}`))
	if _, err := postBond(reqBondOff); err != nil {
		t.Fatalf("postBond disable failed: %v", err)
	}
	if txt := readSys(networkFile("eth0")); !strings.Contains(txt, "Address=192.168.2.230/24") {
		t.Fatalf("postBond disable overwrote static eth0 config:\n%s", txt)
	}

	reqOn := httptest.NewRequest("POST", "/api/network/iface", bytes.NewBufferString(`{"iface":"eth1","mode":"dhcp","ipv6":true}`))
	if _, err := postIface(reqOn); err != nil {
		t.Fatalf("postIface dhcp ipv6=true failed: %v", err)
	}
	if txt := readSys(networkFile("eth1")); !strings.Contains(txt, "DHCP=yes") || !strings.Contains(txt, "IPv6AcceptRA=yes") || !strings.Contains(txt, "LinkLocalAddressing=ipv6") {
		t.Fatalf("expected IPv6 on directives in 10-eth1.network, got:\n%s", txt)
	}

	// postBridge con ipv6=false escribe DHCP=ipv4 / IPv6AcceptRA=no
	reqBr := httptest.NewRequest("POST", "/api/network/bridge", bytes.NewBufferString(`{"enabled":true,"dhcp":true,"ipv6":false}`))
	if _, err := postBridge(reqBr); err != nil {
		t.Fatalf("postBridge ipv6=false failed: %v", err)
	}
	if txt := readSys("/etc/systemd/network/06-br0.network"); !strings.Contains(txt, "DHCP=ipv4") || !strings.Contains(txt, "LinkLocalAddressing=no") {
		t.Fatalf("expected IPv6 off directives in 06-br0.network, got:\n%s", txt)
	}
	// postBond activa IPv6 si se solicita y desactiva br0
	reqBo := httptest.NewRequest("POST", "/api/network/bond", bytes.NewBufferString(`{"enabled":true,"mode":"802.3ad","dhcp":true,"ipv6":true}`))
	if _, err := postBond(reqBo); err != nil {
		t.Fatalf("postBond ipv6=true failed: %v", err)
	}
	if txt := readSys("/etc/systemd/network/06-bond0.network"); !strings.Contains(txt, "DHCP=yes") || !strings.Contains(txt, "IPv6AcceptRA=yes") || !strings.Contains(txt, "LinkLocalAddressing=ipv6") {
		t.Fatalf("expected IPv6 on directives in 06-bond0.network, got:\n%s", txt)
	}

	// 4. parseDataMountsFromProc y ipv6RescueDropinPath
	procSample := strings.Join([]string{
		"/dev/md0 / btrfs rw,relatime 0 0",
		"proc /proc proc rw 0 0",
		"/dev/md127 /NAS_18TB btrfs rw,relatime 0 0",
		`/dev/sdb1 /mnt/Mi\040Disco ext4 rw 0 0`,
		"/dev/sdc1 /mnt/usb-backup ext4 rw 0 0",
		"/dev/sdd1 /etc/secret ext4 rw 0 0",
		"/dev/sde1 /mnt/readonly_btrfs btrfs ro,relatime 0 0",
		"/dev/mmcblk0p1 /boot vfat rw 0 0",
	}, "\n")
	mounts := parseDataMountsFromProc(procSample)
	if len(mounts) != 2 || mounts[0] != "/NAS_18TB" || mounts[1] != "/mnt/Mi Disco" {
		t.Fatalf("unexpected parseDataMountsFromProc result: %#v", mounts)
	}
	// postBond preserve saved static settings when disabled
	reqBoStatic := httptest.NewRequest("POST", "/api/network/bond", bytes.NewBufferString(`{"enabled":true,"mode":"active-backup","dhcp":false,"address":"192.168.2.230","netmask":"255.255.255.0","gateway":"192.168.2.1","ipv6":false}`))
	if _, err := postBond(reqBoStatic); err != nil {
		t.Fatalf("postBond static failed: %v", err)
	}
	if _, err := postBond(httptest.NewRequest("POST", "/api/network/bond", bytes.NewBufferString(`{"enabled":false}`))); err != nil {
		t.Fatalf("postBond disable failed: %v", err)
	}
	if bc := loadBondConf(); bc.Enabled || bc.Address != "192.168.2.230" || bc.Mode != "active-backup" {
		t.Fatalf("postBond disable wiped saved bond settings: %+v", bc)
	}

	for iface, exp := range map[string]string{
		"eth0":  "/run/systemd/network/10-eth0.network.d/99-ipv6-rescue.conf",
		"eth1":  "/run/systemd/network/10-eth1.network.d/99-ipv6-rescue.conf",
		"bond0": "/run/systemd/network/06-bond0.network.d/99-ipv6-rescue.conf",
		"br0":   "/run/systemd/network/06-br0.network.d/99-ipv6-rescue.conf",
	} {
		if got := ipv6RescueDropinPath(iface); got != exp {
			t.Fatalf("ipv6RescueDropinPath(%s)=%q want %q", iface, got, exp)
		}
	}
}

func TestChangelogEndpoint760(t *testing.T) {
	origVer := Version
	Version = "1.10.0"
	defer func() { Version = origVer }()

	req := httptest.NewRequest("GET", "/api/changelog", nil)
	res, err := getChangelog(req)
	if err != nil {
		t.Fatalf("getChangelog failed: %v", err)
	}
	doc, ok := res.(map[string]any)
	if !ok || doc["current"] != "1.10.0" {
		t.Fatalf("unexpected changelog root: %#v", res)
	}
	rels, ok := doc["releases"].([]any)
	if !ok || len(rels) < 10 {
		t.Fatalf("expected >= 10 changelog releases, got %T len=%d", doc["releases"], len(rels))
	}
	first, _ := rels[0].(map[string]any)
	if first["version"] != "1.10.0" || first["type"] != "minor" {
		t.Fatalf("expected newest release 1.10.0 (minor), got %#v", first)
	}
}

func TestConfigurableSessionIdleTimeout(t *testing.T) {
	origData := dataDir
	dataDir = t.TempDir()
	defer func() { dataDir = origData }()

	authMu.Lock()
	origAuth := auth
	auth = authConf{User: "admin"}
	sessions["tok_cfg"] = sessionRec{created: time.Now().Add(-10 * time.Hour), exp: time.Now().Add(2 * time.Minute)}
	defMin := getIdleTimeoutMinLocked()
	authMu.Unlock()
	defer func() {
		authMu.Lock()
		auth = origAuth
		delete(sessions, "tok_cfg")
		authMu.Unlock()
	}()

	if defMin != 5 {
		t.Fatalf("expected default idle timeout 5 min, got %d", defMin)
	}

	// Reject out-of-range
	badReq := httptest.NewRequest("POST", "/api/session/timeout", strings.NewReader(`{"minutes":-1}`))
	if _, err := postSessionTimeout(badReq); err == nil {
		t.Fatalf("expected error for negative minutes")
	}

	// Set to 15 min
	req15 := httptest.NewRequest("POST", "/api/session/timeout", strings.NewReader(`{"minutes":15}`))
	if _, err := postSessionTimeout(req15); err != nil {
		t.Fatalf("postSessionTimeout(15) failed: %v", err)
	}
	authMu.Lock()
	got15 := getIdleTimeoutMinLocked()
	exp15 := sessions["tok_cfg"].exp
	authMu.Unlock()
	if got15 != 15 || time.Until(exp15) < 14*time.Minute {
		t.Fatalf("expected 15 min timeout and updated exp, got min=%d until=%v", got15, time.Until(exp15))
	}

	// Disable with 0: even >8h old session remains valid
	req0 := httptest.NewRequest("POST", "/api/session/timeout", strings.NewReader(`{"minutes":0}`))
	if _, err := postSessionTimeout(req0); err != nil {
		t.Fatalf("postSessionTimeout(0) failed: %v", err)
	}
	rCheck := httptest.NewRequest("GET", "/api/shares", nil)
	rCheck.AddCookie(&http.Cookie{Name: "jnsid", Value: "tok_cfg"})
	if !validSession(rCheck) {
		t.Fatalf("disabled idle timeout unexpectedly expired old session")
	}
}

func TestFstabAddUpdatesStaleEntry(t *testing.T) {
	origData, origRoot, origMock := dataDir, fsRoot, mock
	tmp := t.TempDir()
	dataDir = tmp
	fsRoot = tmp + "/root"
	mock = true
	defer func() { dataDir, fsRoot, mock = origData, origRoot, origMock }()

	_ = os.MkdirAll(fsRoot+"/etc", 0o755)
	_ = writeSys("/etc/fstab", "# comment UUID=old-u /NAS_18TB btrfs\nUUID=old-u /NAS_18TB btrfs defaults 0 0\n", 0o644)

	if err := fstabAdd("new-uuid-123", "/NAS_18TB"); err != nil {
		t.Fatalf("fstabAdd failed: %v", err)
	}
	got := readSys("/etc/fstab")
	if strings.Contains(got, "UUID=old-u /NAS_18TB btrfs defaults 0 0") {
		t.Fatalf("stale fstab entry was not replaced: %s", got)
	}
	if !strings.Contains(got, "UUID=new-uuid-123 /NAS_18TB btrfs") || !strings.Contains(got, "x-systemd.device-timeout=60s") {
		t.Fatalf("expected updated UUID and 60s timeout in fstab: %s", got)
	}
	if saved := loadSavedMounts(); saved["new-uuid-123"] != "/NAS_18TB" {
		t.Fatalf("expected mounts.json persistence, got %#v", saved)
	}
}

func TestTaskProgressTracker(t *testing.T) {
	op := "/api/apps/packages/uninstall"
	setTaskProgress(op, 42, "Eliminando binarios")
	res, err := getTaskProgress(httptest.NewRequest("GET", "/api/tasks/progress", nil))
	if err != nil {
		t.Fatalf("getTaskProgress failed: %v", err)
	}
	m := res.(H)["tasks"].(map[string]LiveTaskProgress)
	if !m[op].Running || m[op].Percent != 42 {
		t.Fatalf("unexpected task progress: %#v", m[op])
	}
	clearTaskProgress(op)
	res2, _ := getTaskProgress(httptest.NewRequest("GET", "/api/tasks/progress", nil))
	m2 := res2.(H)["tasks"].(map[string]LiveTaskProgress)
	if _, exists := m2[op]; exists {
		t.Fatalf("expected cleared task progress")
	}
}

func TestParseNetgearHeaderRealVersion(t *testing.T) {
	hdr := make([]byte, 16384)
	copy(hdr, "info::name=ReadyNASOS,version=7.0.0,time=1795808082,size=93026304,md5sum=60fe0322ce7b4ff7ceb2ee6c4dc10bff,arch=arm,descr=JecoNAS\n\n")
	copy(hdr[512:], "jeconas::version=1.7.0\n")
	h, err := parseNetgearHeader(hdr)
	if err != nil {
		t.Fatalf("parseNetgearHeader failed: %v", err)
	}
	if h.Version != "1.7.0" {
		t.Fatalf("expected Version 1.7.0, got %q", h.Version)
	}
}

func TestAirDCPPBootXMLAndLanguageDir(t *testing.T) {
	origRoot, origMock := fsRoot, mock
	tmp := t.TempDir()
	fsRoot = tmp
	mock = true
	defer func() { fsRoot, mock = origRoot, origMock }()

	binDir := "/NAS_18TB/.jeconas-apps/airdcpp/bin"
	cfgDir := "/NAS_18TB/airdcpp/config"
	if err := os.MkdirAll(sysPath(binDir), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := ensureAirDCPPBootXML(binDir, cfgDir); err != nil {
		t.Fatalf("ensureAirDCPPBootXML failed: %v", err)
	}
	b, err := os.ReadFile(sysPath(filepath.Join(binDir, "dcppboot.xml")))
	if err != nil {
		t.Fatalf("missing dcppboot.xml: %v", err)
	}
	txt := string(b)
	for _, want := range []string{
		"<LocalMode>0</LocalMode>",
		"<ConfigPath>/NAS_18TB/airdcpp/config/</ConfigPath>",
		"<ResourcePath>/NAS_18TB/airdcpp/config/</ResourcePath>",
		"<TempPath>/NAS_18TB/airdcpp/config/tmp/</TempPath>",
	} {
		if !strings.Contains(txt, want) {
			t.Fatalf("dcppboot.xml missing %q: %s", want, txt)
		}
	}
	if _, err := os.Stat(sysPath(filepath.Join(cfgDir, "Language"))); err != nil {
		t.Fatalf("missing Language dir: %v", err)
	}
	if _, err := os.Stat(sysPath(filepath.Join(cfgDir, "tmp"))); err != nil {
		t.Fatalf("missing tmp dir: %v", err)
	}
}

func TestSemVerCompareAndGitHubURLPolicy(t *testing.T) {
	if compareSemVer("1.7.0", "1.6.3") <= 0 {
		t.Fatalf("expected 1.7.0 > 1.6.3")
	}
	if compareSemVer("v1.6.3+armhf", "1.6.3") != 0 {
		t.Fatalf("expected build metadata to preserve equality")
	}
	if compareSemVer("1.6.3", "1.10.0") >= 0 {
		t.Fatalf("expected 1.6.3 < 1.10.0 numerically")
	}
	for _, badURL := range []string{
		"http://github.com/Jecocha/JecoNAS/releases/download/v1.7.0/fw.img",
		"https://evil.example.com/fw.img",
		"https://127.0.0.1/fw.img",
		"https://169.254.169.254/latest",
	} {
		if isAllowedGitHubDownloadURL(badURL) {
			t.Fatalf("isAllowedGitHubDownloadURL allowed unsafe URL: %s", badURL)
		}
	}
	for _, okURL := range []string{
		"https://github.com/Jecocha/JecoNAS/releases/download/v1.6.3/JecoNAS-1.6.3-arm.img",
		"https://objects.githubusercontent.com/github-production-release-asset-2e65be/abc",
		"https://release-assets.githubusercontent.com/github-production-release-asset/def",
	} {
		if !isAllowedGitHubDownloadURL(okURL) {
			t.Fatalf("isAllowedGitHubDownloadURL rejected valid GitHub URL: %s", okURL)
		}
	}
}

func TestParseSHA256Sums(t *testing.T) {
	txt := "c5d99fb39b3f3bfcf832d24efe137215ccd65c8c4395dc660f79008be7addc50  JecoNAS-1.7.0-arm.img\n" +
		"1051c1dd3446e60f43b1c7cb2218d3f5ba03b77d57da948842942e819403a6c4 *JecoNAS-1.7.0-amd64.jup\n"
	got := parseSHA256Sums(txt, "JecoNAS-1.7.0-arm.img")
	if got != "c5d99fb39b3f3bfcf832d24efe137215ccd65c8c4395dc660f79008be7addc50" {
		t.Fatalf("unexpected arm sha256: %q", got)
	}
	got2 := parseSHA256Sums(txt, "JecoNAS-1.7.0-amd64.jup")
	if got2 != "1051c1dd3446e60f43b1c7cb2218d3f5ba03b77d57da948842942e819403a6c4" {
		t.Fatalf("unexpected amd64 sha256: %q", got2)
	}
	if parseSHA256Sums(txt, "other.img") != "" {
		t.Fatalf("expected empty sha256 for unknown file")
	}

	// Fail-closed: si SHA256SUMS.txt no responde HTTP 200 o no incluye el asset, debe devolver error
	srvMissing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("deadbeef  otro-archivo.img\n"))
	}))
	defer srvMissing.Close()
	if _, err := downloadGitHubSHA256(srvMissing.URL, "JecoNAS-1.7.0-arm.img", true); err == nil {
		t.Fatalf("expected fail-closed error when SHA256SUMS.txt omits target asset")
	}
	srvErr := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
	}))
	defer srvErr.Close()
	if _, err := downloadGitHubSHA256(srvErr.URL, "JecoNAS-1.7.0-arm.img", true); err == nil {
		t.Fatalf("expected fail-closed error when SHA256SUMS.txt returns HTTP 503")
	}
}

func TestOnlineFirmwareCheckMockServer(t *testing.T) {
	origVer, origMock := Version, mock
	Version = "1.6.3"
	mock = true
	defer func() { Version, mock = origVer, origMock }()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"tag_name": "v1.7.0",
			"name": "JecoNAS 1.7.0",
			"published_at": "2026-11-28T13:00:00Z",
			"html_url": "https://github.com/Jecocha/JecoNAS/releases/tag/v1.7.0",
			"body": "Online updater",
			"assets": [
				{"name": "JecoNAS-1.7.0-arm.img", "size": 93000000, "browser_download_url": "https://github.com/Jecocha/JecoNAS/releases/download/v1.7.0/JecoNAS-1.7.0-arm.img"},
				{"name": "JecoNAS-1.7.0-amd64.jup", "size": 7600000, "browser_download_url": "https://github.com/Jecocha/JecoNAS/releases/download/v1.7.0/JecoNAS-1.7.0-amd64.jup"},
				{"name": "SHA256SUMS.txt", "size": 500, "browser_download_url": "https://github.com/Jecocha/JecoNAS/releases/download/v1.7.0/SHA256SUMS.txt"}
			]
		}`))
	}))
	defer srv.Close()

	rel, err := fetchGitHubLatestRelease(srv.URL, true)
	if err != nil {
		t.Fatalf("fetchGitHubLatestRelease failed: %v", err)
	}
	if !rel.UpdateAvail || rel.LatestVersion != "1.7.0" || rel.AssetName != "JecoNAS-1.7.0-arm.img" || !rel.HasSHA256 {
		t.Fatalf("unexpected online release result: %+v", rel)
	}
}

func TestTransmissionSecurityConfigAndLifecycle(t *testing.T) {
	origRoot, origMock, origDataDir := fsRoot, mock, dataDir
	tmp := t.TempDir()
	fsRoot = tmp
	mock = true
	dataDir = filepath.Join(tmp, "etc", "jeconas")
	_ = os.MkdirAll(dataDir, 0o700)
	defer func() { fsRoot, mock, dataDir = origRoot, origMock, origDataDir }()
	mockInit()

	// 1. Validación de contraseña salteada Transmission ({sha1(pass+salt)+salt)
	h, err := hashTransmissionPassword("MySecretPass123")
	if err != nil {
		t.Fatalf("hashTransmissionPassword error: %v", err)
	}
	if len(h) != 49 || !strings.HasPrefix(h, "{") {
		t.Fatalf("unexpected transmission password hash format: %q (len %d)", h, len(h))
	}
	salt := h[41:]
	wantSum := sha1.Sum([]byte("MySecretPass123" + salt))
	if h[1:41] != hex.EncodeToString(wantSum[:]) {
		t.Fatalf("transmission password hash digest mismatch")
	}

	// 2. Validación de configuración: colisión de puertos, rutas prohibidas, clave corta
	badPort := TransmissionConfig{Enabled: true, Port: 9091, PeerPort: 9091, ConfigDir: "/data/transmission/config", DownloadDir: "/data/transmission/downloads", User: "admin", MemMaxMB: 160}
	if err := validateTransmissionConfig(&badPort, "MySecretPass123", true); err == nil {
		t.Fatalf("must reject colliding web/peer ports")
	}
	badDir := TransmissionConfig{Enabled: true, Port: 9091, PeerPort: 51413, ConfigDir: "/etc/transmission", DownloadDir: "/data/transmission/downloads", User: "admin", MemMaxMB: 160}
	if err := validateTransmissionConfig(&badDir, "MySecretPass123", true); err == nil {
		t.Fatalf("must reject system directory /etc/transmission")
	}
	badPass := TransmissionConfig{Enabled: true, Port: 9091, PeerPort: 51413, ConfigDir: "/data/transmission/config", DownloadDir: "/data/transmission/downloads", User: "admin", MemMaxMB: 160}
	if err := validateTransmissionConfig(&badPass, "short", true); err == nil {
		t.Fatalf("must reject password shorter than 8 chars")
	}

	// 3. Instalación mock de paquete transmission + verificación de unidad systemd
	reqInst := httptest.NewRequest("POST", "/api/apps/packages/install", bytes.NewBufferString(`{"id":"transmission","volume":"/data"}`))
	if _, err := postPackageInstall(reqInst); err != nil {
		t.Fatalf("postPackageInstall(transmission) mock failed: %v", err)
	}
	inst, ok := getInstalledApp("transmission")
	if !ok || inst.BinDir != "/data/.jeconas-apps/transmission/bin" {
		t.Fatalf("unexpected transmission install record: %+v (ok=%v)", inst, ok)
	}

	unit := renderTransmissionUnit(inst.BinDir, TransmissionConfig{
		Enabled:       true,
		Port:          9091,
		PeerPort:      51413,
		ConfigDir:     "/data/transmission/config",
		DownloadDir:   "/data/transmission/downloads",
		IncompleteDir: "/data/transmission/incomplete",
		WatchDir:      "/data/transmission/watch",
		User:          "admin",
		UPnP:          true,
		MemMaxMB:      160,
	})
	for _, want := range []string{
		"User=transmission",
		"Group=users",
		"UMask=0002",
		"LD_LIBRARY_PATH=/data/.jeconas-apps/transmission/bin/lib",
		"TRANSMISSION_WEB_HOME=/data/.jeconas-apps/transmission/bin/web",
		"ProtectSystem=strict",
		"ReadWritePaths=-/data/transmission/config -/data/transmission/downloads -/data/transmission/incomplete -/data/transmission/watch",
		"MemoryMax=160M",
	} {
		if !strings.Contains(unit, want) {
			t.Fatalf("transmission unit missing %q:\n%s", want, unit)
		}
	}

	// 4. POST /api/apps/transmission: no persiste clave en claro y conserva ajustes previos de WebUI
	cfgDir := sysPath("/data/transmission/config")
	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfgDir, "settings.json"), []byte(`{"speed-limit-down": 5120, "speed-limit-down-enabled": true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	postBody := `{"enabled":true,"port":9091,"peerPort":51413,"upnp":true,"memMaxMB":160,"user":"admin","password":"MySecretPass123","configDir":"/data/transmission/config","downloadDir":"/data/transmission/downloads","incompleteDir":"/data/transmission/incomplete","watchDir":"/data/transmission/watch"}`
	if _, err := postTransmission(httptest.NewRequest("POST", "/api/apps/transmission", bytes.NewBufferString(postBody))); err != nil {
		t.Fatalf("postTransmission failed: %v", err)
	}
	savedCfgBytes, err := os.ReadFile(filepath.Join(dataDir, "transmission.json"))
	if err != nil {
		t.Fatalf("missing transmission.json: %v", err)
	}
	if strings.Contains(string(savedCfgBytes), "MySecretPass123") {
		t.Fatalf("plaintext password leaked into transmission.json!")
	}
	var trSettings map[string]any
	sb, err := os.ReadFile(filepath.Join(cfgDir, "settings.json"))
	if err != nil {
		t.Fatalf("missing settings.json: %v", err)
	}
	if err := json.Unmarshal(sb, &trSettings); err != nil {
		t.Fatal(err)
	}
	if trSettings["speed-limit-down-enabled"] != true || trSettings["rpc-port"] != float64(9091) || trSettings["peer-port"] != float64(51413) {
		t.Fatalf("unexpected settings.json content: %v", trSettings)
	}
	if !transmissionHasPassword("/data/transmission/config") {
		t.Fatalf("expected transmissionHasPassword to return true")
	}

	// 5. Verificar que el .japp real armhf generado pasa validación de installFromJappFile
	realJapp := "/mnt/j/Google Antigravity/JecoNAS OS/apps/transmission-4.1.4-armhf.japp"
	if _, err := os.Stat(realJapp); err == nil {
		jInst, err := installFromJappFile(realJapp, "/data")
		if err != nil {
			t.Fatalf("installFromJappFile(%s) failed: %v", realJapp, err)
		}
		if jInst.ID != "transmission" || jInst.Version != "4.1.4" {
			t.Fatalf("unexpected japp install result: %+v", jInst)
		}
	}

	// 6. Desinstalación limpia
	reqUn := httptest.NewRequest("POST", "/api/apps/packages/uninstall", bytes.NewBufferString(`{"id":"transmission","purgeData":false}`))
	if _, err := postPackageUninstall(reqUn); err != nil {
		t.Fatalf("postPackageUninstall(transmission) failed: %v", err)
	}
	if _, ok := getInstalledApp("transmission"); ok {
		t.Fatalf("transmission should be removed from installed registry")
	}
}


func TestJecoNASDiscoveryBeacon(t *testing.T) {
	origVer, origMock := Version, mock
	Version = "1.9.0"
	mock = true
	defer func() { Version, mock = origVer, origMock }()

	b, err := buildDiscoveryBeaconJSON()
	if err != nil {
		t.Fatalf("buildDiscoveryBeaconJSON failed: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("invalid beacon json: %v", err)
	}
	if m["product"] != "JecoNAS" || m["version"] != "1.9.0" || m["mode"] != "panel" {
		t.Fatalf("unexpected beacon payload: %#v", m)
	}
}
