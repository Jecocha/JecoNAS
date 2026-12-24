package main

import (
	"bytes"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	devLogMaxEntries    = 2000
	devLogMaxBytes      = 1 << 20
	devLogKeepTailBytes = 512 << 10
	devLogMaxClientEvs  = 100
	devLogMaxPullEvs    = 500
)

type devModeConf struct {
	Enabled   bool   `json:"enabled"`
	StartedAt string `json:"startedAt,omitempty"`
}

type devEntry struct {
	Seq    uint64 `json:"seq"`
	TS     string `json:"ts"`
	Src    string `json:"src"`
	Level  string `json:"level"`
	Cat    string `json:"cat"`
	Msg    string `json:"msg"`
	Detail string `json:"detail,omitempty"`
}

var devEnabled atomic.Bool

var devLog = struct {
	sync.Mutex
	conf     devModeConf
	seq      uint64
	entries  []devEntry
	filePath string
}{}

var (
	reDevJSONSecret   = regexp.MustCompile(`(?i)"(password|passwd|pass|pwd|token|tokenjson|secret|secretkey|cryptpass|cryptsalt|totp|recoverycodes|webhook|webhooksecret|webhookurl|priv|privatekey|psk|cookie|authorization|jnsid|smbpass|old|new|clientsecret|apikey)"\s*:\s*"(?:[^"\\]|\\.)*"`)
	reDevKVSecret     = regexp.MustCompile(`(?i)\b(password|passwd|pass|pwd|token|secret|totp|webhook|webhooksecret|psk|cookie|authorization|jnsid|smbpass)\s*([=:])\s*([^\s,&;"]+)`)
	reDevBearerSecret = regexp.MustCompile(`(?i)\bBearer\s+[A-Za-z0-9\-._~+/]+=*`)
	reDevTelegramBot  = regexp.MustCompile(`(?i)/bot[0-9]+:[A-Za-z0-9_-]+`)
	reDevPassPrefix   = regexp.MustCompile(`(?i)\bpass:[^\s"']+`)
	reDevSafeHost     = regexp.MustCompile(`[^a-zA-Z0-9._-]+`)
)

func devLogFilePathLocked() string {
	if devLog.filePath != "" {
		return devLog.filePath
	}
	if dataDir != "" {
		devLog.filePath = filepath.Join(dataDir, "dev-debug.log")
	}
	return devLog.filePath
}

func devLogEnabled() bool {
	return devEnabled.Load()
}

func devLogInit() {
	var conf devModeConf
	_ = loadJSON("devmode.json", &conf)
	devLog.Lock()
	devLog.conf = conf
	devLog.filePath = filepath.Join(dataDir, "dev-debug.log")
	devEnabled.Store(conf.Enabled)
	devLog.Unlock()
	if conf.Enabled {
		devLogAdd("SRV", "INFO", "SYSTEM", "Panel iniciado con Modo Desarrollo activo", fullVersion()+" ("+platformName()+"/"+runtime.GOARCH+")")
	}
}

// redactSecrets enmascara tokens/secretos en mensajes de error o URLs persistidas.
func redactSecrets(s string) string {
	if s == "" {
		return ""
	}
	s = reDevJSONSecret.ReplaceAllString(s, `"$1":"[REDACTED]"`)
	s = reDevBearerSecret.ReplaceAllString(s, "Bearer [REDACTED]")
	s = reDevTelegramBot.ReplaceAllString(s, "/bot[REDACTED]")
	s = reDevKVSecret.ReplaceAllString(s, `$1$2[REDACTED]`)
	s = reDevPassPrefix.ReplaceAllString(s, "pass:[REDACTED]")
	return s
}

func sanitizeDevText(s string) string {
	if s == "" {
		return ""
	}
	s = strings.NewReplacer("\r\n", " ", "\r", " ", "\n", " ", "\t", " ").Replace(s)
	s = redactSecrets(s)
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) > 600 {
		s = string(r[:597]) + "..."
	}
	return s
}

func sanitizeCmdForDevLog(name string, args []string) string {
	base := filepath.Base(name)
	if base == "chpasswd" || base == "smbpasswd" {
		return base + " [ARGS REDACTED]"
	}
	out := make([]string, 0, len(args)+1)
	out = append(out, base)
	maskNext := false
	for _, a := range args {
		if maskNext {
			out = append(out, "[REDACTED]")
			maskNext = false
			continue
		}
		al := strings.ToLower(a)
		switch al {
		case "-p", "-w", "--password", "--passin", "--passout", "--psk", "--token", "--secret", "preshared-key", "private-key":
			out = append(out, a)
			maskNext = true
			continue
		}
		if eq := strings.IndexByte(a, '='); eq > 0 {
			lhs := strings.ToLower(a[:eq])
			if strings.Contains(lhs, "pass") || strings.Contains(lhs, "pwd") || strings.Contains(lhs, "token") ||
				strings.Contains(lhs, "secret") || strings.Contains(lhs, "psk") || strings.Contains(lhs, "key") ||
				strings.Contains(lhs, "webhook") || strings.Contains(lhs, "auth") {
				out = append(out, a[:eq+1]+"[REDACTED]")
				continue
			}
		}
		out = append(out, sanitizeDevText(a))
	}
	joined := strings.Join(out, " ")
	r := []rune(joined)
	if len(r) > 400 {
		joined = string(r[:397]) + "..."
	}
	return joined
}

