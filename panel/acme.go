package main

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// ================================================================ CERTIFICADOS HTTPS AUTOMÁTICOS (ACME v2 / LET'S ENCRYPT)

type ACMEConfig struct {
	Enabled       bool   `json:"enabled"`
	Domain        string `json:"domain"`
	Email         string `json:"email"`
	ChallengeType string `json:"challengeType"` // http-01 | dns-01
	Staging       bool   `json:"staging"`
	LastIssue     string `json:"lastIssue"`
	ExpiresAt     string `json:"expiresAt"`
	LastStatus    string `json:"lastStatus"`
	LastError     string `json:"lastError"`
}

var (
	acmeDirectoryProd    = "https://acme-v02.api.letsencrypt.org/directory"
	acmeDirectoryStaging = "https://acme-staging-v02.api.letsencrypt.org/directory"

	acmeMu         sync.Mutex
	acmeIssuing    bool
	acmeHTTPClient = &http.Client{Timeout: 30 * time.Second}

	acmeChallengeMu sync.RWMutex
	acmeChallenges  = map[string]string{}
)

func setACMEHTTPChallenge(token, keyAuth string) {
	acmeChallengeMu.Lock()
	acmeChallenges[token] = keyAuth
	acmeChallengeMu.Unlock()
}

func clearACMEHTTPChallenge(token string) {
	acmeChallengeMu.Lock()
	delete(acmeChallenges, token)
	acmeChallengeMu.Unlock()
}

func handleACMEChallenge(w http.ResponseWriter, r *http.Request) bool {
	const prefix = "/.well-known/acme-challenge/"
	if !strings.HasPrefix(r.URL.Path, prefix) {
		return false
	}
	tok := strings.TrimPrefix(r.URL.Path, prefix)
	if tok == "" || strings.ContainsAny(tok, "/\\ \r\n\x00") {
		http.NotFound(w, r)
		return true
	}
	acmeChallengeMu.RLock()
	val, ok := acmeChallenges[tok]
	acmeChallengeMu.RUnlock()
	if !ok {
		http.NotFound(w, r)
		return true
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte(val))
	return true
}

func loadACMEConfig() ACMEConfig {
	var c ACMEConfig
	if err := loadJSON("acme.json", &c); err != nil {
		return ACMEConfig{ChallengeType: "http-01"}
	}
	if c.ChallengeType == "" {
		c.ChallengeType = "http-01"
	}
	return c
}

func saveACMEConfig(c ACMEConfig) error {
	return saveJSON("acme.json", c)
}

func isAllowedACMERequestHost(h string) bool {
	c := loadACMEConfig()
	return c.Enabled && c.Domain != "" && strings.EqualFold(strings.TrimSpace(h), c.Domain)
}

func acmeCertFiles() (string, string) {
	return filepath.Join(dataDir, "acme.crt"), filepath.Join(dataDir, "acme.key")
}

func loadACMECertIfValid() (tls.Certificate, bool) {
	c := loadACMEConfig()
	if !c.Enabled || c.Domain == "" {
		return tls.Certificate{}, false
	}
	crt, key := acmeCertFiles()
	pair, err := tls.LoadX509KeyPair(crt, key)
	if err != nil || len(pair.Certificate) == 0 {
		return tls.Certificate{}, false
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil || time.Now().After(leaf.NotAfter) {
		return tls.Certificate{}, false
	}
	return pair, true
}

func b64url(b []byte) string {
	return base64.RawURLEncoding.EncodeToString(b)
}

func loadOrCreateACMEAccountKey() (*ecdsa.PrivateKey, error) {
	p := filepath.Join(dataDir, "acme-account.key")
	if b, err := os.ReadFile(p); err == nil {
		if blk, _ := pem.Decode(b); blk != nil {
			if pk, e := x509.ParseECPrivateKey(blk.Bytes); e == nil {
				return pk, nil
			}
		}
	}
	pk, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	der, err := x509.MarshalECPrivateKey(pk)
	if err != nil {
		return nil, err
	}
	if err := writeFileAtomic(p, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der}), 0o600); err != nil {
		return nil, err
	}
	return pk, nil
}

