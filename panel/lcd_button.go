package main

// Carrusel automatico para la pantalla LCD frontal 2x16 (HD44780 -> /dev/lcd)
// y gestor del boton fisico frontal Backup (KEY_COPY / evdev gpio-keys).

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
)

type LCDConfig struct {
	CarouselEnabled bool     `json:"carouselEnabled"`
	IntervalSec     int      `json:"intervalSec"`
	Screens         []string `json:"screens"` // name, ip, volumes, temps, cpuram, raid, datetime, ups, wg
	AlertOverride   bool     `json:"alertOverride"`
	NightMode       bool     `json:"nightMode"`
	NightStart      string   `json:"nightStart"` // HH:MM ej "23:00"
	NightEnd        string   `json:"nightEnd"`   // HH:MM ej "07:00"
	CustomLine1     string   `json:"customLine1,omitempty"`
	CustomLine2     string   `json:"customLine2,omitempty"`
}

type ButtonConfig struct {
	ShortAction string `json:"shortAction"` // lcd_next (default), lcd_temps, usb_backup, snapshot, wg_toggle, wol, script, none
	LongAction  string `json:"longAction"`  // lcd_temps (default), lcd_next, usb_backup, snapshot, wg_toggle, wol, script, none
	LongSec     int    `json:"longSec"`     // por defecto 3s
	USBDest     string `json:"usbDest"`     // ej /data/usb-backup
	SnapMount   string `json:"snapMount"`   // ej /data
	WGIface     string `json:"wgIface"`     // ej wg0
	WOLMac      string `json:"wolMac"`      // ej AA:BB:CC:DD:EE:FF
	Script      string `json:"script"`      // contenido de /etc/jeconas/button-action.sh
}

type LCDFrame struct {
	ID    string `json:"id"`
	Line1 string `json:"line1"`
	Line2 string `json:"line2"`
}

var (
	lcdCfgMu         sync.Mutex
	lcdIdx           int
	lcdPinUntil      time.Time
	lcdWakeUntil     time.Time
	lastBtnEvent     = ""
	usbBackupMu      sync.Mutex
	usbBackupRunning bool
)

func normalizeLF(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.ReplaceAll(s, "\r", "\n")
}

func loadLCDConfig() LCDConfig {
	var c LCDConfig
	if err := loadJSON("lcd.json", &c); err != nil {
		c = LCDConfig{
			CarouselEnabled: true,
			IntervalSec:     5,
			Screens:         []string{"name", "ip", "volumes", "temps", "cpuram", "raid", "datetime"},
			AlertOverride:   true,
			NightMode:       false,
			NightStart:      "23:00",
			NightEnd:        "07:00",
		}
	}
	if c.IntervalSec < 2 {
		c.IntervalSec = 5
	}
	if c.NightStart == "" {
		c.NightStart = "23:00"
	}
	if c.NightEnd == "" {
		c.NightEnd = "07:00"
	}
	return c
}

func loadButtonConfig() ButtonConfig {
	var c ButtonConfig
	if err := loadJSON("button.json", &c); err != nil {
		c = ButtonConfig{
			ShortAction: "lcd_next",  // Opcion 2 por defecto en pulsacion corta
			LongAction:  "lcd_temps", // Temperaturas por defecto en pulsacion larga (3s)
			LongSec:     3,
			USBDest:     "/data/usb-backup",
			SnapMount:   "/data",
			WGIface:     "wg0",
			Script:      "#!/bin/bash\n# Script ejecutado al pulsar el boton Backup del RN104\necho \"Script OK!\"\n",
		}
	}
	if c.LongSec < 1 {
		c.LongSec = 3
	}
	if c.ShortAction == "" {
		c.ShortAction = "lcd_next"
	}
	if c.LongAction == "" {
		c.LongAction = "lcd_temps"
	}
	return c
}

// ---------------------------------------------------------------- generacion de pantallas 2x16

func fmtBytesShort(b uint64) string {
	switch {
	case b >= 1<<40:
		return fmt.Sprintf("%.1fT", float64(b)/(1<<40))
	case b >= 1<<30:
		return fmt.Sprintf("%.1fG", float64(b)/(1<<30))
	case b >= 1<<20:
		return fmt.Sprintf("%.0fM", float64(b)/(1<<20))
	default:
		return fmt.Sprintf("%dK", b>>10)
	}
}

// Lectura ligera de volúmenes montados para el LCD (solo /proc/mounts + statfs, cero subprocesos)
func lcdMountedVolumes() []Volume {
	if mock {
		return mockVolumesList()
	}
	b, err := os.ReadFile("/proc/mounts")
	if err != nil {
		return nil
	}
	seen := map[string]bool{}
	var vs []Volume
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Fields(line)
		if len(f) < 3 {
			continue
		}
		mp, fstype := filepath.Clean(unescapeProcMountPath(f[1])), strings.ToLower(f[2])
		if mp == "/" || mp == "/mnt/usb-backup" || mp == "/mnt/usb-backup-job" || seen[mp] {
			continue
		}
		if fstype != "btrfs" && !strings.HasPrefix(mp, "/data") && !strings.HasPrefix(mp, "/mnt/") {
			continue
		}
		seen[mp] = true
		var st syscall.Statfs_t
		if syscall.Statfs(mp, &st) != nil {
			continue
		}
		sz := st.Blocks * uint64(st.Bsize)
		av := st.Bavail * uint64(st.Bsize)
		us := sz - st.Bfree*uint64(st.Bsize)
		vs = append(vs, Volume{Source: f[0], Dev: filepath.Base(f[0]), Mount: mp, Fstype: fstype, IsBtrfs: fstype == "btrfs", Mounted: true, Size: sz, Used: us, Avail: av})
	}
	return vs
}

