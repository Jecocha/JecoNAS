package main

import (
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// ================================================================ PUERTOS HTTP / HTTPS DEL PANEL

type PanelPortsConf struct {
	HTTPPort  int `json:"httpPort"`
	HTTPSPort int `json:"httpsPort"`
}

var (
	portsMu          sync.Mutex
	reservedNasPorts = map[int]string{
		21: "FTP", 22: "SSH/SFTP", 53: "DNS", 67: "DHCP", 68: "DHCP",
		111: "RPC/NFS", 137: "NetBIOS", 138: "NetBIOS", 139: "Samba", 445: "Samba SMB",
		873: "Rsync", 1900: "DLNA SSDP", 2049: "NFS", 3493: "SAI/NUT", 5353: "mDNS",
		5600: "AirDC++", 8200: "JecoNAS DLNA", 9091: "Transmission",
		21115: "RustDesk", 21116: "RustDesk", 21117: "RustDesk", 21118: "RustDesk", 21119: "RustDesk",
		51413: "Transmission P2P", 51820: "WireGuard", 57750: "JecoNAS Finder",
	}
)

func loadPanelPorts() PanelPortsConf {
	var c PanelPortsConf
	if err := loadJSON("panel-ports.json", &c); err != nil {
		return PanelPortsConf{HTTPPort: 80, HTTPSPort: 443}
	}
	if c.HTTPPort == 0 {
		c.HTTPPort = 80
	}
	if c.HTTPSPort == 0 {
		c.HTTPSPort = 443
	}
	return c
}

func effectivePanelListenAddrs(flagHTTP, flagTLS string) (string, string) {
	if mock {
		return flagHTTP, flagTLS
	}
	c := loadPanelPorts()
	hAddr := fmt.Sprintf(":%d", c.HTTPPort)
	tAddr := ""
	if flagTLS != "" {
		tAddr = fmt.Sprintf(":%d", c.HTTPSPort)
	}
	return hAddr, tAddr
}

func isValidPanelPort(p int, allow80, allow443 bool) error {
	if (p == 80 && allow80) || (p == 443 && allow443) || (p >= 1024 && p <= 65535) {
		if svc, badPort := reservedNasPorts[p]; badPort {
			return bad("el puerto %d está reservado para %s", p, svc)
		}
		return nil
	}
	return bad("puerto %d no permitido (usa el estándar o un puerto entre 1024 y 65535)", p)
}

func validatePanelPorts(httpPort, httpsPort int, webdavPort int) error {
	if err := isValidPanelPort(httpPort, true, false); err != nil {
		return err
	}
	if err := isValidPanelPort(httpsPort, false, true); err != nil {
		return err
	}
	if httpPort == httpsPort {
		return bad("el puerto HTTP y HTTPS no pueden ser iguales")
	}
	if webdavPort > 0 && (httpPort == webdavPort || httpsPort == webdavPort) {
		return bad("el puerto %d ya está en uso por WebDAV", webdavPort)
	}
	return nil
}

func getPanelPorts(r *http.Request) (any, error) {
	portsMu.Lock()
	c := loadPanelPorts()
	portsMu.Unlock()
	return H{"config": c, "httpPort": c.HTTPPort, "httpsPort": c.HTTPSPort}, nil
}

func postPanelPorts(r *http.Request) (any, error) {
	var req PanelPortsConf
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	wd := loadWebDAVConfig()
	wdPort := 0
	if wd.Enabled {
		wdPort = wd.Port
	}
	if err := validatePanelPorts(req.HTTPPort, req.HTTPSPort, wdPort); err != nil {
		return nil, err
	}

	portsMu.Lock()
	prev := loadPanelPorts()
	if !mock {
		if req.HTTPPort != prev.HTTPPort {
			ln, err := net.Listen("tcp", fmt.Sprintf(":%d", req.HTTPPort))
			if err != nil {
				portsMu.Unlock()
				return nil, bad("el puerto HTTP %d está ocupado: %v", req.HTTPPort, err)
			}
			_ = ln.Close()
		}
		if req.HTTPSPort != prev.HTTPSPort {
			ln, err := net.Listen("tcp", fmt.Sprintf(":%d", req.HTTPSPort))
			if err != nil {
				portsMu.Unlock()
				return nil, bad("el puerto HTTPS %d está ocupado: %v", req.HTTPSPort, err)
			}
			_ = ln.Close()
		}
	}
	if err := saveJSON("panel-ports.json", req); err != nil {
		portsMu.Unlock()
		return nil, err
	}
	portsMu.Unlock()

	refreshFirewallIfEnabled()
	if req.HTTPPort != prev.HTTPPort {
		resyncPXEConfigIfActive()
	}

	host := r.Host
	if hOnly, _, err := net.SplitHostPort(host); err == nil {
		host = hOnly
	}
	host = strings.Trim(host, "[]")
	scheme := "https"
	targetPort := req.HTTPSPort
	if r.TLS == nil && mock {
		scheme = "http"
		targetPort = req.HTTPPort
	}
	hostPort := host
	if strings.Contains(hostPort, ":") {
		hostPort = "[" + hostPort + "]"
	}
	if (scheme == "https" && targetPort != 443) || (scheme == "http" && targetPort != 80) {
		hostPort = net.JoinHostPort(host, fmt.Sprintf("%d", targetPort))
	}
	newURL := fmt.Sprintf("%s://%s/", scheme, hostPort)

	if !mock && (req.HTTPPort != prev.HTTPPort || req.HTTPSPort != prev.HTTPSPort) {
		time.AfterFunc(1200*time.Millisecond, func() {
			_, _ = run("systemctl", "restart", "jeconas-panel")
		})
		return H{"ok": true, "config": req, "restarting": true, "newURL": newURL}, nil
	}
	return H{"ok": true, "config": req, "restarting": false, "newURL": newURL}, nil
}
