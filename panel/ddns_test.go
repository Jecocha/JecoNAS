package main

import (
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestValidateDDNSConfigAndSSRF(t *testing.T) {
	cur := DDNSConfig{Token: "secret-tok-123"}

	// Token preservation when omitted
	cfg := DDNSConfig{
		Enabled:     true,
		Provider:    "duckdns",
		Hostname:    "minass.duckdns.org",
		IntervalMin: 15,
	}
	if err := validateDDNSConfig(&cfg, cur); err != nil {
		t.Fatalf("config válida rechazada: %v", err)
	}
	if cfg.Token != "secret-tok-123" {
		t.Fatalf("token previo no preservado")
	}

	// Token must never leak in public view
	pub := ddnsPublicView(cfg, "203.0.113.42")
	if pub["hasToken"] != true {
		t.Fatalf("esperaba hasToken=true")
	}
	pubCfg := pub["config"].(DDNSConfig)
	if pubCfg.Token != "" {
		t.Fatalf("token en claro filtrado en ddnsPublicView")
	}

	// Bad SSRF custom URLs
	badURLs := []string{
		"http://ddns.example.com/update?ip={ip}",
		"https://127.0.0.1/update?ip={ip}",
		"https://192.168.1.10/update?ip={ip}",
		"https://10.0.0.1/update?ip={ip}",
		"https://100.64.1.2/update?ip={ip}",
		"https://localhost/update?ip={ip}",
		"https://nas.local/update?ip={ip}",
	}
	for _, u := range badURLs {
		cBad := DDNSConfig{
			Enabled:   true,
			Provider:  "custom",
			Hostname:  "nas.example.com",
			CustomURL: u,
		}
		if err := validateDDNSConfig(&cBad, DDNSConfig{}); err == nil {
			t.Fatalf("URL SSRF insegura aceptada: %s", u)
		}
	}

	cGood := DDNSConfig{
		Enabled:   true,
		Provider:  "custom",
		Hostname:  "nas.example.com",
		CustomURL: "https://ddns.example.org/update?host={hostname}&ip={ip}",
	}
	if err := validateDDNSConfig(&cGood, DDNSConfig{}); err != nil {
		t.Fatalf("URL custom segura rechazada: %v", err)
	}
}

func TestIsAllowedDDNSRequestHost(t *testing.T) {
	old := ddnsHostName
	defer func() {
		ddnsHostMu.Lock()
		ddnsHostName = old
		ddnsHostMu.Unlock()
	}()

	setAllowedDDNSHost("MinasS.DuckDNS.org", true)
	if !validRequestHost("minass.duckdns.org:443") {
		t.Fatalf("host DDNS configurado debería aceptarse en validRequestHost")
	}
	if validRequestHost("evil.attacker.com") {
		t.Fatalf("dominio arbitrario no debería aceptarse")
	}
	setAllowedDDNSHost("minass.duckdns.org", false)
	if validRequestHost("minass.duckdns.org") {
		t.Fatalf("host DDNS deshabilitado no debería aceptarse")
	}
}

func TestRunDDNSProvidersMockTLS(t *testing.T) {
	origClientBuilder := ddnsClientBuilder
	origDuck := ddnsDuckDNSBase
	origDynu := ddnsDynuBase
	origCF := ddnsCloudflareBase
	origMock := mock
	defer func() {
		ddnsClientBuilder = origClientBuilder
		ddnsDuckDNSBase = origDuck
		ddnsDynuBase = origDynu
		ddnsCloudflareBase = origCF
		mock = origMock
	}()
	mock = false

	var seenPath, seenQuery, seenAuth string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenPath = r.URL.Path
		seenQuery = r.URL.RawQuery
		seenAuth = r.Header.Get("Authorization")
		switch {
		case strings.HasPrefix(r.URL.Path, "/update"):
			_, _ = w.Write([]byte("OK"))
		case strings.HasPrefix(r.URL.Path, "/nic/update"):
			_, _ = w.Write([]byte("good 203.0.113.55"))
		case strings.Contains(r.URL.Path, "/dns_records") && r.Method == http.MethodGet:
			_, _ = w.Write([]byte(`{"success":true,"result":[{"id":"rec_123","content":"198.51.100.1"}]}`))
		case strings.Contains(r.URL.Path, "/dns_records/rec_123") && r.Method == http.MethodPut:
			_, _ = w.Write([]byte(`{"success":true,"result":{"id":"rec_123"}}`))
		default:
			http.Error(w, "unexpected", 400)
		}
	}))
	defer srv.Close()

	ddnsClientBuilder = func(time.Duration) *http.Client { return srv.Client() }
	ddnsDuckDNSBase = srv.URL
	ddnsDynuBase = srv.URL
	ddnsCloudflareBase = srv.URL

	// 1. DuckDNS
	c1 := DDNSConfig{Enabled: true, Provider: "duckdns", Hostname: "micasa.duckdns.org", Token: "t123"}
	if err := runDDNSProviderUpdate(&c1, "203.0.113.55"); err != nil {
		t.Fatalf("duckdns falló: %v", err)
	}
	if seenPath != "/update" || !strings.Contains(seenQuery, "domains=micasa") || !strings.Contains(seenQuery, "ip=203.0.113.55") {
		t.Fatalf("duckdns query inesperada: path=%s q=%s", seenPath, seenQuery)
	}

	// 2. Dynu Basic Auth
	c2 := DDNSConfig{Enabled: true, Provider: "dynu", Hostname: "nas.dynu.net", Username: "u1", Token: "p1"}
	if err := runDDNSProviderUpdate(&c2, "203.0.113.55"); err != nil {
		t.Fatalf("dynu falló: %v", err)
	}
	if !strings.HasPrefix(seenAuth, "Basic ") {
		t.Fatalf("dynu debía enviar Basic auth, got %q", seenAuth)
	}

	// 3. Cloudflare GET + PUT
	c3 := DDNSConfig{Enabled: true, Provider: "cloudflare", Hostname: "nas.example.com", ZoneID: "z1", Token: "cf_tok"}
	if err := runDDNSProviderUpdate(&c3, "203.0.113.55"); err != nil {
		t.Fatalf("cloudflare falló: %v", err)
	}
	if c3.RecordID != "rec_123" || c3.LastStatus != "ok" {
		t.Fatalf("cloudflare estado inesperado: %+v", c3)
	}
}

func TestIsDisallowedDDNSIP(t *testing.T) {
	if !isDisallowedDDNSIP(net.ParseIP("100.64.10.5")) {
		t.Fatalf("CGNAT debe bloquearse en SSRF DDNS")
	}
	if !isDisallowedDDNSIP(net.ParseIP("192.168.1.1")) {
		t.Fatalf("RFC1918 debe bloquearse")
	}
	if isDisallowedDDNSIP(net.ParseIP("198.51.100.77")) {
		t.Fatalf("IP pública RFC5737 no debe bloquearse")
	}
}
