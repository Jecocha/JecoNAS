package main

// Alertas por correo electrónico (SMTP con STARTTLS / TLS) y gestión gráfica de SAI/UPS (NUT).

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/smtp"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ---------------------------------------------------------------- ALERTAS SMTP

type AlertConfig struct {
	Enabled       bool   `json:"enabled"`
	Host          string `json:"host"`
	Port          int    `json:"port"`
	Security      string `json:"security"` // starttls | tls | none
	User          string `json:"user"`
	Password      string `json:"password"`
	From          string `json:"from"`
	To            string `json:"to"`
	OnSmart       bool   `json:"onSmart"`
	OnRaid        bool   `json:"onRaid"`
	OnUPS         bool   `json:"onUps"`
	MaxTempC       int    `json:"maxTempC"`
	TgEnabled      bool   `json:"tgEnabled"`
	TgBotToken     string `json:"tgBotToken"`
	TgChatID       string `json:"tgChatId"`
	DiscordEnabled bool   `json:"discordEnabled"`
	DiscordWebhook string `json:"discordWebhook"`
	NtfyEnabled    bool   `json:"ntfyEnabled"`
	NtfyURL        string `json:"ntfyUrl"`
	WebhookEnabled bool   `json:"webhookEnabled"`
	WebhookURL     string `json:"webhookUrl"`
	WebhookSecret  string `json:"webhookSecret"`
	LastAlertTime  string `json:"lastAlertTime,omitempty"`
	LastAlertMsg   string `json:"lastAlertMsg,omitempty"`
}

var (
	alertMu       sync.Mutex
	alertCfgMu    sync.Mutex
	alertCooldown = map[string]time.Time{}
)

// plainAuthUnencrypted permite AUTH PLAIN cuando el usuario elige explícitamente
// seguridad "none" (p.ej. relay SMTP local en LAN sin TLS).
type plainAuthUnencrypted struct{ user, pass string }

func (a plainAuthUnencrypted) Start(s *smtp.ServerInfo) (string, []byte, error) {
	return "PLAIN", []byte("\x00" + a.user + "\x00" + a.pass), nil
}
func (a plainAuthUnencrypted) Next(fromServer []byte, more bool) ([]byte, error) {
	if more {
		return nil, fmt.Errorf("respuesta SMTP inesperada: %s", string(fromServer))
	}
	return nil, nil
}

func hasCRLF(s string) bool {
	return strings.ContainsAny(s, "\r\n")
}

func extractBareEmail(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.Index(s, "<"); i >= 0 {
		if j := strings.Index(s[i+1:], ">"); j >= 0 {
			return strings.TrimSpace(s[i+1 : i+1+j])
		}
	}
	return s
}

func loadAlertConfigLocked() AlertConfig {
	var c AlertConfig
	if err := loadJSON("alerts.json", &c); err != nil {
		c = AlertConfig{
			Port:     587,
			Security: "starttls",
			OnSmart:  true,
			OnRaid:   true,
			OnUPS:    true,
			MaxTempC: 55,
		}
	}
	if c.Port == 0 {
		c.Port = 587
	}
	if c.Security == "" {
		c.Security = "starttls"
	}
	if c.MaxTempC == 0 {
		c.MaxTempC = 55
	}
	return c
}

func loadAlertConfig() AlertConfig {
	alertCfgMu.Lock()
	defer alertCfgMu.Unlock()
	return loadAlertConfigLocked()
}

func getAlerts(r *http.Request) (any, error) {
	c := loadAlertConfig()
	hasPass := c.Password != ""
	hasTg := c.TgBotToken != ""
	hasDisc := c.DiscordWebhook != ""
	hasWhSec := c.WebhookSecret != ""
	c.Password = ""
	c.TgBotToken = ""
	c.DiscordWebhook = ""
	c.WebhookSecret = ""
	return H{"config": c, "hasPassword": hasPass, "hasTgToken": hasTg, "hasDiscordWebhook": hasDisc, "hasWebhookSecret": hasWhSec}, nil
}

