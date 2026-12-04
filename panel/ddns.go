package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// ================================================================ DDNS NATIVO + DETECCION IP WAN

type DDNSConfig struct {
	Enabled     bool   `json:"enabled"`
	Provider    string `json:"provider"`    // duckdns | cloudflare | dynu | noip | custom
	Hostname    string `json:"hostname"`
	Username    string `json:"username"`
	Token       string `json:"token"`
	ZoneID      string `json:"zoneId"`
	RecordID    string `json:"recordId"`
	CustomURL   string `json:"customUrl"`
	IntervalMin int    `json:"intervalMin"`
	LastIP      string `json:"lastIP"`
	LastUpdate  string `json:"lastUpdate"`
	LastStatus  string `json:"lastStatus"`
	LastError   string `json:"lastError"`
}

var (
	ddnsMu sync.Mutex

	ddnsHostMu   sync.RWMutex
	ddnsHostName string

	wanIPMu    sync.Mutex
	wanIPCached string
	wanIPAt     time.Time

	ddnsProbeURLs = []string{
		"https://api4.ipify.org",
		"https://ipv4.icanhazip.com",
		"https://ifconfig.me/ip",
	}
	ddnsDuckDNSBase    = "https://www.duckdns.org"
	ddnsCloudflareBase = "https://api.cloudflare.com/client/v4"
	ddnsDynuBase       = "https://api.dynu.com"
	ddnsNoIPBase       = "https://dynupdate.no-ip.com"
)

func ddnsInit() {
	c := loadDDNSConfig()
	setAllowedDDNSHost(c.Hostname, c.Enabled)
}

func setAllowedDDNSHost(host string, enabled bool) {
	ddnsHostMu.Lock()
	if enabled && host != "" {
		ddnsHostName = strings.ToLower(strings.TrimSpace(host))
	} else {
		ddnsHostName = ""
	}
	ddnsHostMu.Unlock()
}

func currentDDNSHost() string {
	c := loadDDNSConfig()
	if !c.Enabled {
		return ""
	}
	return strings.TrimSpace(c.Hostname)
}

func isAllowedDDNSRequestHost(h string) bool {
	ddnsHostMu.RLock()
	allowed := ddnsHostName
	ddnsHostMu.RUnlock()
	return allowed != "" && strings.EqualFold(strings.TrimSpace(h), allowed)
}

func loadDDNSConfig() DDNSConfig {
	var c DDNSConfig
	if err := loadJSON("ddns.json", &c); err != nil {
		return DDNSConfig{
			Provider:    "duckdns",
			IntervalMin: 15,
		}
	}
	if c.Provider == "" {
		c.Provider = "duckdns"
	}
	if c.IntervalMin < 5 || c.IntervalMin > 1440 {
		c.IntervalMin = 15
	}
	return c
}

func saveDDNSConfig(c DDNSConfig) error {
	if err := saveJSON("ddns.json", c); err != nil {
		return err
	}
	setAllowedDDNSHost(c.Hostname, c.Enabled)
	return nil
}

func isDisallowedDDNSIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() {
		return true
	}
	if v4 := ip.To4(); v4 != nil {
		// 100.64.0.0/10 CGNAT (RFC 6598) y 0.0.0.0/8
		if v4[0] == 100 && v4[1] >= 64 && v4[1] <= 127 {
			return true
		}
		if v4[0] == 0 {
			return true
		}
	}
	return false
}