func jwkMap(pub *ecdsa.PublicKey) map[string]string {
	xb := make([]byte, 32)
	yb := make([]byte, 32)
	pub.X.FillBytes(xb)
	pub.Y.FillBytes(yb)
	return map[string]string{
		"kty": "EC",
		"crv": "P-256",
		"x":   b64url(xb),
		"y":   b64url(yb),
	}
}

func jwkThumbprint(pub *ecdsa.PublicKey) string {
	m := jwkMap(pub)
	// Orden lexicográfico RFC 7638: crv, kty, x, y
	canon := fmt.Sprintf(`{"crv":%q,"kty":%q,"x":%q,"y":%q}`, m["crv"], m["kty"], m["x"], m["y"])
	h := sha256.Sum256([]byte(canon))
	return b64url(h[:])
}

type acmeDirectory struct {
	NewNonce   string `json:"newNonce"`
	NewAccount string `json:"newAccount"`
	NewOrder   string `json:"newOrder"`
}

type acmeClient struct {
	pk    *ecdsa.PrivateKey
	dir   acmeDirectory
	kid   string
	nonce string
}

func (c *acmeClient) getNonce() (string, error) {
	if c.nonce != "" {
		n := c.nonce
		c.nonce = ""
		return n, nil
	}
	req, _ := http.NewRequest("HEAD", c.dir.NewNonce, nil)
	resp, err := acmeHTTPClient.Do(req)
	if err != nil {
		return "", err
	}
	_ = resp.Body.Close()
	n := resp.Header.Get("Replay-Nonce")
	if n == "" {
		return "", fmt.Errorf("el servidor ACME no devolvió Replay-Nonce")
	}
	return n, nil
}