func validateAndPrepareAlertConfigLocked(req AlertConfig) (AlertConfig, error) {
	req.Host = strings.TrimSpace(req.Host)
	req.User = strings.TrimSpace(req.User)
	req.From = strings.TrimSpace(req.From)
	req.To = strings.TrimSpace(req.To)
	cur := loadAlertConfigLocked()
	targetChanged := (req.Host != cur.Host) || (req.Port != cur.Port) || (req.Security != cur.Security) || (req.User != cur.User)
	if req.Password == "" {
		if targetChanged && cur.Password != "" {
			if req.User != "" {
				return req, bad("Has cambiado el servidor, puerto, seguridad o usuario SMTP; introduce la contraseña de nuevo")
			}
		} else {
			req.Password = cur.Password
		}
	}
	req.LastAlertTime = cur.LastAlertTime
	req.LastAlertMsg = cur.LastAlertMsg
	if req.Port == 0 {
		req.Port = 587
	}
	if req.Port < 1 || req.Port > 65535 {
		return req, bad("puerto SMTP inválido")
	}
	if req.Security == "" {
		req.Security = "starttls"
	}
	if req.Security != "starttls" && req.Security != "tls" && req.Security != "none" {
		return req, bad("seguridad SMTP inválida")
	}
	if req.MaxTempC == 0 {
		req.MaxTempC = 55
	}
	if req.MaxTempC < 30 || req.MaxTempC > 95 {
		return req, bad("temperatura máxima fuera de rango (30-95 °C)")
	}
	if hasCRLF(req.Host) || hasCRLF(req.From) || hasCRLF(req.To) || hasCRLF(req.User) {
		return req, bad("caracteres inválidos en los campos SMTP")
	}
	req.TgBotToken = strings.TrimSpace(req.TgBotToken)
	req.TgChatID = strings.TrimSpace(req.TgChatID)
	req.DiscordWebhook = strings.TrimSpace(req.DiscordWebhook)
	req.NtfyURL = strings.TrimSpace(req.NtfyURL)
	req.WebhookURL = strings.TrimSpace(req.WebhookURL)
	req.WebhookSecret = strings.TrimSpace(req.WebhookSecret)
	if req.TgBotToken == "" {
		req.TgBotToken = cur.TgBotToken
	}
	if req.DiscordWebhook == "" {
		req.DiscordWebhook = cur.DiscordWebhook
	}
	if req.WebhookSecret == "" {
		if req.WebhookURL == cur.WebhookURL {
			req.WebhookSecret = cur.WebhookSecret
		}
	}
	if req.TgEnabled && (req.TgBotToken == "" || req.TgChatID == "") {
		return req, bad("para Telegram indica Bot Token y Chat ID")
	}
	if req.DiscordEnabled {
		if err := validateWebhookURL(req.DiscordWebhook, true); err != nil {
			return req, err
		}
	}
	if req.NtfyEnabled {
		if err := validateWebhookURL(req.NtfyURL, false); err != nil {
			return req, err
		}
	}
	if req.WebhookEnabled {
		if err := validateWebhookURL(req.WebhookURL, false); err != nil {
			return req, err
		}
	}
	if req.Enabled && (req.Host == "" || req.To == "") && !req.TgEnabled && !req.DiscordEnabled && !req.NtfyEnabled && !req.WebhookEnabled {
		return req, bad("configura al menos un canal (SMTP, Telegram, Discord, ntfy o Webhook)")
	}
	return req, nil
}

func validateAndPrepareAlertConfig(req AlertConfig) (AlertConfig, error) {
	alertCfgMu.Lock()
	defer alertCfgMu.Unlock()
	return validateAndPrepareAlertConfigLocked(req)
}

func saveAlertConfigInternal(cfg AlertConfig) error {
	alertCfgMu.Lock()
	defer alertCfgMu.Unlock()
	return saveJSON("alerts.json", cfg)
}

func recordAlertLastStatus(msg string) string {
	cleanMsg := redactSecrets(msg)
	nowStr := time.Now().Format("2006-01-02 15:04:05")
	alertCfgMu.Lock()
	cur := loadAlertConfigLocked()
	cur.LastAlertTime = nowStr
	cur.LastAlertMsg = cleanMsg
	_ = saveJSON("alerts.json", cur)
	alertCfgMu.Unlock()
	return cleanMsg
}

func postAlerts(r *http.Request) (any, error) {
	var req AlertConfig
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	alertCfgMu.Lock()
	defer alertCfgMu.Unlock()
	cfg, err := validateAndPrepareAlertConfigLocked(req)
	if err != nil {
		return nil, err
	}
	if err := saveJSON("alerts.json", cfg); err != nil {
		return nil, err
	}
	return H{"ok": true}, nil
}

func sendSMTP(c AlertConfig, subject, body string) error {
	if c.Host == "" || c.To == "" {
		return bad("configuración SMTP incompleta (indica servidor SMTP y destinatario)")
	}
	if c.Security != "starttls" && c.Security != "tls" && c.Security != "none" {
		return bad("seguridad SMTP inválida")
	}
	if hasCRLF(c.Host) || hasCRLF(c.From) || hasCRLF(c.To) || hasCRLF(c.User) || hasCRLF(subject) {
		return bad("cabeceras SMTP inválidas")
	}
	if c.Port < 1 || c.Port > 65535 {
		return bad("puerto SMTP inválido")
	}
	if mock {
		logCmd(fmt.Sprintf("SMTP [simulado] -> %s (%s:%d/%s): %s", c.To, c.Host, c.Port, c.Security, subject))
		return nil
	}
	from := extractBareEmail(c.From)
	if from == "" {
		from = extractBareEmail(c.User)
	}
	if from == "" {
		from = "jeconas@" + getHostname()
	}
	addr := net.JoinHostPort(c.Host, strconv.Itoa(c.Port))
	hn := strings.NewReplacer("\r", "", "\n", "").Replace(getHostname())
	msg := fmt.Sprintf("From: JecoNAS <%s>\r\nTo: %s\r\nSubject: [JecoNAS %s] %s\r\nDate: %s\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=UTF-8\r\n\r\n%s\r\n",
		from, c.To, hn, subject, time.Now().Format(time.RFC1123Z), body)

	var client *smtp.Client
	var err error
	tlsCfg := &tls.Config{ServerName: c.Host, MinVersion: tls.VersionTLS12}
	dialer := &net.Dialer{Timeout: 12 * time.Second}

	if c.Security == "tls" {
		conn, e := tls.DialWithDialer(dialer, "tcp", addr, tlsCfg)
		if e != nil {
			return fmt.Errorf("TLS dial: %w", e)
		}
		_ = conn.SetDeadline(time.Now().Add(30 * time.Second))
		client, err = smtp.NewClient(conn, c.Host)
	} else {
		conn, e := dialer.Dial("tcp", addr)
		if e != nil {
			return fmt.Errorf("SMTP dial: %w", e)
		}
		_ = conn.SetDeadline(time.Now().Add(30 * time.Second))
		client, err = smtp.NewClient(conn, c.Host)
		if err == nil && c.Security == "starttls" {
			if err = client.StartTLS(tlsCfg); err != nil {
				client.Close()
				return fmt.Errorf("STARTTLS: %w", err)
			}
		}
	}
	if err != nil {
		return err
	}
	defer client.Close()

	if c.User != "" {
		var auth smtp.Auth
		if c.Security == "none" {
			auth = plainAuthUnencrypted{user: c.User, pass: c.Password}
		} else {
			auth = smtp.PlainAuth("", c.User, c.Password, c.Host)
		}
		if err = client.Auth(auth); err != nil {
			return fmt.Errorf("autenticación SMTP: %w", err)
		}
	}
	if err = client.Mail(from); err != nil {
		return err
	}
	sentAny := false
	for _, rcpt := range strings.Split(c.To, ",") {
		rcpt = extractBareEmail(rcpt)
		if rcpt != "" {
			if err = client.Rcpt(rcpt); err != nil {
				return err
			}
			sentAny = true
		}
	}
	if !sentAny {
		return bad("destinatario SMTP vacío")
	}
	w, err := client.Data()
	if err != nil {
		return err
	}
	if _, err = w.Write([]byte(msg)); err != nil {
		return err
	}
	if err = w.Close(); err != nil {
		return err
	}
	return client.Quit()
}