var ddnsClientBuilder = func(timeout time.Duration) *http.Client {
	dialer := &net.Dialer{Timeout: timeout, KeepAlive: 15 * time.Second}
	tr := &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
			if err != nil || len(ips) == 0 {
				return nil, errors.New("no se pudo resolver el host DDNS")
			}
			for _, ia := range ips {
				if isDisallowedDDNSIP(ia.IP) {
					return nil, fmt.Errorf("destino DDNS bloqueado por seguridad SSRF (%s)", ia.IP.String())
				}
			}
			// Preferir IPv4 para deteccion de IP WAN y compatibilidad con DuckDNS/No-IP
			for _, ia := range ips {
				if ia.IP.To4() != nil {
					return dialer.DialContext(ctx, network, net.JoinHostPort(ia.IP.String(), port))
				}
			}
			return dialer.DialContext(ctx, network, net.JoinHostPort(ips[0].IP.String(), port))
		},
		TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12},
	}
	return &http.Client{
		Transport: tr,
		Timeout:   timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func detectPublicIP(force bool) (string, error) {
	if mock {
		return "203.0.113.42", nil
	}
	wanIPMu.Lock()
	if !force && wanIPCached != "" && time.Since(wanIPAt) < 60*time.Second {
		cached := wanIPCached
		wanIPMu.Unlock()
		return cached, nil
	}
	wanIPMu.Unlock()

	cli := ddnsClientBuilder(6 * time.Second)
	var lastErr error
	for _, ep := range ddnsProbeURLs {
		req, err := http.NewRequest(http.MethodGet, ep, nil)
		if err != nil {
			lastErr = err
			continue
		}
		req.Header.Set("User-Agent", "JecoNAS-DDNS/1.11.0")
		resp, err := cli.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		body, rerr := io.ReadAll(io.LimitReader(resp.Body, 128))
		_ = resp.Body.Close()
		if rerr != nil || resp.StatusCode < 200 || resp.StatusCode >= 300 {
			lastErr = fmt.Errorf("HTTP %d desde %s", resp.StatusCode, ep)
			continue
		}
		s := strings.TrimSpace(string(body))
		ip := net.ParseIP(s)
		if ip == nil || ip.To4() == nil || isDisallowedDDNSIP(ip) {
			lastErr = fmt.Errorf("respuesta IP inválida: %q", s)
			continue
		}
		v4 := ip.To4().String()
		wanIPMu.Lock()
		wanIPCached = v4
		wanIPAt = time.Now()
		wanIPMu.Unlock()
		return v4, nil
	}
	if lastErr == nil {
		lastErr = errors.New("sin respuesta de servidores de IP pública")
	}
	return "", lastErr
}

func validateDDNSCustomURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", bad("falta la URL HTTPS personalizada para DDNS")
	}
	if strings.ContainsAny(raw, "\r\n\x00 \t") {
		return "", bad("URL personalizada DDNS con caracteres inválidos")
	}
	sample := strings.NewReplacer("{ip}", "203.0.113.10", "{hostname}", "nas.example.org").Replace(raw)
	u, err := url.Parse(sample)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" {
		return "", bad("la URL DDNS personalizada debe usar https:// y dominio válido")
	}
	h := strings.ToLower(u.Hostname())
	if h == "localhost" || strings.HasSuffix(h, ".local") || strings.HasSuffix(h, ".lan") {
		return "", bad("destino local bloqueado en URL DDNS por seguridad SSRF")
	}
	if ip := net.ParseIP(h); ip != nil && isDisallowedDDNSIP(ip) {
		return "", bad("IP privada o restringida bloqueada en URL DDNS")
	}
	return raw, nil
}

