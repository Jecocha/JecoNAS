package main

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"sync"
)

type ShareProtocol struct {
	Enabled     bool   `json:"enabled"`
	ReadOnly    bool   `json:"readOnly"`
	GuestOk     bool   `json:"guestOk"`
	Allowed     string `json:"allowed"`     // para NFS (p.ej. 192.168.1.0/24 o *)
	Users       string `json:"users"`       // usuarios permitidos (separados por coma o espacio)
	Recycle            bool   `json:"recycle"`                      // Papelera de reciclaje SMB (.recycle)
	TimeMachine        bool   `json:"timeMachine"`                  // Soporte Apple Time Machine (vfs_fruit)
	TimeMachineMaxSize int    `json:"timeMachineMaxSizeGB,omitempty"` // Límite Time Machine en GB (0 = sin límite)
}

type ShareFolder struct {
	Name    string        `json:"name"`
	Path    string        `json:"path"`
	Comment string        `json:"comment"`
	QuotaGB int           `json:"quotaGB,omitempty"` // Cuota máxima de espacio (0 = sin límite)
	SMB     ShareProtocol `json:"smb"`
	NFS     ShareProtocol `json:"nfs"`
	FTP     ShareProtocol `json:"ftp"`
	Rsync   ShareProtocol `json:"rsync"`
}

type FTPConfig struct {
	LocalRoot       string `json:"localRoot"`
	AnonymousEnable bool   `json:"anonymousEnable"`
	WriteEnable     bool   `json:"writeEnable"`
	ChrootLocal     bool   `json:"chrootLocal"`
}

type ShareServiceStatus struct {
	Name    string `json:"name"`
	Running bool   `json:"running"`
	Enabled bool   `json:"enabled"`
	Port    int    `json:"port"`
}

var (
	sharesMu     sync.Mutex
	shares       []ShareFolder
	sharesLoaded bool
	ftpCfg       FTPConfig
)

var reShareName = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,32}$`)

func loadShares() {
	if sharesLoaded {
		return
	}
	sharesLoaded = true
	if err := loadJSON("shares.json", &shares); err != nil {
		shares = []ShareFolder{}
		_ = saveJSON("shares.json", shares)
	}
	if err := loadJSON("ftp.json", &ftpCfg); err != nil {
		ftpCfg = FTPConfig{LocalRoot: "/data", AnonymousEnable: false, WriteEnable: true, ChrootLocal: true}
	}
}

func getServiceStatus(svc string, port int) ShareServiceStatus {
	st := ShareServiceStatus{Name: svc, Port: port}
	if mock {
		runSt, enSt := mockServiceState(svc)
		st.Running = runSt
		st.Enabled = enSt
		return st
	}
	out, _ := run("systemctl", "is-active", svc)
	st.Running = strings.TrimSpace(out) == "active"
	out, _ = run("systemctl", "is-enabled", svc)
	st.Enabled = strings.TrimSpace(out) == "enabled"
	return st
}

func getShares(r *http.Request) (any, error) {
	sharesMu.Lock()
	defer sharesMu.Unlock()
	loadShares()

	uMap := batchSystemdUnits([]string{"smbd.service", "nfs-server.service", "vsftpd.service", "rsync.service"})
	svcInfo := func(name string, port int) ShareServiceStatus {
		u := uMap[name+".service"]
		return ShareServiceStatus{
			Name:    name,
			Port:    port,
			Running: u.ActiveState == "active",
			Enabled: u.UnitFileState == "enabled",
		}
	}
	services := []ShareServiceStatus{
		svcInfo("smbd", 445),
		svcInfo("nfs-server", 2049),
		svcInfo("vsftpd", 21),
		svcInfo("rsync", 873),
	}

	return H{
		"shares":    shares,
		"services":  services,
		"mounts":    dataMounts(),
		"ftp":       ftpCfg,
		"discovery": loadDiscoveryConfig(),
	}, nil
}

func ensureRsyncSecrets() string {
	secFile := filepath.Join(dataDir, "rsyncd.secrets")
	if _, err := os.Stat(secFile); err != nil {
		line := "jeconas:rs-" + newID() + newID() + "\n"
		_ = os.WriteFile(secFile, []byte(line), 0o600)
	}
	_ = os.Chmod(secFile, 0o600)
	return secFile
}

func syncShareConfigs() error {
	// 1. Samba (/etc/samba/smb.conf)
	var sb strings.Builder
	nbName := strings.ToUpper(strings.TrimSpace(getHostname()))
	if nbName == "" {
		nbName = "JECONAS"
	}
	if len(nbName) > 15 {
		nbName = nbName[:15]
	}
	mapGuest := "Never"
	for _, sh := range shares {
		if sh.SMB.Enabled && sh.SMB.GuestOk {
			mapGuest = "Bad User"
			break
		}
	}
	fmt.Fprintf(&sb, `# Generado automaticamente por JecoNAS %s
