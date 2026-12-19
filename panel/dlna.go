package main

// JecoNAS DLNA — Servidor multimedia DLNA / UPnP AV 1.0 ultraligero en Go puro (0 dependencias APT/ffmpeg).
// Permite reproducir películas, series, música y fotos desde Smart TVs (LG, Samsung, Sony, VLC, Kodi).

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

type DLNAConfig struct {
	Enabled      bool     `json:"enabled"`
	FriendlyName string   `json:"friendlyName"`
	Port         int      `json:"port"`
	Folders      []string `json:"folders"`
}

var (
	dlnaMu      sync.Mutex
	dlnaOpMu    sync.Mutex
	dlnaSrv     *http.Server
	dlnaCancel  context.CancelFunc
	dlnaRunning bool
	dlnaErr     string
)

func loadDLNAConfig() DLNAConfig {
	var c DLNAConfig
	if err := loadJSON("dlna.json", &c); err != nil {
		c = DLNAConfig{
			Enabled:      false,
			FriendlyName: "JecoNAS Media",
			Port:         8200,
		}
	}
	if c.FriendlyName == "" {
		c.FriendlyName = "JecoNAS Media"
	}
	if c.Port < 1024 || c.Port > 65535 {
		c.Port = 8200
	}
	return c
}

func dlnaUDN() string {
	h := sha1.Sum([]byte("jeconas-dlna-" + getHostname()))
	x := hex.EncodeToString(h[:16])
	return fmt.Sprintf("uuid:%s-%s-%s-%s-%s", x[0:8], x[8:12], x[12:16], x[16:20], x[20:32])
}

func getDLNA(r *http.Request) (any, error) {
	dlnaMu.Lock()
	runSt := dlnaRunning
	errSt := dlnaErr
	dlnaMu.Unlock()
	return H{"config": loadDLNAConfig(), "running": runSt, "error": errSt}, nil
}

func validateDLNAPort(port int) error {
	if port < 1024 || port > 65535 {
		return bad("puerto DLNA fuera de rango (1024-65535)")
	}
	if svc, conflict := reservedNasPorts[port]; conflict && port != 8200 {
		return bad("el puerto %d está reservado para %s", port, svc)
	}
	pCfg := loadPanelPorts()
	if port == pCfg.HTTPPort || port == pCfg.HTTPSPort {
		return bad("el puerto %d está en uso por el panel web", port)
	}
	wd := loadWebDAVConfig()
	if wd.Enabled && port == wd.Port {
		return bad("el puerto %d está en uso por WebDAV", port)
	}
	return nil
}

func dlnaSecHeadersMW(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; media-src 'self'; img-src 'self'")
		next.ServeHTTP(w, r)
	})
}

func postDLNA(r *http.Request) (any, error) {
	var req DLNAConfig
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	req.FriendlyName = strings.TrimSpace(req.FriendlyName)
	if req.FriendlyName == "" || len(req.FriendlyName) > 48 || strings.ContainsAny(req.FriendlyName, "<>&\"'\r\n") {
		return nil, bad("nombre DLNA inválido")
	}
	if err := validateDLNAPort(req.Port); err != nil {
		return nil, err
	}
	var cleanFlds []string
	seen := map[string]bool{}
	for _, f := range req.Folders {
		p := filepath.Clean(strings.TrimSpace(f))
		if p == "" || p == "." {
			continue
		}
		if !isValidDriveFolderPath(p) {
			return nil, bad("carpeta multimedia inválida o fuera de un volumen montado: %s", p)
		}
		if !seen[p] {
			seen[p] = true
			cleanFlds = append(cleanFlds, p)
		}
	}
	if len(cleanFlds) > 16 {
		return nil, bad("máximo 16 carpetas multimedia DLNA")
	}
	req.Folders = cleanFlds
	dlnaOpMu.Lock()
	defer dlnaOpMu.Unlock()
	prev := loadDLNAConfig()
	if err := saveJSON("dlna.json", req); err != nil {
		return nil, err
	}
	if err := restartDLNAService(); err != nil {
		_ = saveJSON("dlna.json", prev)
		_ = restartDLNAService()
		return nil, bad("no se pudo iniciar JecoNAS DLNA en el puerto %d: %v", req.Port, err)
	}
	return H{"ok": true, "config": req}, nil
}

func startDLNAService() {
	if mock {
		return
	}
	_ = restartDLNAService()
}

