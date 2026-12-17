package main

import (
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

type FanInfo struct {
	RPM     int    `json:"rpm"`
	PWM     int    `json:"pwm"`  // 0-255
	Mode    string `json:"mode"` // auto, manual
	MinRPM  int    `json:"minRpm"`
	MaxRPM  int    `json:"maxRpm"`
	PWMPath string `json:"pwmPath"`
	Hwmon   string `json:"hwmon"`
}

type WOLStatus struct {
	Iface     string `json:"iface"`
	Supported string `json:"supported"` // p. ej. "pumbg"
	Enabled   bool   `json:"enabled"`   // true si contiene 'g'
}

type LEDInfo struct {
	Name       string `json:"name"`
	Label      string `json:"label"`
	Brightness int    `json:"brightness"`
	MaxBright  int    `json:"maxBrightness"`
	Trigger    string `json:"trigger"`
}

type FanConfig struct {
	Mode string `json:"mode"` // auto | manual
	PWM  int    `json:"pwm"`  // 30-255 en manual
}

var fanCfgMu sync.Mutex

func loadFanConfig() FanConfig {
	fanCfgMu.Lock()
	defer fanCfgMu.Unlock()
	cfg := FanConfig{Mode: "auto", PWM: 128}
	_ = loadJSON("fan.json", &cfg)
	if cfg.Mode != "manual" {
		cfg.Mode = "auto"
	}
	if cfg.PWM < 30 || cfg.PWM > 255 {
		cfg.PWM = 128
	}
	return cfg
}

func saveFanConfig(cfg FanConfig) error {
	fanCfgMu.Lock()
	defer fanCfgMu.Unlock()
	return saveJSON("fan.json", cfg)
}

// computeAutoFanPWM calcula el PWM (70-255) según la temperatura efectiva de CPU y HDDs para chips g762 sin sensor propio.
func computeAutoFanPWM(cpuC, maxDiskC float64) int {
	eff := cpuC
	if maxDiskC > 0 && maxDiskC+8.0 > eff {
		eff = maxDiskC + 8.0
	}
	switch {
	case eff <= 0:
		return 110
	case eff < 38:
		return 70
	case eff < 45:
		return 110
	case eff < 52:
		return 155
	case eff < 60:
		return 205
	default:
		return 255
	}
}

func findFanHwmonPWMPath() (pwmPath, name string) {
	hwmons, _ := filepath.Glob("/sys/class/hwmon/hwmon*")
	for _, h := range hwmons {
		nm := readFileTrim(filepath.Join(h, "name"))
		if nm == "g762" || strings.Contains(nm, "fan") || strings.Contains(nm, "pwm") {
			return filepath.Join(h, "pwm1"), nm
		}
	}
	for _, h := range hwmons {
		if readFileTrim(filepath.Join(h, "fan1_input")) != "" {
			return filepath.Join(h, "pwm1"), filepath.Base(h)
		}
	}
	return "", ""
}

func applyFanControl(cfg FanConfig) error {
	pwmPath, _ := findFanHwmonPWMPath()
	if pwmPath == "" {
		return bad("Control de ventilador por hardware no disponible")
	}
	enablePath := filepath.Join(filepath.Dir(pwmPath), "pwm1_enable")
	pwm := cfg.PWM
	if cfg.Mode == "auto" {
		cpuC, diskC := sampleThermalSummary(temps())
		pwm = computeAutoFanPWM(cpuC, diskC)
	}
	if pwm < 30 {
		pwm = 30
	} else if pwm > 255 {
		pwm = 255
	}
	// GMT G762 usa pwm1_enable=2 como lazo cerrado RPM (sin sensor térmico); usar modo PWM directo (=1)
	_ = os.WriteFile(enablePath, []byte("1\n"), 0o644)
	return os.WriteFile(pwmPath, []byte(fmt.Sprintf("%d\n", pwm)), 0o644)
}

func fanThermalLoop() {
	if mock {
		return
	}
	for {
		cfg := loadFanConfig()
		_ = applyFanControl(cfg)
		time.Sleep(15 * time.Second)
	}
}

func readFan() FanInfo {
	if mock {
		return mockFan()
	}
	cfg := loadFanConfig()
	f := FanInfo{RPM: 0, PWM: cfg.PWM, Mode: cfg.Mode, MinRPM: 400, MaxRPM: 2200}
	hwmons, _ := filepath.Glob("/sys/class/hwmon/hwmon*")
	for _, h := range hwmons {
		name := readFileTrim(filepath.Join(h, "name"))
		if name == "g762" || strings.Contains(name, "fan") || strings.Contains(name, "pwm") {
			f.Hwmon = name
			if rpmStr := readFileTrim(filepath.Join(h, "fan1_input")); rpmStr != "" {
				f.RPM, _ = strconv.Atoi(rpmStr)
			}
			if pwmStr := readFileTrim(filepath.Join(h, "pwm1")); pwmStr != "" {
				f.PWM, _ = strconv.Atoi(pwmStr)
				f.PWMPath = filepath.Join(h, "pwm1")
			}
			return f
		}
	}
	for _, h := range hwmons {
		if rpmStr := readFileTrim(filepath.Join(h, "fan1_input")); rpmStr != "" {
			f.RPM, _ = strconv.Atoi(rpmStr)
			f.Hwmon = filepath.Base(h)
			if pwmStr := readFileTrim(filepath.Join(h, "pwm1")); pwmStr != "" {
				f.PWM, _ = strconv.Atoi(pwmStr)
				f.PWMPath = filepath.Join(h, "pwm1")
			}
			break
		}
	}
	return f
}

func getWOLStatus() []WOLStatus {
	if mock {
		return mockWOLList()
	}
	var res []WOLStatus
	for _, iface := range physEthIfaces() {
		out, err := run("ethtool", iface)
		if err != nil {
			continue
		}
		st := WOLStatus{Iface: iface}
		for _, l := range strings.Split(out, "\n") {
			parts := strings.SplitN(strings.TrimSpace(l), ":", 2)
			if len(parts) == 2 {
				k, v := strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1])
				if k == "Supports Wake-on" {
					st.Supported = v
				} else if k == "Wake-on" {
					st.Enabled = strings.Contains(v, "g")
				}
			}
		}
		res = append(res, st)
	}
	return res
}