[global]
   workgroup = WORKGROUP
   server string = JecoNAS RN104
   netbios name = %s
   server role = standalone server
   security = user
   server min protocol = SMB2
   smb encrypt = desired
   map to guest = %s`, Version, nbName, mapGuest)
	sb.WriteString(`
   dns proxy = no
   log file = /var/log/samba/log.%m
   max log size = 1000
   panic action = /usr/share/samba/panic-action %d

   # Tuning de red Marvell Armada 370
   use sendfile = yes
   aio read size = 16384
   aio write size = 16384
   min receivefile size = 16384
   socket options = TCP_NODELAY IPTOS_LOWDELAY SO_RCVBUF=131072 SO_SNDBUF=131072
   server signing = auto
   client signing = auto
   ea support = yes
   getwd cache = yes

`)

	for _, s := range shares {
		if !s.SMB.Enabled {
			continue
		}
		fmt.Fprintf(&sb, "[%s]\n", s.Name)
		fmt.Fprintf(&sb, "   path = %s\n", s.Path)
		if s.Comment != "" {
			fmt.Fprintf(&sb, "   comment = %s\n", s.Comment)
		}
		sb.WriteString("   browseable = yes\n")
		if s.SMB.ReadOnly {
			sb.WriteString("   read only = yes\n")
		} else {
			sb.WriteString("   read only = no\n   writable = yes\n   force group = users\n   create mask = 0664\n   directory mask = 2775\n")
		}
		if s.SMB.GuestOk {
			sb.WriteString("   guest ok = yes\n")
		} else {
			sb.WriteString("   guest ok = no\n")
		}
		if strings.TrimSpace(s.SMB.Users) != "" {
			fmt.Fprintf(&sb, "   valid users = %s\n", strings.TrimSpace(s.SMB.Users))
		}
		var vfsObjs []string
		if s.SMB.Recycle {
			vfsObjs = append(vfsObjs, "recycle")
			sb.WriteString("   recycle:repository = .recycle\n   recycle:keeptree = yes\n   recycle:versions = yes\n   recycle:touch = yes\n   recycle:exclude = *.tmp,*.temp,~$*\n")
		}
		if s.SMB.TimeMachine {
			vfsObjs = append(vfsObjs, "catia", "fruit", "streams_xattr")
			sb.WriteString("   fruit:time machine = yes\n   fruit:metadata = stream\n   fruit:aapl = yes\n   fruit:locking = none\n   fruit:encoding = native\n   fruit:wipe_intentionally_left_blank_rfork = yes\n   fruit:delete_empty_adfiles = yes\n")
			if s.SMB.TimeMachineMaxSize > 0 {
				fmt.Fprintf(&sb, "   fruit:time machine max size = %dG\n", s.SMB.TimeMachineMaxSize)
			}
		}
		if len(vfsObjs) > 0 {
			fmt.Fprintf(&sb, "   vfs objects = %s\n", strings.Join(vfsObjs, " "))
		}
		if s.QuotaGB > 0 {
			sb.WriteString("   dfree command = /usr/local/sbin/jeconas-dfree\n   dfree cache time = 60\n")
		}
		sb.WriteString("\n")
	}

	_ = syncQuotasAndDfreeHelperLocked()
	_ = writeSys("/etc/samba/smb.conf", sb.String(), 0o644)
	reloadServiceIfActive("smbd")

	// 2. NFS (/etc/exports) — root_squash por defecto para seguridad LAN
	var nb strings.Builder
	nb.WriteString("# Generado por JecoNAS 7.0.0\n")
	for _, s := range shares {
		if !s.NFS.Enabled {
			continue
		}
		allowed := strings.TrimSpace(s.NFS.Allowed)
		if allowed == "" {
			allowed = "192.168.0.0/16"
		}
		ro := "rw"
		if s.NFS.ReadOnly {
			ro = "ro"
		}
		fmt.Fprintf(&nb, "\"%s\" %s(%s,sync,no_subtree_check,root_squash)\n", s.Path, allowed, ro)
	}
	_ = writeSys("/etc/exports", nb.String(), 0o644)
	if !mock {
		_, _ = run("exportfs", "-ra")
	}

	// 3. Rsync (/etc/rsyncd.conf) — chroot activo, restringido a LAN y autenticado
	rsyncSecrets := ensureRsyncSecrets()
	rcfg := loadRsyncServerConf()
	uid, gid := "nobody", "nogroup"
	if rcfg.RunAs == "admin" {
		uid, gid = "root", "users"
	}
	var rb strings.Builder
	fmt.Fprintf(&rb, "# Generado por JecoNAS %s\nuid = %s\ngid = %s\nuse chroot = yes\nmax connections = 10\nhosts allow = %s\nsyslog facility = local5\npid file = /run/rsyncd.pid\n\n",
		Version, uid, gid, rcfg.AllowHosts)
	for _, s := range shares {
		if !s.Rsync.Enabled {
			continue
		}
		fmt.Fprintf(&rb, "[%s]\n", s.Name)
		fmt.Fprintf(&rb, "path = %s\n", s.Path)
		if s.Comment != "" {
			fmt.Fprintf(&rb, "comment = %s\n", s.Comment)
		}
		fmt.Fprintf(&rb, "auth users = %s\nsecrets file = %s\n", rcfg.User, rsyncSecrets)
		if s.Rsync.ReadOnly {
			rb.WriteString("read only = true\n")
		} else {
			rb.WriteString("read only = false\n")
		}
		rb.WriteString("list = yes\n\n")
	}
	_ = writeSys("/etc/rsyncd.conf", rb.String(), 0o644)
	reloadServiceIfActive("rsync")

	// 4. FTP (/etc/vsftpd.conf)
	_ = syncVsftpd()
	return nil
}

func syncVsftpd() error {
	root := ftpCfg.LocalRoot
	if root == "" {
		root = "/data"
	}
	yn := func(b bool) string {
		if b {
			return "YES"
		}
		return "NO"
	}
	cfg := fmt.Sprintf(`# Generado por JecoNAS 7.0.0
