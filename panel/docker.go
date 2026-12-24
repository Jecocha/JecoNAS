package main

// Gestor Docker / Docker Compose integrado — EXCLUSIVO x86-64 (amd64).
// En RN104 (armhf) todos los endpoints devuelven HTTP 501 y la UI permanece oculta
// para preservar intactos los límites NAND y los 512 MB de RAM.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	reDockerID    = regexp.MustCompile(`^[a-f0-9]{12,64}$`)
	reStackName   = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,47}$`)
	dockerInstMu  sync.Mutex
	dockerStackMu sync.Mutex
	dockerArchOVR string // used only by unit tests
)

const dockerMaxYAMLBytes = 128 << 10

func isDockerSupported() bool {
	if dockerArchOVR != "" {
		return dockerArchOVR == "amd64"
	}
	return runtime.GOARCH == "amd64"
}

func requireDockerArch() error {
	if !isDockerSupported() {
		return apiErr{http.StatusNotImplemented, "Docker / Compose solo está disponible en equipos x86-64 (amd64)"}
	}
	return nil
}

type dockerContainer struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Image   string `json:"image"`
	Status  string `json:"status"`
	State   string `json:"state"`
	Ports   string `json:"ports"`
	Created string `json:"created"`
}

type dockerImage struct {
	ID         string `json:"id"`
	Repository string `json:"repository"`
	Tag        string `json:"tag"`
	Size       string `json:"size"`
}

type dockerStackInfo struct {
	Name      string `json:"name"`
	Path      string `json:"path"`
	Content   string `json:"content,omitempty"`
	Truncated bool   `json:"truncated,omitempty"`
}

func dockerRandomSecret(nBytes int) string {
	b := make([]byte, nBytes)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func dockerTemplates(dataBase string) []H {
	base := strings.TrimRight(dataBase, "/")
	if base == "" {
		base = "/data"
	}
	immichPass := dockerRandomSecret(16)
	return []H{
		{
			"id":          "jellyfin",
			"name":        "Jellyfin",
			"description": "Servidor multimedia libre (películas, series, música)",
			"ports":       "8096",
			"yaml": fmt.Sprintf(`services:
  jellyfin:
    image: jellyfin/jellyfin:latest
    container_name: jellyfin
    restart: unless-stopped
    ports:
      - "8096:8096"
    volumes:
      - "%s/appdata/jellyfin/config:/config"
      - "%s/appdata/jellyfin/cache:/cache"
      - "%s/Media:/media:ro"
`, base, base, base),
		},
		{
			"id":          "homeassistant",
			"name":        "Home Assistant",
			"description": "Automatización del hogar local",
			"ports":       "8123",
			"yaml": fmt.Sprintf(`services:
  homeassistant:
    image: ghcr.io/home-assistant/home-assistant:stable
    container_name: homeassistant
    restart: unless-stopped
    network_mode: host
    volumes:
      - "%s/appdata/homeassistant:/config"
`, base),
		},
		{
			"id":          "pihole",
			"name":        "Pi-hole",
			"description": "Bloqueador DNS de anuncios y rastreadores para toda la LAN",
			"ports":       "53, 8089",
			"yaml": fmt.Sprintf(`services:
  pihole:
    image: pihole/pihole:latest
    container_name: pihole
    restart: unless-stopped
    ports:
      - "53:53/tcp"
      - "53:53/udp"
      - "8089:80/tcp"
    environment:
      TZ: Europe/Madrid
      FTLCONF_webserver_api_password: "%s"
    volumes:
      - "%s/appdata/pihole/etc-pihole:/etc/pihole"
`, dockerRandomSecret(12), base),
		},
		{
			"id":          "vaultwarden",
			"name":        "Vaultwarden",
			"description": "Gestor de contraseñas compatible con Bitwarden",
			"ports":       "8222",
			"yaml": fmt.Sprintf(`services:
  vaultwarden:
    image: vaultwarden/server:latest
    container_name: vaultwarden
    restart: unless-stopped
    ports:
      - "8222:80"
    environment:
      ADMIN_TOKEN: "%s"
      SIGNUPS_ALLOWED: "false"
    volumes:
      - "%s/appdata/vaultwarden:/data"