func normDevSrc(src string) string {
	if strings.EqualFold(src, "CLI") {
		return "CLI"
	}
	return "SRV"
}

func normDevLevel(level string) string {
	switch strings.ToUpper(strings.TrimSpace(level)) {
	case "ERROR", "ERR":
		return "ERROR"
	case "WARN", "WARNING":
		return "WARN"
	default:
		return "INFO"
	}
}

func normDevCat(cat string) string {
	c := strings.ToUpper(strings.TrimSpace(cat))
	c = strings.Map(func(r rune) rune {
		if (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-' {
			return r
		}
		return -1
	}, c)
	if c == "" {
		return "APP"
	}
	if len(c) > 16 {
		c = c[:16]
	}
	return c
}

func devLogFormatLine(e devEntry) string {
	base := fmt.Sprintf("%s [%s/%s] [%s] %s", e.TS, e.Src, e.Cat, e.Level, e.Msg)
	if e.Detail != "" {
		return base + " | " + e.Detail
	}
	return base
}

func devLogAppendFileLocked(line string) {
	fp := devLogFilePathLocked()
	if fp == "" {
		return
	}
	_ = os.MkdirAll(filepath.Dir(fp), 0o700)
	b := []byte(line + "\n")
	if fi, err := os.Stat(fp); err == nil && fi.Size()+int64(len(b)) > devLogMaxBytes {
		if data, rerr := os.ReadFile(fp); rerr == nil && len(data) > devLogKeepTailBytes {
			tail := data[len(data)-devLogKeepTailBytes:]
			if nl := bytes.IndexByte(tail, '\n'); nl >= 0 && nl+1 < len(tail) {
				tail = tail[nl+1:]
			}
			_ = os.WriteFile(fp, tail, 0o600)
		} else {
			_ = os.WriteFile(fp, nil, 0o600)
		}
	}
	f, err := os.OpenFile(fp, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	_, _ = f.Write(b)
	_ = f.Close()
}

func devLogAdd(src, level, cat, msg, detail string) {
	if !devEnabled.Load() {
		return
	}
	devLogAddForced(src, level, cat, msg, detail)
}

func devLogAddForced(src, level, cat, msg, detail string) {
	e := devEntry{
		TS:     time.Now().Format("2006-01-02 15:04:05.000"),
		Src:    normDevSrc(src),
		Level:  normDevLevel(level),
		Cat:    normDevCat(cat),
		Msg:    sanitizeDevText(msg),
		Detail: sanitizeDevText(detail),
	}
	devLog.Lock()
	devLog.seq++
	e.Seq = devLog.seq
	devLog.entries = append(devLog.entries, e)
	if len(devLog.entries) > devLogMaxEntries {
		devLog.entries = devLog.entries[len(devLog.entries)-devLogMaxEntries:]
	}
	devLogAppendFileLocked(devLogFormatLine(e))
	devLog.Unlock()
}

func devLogStatusLocked() H {
	var fsize int64
	if fp := devLogFilePathLocked(); fp != "" {
		if fi, err := os.Stat(fp); err == nil {
			fsize = fi.Size()
		}
	}
	return H{
		"enabled":     devLog.conf.Enabled,
		"startedAt":   devLog.conf.StartedAt,
		"seq":         devLog.seq,
		"count":       len(devLog.entries),
		"fileSize":    fsize,
		"version":     Version,
		"fullVersion": fullVersion(),
		"hostname":    getHostname(),
		"platform":    platformName(),
		"arch":        runtime.GOARCH,
	}
}

func getDevLogStatus(r *http.Request) (any, error) {
	devLog.Lock()
	defer devLog.Unlock()
	return devLogStatusLocked(), nil
}

func postDevLogToggle(r *http.Request) (any, error) {
	var req struct {
		Enabled bool `json:"enabled"`
		Clear   bool `json:"clear"`
	}
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}

	devLog.Lock()
	if req.Clear {
		devLog.entries = nil
		if fp := devLogFilePathLocked(); fp != "" {
			_ = os.WriteFile(fp, nil, 0o600)
		}
	}
	next := devLog.conf
	next.Enabled = req.Enabled
	if req.Enabled {
		next.StartedAt = time.Now().Format(time.RFC3339)
	}
	if err := saveJSON("devmode.json", next); err != nil {
		devLog.Unlock()
		return nil, err
	}
	devLog.conf = next
	devLog.Unlock()

	if req.Enabled {
		devEnabled.Store(true)
		devLogAddForced("SRV", "INFO", "SYSTEM", "=== MODO DESARROLLO ACTIVADO ===", fullVersion()+" | "+platformName()+"/"+runtime.GOARCH+" | host="+getHostname())
	} else {
		devLogAddForced("SRV", "INFO", "SYSTEM", "=== MODO DESARROLLO DESACTIVADO ===", "")
		devEnabled.Store(false)
	}

	devLog.Lock()
	defer devLog.Unlock()
	return devLogStatusLocked(), nil
}