func buildTempsFrameFrom(ts []Temp, fanRPM int) LCDFrame {
	var cpuC float64
	var hds []string
	for _, t := range ts {
		if t.C <= 0 || t.C > 130 {
			continue
		}
		nm := strings.ToLower(strings.TrimSpace(t.Name))
		sr := strings.ToLower(strings.TrimSpace(t.Src))
		if strings.HasPrefix(nm, "sata") || strings.Contains(nm, "drivetemp") || strings.Contains(sr, "drivetemp") || strings.Contains(nm, "nvme") {
			hds = append(hds, fmt.Sprintf("%.0f", t.C))
			continue
		}
		if strings.Contains(nm, "armada") || strings.Contains(nm, "thermal") || strings.Contains(nm, "coretemp") ||
			strings.Contains(nm, "k10temp") || strings.Contains(nm, "cpu") || strings.Contains(nm, "soc") ||
			strings.Contains(nm, "acpitz") || strings.HasPrefix(sr, "thermal_zone") || strings.Contains(sr, "thermal") {
			if t.C > cpuC {
				cpuC = t.C
			}
		}
	}
	l1 := fmt.Sprintf("CPU:%.0fC F:%d", cpuC, fanRPM)
	l2 := "HD: --"
	if len(hds) > 0 {
		l2 = "HD:" + strings.Join(hds, " ") + "C"
	}
	return LCDFrame{ID: "temps", Line1: lcdClean(l1), Line2: lcdClean(l2)}
}

func buildTempsFrame() LCDFrame {
	return buildTempsFrameFrom(temps(), readFan().RPM)
}

func buildCarouselFrames(cfg LCDConfig) []LCDFrame {
	var frames []LCDFrame
	for _, sc := range cfg.Screens {
		switch sc {
		case "name":
			frames = append(frames, LCDFrame{ID: "name", Line1: "JecoNAS " + Version, Line2: getHostname()})
		case "ip":
			ip := "Sin enlace"
			sp := "eth0"
			if ifc, v4 := primaryLANIfaceAndIP(); ifc != nil && v4 != nil {
				sp = ifc.Name
				ip = v4.String()
			} else {
				for _, a := range ifAddrs() {
					if !a.Up || len(a.Addrs) == 0 {
						continue
					}
					var fallbackLL, found string
					for _, ad := range a.Addrs {
						if !strings.Contains(ad, ":") {
							cand := strings.Split(ad, "/")[0]
							if strings.HasPrefix(cand, "169.254.") {
								if fallbackLL == "" {
									fallbackLL = cand
								}
								continue
							}
							found = cand
							break
						}
					}
					if found != "" {
						sp = a.Iface
						ip = found
						break
					}
					if fallbackLL != "" && ip == "Sin enlace" {
						sp = a.Iface
						ip = fallbackLL
					}
				}
			}
			frames = append(frames, LCDFrame{ID: "ip", Line1: sp + " IP:", Line2: ip})
		case "volumes":
			vs := lcdMountedVolumes()
			added := false
			for _, v := range vs {
				if !v.Mounted || v.Mount == "/" {
					continue
				}
				pct := 0
				if v.Size > 0 {
					pct = int(v.Used * 100 / v.Size)
				}
				l1 := fmt.Sprintf("%-11s %3d%%", v.Mount, pct)
				l2 := fmt.Sprintf("%s / %s", fmtBytesShort(v.Used), fmtBytesShort(v.Size))
				frames = append(frames, LCDFrame{ID: "volumes", Line1: lcdClean(l1), Line2: lcdClean(l2)})
				added = true
			}
			if !added {
				frames = append(frames, LCDFrame{ID: "volumes", Line1: "Volumenes Btrfs", Line2: "Ninguno montado"})
			}
		case "temps":
			frames = append(frames, buildTempsFrame())
		case "cpuram":
			cpuStat.Lock()
			c := cpuStat.pct
			cpuStat.Unlock()
			m := memInfo()
			totMB := m["MemTotal"] >> 20
			var usedMB uint64
			if m["MemTotal"] >= m["MemAvailable"] {
				usedMB = (m["MemTotal"] - m["MemAvailable"]) >> 20
			}
			upH := int(uptimeSec()) / 3600
			upS := fmt.Sprintf("%dh", upH)
			if upH >= 48 {
				upS = fmt.Sprintf("%dd", upH/24)
			}
			frames = append(frames, LCDFrame{
				ID:    "cpuram",
				Line1: fmt.Sprintf("CPU:%2.0f%% Up:%s", c, upS),
				Line2: fmt.Sprintf("RAM:%d/%dMB", usedMB, totMB),
			})
		case "raid":
			arrs := parseMdstat()
			if len(arrs) == 0 {
				frames = append(frames, LCDFrame{ID: "raid", Line1: "RAID mdadm", Line2: "Sin arrays"})
			} else {
				for _, a := range arrs {
					st := "OK"
					if strings.Contains(a.Status, "_") {
						st = "DEGRAD!"
					}
					frames = append(frames, LCDFrame{
						ID:    "raid",
						Line1: fmt.Sprintf("%s %s %s", a.Name, strings.ToUpper(a.Level), st),
						Line2: a.Status,
					})
				}
			}
		case "datetime":
			now := time.Now()
			frames = append(frames, LCDFrame{
				ID:    "datetime",
				Line1: now.Format("02/01/2006"),
				Line2: now.Format("15:04:05 MST"),
			})
		case "ups":
			st := readUPSStatus()
			if st.Connected {
				frames = append(frames, LCDFrame{
					ID:    "ups",
					Line1: fmt.Sprintf("UPS:%s %d%%", st.Status, st.BatteryCharge),
					Line2: fmt.Sprintf("Load:%d%% %dm", st.LoadPct, st.RuntimeSec/60),
				})
			} else {
				frames = append(frames, LCDFrame{ID: "ups", Line1: "SAI / UPS (NUT)", Line2: "No conectado"})
			}
		case "wg":
			wgMu.Lock()
			wgLoad()
			nIf := len(wg.Interfaces)
			nPeer := len(wg.Peers)
			wgMu.Unlock()
			frames = append(frames, LCDFrame{
				ID:    "wg",
				Line1: fmt.Sprintf("WireGuard: %d if", nIf),
				Line2: fmt.Sprintf("Peers: %d", nPeer),
			})
		case "custom":
			l1 := sanitizeLCDText(cfg.CustomLine1)
			l2 := sanitizeLCDText(cfg.CustomLine2)
			if l1 == "" && l2 == "" {
				l1 = "JecoNAS " + Version
				l2 = getHostname()
			}
			frames = append(frames, LCDFrame{ID: "custom", Line1: l1, Line2: l2})
		}
	}
	if len(frames) == 0 {
		frames = append(frames, LCDFrame{ID: "name", Line1: "JecoNAS " + Version, Line2: getHostname()})
	}
	return frames
}