func restartDLNAService() error {
	dlnaMu.Lock()
	if dlnaCancel != nil {
		dlnaCancel()
		dlnaCancel = nil
	}
	if dlnaSrv != nil {
		_ = dlnaSrv.Close()
		dlnaSrv = nil
	}
	dlnaRunning = false
	dlnaErr = ""
	cfg := loadDLNAConfig()
	if !cfg.Enabled || mock {
		dlnaMu.Unlock()
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	dlnaCancel = cancel

	mux := http.NewServeMux()
	mux.HandleFunc("/dlna/device.xml", dlnaDeviceXML)
	mux.HandleFunc("/dlna/cds.xml", dlnaCDSXML)
	mux.HandleFunc("/dlna/cms.xml", dlnaCMSXML)
	mux.HandleFunc("/dlna/control/cds", dlnaControlCDS)
	mux.HandleFunc("/dlna/control/cms", dlnaControlCMS)
	mux.HandleFunc("/dlna/media/", dlnaServeMedia)

	ln, err := net.Listen("tcp", fmt.Sprintf(":%d", cfg.Port))
	if err != nil {
		log.Printf("JecoNAS DLNA: error listen :%d: %v", cfg.Port, err)
		dlnaErr = err.Error()
		cancel()
		dlnaCancel = nil
		dlnaMu.Unlock()
		return err
	}
	srv := &http.Server{
		Handler:           dlnaSecHeadersMW(mux),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    1 << 16,
	}
	dlnaSrv = srv
	dlnaRunning = true
	dlnaMu.Unlock()

	go func() {
		log.Printf("JecoNAS DLNA activo en :%d (%s)", cfg.Port, cfg.FriendlyName)
		if sErr := srv.Serve(ln); sErr != nil && sErr != http.ErrServerClosed {
			log.Printf("JecoNAS DLNA detenido con error: %v", sErr)
			dlnaMu.Lock()
			if dlnaSrv == srv {
				dlnaRunning = false
				dlnaErr = sErr.Error()
			}
			dlnaMu.Unlock()
			return
		}
		dlnaMu.Lock()
		if dlnaSrv == srv {
			dlnaRunning = false
		}
		dlnaMu.Unlock()
	}()
	go dlnaSSDPLoop(ctx, cfg)
	return nil
}

func dlnaSSDPLoop(ctx context.Context, cfg DLNAConfig) {
	addr, err := net.ResolveUDPAddr("udp4", "239.255.255.250:1900")
	if err != nil {
		return
	}
	ifi, lanIP := primaryLANIfaceAndIP()
	conn, err := net.ListenMulticastUDP("udp4", ifi, addr)
	if err != nil {
		return
	}
	defer conn.Close()
	go func() {
		<-ctx.Done()
		_ = conn.Close()
	}()

	udn := dlnaUDN()
	sendAlive := func() {
		_, ip := primaryLANIfaceAndIP()
		if ip == nil {
			ip = lanIP
		}
		if ip == nil {
			return
		}
		loc := fmt.Sprintf("http://%s:%d/dlna/device.xml", ip.String(), cfg.Port)
		for _, nt := range []string{"upnp:rootdevice", udn, "urn:schemas-upnp-org:device:MediaServer:1", "urn:schemas-upnp-org:service:ContentDirectory:1"} {
			msg := fmt.Sprintf("NOTIFY * HTTP/1.1\r\nHOST: 239.255.255.250:1900\r\nCACHE-CONTROL: max-age=1800\r\nLOCATION: %s\r\nNT: %s\r\nNTS: ssdp:alive\r\nSERVER: Linux/6.18 UPnP/1.0 JecoNAS-DLNA/1.0\r\nUSN: %s::%s\r\n\r\n", loc, nt, udn, nt)
			_, _ = conn.WriteToUDP([]byte(msg), addr)
		}
	}
	sendAlive()
	go func() {
		tk := time.NewTicker(90 * time.Second)
		defer tk.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tk.C:
				sendAlive()
			}
		}
	}()

	buf := make([]byte, 2048)
	for {
		n, src, err := conn.ReadFromUDP(buf)
		if err != nil {
			return
		}
		req := string(buf[:n])
		if !strings.HasPrefix(req, "M-SEARCH") {
			continue
		}
		if !strings.Contains(req, "ssdp:all") && !strings.Contains(req, "upnp:rootdevice") &&
			!strings.Contains(req, "MediaServer:1") && !strings.Contains(req, "ContentDirectory:1") {
			continue
		}
		_, ip := primaryLANIfaceAndIP()
		if ip == nil {
			ip = lanIP
		}
		if ip == nil {
			continue
		}
		loc := fmt.Sprintf("http://%s:%d/dlna/device.xml", ip.String(), cfg.Port)
		resp := fmt.Sprintf("HTTP/1.1 200 OK\r\nCACHE-CONTROL: max-age=1800\r\nEXT:\r\nLOCATION: %s\r\nSERVER: Linux/6.18 UPnP/1.0 JecoNAS-DLNA/1.0\r\nST: urn:schemas-upnp-org:device:MediaServer:1\r\nUSN: %s::urn:schemas-upnp-org:device:MediaServer:1\r\n\r\n", loc, udn)
		_, _ = conn.WriteToUDP([]byte(resp), src)
	}
}

