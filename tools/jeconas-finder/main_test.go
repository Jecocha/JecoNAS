package main

import (
	"net"
	"testing"
)

func TestFinderIPValidation(t *testing.T) {
	for _, okIP := range []string{"192.168.2.231", "10.0.0.5", "172.16.1.9", "169.254.1.2"} {
		if _, ok := isValidPrivateIPv4(okIP); !ok {
			t.Fatalf("expected %s valid", okIP)
		}
	}
	for _, badIP := range []string{"", "127.0.0.1", "8.8.8.8", "not-an-ip", `192.168.1.1\..\..\evil`} {
		if _, ok := isValidPrivateIPv4(badIP); ok {
			t.Fatalf("expected %s rejected", badIP)
		}
	}
}

func TestParseMDNSJeconasResponse(t *testing.T) {
	// Build minimal synthetic mDNS response with PTR -> TXT -> A
	q := encodeMDNSQuery("_jeconas._tcp.local", 12)
	_ = q
	var pkt []byte
	pkt = append(pkt, 0, 0, 0x84, 0x00, 0, 0, 0, 3, 0, 0, 0, 0)
	// RR1: PTR _jeconas._tcp.local -> nas1._jeconas._tcp.local
	addName := func(s string) {
		for _, l := range []string{} {
			_ = l
		}
		for _, seg := range splitLabels(s) {
			pkt = append(pkt, byte(len(seg)))
			pkt = append(pkt, seg...)
		}
		pkt = append(pkt, 0)
	}
	_ = net.IPv4(192, 168, 2, 10)
	addName("_jeconas._tcp.local")
	pkt = append(pkt, 0, 12, 0, 1, 0, 0, 0, 120)
	inst := encodeDNSBytes("nas1._jeconas._tcp.local")
	pkt = append(pkt, byte(len(inst)>>8), byte(len(inst)))
	pkt = append(pkt, inst...)

	addName("nas1._jeconas._tcp.local")
	pkt = append(pkt, 0, 16, 0x80, 1, 0, 0, 0, 120)
	txt := []byte("\x0fver=1.9.0+armhf\x14model=ReadyNAS RN104")
	pkt = append(pkt, byte(len(txt)>>8), byte(len(txt)))
	pkt = append(pkt, txt...)

	addName("nas1.local")
	pkt = append(pkt, 0, 1, 0x80, 1, 0, 0, 0, 120, 0, 4, 192, 168, 2, 231)

	d := parseMDNSResponse(pkt, "192.168.2.231")
	if d == nil || d.Hostname != "nas1" || d.FullVersion != "1.9.0+armhf" || d.IP != "192.168.2.231" {
		t.Fatalf("unexpected parsed mDNS device: %+v", d)
	}
}

func splitLabels(s string) []string {
	var out []string
	cur := ""
	for i := 0; i < len(s); i++ {
		if s[i] == '.' {
			if cur != "" {
				out = append(out, cur)
				cur = ""
			}
		} else {
			cur += string(s[i])
		}
	}
	if cur != "" {
		out = append(out, cur)
	}
	return out
}

func encodeDNSBytes(s string) []byte {
	var out []byte
	for _, lbl := range splitLabels(s) {
		out = append(out, byte(len(lbl)))
		out = append(out, lbl...)
	}
	return append(out, 0)
}
