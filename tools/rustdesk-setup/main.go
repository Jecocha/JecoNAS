package main

import (
	"bytes"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const setupVersion = "1.16.3"

const (
	trailerBegin   = "\nJNRD_CFG_BEGIN\n"
	trailerEndPref = "\nJNRD_CFG_END:"
	maxTrailerSize = 32 * 1024
	maxTailRead    = 64 * 1024
	maxDownloadMB  = 120
)

type EmbeddedConfig struct {
	Host         string `json:"host"`
	Relay        string `json:"relay"`
	Key          string `json:"key"`
	ConfigString string `json:"configString"`
}

var (
	reHostLabel = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9.-]{0,251}[a-zA-Z0-9])?$`)
	reSafeKey   = regexp.MustCompile(`^[A-Za-z0-9+/=_-]{8,256}$`)
	allowedDLHosts = map[string]bool{
		"github.com":                        true,
		"objects.githubusercontent.com":     true,
		"release-assets.githubusercontent.com": true,
	}
)

func parseTrailer(tail []byte) (*EmbeddedConfig, error) {
	idxEnd := bytes.LastIndex(tail, []byte(trailerEndPref))
	if idxEnd < 0 {
		return nil, errors.New("sin configuración embebida")
	}
	after := tail[idxEnd+len(trailerEndPref):]
	if len(after) < 8 {
		return nil, errors.New("cabecera de trailer truncada")
	}
	hexLen := string(after[:8])
	payloadLen, err := strconv.ParseInt(hexLen, 16, 32)
	if err != nil || payloadLen <= 0 || payloadLen > maxTrailerSize {
		return nil, fmt.Errorf("longitud de trailer inválida: %q", hexLen)
	}
	jsonStart := idxEnd - int(payloadLen)
	if jsonStart < len(trailerBegin) {
		return nil, errors.New("inicio de trailer fuera de rango")
	}
	if string(tail[jsonStart-len(trailerBegin):jsonStart]) != trailerBegin {
		return nil, errors.New("marca JNRD_CFG_BEGIN no coincide")
	}
	var cfg EmbeddedConfig
	if err := json.Unmarshal(tail[jsonStart:idxEnd], &cfg); err != nil {
		return nil, fmt.Errorf("JSON embebido inválido: %w", err)
	}
	return &cfg, nil
}

func readConfigFromSelf() (*EmbeddedConfig, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	f, err := os.Open(exe)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	sz := fi.Size()
	readSz := int64(maxTailRead)
	if sz < readSz {
		readSz = sz
	}
	if _, err := f.Seek(sz-readSz, io.SeekStart); err != nil {
		return nil, err
	}
	buf := make([]byte, readSz)
	if _, err := io.ReadFull(f, buf); err != nil {
		return nil, err
	}
	return parseTrailer(buf)
}

func validServerEndpoint(ep string) bool {
	ep = strings.TrimSpace(ep)
	if ep == "" || len(ep) > 260 {
		return false
	}
	if strings.ContainsAny(ep, " \t\r\n\"'`$&|;<>\\") {
		return false
	}
	host := ep
	if h, p, err := net.SplitHostPort(ep); err == nil {
		port, perr := strconv.Atoi(p)
		if perr != nil || port < 1 || port > 65535 {
			return false
		}
		host = h
	}
	host = strings.Trim(host, "[]")
	if net.ParseIP(host) != nil {
		return true
	}
	return reHostLabel.MatchString(host)
}

func encodeRustDeskConfigString(host, relay, key string) string {
	obj := struct {
		Host  string `json:"host"`
		Relay string `json:"relay"`
		Key   string `json:"key"`
	}{Host: host, Relay: relay, Key: key}
	raw, _ := json.Marshal(obj)
	b64 := strings.TrimRight(base64.StdEncoding.EncodeToString(raw), "=")
	b := []byte(b64)
	for i, j := 0, len(b)-1; i < j; i, j = i+1, j-1 {
		b[i], b[j] = b[j], b[i]
	}
	return string(b)
}

