package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
)

type AptPkg struct {
	Name      string `json:"name"`
	Current   string `json:"current"`
	Candidate string `json:"candidate"`
	Origin    string `json:"origin"`
	Security  bool   `json:"security"`
}

type UpdatesConfig struct {
	Mode         string `json:"mode"`         // manual | notify | auto-security | auto-all | auto-all-reboot
	Time         string `json:"time"`         // HH:MM
	NotifyEmail  bool   `json:"notifyEmail"`
	LastAutoDate string `json:"lastAutoDate"`
	AutoCheck    bool   `json:"autoCheck,omitempty"`
}

type UpdatesStatus struct {
	Running        bool     `json:"running"`
	Action         string   `json:"action"` // check | upgrade-security | upgrade-all | clean | safe-reboot
	LastCheck      string   `json:"lastCheck"`
	LastUpgrade    string   `json:"lastUpgrade"`
	LastStatus     string   `json:"lastStatus"` // idle | running | ok | error
	LastError      string   `json:"lastError"`
	Packages       []AptPkg `json:"packages"`
	TotalCount     int      `json:"totalCount"`
	SecurityCount  int      `json:"securityCount"`
	RebootRequired bool     `json:"rebootRequired"`
	RootFreeBytes  uint64   `json:"rootFreeBytes"`
	Output         string   `json:"output"`
	AutoCheck      bool     `json:"autoCheck"`
	Mode           string   `json:"mode"`
	Time           string   `json:"time"`
	NotifyEmail    bool     `json:"notifyEmail"`
}

var (
	aptMu            sync.Mutex
	aptCfgLoaded     bool
	aptCfg           UpdatesConfig
	aptLastCheckTime time.Time
	aptState         = UpdatesStatus{
		LastStatus: "idle",
		Packages:   []AptPkg{},
	}
	mockAptInit        bool
	mockRebootRequired bool
	mockAptPkgs        = []AptPkg{
		{Name: "openssl", Current: "3.5.0-1", Candidate: "3.5.0-1+deb13u1", Origin: "Debian-Security", Security: true},
		{Name: "samba", Current: "2:4.22.0+dfsg-1", Candidate: "2:4.22.0+dfsg-1+deb13u1", Origin: "Debian-Security", Security: true},
		{Name: "rsync", Current: "3.4.1-1", Candidate: "3.4.1-2", Origin: "Debian-Updates", Security: false},
		{Name: "btrfs-progs", Current: "6.14-1", Candidate: "6.14-1+deb13u1", Origin: "Debian-Updates", Security: false},
	}

	reAptPkg  = regexp.MustCompile(`^[a-z0-9][a-z0-9+.-]{0,127}$`)
	reAptInst = regexp.MustCompile(`^Inst\s+(\S+)\s+(?:\[([^\]]+)\]\s+)?\((\S+)\s+([^)]+)\)`)
)

func isBlockedKernelPkg(name string) bool {
	for _, pfx := range []string{"linux-image-", "linux-headers-", "linux-kbuild-", "flash-kernel", "u-boot", "initramfs-tools"} {
		if strings.HasPrefix(name, pfx) {
			return true
		}
	}
	return false
}

func validUpdateMode(m string) bool {
	switch m {
	case "manual", "notify", "auto-security", "auto-all", "auto-all-reboot":
		return true
	}
	return false
}

func normalizeUpdatesConfig(c UpdatesConfig) UpdatesConfig {
	if c.Mode == "" {
		if c.AutoCheck {
			c.Mode = "notify"
		} else {
			c.Mode = "manual"
		}
	}
	if !validUpdateMode(c.Mode) {
		c.Mode = "manual"
	}
	if !reHHMM.MatchString(c.Time) {
		c.Time = "04:00"
	}
	c.AutoCheck = c.Mode != "manual"
	return c
}

func loadUpdatesCfgLocked() UpdatesConfig {
	if !aptCfgLoaded {
		aptCfgLoaded = true
		var c UpdatesConfig
		if err := loadJSON("updates.json", &c); err == nil {
			aptCfg = normalizeUpdatesConfig(c)
		} else {
			aptCfg = normalizeUpdatesConfig(UpdatesConfig{Mode: "auto-security", Time: "04:00"})
		}
	}
	return aptCfg
}

func ensureMockAptInitLocked() {
	if mock && !mockAptInit {
		mockAptInit = true
		aptSetPackagesLocked(mockAptPkgs)
	}
}