func xmlEsc(s string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

func dlnaDeviceXML(w http.ResponseWriter, r *http.Request) {
	cfg := loadDLNAConfig()
	w.Header().Set("Content-Type", "text/xml; charset=utf-8")
	fmt.Fprintf(w, `<?xml version="1.0" encoding="utf-8"?>
<root xmlns="urn:schemas-upnp-org:device-1-0">
  <specVersion><major>1</major><minor>0</minor></specVersion>
  <device>
    <deviceType>urn:schemas-upnp-org:device:MediaServer:1</deviceType>
    <friendlyName>%s</friendlyName>
    <manufacturer>JecoNAS</manufacturer>
    <modelName>JecoNAS DLNA</modelName>
    <UDN>%s</UDN>
    <serviceList>
      <service>
        <serviceType>urn:schemas-upnp-org:service:ContentDirectory:1</serviceType>
        <serviceId>urn:upnp-org:serviceId:ContentDirectory</serviceId>
        <SCPDURL>/dlna/cds.xml</SCPDURL>
        <controlURL>/dlna/control/cds</controlURL>
        <eventSubURL>/dlna/event/cds</eventSubURL>
      </service>
      <service>
        <serviceType>urn:schemas-upnp-org:service:ConnectionManager:1</serviceType>
        <serviceId>urn:upnp-org:serviceId:ConnectionManager</serviceId>
        <SCPDURL>/dlna/cms.xml</SCPDURL>
        <controlURL>/dlna/control/cms</controlURL>
        <eventSubURL>/dlna/event/cms</eventSubURL>
      </service>
    </serviceList>
  </device>
</root>`, xmlEsc(cfg.FriendlyName), dlnaUDN())
}

func dlnaCDSXML(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/xml; charset=utf-8")
	_, _ = w.Write([]byte(`<?xml version="1.0" encoding="utf-8"?>
<scpd xmlns="urn:schemas-upnp-org:service-1-0"><specVersion><major>1</major><minor>0</minor></specVersion>
<actionList>
<action><name>Browse</name><argumentList>
<argument><name>ObjectID</name><direction>in</direction><relatedStateVariable>A_ARG_TYPE_ObjectID</relatedStateVariable></argument>
<argument><name>BrowseFlag</name><direction>in</direction><relatedStateVariable>A_ARG_TYPE_BrowseFlag</relatedStateVariable></argument>
<argument><name>Filter</name><direction>in</direction><relatedStateVariable>A_ARG_TYPE_Filter</relatedStateVariable></argument>
<argument><name>StartingIndex</name><direction>in</direction><relatedStateVariable>A_ARG_TYPE_Index</relatedStateVariable></argument>
<argument><name>RequestedCount</name><direction>in</direction><relatedStateVariable>A_ARG_TYPE_Count</relatedStateVariable></argument>
<argument><name>SortCriteria</name><direction>in</direction><relatedStateVariable>A_ARG_TYPE_SortCriteria</relatedStateVariable></argument>
<argument><name>Result</name><direction>out</direction><relatedStateVariable>A_ARG_TYPE_Result</relatedStateVariable></argument>
<argument><name>NumberReturned</name><direction>out</direction><relatedStateVariable>A_ARG_TYPE_Count</relatedStateVariable></argument>
<argument><name>TotalMatches</name><direction>out</direction><relatedStateVariable>A_ARG_TYPE_Count</relatedStateVariable></argument>
<argument><name>UpdateID</name><direction>out</direction><relatedStateVariable>A_ARG_TYPE_UpdateID</relatedStateVariable></argument>
</argumentList></action>
<action><name>GetSystemUpdateID</name><argumentList><argument><name>Id</name><direction>out</direction><relatedStateVariable>SystemUpdateID</relatedStateVariable></argument></argumentList></action>
<action><name>GetSearchCapabilities</name><argumentList><argument><name>SearchCaps</name><direction>out</direction><relatedStateVariable>SearchCapabilities</relatedStateVariable></argument></argumentList></action>
<action><name>GetSortCapabilities</name><argumentList><argument><name>SortCaps</name><direction>out</direction><relatedStateVariable>SortCapabilities</relatedStateVariable></argument></argumentList></action>
</actionList><serviceStateTable>
<stateVariable sendEvents="no"><name>A_ARG_TYPE_ObjectID</name><dataType>string</dataType></stateVariable>
<stateVariable sendEvents="no"><name>A_ARG_TYPE_Result</name><dataType>string</dataType></stateVariable>
<stateVariable sendEvents="no"><name>A_ARG_TYPE_BrowseFlag</name><dataType>string</dataType></stateVariable>
<stateVariable sendEvents="no"><name>A_ARG_TYPE_Filter</name><dataType>string</dataType></stateVariable>
<stateVariable sendEvents="no"><name>A_ARG_TYPE_SortCriteria</name><dataType>string</dataType></stateVariable>
<stateVariable sendEvents="no"><name>A_ARG_TYPE_Index</name><dataType>ui4</dataType></stateVariable>
<stateVariable sendEvents="no"><name>A_ARG_TYPE_Count</name><dataType>ui4</dataType></stateVariable>
<stateVariable sendEvents="no"><name>A_ARG_TYPE_UpdateID</name><dataType>ui4</dataType></stateVariable>
<stateVariable sendEvents="yes"><name>SystemUpdateID</name><dataType>ui4</dataType></stateVariable>
<stateVariable sendEvents="no"><name>SearchCapabilities</name><dataType>string</dataType></stateVariable>
<stateVariable sendEvents="no"><name>SortCapabilities</name><dataType>string</dataType></stateVariable>
</serviceStateTable></scpd>`))
}

func dlnaCMSXML(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/xml; charset=utf-8")
	_, _ = w.Write([]byte(`<?xml version="1.0" encoding="utf-8"?><scpd xmlns="urn:schemas-upnp-org:service-1-0"><specVersion><major>1</major><minor>0</minor></specVersion><actionList><action><name>GetProtocolInfo</name><argumentList><argument><name>Source</name><direction>out</direction><relatedStateVariable>SourceProtocolInfo</relatedStateVariable></argument><argument><name>Sink</name><direction>out</direction><relatedStateVariable>SinkProtocolInfo</relatedStateVariable></argument></argumentList></action></actionList><serviceStateTable><stateVariable sendEvents="yes"><name>SourceProtocolInfo</name><dataType>string</dataType></stateVariable><stateVariable sendEvents="yes"><name>SinkProtocolInfo</name><dataType>string</dataType></stateVariable></serviceStateTable></scpd>`))
}

func dlnaControlCMS(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/xml; charset=utf-8")
	_, _ = w.Write([]byte(`<?xml version="1.0" encoding="utf-8"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" s:encodingStyle="http://schemas.xmlsoap.org/soap/encoding/"><s:Body><u:GetProtocolInfoResponse xmlns:u="urn:schemas-upnp-org:service:ConnectionManager:1"><Source>http-get:*:video/mp4:*,http-get:*:video/x-matroska:*,http-get:*:video/x-msvideo:*,http-get:*:audio/mpeg:*,http-get:*:audio/flac:*,http-get:*:image/jpeg:*,http-get:*:image/png:*</Source><Sink></Sink></u:GetProtocolInfoResponse></s:Body></s:Envelope>`))
}

func mediaMimeAndClass(name string) (string, string) {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".mp4", ".m4v":
		return "video/mp4", "object.item.videoItem"
	case ".mkv":
		return "video/x-matroska", "object.item.videoItem"
	case ".avi":
		return "video/x-msvideo", "object.item.videoItem"
	case ".mov":
		return "video/quicktime", "object.item.videoItem"
	case ".webm":
		return "video/webm", "object.item.videoItem"
	case ".ts", ".m2ts":
		return "video/mp2t", "object.item.videoItem"
	case ".mp3":
		return "audio/mpeg", "object.item.audioItem.musicTrack"
	case ".flac":
		return "audio/flac", "object.item.audioItem.musicTrack"
	case ".wav":
		return "audio/wav", "object.item.audioItem.musicTrack"
	case ".m4a":
		return "audio/mp4", "object.item.audioItem.musicTrack"
	case ".ogg":
		return "audio/ogg", "object.item.audioItem.musicTrack"
	case ".jpg", ".jpeg":
		return "image/jpeg", "object.item.imageItem.photo"
	case ".png":
		return "image/png", "object.item.imageItem.photo"
	case ".webp":
		return "image/webp", "object.item.imageItem.photo"
	}
	return "", ""
}