func getDevLogPull(r *http.Request) (any, error) {
	since, _ := strconv.ParseUint(r.URL.Query().Get("since"), 10, 64)
	srcFilter := strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("src")))

	devLog.Lock()
	defer devLog.Unlock()
	out := make([]devEntry, 0, 64)
	for _, e := range devLog.entries {
		if e.Seq <= since {
			continue
		}
		if srcFilter != "" && e.Src != srcFilter {
			continue
		}
		out = append(out, e)
		if len(out) >= devLogMaxPullEvs {
			break
		}
	}
	return H{
		"enabled": devLog.conf.Enabled,
		"seq":     devLog.seq,
		"entries": out,
	}, nil
}

func postDevLogClient(r *http.Request) (any, error) {
	if !devLogEnabled() {
		return H{"ok": true, "ignored": true}, nil
	}
	var req struct {
		Events []struct {
			TS     string `json:"ts"`
			Level  string `json:"level"`
			Cat    string `json:"cat"`
			Msg    string `json:"msg"`
			Detail string `json:"detail"`
		} `json:"events"`
	}
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	limit := len(req.Events)
	if limit > devLogMaxClientEvs {
		limit = devLogMaxClientEvs
	}
	for i := 0; i < limit; i++ {
		ev := req.Events[i]
		msg := strings.TrimSpace(ev.Msg)
		if msg == "" {
			continue
		}
		devLogAdd("CLI", ev.Level, ev.Cat, msg, ev.Detail)
	}
	devLog.Lock()
	seq := devLog.seq
	devLog.Unlock()
	return H{"ok": true, "seq": seq}, nil
}

func postDevLogClear(r *http.Request) (any, error) {
	devLog.Lock()
	devLog.entries = nil
	if fp := devLogFilePathLocked(); fp != "" {
		_ = os.WriteFile(fp, nil, 0o600)
	}
	devLog.Unlock()
	if devLogEnabled() {
		devLogAddForced("SRV", "INFO", "SYSTEM", "Log limpiado por el usuario", "")
	}
	return H{"ok": true}, nil
}

func handleDevLogDownload(w http.ResponseWriter, r *http.Request) {
	host := reDevSafeHost.ReplaceAllString(getHostname(), "_")
	host = strings.Trim(host, "_")
	if host == "" {
		host = "jeconas"
	}
	fname := fmt.Sprintf("jeconas-dev-%s-%s.log", host, time.Now().Format("20060102-150405"))

	devLog.Lock()
	enabled := devLog.conf.Enabled
	started := devLog.conf.StartedAt
	snapshot := append([]devEntry(nil), devLog.entries...)
	devLog.Unlock()

	var b strings.Builder
	b.WriteString("================================================================================\n")
	b.WriteString("JecoNAS OS - Registro de Modo Desarrollo\n")
	b.WriteString("Generado: " + time.Now().Format(time.RFC3339) + "\n")
	b.WriteString(fmt.Sprintf("Version: %s | Plataforma: %s/%s | Hostname: %s | Mock: %v\n",
		fullVersion(), platformName(), runtime.GOARCH, getHostname(), mock))
	b.WriteString(fmt.Sprintf("Modo Desarrollo: %v | Inicio: %s | Entradas: %d\n",
		enabled, started, len(snapshot)))
	if !mock {
		if kv := strings.TrimSpace(readFileTrim("/proc/version")); kv != "" {
			b.WriteString("Kernel: " + kv + "\n")
		}
		if up := strings.TrimSpace(readFileTrim("/proc/uptime")); up != "" {
			b.WriteString("Uptime (/proc/uptime): " + up + "\n")
		}
		if md := strings.TrimSpace(readSys("/proc/mdstat")); md != "" {
			b.WriteString("--- /proc/mdstat ---\n" + md + "\n")
		}
		if dfOut, err := run("df", "-h", "-P"); err == nil && strings.TrimSpace(dfOut) != "" {
			b.WriteString("--- df -h -P ---\n" + strings.TrimSpace(dfOut) + "\n")
		}
	}
	b.WriteString("================================================================================\n")
	for _, e := range snapshot {
		b.WriteString(devLogFormatLine(e) + "\n")
	}

	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, fname))
	_, _ = w.Write([]byte(b.String()))
}