func inNightWindow(start, end string) bool {
	now := time.Now().Format("15:04")
	if start <= end {
		return now >= start && now < end
	}
	return now >= start || now < end
}

func lcdFlashMessage(l1, l2 string, dur time.Duration) {
	lcdCfgMu.Lock()
	lcdPinUntil = time.Now().Add(dur)
	lcdWakeUntil = time.Now().Add(dur)
	lcdCfgMu.Unlock()
	_ = lcdWriteWithBacklight(l1, l2, true)
}

func installedSATADiskCount() int {
	if mock {
		return 4
	}
	entries, err := os.ReadDir("/sys/block")
	if err != nil {
		return 0
	}
	cnt := 0
	for _, e := range entries {
		n := e.Name()
		if !strings.HasPrefix(n, "sd") {
			continue
		}
		if strings.TrimSpace(readFileTrim("/sys/block/"+n+"/removable")) == "1" {
			continue
		}
		cnt++
	}
	return cnt
}

func checkCriticalLCDAlert() *LCDFrame {
	sataCnt := installedSATADiskCount()
	for _, a := range parseMdstat() {
		if strings.Contains(a.Status, "_") {
			// En RN104 (4 bahias), md0 se crea con 4 huecos; si hay <4 discos instalados,
			// los huecos vacios '_' no son un fallo real mientras todos los discos presentes esten 'U'.
			if a.Name == "md0" && sataCnt > 0 && strings.Count(a.Status, "U") >= sataCnt {
				continue
			}
			return &LCDFrame{ID: "alert", Line1: "! RAID DEGRADADO", Line2: a.Name + " " + a.Status}
		}
	}
	st := readUPSStatus()
	if st.Connected && (strings.Contains(st.Status, "OB") || strings.Contains(st.Status, "LB")) {
		return &LCDFrame{ID: "alert", Line1: "! CORTE SAI UPS", Line2: fmt.Sprintf("Bateria: %d%%", st.BatteryCharge)}
	}
	return nil
}

// Bucle del carrusel LCD
func lcdCarouselLoop() {
	if !mock && runtime.GOARCH != "arm" {
		if _, err := os.Stat("/dev/lcd"); err != nil {
			return
		}
	}
	for {
		cfg := loadLCDConfig()
		interval := time.Duration(cfg.IntervalSec) * time.Second
		if interval < 2*time.Second {
			interval = 5 * time.Second
		}

		lcdCfgMu.Lock()
		pinned := time.Now().Before(lcdPinUntil)
		woken := time.Now().Before(lcdWakeUntil)
		lcdCfgMu.Unlock()

		if cfg.CarouselEnabled && !pinned {
			bl := true
			if cfg.NightMode && inNightWindow(cfg.NightStart, cfg.NightEnd) && !woken {
				bl = false
			}
			if cfg.AlertOverride {
				if al := checkCriticalLCDAlert(); al != nil {
					_ = lcdWriteWithBacklight(al.Line1, al.Line2, true)
					time.Sleep(interval)
					continue
				}
			}
			frames := buildCarouselFrames(cfg)
			lcdCfgMu.Lock()
			if lcdIdx >= len(frames) {
				lcdIdx = 0
			}
			fr := frames[lcdIdx]
			lcdIdx = (lcdIdx + 1) % len(frames)
			lcdCfgMu.Unlock()
			_ = lcdWriteWithBacklight(fr.Line1, fr.Line2, bl)
		}
		time.Sleep(interval)
	}
}

