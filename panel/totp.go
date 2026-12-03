package main

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	qrcode "github.com/skip2/go-qrcode"
)

// ================================================================ 2FA TOTP (RFC 6238)

func generateTOTPSecret() (string, error) {
	b := make([]byte, 20)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(b), nil
}

func totpCodeAt(secret string, step int64) (string, bool) {
	clean := strings.ToUpper(strings.TrimSpace(strings.ReplaceAll(secret, " ", "")))
	key, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(clean)
	if err != nil || len(key) == 0 {
		return "", false
	}
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], uint64(step))
	mac := hmac.New(sha1.New, key)
	_, _ = mac.Write(msg[:])
	sum := mac.Sum(nil)
	off := sum[len(sum)-1] & 0x0f
	bin := (uint32(sum[off]&0x7f) << 24) |
		(uint32(sum[off+1]) << 16) |
		(uint32(sum[off+2]) << 8) |
		uint32(sum[off+3])
	return fmt.Sprintf("%06d", bin%1000000), true
}

func verifyTOTPWithWindow(secret, code string, now time.Time, lastStep int64) (int64, bool) {
	c := strings.TrimSpace(strings.ReplaceAll(code, " ", ""))
	if len(c) != 6 {
		return 0, false
	}
	cur := now.Unix() / 30
	for _, delta := range []int64{-1, 0, 1} {
		st := cur + delta
		if st <= lastStep {
			continue
		}
		want, ok := totpCodeAt(secret, st)
		if !ok {
			return 0, false
		}
		if subtle.ConstantTimeCompare([]byte(c), []byte(want)) == 1 {
			return st, true
		}
	}
	return 0, false
}

func hashRecoveryCode(saltHex, code string) string {
	norm := strings.ToUpper(strings.TrimSpace(strings.ReplaceAll(code, "-", "")))
	h := sha256.Sum256([]byte(saltHex + ":" + norm))
	return saltHex + "$" + hex.EncodeToString(h[:])
}

func generateRecoveryCodes(count int) (plain []string, hashed []string, err error) {
	const alpha = "23456789ABCDEFGHJKLMNPQRSTUVWXYZ"
	for i := 0; i < count; i++ {
		raw := make([]byte, 8)
		if _, err := rand.Read(raw); err != nil {
			return nil, nil, err
		}
		var buf [8]byte
		for j := 0; j < 8; j++ {
			buf[j] = alpha[int(raw[j])%len(alpha)]
		}
		p := string(buf[:4]) + "-" + string(buf[4:])
		saltB := make([]byte, 8)
		if _, err := rand.Read(saltB); err != nil {
			return nil, nil, err
		}
		plain = append(plain, p)
		hashed = append(hashed, hashRecoveryCode(hex.EncodeToString(saltB), p))
	}
	return plain, hashed, nil
}

func verifyAndConsumeTOTPOrRecovery(code string) bool {
	code = strings.TrimSpace(code)
	if code == "" {
		return false
	}
	authMu.Lock()
	defer authMu.Unlock()
	if !auth.TOTPEnabled || auth.TOTPSecret == "" {
		return false
	}
	if st, ok := verifyTOTPWithWindow(auth.TOTPSecret, code, time.Now(), auth.TOTPLastStep); ok {
		next := auth
		next.TOTPLastStep = st
		if saveJSON("auth.json", next) == nil {
			auth = next
		}
		return true
	}
	// Comprobar códigos de recuperación de un solo uso
	for i, stored := range auth.TOTPRecoveryHashes {
		parts := strings.SplitN(stored, "$", 2)
		if len(parts) != 2 {
			continue
		}
		want := hashRecoveryCode(parts[0], code)
		if subtle.ConstantTimeCompare([]byte(want), []byte(stored)) == 1 {
			next := auth
			next.TOTPRecoveryHashes = append(append([]string(nil), auth.TOTPRecoveryHashes[:i]...), auth.TOTPRecoveryHashes[i+1:]...)
			if saveJSON("auth.json", next) == nil {
				auth = next
			}
			return true
		}
	}
	return false
}

