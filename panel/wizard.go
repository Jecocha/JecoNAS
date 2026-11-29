package main

import (
	"fmt"
	"net"
	"net/http"
	"runtime"
	"strings"
	"time"
)

type wizardPasswordReq struct {
	Old string `json:"old"`
	New string `json:"new"`
}

type wizardSystemReq struct {
	Hostname   string `json:"hostname"`
	Timezone   string `json:"timezone"`
	NTP        bool   `json:"ntp"`
	NTPServers string `json:"ntpServers"`
}

type wizardNetworkReq struct {
	Mode       string   `json:"mode"` // keep | dhcp | static
	Iface      string   `json:"iface"`
	Address    string   `json:"address"`
	Netmask    string   `json:"netmask"`
	Gateway    string   `json:"gateway"`
	DNS        []string `json:"dns"`
	FallbackIP string   `json:"fallbackIP,omitempty"`
}

type wizardStorageReq struct {
	Mode       string   `json:"mode"` // skip | create | mount
	Name       string   `json:"name"`
	Level      string   `json:"level"`
	Devices    []string `json:"devices"`
	Confirm    string   `json:"confirm"`
	ExistingID string   `json:"existingDev"`
}

type wizardAlertsReq struct {
	Skip   bool        `json:"skip"`
	Config AlertConfig `json:"config"`
}

type wizardApplyReq struct {
	Password *wizardPasswordReq `json:"password,omitempty"`
	System   wizardSystemReq    `json:"system"`
	Network  wizardNetworkReq   `json:"network"`
	Storage  wizardStorageReq   `json:"storage"`
	Alerts   wizardAlertsReq    `json:"alerts"`
}

func prefixToNetmask(pfx int) string {
	if pfx <= 0 || pfx > 32 {
		return "255.255.255.0"
	}
	mask := net.CIDRMask(pfx, 32)
	return net.IP(mask).String()
}

func getWizardState(r *http.Request) (any, error) {
	sessData, _ := getSession(r)
	tzData, _ := getTimezone(r)
	netData, _ := getNetwork(r)
	storData, _ := getStorage(r)
	alertsData, _ := getAlerts(r)

	netMap, _ := netData.(H)
	ifaces, _ := netMap["ifaces"].([]NetIface)
	physIfaces, _ := netMap["physIfaces"].([]string)

	defaultIface := ""
	currentIP := ""
	currentMask := "255.255.255.0"
	currentGW := ""

	physSet := map[string]bool{}
	for _, pn := range physIfaces {
		physSet[pn] = true
	}
	for _, ifc := range ifaces {
		if !physSet[ifc.Name] {
			continue
		}
		if defaultIface == "" || ifc.Carrier || ifc.State == "up" {
			for _, cidr := range ifc.Addrs {
				ip, ipNet, err := net.ParseCIDR(cidr)
				if err == nil && ip != nil {
					if v4 := ip.To4(); v4 != nil && !v4.IsLoopback() {
						defaultIface = ifc.Name
						currentIP = v4.String()
						ones, _ := ipNet.Mask.Size()
						currentMask = prefixToNetmask(ones)
						break
					}
				}
			}
			if ifc.Config.Gateway != "" && currentGW == "" {
				currentGW = ifc.Config.Gateway
			}
			if defaultIface == "" {
				defaultIface = ifc.Name
			}
			if ifc.Carrier && currentIP != "" {
				break
			}
		}
	}
	if defaultIface == "" && len(physIfaces) > 0 {
		defaultIface = physIfaces[0]
	}
	if currentGW == "" {
		if routes, ok := netMap["routes"].([]map[string]any); ok && len(routes) > 0 {
			if gw, _ := routes[0]["gateway"].(string); gw != "" {
				currentGW = gw
			}
		}
	}
	lockedNet := loadBondConf().Enabled || loadBridgeConf().Enabled || loadRouterConf().Enabled

	storMap, _ := storData.(H)
	vols, _ := storMap["volumes"].([]Volume)
	sessMap, _ := sessData.(H)

	return H{
		"mustChange":  sessMap["mustChange"],
		"setupDone":   sessMap["setupDone"],
		"needsWizard": sessMap["needsWizard"],
		"platform":    platformName(),
		"arch":        runtime.GOARCH,
		"version":     Version,
		"fullVersion": fullVersion(),
		"mock":        mock,
		"system":      tzData,
		"hostname":    getHostname(),
		"network": H{
			"ifaces":              ifaces,
			"physIfaces":          physIfaces,
			"dns":                 netMap["dns"],
			"dnsConfig":           netMap["dnsConfig"],
			"defaultIface":        defaultIface,
			"currentIP":           currentIP,
			"currentNetmask":      currentMask,
			"currentGateway":      currentGW,
			"lockedByAdvancedNet": lockedNet,
		},
		"storage": H{
			"volumes":         vols,
			"free":            storMap["free"],
			"arrays":          storMap["arrays"],
			"hasExistingData": len(vols) > 0,
		},
		"alerts": alertsData,
	}, nil
}