// ---------------------------------------------------------------- acciones del boton fisico

func setBackupLED(trigger string, brightness int) {
	if mock {
		mockSetLED("rn104:blue:backup", brightness, trigger)
		return
	}
	dir := "/sys/class/leds/rn104:blue:backup"
	if trigger != "" {
		_ = os.WriteFile(filepath.Join(dir, "trigger"), []byte(trigger+"\n"), 0o644)
	}
	if trigger == "none" {
		_ = os.WriteFile(filepath.Join(dir, "brightness"), []byte(fmt.Sprintf("%d\n", brightness)), 0o644)
	}
}

// Comprueba que la ruta destino pertenezca a un volumen de datos montado distinto de la NAND raíz ("/") y no tmpfs ni symlink
func isOnNonRootMount(dest string) bool {
	clean := filepath.Clean(dest)
	if !filepath.IsAbs(clean) || clean == "/" || !isUnderDataMount(clean, true) {
		return false
	}
	if mock {
		return !hasSymlinkComponent(fsRoot, sysPath(clean))
	}
	var rootSt syscall.Stat_t
	if syscall.Stat("/", &rootSt) != nil {
		return false
	}
	cur := clean
	for {
		var st syscall.Stat_t
		if syscall.Stat(cur, &st) == nil {
			realCur, err := filepath.EvalSymlinks(cur)
			if err != nil || !isUnderDataMount(realCur, true) {
				return false
			}
			return st.Dev != rootSt.Dev
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return false
		}
		cur = parent
	}
}