listen=YES
listen_ipv6=NO
anonymous_enable=%s
anon_root=%s
local_enable=YES
local_root=%s
write_enable=%s
local_umask=022
dirmessage_enable=YES
use_localtime=YES
xferlog_enable=YES
connect_from_port_20=YES
chroot_local_user=%s
allow_writeable_chroot=YES
secure_chroot_dir=/var/run/vsftpd/empty
pam_service_name=vsftpd
utf8_filesystem=YES
`, yn(ftpCfg.AnonymousEnable), root, root, yn(ftpCfg.WriteEnable), yn(ftpCfg.ChrootLocal))
	if err := writeSys("/etc/vsftpd.conf", cfg, 0o644); err != nil {
		return err
	}
	reloadServiceIfActive("vsftpd")
	return nil
}

func reloadServiceIfActive(svc string) {
	if mock {
		return
	}
	if _, err := run("systemctl", "is-active", "--quiet", svc); err == nil {
		_ = withRaidResyncThrottled(func() error {
			_, e := runCtx(60*time.Second, "", "systemctl", "try-reload-or-restart", svc)
			return e
		})
	}
}

// pruneOrphanedSharesForMount elimina carpetas compartidas huérfanas al borrar/desmontar un volumen.
func pruneOrphanedSharesForMount(mount string) int {
	cleanMount := filepath.Clean(strings.TrimSpace(mount))
	if cleanMount == "" || cleanMount == "/" || cleanMount == "." {
		return 0
	}
	sharesMu.Lock()
	defer sharesMu.Unlock()
	loadShares()
	kept := make([]ShareFolder, 0, len(shares))
	removed := 0
	for _, s := range shares {
		sp := filepath.Clean(strings.TrimSpace(s.Path))
		if sp == cleanMount || strings.HasPrefix(sp, cleanMount+"/") {
			removed++
			continue
		}
		kept = append(kept, s)
	}
	if removed > 0 {
		shares = kept
		_ = saveJSON("shares.json", shares)
		_ = syncShareConfigs()
	}
	return removed
}

var (
	reNFSAllowed   = regexp.MustCompile(`^(\*|[A-Za-z0-9.:/_-]{1,64})$`)
	reSharePathStr = regexp.MustCompile(`^/[a-zA-Z0-9._/@ -]{1,200}$`)
)

func isUnderDataMount(p string, allowMountRoot bool) bool {
	clean := filepath.Clean(p)
	for _, m := range dataMounts() {
		cm := filepath.Clean(m)
		if allowMountRoot && clean == cm {
			return true
		}
		if strings.HasPrefix(clean, cm+"/") {
			return true
		}
	}
	return false
}

func hasSnapshotsSegment(clean string) bool {
	for _, seg := range strings.Split(clean, "/") {
		if seg == ".snapshots" {
			return true
		}
	}
	return false
}

func validateSharePath(p string) (string, error) {
	p = strings.TrimSpace(p)
	if p == "" || strings.ContainsAny(p, "\r\n#;[]\x00\"") || !filepath.IsAbs(p) {
		return "", bad("Ruta compartida inválida")
	}
	clean := filepath.Clean(p)
	if clean == "/" || strings.Contains(clean, "..") || hasSnapshotsSegment(clean) || !reSharePathStr.MatchString(clean) {
		return "", bad("Ruta compartida inválida (usa p. ej. /data/musica, no .snapshots)")
	}
	if !isUnderDataMount(clean, true) {
		return "", bad("La ruta '%s' debe estar dentro de un volumen de datos montado (ej. /data)", clean)
	}
	if hasSymlinkComponent(fsRoot, sysPath(clean)) {
		return "", bad("La ruta '%s' no puede contener enlaces simbólicos", clean)
	}
	return clean, nil
}

func postShareSave(r *http.Request) (any, error) {
	var s ShareFolder
	if err := readJSON(r, &s); err != nil {
		return nil, err
	}
	if !reShareName.MatchString(s.Name) {
		return nil, bad("Nombre de recurso compartido inválido (1-32 caracteres alfanuméricos)")
	}
	switch strings.ToLower(s.Name) {
	case "global", "homes", "printers":
		return nil, bad("Nombre de recurso reservado por Samba: %s", s.Name)
	}
	cleanPath, err := validateSharePath(s.Path)
	if err != nil {
		return nil, err
	}
	s.Path = cleanPath
	if s.QuotaGB < 0 || s.QuotaGB > 1000000 {
		return nil, bad("cuota fuera de rango (0 - 1.000.000 GB)")
	}
	if s.SMB.TimeMachineMaxSize < 0 || s.SMB.TimeMachineMaxSize > 1000000 {
		return nil, bad("tamaño máximo de Time Machine fuera de rango")
	}
	s.Comment = strings.TrimSpace(s.Comment)
	if strings.ContainsAny(s.Comment, "\r\n#;[]\x00") {
		return nil, bad("Caracteres inválidos en el comentario del recurso")
	}
	if strings.TrimSpace(s.SMB.Users) != "" {
		var cleanUsers []string
		for _, tok := range strings.FieldsFunc(s.SMB.Users, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' }) {
			if !reUsername.MatchString(tok) {
				return nil, bad("Usuario SMB inválido: %s", tok)
			}
			cleanUsers = append(cleanUsers, tok)
		}
		s.SMB.Users = strings.Join(cleanUsers, " ")
	}
	if s.NFS.Enabled {
		s.NFS.Allowed = strings.TrimSpace(s.NFS.Allowed)
		if s.NFS.Allowed == "" {
			s.NFS.Allowed = "192.168.0.0/16"
		}
		if !reNFSAllowed.MatchString(s.NFS.Allowed) {
			return nil, bad("Cliente/subred NFS inválida: %s", s.NFS.Allowed)
		}
	}

	sharesMu.Lock()
	defer sharesMu.Unlock()
	loadShares()

	fullPath := sysPath(s.Path)
	if err := os.MkdirAll(fullPath, 0o775); err != nil {
		return nil, fmt.Errorf("no se pudo crear la carpeta %s: %w", s.Path, err)
	}
	if !mock {
		if gid := lookupGID("users"); gid > 0 {
			_ = os.Chown(fullPath, 0, gid)
		}
		_ = os.Chmod(fullPath, 0o2775)
	}

	found := false
	for i, cur := range shares {
		if cur.Name == s.Name {
			shares[i] = s
			found = true
			break
		}
	}
	if !found {
		shares = append(shares, s)
	}

	if err := saveJSON("shares.json", shares); err != nil {
		return nil, err
	}
	_ = syncShareConfigs()
	return H{"ok": true}, nil
}

func postShareDelete(r *http.Request) (any, error) {
	var req struct {
		Name    string `json:"name"`
		DelData bool   `json:"delData"`
	}
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}

	sharesMu.Lock()
	defer sharesMu.Unlock()
	loadShares()

	var keep []ShareFolder
	var toDel *ShareFolder
	for _, s := range shares {
		if s.Name == req.Name {
			sCopy := s
			toDel = &sCopy
		} else {
			keep = append(keep, s)
		}
	}

	if toDel == nil {
		return nil, bad("Recurso compartido no encontrado")
	}
	if req.DelData && !isUnderDataMount(filepath.Clean(toDel.Path), false) {
		return nil, bad("No se permite borrar los archivos de la raíz del volumen o fuera de un volumen de datos")
	}

	shares = keep
	_ = saveJSON("shares.json", shares)
	_ = syncShareConfigs()

	if req.DelData && toDel.Path != "" {
		clean := filepath.Clean(toDel.Path)
		if isUnderDataMount(clean, false) {
			_ = os.RemoveAll(sysPath(clean))
		}
	}

	return H{"ok": true}, nil
}

func postShareRecycleEmpty(r *http.Request) (any, error) {
	var req struct {
		Name string `json:"name"`
	}
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	sharesMu.Lock()
	defer sharesMu.Unlock()
	loadShares()
	var target *ShareFolder
	for i := range shares {
		if shares[i].Name == req.Name {
			target = &shares[i]
			break
		}
	}
	if target == nil {
		return nil, bad("Recurso compartido no encontrado")
	}
	cleanRec := filepath.Clean(filepath.Join(target.Path, ".recycle"))
	if !isUnderDataMount(cleanRec, false) {
		return nil, bad("Ruta de papelera fuera de volumen de datos")
	}
	hostRec := sysPath(cleanRec)
	if hasSymlinkComponent(fsRoot, hostRec) {
		return nil, bad("Ruta de papelera inválida (enlace simbólico)")
	}
	des, err := os.ReadDir(hostRec)
	if err == nil {
		for _, d := range des {
			_ = os.RemoveAll(filepath.Join(hostRec, d.Name()))
		}
	}
	return H{"ok": true, "msg": "Papelera vaciada para " + target.Name}, nil
}

func stopNFSCompanionServices() {
	_, _ = runCtx(30*time.Second, "", "systemctl", "stop", "rpcbind.socket", "rpcbind.service", "nfs-blkmap.service")
}

func postShareService(r *http.Request) (any, error) {
	defer invalidateHomeCache()
	var req struct {
		Service string `json:"service"` // smbd, nfs-server, vsftpd, rsync
		Enable  bool   `json:"enable"`
	}
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}

	allowed := map[string]bool{"smbd": true, "nfs-server": true, "vsftpd": true, "rsync": true}
	if !allowed[req.Service] {
		return nil, bad("Servicio no permitido")
	}

	if mock {
		act := "stop"
		if req.Enable {
			act = "start"
		}
		mockServiceAction(req.Service, act)
		return H{"ok": true}, nil
	}

	sharesMu.Lock()
	defer sharesMu.Unlock()
	enOut, _ := run("systemctl", "is-enabled", req.Service)
	isEnabled := strings.TrimSpace(enOut) == "enabled"
	var err error
	_ = withRaidResyncThrottled(func() error {
		if req.Enable {
			if req.Service == "nfs-server" {
				_, _ = runCtx(30*time.Second, "", "systemctl", "start", "rpcbind.socket", "rpcbind.service")
			}
			if isEnabled {
				_, err = runCtx(120*time.Second, "", "systemctl", "start", req.Service)
			} else {
				_, err = runCtx(120*time.Second, "", "systemctl", "enable", "--now", req.Service)
			}
			return err
		}
		if !isEnabled {
			_, err = runCtx(120*time.Second, "", "systemctl", "stop", req.Service)
		} else {
			_, err = runCtx(120*time.Second, "", "systemctl", "disable", "--now", req.Service)
		}
		if req.Service == "nfs-server" {
			stopNFSCompanionServices()
		}
		return err
	})
	return H{"ok": err == nil}, err
}

func postFTPRoot(r *http.Request) (any, error) {
	var req FTPConfig
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	cleanRoot, err := validateSharePath(req.LocalRoot)
	if err != nil {
		return nil, bad("Directorio raiz FTP invalido (usa un volumen montado, p. ej. /data)")
	}
	req.LocalRoot = cleanRoot
	sharesMu.Lock()
	defer sharesMu.Unlock()
	loadShares()
	ftpCfg = req
	_ = saveJSON("ftp.json", ftpCfg)
	if err := syncVsftpd(); err != nil {
		return nil, err
	}
	return H{"ok": true, "ftp": ftpCfg}, nil
}


// ---------------------------------------------------------------- CONFIGURACIÓN SERVIDOR RSYNC

type RsyncServerConf struct {
	User       string `json:"user"`
	RunAs      string `json:"runAs"` // nobody | admin
	AllowHosts string `json:"allowHosts"`
}

func loadRsyncServerConf() RsyncServerConf {
	var c RsyncServerConf
	if err := loadJSON("rsync-server.json", &c); err != nil {
		c = RsyncServerConf{
			User:       "jeconas",
			RunAs:      "admin",
			AllowHosts: "10.0.0.0/8 172.16.0.0/12 192.168.0.0/16 127.0.0.1",
		}
	}
	if !reUsername.MatchString(c.User) {
		c.User = "jeconas"
	}
	if c.RunAs != "admin" && c.RunAs != "nobody" {
		c.RunAs = "admin"
	}
	if strings.TrimSpace(c.AllowHosts) == "" {
		c.AllowHosts = "10.0.0.0/8 172.16.0.0/12 192.168.0.0/16 127.0.0.1"
	}
	return c
}

func getRsyncConfig(r *http.Request) (any, error) {
	c := loadRsyncServerConf()
	sec := readFileTrim(ensureRsyncSecrets())
	hasPass := strings.Contains(sec, ":")
	return H{"config": c, "hasPassword": hasPass}, nil
}

func postRsyncConfig(r *http.Request) (any, error) {
	var req struct {
		User       string `json:"user"`
		Password   string `json:"password"`
		RunAs      string `json:"runAs"`
		AllowHosts string `json:"allowHosts"`
	}
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	req.User = strings.TrimSpace(req.User)
	if !reUsername.MatchString(req.User) {
		return nil, bad("usuario Rsync inválido")
	}
	if req.RunAs != "admin" && req.RunAs != "nobody" {
		return nil, bad("modo de permisos Rsync inválido (admin o nobody)")
	}
	req.AllowHosts = strings.TrimSpace(req.AllowHosts)
	if req.AllowHosts == "" || strings.ContainsAny(req.AllowHosts, "\r\n#;[]\x00") {
		return nil, bad("redes permitidas Rsync inválidas")
	}
	if req.Password != "" {
		if len(req.Password) < 6 || len(req.Password) > 128 || strings.ContainsAny(req.Password, "\r\n:\x00") {
			return nil, bad("contraseña Rsync inválida (6-128 chars, sin ':')")
		}
		secFile := ensureRsyncSecrets()
		if err := os.WriteFile(secFile, []byte(req.User+":"+req.Password+"\n"), 0o600); err != nil {
			return nil, err
		}
		_ = os.Chmod(secFile, 0o600)
	} else {
		// Si cambió el nombre de usuario, conservar la contraseña existente
		secFile := ensureRsyncSecrets()
		raw := readFileTrim(secFile)
		if parts := strings.SplitN(raw, ":", 2); len(parts) == 2 && parts[0] != req.User {
			_ = os.WriteFile(secFile, []byte(req.User+":"+parts[1]+"\n"), 0o600)
		}
	}
	cfg := RsyncServerConf{User: req.User, RunAs: req.RunAs, AllowHosts: req.AllowHosts}
	if err := saveJSON("rsync-server.json", cfg); err != nil {
		return nil, err
	}
	sharesMu.Lock()
	loadShares()
	err := syncShareConfigs()
	sharesMu.Unlock()
	if err != nil {
		return nil, err
	}
	return H{"ok": true, "config": cfg}, nil
}