func readLEDs() []LEDInfo {
	if mock {
		return mockLEDsList()
	}
	entries, err := os.ReadDir("/sys/class/leds")
	if err != nil {
		return nil
	}
	var out []LEDInfo
	for _, e := range entries {
		dir := filepath.Join("/sys/class/leds", e.Name())
		b, _ := strconv.Atoi(readFileTrim(filepath.Join(dir, "brightness")))
		mb, _ := strconv.Atoi(readFileTrim(filepath.Join(dir, "max_brightness")))
		if mb == 0 {
			mb = 1
		}
		trig := "none"
		for _, t := range strings.Fields(readFileTrim(filepath.Join(dir, "trigger"))) {
			if strings.HasPrefix(t, "[") && strings.HasSuffix(t, "]") {
				trig = strings.Trim(t, "[]")
				break
			}
		}
		if strings.HasPrefix(e.Name(), "rn104:blue:sata") {
			ledOverrideMu.Lock()
			ov := ledManualOverride[e.Name()]
			ledOverrideMu.Unlock()
			if !ov {
				trig = "auto"
			}
		}
		out = append(out, LEDInfo{Name: e.Name(), Label: e.Name(), Brightness: b, MaxBright: mb, Trigger: trig})
	}
	return out
}

var reLEDName = regexp.MustCompile(`^[a-zA-Z0-9:._-]{1,64}$`)

