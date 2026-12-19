package main

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	githubRepoSlug  = "Jecocha/JecoNAS"
	fwCheckConfName = "fw-check.json"
)

type FWCheckConfig struct {
	Frequency       string `json:"frequency"` // disabled | daily | weekly | monthly
	Weekday         int    `json:"weekday"`   // 0=Dom .. 1=Lun .. 6=Sab
	MonthDay        int    `json:"monthDay"`  // 1..28
	Time            string `json:"time"`      // HH:MM
	NotifyAlerts    bool   `json:"notifyAlerts"`
	LastRunDate     string `json:"lastRunDate,omitempty"`
	LastNotifiedTag string `json:"lastNotifiedTag,omitempty"`
}

var githubLatestReleaseURL = "https://api.github.com/repos/Jecocha/JecoNAS/releases/latest"

type OnlineFWRelease struct {
	CheckedAt     string `json:"checkedAt"`
	Repo          string `json:"repo"`
	CurrentVer    string `json:"currentVersion"`
	LatestVersion string `json:"latestVersion"`
	Tag           string `json:"tag"`
	Title         string `json:"title"`
	PublishedAt   string `json:"publishedAt"`
	ReleaseURL    string `json:"releaseUrl"`
	Notes         string `json:"notes"`
	UpdateAvail   bool   `json:"updateAvailable"`
	AssetName     string `json:"assetName"`
	AssetSize     int64  `json:"assetSize"`
	HasSHA256     bool   `json:"hasSha256"`
	Error         string `json:"error,omitempty"`
	assetURL      string
	sha256URL     string
}

var (
	fwOnlineMu     sync.Mutex
	fwOnlineLast   *OnlineFWRelease
	fwCheckLoaded  bool
	fwCheckDataDir string
	fwCheckCfg     FWCheckConfig
)

func defaultFWCheckConfig() FWCheckConfig {
	return FWCheckConfig{
		Frequency:    "weekly",
		Weekday:      1,
		MonthDay:     1,
		Time:         "00:00",
		NotifyAlerts: true,
	}
}

func normalizeFWCheckConfig(c FWCheckConfig) FWCheckConfig {
	switch strings.ToLower(strings.TrimSpace(c.Frequency)) {
	case "disabled", "daily", "weekly", "monthly":
		c.Frequency = strings.ToLower(strings.TrimSpace(c.Frequency))
	default:
		c.Frequency = "weekly"
	}
	if c.Weekday < 0 || c.Weekday > 6 {
		c.Weekday = 1
	}
	if c.MonthDay < 1 || c.MonthDay > 28 {
		c.MonthDay = 1
	}
	if !reHHMM.MatchString(c.Time) {
		c.Time = "00:00"
	}
	return c
}

func validateFWCheckConfig(req FWCheckConfig) (FWCheckConfig, error) {
	req.Frequency = strings.ToLower(strings.TrimSpace(req.Frequency))
	switch req.Frequency {
	case "disabled", "daily", "weekly", "monthly":
	default:
		return FWCheckConfig{}, bad("periodicidad inválida (usa disabled, daily, weekly o monthly)")
	}
	if req.Weekday < 0 || req.Weekday > 6 {
		return FWCheckConfig{}, bad("día de la semana inválido (0-6)")
	}
	if req.MonthDay < 1 || req.MonthDay > 28 {
		return FWCheckConfig{}, bad("día del mes inválido (1-28)")
	}
	req.Time = strings.TrimSpace(req.Time)
	if !reHHMM.MatchString(req.Time) {
		return FWCheckConfig{}, bad("hora inválida (formato HH:MM)")
	}
	return req, nil
}

func loadFWCheckConfigLocked() FWCheckConfig {
	if !fwCheckLoaded || fwCheckDataDir != dataDir {
		fwCheckLoaded = true
		fwCheckDataDir = dataDir
		if dataDir == "" {
			fwCheckCfg = defaultFWCheckConfig()
			return fwCheckCfg
		}
		var c FWCheckConfig
		if err := loadJSON(fwCheckConfName, &c); err == nil {
			fwCheckCfg = normalizeFWCheckConfig(c)
		} else {
			fwCheckCfg = defaultFWCheckConfig()
		}
	}
	return fwCheckCfg
}