func executeButtonAction(action string, cfg ButtonConfig, isTest bool) (string, error) {
	msg := ""
	switch action {
	case "none":
		msg = "Sin acción configurada"
	case "lcd_next":
		// Avanza a la siguiente pantalla del carrusel y enciende la retroiluminación 30 s
		lcfg := loadLCDConfig()
		frames := buildCarouselFrames(lcfg)
		lcdCfgMu.Lock()
		lcdWakeUntil = time.Now().Add(30 * time.Second)
		lcdPinUntil = time.Time{}
		if lcdIdx >= len(frames) {
			lcdIdx = 0
		}
		fr := frames[lcdIdx]
		lcdIdx = (lcdIdx + 1) % len(frames)
		lcdCfgMu.Unlock()
		_ = lcdWriteWithBacklight(fr.Line1, fr.Line2, true)
		msg = fmt.Sprintf("LCD -> [%s] %s | %s", fr.ID, fr.Line1, fr.Line2)

	case "lcd_temps":
		// Muestra temperaturas SoC + ventilador + discos durante 15 s
		fr := buildTempsFrame()
		lcdFlashMessage(fr.Line1, fr.Line2, 15*time.Second)
		msg = fmt.Sprintf("LCD Temperaturas -> %s | %s", fr.Line1, fr.Line2)

	case "usb_backup":
		dest := filepath.Clean(cfg.USBDest)
		if cfg.USBDest == "" || !filepath.IsAbs(dest) || dest == "/" {
			dest = "/data/usb-backup"
		}
		if !isOnNonRootMount(dest) {
			lcdFlashMessage("USB Backup ERR", "Vol no montado!", 10*time.Second)
			return "", bad("destino '%s' debe estar dentro de un volumen de datos montado (ej. /data)", dest)
		}
		usbBackupMu.Lock()
		if usbBackupRunning {
			usbBackupMu.Unlock()
			lcdFlashMessage("USB Backup", "Ya en progreso", 5*time.Second)
			return "", bad("ya hay una copia USB en progreso")
		}
		usbBackupRunning = true
		usbBackupMu.Unlock()

		if mock {
			setBackupLED("timer", 1)
			lcdFlashMessage("USB Backup...", "Sincronizando", 4*time.Second)
			go func() {
				defer func() {
					usbBackupMu.Lock()
					usbBackupRunning = false
					usbBackupMu.Unlock()
				}()
				time.Sleep(2 * time.Second)
				setBackupLED("none", 0)
				lcdFlashMessage("USB Backup OK!", dest, 8*time.Second)
			}()
			msg = "Copia USB de un toque simulada hacia " + dest
		} else {
			go runOneTouchUSBBackup(dest)
			msg = "Copia USB iniciada hacia " + dest
		}

	case "snapshot":
		mp := filepath.Clean(cfg.SnapMount)
		if cfg.SnapMount == "" || mp == "." {
			mp = "/data"
		}
		name := "btn-" + time.Now().Format("20060102-150405")
		if !mountedBtrfsVolume(mp) {
			lcdFlashMessage("Snapshot ERROR", "Sin Btrfs "+mp, 8*time.Second)
			return "", bad("volumen Btrfs no montado: %s", mp)
		}
		if mock {
			_ = mockSnapshotAction("create", mp, name)
		} else {
			snapDir := filepath.Join(mp, ".snapshots")
			_ = os.MkdirAll(snapDir, 0o750)
			if _, err := run("btrfs", "subvolume", "snapshot", "-r", mp, filepath.Join(snapDir, name)); err != nil {
				lcdFlashMessage("Snapshot ERROR", mp, 8*time.Second)
				return "", err
			}
		}
		lcdFlashMessage("Snapshot OK!", name, 10*time.Second)
		msg = "Snapshot Btrfs creado: " + mp + "/.snapshots/" + name

	case "wg_toggle":
		ifn := cfg.WGIface
		if ifn == "" {
			ifn = "wg0"
		}
		if !reWGName.MatchString(ifn) {
			return "", bad("interfaz WireGuard inválida: %s", ifn)
		}
		wgMu.Lock()
		wgLoad()
		ifc := findIface(ifn)
		if ifc == nil {
			wgMu.Unlock()
			lcdFlashMessage("WG no existe:", ifn, 8*time.Second)
			return "", bad("interfaz WireGuard '%s' no configurada", ifn)
		}
		old := *ifc
		ifc.Disabled = !ifc.Disabled
		newState := !ifc.Disabled
		_ = wgSave(ifn)
		err := wgApplyIface(old, *ifc)
		wgMu.Unlock()
		if err != nil {
			return "", err
		}
		go refreshRouterNftIfEnabled()
		st := "OFF"
		if newState {
			st = "ON"
		}
		lcdFlashMessage("WireGuard "+ifn, "Estado: "+st, 10*time.Second)
		msg = fmt.Sprintf("WireGuard %s cambiado a %s", ifn, st)

	case "wol":
		if cfg.WOLMac == "" || !reMAC.MatchString(cfg.WOLMac) {
			return "", bad("configura primero una dirección MAC válida para Wake-on-LAN")
		}
		if !mock {
			if err := sendMagicPacket(cfg.WOLMac); err != nil {
				return "", err
			}
		}
		lcdFlashMessage("Wake-on-LAN", cfg.WOLMac, 10*time.Second)
		msg = "Paquete mágico WoL enviado a " + cfg.WOLMac

	case "script":
		body := normalizeLF(cfg.Script)
		var scriptPath string
		if isTest {
			// En pruebas no sobreescribir /etc/jeconas/button-action.sh persistido
			f, err := os.CreateTemp(dataDir, ".btn-test-*.sh")
			if err != nil {
				return "", err
			}
			scriptPath = f.Name()
			defer os.Remove(scriptPath)
			if _, err := f.WriteString(body); err != nil {
				f.Close()
				return "", err
			}
			_ = f.Chmod(0o700)
			if err := f.Close(); err != nil {
				return "", err
			}
		} else {
			scriptPath = filepath.Join(dataDir, "button-action.sh")
			if err := os.WriteFile(scriptPath, []byte(body), 0o700); err != nil {
				return "", err
			}
		}
		out, err := runCtx(60*time.Second, "", "/bin/bash", scriptPath)
		if err != nil {
			lcdFlashMessage("Script ERROR", err.Error(), 10*time.Second)
			return "", err
		}
		firstLine := strings.TrimSpace(strings.SplitN(out, "\n", 2)[0])
		if firstLine == "" {
			firstLine = "Completado"
		}
		lcdFlashMessage("Script Backup:", firstLine, 10*time.Second)
		msg = "Script ejecutado: " + firstLine

	default:
		return "", bad("acción de botón desconocida: %s", action)
	}

	lcdCfgMu.Lock()
	lastBtnEvent = time.Now().Format("15:04:05") + " — " + msg
	lcdCfgMu.Unlock()
	logCmd("button: " + msg)
	return msg, nil
}

func runOneTouchUSBBackup(dest string) {
	defer func() {
		usbBackupMu.Lock()
		usbBackupRunning = false
		usbBackupMu.Unlock()
	}()
	setBackupLED("timer", 1)
	defer setBackupLED("none", 0)
	lcdFlashMessage("USB Backup...", "Buscando USB", 60*time.Second)

	if !isOnNonRootMount(dest) {
		lcdFlashMessage("USB Backup ERR", "Vol no montado!", 10*time.Second)
		logCmd("USB backup abortado: destino '" + dest + "' está en la NAND raíz")
		return
	}

	usbMountMu.Lock()
	defer usbMountMu.Unlock()

	// Buscar primera partición USB con sistema de archivos válido (evitando EFI/MSR/swap)
	var part, existingMnt string
	for _, d := range lsblk() {
		if d.Tran != "usb" {
			continue
		}
		for _, ch := range d.Children {
			if ch.Fstype != "" && ch.Fstype != "swap" {
				part = "/dev/" + ch.Name
				existingMnt = ch.Mountpoint
				break
			}
		}
		if part == "" && d.Fstype != "" && d.Fstype != "swap" {
			part = "/dev/" + d.Name
			existingMnt = d.Mountpoint
		}
		if part != "" {
			break
		}
	}
	if part == "" {
		lcdFlashMessage("USB Backup", "No hay USB!", 10*time.Second)
		return
	}

	srcMnt := existingMnt
	mountedByUs := false
	if srcMnt == "" {
		srcMnt = "/mnt/usb-backup"
		_ = os.MkdirAll(srcMnt, 0o755)
		if _, err := run("mount", "-o", "ro,nosuid,nodev,noexec", part, srcMnt); err != nil {
			lcdFlashMessage("USB Backup ERR", "Error al montar", 10*time.Second)
			return
		}
		mountedByUs = true
		defer func() {
			_, _ = run("sync")
			_, _ = run("umount", srcMnt)
		}()
	}

	_ = os.MkdirAll(dest, 0o775)
	lcdFlashMessage("Copiando USB...", filepath.Base(part), 3600*time.Second)
	subDest := filepath.Join(dest, "usb-"+time.Now().Format("20060102-150405"))
	_ = os.MkdirAll(subDest, 0o775)
	if _, err := runCtx(2*time.Hour, "", "rsync", "-rt", "--no-links", "--no-devices", "--no-specials", "--no-perms", "--no-owner", "--no-group", srcMnt+"/", subDest+"/"); err != nil {
		lcdFlashMessage("USB Backup ERR", "Error rsync", 15*time.Second)
		return
	}
	if mountedByUs {
		lcdFlashMessage("USB Backup OK!", "Puedes extraer", 15*time.Second)
	} else {
		lcdFlashMessage("USB Backup OK!", filepath.Base(part), 15*time.Second)
	}
}