func postLED(r *http.Request) (any, error) {
	var req struct {
		Name       string `json:"name"`
		Brightness int    `json:"brightness"`
		Trigger    string `json:"trigger"` // none | timer | heartbeat | disk-activity
	}
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	if !reLEDName.MatchString(req.Name) || req.Name == "." || req.Name == ".." || strings.Contains(req.Name, "..") {
		return nil, bad("nombre de LED invalido")
	}
	var found *LEDInfo
	for _, l := range readLEDs() {
		if l.Name == req.Name {
			c := l
			found = &c
			break
		}
	}
	if found == nil {
		return nil, bad("LED no encontrado: %s", req.Name)
	}
	if req.Brightness < 0 {
		req.Brightness = 0
	}
	if req.Brightness > found.MaxBright {
		req.Brightness = found.MaxBright
	}
	validTrig := map[string]bool{"": true, "none": true, "auto": true, "timer": true, "heartbeat": true, "disk-activity": true, "default-on": true}
	if !validTrig[req.Trigger] {
		return nil, bad("trigger de LED invalido")
	}
	if mock {
		mockSetLED(req.Name, req.Brightness, req.Trigger)
		return H{"ok": true}, nil
	}
	dir := filepath.Join("/sys/class/leds", req.Name)
	if strings.HasPrefix(req.Name, "rn104:blue:sata") {
		ledOverrideMu.Lock()
		if req.Trigger == "auto" || req.Trigger == "disk-activity" {
			delete(ledManualOverride, req.Name)
			ledOverrideMu.Unlock()
			_ = os.WriteFile(filepath.Join(dir, "trigger"), []byte("none\n"), 0o644)
			return H{"ok": true}, nil
		}
		ledManualOverride[req.Name] = true
		ledOverrideMu.Unlock()
	}
	if req.Trigger != "" && req.Trigger != "auto" {
		_ = os.WriteFile(filepath.Join(dir, "trigger"), []byte(req.Trigger+"\n"), 0o644)
	}
	if req.Trigger == "" || req.Trigger == "none" {
		_ = os.WriteFile(filepath.Join(dir, "brightness"), []byte(fmt.Sprintf("%d\n", req.Brightness)), 0o644)
	}
	return H{"ok": true}, nil
}

// ---------------------------------------------------------------- Programación Encendido / Apagado RTC (ISL12057)

type PowerSchedule struct {
	Enabled       bool   `json:"enabled"`
	Action        string `json:"action"` // poweroff | reboot
	Days          []int  `json:"days"`   // 0=Dom..6=Sab
	ShutdownTime  string `json:"shutdownTime"`
	WakeEnabled   bool   `json:"wakeEnabled"`
	WakeTime      string `json:"wakeTime"`
	LastTriggered string `json:"lastTriggered"`
}

var powerSchedMu sync.Mutex

func loadPowerSchedule() PowerSchedule {
	powerSchedMu.Lock()
	defer powerSchedMu.Unlock()
	var c PowerSchedule
	if err := loadJSON("power-schedule.json", &c); err != nil {
		c = PowerSchedule{
			Enabled:      false,
			Days:         []int{0, 1, 2, 3, 4, 5, 6},
			ShutdownTime: "02:00",
			WakeEnabled:  true,
			WakeTime:     "08:00",
		}
	}
	if c.Action != "reboot" {
		c.Action = "poweroff"
	}
	if c.ShutdownTime == "" {
		c.ShutdownTime = "02:00"
	}
	if c.WakeTime == "" {
		c.WakeTime = "08:00"
	}
	return c
}

func parseHM(hhmm string) (int, int) {
	p := strings.SplitN(hhmm, ":", 2)
	if len(p) != 2 {
		return 0, 0
	}
	h, _ := strconv.Atoi(p[0])
	m, _ := strconv.Atoi(p[1])
	return h, m
}

func nextPowerEvents(c PowerSchedule, now time.Time) (nextShut, nextWake time.Time) {
	if !c.Enabled || len(c.Days) == 0 {
		return
	}
	dayMap := map[int]bool{}
	for _, d := range c.Days {
		dayMap[d] = true
	}
	sh, sm := parseHM(c.ShutdownTime)
	for add := 0; add <= 7; add++ {
		cand := time.Date(now.Year(), now.Month(), now.Day()+add, sh, sm, 0, 0, now.Location())
		if cand.After(now) && dayMap[int(cand.Weekday())] {
			nextShut = cand
			break
		}
	}
	if c.WakeEnabled {
		wh, wm := parseHM(c.WakeTime)
		base := now
		if !nextShut.IsZero() {
			base = nextShut
		}
		for add := 0; add <= 7; add++ {
			cand := time.Date(base.Year(), base.Month(), base.Day()+add, wh, wm, 0, 0, base.Location())
			if cand.After(base) {
				nextWake = cand
				break
			}
		}
	}
	return
}

func formatNextPowerEvents(c PowerSchedule, nextShut, nextWake time.Time) string {
	if !c.Enabled || nextShut.IsZero() {
		return "Desactivado"
	}
	if c.Action == "reboot" {
		return "Próx. reinicio: " + nextShut.Format("02/01 15:04")
	}
	s := "Próx. apagado: " + nextShut.Format("02/01 15:04")
	if c.WakeEnabled && !nextWake.IsZero() {
		s += " • Encendido RTC: " + nextWake.Format("02/01 15:04")
	}
	return s
}

