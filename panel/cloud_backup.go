package main

import (
	"archive/zip"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"
)

// ================================================================ COPIAS A LA NUBE ENCRIPTADAS (RCLONE)

type CloudRemote struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Provider     string `json:"provider"` // b2 | s3 | sftp | drive | onedrive
	Bucket       string `json:"bucket"`
	Endpoint     string `json:"endpoint"`
	Region       string `json:"region"`
	AccessKey    string `json:"accessKey"`
	SecretKey    string `json:"secretKey,omitempty"`
	TokenJSON    string `json:"tokenJson,omitempty"`
	Host         string `json:"host"`
	Port         int    `json:"port"`
	User         string `json:"user"`
	Password     string `json:"password,omitempty"`
	CryptEnabled bool   `json:"cryptEnabled"`
	CryptPass    string `json:"cryptPass,omitempty"`
	CryptSalt    string `json:"cryptSalt,omitempty"`
	HasSecret    bool   `json:"hasSecret,omitempty"`
}

type CloudBackupJob struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Enabled    bool   `json:"enabled"`
	Src        string `json:"src"`
	RemoteID   string `json:"remoteId"`
	RemotePath string `json:"remotePath"`
	Mode       string `json:"mode"`     // copy | sync
	Schedule   string `json:"schedule"` // manual | hourly | daily | weekly
	Time       string `json:"time"`
	BWLimit    string `json:"bwLimit,omitempty"`
	LastRun    string `json:"lastRun"`
	LastStatus string `json:"lastStatus"`
	LastMsg    string `json:"lastMsg"`
}

type cloudBackupState struct {
	Remotes []CloudRemote    `json:"remotes"`
	Jobs    []CloudBackupJob `json:"jobs"`
}