func postAlertsTest(r *http.Request) (any, error) {
	saved := loadAlertConfig()
	c := saved

	// Permitir probar los campos del formulario actual aunque aún no se hayan guardado,
	// pero NUNCA reutilizar la contraseña guardada si cambia host/puerto/usuario/seguridad (evita exfiltración)
	var req AlertConfig
	raw, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if len(strings.TrimSpace(string(raw))) > 2 {
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, bad("JSON inválido")
		}
		targetChanged := (req.Host != "" && strings.TrimSpace(req.Host) != saved.Host) ||
			(req.Port > 0 && req.Port != saved.Port) ||
			(req.Security != "" && req.Security != saved.Security) ||
			(req.User != "" && strings.TrimSpace(req.User) != saved.User)
		if req.Host != "" {
			c.Host = strings.TrimSpace(req.Host)
		}
		if req.Port > 0 {
			c.Port = req.Port
		}
		if req.Security != "" {
			c.Security = req.Security
		}
		if req.User != "" {
			c.User = strings.TrimSpace(req.User)
		}
		if req.Password != "" {
			c.Password = req.Password
		} else if targetChanged {
			c.Password = ""
			if saved.Password != "" && c.User != "" {
				return nil, bad("Has cambiado el servidor/puerto/usuario SMTP; introduce de nuevo la contraseña para probar")
			}
		}
		if req.From != "" {
			c.From = strings.TrimSpace(req.From)
		}
		if req.To != "" {
			c.To = strings.TrimSpace(req.To)
		}
	}

	body := fmt.Sprintf("Prueba de notificaciones desde JecoNAS %s (%s).\nFecha: %s\n",
		Version, getHostname(), time.Now().Format("2006-01-02 15:04:05 MST"))
	var sent []string
	var errs []string
	if c.Host != "" && c.To != "" {
		if err := sendSMTP(c, "Prueba de alertas JecoNAS", body); err != nil {
			errs = append(errs, "SMTP: "+err.Error())
		} else {
			sent = append(sent, "SMTP ("+c.To+")")
		}
	}
	if c.TgEnabled || (req.TgBotToken != "" && req.TgChatID != "") {
		tc := c
		if req.TgBotToken != "" {
			tc.TgBotToken = strings.TrimSpace(req.TgBotToken)
		}
		if req.TgChatID != "" {
			tc.TgChatID = strings.TrimSpace(req.TgChatID)
		}
		if err := sendTelegram(tc, "Prueba JecoNAS", body); err != nil {
			errs = append(errs, "Telegram: "+err.Error())
		} else {
			sent = append(sent, "Telegram")
		}
	}
	if c.DiscordEnabled || req.DiscordWebhook != "" {
		dc := c
		if req.DiscordWebhook != "" {
			dc.DiscordWebhook = strings.TrimSpace(req.DiscordWebhook)
		}
		if err := sendDiscord(dc, "Prueba JecoNAS", body); err != nil {
			errs = append(errs, "Discord: "+err.Error())
		} else {
			sent = append(sent, "Discord")
		}
	}
	if c.NtfyEnabled || req.NtfyURL != "" {
		nc := c
		if req.NtfyURL != "" {
			nc.NtfyURL = strings.TrimSpace(req.NtfyURL)
		}
		if err := sendNtfy(nc, "Prueba JecoNAS", body); err != nil {
			errs = append(errs, "ntfy: "+err.Error())
		} else {
			sent = append(sent, "ntfy")
		}
	}
	if c.WebhookEnabled || req.WebhookURL != "" {
		wc := c
		if req.WebhookURL != "" {
			wc.WebhookURL = strings.TrimSpace(req.WebhookURL)
		}
		if req.WebhookSecret != "" {
			wc.WebhookSecret = strings.TrimSpace(req.WebhookSecret)
		} else if req.WebhookURL != "" && strings.TrimSpace(req.WebhookURL) != saved.WebhookURL {
			wc.WebhookSecret = ""
		}
		if err := sendCustomWebhook(wc, "test", "Prueba JecoNAS", body); err != nil {
			errs = append(errs, "Webhook: "+err.Error())
		} else {
			sent = append(sent, "Webhook")
		}
	}
	if len(sent) == 0 {
		if len(errs) > 0 {
			return nil, bad("%s", strings.Join(errs, " | "))
		}
		return nil, bad("configura al menos un canal (SMTP, Telegram, Discord, ntfy o Webhook) antes de probar")
	}
	msg := "Prueba enviada por: " + strings.Join(sent, ", ")
	if len(errs) > 0 {
		msg += " (errores: " + strings.Join(errs, "; ") + ")"
	}
	savedMsg := recordAlertLastStatus(msg)
	return H{"ok": true, "msg": savedMsg}, nil
}