func validateDDNSConfig(req *DDNSConfig, cur DDNSConfig) error {
	req.Provider = strings.ToLower(strings.TrimSpace(req.Provider))
	if req.Provider == "" {
		req.Provider = "duckdns"
	}
	switch req.Provider {
	case "duckdns", "cloudflare", "dynu", "noip", "custom":
	default:
		return bad("proveedor DDNS no soportado: %s", req.Provider)
	}
	req.Hostname = strings.ToLower(strings.TrimSpace(req.Hostname))
	req.Username = strings.TrimSpace(req.Username)
	req.Token = strings.TrimSpace(req.Token)
	req.ZoneID = strings.TrimSpace(req.ZoneID)
	req.RecordID = strings.TrimSpace(req.RecordID)
	req.CustomURL = strings.TrimSpace(req.CustomURL)

	canPreserveToken := (cur.Provider == "" || req.Provider == cur.Provider) &&
		(req.Provider != "custom" || cur.CustomURL == "" || req.CustomURL == cur.CustomURL)
	if req.Token == "" && cur.Token != "" && canPreserveToken {
		req.Token = cur.Token
	}
	if req.IntervalMin == 0 {
		req.IntervalMin = 15
	}
	if req.IntervalMin < 5 || req.IntervalMin > 1440 {
		return bad("intervalo DDNS inválido (5 - 1440 minutos)")
	}
	if req.Hostname != "" {
		if !reRelayHost.MatchString(req.Hostname) || net.ParseIP(req.Hostname) != nil || len(req.Hostname) > 253 {
			return bad("dominio DDNS inválido (ej. minass.duckdns.org)")
		}
	}
	if req.Enabled {
		if req.Hostname == "" {
			return bad("indica el dominio DDNS completo (ej. minass.duckdns.org)")
		}
		switch req.Provider {
		case "duckdns":
			if req.Token == "" {
				return bad("falta el token de DuckDNS")
			}
		case "cloudflare":
			if req.ZoneID == "" || req.Token == "" {
				return bad("Cloudflare requiere Zone ID y API Token (DNS:Edit)")
			}
		case "dynu", "noip":
			if req.Username == "" || req.Token == "" {
				return bad("%s requiere usuario y contraseña/clave de actualización", strings.ToUpper(req.Provider))
			}
		case "custom":
			cleanURL, err := validateDDNSCustomURL(req.CustomURL)
			if err != nil {
				return err
			}
			req.CustomURL = cleanURL
		}
	} else if req.Provider == "custom" && req.CustomURL != "" {
		cleanURL, err := validateDDNSCustomURL(req.CustomURL)
		if err != nil {
			return err
		}
		req.CustomURL = cleanURL
	}
	// Preservar estado previo si el hostname/proveedor no cambio
	if cur.Hostname == req.Hostname && cur.Provider == req.Provider {
		req.LastIP = cur.LastIP
		req.LastUpdate = cur.LastUpdate
		req.LastStatus = cur.LastStatus
		req.LastError = cur.LastError
		if req.RecordID == "" {
			req.RecordID = cur.RecordID
		}
	}
	return nil
}