// ---------------------------------------------------------------- listener evdev (/dev/input/event*)

func buttonEventLoop() {
	if mock {
		return
	}
	if runtime.GOARCH != "arm" {
		devs, _ := filepath.Glob("/dev/input/event*")
		hasGPIO := false
		for _, d := range devs {
			name := readFileTrim("/sys/class/input/" + filepath.Base(d) + "/device/name")
			if strings.Contains(strings.ToLower(name), "gpio") {
				hasGPIO = true
				break
			}
		}
		if !hasGPIO {
			return
		}
	}
	const (
		evKey      = 1
		keyCopy    = 133 // Backup Button en armada-370-netgear-rn104.dts
		keyRestart = 408 // Reset Button trasero
	)
	evSize := 16 // ARM 32-bit: 2x uint32 timeval + uint16 type + uint16 code + int32 value
	if runtime.GOARCH == "amd64" || runtime.GOARCH == "arm64" {
		evSize = 24
	}
	for {
		devs, _ := filepath.Glob("/dev/input/event*")
		var target string
		for _, d := range devs {
			name := readFileTrim("/sys/class/input/" + filepath.Base(d) + "/device/name")
			if strings.Contains(strings.ToLower(name), "gpio") {
				target = d
				break
			}
		}
		if target == "" {
			time.Sleep(10 * time.Second)
			continue
		}
		f, err := os.Open(target)
		if err != nil {
			time.Sleep(10 * time.Second)
			continue
		}
		buf := make([]byte, evSize)
		var copyDown, resetDown time.Time
		for {
			if _, err := io.ReadFull(f, buf); err != nil {
				break
			}
			off := evSize - 8
			evType := binary.LittleEndian.Uint16(buf[off : off+2])
			code := binary.LittleEndian.Uint16(buf[off+2 : off+4])
			val := int32(binary.LittleEndian.Uint32(buf[off+4 : off+8]))
			if evType != evKey {
				continue
			}
			if code == keyCopy {
				if val == 1 {
					copyDown = time.Now()
				} else if val == 0 && !copyDown.IsZero() {
					held := time.Since(copyDown)
					copyDown = time.Time{}
					cfg := loadButtonConfig()
					if held >= time.Duration(cfg.LongSec)*time.Second {
						go executeButtonAction(cfg.LongAction, cfg, false)
					} else {
						go executeButtonAction(cfg.ShortAction, cfg, false)
					}
				}
			} else if code == keyRestart {
				if val == 1 {
					resetDown = time.Now()
				} else if val == 0 && !resetDown.IsZero() {
					if time.Since(resetDown) >= 10*time.Second {
						// Salvavidas: limpiar bonding/bridge/router/PPPoE, restablecer DHCP en eth0+eth1 y clave del panel a "password"
						lcdFlashMessage("RESET 10s", "DHCP + Clave", 15*time.Second)
						pppoeMu.Lock()
						_, _ = run("systemctl", "disable", "--now", "jeconas-pppoe")
						_, _ = run("nft", "delete", "table", "inet", "jeconas_pppoe")
						cleanupPPPoEVlanFiles()
						pc := loadPPPoEConfig()
						pc.Enabled = false
						_ = saveJSON("pppoe.json", pc)
						pppoeMu.Unlock()
						netMu.Lock()
						clearActiveFallback("eth0")
						clearActiveFallback("eth1")
						for _, d := range []string{"/etc/systemd/network/10-eth0.network.d", "/etc/systemd/network/10-eth1.network.d", "/etc/systemd/network/06-bond0.network.d", "/etc/systemd/network/06-br0.network.d", "/etc/systemd/network/07-router-lan.network.d"} {
							_ = os.RemoveAll(sysPath(d))
						}
						var bc BondConf
						_ = loadJSON("bond.json", &bc)
						bc.Enabled = false
						_ = saveJSON("bond.json", bc)
						for _, bf := range []string{"05-bond0.netdev", "06-bond0.network", "10-bond0.netdev", "10-bond0.network"} {
							_ = os.Remove(sysPath("/etc/systemd/network/" + bf))
						}
						disableBridgeLocked()
						disableRouterLocked()
						_ = writeSys(networkFile("eth0"), "[Match]\nName=eth0\n\n[Link]\nRequiredForOnline=no\n\n[Network]\nDHCP=yes\nIPv6AcceptRA=yes\n", 0o644)
						_ = writeSys(networkFile("eth1"), "[Match]\nName=eth1\n\n[Link]\nRequiredForOnline=no\n\n[Network]\nDHCP=yes\nIPv6AcceptRA=yes\n", 0o644)
						_, _ = run("ip", "link", "del", "bond0")
						_, _ = run("networkctl", "reload")
						_, _ = run("networkctl", "reconfigure", "eth0", "eth1")
						netMu.Unlock()
						authMu.Lock()
						_ = setAdminPassword("password", true)
						authMu.Unlock()
					} else if time.Since(resetDown) >= 5*time.Second {
						// Reseteo rápido estilo Synology (5s): restaura admin/password sin perder red ni shares
						lcdFlashMessage("RESET 5s", "Admin=password", 15*time.Second)
						_ = resetAdminPassPreservingSetup()
						logCmd("Botón Reset 5s: contraseña admin restablecida a 'password' sin perder configuración")
					}
					resetDown = time.Time{}
				}
			}
		}
		f.Close()
		time.Sleep(5 * time.Second)
	}
}