func aptSetPackagesLocked(pkgs []AptPkg) {
	cp := make([]AptPkg, 0, len(pkgs))
	sec := 0
	for _, p := range pkgs {
		if p.Security {
			sec++
		}
		cp = append(cp, p)
	}
	sort.Slice(cp, func(i, j int) bool {
		if cp[i].Security != cp[j].Security {
			return cp[i].Security
		}
		return cp[i].Name < cp[j].Name
	})
	aptState.Packages = cp
	aptState.TotalCount = len(cp)
	aptState.SecurityCount = sec
}

func rootFreeBytes() uint64 {
	if mock {
		return 3400 << 20
	}
	var st syscall.Statfs_t
	if err := syscall.Statfs("/", &st); err != nil {
		return 0
	}
	return st.Bavail * uint64(st.Bsize)
}

func aptCounts() (total, security int) {
	aptMu.Lock()
	defer aptMu.Unlock()
	ensureMockAptInitLocked()
	return aptState.TotalCount, aptState.SecurityCount
}

func appendAptLogLocked(line string) {
	const maxLog = 32768
	aptState.Output += line + "\n"
	if len(aptState.Output) > maxLog {
		aptState.Output = aptState.Output[len(aptState.Output)-maxLog:]
	}
}

func appendAptLog(line string) {
	aptMu.Lock()
	appendAptLogLocked(line)
	aptMu.Unlock()
}

func runAptStream(ctx context.Context, args ...string) error {
	cmd := exec.CommandContext(ctx, "apt-get", args...)
	cmd.Env = append(os.Environ(),
		"DEBIAN_FRONTEND=noninteractive",
		"LC_ALL=C",
		"APT_LISTCHANGES_FRONTEND=none",
	)
	rPipe, wPipe, err := os.Pipe()
	if err != nil {
		return err
	}
	cmd.Stdout = wPipe
	cmd.Stderr = wPipe
	if err := cmd.Start(); err != nil {
		wPipe.Close()
		rPipe.Close()
		return err
	}
	wPipe.Close()

	sc := bufio.NewScanner(rPipe)
	sc.Buffer(make([]byte, 4096), 256*1024)
	var lastLCD time.Time
	for sc.Scan() {
		line := sc.Text()
		appendAptLog(line)
		if strings.HasPrefix(line, "Unpacking ") || strings.HasPrefix(line, "Setting up ") {
			f := strings.Fields(line)
			idx := 1
			if strings.HasPrefix(line, "Setting up ") && len(f) >= 3 {
				idx = 2
			}
			if len(f) > idx && time.Since(lastLCD) >= 1500*time.Millisecond {
				pkg := strings.TrimSuffix(strings.SplitN(f[idx], ":", 2)[0], "...")
				lcdFlashMessage("APT Instalando", pkg, 15*time.Minute)
				lastLCD = time.Now()
			}
		}
	}
	rPipe.Close()
	return cmd.Wait()
}

func parseAptUpgradable() ([]AptPkg, error) {
	if mock {
		aptMu.Lock()
		cp := append([]AptPkg(nil), mockAptPkgs...)
		aptMu.Unlock()
		return cp, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "apt-get", "-s", "-q", "upgrade")
	cmd.Env = append(os.Environ(), "DEBIAN_FRONTEND=noninteractive", "LC_ALL=C")
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("apt-get -s upgrade: %v", err)
	}

	var pkgs []AptPkg
	for _, line := range strings.Split(out.String(), "\n") {
		if !strings.HasPrefix(line, "Inst ") {
			continue
		}
		m := reAptInst.FindStringSubmatch(strings.TrimSpace(line))
		if len(m) != 5 {
			continue
		}
		name := m[1]
		if !reAptPkg.MatchString(name) || isBlockedKernelPkg(name) {
			continue
		}
		origin := strings.TrimSpace(m[4])
		pkgs = append(pkgs, AptPkg{
			Name:      name,
			Current:   strings.TrimSpace(m[2]),
			Candidate: strings.TrimSpace(m[3]),
			Origin:    origin,
			Security:  strings.Contains(strings.ToLower(origin), "security"),
		})
	}
	return pkgs, nil
}

func isRebootPending() bool {
	if mock {
		aptMu.Lock()
		r := mockRebootRequired
		aptMu.Unlock()
		return r
	}
	_, err := os.Stat("/var/run/reboot-required")
	return err == nil
}