func notifyAlert(key, subject, body string) {
	c := loadAlertConfig()
	if !c.Enabled {
		return
	}
	alertMu.Lock()
	if last, ok := alertCooldown[key]; ok && time.Since(last) < 6*time.Hour {
		alertMu.Unlock()
		return
	}
	alertMu.Unlock()

	sentAny := false
	var errs []string
	if c.Host != "" && c.To != "" {
		if err := sendSMTP(c, subject, body); err == nil {
			sentAny = true
		} else {
			errs = append(errs, "SMTP: "+redactSecrets(err.Error()))
		}
	}
	if c.TgEnabled {
		if err := sendTelegram(c, subject, body); err == nil {
			sentAny = true
		} else {
			errs = append(errs, "Telegram: "+redactSecrets(err.Error()))
		}
	}
	if c.DiscordEnabled {
		if err := sendDiscord(c, subject, body); err == nil {
			sentAny = true
		} else {
			errs = append(errs, "Discord: "+redactSecrets(err.Error()))
		}
	}
	if c.NtfyEnabled {
		if err := sendNtfy(c, subject, body); err == nil {
			sentAny = true
		} else {
			errs = append(errs, "ntfy: "+redactSecrets(err.Error()))
		}
	}
	if c.WebhookEnabled {
		if err := sendCustomWebhook(c, key, subject, body); err == nil {
			sentAny = true
		} else {
			errs = append(errs, "Webhook: "+redactSecrets(err.Error()))
		}
	}
	if sentAny {
		alertMu.Lock()
		alertCooldown[key] = time.Now()
		alertMu.Unlock()
		recordAlertLastStatus(subject)
	} else if len(errs) > 0 {
		logCmd("Alerta '" + key + "' fallida: " + strings.Join(errs, "; "))
		devLogAdd("ALERT", "WARN", "SEND", key+" falló", strings.Join(errs, "; "))
	}
}

// Monitor en segundo plano: vigila SAI/UPS (incluyendo apagado por batería mínima) y alertas SMTP de RAID/SMART.
func alertMonitorLoop() {
	if mock {
		return
	}
	time.Sleep(45 * time.Second)
	tick := 0
	upsLowCount := 0
	for {
		c := loadAlertConfig()

		// 1. Comprobar RAID y SMART cada 5 minutos (cada 10 ticks de 30s) si SMTP está activo
		if c.Enabled && tick%10 == 0 {
			if onRaid := c.OnRaid; onRaid {
				for _, a := range parseMdstat() {
					if strings.Contains(a.Status, "_") {
						notifyAlert("raid-"+a.Name, "ALERTA RAID DEGRADADO: /dev/"+a.Name,
							fmt.Sprintf("El array /dev/%s (%s) está degradado: %s\n", a.Name, a.Level, a.Status))
					}
				}
				if bh := getOSBootHealth(); bh.ESPDual && !bh.ESPSynced {
					notifyAlert("esp-desync", "ALERTA ESP SECUNDARIA DESINCRONIZADA",
						"La partición EFI (ESP) de respaldo en x86-64 no está sincronizada: "+bh.ESPDetail+"\n")
				}
			}
			if c.OnSmart {
				for _, d := range disks() {
					if d.Health == "FAILED" {
						notifyAlert("smart-"+d.Name, "ALERTA FALLO SMART: /dev/"+d.Name,
							fmt.Sprintf("El disco /dev/%s (%s, %s) reporta fallo SMART.\n", d.Name, d.Model, d.Serial))
					}
					if d.Temp > 0 && int(d.Temp) >= c.MaxTempC {
						notifyAlert("temp-"+d.Name, fmt.Sprintf("ALERTA TEMPERATURA: /dev/%s (%.0f °C)", d.Name, d.Temp),
							fmt.Sprintf("La unidad /dev/%s alcanzó %.1f °C (umbral: %d °C).\n", d.Name, d.Temp, c.MaxTempC))
					}
					if !d.Rota && d.SSDLifePct >= 0 && d.SSDLifePct <= 15 {
						notifyAlert("ssd-wear-"+d.Name, fmt.Sprintf("ALERTA DESGASTE SSD: /dev/%s (%d%% vida)", d.Name, d.SSDLifePct),
							fmt.Sprintf("La unidad SSD /dev/%s (%s, %s) reporta %d%% de vida útil restante en SMART.\n", d.Name, d.Model, d.Serial, d.SSDLifePct))
					}
				}
			}
		}

		// 2. Comprobar SAI/UPS cada 30 segundos (independiente de si SMTP está activo)
		uc := loadUPSConfig()
		if uc.Mode != "disabled" {
			st := readUPSStatus()
			onBat := st.Connected && (strings.Contains(st.Status, "OB") || strings.Contains(st.Status, "LB"))
			if onBat {
				if c.Enabled && c.OnUPS {
					notifyAlert("ups-ob", "ALERTA CORTE ELÉCTRICO SAI/UPS ("+st.Status+")",
						fmt.Sprintf("El SAI está funcionando en batería (%d%%, autonomía aprox. %d min).\n", st.BatteryCharge, st.RuntimeSec/60))
				}
				if shouldTriggerUPSShutdown(uc, st) {
					upsLowCount++
					if upsLowCount >= 2 {
						logCmd(fmt.Sprintf("UPS batería baja (%s, %d%% <= %d%%): iniciando apagado seguro", st.Status, st.BatteryCharge, uc.MinBattery))
						lcdFlashMessage("! BATERIA BAJA", fmt.Sprintf("Apagando (%d%%)", st.BatteryCharge), 60*time.Second)
						if c.Enabled && c.OnUPS {
							notifyAlert("ups-shutdown", fmt.Sprintf("APAGADO DE EMERGENCIA SAI (%d%%)", st.BatteryCharge),
								fmt.Sprintf("Batería del SAI al %d%% (umbral mínimo %d%%). Apagando JecoNAS de forma segura.\n", st.BatteryCharge, uc.MinBattery))
						}
						time.Sleep(5 * time.Second)
						_, _ = run("systemctl", "poweroff")
						return
					}
				} else {
					upsLowCount = 0
				}
			} else {
				upsLowCount = 0
			}
		} else {
			upsLowCount = 0
		}

		tick++
		time.Sleep(30 * time.Second)
	}
}