// ---------------------------------------------------------------- handlers API

func getLCDButtonConfig(r *http.Request) (any, error) {
	lcfg := loadLCDConfig()
	bcfg := loadButtonConfig()
	st := lcdState()
	lcdCfgMu.Lock()
	ev := lastBtnEvent
	lcdCfgMu.Unlock()
	wgMu.Lock()
	wgLoad()
	wgIfaces := make([]string, 0, len(wg.Interfaces))
	for _, iface := range wg.Interfaces {
		if iface.Name != "" {
			wgIfaces = append(wgIfaces, iface.Name)
		}
	}
	wgMu.Unlock()
	sort.Strings(wgIfaces)
	return H{
		"lcd":       st,
		"backlight": st["backlight"],
		"carousel":  lcfg,
		"button":    bcfg,
		"lastEvent": ev,
		"mounts":    dataMounts(),
		"wgIfaces":  wgIfaces,
	}, nil
}

var reHHMM = regexp.MustCompile(`^([01]\d|2[0-3]):[0-5]\d$`)

func postLCDConfig(r *http.Request) (any, error) {
	var req LCDConfig
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	if req.IntervalSec < 2 || req.IntervalSec > 120 {
		return nil, bad("intervalo fuera de rango (2-120 seg)")
	}
	if len(req.Screens) > 16 {
		return nil, bad("demasiadas pantallas seleccionadas")
	}
	knownScr := map[string]bool{
		"name": true, "ip": true, "volumes": true, "temps": true,
		"cpuram": true, "raid": true, "datetime": true, "ups": true, "wg": true, "custom": true,
	}
	req.CustomLine1 = sanitizeLCDText(req.CustomLine1)
	req.CustomLine2 = sanitizeLCDText(req.CustomLine2)
	for _, sc := range req.Screens {
		if !knownScr[sc] {
			return nil, bad("pantalla LCD desconocida: %s", sc)
		}
	}
	if req.NightStart != "" && !reHHMM.MatchString(req.NightStart) {
		return nil, bad("hora inicio modo nocturno inválida (HH:MM)")
	}
	if req.NightEnd != "" && !reHHMM.MatchString(req.NightEnd) {
		return nil, bad("hora fin modo nocturno inválida (HH:MM)")
	}
	if err := saveJSON("lcd.json", req); err != nil {
		return nil, err
	}
	frames := buildCarouselFrames(req)
	lcdCfgMu.Lock()
	lcdPinUntil = time.Time{}
	if len(frames) > 0 {
		lcdIdx = 1 % len(frames)
	} else {
		lcdIdx = 0
	}
	lcdCfgMu.Unlock()
	if len(frames) > 0 {
		_ = lcdWriteWithBacklight(frames[0].Line1, frames[0].Line2, true)
	} else {
		lcdCfgMu.Lock()
		lcdIdx = 0
		lcdPinUntil = time.Time{}
		lcdCfgMu.Unlock()
	}
	return H{"ok": true, "carousel": req}, nil
}

func postLCDStep(r *http.Request) (any, error) {
	var req struct{ Dir int `json:"dir"` } // +1 siguiente, -1 anterior
	_ = readJSON(r, &req)
	cfg := loadLCDConfig()
	frames := buildCarouselFrames(cfg)
	if len(frames) == 0 {
		return lcdState(), nil
	}
	lcdCfgMu.Lock()
	if req.Dir < 0 {
		lcdIdx = (lcdIdx - 2 + len(frames)*2) % len(frames)
	}
	if lcdIdx >= len(frames) {
		lcdIdx = 0
	}
	fr := frames[lcdIdx]
	lcdIdx = (lcdIdx + 1) % len(frames)
	lcdWakeUntil = time.Now().Add(30 * time.Second)
	lcdCfgMu.Unlock()
	_ = lcdWriteWithBacklight(fr.Line1, fr.Line2, true)
	return H{"ok": true, "frame": fr, "lcd": lcdState()}, nil
}