func getUpdatesStatus(r *http.Request) (any, error) {
	aptMu.Lock()
	ensureMockAptInitLocked()
	cfg := loadUpdatesCfgLocked()

	cp := make([]AptPkg, len(aptState.Packages))
	copy(cp, aptState.Packages)
	st := aptState
	rebMock := mockRebootRequired
	aptMu.Unlock()

	st.Packages = cp
	st.Mode = cfg.Mode
	st.Time = cfg.Time
	st.NotifyEmail = cfg.NotifyEmail
	st.AutoCheck = cfg.Mode != "manual"
	st.RootFreeBytes = rootFreeBytes()
	if mock {
		st.RebootRequired = rebMock
	} else {
		_, err := os.Stat("/var/run/reboot-required")
		st.RebootRequired = err == nil
	}
	return st, nil
}

func postUpdatesConfig(r *http.Request) (any, error) {
	var raw map[string]any
	if err := readJSON(r, &raw); err != nil {
		return nil, err
	}
	aptMu.Lock()
	prev := loadUpdatesCfgLocked()
	aptMu.Unlock()

	next := UpdatesConfig{
		Mode:         prev.Mode,
		Time:         prev.Time,
		NotifyEmail:  prev.NotifyEmail,
		LastAutoDate: prev.LastAutoDate,
	}
	if m, ok := raw["mode"].(string); ok {
		if !validUpdateMode(m) {
			return nil, bad("modo de actualización automática inválido")
		}
		next.Mode = m
	} else if ac, ok := raw["autoCheck"].(bool); ok {
		if ac {
			next.Mode = "notify"
		} else {
			next.Mode = "manual"
		}
	}
	if tm, ok := raw["time"].(string); ok {
		tm = strings.TrimSpace(tm)
		if tm == "" {
			tm = "04:00"
		}
		if !reHHMM.MatchString(tm) {
			return nil, bad("hora de actualización inválida (HH:MM)")
		}
		next.Time = tm
	}
	if ne, ok := raw["notifyEmail"].(bool); ok {
		next.NotifyEmail = ne
	}
	next = normalizeUpdatesConfig(next)

	aptMu.Lock()
	aptCfg = next
	aptCfgLoaded = true
	err := saveJSON("updates.json", next)
	aptMu.Unlock()
	if err != nil {
		return nil, err
	}
	return H{"ok": true, "mode": next.Mode, "time": next.Time, "notifyEmail": next.NotifyEmail, "autoCheck": next.AutoCheck}, nil
}

func postUpdatesAction(r *http.Request) (any, error) {
	var req struct {
		Action string `json:"action"`
	}
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	switch req.Action {
	case "check", "upgrade-security", "upgrade-all", "clean", "safe-reboot":
	default:
		return nil, bad("acción de actualización inválida")
	}

	if !fwMu.TryLock() {
		return nil, apiErr{409, "hay una actualización de firmware en curso"}
	}
	fwMu.Unlock()

	if !mock && (req.Action == "upgrade-security" || req.Action == "upgrade-all") {
		if rootFreeBytes() < 150<<20 {
			return nil, bad("espacio libre insuficiente en / (mínimo 150 MB recomendados antes de actualizar)")
		}
	}

	aptMu.Lock()
	ensureMockAptInitLocked()
	if aptState.Running {
		aptMu.Unlock()
		return nil, apiErr{409, "ya hay una operación de apt en curso"}
	}
	aptState.Running = true
	aptState.Action = req.Action
	aptState.LastStatus = "running"
	aptState.LastError = ""
	aptState.Output = ""
	aptMu.Unlock()

	go runAptJob(req.Action)
	return H{"ok": true, "action": req.Action}, nil
}

func hasActiveStorageOp() bool {
	if mock {
		return false
	}
	for _, v := range volumes() {
		if v.Mounted && (v.Running || v.BalanceRunning) {
			return true
		}
	}
	return false
}

func sendUpdatesEmail(subject, body string) {
	c := loadAlertConfig()
	if !c.Enabled || mock {
		return
	}
	_ = sendSMTP(c, subject, body)
}