func runDDNSProviderUpdate(cfg *DDNSConfig, publicIP string) error {
	if mock {
		cfg.LastIP = publicIP
		cfg.LastUpdate = time.Now().Format("2006-01-02 15:04:05")
		cfg.LastStatus = "ok"
		cfg.LastError = ""
		return nil
	}
	cli := ddnsClientBuilder(15 * time.Second)
	var err error
	switch cfg.Provider {
	case "duckdns":
		dom := strings.TrimSuffix(strings.ToLower(cfg.Hostname), ".duckdns.org")
		u := fmt.Sprintf("%s/update?domains=%s&token=%s&ip=%s", ddnsDuckDNSBase, url.QueryEscape(dom), url.QueryEscape(cfg.Token), url.QueryEscape(publicIP))
		var resp *http.Response
		req, rerr := http.NewRequest(http.MethodGet, u, nil)
		if rerr != nil {
			err = rerr
			break
		}
		req.Header.Set("User-Agent", "JecoNAS-DDNS/1.11.0")
		resp, err = cli.Do(req)
		if err == nil {
			body, _ := io.ReadAll(io.LimitReader(resp.Body, 256))
			_ = resp.Body.Close()
			if resp.StatusCode != 200 || !strings.HasPrefix(strings.TrimSpace(string(body)), "OK") {
				err = fmt.Errorf("DuckDNS devolvió HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
			}
		}
	case "cloudflare":
		err = updateCloudflareDNS(cli, cfg, publicIP)
	case "dynu":
		u := fmt.Sprintf("%s/nic/update?hostname=%s&myip=%s", ddnsDynuBase, url.QueryEscape(cfg.Hostname), url.QueryEscape(publicIP))
		err = updateDynDNS2(cli, u, cfg.Username, cfg.Token, "Dynu")
	case "noip":
		u := fmt.Sprintf("%s/nic/update?hostname=%s&myip=%s", ddnsNoIPBase, url.QueryEscape(cfg.Hostname), url.QueryEscape(publicIP))
		err = updateDynDNS2(cli, u, cfg.Username, cfg.Token, "No-IP")
	case "custom":
		uStr := strings.NewReplacer("{ip}", url.QueryEscape(publicIP), "{hostname}", url.QueryEscape(cfg.Hostname)).Replace(cfg.CustomURL)
		req, rerr := http.NewRequest(http.MethodGet, uStr, nil)
		if rerr != nil {
			err = rerr
			break
		}
		req.Header.Set("User-Agent", "JecoNAS-DDNS/1.11.0")
		if cfg.Token != "" {
			req.Header.Set("Authorization", "Bearer "+cfg.Token)
		}
		resp, rerr := cli.Do(req)
		if rerr != nil {
			err = rerr
			break
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		_ = resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			err = fmt.Errorf("Webhook HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
		}
	default:
		err = fmt.Errorf("proveedor DDNS no soportado: %s", cfg.Provider)
	}

	cfg.LastUpdate = time.Now().Format("2006-01-02 15:04:05")
	if err != nil {
		cfg.LastStatus = "error"
		safeErr := redactSecrets(err.Error())
		cfg.LastError = safeErr
		return errors.New(safeErr)
	}
	cfg.LastIP = publicIP
	cfg.LastStatus = "ok"
	cfg.LastError = ""
	return nil
}

func updateDynDNS2(cli *http.Client, targetURL, user, pass, label string) error {
	req, err := http.NewRequest(http.MethodGet, targetURL, nil)
	if err != nil {
		return err
	}
	req.SetBasicAuth(user, pass)
	req.Header.Set("User-Agent", "JecoNAS-DDNS/1.11.0 maintenance@jeconas.local")
	resp, err := cli.Do(req)
	if err != nil {
		return err
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 256))
	_ = resp.Body.Close()
	txt := strings.TrimSpace(string(body))
	if resp.StatusCode == 200 && (strings.HasPrefix(txt, "good") || strings.HasPrefix(txt, "nochg")) {
		return nil
	}
	return fmt.Errorf("%s devolvió HTTP %d: %s", label, resp.StatusCode, txt)
}

func updateCloudflareDNS(cli *http.Client, cfg *DDNSConfig, publicIP string) error {
	if cfg.RecordID == "" {
		listURL := fmt.Sprintf("%s/zones/%s/dns_records?type=A&name=%s", ddnsCloudflareBase, url.PathEscape(cfg.ZoneID), url.QueryEscape(cfg.Hostname))
		req, err := http.NewRequest(http.MethodGet, listURL, nil)
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+cfg.Token)
		req.Header.Set("Content-Type", "application/json")
		resp, err := cli.Do(req)
		if err != nil {
			return err
		}
		var out struct {
			Success bool `json:"success"`
			Result  []struct {
				ID      string `json:"id"`
				Content string `json:"content"`
			} `json:"result"`
		}
		_ = json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out)
		_ = resp.Body.Close()
		if !out.Success {
			return fmt.Errorf("Cloudflare error consultando registro A (HTTP %d)", resp.StatusCode)
		}
		if len(out.Result) > 0 {
			cfg.RecordID = out.Result[0].ID
		}
	}

	payload, _ := json.Marshal(map[string]any{
		"type":    "A",
		"name":    cfg.Hostname,
		"content": publicIP,
		"ttl":     120,
		"proxied": false,
	})
	method := http.MethodPost
	target := fmt.Sprintf("%s/zones/%s/dns_records", ddnsCloudflareBase, url.PathEscape(cfg.ZoneID))
	if cfg.RecordID != "" {
		method = http.MethodPut
		target = fmt.Sprintf("%s/zones/%s/dns_records/%s", ddnsCloudflareBase, url.PathEscape(cfg.ZoneID), url.PathEscape(cfg.RecordID))
	}
	req, err := http.NewRequest(method, target, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+cfg.Token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := cli.Do(req)
	if err != nil {
		return err
	}
	var res struct {
		Success bool `json:"success"`
		Errors  []struct {
			Message string `json:"message"`
		} `json:"errors"`
		Result struct {
			ID string `json:"id"`
		} `json:"result"`
	}
	_ = json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&res)
	_ = resp.Body.Close()
	if !res.Success {
		if resp.StatusCode == http.StatusNotFound && cfg.RecordID != "" {
			cfg.RecordID = ""
		}
		msg := fmt.Sprintf("HTTP %d", resp.StatusCode)
		if len(res.Errors) > 0 && res.Errors[0].Message != "" {
			msg = res.Errors[0].Message
		}
		return fmt.Errorf("Cloudflare DNS: %s", msg)
	}
	if res.Result.ID != "" {
		cfg.RecordID = res.Result.ID
	}
	return nil
}

func ddnsPublicView(c DDNSConfig, wanIP string) H {
	hasTok := c.Token != ""
	c.Token = ""
	return H{
		"config":   c,
		"hasToken": hasTok,
		"wanIP":    wanIP,
	}
}