`, dockerRandomSecret(24), base),
		},
		{
			"id":          "immich",
			"name":        "Immich (base)",
			"description": "Copia de seguridad y galería de fotos autohospedada",
			"ports":       "2283",
			"yaml": fmt.Sprintf(`services:
  immich-server:
    image: ghcr.io/immich-app/immich-server:release
    container_name: immich_server
    restart: unless-stopped
    ports:
      - "2283:2283"
    environment:
      DB_HOSTNAME: database
      DB_USERNAME: postgres
      DB_PASSWORD: "%s"
      DB_DATABASE_NAME: immich
      REDIS_HOSTNAME: redis
    volumes:
      - "%s/appdata/immich/upload:/usr/src/app/upload"
    depends_on:
      - redis
      - database
  redis:
    image: redis:7-alpine
    container_name: immich_redis
    restart: unless-stopped
  database:
    image: pgvector/pgvector:pg16
    container_name: immich_postgres
    restart: unless-stopped
    environment:
      POSTGRES_PASSWORD: "%s"
      POSTGRES_USER: postgres
      POSTGRES_DB: immich
    volumes:
      - "%s/appdata/immich/postgres:/var/lib/postgresql/data"
`, immichPass, base, immichPass, base),
		},
	}
}

func readDockerDataRoot() string {
	b, err := os.ReadFile(sysPath("/etc/docker/daemon.json"))
	if err != nil {
		return ""
	}
	var cfg map[string]any
	if json.Unmarshal(b, &cfg) != nil {
		return ""
	}
	if dr, ok := cfg["data-root"].(string); ok {
		return strings.TrimSpace(dr)
	}
	return ""
}

func dockerComposeCmd() (string, []string, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := exec.LookPath("docker"); err == nil {
		if _, err := exec.CommandContext(ctx, "docker", "compose", "version").CombinedOutput(); err == nil {
			return "docker", []string{"compose"}, true
		}
	}
	if p, err := exec.LookPath("docker-compose"); err == nil {
		return p, nil, true
	}
	return "", nil, false
}

func dockerStacksDir() string {
	if mock {
		return filepath.Join(dataDir, "docker-stacks")
	}
	dr := readDockerDataRoot()
	if dr != "" {
		parent := filepath.Dir(strings.TrimRight(dr, "/"))
		for _, m := range dataMounts() {
			if parent == m {
				return filepath.Join(sysPath(parent), ".docker-stacks")
			}
		}
	}
	ms := dataMounts()
	if len(ms) > 0 {
		return filepath.Join(sysPath(ms[0]), ".docker-stacks")
	}
	return filepath.Join(dataDir, "docker-stacks")
}

func dockerSafeStackDir(name string) (string, error) {
	if !reStackName.MatchString(name) {
		return "", bad("nombre de stack inválido (solo minúsculas, números, '-' y '_', máx. 48)")
	}
	root := dockerStacksDir()
	if fi, err := os.Lstat(root); err == nil && fi.Mode()&os.ModeSymlink != 0 {
		return "", bad("directorio raíz de stacks no permitido (enlace simbólico)")
	}
	if err := os.MkdirAll(root, 0o700); err != nil {
		return "", err
	}
	_ = os.Chmod(root, 0o700)
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", err
	}
	dir := filepath.Join(realRoot, name)
	if fi, err := os.Lstat(dir); err == nil && fi.Mode()&os.ModeSymlink != 0 {
		return "", bad("ruta de stack no permitida (enlace simbólico)")
	}
	if !strings.HasPrefix(filepath.Clean(dir), realRoot+string(os.PathSeparator)) {
		return "", bad("ruta de stack fuera del directorio permitido")
	}
	return dir, nil
}

func listDockerStacks() []dockerStackInfo {
	root := dockerStacksDir()
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	var out []dockerStackInfo
	for _, e := range entries {
		if !e.IsDir() || !reStackName.MatchString(e.Name()) {
			continue
		}
		yp := filepath.Join(root, e.Name(), "docker-compose.yml")
		fi, err := os.Lstat(yp)
		if err != nil || fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
			continue
		}
		if fi.Size() > dockerMaxYAMLBytes {
			out = append(out, dockerStackInfo{Name: e.Name(), Path: yp, Truncated: true})
			continue
		}
		b, _ := os.ReadFile(yp)
		out = append(out, dockerStackInfo{Name: e.Name(), Path: yp, Content: string(b)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func listDockerContainers() []dockerContainer {
	out, err := run("docker", "ps", "-a", "--format", "{{json .}}")
	if err != nil {
		return nil
	}
	var list []dockerContainer
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var raw struct {
			ID        string `json:"ID"`
			Names     string `json:"Names"`
			Image     string `json:"Image"`
			Status    string `json:"Status"`
			State     string `json:"State"`
			Ports     string `json:"Ports"`
			CreatedAt string `json:"CreatedAt"`
		}
		if json.Unmarshal([]byte(line), &raw) == nil && raw.ID != "" {
			list = append(list, dockerContainer{
				ID: raw.ID, Name: raw.Names, Image: raw.Image,
				Status: raw.Status, State: raw.State, Ports: raw.Ports, Created: raw.CreatedAt,
			})
		}
	}
	return list
}

func listDockerImages() []dockerImage {
	out, err := run("docker", "images", "--format", "{{json .}}")
	if err != nil {
		return nil
	}
	var list []dockerImage
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var raw struct {
			ID         string `json:"ID"`
			Repository string `json:"Repository"`
			Tag        string `json:"Tag"`
			Size       string `json:"Size"`
		}
		if json.Unmarshal([]byte(line), &raw) == nil && raw.ID != "" {
			list = append(list, dockerImage{ID: raw.ID, Repository: raw.Repository, Tag: raw.Tag, Size: raw.Size})
		}
	}
	return list
}

func buildDockerDaemonJSON(dataVolume string) (string, error) {
	vol := filepath.Clean(strings.TrimSpace(dataVolume))
	if vol == "" || vol == "/" || !strings.HasPrefix(vol, "/") || strings.Contains(vol, "..") {
		return "", bad("volumen de datos inválido para Docker")
	}
	if ok, reason := isPOSIXWritableDataMount(vol); !ok {
		return "", bad("volumen inválido para Docker: %s", reason)
	}
	cfg := map[string]any{
		"data-root":  filepath.Join(vol, ".docker"),
		"log-driver": "json-file",
		"log-opts": map[string]string{
			"max-size": "10m",
			"max-file": "3",
		},
	}
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return "", err
	}
	return string(b) + "\n", nil
}

func getDockerStatus(r *http.Request) (any, error) {
	if err := requireDockerArch(); err != nil {
		return nil, err
	}
	vols := dataMounts()
	if mock && len(vols) == 0 {
		vols = []string{"/data"}
	}
	tplBase := "/data"
	if len(vols) > 0 {
		tplBase = vols[0]
	}
	if mock {
		return H{
			"supported":  true,
			"installed":  true,
			"compose":    true,
			"running":    true,
			"version":    "27.x (simulado)",
			"dataRoot":   tplBase + "/.docker",
			"volumes":    vols,
			"containers": []dockerContainer{},
			"images":     []dockerImage{},
			"stacks":     listDockerStacks(),
			"templates":  dockerTemplates(tplBase),
		}, nil
	}
	_, binErr := exec.LookPath("docker")
	installed := binErr == nil
	_, _, hasCompose := dockerComposeCmd()
	running := false
	ver := ""
	var containers []dockerContainer
	var images []dockerImage
	if installed {
		if out, err := run("docker", "--version"); err == nil {
			ver = strings.TrimSpace(out)
		}
		if st := batchSystemdUnits([]string{"docker.service"})["docker.service"].ActiveState; st == "active" {
			running = true
			containers = listDockerContainers()
			images = listDockerImages()
		}
	}
	return H{
		"supported":  true,
		"installed":  installed,
		"compose":    hasCompose,
		"running":    running,
		"version":    ver,
		"dataRoot":   readDockerDataRoot(),
		"volumes":    vols,
		"containers": containers,
		"images":     images,
		"stacks":     listDockerStacks(),
		"templates":  dockerTemplates(tplBase),
	}, nil
}

func postDockerInstall(r *http.Request) (any, error) {
	if err := requireDockerArch(); err != nil {
		return nil, err
	}
	var req struct {
		DataVolume string `json:"dataVolume"`
	}
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	daemonJSON, err := buildDockerDaemonJSON(req.DataVolume)
	if err != nil {
		return nil, err
	}
	vol := filepath.Clean(strings.TrimSpace(req.DataVolume))
	if !mock {
		drPath := filepath.Join(vol, ".docker")
		if fi, lerr := os.Lstat(drPath); lerr == nil && fi.Mode()&os.ModeSymlink != 0 {
			return nil, bad("la ruta .docker no puede ser un enlace simbólico")
		}
	}
	if !dockerInstMu.TryLock() {
		return nil, bad("ya hay una instalación de Docker en curso")
	}
	if mock {
		dockerInstMu.Unlock()
		return H{"ok": true, "message": "Instalación Docker simulada", "daemonJson": daemonJSON}, nil
	}
	go func() {
		defer dockerInstMu.Unlock()
		setTaskProgress("docker-install", 10, "Preparando volumen "+vol)
		if err := os.MkdirAll("/etc/docker", 0o755); err != nil {
			setTaskProgress("docker-install", 100, "Error creando /etc/docker: "+err.Error())
			logCmd("Docker install error: " + err.Error())
			time.AfterFunc(10*time.Second, func() { clearTaskProgress("docker-install") })
			return
		}
		if err := os.MkdirAll(filepath.Join(vol, ".docker"), 0o711); err != nil {
			setTaskProgress("docker-install", 100, "Error creando data-root: "+err.Error())
			logCmd("Docker install error: " + err.Error())
			time.AfterFunc(10*time.Second, func() { clearTaskProgress("docker-install") })
			return
		}
		if err := os.WriteFile("/etc/docker/daemon.json", []byte(daemonJSON), 0o644); err != nil {
			setTaskProgress("docker-install", 100, "Error escribiendo daemon.json: "+err.Error())
			logCmd("Docker install error: " + err.Error())
			time.AfterFunc(10*time.Second, func() { clearTaskProgress("docker-install") })
			return
		}
		setTaskProgress("docker-install", 25, "Actualizando índice de paquetes APT...")
		env := append(os.Environ(), "DEBIAN_FRONTEND=noninteractive")
		upd := exec.Command("apt-get", "update")
		upd.Env = env
		if out, err := upd.CombinedOutput(); err != nil {
			msg := "Error en apt-get update: " + strings.TrimSpace(string(out))
			setTaskProgress("docker-install", 100, msg)
			logCmd("Docker install error: " + msg)
			time.AfterFunc(10*time.Second, func() { clearTaskProgress("docker-install") })
			return
		}
		setTaskProgress("docker-install", 55, "Instalando docker.io y docker-compose...")
		inst := exec.Command("apt-get", "install", "-y", "--no-install-recommends", "docker.io", "docker-compose")
		inst.Env = env
		if out, err := inst.CombinedOutput(); err != nil {
			inst2 := exec.Command("apt-get", "install", "-y", "--no-install-recommends", "docker.io", "docker-compose-v2")
			inst2.Env = env
			if out2, err2 := inst2.CombinedOutput(); err2 != nil {
				msg := "Error instalando Docker: " + strings.TrimSpace(string(out)) + " / " + strings.TrimSpace(string(out2))
				setTaskProgress("docker-install", 100, msg)
				logCmd("Docker install error: " + msg)
				time.AfterFunc(10*time.Second, func() { clearTaskProgress("docker-install") })
				return
			}
		}
		setTaskProgress("docker-install", 85, "Habilitando servicio docker.service...")
		_, _ = run("systemctl", "enable", "docker.service")
		if out, err := run("systemctl", "restart", "docker.service"); err != nil {
			msg := "Error iniciando Docker: " + strings.TrimSpace(out)
			setTaskProgress("docker-install", 100, msg)
			logCmd("Docker install error: " + msg)
			time.AfterFunc(10*time.Second, func() { clearTaskProgress("docker-install") })
			return
		}
		setTaskProgress("docker-install", 100, "Docker instalado y activo en "+filepath.Join(vol, ".docker"))
		logCmd("Docker instalado y activo en " + filepath.Join(vol, ".docker"))
		time.AfterFunc(6*time.Second, func() { clearTaskProgress("docker-install") })
	}()
	return H{"ok": true, "message": "Instalación de Docker iniciada en segundo plano"}, nil
}

func postDockerService(r *http.Request) (any, error) {
	if err := requireDockerArch(); err != nil {
		return nil, err
	}
	var req struct{ Action string }
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	if req.Action != "start" && req.Action != "stop" && req.Action != "restart" {
		return nil, bad("acción inválida")
	}
	if mock {
		return H{"ok": true}, nil
	}
	out, err := run("systemctl", req.Action, "docker.service")
	if err != nil {
		return nil, fmt.Errorf("error %s docker: %s", req.Action, strings.TrimSpace(out))
	}
	return H{"ok": true}, nil
}

func postDockerContainer(r *http.Request) (any, error) {
	if err := requireDockerArch(); err != nil {
		return nil, err
	}
	var req struct {
		ID     string `json:"id"`
		Action string `json:"action"` // start | stop | restart | remove
	}
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	if !reDockerID.MatchString(req.ID) {
		return nil, bad("ID de contenedor inválido")
	}
	if req.Action != "start" && req.Action != "stop" && req.Action != "restart" && req.Action != "remove" {
		return nil, bad("acción inválida")
	}
	if mock {
		return H{"ok": true}, nil
	}
	var args []string
	switch req.Action {
	case "remove":
		args = []string{"rm", "-f", "--", req.ID}
	default:
		args = []string{req.Action, "--", req.ID}
	}
	out, err := run("docker", args...)
	if err != nil {
		return nil, fmt.Errorf("docker %s: %s", req.Action, strings.TrimSpace(out))
	}
	return H{"ok": true}, nil
}

func getDockerContainerLogs(r *http.Request) (any, error) {
	if err := requireDockerArch(); err != nil {
		return nil, err
	}
	id := strings.TrimSpace(r.URL.Query().Get("id"))
	if !reDockerID.MatchString(id) {
		return nil, bad("ID de contenedor inválido")
	}
	tail := 100
	if t, err := strconv.Atoi(r.URL.Query().Get("tail")); err == nil && t > 0 && t <= 500 {
		tail = t
	}
	if mock {
		return H{"id": id, "logs": "(logs simulados)"}, nil
	}
	out, err := run("docker", "logs", "--tail", strconv.Itoa(tail), "--", id)
	if len(out) > 64<<10 {
		out = out[len(out)-(64<<10):]
	}
	if err != nil {
		return nil, fmt.Errorf("docker logs: %s", strings.TrimSpace(out))
	}
	return H{"id": id, "logs": out}, nil
}

func postDockerStackSave(r *http.Request) (any, error) {
	if err := requireDockerArch(); err != nil {
		return nil, err
	}
	var req struct {
		Name    string `json:"name"`
		Content string `json:"content"`
	}
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	req.Name = strings.TrimSpace(req.Name)
	if len(req.Content) == 0 || len(req.Content) > dockerMaxYAMLBytes || strings.Contains(req.Content, "\x00") {
		return nil, bad("contenido YAML inválido o demasiado grande (máx. 128 KB)")
	}
	dockerStackMu.Lock()
	defer dockerStackMu.Unlock()
	dir, err := dockerSafeStackDir(req.Name)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	yp := filepath.Join(dir, "docker-compose.yml")
	if fi, err := os.Lstat(yp); err == nil {
		if fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
			return nil, bad("el fichero docker-compose.yml no es un fichero regular seguro")
		}
	}
	tmp, err := os.CreateTemp(dir, ".compose-*.tmp")
	if err != nil {
		return nil, err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return nil, err
	}
	if _, err := tmp.WriteString(req.Content); err != nil {
		_ = tmp.Close()
		return nil, err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return nil, err
	}
	if err := tmp.Close(); err != nil {
		return nil, err
	}
	if err := os.Rename(tmpPath, yp); err != nil {
		return nil, err
	}
	cleanup = false
	return H{"ok": true, "name": req.Name, "stacks": listDockerStacks()}, nil
}

func postDockerStackAction(r *http.Request) (any, error) {
	if err := requireDockerArch(); err != nil {
		return nil, err
	}
	var req struct {
		Name   string `json:"name"`
		Action string `json:"action"` // up | down | pull | restart | delete
	}
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	if req.Action != "up" && req.Action != "down" && req.Action != "pull" && req.Action != "restart" && req.Action != "delete" {
		return nil, bad("acción de stack inválida")
	}
	dockerStackMu.Lock()
	defer dockerStackMu.Unlock()
	dir, err := dockerSafeStackDir(strings.TrimSpace(req.Name))
	if err != nil {
		return nil, err
	}
	if mock {
		if req.Action == "delete" {
			_ = os.RemoveAll(dir)
		}
		return H{"ok": true, "output": "Acción simulada: " + req.Action, "stacks": listDockerStacks()}, nil
	}
	yp := filepath.Join(dir, "docker-compose.yml")
	checkRegularCompose := func() error {
		fi, lerr := os.Lstat(yp)
		if lerr != nil {
			return lerr
		}
		if fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
			return bad("docker-compose.yml no es un fichero regular seguro")
		}
		return nil
	}
	if req.Action == "delete" {
		if err := checkRegularCompose(); err == nil {
			if bin, baseArgs, ok := dockerComposeCmd(); ok {
				if batchSystemdUnits([]string{"docker.service"})["docker.service"].ActiveState == "active" {
					ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
					args := append(append([]string{}, baseArgs...), "-f", yp, "down")
					cmd := exec.CommandContext(ctx, bin, args...)
					cmd.Dir = dir
					out, derr := cmd.CombinedOutput()
					cancel()
					if derr != nil {
						return nil, fmt.Errorf("compose down falló antes de borrar: %s", strings.TrimSpace(string(out)))
					}
				}
			}
		}
		if err := os.RemoveAll(dir); err != nil {
			return nil, err
		}
		return H{"ok": true, "output": "Stack eliminado", "stacks": listDockerStacks()}, nil
	}
	if err := checkRegularCompose(); err != nil {
		return nil, bad("stack inválido o no encontrado: %v", err)
	}
	bin, baseArgs, ok := dockerComposeCmd()
	if !ok {
		return nil, bad("docker compose no está instalado")
	}
	var sub []string
	switch req.Action {
	case "up":
		sub = []string{"up", "-d"}
	case "down":
		sub = []string{"down"}
	case "pull":
		sub = []string{"pull"}
	case "restart":
		sub = []string{"restart"}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	args := append(append([]string{}, baseArgs...), "-f", yp)
	args = append(args, sub...)
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	outStr := strings.TrimSpace(string(out))
	if len(outStr) > 32<<10 {
		outStr = outStr[len(outStr)-(32<<10):]
	}
	if err != nil {
		return nil, fmt.Errorf("compose %s falló: %s", req.Action, outStr)
	}
	return H{"ok": true, "output": outStr, "time": time.Now().Format("15:04:05")}, nil
}

func postDockerPrune(r *http.Request) (any, error) {
	if err := requireDockerArch(); err != nil {
		return nil, err
	}
	if mock {
		return H{"ok": true, "output": "Prune simulado (0 B liberados)"}, nil
	}
	out, err := run("docker", "system", "prune", "-f")
	if err != nil {
		return nil, fmt.Errorf("docker prune: %s", strings.TrimSpace(out))
	}
	return H{"ok": true, "output": strings.TrimSpace(out)}, nil
}