func safeGracefulReboot(reason string) error {
	appendAptLog("==> Iniciando parada segura antes de reiniciar: " + reason)
	lcdFlashMessage("Reinicio seguro", "Preparando...", 5*time.Minute)
	if mock {
		time.Sleep(200 * time.Millisecond)
		appendAptLog("Comprobando copias de seguridad y scrub/balance Btrfs... libres.")
		appendAptLog("$ systemctl stop airdcppd transmission-daemon smbd nmbd nfs-server vsftpd rsync")
		appendAptLog("$ sync && systemctl reboot (simulación)")
		aptMu.Lock()
		mockRebootRequired = false
		aptMu.Unlock()
		lcdFlashMessage("Reinicio seguro", "Reiniciando...", 10*time.Second)
		logCmd("apt safe-reboot ok (mock)")
		return nil
	}

	deadline := time.Now().Add(30 * time.Minute)
	for hasRunningBackup() || hasActiveStorageOp() {
		if time.Now().After(deadline) {
			msg := "Reinicio seguro aplazado: hay copias de seguridad o scrub/balance Btrfs activos tras 30 min de espera."
			appendAptLog("AVISO: " + msg)
			sendUpdatesEmail("Reinicio automático aplazado", msg)
			return fmt.Errorf("%s", msg)
		}
		lcdFlashMessage("Reinicio seguro", "Esperando tareas", 5*time.Minute)
		appendAptLog("Esperando a que finalicen copias de seguridad o scrub/balance Btrfs...")
		time.Sleep(15 * time.Second)
	}

	lcdFlashMessage("Reinicio seguro", "Reiniciando...", 2*time.Minute)
	services := []string{"airdcppd", "transmission-daemon", "smbd", "nmbd", "nfs-server", "vsftpd", "rsync"}
	for _, svc := range services {
		appendAptLog("$ systemctl stop " + svc)
		_, _ = run("systemctl", "stop", svc)
	}
	appendAptLog("$ sync")
	_, _ = run("sync")
	sendUpdatesEmail("Reinicio seguro programado", reason+"\nServicios detenidos ordenadamente y discos sincronizados.")
	appendAptLog("$ systemctl reboot")
	time.Sleep(3 * time.Second)
	_, err := run("systemctl", "reboot")
	return err
}