func saveFWCheckConfigLocked(cfg FWCheckConfig) error {
	cfg = normalizeFWCheckConfig(cfg)
	fwCheckLoaded = true
	fwCheckDataDir = dataDir
	fwCheckCfg = cfg
	if dataDir == "" {
		return nil
	}
	return saveJSON(fwCheckConfName, cfg)
}

func shouldRunFWAutoCheck(cfg FWCheckConfig, now time.Time) bool {
	if cfg.Frequency == "" || cfg.Frequency == "disabled" {
		return false
	}
	today := now.Format("2006-01-02")
	if cfg.LastRunDate == today {
		return false
	}
	if now.Format("15:04") != cfg.Time {
		return false
	}
	switch cfg.Frequency {
	case "daily":
		return true
	case "weekly":
		return int(now.Weekday()) == cfg.Weekday
	case "monthly":
		return now.Day() == cfg.MonthDay
	default:
		return false
	}
}

func nextFWAutoCheckLabel(cfg FWCheckConfig, now time.Time) string {
	cfg = normalizeFWCheckConfig(cfg)
	if cfg.Frequency == "disabled" {
		return "Desactivada"
	}
	parts := strings.Split(cfg.Time, ":")
	hh, _ := strconv.Atoi(parts[0])
	mm, _ := strconv.Atoi(parts[1])
	daysEs := []string{"Dom", "Lun", "Mar", "Mié", "Jue", "Vie", "Sáb"}
	for d := 0; d <= 35; d++ {
		cand := time.Date(now.Year(), now.Month(), now.Day()+d, hh, mm, 0, 0, now.Location())
		if !cand.After(now) {
			continue
		}
		match := false
		switch cfg.Frequency {
		case "daily":
			match = true
		case "weekly":
			match = int(cand.Weekday()) == cfg.Weekday
		case "monthly":
			match = cand.Day() == cfg.MonthDay
		}
		if match {
			return fmt.Sprintf("%s %s", daysEs[int(cand.Weekday())], cand.Format("2006-01-02 15:04"))
		}
	}
	return "-"
}

func fwOnlineUpdateSummary() (avail bool, latestTag string) {
	fwOnlineMu.Lock()
	defer fwOnlineMu.Unlock()
	if fwOnlineLast != nil && fwOnlineLast.UpdateAvail {
		return true, fwOnlineLast.Tag
	}
	return false, ""
}

func executeFWAutoCheck(apiURL string, allowAnyHost bool, now time.Time) {
	rel, err := fetchGitHubLatestRelease(apiURL, allowAnyHost)
	if err != nil {
		logCmd("fw-online auto check error: " + err.Error())
		return
	}
	var isNewUpdate, shouldNotify bool
	fwOnlineMu.Lock()
	fwOnlineLast = cloneOnlineRel(rel)
	cfg := loadFWCheckConfigLocked()
	if rel.UpdateAvail && rel.Tag != "" && rel.Tag != cfg.LastNotifiedTag {
		isNewUpdate = true
		shouldNotify = cfg.NotifyAlerts
		cfg.LastNotifiedTag = rel.Tag
		_ = saveFWCheckConfigLocked(cfg)
	}
	fwOnlineMu.Unlock()

	if isNewUpdate {
		lcdFlashMessage("Nueva v"+rel.LatestVersion, "Ver panel web", 20*time.Second)
		if shouldNotify {
			notifyAlert(
				"fw-online-"+rel.Tag,
				"Nueva versión de JecoNAS OS disponible: "+rel.Tag,
				fmt.Sprintf("Versión instalada: %s\nNueva versión: %s\nPaquete: %s (%d bytes)\nEnlace: %s\n",
					rel.CurrentVer, rel.LatestVersion, rel.AssetName, rel.AssetSize, rel.ReleaseURL),
			)
		}
	}
}