func writeRTCWakealarm(wake time.Time) error {
	if mock {
		return nil
	}
	p := "/sys/class/rtc/rtc0/wakealarm"
	_ = os.WriteFile(p, []byte("0\n"), 0o644)
	return os.WriteFile(p, []byte(fmt.Sprintf("%d\n", wake.Unix())), 0o644)
}

func postPowerSchedule(r *http.Request) (any, error) {
	var req PowerSchedule
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	if req.Action == "" {
		req.Action = "poweroff"
	}
	if req.Action != "poweroff" && req.Action != "reboot" {
		return nil, bad("acción programada inválida (poweroff o reboot)")
	}
	if !reHHMM.MatchString(req.ShutdownTime) {
		return nil, bad("hora programada inválida (HH:MM)")
	}
	if req.Action == "reboot" {
		req.WakeEnabled = false
	}
	if req.WakeEnabled && !reHHMM.MatchString(req.WakeTime) {
		return nil, bad("hora de encendido RTC inválida (HH:MM)")
	}
	if req.WakeEnabled && req.ShutdownTime == req.WakeTime {
		return nil, bad("la hora de encendido RTC debe ser distinta de la de apagado")
	}
	if req.Enabled && len(req.Days) == 0 {
		return nil, bad("selecciona al menos un día de la semana")
	}
	seenDay := map[int]bool{}
	var cleanDays []int
	for _, d := range req.Days {
		if d < 0 || d > 6 {
			return nil, bad("día de semana inválido")
		}
		if !seenDay[d] {
			seenDay[d] = true
			cleanDays = append(cleanDays, d)
		}
	}
	req.Days = cleanDays

	powerSchedMu.Lock()
	var prev PowerSchedule
	_ = loadJSON("power-schedule.json", &prev)
	req.LastTriggered = prev.LastTriggered
	err := saveJSON("power-schedule.json", req)
	powerSchedMu.Unlock()
	if err != nil {
		return nil, err
	}
	ns, nw := nextPowerEvents(req, time.Now())
	if !mock && req.Enabled && req.Action == "poweroff" && req.WakeEnabled && !nw.IsZero() {
		_ = writeRTCWakealarm(nw)
	}
	return H{"ok": true, "schedule": req, "scheduleNext": formatNextPowerEvents(req, ns, nw)}, nil
}

func powerScheduleLoop() {
	if mock {
		return
	}
	for {
		time.Sleep(30 * time.Second)
		c := loadPowerSchedule()
		if !c.Enabled || len(c.Days) == 0 {
			continue
		}
		now := time.Now()
		today := now.Format("2006-01-02")
		dayOK := false
		for _, d := range c.Days {
			if d == int(now.Weekday()) {
				dayOK = true
				break
			}
		}
		if !dayOK || now.Format("15:04") != c.ShutdownTime || c.LastTriggered == today {
			continue
		}

		powerSchedMu.Lock()
		c.LastTriggered = today
		_ = saveJSON("power-schedule.json", c)
		powerSchedMu.Unlock()

		if c.Action == "reboot" {
			logCmd("Reinicio programado ejecutándose...")
			_, _ = run("systemctl", "reboot")
			return
		}
		if c.WakeEnabled {
			wh, wm := parseHM(c.WakeTime)
			var nw time.Time
			for add := 0; add <= 7; add++ {
				cand := time.Date(now.Year(), now.Month(), now.Day()+add, wh, wm, 0, 0, now.Location())
				if cand.After(now) {
					nw = cand
					break
				}
			}
			if !nw.IsZero() {
				if err := writeRTCWakealarm(nw); err != nil {
					logCmd("RTC wakealarm error: " + err.Error())
				} else {
					logCmd("RTC wakealarm armado para " + nw.Format("2006-01-02 15:04"))
				}
			}
		}
		logCmd("Apagado programado ejecutándose...")
		_, _ = run("systemctl", "poweroff")
		return
	}
}

func getPower(r *http.Request) (any, error) {
	ps := loadPowerSchedule()
	ns, nw := nextPowerEvents(ps, time.Now())
	return H{
		"fan":          readFan(),
		"wol":          getWOLStatus(),
		"temps":        temps(),
		"leds":         readLEDs(),
		"spindown":     loadSpindownMap(),
		"ups":          upsPublicView(),
		"schedule":     ps,
		"scheduleNext": formatNextPowerEvents(ps, ns, nw),
	}, nil
}