func execAptStep(ctx context.Context, action string) error {
	nowStr := time.Now().Format("2006-01-02 15:04:05")
	switch action {
	case "check":
		lcdFlashMessage("Actualiz. APT", "Comprobando...", 5*time.Minute)
		appendAptLog("$ apt-get update -q")
		if mock {
			time.Sleep(200 * time.Millisecond)
			appendAptLog("Hit:1 http://deb.debian.org/debian trixie InRelease")
			appendAptLog("Hit:2 http://security.debian.org/debian-security trixie-security InRelease")
			appendAptLog("Reading package lists... Done")
		} else {
			if err := runAptStream(ctx, "update", "-q"); err != nil {
				return err
			}
		}
		pkgs, err := parseAptUpgradable()
		if err != nil {
			return err
		}
		aptMu.Lock()
		aptSetPackagesLocked(pkgs)
		aptState.LastCheck = nowStr
		aptLastCheckTime = time.Now()
		aptMu.Unlock()
		sec := 0
		for _, p := range pkgs {
			if p.Security {
				sec++
			}
		}
		if len(pkgs) > 0 {
			lcdFlashMessage("APT Pendientes", fmt.Sprintf("%d paq (%d seg)", len(pkgs), sec), 15*time.Second)
		} else {
			lcdFlashMessage("Sistema al dia", "0 paquetes APT", 10*time.Second)
		}
		appendAptLog(fmt.Sprintf("Comprobación completada: %d paquete(s) actualizable(s).", len(pkgs)))
		return nil

	case "upgrade-security":
		if !mock && rootFreeBytes() < 150<<20 {
			return bad("espacio libre insuficiente en / (mínimo 150 MB recomendados antes de actualizar)")
		}
		aptMu.Lock()
		var secNames []string
		for _, p := range aptState.Packages {
			if p.Security && reAptPkg.MatchString(p.Name) && !isBlockedKernelPkg(p.Name) {
				secNames = append(secNames, p.Name)
				if len(secNames) >= 200 {
					break
				}
			}
		}
		aptMu.Unlock()

		if len(secNames) == 0 {
			lcdFlashMessage("APT Seguridad", "Sin pendientes", 10*time.Second)
			appendAptLog("No hay parches de seguridad pendientes.")
			return nil
		}
		lcdFlashMessage("APT Seguridad", fmt.Sprintf("Instal. %d paq..", len(secNames)), 15*time.Minute)
		appendAptLog("$ apt-get install -y --only-upgrade " + strings.Join(secNames, " "))
		if mock {
			time.Sleep(250 * time.Millisecond)
			aptMu.Lock()
			var keep []AptPkg
			for _, p := range mockAptPkgs {
				if !p.Security {
					keep = append(keep, p)
				} else {
					appendAptLogLocked(fmt.Sprintf("Unpacking %s (%s) over (%s) ...", p.Name, p.Candidate, p.Current))
				}
			}
			mockAptPkgs = keep
			aptSetPackagesLocked(mockAptPkgs)
			aptState.LastUpgrade = nowStr
			aptMu.Unlock()
			l2 := "Actualizado!"
			if isRebootPending() {
				l2 = "Reinicio recom."
			}
			lcdFlashMessage("APT Seguridad OK", l2, 15*time.Second)
			appendAptLog("Parches de seguridad aplicados (simulación).")
			return nil
		}
		args := []string{
			"install", "-y", "--only-upgrade", "--no-install-recommends",
			"-o", "Dpkg::Options::=--force-confdef",
			"-o", "Dpkg::Options::=--force-confold",
			"--",
		}
		args = append(args, secNames...)
		err := runAptStream(ctx, args...)
		_ = runAptStream(ctx, "clean")
		if err != nil {
			return err
		}
		if pkgs, e2 := parseAptUpgradable(); e2 == nil {
			aptMu.Lock()
			aptSetPackagesLocked(pkgs)
			aptState.LastUpgrade = nowStr
			aptMu.Unlock()
		}
		l2 := "Actualizado!"
		if isRebootPending() {
			l2 = "Reinicio recom."
		}
		lcdFlashMessage("APT Seguridad OK", l2, 15*time.Second)
		return nil

	case "upgrade-all":
		if !mock && rootFreeBytes() < 150<<20 {
			return bad("espacio libre insuficiente en / (mínimo 150 MB recomendados antes de actualizar)")
		}
		lcdFlashMessage("Actualizando SO", "APT upgrade...", 15*time.Minute)
		appendAptLog("$ apt-get upgrade -y --no-install-recommends")
		if mock {
			time.Sleep(250 * time.Millisecond)
			aptMu.Lock()
			for _, p := range mockAptPkgs {
				appendAptLogLocked(fmt.Sprintf("Unpacking %s (%s) over (%s) ...", p.Name, p.Candidate, p.Current))
			}
			mockAptPkgs = []AptPkg{}
			mockRebootRequired = true
			aptSetPackagesLocked(mockAptPkgs)
			aptState.LastUpgrade = nowStr
			aptMu.Unlock()
			lcdFlashMessage("Actualizacion OK", "Reinicio recom.", 15*time.Second)
			appendAptLog("Sistema base actualizado (simulación). Reinicio recomendado.")
			return nil
		}
		err := runAptStream(ctx,
			"upgrade", "-y", "--no-install-recommends",
			"-o", "Dpkg::Options::=--force-confdef",
			"-o", "Dpkg::Options::=--force-confold",
		)
		_ = runAptStream(ctx, "clean")
		if err != nil {
			return err
		}
		if pkgs, e2 := parseAptUpgradable(); e2 == nil {
			aptMu.Lock()
			aptSetPackagesLocked(pkgs)
			aptState.LastUpgrade = nowStr
			aptMu.Unlock()
		}
		l2 := "Sistema al dia"
		if isRebootPending() {
			l2 = "Reinicio recom."
		}
		lcdFlashMessage("Actualizacion OK", l2, 15*time.Second)
		return nil

	case "clean":
		lcdFlashMessage("Limpiando APT", "Cache paquetes", 2*time.Minute)
		appendAptLog("$ apt-get clean && apt-get autoclean -y")
		if mock {
			time.Sleep(100 * time.Millisecond)
			lcdFlashMessage("Cache APT OK", "Limpieza lista", 10*time.Second)
			appendAptLog("Caché de paquetes limpiada (simulación).")
			return nil
		}
		if err := runAptStream(ctx, "clean"); err != nil {
			return err
		}
		if err := runAptStream(ctx, "autoclean", "-y"); err != nil {
			return err
		}
		lcdFlashMessage("Cache APT OK", "Limpieza lista", 10*time.Second)
		return nil

	case "safe-reboot":
		return safeGracefulReboot("Reinicio manual seguro solicitado desde Actualizaciones")
	}
	return nil
}