func fwAutoCheckLoop() {
	if mock {
		return
	}
	for {
		time.Sleep(30 * time.Second)
		now := time.Now()
		today := now.Format("2006-01-02")

		fwOnlineMu.Lock()
		cfg := loadFWCheckConfigLocked()
		runNow := shouldRunFWAutoCheck(cfg, now)
		if runNow {
			cfg.LastRunDate = today
			_ = saveFWCheckConfigLocked(cfg)
		}
		fwOnlineMu.Unlock()

		if runNow {
			executeFWAutoCheck(githubLatestReleaseURL, false, now)
		}
	}
}

func parseSemVerCore(v string) ([3]int, bool) {
	s := strings.TrimSpace(v)
	s = strings.TrimPrefix(strings.TrimPrefix(s, "v"), "V")
	if i := strings.IndexAny(s, "+-"); i >= 0 {
		s = s[:i]
	}
	parts := strings.Split(s, ".")
	if len(parts) < 2 || len(parts) > 3 {
		return [3]int{}, false
	}
	var nums [3]int
	for i := 0; i < len(parts); i++ {
		n, err := strconv.Atoi(parts[i])
		if err != nil || n < 0 {
			return [3]int{}, false
		}
		nums[i] = n
	}
	return nums, true
}

func compareSemVer(a, b string) int {
	pa, okA := parseSemVerCore(a)
	pb, okB := parseSemVerCore(b)
	if !okA || !okB {
		return strings.Compare(strings.TrimPrefix(a, "v"), strings.TrimPrefix(b, "v"))
	}
	for i := 0; i < 3; i++ {
		if pa[i] < pb[i] {
			return -1
		}
		if pa[i] > pb[i] {
			return 1
		}
	}
	return 0
}

func isAllowedGitHubDownloadURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || !strings.EqualFold(u.Scheme, "https") {
		return false
	}
	host := strings.ToLower(u.Hostname())
	if host == "" {
		return false
	}
	switch host {
	case "github.com", "api.github.com", "objects.githubusercontent.com", "release-assets.githubusercontent.com":
		return true
	}
	return strings.HasSuffix(host, ".githubusercontent.com")
}

func newGitHubHTTPClient(timeout time.Duration, allowAnyHost bool) *http.Client {
	return &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12},
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 6 {
				return errors.New("demasiadas redirecciones")
			}
			if !allowAnyHost && !isAllowedGitHubDownloadURL(req.URL.String()) {
				return fmt.Errorf("redirección fuera de dominios GitHub rechazada: %s", req.URL.Hostname())
			}
			return nil
		},
	}
}

func parseSHA256Sums(txt, filename string) string {
	target := filepath.Base(strings.TrimSpace(filename))
	for _, line := range strings.Split(txt, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		hash := strings.ToLower(f[0])
		if len(hash) != 64 {
			continue
		}
		okHex := true
		for _, ch := range hash {
			if !((ch >= '0' && ch <= '9') || (ch >= 'a' && ch <= 'f')) {
				okHex = false
				break
			}
		}
		if !okHex {
			continue
		}
		name := filepath.Base(strings.TrimPrefix(f[1], "*"))
		if name == target {
			return hash
		}
	}
	return ""
}