// ---------------------------------------------------------------- SAI / UPS (NUT)

type UPSConfig struct {
	Mode       string `json:"mode"`       // disabled | usb | netclient
	Driver     string `json:"driver"`     // usbhid-ups | blazer_usb | nutdrv_qx | apcsmart
	UPSName    string `json:"upsName"`    // por defecto "ups"
	Port       string `json:"port"`       // "auto" para USB
	Host       string `json:"host"`       // IP servidor NUT en modo netclient
	NetPort    int    `json:"netPort"`    // 3493
	User       string `json:"user"`       // monuser
	Password   string `json:"password"`   // secret
	MinBattery int    `json:"minBattery"` // % batería para apagado automático (ej: 20)
	AutoOff    bool   `json:"autoOff"`
	ExposeLAN  bool   `json:"exposeLan"`
}

type UPSUSBDevice struct {
	VendorID        string `json:"vendorId"`
	ProductID       string `json:"productId"`
	Manufacturer    string `json:"manufacturer"`
	Product         string `json:"product"`
	SuggestedDriver string `json:"suggestedDriver"`
}

var upsMu sync.Mutex

type UPSStatus struct {
	Connected     bool    `json:"connected"`
	Status        string  `json:"status"`        // OL, OB, LB, OL CHRG...
	StatusText    string  `json:"statusText"`
	Model         string  `json:"model"`
	BatteryCharge int     `json:"batteryCharge"` // %
	RuntimeSec    int     `json:"runtimeSec"`
	LoadPct       int     `json:"loadPct"`
	InputVoltage  float64 `json:"inputVoltage"`
	Error         string  `json:"error,omitempty"`
}

var (
	reNutName   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
	reNutPort   = regexp.MustCompile(`^[A-Za-z0-9/][A-Za-z0-9._:/-]{0,63}$`)
	reNutHost   = regexp.MustCompile(`^[A-Za-z0-9\[][A-Za-z0-9._:\[\]-]{0,127}$`)
	reNutSecret = regexp.MustCompile(`^[^\s"'#\\\r\n\[\]]{1,64}$`)
)

func lookupGID(group string) int {
	b, err := os.ReadFile("/etc/group")
	if err != nil {
		return -1
	}
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Split(line, ":")
		if len(f) >= 3 && f[0] == group {
			if gid, err := strconv.Atoi(f[2]); err == nil {
				return gid
			}
		}
	}
	return -1
}

func chownNutFile(fullPath string) {
	if gid := lookupGID("nut"); gid >= 0 {
		_ = os.Chown(fullPath, 0, gid)
	}
	_ = os.Chmod(fullPath, 0o640)
}

func writeNutFile(p, data string) error {
	if err := writeSys(p, data, 0o640); err != nil {
		return err
	}
	if !mock {
		chownNutFile(sysPath(p))
	}
	return nil
}

func loadUPSConfig() UPSConfig {
	var c UPSConfig
	if err := loadJSON("ups.json", &c); err != nil {
		c = UPSConfig{
			Mode:       "disabled",
			Driver:     "usbhid-ups",
			UPSName:    "ups",
			Port:       "auto",
			NetPort:    3493,
			User:       "monuser",
			Password:   "",
			MinBattery: 20,
			AutoOff:    true,
		}
	}
	if c.UPSName == "" {
		c.UPSName = "ups"
	}
	if c.NetPort == 0 {
		c.NetPort = 3493
	}
	if c.MinBattery == 0 {
		c.MinBattery = 20
	}
	return c
}

