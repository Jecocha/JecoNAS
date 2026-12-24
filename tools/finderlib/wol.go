package finderlib

import (
	"errors"
	"fmt"
	"net"
	"strings"
)

// NormalizeMAC parses a colon- or hyphen-separated MAC address and rejects zero/broadcast values.
func NormalizeMAC(raw string) (string, [6]byte, error) {
	var zero [6]byte
	s := strings.TrimSpace(strings.ToLower(raw))
	if s == "" {
		return "", zero, errors.New("MAC vacía")
	}
	if strings.Contains(s, "-") && strings.Contains(s, ":") {
		return "", zero, fmt.Errorf("MAC inválida (separadores mezclados): %s", raw)
	}
	hw, err := net.ParseMAC(strings.ReplaceAll(s, "-", ":"))
	if err != nil || len(hw) != 6 {
		return "", zero, fmt.Errorf("MAC inválida: %s", raw)
	}
	if hw[0]&0x01 != 0 {
		return "", zero, errors.New("MAC multicast/broadcast no permitida")
	}
	allZero, allFF := true, true
	for _, b := range hw {
		if b != 0x00 {
			allZero = false
		}
		if b != 0xFF {
			allFF = false
		}
	}
	if allZero || allFF {
		return "", zero, errors.New("MAC nula o broadcast no permitida")
	}
	var out [6]byte
	copy(out[:], hw)
	return fmt.Sprintf("%02x:%02x:%02x:%02x:%02x:%02x", out[0], out[1], out[2], out[3], out[4], out[5]), out, nil
}

// BuildMagicPacket builds the standard 102-byte Wake-on-LAN magic packet (6x0xFF + 16xMAC).
func BuildMagicPacket(mac [6]byte) []byte {
	pkt := make([]byte, 102)
	for i := 0; i < 6; i++ {
		pkt[i] = 0xFF
	}
	for i := 0; i < 16; i++ {
		copy(pkt[6+i*6:], mac[:])
	}
	return pkt
}

// SendWakeOnLAN sends a UDP port-9 Wake-on-LAN magic packet to 255.255.255.255 and every active IPv4 subnet broadcast.
func SendWakeOnLAN(rawMAC string) error {
	_, mac, err := NormalizeMAC(rawMAC)
	if err != nil {
		return err
	}
	pkt := BuildMagicPacket(mac)
	conn, err := net.ListenPacket("udp4", ":0")
	if err != nil {
		return err
	}
	defer conn.Close()
	uc, ok := conn.(*net.UDPConn)
	if !ok {
		return errors.New("socket UDP inválido")
	}
	sent := 0
	var lastErr error
	for _, target := range LANBroadcastTargets() {
		ip := net.ParseIP(target)
		if ip == nil {
			continue
		}
		if _, werr := uc.WriteToUDP(pkt, &net.UDPAddr{IP: ip, Port: 9}); werr != nil {
			lastErr = werr
		} else {
			sent++
		}
	}
	if sent == 0 {
		if lastErr != nil {
			return lastErr
		}
		return errors.New("no se pudo enviar el paquete Wake-on-LAN")
	}
	return nil
}