func fetchGitHubLatestRelease(apiURL string, allowAnyHost bool) (*OnlineFWRelease, error) {
	cli := newGitHubHTTPClient(15*time.Second, allowAnyHost)
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, apiURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "JecoNAS/"+Version)
	req.Header.Set("Accept", "application/vnd.github+json")

	resp, err := cli.Do(req)
	if err != nil {
		return nil, fmt.Errorf("error conectando con GitHub: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 512<<10))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == 404 {
		return nil, bad("no se encontró ninguna release publicada en GitHub (%s)", githubRepoSlug)
	}
	if resp.StatusCode == 403 {
		return nil, bad("límite de peticiones de GitHub alcanzado (HTTP 403); inténtalo de nuevo en unos minutos")
	}
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("GitHub devolvió HTTP %d", resp.StatusCode)
	}

	var gh struct {
		TagName     string `json:"tag_name"`
		Name        string `json:"name"`
		PublishedAt string `json:"published_at"`
		HTMLURL     string `json:"html_url"`
		Body        string `json:"body"`
		Assets      []struct {
			Name               string `json:"name"`
			Size               int64  `json:"size"`
			BrowserDownloadURL string `json:"browser_download_url"`
		} `json:"assets"`
	}
	if err := json.Unmarshal(body, &gh); err != nil {
		return nil, fmt.Errorf("respuesta JSON de GitHub inválida: %w", err)
	}

	latestVer := strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(gh.TagName), "v"), "V")
	if latestVer == "" {
		return nil, bad("la release de GitHub no contiene un tag válido")
	}

	wantExact := fmt.Sprintf("JecoNAS-%s-arm.img", latestVer)
	wantSuffix := "-arm.img"
	if platformName() != "rn104" {
		wantExact = fmt.Sprintf("JecoNAS-%s-amd64.jup", latestVer)
		wantSuffix = "-amd64.jup"
	}

	var assetName, assetURL, shaURL string
	var assetSize int64
	for _, a := range gh.Assets {
		if a.Name == "SHA256SUMS.txt" {
			shaURL = a.BrowserDownloadURL
		}
		if a.Name == wantExact {
			assetName = a.Name
			assetSize = a.Size
			assetURL = a.BrowserDownloadURL
		} else if assetName == "" && strings.HasSuffix(a.Name, wantSuffix) {
			assetName = a.Name
			assetSize = a.Size
			assetURL = a.BrowserDownloadURL
		}
	}

	notes := strings.TrimSpace(gh.Body)
	if len(notes) > 4000 {
		notes = notes[:4000] + "\n..."
	}

	htmlURL := strings.TrimSpace(gh.HTMLURL)
	if !isAllowedGitHubDownloadURL(htmlURL) {
		htmlURL = "https://github.com/" + githubRepoSlug + "/releases"
	}

	rel := &OnlineFWRelease{
		CheckedAt:     time.Now().Format("2006-01-02 15:04:05"),
		Repo:          githubRepoSlug,
		CurrentVer:    fullVersion(),
		LatestVersion: latestVer,
		Tag:           gh.TagName,
		Title:         gh.Name,
		PublishedAt:   gh.PublishedAt,
		ReleaseURL:    htmlURL,
		Notes:         notes,
		UpdateAvail:   compareSemVer(latestVer, Version) > 0,
		AssetName:     assetName,
		AssetSize:     assetSize,
		HasSHA256:     shaURL != "",
		assetURL:      assetURL,
		sha256URL:     shaURL,
	}
	return rel, nil
}

func cloneOnlineRel(r *OnlineFWRelease) *OnlineFWRelease {
	if r == nil {
		return nil
	}
	cp := *r
	return &cp
}

func getFWOnline(r *http.Request) (any, error) {
	fwOnlineMu.Lock()
	rel := cloneOnlineRel(fwOnlineLast)
	cfg := loadFWCheckConfigLocked()
	fwOnlineMu.Unlock()
	return H{
		"repo":           githubRepoSlug,
		"currentVersion": fullVersion(),
		"release":        rel,
		"config":         cfg,
		"nextCheck":      nextFWAutoCheckLabel(cfg, time.Now()),
	}, nil
}

func postFWOnlineConfig(r *http.Request) (any, error) {
	var req FWCheckConfig
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	clean, err := validateFWCheckConfig(req)
	if err != nil {
		return nil, err
	}
	fwOnlineMu.Lock()
	cur := loadFWCheckConfigLocked()
	clean.LastNotifiedTag = cur.LastNotifiedTag
	if clean.Frequency == cur.Frequency && clean.Weekday == cur.Weekday &&
		clean.MonthDay == cur.MonthDay && clean.Time == cur.Time {
		clean.LastRunDate = cur.LastRunDate
	}
	err = saveFWCheckConfigLocked(clean)
	fwOnlineMu.Unlock()
	if err != nil {
		return nil, err
	}
	return getFWOnline(r)
}