func extractXMLTag(body, tag string) string {
	open := "<" + tag + ">"
	close := "</" + tag + ">"
	i := strings.Index(body, open)
	if i < 0 {
		return ""
	}
	j := strings.Index(body[i+len(open):], close)
	if j < 0 {
		return ""
	}
	return strings.TrimSpace(body[i+len(open) : i+len(open)+j])
}

func resolveDLNAObject(cfg DLNAConfig, objID string) (int, string, string, error) {
	// objID format: "0" (root) or "<idx>" or "<idx>/<relpath>"
	parts := strings.SplitN(objID, "/", 2)
	idx, err := strconv.Atoi(parts[0])
	if err != nil || idx < 1 || idx > len(cfg.Folders) {
		return 0, "", "", fmt.Errorf("invalid root idx")
	}
	rootPath := cfg.Folders[idx-1]
	rootReal, err := filepath.EvalSymlinks(rootPath)
	if err != nil {
		return 0, "", "", err
	}
	if len(parts) == 1 || parts[1] == "" {
		return idx, rootReal, "", nil
	}
	full, cleanRel, err := resolveDriveFile(rootReal, parts[1])
	if err != nil {
		return 0, "", "", err
	}
	return idx, full, cleanRel, nil
}

func dlnaControlCDS(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(io.LimitReader(r.Body, 64<<10))
	body := string(raw)
	action := r.Header.Get("SOAPACTION")
	w.Header().Set("Content-Type", "text/xml; charset=utf-8")

	if strings.Contains(action, "GetSystemUpdateID") {
		_, _ = w.Write([]byte(`<?xml version="1.0" encoding="utf-8"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" s:encodingStyle="http://schemas.xmlsoap.org/soap/encoding/"><s:Body><u:GetSystemUpdateIDResponse xmlns:u="urn:schemas-upnp-org:service:ContentDirectory:1"><Id>1</Id></u:GetSystemUpdateIDResponse></s:Body></s:Envelope>`))
		return
	}
	if strings.Contains(action, "GetSearchCapabilities") {
		_, _ = w.Write([]byte(`<?xml version="1.0" encoding="utf-8"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" s:encodingStyle="http://schemas.xmlsoap.org/soap/encoding/"><s:Body><u:GetSearchCapabilitiesResponse xmlns:u="urn:schemas-upnp-org:service:ContentDirectory:1"><SearchCaps></SearchCaps></u:GetSearchCapabilitiesResponse></s:Body></s:Envelope>`))
		return
	}
	if strings.Contains(action, "GetSortCapabilities") {
		_, _ = w.Write([]byte(`<?xml version="1.0" encoding="utf-8"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" s:encodingStyle="http://schemas.xmlsoap.org/soap/encoding/"><s:Body><u:GetSortCapabilitiesResponse xmlns:u="urn:schemas-upnp-org:service:ContentDirectory:1"><SortCaps></SortCaps></u:GetSortCapabilitiesResponse></s:Body></s:Envelope>`))
		return
	}

	cfg := loadDLNAConfig()
	objID := extractXMLTag(body, "ObjectID")
	if objID == "" {
		objID = "0"
	}
	flag := extractXMLTag(body, "BrowseFlag")
	startIdx, _ := strconv.Atoi(extractXMLTag(body, "StartingIndex"))
	reqCount, _ := strconv.Atoi(extractXMLTag(body, "RequestedCount"))
	if reqCount <= 0 || reqCount > 500 {
		reqCount = 200
	}

	host := r.Host
	if host == "" {
		_, ip := primaryLANIfaceAndIP()
		if ip != nil { host = fmt.Sprintf("%s:%d", ip.String(), cfg.Port) }
	}

	var entries []string
	if flag == "BrowseMetadata" {
		if objID == "0" {
			entries = append(entries, fmt.Sprintf(`<container id="0" parentID="-1" restricted="1"><dc:title>%s</dc:title><upnp:class>object.container.storageFolder</upnp:class></container>`, xmlEsc(cfg.FriendlyName)))
		} else if _, full, _, err := resolveDLNAObject(cfg, objID); err == nil {
			entries = append(entries, fmt.Sprintf(`<container id="%s" parentID="0" restricted="1"><dc:title>%s</dc:title><upnp:class>object.container.storageFolder</upnp:class></container>`, xmlEsc(objID), xmlEsc(filepath.Base(full))))
		}
	} else if objID == "0" {
		for i, f := range cfg.Folders {
			entries = append(entries, fmt.Sprintf(`<container id="%d" parentID="0" restricted="1"><dc:title>%s</dc:title><upnp:class>object.container.storageFolder</upnp:class></container>`, i+1, xmlEsc(filepath.Base(f))))
		}
	} else if idx, full, rel, err := resolveDLNAObject(cfg, objID); err == nil {
		if ds, err := os.ReadDir(full); err == nil {
			sort.Slice(ds, func(i, j int) bool { return ds[i].Name() < ds[j].Name() })
			for _, d := range ds {
				nm := d.Name()
				if strings.HasPrefix(nm, ".") || d.Type()&os.ModeSymlink != 0 {
					continue
				}
				childRel := nm
				if rel != "" {
					childRel = rel + "/" + nm
				}
				childID := fmt.Sprintf("%d/%s", idx, childRel)
				if d.IsDir() {
					entries = append(entries, fmt.Sprintf(`<container id="%s" parentID="%s" restricted="1"><dc:title>%s</dc:title><upnp:class>object.container.storageFolder</upnp:class></container>`, xmlEsc(childID), xmlEsc(objID), xmlEsc(nm)))
				} else if mime, cls := mediaMimeAndClass(nm); mime != "" {
					info, err := d.Info()
					if err != nil {
						continue
					}
					mediaURL := fmt.Sprintf("http://%s/dlna/media/%d/%s", host, idx, escapeDLNAPath(childRel))
					entries = append(entries, fmt.Sprintf(`<item id="%s" parentID="%s" restricted="1"><dc:title>%s</dc:title><upnp:class>%s</upnp:class><res size="%d" protocolInfo="http-get:*:%s:DLNA.ORG_OP=01">%s</res></item>`,
						xmlEsc(childID), xmlEsc(objID), xmlEsc(nm), cls, info.Size(), mime, xmlEsc(mediaURL)))
				}
			}
		}
	}

	total := len(entries)
	if startIdx < 0 {
		startIdx = 0
	}
	if startIdx > total {
		startIdx = total
	}
	endIdx := startIdx + reqCount
	if endIdx > total {
		endIdx = total
	}
	slice := entries[startIdx:endIdx]
	didl := `<DIDL-Lite xmlns="urn:schemas-upnp-org:metadata-1-0/DIDL-Lite/" xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:upnp="urn:schemas-upnp-org:metadata-1-0/upnp/">` + strings.Join(slice, "") + `</DIDL-Lite>`

	fmt.Fprintf(w, `<?xml version="1.0" encoding="utf-8"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" s:encodingStyle="http://schemas.xmlsoap.org/soap/encoding/"><s:Body><u:BrowseResponse xmlns:u="urn:schemas-upnp-org:service:ContentDirectory:1"><Result>%s</Result><NumberReturned>%d</NumberReturned><TotalMatches>%d</TotalMatches><UpdateID>1</UpdateID></u:BrowseResponse></s:Body></s:Envelope>`,
		xmlEsc(didl), len(slice), total)
}

func dlnaServeMedia(w http.ResponseWriter, r *http.Request) {
	cfg := loadDLNAConfig()
	if !cfg.Enabled {
		http.NotFound(w, r)
		return
	}
	tail := strings.TrimPrefix(r.URL.Path, "/dlna/media/")
	_, full, _, err := resolveDLNAObject(cfg, tail)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	mime, _ := mediaMimeAndClass(full)
	if mime == "" {
		http.NotFound(w, r)
		return
	}
	f, err := os.OpenFile(full, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", mime)
	w.Header().Set("transferMode.dlna.org", "Streaming")
	w.Header().Set("contentFeatures.dlna.org", "DLNA.ORG_OP=01;DLNA.ORG_CI=0")
	http.ServeContent(w, r, filepath.Base(full), st.ModTime(), f)
}


func escapeDLNAPath(rel string) string {
	segs := strings.Split(rel, "/")
	for i, sg := range segs {
		segs[i] = url.PathEscape(sg)
	}
	return strings.Join(segs, "/")
}