func getDDNS(r *http.Request) (any, error) {
	ddnsMu.Lock()
	c := loadDDNSConfig()
	ddnsMu.Unlock()
	wanIP := c.LastIP
	if r != nil && r.URL.Query().Get("probe") == "1" {
		if ip, err := detectPublicIP(false); err == nil {
			wanIP = ip
		}
	}
	return ddnsPublicView(c, wanIP), nil
}

func postDDNS(r *http.Request) (any, error) {
	ddnsMu.Lock()
	defer ddnsMu.Unlock()

	var req DDNSConfig
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	cur := loadDDNSConfig()
	if err := validateDDNSConfig(&req, cur); err != nil {
		return nil, err
	}
	if err := saveDDNSConfig(req); err != nil {
		return nil, err
	}
	var updateErr error
	wanIP := req.LastIP
	if req.Enabled {
		if ip, err := detectPublicIP(true); err == nil {
			wanIP = ip
			if err := runDDNSProviderUpdate(&req, ip); err != nil {
				updateErr = err
			}
			_ = saveDDNSConfig(req)
		} else {
			req.LastStatus = "error"
			req.LastError = "detectando IP WAN: " + err.Error()
			_ = saveDDNSConfig(req)
		}
	}
	if updateErr != nil {
		logCmd("DDNS guardado con aviso al actualizar (" + req.Hostname + "): " + updateErr.Error())
		out := ddnsPublicView(req, wanIP)
		out["warning"] = updateErr.Error()
		return out, nil
	}
	logCmd("DDNS configurado: " + req.Provider + " " + req.Hostname)
	return ddnsPublicView(req, wanIP), nil
}

func postDDNSUpdate(r *http.Request) (any, error) {
	ddnsMu.Lock()
	defer ddnsMu.Unlock()

	c := loadDDNSConfig()
	if !c.Enabled {
		return nil, bad("activa primero el cliente DDNS y guarda la configuración")
	}
	if err := validateDDNSConfig(&c, c); err != nil {
		return nil, err
	}
	ip, err := detectPublicIP(true)
	if err != nil {
		c.LastUpdate = time.Now().Format("2006-01-02 15:04:05")
		c.LastStatus = "error"
		c.LastError = err.Error()
		_ = saveDDNSConfig(c)
		return nil, bad("no se pudo detectar la IP pública WAN: %v", err)
	}
	if err := runDDNSProviderUpdate(&c, ip); err != nil {
		_ = saveDDNSConfig(c)
		return nil, bad("error actualizando DDNS (%s): %v", c.Provider, err)
	}
	_ = saveDDNSConfig(c)
	logCmd("DDNS actualizado: " + c.Hostname + " -> " + ip)
	return ddnsPublicView(c, ip), nil
}

func getPublicIP(r *http.Request) (any, error) {
	force := r != nil && r.URL.Query().Get("force") == "1"
	ip, err := detectPublicIP(force)
	if err != nil {
		return nil, bad("no se pudo detectar la IP pública WAN: %v", err)
	}
	return H{
		"ip":           ip,
		"ddnsHostname": currentDDNSHost(),
	}, nil
}

func ddnsLoop() {
	if mock {
		return
	}
	lastRun := time.Time{}
	tk := time.NewTicker(60 * time.Second)
	defer tk.Stop()
	for range tk.C {
		ddnsMu.Lock()
		c := loadDDNSConfig()
		if !c.Enabled {
			ddnsMu.Unlock()
			continue
		}
		interval := time.Duration(c.IntervalMin) * time.Minute
		if !lastRun.IsZero() && time.Since(lastRun) < interval {
			ddnsMu.Unlock()
			continue
		}
		lastRun = time.Now()
		ip, err := detectPublicIP(true)
		if err != nil {
			c.LastUpdate = time.Now().Format("2006-01-02 15:04:05")
			c.LastStatus = "error"
			c.LastError = err.Error()
			_ = saveDDNSConfig(c)
			ddnsMu.Unlock()
			continue
		}
		// Evitar llamadas repetitivas si la IP no ha cambiado en <24h
		needHeartbeat := true
		if t, perr := time.ParseInLocation("2006-01-02 15:04:05", c.LastUpdate, time.Local); perr == nil && time.Since(t) < 24*time.Hour {
			needHeartbeat = false
		}
		if ip == c.LastIP && c.LastStatus == "ok" && !needHeartbeat {
			ddnsMu.Unlock()
			continue
		}
		if err := runDDNSProviderUpdate(&c, ip); err != nil {
			logCmd("DDNS error periódico (" + c.Hostname + "): " + err.Error())
		} else {
			logCmd("DDNS actualizado automáticamente: " + c.Hostname + " -> " + ip)
		}
		_ = saveDDNSConfig(c)
		ddnsMu.Unlock()
	}
}