func (c *acmeClient) signedPost(targetURL string, payload any) ([]byte, http.Header, int, error) {
	var payStr string
	if payload == nil {
		payStr = ""
	} else {
		pb, err := json.Marshal(payload)
		if err != nil {
			return nil, nil, 0, err
		}
		payStr = b64url(pb)
	}
	for attempt := 0; attempt < 3; attempt++ {
		nonce, err := c.getNonce()
		if err != nil {
			return nil, nil, 0, err
		}
		prot := map[string]any{
			"alg":   "ES256",
			"nonce": nonce,
			"url":   targetURL,
		}
		if c.kid != "" {
			prot["kid"] = c.kid
		} else {
			prot["jwk"] = jwkMap(&c.pk.PublicKey)
		}
		protBytes, _ := json.Marshal(prot)
		protStr := b64url(protBytes)
		signingInput := protStr + "." + payStr
		digest := sha256.Sum256([]byte(signingInput))
		rVal, sVal, err := ecdsa.Sign(rand.Reader, c.pk, digest[:])
		if err != nil {
			return nil, nil, 0, err
		}
		sig := make([]byte, 64)
		rVal.FillBytes(sig[:32])
		sVal.FillBytes(sig[32:])

		env, _ := json.Marshal(map[string]string{
			"protected": protStr,
			"payload":   payStr,
			"signature": b64url(sig),
		})
		req, _ := http.NewRequest("POST", targetURL, bytes.NewReader(env))
		req.Header.Set("Content-Type", "application/jose+json")
		resp, err := acmeHTTPClient.Do(req)
		if err != nil {
			return nil, nil, 0, err
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		_ = resp.Body.Close()
		if rn := resp.Header.Get("Replay-Nonce"); rn != "" {
			c.nonce = rn
		}
		if resp.StatusCode == 400 && strings.Contains(string(body), "badNonce") && attempt < 2 {
			continue
		}
		return body, resp.Header, resp.StatusCode, nil
	}
	return nil, nil, 0, fmt.Errorf("demasiados reintentos badNonce")
}

func issueACMECertificate(cfg ACMEConfig) (time.Time, error) {
	dirURL := acmeDirectoryProd
	if cfg.Staging {
		dirURL = acmeDirectoryStaging
	}
	resp, err := acmeHTTPClient.Get(dirURL)
	if err != nil {
		return time.Time{}, fmt.Errorf("error consultando directorio ACME: %w", err)
	}
	dirBody, _ := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
	_ = resp.Body.Close()
	if resp.StatusCode != 200 {
		return time.Time{}, fmt.Errorf("directorio ACME HTTP %d", resp.StatusCode)
	}
	var dir acmeDirectory
	if err := json.Unmarshal(dirBody, &dir); err != nil || dir.NewOrder == "" {
		return time.Time{}, fmt.Errorf("directorio ACME inválido")
	}

	acctKey, err := loadOrCreateACMEAccountKey()
	if err != nil {
		return time.Time{}, err
	}
	cli := &acmeClient{pk: acctKey, dir: dir}

	acctReq := map[string]any{"termsOfServiceAgreed": true}
	if strings.TrimSpace(cfg.Email) != "" {
		acctReq["contact"] = []string{"mailto:" + strings.TrimSpace(cfg.Email)}
	}
	ab, ah, acode, err := cli.signedPost(dir.NewAccount, acctReq)
	if err != nil {
		return time.Time{}, err
	}
	if acode < 200 || acode >= 300 {
		return time.Time{}, fmt.Errorf("registro de cuenta ACME HTTP %d: %s", acode, string(ab))
	}
	cli.kid = ah.Get("Location")
	if cli.kid == "" {
		return time.Time{}, fmt.Errorf("el servidor ACME no devolvió Location de cuenta")
	}

	ob, oh, ocode, err := cli.signedPost(dir.NewOrder, map[string]any{
		"identifiers": []map[string]string{{"type": "dns", "value": cfg.Domain}},
	})
	if err != nil {
		return time.Time{}, err
	}
	if ocode < 200 || ocode >= 300 {
		return time.Time{}, fmt.Errorf("newOrder ACME HTTP %d: %s", ocode, string(ob))
	}
	var order struct {
		Status         string   `json:"status"`
		Authorizations []string `json:"authorizations"`
		Finalize       string   `json:"finalize"`
		Certificate    string   `json:"certificate"`
	}
	_ = json.Unmarshal(ob, &order)
	orderURL := oh.Get("Location")

	thumb := jwkThumbprint(&acctKey.PublicKey)
	for _, authzURL := range order.Authorizations {
		azb, _, azCode, err := cli.signedPost(authzURL, nil)
		if err != nil || azCode >= 300 {
			return time.Time{}, fmt.Errorf("authz ACME falló (%d): %v", azCode, err)
		}
		var az struct {
			Status     string `json:"status"`
			Challenges []struct {
				Type  string `json:"type"`
				URL   string `json:"url"`
				Token string `json:"token"`
			} `json:"challenges"`
		}
		_ = json.Unmarshal(azb, &az)
		if az.Status == "valid" {
			continue
		}
		var chType, chURL, chTok string
		for _, ch := range az.Challenges {
			if ch.Type == cfg.ChallengeType {
				chType, chURL, chTok = ch.Type, ch.URL, ch.Token
				break
			}
		}
		if chURL == "" {
			return time.Time{}, fmt.Errorf("el servidor ACME no ofrece reto %s", cfg.ChallengeType)
		}
		keyAuth := chTok + "." + thumb
		var cleanup func()
		if chType == "http-01" {
			setACMEHTTPChallenge(chTok, keyAuth)
			cleanup = func() { clearACMEHTTPChallenge(chTok) }
		} else {
			sum := sha256.Sum256([]byte(keyAuth))
			txtVal := b64url(sum[:])
			cl, err := ddnsSetACMETXT(cfg.Domain, txtVal)
			if err != nil {
				return time.Time{}, err
			}
			cleanup = cl
			if !strings.Contains(dirURL, "127.0.0.1") {
				time.Sleep(5 * time.Second)
			}
		}
		_, _, _, _ = cli.signedPost(chURL, map[string]any{})

		valid := false
		for i := 0; i < 20; i++ {
			time.Sleep(150 * time.Millisecond)
			if !strings.Contains(dirURL, "127.0.0.1") && i > 0 {
				time.Sleep(1500 * time.Millisecond)
			}
			pb, _, _, _ := cli.signedPost(authzURL, nil)
			var st struct {
				Status string `json:"status"`
			}
			_ = json.Unmarshal(pb, &st)
			if st.Status == "valid" {
				valid = true
				break
			}
			if st.Status == "invalid" {
				cleanup()
				return time.Time{}, fmt.Errorf("validación ACME %s rechazada (%s)", chType, string(pb))
			}
		}
		cleanup()
		if !valid {
			return time.Time{}, fmt.Errorf("tiempo agotado validando reto ACME %s", chType)
		}
	}

	leafKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return time.Time{}, err
	}
	csrDER, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{
		Subject:  pkix.Name{CommonName: cfg.Domain},
		DNSNames: []string{cfg.Domain},
	}, leafKey)
	if err != nil {
		return time.Time{}, err
	}
	fb, _, fcode, err := cli.signedPost(order.Finalize, map[string]string{"csr": b64url(csrDER)})
	if err != nil || fcode >= 300 {
		return time.Time{}, fmt.Errorf("finalize ACME HTTP %d: %s %v", fcode, string(fb), err)
	}
	_ = json.Unmarshal(fb, &order)
	for i := 0; i < 15 && order.Certificate == "" && orderURL != ""; i++ {
		time.Sleep(200 * time.Millisecond)
		ob2, _, _, _ := cli.signedPost(orderURL, nil)
		_ = json.Unmarshal(ob2, &order)
	}
	if order.Certificate == "" {
		return time.Time{}, fmt.Errorf("orden ACME sin URL de certificado")
	}

	certPEM, _, ccode, err := cli.signedPost(order.Certificate, nil)
	if err != nil || ccode >= 300 || !bytes.Contains(certPEM, []byte("BEGIN CERTIFICATE")) {
		return time.Time{}, fmt.Errorf("descarga de certificado ACME HTTP %d", ccode)
	}
	leafDER, err := x509.MarshalECPrivateKey(leafKey)
	if err != nil {
		return time.Time{}, err
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: leafDER})

	crtPath, keyPath := acmeCertFiles()
	if err := writeFileAtomic(crtPath, certPEM, 0o644); err != nil {
		return time.Time{}, err
	}
	if err := writeFileAtomic(keyPath, keyPEM, 0o600); err != nil {
		return time.Time{}, err
	}
	pair, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return time.Time{}, err
	}
	leafParsed, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		return time.Time{}, err
	}
	acmeMu.Lock()
	curCfg := loadACMEConfig()
	stillMatches := curCfg.Enabled && strings.EqualFold(curCfg.Domain, cfg.Domain)
	acmeMu.Unlock()
	if stillMatches {
		tlsCertMu.Lock()
		activeCert = &pair
		tlsCertMu.Unlock()
	}
	return leafParsed.NotAfter, nil
}