func handleWizardApply(w http.ResponseWriter, r *http.Request) {
	var req wizardApplyReq
	if err := readJSON(r, &req); err != nil {
		writeJSON(w, 400, H{"error": err.Error()})
		return
	}

	// ---- FASE 1: Validación estricta previa (cero efectos secundarios si falla algo) ----
	authMu.Lock()
	uname := auth.User
	mustChange := auth.MustChange
	authMu.Unlock()
	if uname == "" {
		uname = "admin"
	}

	changePass := false
	newPass := ""
	if mustChange || (req.Password != nil && strings.TrimSpace(req.Password.New) != "") {
		if req.Password == nil {
			writeJSON(w, 400, H{"error": "Debes configurar una nueva contraseña de administrador"})
			return
		}
		if strings.ContainsAny(req.Password.New, "\r\n\x00") {
			writeJSON(w, 400, H{"error": "Caracteres inválidos en la contraseña"})
			return
		}
		if !checkPassword(uname, req.Password.Old) {
			time.Sleep(700 * time.Millisecond)
			writeJSON(w, 400, H{"error": "La contraseña actual no es correcta"})
			return
		}
		if len(req.Password.New) < 8 || len(req.Password.New) > 256 {
			writeJSON(w, 400, H{"error": "La nueva contraseña debe tener entre 8 y 256 caracteres"})
			return
		}
		if req.Password.New == "password" {
			writeJSON(w, 400, H{"error": "No puedes reutilizar la contraseña por defecto 'password'"})
			return
		}
		changePass = true
		newPass = req.Password.New
	}

	targetHost := ""
	if strings.TrimSpace(req.System.Hostname) != "" {
		h, err := validateHostname(req.System.Hostname)
		if err != nil {
			writeJSON(w, 400, H{"error": err.Error()})
			return
		}
		targetHost = h
	}
	ntpLine, _, err := validateTimezoneReq(req.System.Timezone, req.System.NTPServers, "")
	if err != nil {
		writeJSON(w, 400, H{"error": err.Error()})
		return
	}

	netMode := strings.ToLower(strings.TrimSpace(req.Network.Mode))
	if netMode == "" {
		netMode = "keep"
	}
	var netConf NetConf
	var cleanDNS []string
	var targetStaticIP string
	switch netMode {
	case "keep":
	case "dhcp", "static":
		var errDNS error
		cleanDNS, _, errDNS = validateDNS(req.Network.DNS, nil)
		if errDNS != nil {
			writeJSON(w, 400, H{"error": errDNS.Error()})
			return
		}
		netConf = NetConf{
			Mode:       netMode,
			Address:    strings.TrimSpace(req.Network.Address),
			Netmask:    strings.TrimSpace(req.Network.Netmask),
			Gateway:    strings.TrimSpace(req.Network.Gateway),
			DNS:        cleanDNS,
			FallbackIP: strings.TrimSpace(req.Network.FallbackIP),
		}
		netMu.Lock()
		tip, verr := validateIfaceConfig(req.Network.Iface, netConf)
		netMu.Unlock()
		if verr != nil {
			writeJSON(w, 400, H{"error": verr.Error()})
			return
		}
		targetStaticIP = tip
	default:
		writeJSON(w, 400, H{"error": "modo de red inválido"})
		return
	}

	storMode := strings.ToLower(strings.TrimSpace(req.Storage.Mode))
	if storMode == "" {
		storMode = "skip"
	}
	var mountTarget *Volume
	switch storMode {
	case "skip":
	case "create":
		if err := validateCreateVolumeReq(req.Storage.Name, req.Storage.Level, req.Storage.Devices, req.Storage.Confirm); err != nil {
			writeJSON(w, 400, H{"error": err.Error()})
			return
		}
	case "mount":
		vol, err := validateMountExistingVolume(req.Storage.ExistingID, req.Storage.Name)
		if err != nil {
			writeJSON(w, 400, H{"error": err.Error()})
			return
		}
		mountTarget = vol
	default:
		writeJSON(w, 400, H{"error": "modo de almacenamiento inválido"})
		return
	}

	var preparedAlerts AlertConfig
	if !req.Alerts.Skip {
		cfg, err := validateAndPrepareAlertConfig(req.Alerts.Config)
		if err != nil {
			writeJSON(w, 400, H{"error": err.Error()})
			return
		}
		preparedAlerts = cfg
	}

	// ---- FASE 2: Ejecución ordenada (Red al final para no cortar respuesta HTTP) ----
	var steps []string

	if changePass {
		if !mock {
			if _, err := runIn(uname+":"+newPass+"\n", "chpasswd"); err != nil {
				writeJSON(w, 500, H{"error": fmt.Sprintf("no se pudo sincronizar la contraseña SSH de %s: %v", uname, err)})
				return
			}
			_, _ = runIn(newPass+"\n"+newPass+"\n", "smbpasswd", "-a", "-s", "--", uname)
		}
		authMu.Lock()
		err := setAdminPassword(newPass, false)
		if err == nil {
			issueSessionLocked(w, r)
		}
		authMu.Unlock()
		if err != nil {
			writeJSON(w, 500, H{"error": err.Error()})
			return
		}
		steps = append(steps, "Contraseña de administrador actualizada y sesión renovada")
	}

	if targetHost != "" && targetHost != getHostname() {
		if _, err := applyHostnameInternal(targetHost); err != nil {
			writeJSON(w, 500, H{"error": "error cambiando hostname: " + err.Error()})
			return
		}
		steps = append(steps, "Hostname configurado: "+targetHost)
	}

	if req.System.Timezone != "" || ntpLine != "" {
		if _, _, err := applyTimezoneInternal(req.System.Timezone, req.System.NTP, ntpLine, ""); err != nil {
			writeJSON(w, 500, H{"error": "error configurando zona horaria/NTP: " + err.Error()})
			return
		}
		tzLabel := req.System.Timezone
		if tzLabel == "" {
			tzLabel = "actual"
		}
		steps = append(steps, fmt.Sprintf("Zona horaria (%s) y NTP=%v aplicados", tzLabel, req.System.NTP))
	}

	switch storMode {
	case "create":
		vSteps, err := createVolumeInternal(req.Storage.Name, req.Storage.Level, req.Storage.Devices)
		if err != nil {
			writeJSON(w, 500, H{"error": "error creando volumen: " + err.Error()})
			return
		}
		steps = append(steps, vSteps...)
	case "mount":
		mp, err := mountExistingVolumeInternal(mountTarget, req.Storage.Name)
		if err != nil {
			writeJSON(w, 500, H{"error": "error montando volumen existente: " + err.Error()})
			return
		}
		steps = append(steps, "Volumen Btrfs existente montado en "+mp)
	case "skip":
		steps = append(steps, "Almacenamiento conservado sin cambios")
	}

	if !req.Alerts.Skip {
		if err := saveAlertConfigInternal(preparedAlerts); err != nil {
			writeJSON(w, 500, H{"error": "error guardando alertas: " + err.Error()})
			return
		}
		steps = append(steps, "Configuración de alertas guardada")
	} else {
		steps = append(steps, "Configuración de alertas omitida")
	}

	if err := markSetupDone(); err != nil {
		writeJSON(w, 500, H{"error": "error guardando estado de asistente: " + err.Error()})
		return
	}

	newURL := ""
	if netMode == "dhcp" || netMode == "static" {
		if len(cleanDNS) > 0 {
			if _, err := applyDNSInternal(cleanDNS, nil); err != nil {
				writeJSON(w, 500, H{"error": "error guardando DNS: " + err.Error()})
				return
			}
		}
		if err := applyIfaceInternal(req.Network.Iface, netConf, true); err != nil {
			writeJSON(w, 500, H{"error": "error aplicando red: " + err.Error()})
			return
		}
		if netMode == "static" && targetStaticIP != "" {
			scheme := "http"
			if r.TLS != nil {
				scheme = "https"
			}
			portSuffix := ""
			if _, p, err := net.SplitHostPort(r.Host); err == nil && p != "" && p != "80" && p != "443" {
				portSuffix = ":" + p
			}
			newURL = fmt.Sprintf("%s://%s%s/", scheme, targetStaticIP, portSuffix)
			steps = append(steps, fmt.Sprintf("Red %s configurada con IP fija %s/%s", req.Network.Iface, targetStaticIP, netConf.Netmask))
		} else {
			steps = append(steps, fmt.Sprintf("Red %s configurada por DHCP automático", req.Network.Iface))
		}
	} else {
		steps = append(steps, "Configuración de red conservada sin cambios")
	}

	writeJSON(w, 200, H{
		"ok":       true,
		"steps":    steps,
		"newUrl":   newURL,
		"hostname": getHostname(),
	})
}