func postFWOnlineCheck(r *http.Request) (any, error) {
	rel, err := fetchGitHubLatestRelease(githubLatestReleaseURL, false)
	if err != nil {
		return nil, err
	}
	fwOnlineMu.Lock()
	fwOnlineLast = cloneOnlineRel(rel)
	fwOnlineMu.Unlock()
	return H{"ok": true, "release": rel}, nil
}

func downloadGitHubSHA256(shaURL, assetName string, allowAnyHost bool) (string, error) {
	shaURL = strings.TrimSpace(shaURL)
	if shaURL == "" {
		return "", bad("la release no incluye SHA256SUMS.txt obligatorio para verificar la integridad")
	}
	if !allowAnyHost && !isAllowedGitHubDownloadURL(shaURL) {
		return "", bad("URL de SHA256SUMS.txt no autorizada")
	}
	cli := newGitHubHTTPClient(15*time.Second, allowAnyHost)
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, shaURL, nil)
	if err != nil {
		return "", fmt.Errorf("error preparando descarga de SHA256SUMS.txt: %w", err)
	}
	req.Header.Set("User-Agent", "JecoNAS/"+Version)
	resp, err := cli.Do(req)
	if err != nil {
		return "", fmt.Errorf("error descargando SHA256SUMS.txt: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", bad("SHA256SUMS.txt devolvió HTTP %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return "", fmt.Errorf("error leyendo SHA256SUMS.txt: %w", err)
	}
	h := parseSHA256Sums(string(b), assetName)
	if h == "" {
		return "", bad("SHA256SUMS.txt no contiene firma para %s", assetName)
	}
	return h, nil
}

func postFWOnlineDownload(r *http.Request) (any, error) {
	aptMu.Lock()
	aptBusy := aptState.Running
	aptMu.Unlock()
	if aptBusy {
		return nil, apiErr{409, "hay una operación de apt en curso"}
	}
	if !fwMu.TryLock() {
		return nil, apiErr{409, "hay otra operación de firmware en curso"}
	}
	defer fwMu.Unlock()

	fwOnlineMu.Lock()
	rel := cloneOnlineRel(fwOnlineLast)
	fwOnlineMu.Unlock()

	if rel == nil || rel.assetURL == "" {
		fresh, err := fetchGitHubLatestRelease(githubLatestReleaseURL, false)
		if err != nil {
			return nil, err
		}
		fwOnlineMu.Lock()
		fwOnlineLast = cloneOnlineRel(fresh)
		fwOnlineMu.Unlock()
		rel = fresh
	}
	if rel.AssetName == "" || rel.assetURL == "" {
		return nil, bad("la release %s en GitHub no incluye el paquete compatible para esta plataforma", rel.Tag)
	}
	if !isAllowedGitHubDownloadURL(rel.assetURL) {
		return nil, bad("URL de descarga de GitHub no autorizada: %s", rel.assetURL)
	}
	if rel.sha256URL == "" || !isAllowedGitHubDownloadURL(rel.sha256URL) {
		return nil, bad("SHA256SUMS.txt ausente o URL no autorizada")
	}

	const taskOp = "/api/firmware/online/download"
	setTaskProgress(taskOp, 5, "Consultando firmas SHA-256 en GitHub...")
	defer clearTaskProgress(taskOp)

	lcdFlashMessage("FW Online", "Descargando...", 10*time.Minute)
	fwOK := false
	defer func() {
		if !fwOK {
			lcdFlashMessage("FW Online ERROR", "Fallo descarga", 15*time.Second)
		}
	}()

	expSHA, shaErr := downloadGitHubSHA256(rel.sha256URL, rel.AssetName, false)
	if shaErr != nil {
		return nil, shaErr
	}

	cli := newGitHubHTTPClient(10*time.Minute, false)
	httpReq, err := http.NewRequestWithContext(context.Background(), http.MethodGet, rel.assetURL, nil)
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("User-Agent", "JecoNAS/"+Version)
	resp, err := cli.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("error descargando %s desde GitHub: %w", rel.AssetName, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("GitHub devolvió HTTP %d al descargar %s", resp.StatusCode, rel.AssetName)
	}

	clearStagedFWLocked()
	dest, err := os.CreateTemp(dataDir, ".fw-online-*.tmp")
	if err != nil {
		return nil, fmt.Errorf("error creando archivo temporal: %w", err)
	}
	tmpPath := dest.Name()
	_ = dest.Chmod(0o600)
	cleanupTmp := func() {
		dest.Close()
		os.Remove(tmpPath)
	}

	maxSize := int64(128 << 20)
	if platformName() != "rn104" {
		maxSize = int64(64 << 20)
	}
	totalLen := resp.ContentLength
	if totalLen <= 0 && rel.AssetSize > 0 {
		totalLen = rel.AssetSize
	}

	h := sha256.New()
	pr := &progReader{
		r:       io.LimitReader(resp.Body, maxSize+1),
		total:   totalLen,
		op:      taskOp,
		start:   10,
		end:     78,
		stage:   "Descargando " + rel.AssetName + "...",
		lastPct: -1,
	}
	written, err := io.Copy(io.MultiWriter(dest, h), pr)
	if err != nil {
		cleanupTmp()
		return nil, fmt.Errorf("error descargando firmware: %w", err)
	}
	if written > maxSize {
		cleanupTmp()
		return nil, bad("el archivo descargado excede el tamaño máximo permitido")
	}
	if err := dest.Sync(); err != nil {
		cleanupTmp()
		return nil, fmt.Errorf("error sincronizando archivo temporal: %w", err)
	}
	if err := dest.Close(); err != nil {
		os.Remove(tmpPath)
		return nil, fmt.Errorf("error cerrando archivo temporal: %w", err)
	}

	setTaskProgress(taskOp, 82, "Verificando firma SHA-256...")
	gotSHA := hex.EncodeToString(h.Sum(nil))
	if expSHA == "" || !strings.EqualFold(gotSHA, expSHA) {
		os.Remove(tmpPath)
		return nil, bad("SHA-256 descargado no coincide con SHA256SUMS.txt (%s != %s)", gotSHA, expSHA)
	}

	setTaskProgress(taskOp, 88, "Validando imagen de firmware...")
	var staged *FWStagedInfo
	if platformName() != "rn104" {
		man, files, verr := verifyPCUpdateArchive(tmpPath, "")
		if verr != nil {
			os.Remove(tmpPath)
			return nil, verr
		}
		destTGZ := filepath.Join(dataDir, "staged_update.tar.gz")
		if err := os.Rename(tmpPath, destTGZ); err != nil {
			os.Remove(tmpPath)
			return nil, fmt.Errorf("error guardando paquete staged: %w", err)
		}
		staged = &FWStagedInfo{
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
	} else {
		st, _, verr := validateAndStageRN104Image(tmpPath)
		if verr != nil {
			os.Remove(tmpPath)
			return nil, verr
		}
		staged = st
	}

	fwStaged = staged
	fwOK = true
	lcdFlashMessage("FW "+staged.Header.Version, "Listo instalar", 20*time.Second)
	setTaskProgress(taskOp, 100, "Firmware descargado y validado")
	logCmd(fmt.Sprintf("Firmware %s descargado y validado desde GitHub (sha256Verified=%v)", rel.AssetName, expSHA != ""))

	return H{
		"ok":             true,
		"filename":       rel.AssetName,
		"staged":         fwStaged,
		"sha256":         gotSHA,
		"sha256Verified": expSHA != "",
	}, nil
}