// Helper usado por tests cuando no queremos contactar a Let's Encrypt real
func storeDummyACMECertForTest(domain string) error {
	pk, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	serial, _ := rand.Int(rand.Reader, big.NewInt(1<<60))
	tpl := x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: domain},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(90 * 24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:     []string{domain},
	}
	der, err := x509.CreateCertificate(rand.Reader, &tpl, &tpl, &pk.PublicKey, pk)
	if err != nil {
		return err
	}
	kder, _ := x509.MarshalECPrivateKey(pk)
	crtPath, keyPath := acmeCertFiles()
	_ = writeFileAtomic(crtPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o644)
	_ = writeFileAtomic(keyPath, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kder}), 0o600)
	return nil
}

func validateACMEInput(req *ACMEConfig) error {
	req.Domain = strings.ToLower(strings.TrimSpace(req.Domain))
	req.Email = strings.TrimSpace(req.Email)
	if req.ChallengeType == "" {
		req.ChallengeType = "http-01"
	}
	if req.ChallengeType != "http-01" && req.ChallengeType != "dns-01" {
		return bad("tipo de reto ACME inválido (usa http-01 o dns-01)")
	}
	if req.Enabled || req.Domain != "" {
		if req.Domain == "" || !reRelayHost.MatchString(req.Domain) || net.ParseIP(req.Domain) != nil {
			return bad("dominio ACME inválido (debe ser un dominio DNS público, ej. minas.duckdns.org)")
		}
	}
	if req.Email != "" && (!strings.Contains(req.Email, "@") || strings.ContainsAny(req.Email, " \r\n\x00")) {
		return bad("correo de aviso ACME inválido")
	}
	return nil
}

func getACMEStatus(r *http.Request) (any, error) {
	acmeMu.Lock()
	c := loadACMEConfig()
	issuing := acmeIssuing
	acmeMu.Unlock()
	_, active := loadACMECertIfValid()
	return H{
		"config":        c,
		"certActive":    active,
		"issuing":       issuing,
		"ddnsHostname":  currentDDNSHost(),
		"caFingerprint": serverCertFingerprint(),
	}, nil
}