func get2FAStatus(r *http.Request) (any, error) {
	authMu.Lock()
	defer authMu.Unlock()
	return H{
		"enabled":       auth.TOTPEnabled,
		"recoveryCount": len(auth.TOTPRecoveryHashes),
		"user":          auth.User,
	}, nil
}

func post2FASetup(r *http.Request) (any, error) {
	sec, err := generateTOTPSecret()
	if err != nil {
		return nil, err
	}
	authMu.Lock()
	user := auth.User
	if user == "" {
		user = "admin"
	}
	next := auth
	next.TOTPPendingSecret = sec
	if err := saveJSON("auth.json", next); err != nil {
		authMu.Unlock()
		return nil, err
	}
	auth = next
	authMu.Unlock()

	host := getHostname()
	issuer := "JecoNAS (" + host + ")"
	otpURI := fmt.Sprintf("otpauth://totp/%s:%s?secret=%s&issuer=%s&algorithm=SHA1&digits=6&period=30",
		url.PathEscape(issuer), url.PathEscape(user), sec, url.QueryEscape(issuer))
	png, err := qrcode.Encode(otpURI, qrcode.Medium, 220)
	if err != nil {
		return nil, err
	}
	return H{
		"ok":     true,
		"secret": sec,
		"uri":    otpURI,
		"qrPng":  "data:image/png;base64," + base64.StdEncoding.EncodeToString(png),
	}, nil
}

func post2FAEnable(r *http.Request) (any, error) {
	var req struct {
		Password string `json:"password"`
		Code     string `json:"code"`
	}
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	authMu.Lock()
	uname := auth.User
	pending := auth.TOTPPendingSecret
	authMu.Unlock()
	if uname == "" {
		uname = "admin"
	}
	if !checkPassword(uname, req.Password) {
		time.Sleep(500 * time.Millisecond)
		return nil, bad("contraseña actual incorrecta")
	}
	if pending == "" {
		return nil, bad("genera primero el código QR desde 'Configurar 2FA'")
	}
	st, ok := verifyTOTPWithWindow(pending, req.Code, time.Now(), 0)
	if !ok {
		return nil, bad("código de verificación de 6 dígitos incorrecto")
	}
	plainCodes, hashedCodes, err := generateRecoveryCodes(8)
	if err != nil {
		return nil, err
	}
	authMu.Lock()
	next := auth
	next.TOTPEnabled = true
	next.TOTPSecret = pending
	next.TOTPPendingSecret = ""
	next.TOTPLastStep = st
	next.TOTPRecoveryHashes = hashedCodes
	if err := saveJSON("auth.json", next); err != nil {
		authMu.Unlock()
		return nil, err
	}
	auth = next
	authMu.Unlock()
	return H{"ok": true, "enabled": true, "recoveryCodes": plainCodes}, nil
}

func post2FADisable(r *http.Request) (any, error) {
	var req struct {
		Password string `json:"password"`
		Code     string `json:"code"`
	}
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	authMu.Lock()
	uname := auth.User
	enabled := auth.TOTPEnabled
	authMu.Unlock()
	if !enabled {
		return H{"ok": true, "enabled": false}, nil
	}
	if uname == "" {
		uname = "admin"
	}
	if !checkPassword(uname, req.Password) {
		time.Sleep(500 * time.Millisecond)
		return nil, bad("contraseña actual incorrecta")
	}
	if !verifyAndConsumeTOTPOrRecovery(req.Code) {
		time.Sleep(500 * time.Millisecond)
		return nil, bad("código 2FA o de recuperación incorrecto")
	}
	authMu.Lock()
	next := auth
	next.TOTPEnabled = false
	next.TOTPSecret = ""
	next.TOTPPendingSecret = ""
	next.TOTPLastStep = 0
	next.TOTPRecoveryHashes = nil
	if err := saveJSON("auth.json", next); err != nil {
		authMu.Unlock()
		return nil, err
	}
	auth = next
	authMu.Unlock()
	return H{"ok": true, "enabled": false}, nil
}