func shouldTriggerUPSShutdown(uc UPSConfig, st UPSStatus) bool {
	if !uc.AutoOff || !st.Connected {
		return false
	}
	onBat := strings.Contains(st.Status, "OB") || strings.Contains(st.Status, "LB")
	if !onBat {
		return false
	}
	if strings.Contains(st.Status, "LB") {
		return true
	}
	return st.BatteryCharge > 0 && st.BatteryCharge <= uc.MinBattery
}

func upsBinInstalled() bool {
	if mock {
		return true
	}
	st, err := os.Stat(sysPath("/usr/bin/upsc"))
	return err == nil && !st.IsDir()
}

func isUPSLanExposed() bool {
	upsMu.Lock()
	c := loadUPSConfig()
	upsMu.Unlock()
	return c.Mode == "usb" && c.ExposeLAN
}

func upsSuggestedDriverByVendor(vid string) string {
	switch strings.ToLower(strings.TrimSpace(vid)) {
	case "051d", "0463", "0764", "09ae", "050d", "0d9f":
		return "usbhid-ups"
	case "0665", "06da", "0001":
		return "nutdrv_qx"
	case "0f03":
		return "blazer_usb"
	default:
		return ""
	}
}

func detectUSBUPSDevices() []UPSUSBDevice {
	if mock {
		return []UPSUSBDevice{{
			VendorID:        "051d",
			ProductID:       "0002",
			Manufacturer:    "American Power Conversion",
			Product:         "Back-UPS XS 700U",
			SuggestedDriver: "usbhid-ups",
		}}
	}
	paths, _ := filepath.Glob(sysPath("/sys/bus/usb/devices/*/idVendor"))
	sort.Strings(paths)
	var out []UPSUSBDevice
	seen := map[string]bool{}
	for _, p := range paths {
		dir := filepath.Dir(p)
		vid := strings.ToLower(strings.TrimSpace(readFileTrim(p)))
		drv := upsSuggestedDriverByVendor(vid)
		if drv == "" {
			continue
		}
		pid := strings.ToLower(strings.TrimSpace(readFileTrim(filepath.Join(dir, "idProduct"))))
		mfg := strings.TrimSpace(readFileTrim(filepath.Join(dir, "manufacturer")))
		prod := strings.TrimSpace(readFileTrim(filepath.Join(dir, "product")))
		key := vid + ":" + pid + ":" + prod
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, UPSUSBDevice{
			VendorID:        vid,
			ProductID:       pid,
			Manufacturer:    mfg,
			Product:         prod,
			SuggestedDriver: drv,
		})
	}
	return out
}

func postUPSDetect(r *http.Request) (any, error) {
	return H{"devices": detectUSBUPSDevices(), "installed": upsBinInstalled()}, nil
}

func upsPublicView() H {
	c := loadUPSConfig()
	hasPass := c.Password != ""
	c.Password = ""
	return H{"config": c, "hasPassword": hasPass, "installed": upsBinInstalled(), "status": readUPSStatus()}
}

func upsStatusLabel(code string) string {
	switch {
	case strings.Contains(code, "LB"):
		return "BATERÍA BAJA — Apagado inminente"
	case strings.Contains(code, "OB"):
		return "EN BATERÍA (corte eléctrico)"
	case strings.Contains(code, "OL") && strings.Contains(code, "CHRG"):
		return "En línea (cargando)"
	case strings.Contains(code, "OL"):
		return "En línea (OK)"
	default:
		return code
	}
}

func readUPSStatus() UPSStatus {
	c := loadUPSConfig()
	if c.Mode == "disabled" {
		return UPSStatus{Connected: false, Status: "DISABLED", StatusText: "Desactivado"}
	}
	if mock {
		return UPSStatus{
			Connected:     true,
			Status:        "OL",
			StatusText:    "En línea (OK)",
			Model:         "APC Back-UPS XS 700U (simulado)",
			BatteryCharge: 100,
			RuntimeSec:    2520,
			LoadPct:       18,
			InputVoltage:  231.4,
		}
	}
	if !reNutName.MatchString(c.UPSName) {
		return UPSStatus{Connected: false, Status: "ERR", StatusText: "Nombre SAI inválido"}
	}
	target := c.UPSName + "@127.0.0.1"
	if c.Mode == "netclient" && c.Host != "" {
		target = fmt.Sprintf("%s@%s:%d", c.UPSName, c.Host, c.NetPort)
	}
	out, err := run("upsc", "--", target)
	if err != nil {
		return UPSStatus{Connected: false, Status: "ERR", StatusText: "Sin comunicación con el SAI", Error: err.Error()}
	}
	st := UPSStatus{Connected: true}
	for _, l := range strings.Split(out, "\n") {
		p := strings.SplitN(l, ":", 2)
		if len(p) != 2 {
			continue
		}
		k, v := strings.TrimSpace(p[0]), strings.TrimSpace(p[1])
		switch k {
		case "ups.status":
			st.Status = v
			st.StatusText = upsStatusLabel(v)
		case "ups.model", "device.model":
			if st.Model == "" {
				st.Model = v
			}
		case "battery.charge":
			f, _ := strconv.ParseFloat(v, 64)
			st.BatteryCharge = int(f)
		case "battery.runtime":
			f, _ := strconv.ParseFloat(v, 64)
			st.RuntimeSec = int(f)
		case "ups.load":
			f, _ := strconv.ParseFloat(v, 64)
			st.LoadPct = int(f)
		case "input.voltage":
			st.InputVoltage, _ = strconv.ParseFloat(v, 64)
		}
	}
	return st
}

func getUPS(r *http.Request) (any, error) {
	return upsPublicView(), nil
}