var (
	cloudMu      sync.Mutex
	cloudState   cloudBackupState
	cloudLoaded  bool
	cloudRunning = map[string]bool{}
	reRemoteName = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,32}$`)
	reBWLimit    = regexp.MustCompile(`^[0-9]{1,6}[kKmMgG]?$`)
	rcloneBaseDL = "https://downloads.rclone.org"
)

// Clave pública estándar de rclone obscure (AES-256-CTR).
var rcloneCryptKey = []byte{
	0x9c, 0x93, 0x5b, 0x48, 0x73, 0x0a, 0x55, 0x4d,
	0x6b, 0xfd, 0x7c, 0x63, 0xc8, 0x86, 0xa9, 0x2b,
	0xd3, 0x90, 0x19, 0x8e, 0xb8, 0x12, 0x8a, 0xfb,
	0xf4, 0xde, 0x16, 0x2b, 0x8b, 0x95, 0xf6, 0x38,
}

func rcloneObscure(plain string) (string, error) {
	if plain == "" {
		return "", nil
	}
	blk, err := aes.NewCipher(rcloneCryptKey)
	if err != nil {
		return "", err
	}
	buf := make([]byte, aes.BlockSize+len(plain))
	iv := buf[:aes.BlockSize]
	if _, err := io.ReadFull(rand.Reader, iv); err != nil {
		return "", err
	}
	stream := cipher.NewCTR(blk, iv)
	stream.XORKeyStream(buf[aes.BlockSize:], []byte(plain))
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

func findRcloneBinary() string {
	for _, m := range dataMounts() {
		cand := filepath.Join(sysPath(m), ".jeconas-apps", "rclone", "rclone")
		if st, err := os.Stat(cand); err == nil && !st.IsDir() {
			return cand
		}
	}
	for _, p := range []string{"/usr/local/bin/rclone", "/usr/bin/rclone"} {
		if st, err := os.Stat(sysPath(p)); err == nil && !st.IsDir() {
			return sysPath(p)
		}
	}
	return ""
}

func isAllowedRcloneURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" {
		return false
	}
	h := strings.ToLower(u.Hostname())
	return h == "downloads.rclone.org" || strings.HasSuffix(h, ".rclone.org")
}

func loadCloudStateLocked() {
	if cloudLoaded {
		return
	}
	cloudLoaded = true
	if err := loadJSON("cloud-backups.json", &cloudState); err != nil {
		cloudState = cloudBackupState{}
	}
}

func saveCloudStateLocked() error {
	if err := saveJSON("cloud-backups.json", cloudState); err != nil {
		return err
	}
	_ = os.Chmod(filepath.Join(dataDir, "cloud-backups.json"), 0o600)
	return syncRcloneConfLocked()
}

func syncRcloneConfLocked() error {
	var b strings.Builder
	b.WriteString("# Generado por JecoNAS OS — NO editar manualmente\n\n")
	for _, rem := range cloudState.Remotes {
		fmt.Fprintf(&b, "[%s]\n", rem.Name)
		switch rem.Provider {
		case "b2":
			b.WriteString("type = b2\n")
			fmt.Fprintf(&b, "account = %s\n", rem.AccessKey)
			fmt.Fprintf(&b, "key = %s\n", rem.SecretKey)
		case "s3":
			b.WriteString("type = s3\n")
			if rem.Endpoint != "" {
				b.WriteString("provider = Other\n")
				fmt.Fprintf(&b, "endpoint = %s\n", rem.Endpoint)
			} else {
				b.WriteString("provider = AWS\n")
			}
			if rem.Region != "" {
				fmt.Fprintf(&b, "region = %s\n", rem.Region)
			}
			fmt.Fprintf(&b, "access_key_id = %s\n", rem.AccessKey)
			fmt.Fprintf(&b, "secret_access_key = %s\n", rem.SecretKey)
		case "sftp":
			b.WriteString("type = sftp\n")
			fmt.Fprintf(&b, "host = %s\n", rem.Host)
			if rem.Port > 0 {
				fmt.Fprintf(&b, "port = %d\n", rem.Port)
			}
			fmt.Fprintf(&b, "user = %s\n", rem.User)
			if rem.Password != "" {
				if obs, err := rcloneObscure(rem.Password); err == nil {
					fmt.Fprintf(&b, "pass = %s\n", obs)
				}
			}
		case "drive":
			b.WriteString("type = drive\n")
			b.WriteString("scope = drive.file\n")
			if rem.TokenJSON != "" {
				fmt.Fprintf(&b, "token = %s\n", strings.ReplaceAll(rem.TokenJSON, "\n", " "))
			}
		case "onedrive":
			b.WriteString("type = onedrive\n")
			if rem.TokenJSON != "" {
				fmt.Fprintf(&b, "token = %s\n", strings.ReplaceAll(rem.TokenJSON, "\n", " "))
			}
		}
		b.WriteString("\n")
		if rem.CryptEnabled && rem.CryptPass != "" {
			fmt.Fprintf(&b, "[%s_crypt]\n", rem.Name)
			b.WriteString("type = crypt\n")
			bucketPrefix := strings.Trim(rem.Bucket, "/")
			if bucketPrefix != "" {
				fmt.Fprintf(&b, "remote = %s:%s\n", rem.Name, bucketPrefix)
			} else {
				fmt.Fprintf(&b, "remote = %s:\n", rem.Name)
			}
			if obs, err := rcloneObscure(rem.CryptPass); err == nil {
				fmt.Fprintf(&b, "password = %s\n", obs)
			}
			if rem.CryptSalt != "" {
				if obs2, err := rcloneObscure(rem.CryptSalt); err == nil {
					fmt.Fprintf(&b, "password2 = %s\n", obs2)
				}
			}
			b.WriteString("filename_encryption = standard\ndirectory_name_encryption = true\n\n")
		}
	}
	cfgPath := filepath.Join(dataDir, "rclone.conf")
	return writeFileAtomic(cfgPath, []byte(b.String()), 0o600)
}

func redactCloudRemotes(list []CloudRemote) []CloudRemote {
	out := make([]CloudRemote, len(list))
	for i, r := range list {
		c := r
		c.HasSecret = r.SecretKey != "" || r.Password != "" || r.TokenJSON != "" || r.CryptPass != ""
		c.SecretKey = ""
		c.Password = ""
		c.TokenJSON = ""
		c.CryptPass = ""
		c.CryptSalt = ""
		out[i] = c
	}
	return out
}

func getCloudBackups(r *http.Request) (any, error) {
	cloudMu.Lock()
	loadCloudStateLocked()
	rems := redactCloudRemotes(cloudState.Remotes)
	jobs := append([]CloudBackupJob(nil), cloudState.Jobs...)
	cloudMu.Unlock()

	bin := findRcloneBinary()
	ver := ""
	if mock {
		if bin == "" {
			bin = "/data/.jeconas-apps/rclone/rclone"
		}
		ver = "rclone v1.69.1 (simulado)"
	} else if bin != "" {
		if out, err := run(bin, "version"); err == nil {
			ver = strings.TrimSpace(strings.SplitN(out, "\n", 2)[0])
		}
	}
	return H{
		"installed": bin != "",
		"binPath":   bin,
		"version":   ver,
		"remotes":   rems,
		"jobs":      jobs,
		"mounts":    dataMounts(),
	}, nil
}

func postCloudInstallRclone(r *http.Request) (any, error) {
	var req struct {
		Mount string `json:"mount"`
	}
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	if mock {
		return H{"ok": true, "binPath": "/data/.jeconas-apps/rclone/rclone", "version": "rclone v1.69.1 (simulado)"}, nil
	}
	archZip := "rclone-current-linux-amd64.zip"
	destBin := "/usr/local/bin/rclone"
	if runtime.GOARCH == "arm" {
		archZip = "rclone-current-linux-arm-v7.zip"
		mounts := dataMounts()
		if len(mounts) == 0 {
			return nil, bad("necesitas un volumen de datos montado para instalar rclone sin consumir flash NAND")
		}
		mp := strings.TrimSpace(req.Mount)
		valid := false
		for _, m := range mounts {
			if m == mp {
				valid = true
				break
			}
		}
		if !valid {
			mp = mounts[0]
		}
		destBin = filepath.Join(sysPath(mp), ".jeconas-apps", "rclone", "rclone")
	}

	op := "/api/backups/cloud/install-rclone"
	setTaskProgress(op, 10, "Consultando SHA256 oficial de rclone")
	defer clearTaskProgress(op)

	sumURL := rcloneBaseDL + "/SHA256SUMS"
	zipURL := rcloneBaseDL + "/" + archZip
	if !isAllowedRcloneURL(sumURL) || !isAllowedRcloneURL(zipURL) {
		return nil, bad("URL oficial de rclone no autorizada")
	}
	cli := &http.Client{Timeout: 45 * time.Second}
	respSum, err := cli.Get(sumURL)
	if err != nil {
		return nil, fmt.Errorf("error descargando SHA256SUMS de rclone: %w", err)
	}
	sumBytes, _ := io.ReadAll(io.LimitReader(respSum.Body, 512<<10))
	respSum.Body.Close()
	if respSum.StatusCode != 200 {
		return nil, fmt.Errorf("SHA256SUMS HTTP %d", respSum.StatusCode)
	}
	wantHash := parseSHA256Sums(string(sumBytes), archZip)
	if wantHash == "" {
		return nil, fmt.Errorf("no se encontró hash SHA-256 para %s en SHA256SUMS", archZip)
	}

	setTaskProgress(op, 35, "Descargando "+archZip)
	respZip, err := cli.Get(zipURL)
	if err != nil {
		return nil, fmt.Errorf("error descargando %s: %w", archZip, err)
	}
	defer respZip.Body.Close()
	if respZip.StatusCode != 200 {
		return nil, fmt.Errorf("descarga rclone HTTP %d", respZip.StatusCode)
	}
	tmpZip, err := os.CreateTemp("", "jn-rclone-*.zip")
	if err != nil {
		return nil, err
	}
	tmpZipPath := tmpZip.Name()
	defer os.Remove(tmpZipPath)

	h := sha256.New()
	if _, err := io.Copy(io.MultiWriter(tmpZip, h), io.LimitReader(respZip.Body, 128<<20)); err != nil {
		tmpZip.Close()
		return nil, err
	}
	tmpZip.Close()

	gotHash := hex.EncodeToString(h.Sum(nil))
	if !strings.EqualFold(gotHash, wantHash) {
		return nil, fmt.Errorf("verificación SHA-256 fallida para %s", archZip)
	}

	setTaskProgress(op, 75, "Extrayendo binario rclone")
	zr, err := zip.OpenReader(tmpZipPath)
	if err != nil {
		return nil, err
	}
	defer zr.Close()

	var rcloneFile *zip.File
	for _, f := range zr.File {
		if !f.FileInfo().IsDir() && filepath.Base(f.Name) == "rclone" {
			rcloneFile = f
			break
		}
	}
	if rcloneFile == nil {
		return nil, fmt.Errorf("el archivo zip de rclone no contiene el binario")
	}
	rc, err := rcloneFile.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()

	if err := os.MkdirAll(filepath.Dir(destBin), 0o755); err != nil {
		return nil, err
	}
	tmpBin, err := os.CreateTemp(filepath.Dir(destBin), ".rclone-tmp-*")
	if err != nil {
		return nil, err
	}
	tmpBinPath := tmpBin.Name()
	if _, err := io.Copy(tmpBin, io.LimitReader(rc, 128<<20)); err != nil {
		tmpBin.Close()
		os.Remove(tmpBinPath)
		return nil, err
	}
	tmpBin.Close()
	if err := os.Chmod(tmpBinPath, 0o755); err != nil {
		os.Remove(tmpBinPath)
		return nil, err
	}
	if err := os.Rename(tmpBinPath, destBin); err != nil {
		os.Remove(tmpBinPath)
		return nil, err
	}
	return H{"ok": true, "binPath": destBin}, nil
}

func validateCloudRemote(req *CloudRemote, prev *CloudRemote) error {
	req.Name = strings.TrimSpace(req.Name)
	if !reRemoteName.MatchString(req.Name) {
		return bad("nombre de remoto inválido (1-32 caracteres alfanuméricos, _ o -)")
	}
	if strings.ContainsAny(req.Bucket+req.Endpoint+req.Region+req.AccessKey+req.SecretKey+req.Host+req.User, "\r\n\x00") {
		return bad("caracteres inválidos en la configuración del remoto")
	}
	if req.TokenJSON != "" {
		if strings.ContainsAny(req.TokenJSON, "\r\n\x00") {
			return bad("Token JSON contiene saltos de línea o caracteres de control inválidos")
		}
		if !json.Valid([]byte(req.TokenJSON)) {
			return bad("Token JSON inválido")
		}
	}
	if prev != nil {
		if req.SecretKey == "" {
			req.SecretKey = prev.SecretKey
		}
		if req.Password == "" {
			req.Password = prev.Password
		}
		if req.TokenJSON == "" {
			req.TokenJSON = prev.TokenJSON
		}
		if req.CryptPass == "" {
			req.CryptPass = prev.CryptPass
		}
		if req.CryptSalt == "" {
			req.CryptSalt = prev.CryptSalt
		}
	}
	switch req.Provider {
	case "b2", "s3":
		if strings.TrimSpace(req.AccessKey) == "" || strings.TrimSpace(req.SecretKey) == "" {
			return bad("Access Key / Account ID y Secret Key obligatorios")
		}
		if strings.TrimSpace(req.Bucket) == "" {
			return bad("nombre de Bucket obligatorio")
		}
	case "sftp":
		if strings.TrimSpace(req.Host) == "" || strings.TrimSpace(req.User) == "" {
			return bad("Host y Usuario SFTP obligatorios")
		}
		if req.Port == 0 {
			req.Port = 22
		}
		if req.Port < 1 || req.Port > 65535 {
			return bad("puerto SFTP inválido")
		}
	case "drive", "onedrive":
		if strings.TrimSpace(req.TokenJSON) == "" {
			return bad("pega el token JSON OAuth generado por rclone authorize")
		}
	default:
		return bad("proveedor nube inválido (b2, s3, sftp, drive, onedrive)")
	}
	if req.CryptEnabled && len(req.CryptPass) < 8 {
		return bad("la contraseña de cifrado extremo a extremo debe tener al menos 8 caracteres")
	}
	return nil
}

func postCloudRemoteSave(r *http.Request) (any, error) {
	var req CloudRemote
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	cloudMu.Lock()
	defer cloudMu.Unlock()
	loadCloudStateLocked()

	var prev *CloudRemote
	idx := -1
	for i := range cloudState.Remotes {
		if (req.ID != "" && cloudState.Remotes[i].ID == req.ID) || (req.ID == "" && cloudState.Remotes[i].Name == req.Name) {
			p := cloudState.Remotes[i]
			prev = &p
			idx = i
			break
		}
		if cloudState.Remotes[i].Name == req.Name && cloudState.Remotes[i].ID != req.ID {
			return nil, bad("ya existe un remoto nube con el nombre '%s'", req.Name)
		}
	}
	if err := validateCloudRemote(&req, prev); err != nil {
		return nil, err
	}
	if idx < 0 {
		if len(cloudState.Remotes) >= 16 {
			return nil, bad("máximo de 16 remotos nube alcanzado")
		}
		req.ID = newID()
		cloudState.Remotes = append(cloudState.Remotes, req)
	} else {
		req.ID = cloudState.Remotes[idx].ID
		cloudState.Remotes[idx] = req
	}
	if err := saveCloudStateLocked(); err != nil {
		return nil, err
	}
	return H{"ok": true, "remotes": redactCloudRemotes(cloudState.Remotes)}, nil
}

func postCloudRemoteDelete(r *http.Request) (any, error) {
	var req struct {
		ID string `json:"id"`
	}
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	cloudMu.Lock()
	defer cloudMu.Unlock()
	loadCloudStateLocked()
	for _, j := range cloudState.Jobs {
		if j.RemoteID == req.ID {
			return nil, bad("elimina primero las tareas nube asociadas a este remoto")
		}
	}
	var keep []CloudRemote
	found := false
	for _, rem := range cloudState.Remotes {
		if rem.ID == req.ID {
			found = true
		} else {
			keep = append(keep, rem)
		}
	}
	if !found {
		return nil, bad("remoto nube no encontrado")
	}
	cloudState.Remotes = keep
	if err := saveCloudStateLocked(); err != nil {
		return nil, err
	}
	return H{"ok": true}, nil
}

func remoteTargetSpec(rem CloudRemote, subPath string) string {
	sub := strings.Trim(strings.TrimSpace(subPath), "/")
	if rem.CryptEnabled {
		if sub == "" {
			return rem.Name + "_crypt:"
		}
		return rem.Name + "_crypt:" + sub
	}
	base := strings.Trim(rem.Bucket, "/")
	if base != "" && sub != "" {
		return rem.Name + ":" + base + "/" + sub
	}
	if base != "" {
		return rem.Name + ":" + base
	}
	return rem.Name + ":" + sub
}

func postCloudRemoteTest(r *http.Request) (any, error) {
	var req struct {
		ID string `json:"id"`
	}
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	cloudMu.Lock()
	loadCloudStateLocked()
	var rem *CloudRemote
	for i := range cloudState.Remotes {
		if cloudState.Remotes[i].ID == req.ID {
			c := cloudState.Remotes[i]
			rem = &c
			break
		}
	}
	cloudMu.Unlock()
	if rem == nil {
		return nil, bad("remoto no encontrado")
	}
	if mock {
		return H{"ok": true, "msg": "Conexión verificada (simulado) con " + rem.Name}, nil
	}
	bin := findRcloneBinary()
	if bin == "" {
		return nil, bad("rclone no está instalado; instálalo primero en 1 clic")
	}
	cfgPath := filepath.Join(dataDir, "rclone.conf")
	target := remoteTargetSpec(*rem, "")
	if _, err := runCtx(30*time.Second, "", bin, "lsd", target, "--config", cfgPath, "--max-depth", "1"); err != nil {
		return nil, fmt.Errorf("error conectando a %s: %w", rem.Name, err)
	}
	return H{"ok": true, "msg": "Conexión y cifrado verificados correctamente en " + rem.Name}, nil
}

func validateCloudJob(j *CloudBackupJob) error {
	j.Name = strings.TrimSpace(j.Name)
	if len(j.Name) < 1 || len(j.Name) > 48 || strings.ContainsAny(j.Name, "\r\n\x00") {
		return bad("nombre de tarea nube inválido (1-48 caracteres)")
	}
	srcClean, _, err := resolveSafeReadableDataPath(j.Src, true)
	if err != nil {
		return bad("origen inválido: %v", err)
	}
	j.Src = srcClean
	if j.Mode == "" {
		j.Mode = "copy"
	}
	if j.Mode != "copy" && j.Mode != "sync" {
		return bad("modo inválido (usa 'copy' o 'sync')")
	}
	if j.Schedule == "" {
		j.Schedule = "manual"
	}
	if j.Schedule != "manual" && j.Schedule != "hourly" && j.Schedule != "daily" && j.Schedule != "weekly" {
		return bad("programación inválida")
	}
	if j.Time == "" {
		j.Time = "03:30"
	}
	if !reHHMM.MatchString(j.Time) {
		return bad("hora inválida (HH:MM)")
	}
	j.RemotePath = strings.Trim(strings.TrimSpace(j.RemotePath), "/")
	if strings.Contains(j.RemotePath, "..") || strings.ContainsAny(j.RemotePath, "\r\n\x00\\") {
		return bad("ruta remota inválida")
	}
	j.BWLimit = strings.TrimSpace(j.BWLimit)
	if j.BWLimit != "" && !reBWLimit.MatchString(j.BWLimit) {
		return bad("límite de ancho de banda inválido (ej: 2M, 500K)")
	}
	remExists := false
	for _, r := range cloudState.Remotes {
		if r.ID == j.RemoteID {
			remExists = true
			break
		}
	}
	if !remExists {
		return bad("remoto nube seleccionado no encontrado")
	}
	return nil
}

func postCloudJobSave(r *http.Request) (any, error) {
	var req CloudBackupJob
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	cloudMu.Lock()
	defer cloudMu.Unlock()
	loadCloudStateLocked()
	if err := validateCloudJob(&req); err != nil {
		return nil, err
	}
	if req.ID == "" {
		if len(cloudState.Jobs) >= 32 {
			return nil, bad("máximo de 32 tareas nube alcanzado")
		}
		req.ID = newID()
		req.LastStatus = "idle"
		cloudState.Jobs = append(cloudState.Jobs, req)
	} else {
		found := false
		for i, cur := range cloudState.Jobs {
			if cur.ID == req.ID {
				req.LastRun = cur.LastRun
				req.LastStatus = cur.LastStatus
				req.LastMsg = cur.LastMsg
				cloudState.Jobs[i] = req
				found = true
				break
			}
		}
		if !found {
			return nil, bad("tarea nube no encontrada")
		}
	}
	if err := saveCloudStateLocked(); err != nil {
		return nil, err
	}
	return H{"ok": true, "jobs": cloudState.Jobs}, nil
}

func postCloudJobDelete(r *http.Request) (any, error) {
	var req struct {
		ID string `json:"id"`
	}
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	cloudMu.Lock()
	defer cloudMu.Unlock()
	loadCloudStateLocked()
	var keep []CloudBackupJob
	found := false
	for _, j := range cloudState.Jobs {
		if j.ID == req.ID {
			found = true
		} else {
			keep = append(keep, j)
		}
	}
	if !found {
		return nil, bad("tarea nube no encontrada")
	}
	cloudState.Jobs = keep
	if err := saveCloudStateLocked(); err != nil {
		return nil, err
	}
	return H{"ok": true}, nil
}

func runCloudBackupJob(id string) {
	cloudMu.Lock()
	loadCloudStateLocked()
	var job *CloudBackupJob
	var rem *CloudRemote
	for i := range cloudState.Jobs {
		if cloudState.Jobs[i].ID == id {
			c := cloudState.Jobs[i]
			job = &c
			cloudState.Jobs[i].LastStatus = "running"
			cloudState.Jobs[i].LastMsg = "Subiendo a la nube..."
			break
		}
	}
	if job != nil {
		for i := range cloudState.Remotes {
			if cloudState.Remotes[i].ID == job.RemoteID {
				rc := cloudState.Remotes[i]
				rem = &rc
				break
			}
		}
	}
	if job == nil || rem == nil || cloudRunning[id] {
		cloudMu.Unlock()
		return
	}
	cloudRunning[id] = true
	_ = saveCloudStateLocked()
	cloudMu.Unlock()

	defer func() {
		cloudMu.Lock()
		delete(cloudRunning, id)
		cloudMu.Unlock()
	}()

	nowStr := time.Now().Format("2006-01-02 15:04:05")
	finish := func(status, msg string) {
		cloudMu.Lock()
		for i := range cloudState.Jobs {
			if cloudState.Jobs[i].ID == id {
				cloudState.Jobs[i].LastRun = nowStr
				cloudState.Jobs[i].LastStatus = status
				cloudState.Jobs[i].LastMsg = msg
				break
			}
		}
		_ = saveCloudStateLocked()
		cloudMu.Unlock()
	}

	if mock {
		time.Sleep(300 * time.Millisecond)
		finish("ok", "Copia nube cifrada completada (simulada)")
		return
	}
	bin := findRcloneBinary()
	if bin == "" {
		finish("error", "rclone no instalado")
		return
	}
	_, srcHost, err := resolveSafeReadableDataPath(job.Src, true)
	if err != nil {
		finish("error", "origen inválido: "+err.Error())
		return
	}
	target := remoteTargetSpec(*rem, job.RemotePath)
	cfgPath := filepath.Join(dataDir, "rclone.conf")
	args := []string{job.Mode, srcHost, target, "--config", cfgPath, "--transfers", "2", "--checkers", "4"}
	if job.BWLimit != "" {
		args = append(args, "--bwlimit", job.BWLimit)
	}
	if _, err := runCtx(12*time.Hour, "", bin, args...); err != nil {
		finish("error", err.Error())
		notifyAlert("cloud-bk-"+job.ID, "Error en copia nube: "+job.Name, err.Error())
		return
	}
	finish("ok", "Completado hacia "+target)
}

func postCloudJobRun(r *http.Request) (any, error) {
	var req struct {
		ID string `json:"id"`
	}
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	cloudMu.Lock()
	loadCloudStateLocked()
	exists := false
	for _, j := range cloudState.Jobs {
		if j.ID == req.ID {
			exists = true
			break
		}
	}
	cloudMu.Unlock()
	if !exists {
		return nil, bad("tarea nube no encontrada")
	}
	go runCloudBackupJob(req.ID)
	return H{"ok": true, "msg": "Copia a la nube iniciada en segundo plano"}, nil
}

func cloudBackupSchedulerLoop() {
	if mock {
		return
	}
	time.Sleep(2 * time.Minute)
	lastTick := map[string]string{}
	for {
		now := time.Now()
		hm := now.Format("15:04")
		day := now.Format("2006-01-02")
		hourKey := now.Format("2006-01-02 15")

		cloudMu.Lock()
		loadCloudStateLocked()
		jobsCopy := append([]CloudBackupJob(nil), cloudState.Jobs...)
		cloudMu.Unlock()

		for _, j := range jobsCopy {
			if !j.Enabled || j.Schedule == "manual" {
				continue
			}
			due := false
			key := ""
			switch j.Schedule {
			case "hourly":
				if now.Minute() == 15 {
					key = hourKey
					due = lastTick[j.ID] != key
				}
			case "daily":
				if hm == j.Time {
					key = day
					due = lastTick[j.ID] != key
				}
			case "weekly":
				if now.Weekday() == time.Sunday && hm == j.Time {
					key = day
					due = lastTick[j.ID] != key
				}
			}
			if due {
				lastTick[j.ID] = key
				go runCloudBackupJob(j.ID)
			}
		}
		time.Sleep(45 * time.Second)
	}
}