func postPowerAction(r *http.Request) (any, error) {
	var req struct {
		Action string `json:"action"` // reboot, poweroff
	}
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}

	if req.Action != "reboot" && req.Action != "poweroff" {
		return nil, bad("Acción no válida (se espera 'reboot' o 'poweroff')")
	}

	if mock {
		logCmd("Simulando " + req.Action + " del sistema")
		return H{"ok": true, "action": req.Action, "msg": "Orden simulada: " + req.Action}, nil
	}

	go func() {
		time.Sleep(1 * time.Second)
		if req.Action == "reboot" {
			run("systemctl", "reboot")
		} else {
			run("systemctl", "poweroff")
		}
	}()

	return H{"ok": true, "msg": "Comando enviado al sistema"}, nil
}

func postWOL(r *http.Request) (any, error) {
	var req struct {
		Iface  string `json:"iface"`
		Enable bool   `json:"enable"`
	}
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}

	if !reIface.MatchString(req.Iface) || req.Iface == "bond0" {
		return nil, bad("Interfaz inválida")
	}

	if mock {
		mockSetWOL(req.Iface, req.Enable)
		return H{"ok": true}, nil
	}

	mode := "d"
	linkMode := "off"
	if req.Enable {
		mode = "g"
		linkMode = "magic"
	}
	linkTxt := fmt.Sprintf("# Generado por JecoNAS\n[Match]\nOriginalName=%s\n\n[Link]\nWakeOnLan=%s\n", req.Iface, linkMode)
	_ = writeSys("/etc/systemd/network/10-"+req.Iface+".link", linkTxt, 0o644)
	_, err := run("ethtool", "-s", req.Iface, "wol", mode)
	return H{"ok": err == nil}, err
}

var reMAC = regexp.MustCompile(`^([0-9A-Fa-f]{2}[:-]){5}([0-9A-Fa-f]{2})$`)

func sendMagicPacket(mac string) error {
	mac = strings.TrimSpace(mac)
	if !reMAC.MatchString(mac) {
		return bad("Dirección MAC inválida (usa formato AA:BB:CC:DD:EE:FF)")
	}
	cleanMAC := strings.ReplaceAll(strings.ReplaceAll(mac, ":", ""), "-", "")
	macBytes, err := hex.DecodeString(cleanMAC)
	if err != nil {
		return bad("Formato MAC erróneo")
	}
	var packet []byte
	for i := 0; i < 6; i++ {
		packet = append(packet, 0xFF)
	}
	for i := 0; i < 16; i++ {
		packet = append(packet, macBytes...)
	}
	conn, err := net.Dial("udp", "255.255.255.255:9")
	if err != nil {
		return err
	}
	defer conn.Close()
	_, err = conn.Write(packet)
	return err
}

func postWake(r *http.Request) (any, error) {
	var req struct {
		MAC string `json:"mac"`
	}
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	err := sendMagicPacket(req.MAC)
	return H{"ok": err == nil}, err
}

func postFan(r *http.Request) (any, error) {
	var req struct {
		Mode string `json:"mode"` // auto, manual
		PWM  int    `json:"pwm"`  // 0-255
	}
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}

	if req.Mode != "auto" && req.Mode != "manual" {
		return nil, bad("Modo inválido (auto o manual)")
	}
	if req.Mode == "manual" && (req.PWM < 30 || req.PWM > 255) {
		return nil, bad("Valor PWM fuera de rango seguro (30-255 para evitar sobrecalentamiento)")
	}

	if mock {
		mockSetFan(req.Mode, req.PWM)
		return H{"ok": true}, nil
	}

	cfg := FanConfig{Mode: req.Mode, PWM: req.PWM}
	if cfg.Mode == "auto" && (cfg.PWM < 30 || cfg.PWM > 255) {
		cfg.PWM = 128
	}
	if err := saveFanConfig(cfg); err != nil {
		return nil, err
	}
	if err := applyFanControl(cfg); err != nil {
		return nil, err
	}
	return H{"ok": true}, nil
}


// ---------------------------------------------------------------- LEDs BAHÍAS SATA (RN104)

var (
	ledOverrideMu     sync.Mutex
	ledManualOverride = map[string]bool{}
	reAtaPort         = regexp.MustCompile(`/ata([1-9][0-9]*)/`)
)