func applyUPSConfigLocked(req UPSConfig) error {
	upsMu.Lock()
	defer upsMu.Unlock()
	cur := loadUPSConfig()
	targetChanged := (req.Mode != cur.Mode) || (req.Host != cur.Host) || (req.NetPort != 0 && req.NetPort != cur.NetPort) || (req.User != "" && req.User != cur.User)
	if req.Password == "" && !targetChanged {
		req.Password = cur.Password
	}
	validModes := map[string]bool{"disabled": true, "usb": true, "netclient": true}
	if !validModes[req.Mode] {
		return bad("modo SAI inválido")
	}
	if req.UPSName == "" {
		req.UPSName = "ups"
	}
	if req.Driver == "" {
		req.Driver = "usbhid-ups"
	}
	if req.Port == "" {
		req.Port = "auto"
	}
	if req.NetPort == 0 {
		req.NetPort = 3493
	}
	if req.User == "" {
		req.User = "monuser"
	}
	if req.Password == "" {
		req.Password = "nut-" + newID() + newID()
	}
	if req.MinBattery < 5 || req.MinBattery > 90 {
		return bad("batería mínima fuera de rango (5-90%%)")
	}
	if req.NetPort < 1 || req.NetPort > 65535 {
		return bad("puerto NUT inválido")
	}
	validDrivers := map[string]bool{"usbhid-ups": true, "nutdrv_qx": true, "blazer_usb": true, "apcsmart": true}
	if !validDrivers[req.Driver] {
		return bad("driver NUT no soportado")
	}
	if !reNutName.MatchString(req.UPSName) || !reNutPort.MatchString(req.Port) || !reNutName.MatchString(req.User) || !reNutSecret.MatchString(req.Password) {
		return bad("caracteres inválidos en los parámetros del SAI (sin espacios ni saltos de línea)")
	}
	if req.Mode == "netclient" {
		if req.Host == "" || !reNutHost.MatchString(req.Host) {
			return bad("indica una IP o hostname válido para el servidor NUT remoto")
		}
	}
	if err := saveJSON("ups.json", req); err != nil {
		return err
	}

	// Generar ficheros de configuración de NUT 2.8.1 (/etc/nut/*) con propietario root:nut (0640)
	switch req.Mode {
	case "disabled":
		_ = writeNutFile("/etc/nut/nut.conf", "MODE=none\n")
		if !mock {
			_, _ = run("systemctl", "disable", "--now", "nut.target", "nut-server", "nut-monitor",
				"nut-driver.target", "nut-driver-enumerator.service", "nut-driver-enumerator.path")
			_, _ = run("upsdrvctl", "stop")
		}
	case "usb":
		_ = writeNutFile("/etc/nut/nut.conf", "MODE=standalone\n")
		upsConf := fmt.Sprintf("[%s]\n\tdriver = %s\n\tport = %s\n\tdesc = \"JecoNAS Local USB UPS\"\n", req.UPSName, req.Driver, req.Port)
		_ = writeNutFile("/etc/nut/ups.conf", upsConf)
		listenAddr := "127.0.0.1"
		if req.ExposeLAN {
			listenAddr = "0.0.0.0"
		}
		_ = writeNutFile("/etc/nut/upsd.conf", fmt.Sprintf("LISTEN %s 3493\n", listenAddr))
		usersConf := fmt.Sprintf("[%s]\n\tpassword = %s\n\tupsmon primary\n", req.User, req.Password)
		_ = writeNutFile("/etc/nut/upsd.users", usersConf)
		shut := "/sbin/shutdown -h +0"
		if !req.AutoOff {
			shut = "/bin/true"
		}
		monConf := fmt.Sprintf("MONITOR %s@127.0.0.1 1 %s %s primary\nSHUTDOWNCMD \"%s\"\nPOLLFREQ 5\n", req.UPSName, req.User, req.Password, shut)
		_ = writeNutFile("/etc/nut/upsmon.conf", monConf)
		if !mock {
			_, _ = run("systemctl", "unmask", "nut-server", "nut-driver.target", "nut-driver-enumerator.service", "nut-driver-enumerator.path")
			_, _ = run("/usr/libexec/nut-driver-enumerator.sh", "--reconfigure")
			_, _ = run("systemctl", "enable", "nut.target", "nut-driver-enumerator.service", "nut-driver-enumerator.path", "nut-server", "nut-monitor")
			_, _ = run("systemctl", "restart", "nut-driver.target")
			_, _ = run("systemctl", "restart", "nut-server", "nut-monitor")
			time.Sleep(1500 * time.Millisecond)
		}
	case "netclient":
		_ = writeNutFile("/etc/nut/nut.conf", "MODE=netclient\n")
		shut := "/sbin/shutdown -h +0"
		if !req.AutoOff {
			shut = "/bin/true"
		}
		monConf := fmt.Sprintf("MONITOR %s@%s:%d 1 %s %s secondary\nSHUTDOWNCMD \"%s\"\nPOLLFREQ 5\n",
			req.UPSName, req.Host, req.NetPort, req.User, req.Password, shut)
		_ = writeNutFile("/etc/nut/upsmon.conf", monConf)
		if !mock {
			_, _ = run("systemctl", "disable", "--now", "nut-server", "nut-driver.target", "nut-driver-enumerator.service", "nut-driver-enumerator.path")
			_, _ = run("systemctl", "mask", "nut-server")
			_, _ = run("systemctl", "enable", "nut.target", "nut-monitor")
			_, _ = run("systemctl", "restart", "nut-monitor")
		}
	}
	return nil
}