func validateConfig(cfg *EmbeddedConfig) error {
	cfg.Host = strings.TrimSpace(cfg.Host)
	cfg.Relay = strings.TrimSpace(cfg.Relay)
	cfg.Key = strings.TrimSpace(cfg.Key)
	cfg.ConfigString = strings.TrimSpace(cfg.ConfigString)

	if cfg.Relay == "" {
		cfg.Relay = cfg.Host
	}
	if !validServerEndpoint(cfg.Host) {
		return fmt.Errorf("servidor ID inválido: %q", cfg.Host)
	}
	if !validServerEndpoint(cfg.Relay) {
		return fmt.Errorf("servidor Relay inválido: %q", cfg.Relay)
	}
	if cfg.Key != "" && !reSafeKey.MatchString(cfg.Key) {
		return errors.New("clave pública Ed25519 inválida")
	}
	if cfg.ConfigString == "" {
		cfg.ConfigString = encodeRustDeskConfigString(cfg.Host, cfg.Relay, cfg.Key)
	} else if strings.ContainsAny(cfg.ConfigString, " \t\r\n\"'`$&|;<>\\") {
		return errors.New("cadena de configuración inválida")
	}
	return nil
}

func tomlQuote(v string) string {
	v = strings.ReplaceAll(v, `\`, `\\`)
	v = strings.ReplaceAll(v, `'`, ``)
	return "'" + v + "'"
}

func mergeRustDeskTOML(existing, host, relay, key string) string {
	targetKeys := map[string]string{
		"custom-rendezvous-server": tomlQuote(host),
		"relay-server":             tomlQuote(relay),
		"key":                      tomlQuote(key),
	}
	lines := strings.Split(strings.ReplaceAll(existing, "\r\n", "\n"), "\n")
	if len(lines) == 1 && lines[0] == "" {
		lines = nil
	}

	var out []string
	inOptions := false
	sawOptions := false
	written := map[string]bool{}

	flushMissing := func() {
		for _, k := range []string{"custom-rendezvous-server", "relay-server", "key"} {
			if !written[k] {
				out = append(out, k+" = "+targetKeys[k])
				written[k] = true
			}
		}
	}

	for _, line := range lines {
		trim := strings.TrimSpace(line)
		if strings.HasPrefix(trim, "[") && strings.HasSuffix(trim, "]") {
			if inOptions {
				flushMissing()
			}
			inOptions = strings.EqualFold(trim, "[options]")
			if inOptions {
				sawOptions = true
			}
			out = append(out, line)
			continue
		}
		if eq := strings.IndexByte(trim, '='); eq > 0 && !strings.HasPrefix(trim, "#") {
			k := strings.TrimSpace(trim[:eq])
			if _, ok := targetKeys[k]; ok {
				if inOptions {
					if !written[k] {
						out = append(out, k+" = "+targetKeys[k])
						written[k] = true
					}
					continue
				}
				// Evitar duplicados fuera de [options] si luego vamos a crear/actualizar [options]
				continue
			}
		}
		out = append(out, line)
	}

	if inOptions {
		flushMissing()
	} else if !sawOptions {
		if len(out) > 0 && strings.TrimSpace(out[len(out)-1]) != "" {
			out = append(out, "")
		}
		out = append(out, "[options]")
		flushMissing()
	}
	return strings.Join(out, "\r\n") + "\r\n"
}

func findRustDeskExe() string {
	candidates := []string{}
	for _, env := range []string{"ProgramFiles", "ProgramFiles(x86)"} {
		if v := strings.TrimSpace(os.Getenv(env)); v != "" {
			candidates = append(candidates, filepath.Join(v, "RustDesk", "rustdesk.exe"))
		}
	}
	if la := strings.TrimSpace(os.Getenv("LocalAppData")); la != "" {
		candidates = append(candidates, filepath.Join(la, "Programs", "RustDesk", "rustdesk.exe"))
	}
	for _, p := range candidates {
		if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() {
			return p
		}
	}
	if p, err := exec.LookPath("rustdesk.exe"); err == nil {
		return p
	}
	return ""
}

func isAllowedDownloadURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	if !allowedDLHosts[host] {
		return false
	}
	if host == "github.com" && !strings.HasPrefix(u.Path, "/rustdesk/rustdesk/releases/download/") {
		return false
	}
	return true
}