func ddnsSetACMETXT(domain, txtVal string) (func(), error) {
	ddnsMu.Lock()
	c := loadDDNSConfig()
	ddnsMu.Unlock()
	if !c.Enabled {
		return nil, bad("activa y configura primero el cliente DDNS (DuckDNS o Cloudflare) para usar DNS-01")
	}
	cli := ddnsClientBuilder(15 * time.Second)
	switch c.Provider {
	case "duckdns":
		sub := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(domain)), ".duckdns.org")
		if sub == "" {
			sub = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(c.Hostname)), ".duckdns.org")
		}
		u := fmt.Sprintf("%s/update?domains=%s&token=%s&txt=%s",
			strings.TrimRight(ddnsDuckDNSBase, "/"), url.QueryEscape(sub), url.QueryEscape(c.Token), url.QueryEscape(txtVal))
		resp, err := cli.Get(u)
		if err != nil {
			return nil, errors.New(redactSecrets(err.Error()))
		}
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 256))
		_ = resp.Body.Close()
		if resp.StatusCode != 200 || !strings.HasPrefix(strings.TrimSpace(string(b)), "OK") {
			return nil, fmt.Errorf("DuckDNS TXT falló (%d): %s", resp.StatusCode, strings.TrimSpace(string(b)))
		}
		return func() {
			cu := fmt.Sprintf("%s/update?domains=%s&token=%s&txt=&clear=true",
				strings.TrimRight(ddnsDuckDNSBase, "/"), url.QueryEscape(sub), url.QueryEscape(c.Token))
			r2, e2 := cli.Get(cu)
			if e2 == nil {
				_ = r2.Body.Close()
			}
		}, nil

	case "cloudflare":
		if c.ZoneID == "" || c.Token == "" {
			return nil, bad("Cloudflare requiere Zone ID y API Token")
		}
		recName := "_acme-challenge." + strings.TrimSuffix(strings.ToLower(strings.TrimSpace(domain)), ".")
		payload, _ := json.Marshal(map[string]any{
			"type":    "TXT",
			"name":    recName,
			"content": txtVal,
			"ttl":     120,
		})
		apiURL := fmt.Sprintf("%s/zones/%s/dns_records", strings.TrimRight(ddnsCloudflareBase, "/"), url.PathEscape(c.ZoneID))
		req, _ := http.NewRequest("POST", apiURL, bytes.NewReader(payload))
		req.Header.Set("Authorization", "Bearer "+c.Token)
		req.Header.Set("Content-Type", "application/json")
		resp, err := cli.Do(req)
		if err != nil {
			return nil, err
		}
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
		var res struct {
			Success bool `json:"success"`
			Result  struct {
				ID string `json:"id"`
			} `json:"result"`
		}
		_ = json.Unmarshal(b, &res)
		if !res.Success || res.Result.ID == "" {
			return nil, fmt.Errorf("Cloudflare TXT falló (%d): %s", resp.StatusCode, strings.TrimSpace(string(b)))
		}
		recID := res.Result.ID
		return func() {
			delURL := fmt.Sprintf("%s/zones/%s/dns_records/%s", strings.TrimRight(ddnsCloudflareBase, "/"), url.PathEscape(c.ZoneID), url.PathEscape(recID))
			dr, _ := http.NewRequest("DELETE", delURL, nil)
			dr.Header.Set("Authorization", "Bearer "+c.Token)
			r2, e2 := cli.Do(dr)
			if e2 == nil {
				_ = r2.Body.Close()
			}
		}, nil
	default:
		return nil, bad("DNS-01 automático soporta DuckDNS y Cloudflare DNS (para otros proveedores usa HTTP-01)")
	}
}