func postButtonConfig(r *http.Request) (any, error) {
	var req ButtonConfig
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	valid := map[string]bool{
		"lcd_next": true, "lcd_temps": true, "usb_backup": true,
		"snapshot": true, "wg_toggle": true, "wol": true, "script": true, "none": true,
	}
	if !valid[req.ShortAction] || !valid[req.LongAction] {
		return nil, bad("acción de botón inválida")
	}
	if req.LongSec < 1 || req.LongSec > 15 {
		return nil, bad("tiempo de pulsación larga fuera de rango (1-15 s)")
	}
	req.USBDest = strings.TrimSpace(req.USBDest)
	if req.USBDest != "" {
		clean := filepath.Clean(req.USBDest)
		if !filepath.IsAbs(clean) || clean == "/" || strings.Contains(clean, "..") || strings.ContainsAny(clean, "\r\n\x00") {
			return nil, bad("carpeta destino USB inválida")
		}
		req.USBDest = clean
	}
	req.SnapMount = strings.TrimSpace(req.SnapMount)
	if req.SnapMount != "" {
		clean := filepath.Clean(req.SnapMount)
		if !filepath.IsAbs(clean) || clean == "/" || strings.Contains(clean, "..") || strings.ContainsAny(clean, "\r\n\x00") {
			return nil, bad("volumen de snapshot inválido")
		}
		req.SnapMount = clean
	}
	req.WGIface = strings.TrimSpace(req.WGIface)
	if req.WGIface != "" && !reWGName.MatchString(req.WGIface) {
		return nil, bad("interfaz WireGuard inválida")
	}
	req.WOLMac = strings.TrimSpace(req.WOLMac)
	if req.WOLMac != "" && !reMAC.MatchString(req.WOLMac) {
		return nil, bad("dirección MAC Wake-on-LAN inválida")
	}
	req.Script = normalizeLF(req.Script)
	if err := saveJSON("button.json", req); err != nil {
		return nil, err
	}
	if req.Script != "" {
		_ = os.WriteFile(filepath.Join(dataDir, "button-action.sh"), []byte(req.Script), 0o700)
	}
	return H{"ok": true, "button": req}, nil
}

func postButtonTest(r *http.Request) (any, error) {
	var req struct {
		Press  string        `json:"press"` // short | long
		Button *ButtonConfig `json:"button,omitempty"`
	}
	raw, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, bad("JSON inválido: %v", err)
	}
	cfg := loadButtonConfig()
	// Permitir probar los valores actuales del formulario aunque aún no se hayan guardado
	if req.Button != nil {
		b := req.Button
		if b.ShortAction != "" {
			cfg.ShortAction = b.ShortAction
		}
		if b.LongAction != "" {
			cfg.LongAction = b.LongAction
		}
		if b.USBDest != "" {
			cfg.USBDest = b.USBDest
		}
		if b.SnapMount != "" {
			cfg.SnapMount = b.SnapMount
		}
		if b.WGIface != "" {
			cfg.WGIface = b.WGIface
		}
		if b.WOLMac != "" {
			cfg.WOLMac = b.WOLMac
		}
		if b.Script != "" {
			cfg.Script = normalizeLF(b.Script)
		}
	}
	act := cfg.ShortAction
	if req.Press == "long" {
		act = cfg.LongAction
	}
	msg, err := executeButtonAction(act, cfg, true)
	return H{"ok": err == nil, "msg": msg, "lcd": lcdState()}, err
}


func sanitizeLCDText(s string) string {
	var b strings.Builder
	n := 0
	for _, r := range s {
		if r < 32 || r > 126 {
			continue
		}
		b.WriteRune(r)
		n++
		if n >= 16 {
			break
		}
	}
	return b.String()
}


func postLCDShow(r *http.Request) (any, error) {
	var req struct {
		Screen      string `json:"screen"`
		CustomLine1 string `json:"customLine1"`
		CustomLine2 string `json:"customLine2"`
	}
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	knownScr := map[string]bool{
		"name": true, "ip": true, "volumes": true, "temps": true,
		"cpuram": true, "raid": true, "datetime": true, "ups": true, "wg": true, "custom": true,
	}
	if !knownScr[req.Screen] {
		return nil, bad("pantalla LCD desconocida: %s", req.Screen)
	}
	cfg := loadLCDConfig()
	if req.Screen == "custom" && (req.CustomLine1 != "" || req.CustomLine2 != "") {
		cfg.CustomLine1 = sanitizeLCDText(req.CustomLine1)
		cfg.CustomLine2 = sanitizeLCDText(req.CustomLine2)
	}
	cfg.Screens = []string{req.Screen}
	frames := buildCarouselFrames(cfg)
	if len(frames) > 0 {
		lcdCfgMu.Lock()
		lcdPinUntil = time.Now().Add(time.Duration(cfg.IntervalSec) * time.Second)
		lcdWakeUntil = time.Now().Add(30 * time.Second)
		lcdCfgMu.Unlock()
		_ = lcdWriteWithBacklight(frames[0].Line1, frames[0].Line2, true)
	}
	return H{"ok": true, "lcd": lcdState()}, nil
}