func newSecureHTTPClient(timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12},
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 6 {
				return errors.New("demasiadas redirecciones")
			}
			if !isAllowedDownloadURL(req.URL.String()) {
				return fmt.Errorf("redirección bloqueada a host no permitido: %s", req.URL.Hostname())
			}
			return nil
		},
	}
}

func parseSHA256Digest(raw string) (string, error) {
	wantHex, ok := strings.CutPrefix(strings.ToLower(strings.TrimSpace(raw)), "sha256:")
	if !ok || len(wantHex) != 64 {
		return "", errors.New("el release de RustDesk no incluye digest sha256 válido")
	}
	if _, err := hex.DecodeString(wantHex); err != nil {
		return "", errors.New("el digest sha256 del release de RustDesk es inválido")
	}
	return wantHex, nil
}

func downloadAndInstallRustDesk() (string, error) {
	client := newSecureHTTPClient(60 * time.Second)
	req, err := http.NewRequest(http.MethodGet, "https://api.github.com/repos/rustdesk/rustdesk/releases/latest", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "JecoNAS-RustDesk-Setup/"+setupVersion)
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("no se pudo consultar GitHub Releases: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("GitHub API devolvió HTTP %d", resp.StatusCode)
	}
	var rel struct {
		Assets []struct {
			Name   string `json:"name"`
			URL    string `json:"browser_download_url"`
			Size   int64  `json:"size"`
			Digest string `json:"digest"`
		} `json:"assets"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&rel); err != nil {
		return "", fmt.Errorf("respuesta de GitHub inválida: %w", err)
	}
	dlURL := ""
	dlName := ""
	var dlSize int64
	dlDigest := ""
	for _, a := range rel.Assets {
		nl := strings.ToLower(a.Name)
		if strings.HasPrefix(nl, "rustdesk-") && strings.HasSuffix(nl, "-x86_64.exe") {
			dlURL = a.URL
			dlName = a.Name
			dlSize = a.Size
			dlDigest = strings.TrimSpace(a.Digest)
			break
		}
	}
	if dlURL == "" || !isAllowedDownloadURL(dlURL) {
		return "", errors.New("no se encontró un instalador oficial x86_64 de RustDesk válido")
	}
	if dlSize < 5<<20 || dlSize > maxDownloadMB<<20 {
		return "", fmt.Errorf("tamaño anunciado inválido del instalador oficial de RustDesk (%d bytes)", dlSize)
	}
	wantHex, err := parseSHA256Digest(dlDigest)
	if err != nil {
		return "", err
	}

	dlClient := newSecureHTTPClient(5 * time.Minute)
	dlReq, _ := http.NewRequest(http.MethodGet, dlURL, nil)
	dlReq.Header.Set("User-Agent", "JecoNAS-RustDesk-Setup/"+setupVersion)
	dlResp, err := dlClient.Do(dlReq)
	if err != nil {
		return "", fmt.Errorf("falló descargando %s: %w", dlName, err)
	}
	defer dlResp.Body.Close()
	if dlResp.StatusCode != 200 {
		return "", fmt.Errorf("la descarga de RustDesk devolvió HTTP %d", dlResp.StatusCode)
	}

	tmpDir, err := os.MkdirTemp("", "jeconas-rd-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmpDir)
	tmpExe := filepath.Join(tmpDir, "rustdesk-installer.exe")
	f, err := os.OpenFile(tmpExe, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o700)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	n, copyErr := io.Copy(io.MultiWriter(f, h), io.LimitReader(dlResp.Body, maxDownloadMB<<20))
	closeErr := f.Close()
	if copyErr != nil || closeErr != nil || n < 5<<20 {
		return "", fmt.Errorf("instalador incompleto (%d bytes)", n)
	}
	if n != dlSize {
		return "", fmt.Errorf("tamaño inesperado del instalador (%d != %d bytes)", n, dlSize)
	}
	gotHex := hex.EncodeToString(h.Sum(nil))
	if !strings.EqualFold(gotHex, wantHex) {
		return "", fmt.Errorf("verificación SHA-256 fallida (%s != %s)", gotHex[:12], wantHex[:12])
	}

	head := make([]byte, 2)
	if hf, err := os.Open(tmpExe); err == nil {
		_, _ = io.ReadFull(hf, head)
		_ = hf.Close()
	}
	if string(head) != "MZ" {
		return "", errors.New("el archivo descargado no es un ejecutable Windows válido")
	}

	if sigErr := verifyAuthenticode(tmpExe); sigErr != nil {
		return "", fmt.Errorf("la firma digital Authenticode del instalador no es válida: %w", sigErr)
	}

	if _, err := runHiddenCmd(tmpExe, "--silent-install"); err != nil {
		if e2 := runElevatedInstaller(tmpExe, "--silent-install"); e2 != nil {
			return "", fmt.Errorf("no se pudo instalar RustDesk automáticamente: %v", e2)
		}
	}
	if exe := findRustDeskExe(); exe != "" {
		return exe, nil
	}
	return "", errors.New("instalación completada pero no se encontró rustdesk.exe; abre RustDesk manualmente o vuelve a ejecutar este configurador")
}

func updateTOMLFile(path, host, relay, key string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	prevBytes, _ := os.ReadFile(path)
	next := mergeRustDeskTOML(string(prevBytes), host, relay, key)
	return os.WriteFile(path, []byte(next), 0o600)
}

func applyRustDeskConfig(rdExe string, cfg *EmbeddedConfig) error {
	if appData := strings.TrimSpace(os.Getenv("APPDATA")); appData != "" {
		tomlPath := filepath.Join(appData, "RustDesk", "config", "RustDesk2.toml")
		_ = updateTOMLFile(tomlPath, cfg.Host, cfg.Relay, cfg.Key)
	}
	svcToml := `C:\Windows\ServiceProfiles\LocalService\AppData\Roaming\RustDesk\config\RustDesk2.toml`
	_ = updateTOMLFile(svcToml, cfg.Host, cfg.Relay, cfg.Key)

	if _, err := runHiddenCmd(rdExe, "--config", cfg.ConfigString); err != nil {
		return fmt.Errorf("rustdesk.exe --config falló: %w", err)
	}
	netExe := "net"
	if sr := strings.TrimSpace(os.Getenv("SystemRoot")); sr != "" {
		netExe = filepath.Join(sr, "System32", "net.exe")
	}
	_, _ = runHiddenCmd(netExe, "stop", "RustDesk")
	_, _ = runHiddenCmd(netExe, "start", "RustDesk")
	_ = startDetachedCmd(rdExe)
	return nil
}

func main() {
	fHost := flag.String("host", "", "Servidor ID hbbs (IP o dominio[:puerto])")
	fRelay := flag.String("relay", "", "Servidor Relay hbbr (opcional)")
	fKey := flag.String("key", "", "Clave pública Ed25519")
	fCfg := flag.String("config", "", "Cadena --config de RustDesk")
	fDry := flag.Bool("dry-run", false, "Validar configuración sin modificar el equipo")
	flag.Parse()

	var cfg EmbeddedConfig
	if emb, err := readConfigFromSelf(); err == nil && emb != nil {
		cfg = *emb
	}
	if *fHost != "" {
		cfg.Host = *fHost
	}
	if *fRelay != "" {
		cfg.Relay = *fRelay
	}
	if *fKey != "" {
		cfg.Key = *fKey
	}
	if *fCfg != "" {
		cfg.ConfigString = *fCfg
	}

	if err := validateConfig(&cfg); err != nil {
		showMessageBox("JecoNAS RustDesk Setup",
			"No hay configuración válida de servidor RustDesk.\n\nDescarga este ejecutable directamente desde el panel web de JecoNAS (APPS -> RustDesk).\n\nDetalle: "+err.Error(), true)
		os.Exit(1)
	}

	if *fDry {
		fmt.Printf("DRY_RUN_OK host=%s relay=%s configLen=%d\n", cfg.Host, cfg.Relay, len(cfg.ConfigString))
		return
	}

	rdExe := findRustDeskExe()
	installedNow := false
	if rdExe == "" {
		var err error
		rdExe, err = downloadAndInstallRustDesk()
		if err != nil {
			showMessageBox("JecoNAS RustDesk Setup",
				"RustDesk no está instalado y falló la instalación automática:\n\n"+err.Error()+"\n\nInstala RustDesk desde https://rustdesk.com y vuelve a ejecutar este programa.", true)
			os.Exit(1)
		}
		installedNow = true
	}

	if err := applyRustDeskConfig(rdExe, &cfg); err != nil {
		showMessageBox("JecoNAS RustDesk Setup",
			"No se pudo aplicar la configuración en RustDesk:\n\n"+err.Error(), true)
		os.Exit(1)
	}

	actionTxt := "RustDesk configurado correctamente con tu JecoNAS."
	if installedNow {
		actionTxt = "RustDesk instalado y configurado correctamente con tu JecoNAS."
	}
	idOK, relOK, reachTxt := testServerReachability(cfg.Host, cfg.Relay, 2500*time.Millisecond)
	fullMsg := fmt.Sprintf("%s\n\nServidor ID: %s\nRelay: %s\nClave pública: aplicada automáticamente.\n\nConectividad:\n%s",
		actionTxt, cfg.Host, cfg.Relay, reachTxt)
	if !idOK || !relOK {
		showWarningBox("JecoNAS RustDesk Setup", fullMsg)
	} else {
		showMessageBox("JecoNAS RustDesk Setup", fullMsg, false)
	}
}

func extractEndpointAddr(ep string, defaultPort int) string {
	ep = strings.TrimSpace(ep)
	if ep == "" {
		return ""
	}
	if _, _, err := net.SplitHostPort(ep); err == nil {
		return ep
	}
	host := strings.Trim(ep, "[]")
	return net.JoinHostPort(host, strconv.Itoa(defaultPort))
}

func testServerReachability(hostEp, relayEp string, timeout time.Duration) (idOK, relayOK bool, summary string) {
	idAddr := extractEndpointAddr(hostEp, 21116)
	relAddr := extractEndpointAddr(relayEp, 21117)
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		if idAddr == "" {
			return
		}
		c, err := net.DialTimeout("tcp", idAddr, timeout)
		if err == nil {
			_ = c.Close()
			idOK = true
		}
	}()
	go func() {
		defer wg.Done()
		if relAddr == "" {
			return
		}
		c, err := net.DialTimeout("tcp", relAddr, timeout)
		if err == nil {
			_ = c.Close()
			relayOK = true
		}
	}()
	wg.Wait()

	if idOK && relayOK {
		return true, true, fmt.Sprintf("✔ Conectividad TCP verificada (%s OK · %s OK)", idAddr, relAddr)
	}
	stID := map[bool]string{true: "OK", false: "SIN RESPUESTA"}[idOK]
	stRel := map[bool]string{true: "OK", false: "SIN RESPUESTA"}[relayOK]
	hint := fmt.Sprintf("⚠ ID (%s): %s · Relay (%s): %s\nSi estás fuera de casa comprueba DDNS, reenvío de puertos TCP 21115-21117 + UDP 21116 en tu router o tu VPN WireGuard. Si pruebas tu DDNS desde la misma red local del NAS puede ser bloqueo NAT Hairpinning.",
		idAddr, stID, relAddr, stRel)
	return idOK, relayOK, hint
}