func postUPS(r *http.Request) (any, error) {
	var req UPSConfig
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	if err := applyUPSConfigLocked(req); err != nil {
		return nil, err
	}
	refreshFirewallIfEnabled()
	v := upsPublicView()
	v["ok"] = true
	return v, nil
}


// ---------------------------------------------------------------- ALERTAS MÓVILES (Telegram / Discord / ntfy)

func validateWebhookURL(raw string, discordOnly bool) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return bad("la URL de notificación debe usar https://")
	}
	h := strings.ToLower(u.Hostname())
	if discordOnly && h != "discord.com" && h != "discordapp.com" {
		return bad("el webhook de Discord debe apuntar a https://discord.com/api/webhooks/...")
	}
	if h == "localhost" {
		return bad("destino localhost bloqueado por seguridad SSRF")
	}
	if ip := net.ParseIP(h); ip != nil && isDisallowedPeerIP(ip) {
		return bad("IP bloqueada por seguridad SSRF")
	}
	return nil
}

func safeAlertHTTPClient() (*http.Client, func()) {
	dialer := &net.Dialer{Timeout: 8 * time.Second}
	tr := &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
			if err != nil || len(ips) == 0 {
				return nil, fmt.Errorf("no se pudo resolver %s", host)
			}
			for _, ia := range ips {
				if isDisallowedPeerIP(ia.IP) {
					return nil, fmt.Errorf("destino bloqueado por seguridad SSRF (%s)", ia.IP.String())
				}
			}
			var lastErr error
			for _, ia := range ips {
				conn, derr := dialer.DialContext(ctx, network, net.JoinHostPort(ia.IP.String(), port))
				if derr == nil {
					return conn, nil
				}
				lastErr = derr
			}
			return nil, lastErr
		},
		TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12},
	}
	hc := &http.Client{
		Transport: tr,
		Timeout:   12 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	return hc, tr.CloseIdleConnections
}

func sendTelegram(c AlertConfig, subject, body string) error {
	if mock {
		return nil
	}
	if c.TgBotToken == "" || c.TgChatID == "" {
		return bad("falta Bot Token o Chat ID de Telegram")
	}
	if strings.ContainsAny(c.TgBotToken, "/?@#\r\n ") {
		return bad("Bot Token de Telegram inválido")
	}
	payload, _ := json.Marshal(H{"chat_id": c.TgChatID, "text": fmt.Sprintf("[JecoNAS %s] %s\n\n%s", getHostname(), subject, body)})
	u := "https://api.telegram.org/bot" + c.TgBotToken + "/sendMessage"
	req, err := http.NewRequest("POST", u, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	hc, closeIdle := safeAlertHTTPClient()
	defer closeIdle()
	resp, err := hc.Do(req)
	if err != nil {
		return errors.New(redactSecrets(err.Error()))
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("Telegram HTTP %d", resp.StatusCode)
	}
	return nil
}

func sendDiscord(c AlertConfig, subject, body string) error {
	if mock {
		return nil
	}
	if err := validateWebhookURL(c.DiscordWebhook, true); err != nil {
		return err
	}
	payload, _ := json.Marshal(H{"content": fmt.Sprintf("**[JecoNAS %s] %s**\n%s", getHostname(), subject, body)})
	req, err := http.NewRequest("POST", c.DiscordWebhook, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	hc, closeIdle := safeAlertHTTPClient()
	defer closeIdle()
	resp, err := hc.Do(req)
	if err != nil {
		return errors.New(redactSecrets(err.Error()))
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("Discord HTTP %d", resp.StatusCode)
	}
	return nil
}

func sendNtfy(c AlertConfig, subject, body string) error {
	if mock {
		return nil
	}
	if err := validateWebhookURL(c.NtfyURL, false); err != nil {
		return err
	}
	req, err := http.NewRequest("POST", c.NtfyURL, strings.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Title", fmt.Sprintf("[JecoNAS %s] %s", getHostname(), subject))
	hc, closeIdle := safeAlertHTTPClient()
	defer closeIdle()
	resp, err := hc.Do(req)
	if err != nil {
		return errors.New(redactSecrets(err.Error()))
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("ntfy HTTP %d", resp.StatusCode)
	}
	return nil
}

func signWebhookPayload(payload []byte, secret string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(payload)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func sendCustomWebhook(c AlertConfig, key, subject, body string) error {
	if err := validateWebhookURL(c.WebhookURL, false); err != nil {
		return err
	}
	if mock {
		return nil
	}
	payload, _ := json.Marshal(H{
		"event":     "alert",
		"key":       key,
		"hostname":  getHostname(),
		"version":   Version,
		"title":     subject,
		"body":      body,
		"timestamp": time.Now().UTC().Format(time.RFC3339),
	})
	req, err := http.NewRequest("POST", c.WebhookURL, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "JecoNAS-OS/"+Version)
	if c.WebhookSecret != "" {
		req.Header.Set("X-JecoNAS-Signature", signWebhookPayload(payload, c.WebhookSecret))
	}
	hc, closeIdle := safeAlertHTTPClient()
	defer closeIdle()
	resp, err := hc.Do(req)
	if err != nil {
		return errors.New(redactSecrets(err.Error()))
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("Webhook HTTP %d", resp.StatusCode)
	}
	return nil
}