func runAptJob(action string) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()

	jobErr := execAptStep(ctx, action)

	aptMu.Lock()
	aptState.Running = false
	if jobErr != nil {
		aptState.LastStatus = "error"
		aptState.LastError = jobErr.Error()
		aptMu.Unlock()
		lcdFlashMessage("Error APT", "Ver panel web", 20*time.Second)
		appendAptLog("ERROR: " + jobErr.Error())
		logCmd("apt " + action + " error: " + jobErr.Error())
	} else {
		aptState.LastStatus = "ok"
		aptMu.Unlock()
		logCmd("apt " + action + " ok")
	}
}

func runAutoPolicy(cfg UpdatesConfig) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()

	var jobErr error
	appendAptLog("==> Ejecutando política automática (" + cfg.Mode + ")")
	jobErr = execAptStep(ctx, "check")

	tot, sec := aptCounts()
	if jobErr == nil {
		switch cfg.Mode {
		case "notify":
			if cfg.NotifyEmail && tot > 0 {
				sendUpdatesEmail("Actualizaciones Debian disponibles", fmt.Sprintf("Paquetes pendientes: %d (%d de seguridad).", tot, sec))
			}
		case "auto-security":
			if sec > 0 {
				jobErr = execAptStep(ctx, "upgrade-security")
				if jobErr == nil && cfg.NotifyEmail {
					sendUpdatesEmail("Parches de seguridad instalados", fmt.Sprintf("Se instalaron %d parches de seguridad Debian.\nReinicio recomendado: %v", sec, isRebootPending()))
				}
			}
		case "auto-all":
			if tot > 0 {
				jobErr = execAptStep(ctx, "upgrade-all")
				if jobErr == nil && cfg.NotifyEmail {
					sendUpdatesEmail("Actualizaciones Debian instaladas", fmt.Sprintf("Se actualizaron %d paquetes Debian.\nReinicio recomendado (manual): %v", tot, isRebootPending()))
				}
			}
		case "auto-all-reboot":
			if tot > 0 {
				jobErr = execAptStep(ctx, "upgrade-all")
				if jobErr == nil {
					if isRebootPending() {
						jobErr = safeGracefulReboot("Reinicio automático seguro tras actualizaciones Debian")
					} else if cfg.NotifyEmail {
						sendUpdatesEmail("Actualizaciones Debian instaladas", fmt.Sprintf("Se actualizaron %d paquetes Debian (no requirió reinicio).", tot))
					}
				}
			}
		}
	}

	aptMu.Lock()
	aptState.Running = false
	if jobErr != nil {
		aptState.LastStatus = "error"
		aptState.LastError = jobErr.Error()
		aptMu.Unlock()
		lcdFlashMessage("Error APT", "Ver panel web", 20*time.Second)
		appendAptLog("ERROR: " + jobErr.Error())
		logCmd("apt auto (" + cfg.Mode + ") error: " + jobErr.Error())
		if cfg.NotifyEmail {
			sendUpdatesEmail("Error en actualizaciones automáticas", jobErr.Error())
		}
	} else {
		aptState.LastStatus = "ok"
		aptMu.Unlock()
		logCmd("apt auto (" + cfg.Mode + ") ok")
	}
}

func aptAutoCheckLoop() {
	if mock {
		return
	}
	for {
		time.Sleep(30 * time.Second)
		now := time.Now()
		today := now.Format("2006-01-02")

		aptMu.Lock()
		cfg := loadUpdatesCfgLocked()
		shouldRun := cfg.Mode != "manual" && !aptState.Running && now.Format("15:04") == cfg.Time && cfg.LastAutoDate != today
		if shouldRun {
			if !fwMu.TryLock() {
				shouldRun = false
			} else {
				fwMu.Unlock()
			}
		}
		if shouldRun {
			cfg.LastAutoDate = today
			aptCfg = cfg
			_ = saveJSON("updates.json", cfg)
			aptState.Running = true
			aptState.Action = cfg.Mode
			aptState.LastStatus = "running"
			aptState.LastError = ""
			aptState.Output = ""
		}
		aptMu.Unlock()

		if shouldRun {
			runAutoPolicy(cfg)
		}
	}
}

func getChangelog(r *http.Request) (any, error) {
	raw, err := webFS.ReadFile("web/changelog.json")
	if err != nil {
		return nil, err
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, err
	}
	doc["current"] = Version
	return doc, nil
}