func postACMEConfig(r *http.Request) (any, error) {
	var req ACMEConfig
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	if err := validateACMEInput(&req); err != nil {
		return nil, err
	}
	acmeMu.Lock()
	prev := loadACMEConfig()
	req.LastIssue = prev.LastIssue
	req.ExpiresAt = prev.ExpiresAt
	req.LastStatus = prev.LastStatus
	req.LastError = prev.LastError
	err := saveACMEConfig(req)
	acmeMu.Unlock()
	if err != nil {
		return nil, err
	}
	return H{"ok": true, "config": req}, nil
}

func postACMEIssue(r *http.Request) (any, error) {
	var req ACMEConfig
	if r.Body != nil && r.ContentLength != 0 {
		if err := readJSON(r, &req); err != nil {
			return nil, err
		}
	}
	acmeMu.Lock()
	if acmeIssuing {
		acmeMu.Unlock()
		return nil, apiErr{409, "ya hay una emisión de certificado ACME en curso"}
	}
	cur := loadACMEConfig()
	if req.Domain == "" {
		req.Domain = cur.Domain
	}
	if req.Email == "" {
		req.Email = cur.Email
	}
	if req.ChallengeType == "" {
		req.ChallengeType = cur.ChallengeType
	}
	req.Enabled = true
	if err := validateACMEInput(&req); err != nil {
		acmeMu.Unlock()
		return nil, err
	}
	acmeIssuing = true
	_ = saveACMEConfig(req)
	acmeMu.Unlock()

	defer func() {
		acmeMu.Lock()
		acmeIssuing = false
		acmeMu.Unlock()
	}()

	exp, err := issueACMECertificate(req)
	nowStr := time.Now().Format("2006-01-02 15:04:05")

	acmeMu.Lock()
	latest := loadACMEConfig()
	if err != nil {
		safeErr := redactSecrets(err.Error())
		latest.LastStatus = "error"
		latest.LastError = safeErr
		_ = saveACMEConfig(latest)
		acmeMu.Unlock()
		return nil, bad("error emitiendo certificado Let's Encrypt: %s", safeErr)
	}
	latest.LastIssue = nowStr
	latest.ExpiresAt = exp.Format("2006-01-02 15:04:05")
	latest.LastStatus = "ok"
	latest.LastError = ""
	_ = saveACMEConfig(latest)
	acmeMu.Unlock()
	logCmd("Certificado ACME/Let's Encrypt emitido para " + req.Domain)
	return H{"ok": true, "config": latest, "fingerprint": serverCertFingerprint()}, nil
}

func postACMEDisable(r *http.Request) (any, error) {
	acmeMu.Lock()
	c := loadACMEConfig()
	c.Enabled = false
	_ = saveACMEConfig(c)
	acmeMu.Unlock()
	if caCert, caKey, err := loadOrCreateCA(); err == nil {
		_, _ = generateLeafCertSignedByCA(caCert, caKey)
	}
	return H{"ok": true, "config": c, "fingerprint": serverCertFingerprint()}, nil
}

func acmeRenewalLoop() {
	if mock {
		return
	}
	time.Sleep(5 * time.Minute)
	for {
		acmeMu.Lock()
		c := loadACMEConfig()
		needRenew := false
		if !acmeIssuing && c.Enabled && c.Domain != "" {
			needRenew = true
			if pair, ok := loadACMECertIfValid(); ok {
				if leaf, err := x509.ParseCertificate(pair.Certificate[0]); err == nil {
					if time.Until(leaf.NotAfter) > 30*24*time.Hour {
						needRenew = false
					}
				}
			}
			if needRenew {
				acmeIssuing = true
			}
		}
		acmeMu.Unlock()

		if needRenew {
			exp, err := issueACMECertificate(c)
			acmeMu.Lock()
			latest := loadACMEConfig()
			if err == nil {
				latest.LastIssue = time.Now().Format("2006-01-02 15:04:05")
				latest.ExpiresAt = exp.Format("2006-01-02 15:04:05")
				latest.LastStatus = "ok"
				latest.LastError = ""
			} else {
				latest.LastStatus = "error"
				latest.LastError = redactSecrets(err.Error())
			}
			_ = saveACMEConfig(latest)
			acmeIssuing = false
			acmeMu.Unlock()
		}
		time.Sleep(12 * time.Hour)
	}
}
