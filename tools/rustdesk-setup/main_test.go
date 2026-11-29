package main

import (
	"fmt"
	"net"
	"time"
	"strings"
	"testing"
)

func TestTrailerParseRoundTrip(t *testing.T) {
	jsonPayload := `{"host":"192.168.1.50","relay":"192.168.1.50","key":"AbCdEfGhIjKlMnOpQrStUvWxYz0123456789+/ABCD=","configString":"xYz"}`
	fakeExe := append([]byte("MZ\x90\x00fake-pe-binary"), []byte(fmt.Sprintf("%s%s%s%08x\n", trailerBegin, jsonPayload, trailerEndPref, len(jsonPayload)))...)
	got, err := parseTrailer(fakeExe)
	if err != nil {
		t.Fatalf("parseTrailer failed: %v", err)
	}
	if got.Host != "192.168.1.50" || got.Key != "AbCdEfGhIjKlMnOpQrStUvWxYz0123456789+/ABCD=" || got.ConfigString != "xYz" {
		t.Fatalf("unexpected parsed config: %#v", got)
	}
}

func TestEncodeAndValidateConfig(t *testing.T) {
	cfg := EmbeddedConfig{Host: "nas.midominio.com:21120", Key: "AbCdEfGhIjKlMnOpQrStUvWxYz0123456789+/ABCD="}
	if err := validateConfig(&cfg); err != nil {
		t.Fatalf("validateConfig valid failed: %v", err)
	}
	if cfg.Relay != cfg.Host || cfg.ConfigString == "" {
		t.Fatalf("unexpected normalized config: %#v", cfg)
	}

	bad := EmbeddedConfig{Host: "192.168.1.1;calc.exe", Key: "abc"}
	if err := validateConfig(&bad); err == nil {
		t.Fatal("expected shell metacharacter host rejected")
	}
}

func TestMergeRustDeskTOMLPreservesOtherKeys(t *testing.T) {
	existing := "rendevous_servers = []\r\n[options]\r\nallow-remote-config-modification = 'Y'\r\ncustom-rendezvous-server = 'old.host'\r\nother-opt = 'keep'\r\n"
	out := mergeRustDeskTOML(existing, "nas.local", "nas.local", "PubKey123=")
	if !strings.Contains(out, "allow-remote-config-modification = 'Y'") || !strings.Contains(out, "other-opt = 'keep'") {
		t.Fatalf("lost existing options in TOML:\n%s", out)
	}
	if !strings.Contains(out, "custom-rendezvous-server = 'nas.local'") || !strings.Contains(out, "relay-server = 'nas.local'") || !strings.Contains(out, "key = 'PubKey123='") {
		t.Fatalf("missing updated RustDesk fields:\n%s", out)
	}
	if strings.Contains(out, "old.host") {
		t.Fatalf("old host still present:\n%s", out)
	}
}

func TestExtractEndpointAddrAndReachability(t *testing.T) {
	if got := extractEndpointAddr("nas.example.com", 21116); got != "nas.example.com:21116" {
		t.Fatalf("unexpected default port addr: %s", got)
	}
	if got := extractEndpointAddr("nas.example.com:21120", 21116); got != "nas.example.com:21120" {
		t.Fatalf("custom port lost: %s", got)
	}

	ln1, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln1.Close()
	ln2, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln2.Close()

	idOK, relOK, msg := testServerReachability(ln1.Addr().String(), ln2.Addr().String(), time.Second)
	if !idOK || !relOK || !strings.Contains(msg, "verificada") {
		t.Fatalf("expected reachable TCP endpoints: id=%v rel=%v msg=%s", idOK, relOK, msg)
	}

	// Unreachable closed port
	_ = ln2.Close()
	idOK2, relOK2, msg2 := testServerReachability(ln1.Addr().String(), ln2.Addr().String(), 500*time.Millisecond)
	if !idOK2 || relOK2 || !strings.Contains(msg2, "SIN RESPUESTA") {
		t.Fatalf("expected partial failure summary: id=%v rel=%v msg=%s", idOK2, relOK2, msg2)
	}
}