// mapSATABays devuelve un mapa bay(1..4) -> nombre de dispositivo ("sda", "sdb", ...).
func mapSATABays() [5]string {
	var bays [5]string
	entries, err := os.ReadDir("/sys/block")
	if err != nil {
		return bays
	}
	type devInfo struct {
		name string
		ata  int
	}
	var fallback []string
	var mapped []devInfo
	for _, e := range entries {
		name := e.Name()
		if !strings.HasPrefix(name, "sd") || len(name) < 3 {
			continue
		}
		realPath, err := filepath.EvalSymlinks("/sys/block/" + name + "/device")
		if err != nil {
			continue
		}
		if strings.Contains(realPath, "/usb") {
			continue
		}
		if m := reAtaPort.FindStringSubmatch(realPath); len(m) == 2 {
			if port, err := strconv.Atoi(m[1]); err == nil && port >= 1 && port <= 4 {
				mapped = append(mapped, devInfo{name: name, ata: port})
				continue
			}
		}
		fallback = append(fallback, name)
	}
	for _, d := range mapped {
		bays[d.ata] = d.name
	}
	if len(mapped) == 0 {
		for i, name := range fallback {
			if i >= 4 {
				break
			}
			bays[i+1] = name
		}
	}
	return bays
}

// readDiskActivityCounters devuelve mapa dev -> (reads+writes, ioInProgress) desde /proc/diskstats.
func readDiskActivityCounters() map[string][2]uint64 {
	out := map[string][2]uint64{}
	b, err := os.ReadFile("/proc/diskstats")
	if err != nil {
		return out
	}
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Fields(line)
		if len(f) < 12 {
			continue
		}
		name := f[2]
		if !strings.HasPrefix(name, "sd") {
			continue
		}
		last := name[len(name)-1]
		if last >= '0' && last <= '9' {
			continue
		}
		rd, _ := strconv.ParseUint(f[3], 10, 64)
		wr, _ := strconv.ParseUint(f[7], 10, 64)
		inp, _ := strconv.ParseUint(f[11], 10, 64)
		out[name] = [2]uint64{rd + wr, inp}
	}
	return out
}

// sataBayLEDLoop controla rn104:blue:sata1..4:
// - Bahía vacía: apagado (0)
// - Disco presente sin actividad: fijo encendido (max_brightness)
// - Disco presente con actividad I/O: parpadeo rápido y vuelve a fijo al terminar
func sataBayLEDLoop() {
	if mock {
		return
	}
	var ledNames [5]string
	var maxBright [5]int
	var lastVal [5]int
	anyLED := false
	for i := 1; i <= 4; i++ {
		nm := fmt.Sprintf("rn104:blue:sata%d", i)
		dir := filepath.Join("/sys/class/leds", nm)
		if _, err := os.Stat(dir); err == nil {
			ledNames[i] = nm
			mb, _ := strconv.Atoi(readFileTrim(filepath.Join(dir, "max_brightness")))
			if mb <= 0 {
				mb = 255
			}
			maxBright[i] = mb
			lastVal[i] = -1
			_ = os.WriteFile(filepath.Join(dir, "trigger"), []byte("none\n"), 0o644)
			anyLED = true
		}
	}
	if !anyLED {
		return
	}

	bays := mapSATABays()
	prevIO := readDiskActivityCounters()
	tickCount := 0
	t := time.NewTicker(180 * time.Millisecond)
	defer t.Stop()

	for range t.C {
		tickCount++
		if tickCount%28 == 0 {
			bays = mapSATABays()
		}
		curIO := readDiskActivityCounters()
		for i := 1; i <= 4; i++ {
			nm := ledNames[i]
			if nm == "" {
				continue
			}
			ledOverrideMu.Lock()
			overridden := ledManualOverride[nm]
			ledOverrideMu.Unlock()
			if overridden {
				continue
			}
			dev := bays[i]
			desired := 0
			if dev != "" {
				c := curIO[dev]
				p := prevIO[dev]
				active := (c[0] != p[0]) || (c[1] > 0)
				if active {
					if lastVal[i] > 0 {
						desired = 0
					} else {
						desired = maxBright[i]
					}
				} else {
					desired = maxBright[i]
				}
			}
			if desired != lastVal[i] {
				if err := os.WriteFile(filepath.Join("/sys/class/leds", nm, "brightness"), []byte(strconv.Itoa(desired)+"\n"), 0o644); err == nil {
					lastVal[i] = desired
				}
			}
		}
		prevIO = curIO
	}
}
