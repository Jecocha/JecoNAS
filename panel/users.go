package main

import (
	"bufio"
	"fmt"
	"net/http"
	"os"
	"os/user"
	"regexp"
	"strconv"
	"strings"
)

type UserInfo struct {
	Username string `json:"username"`
	UID      int    `json:"uid"`
	GID      int    `json:"gid"`
	Home     string `json:"home"`
	Shell    string `json:"shell"`
	SmbUser  bool   `json:"smbUser"`
	Admin    bool   `json:"admin"`
}

var reUsername = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,31}$`)

func listSmbUsers() map[string]bool {
	m := map[string]bool{}
	if mock {
		m["usuario"] = true
		m["media"] = true
		return m
	}
	out, err := run("pdbedit", "-L")
	if err == nil {
		for _, l := range strings.Split(out, "\n") {
			parts := strings.Split(l, ":")
			if len(parts) >= 1 && parts[0] != "" {
				m[parts[0]] = true
			}
		}
	}
	return m
}

func getUsers(r *http.Request) (any, error) {
	smbUsers := listSmbUsers()
	var users []UserInfo

	if mock {
		return H{"users": mockUsers()}, nil
	}
	f, err := os.Open(sysPath("/etc/passwd"))
	if err != nil {
		return nil, err
	}
	defer f.Close()

	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.Split(line, ":")
		if len(parts) < 7 {
			continue
		}
		uid, _ := strconv.Atoi(parts[2])
		gid, _ := strconv.Atoi(parts[3])
		uname := parts[0]
		shell := parts[6]

		if uid == 65534 || uname == "nobody" {
			continue
		}
		// Mostrar usuarios con UID >= 1000, o root/admin, o que tengan login shell
		if uid >= 1000 || uname == "root" || uname == "admin" || smbUsers[uname] {
			if strings.HasSuffix(shell, "nologin") && !smbUsers[uname] && uid < 1000 {
				continue
			}
			users = append(users, UserInfo{
				Username: uname,
				UID:      uid,
				GID:      gid,
				Home:     parts[5],
				Shell:    shell,
				SmbUser:  smbUsers[uname],
				Admin:    uid == 0 || isUserInGroup(uname, "sudo"),
			})
		}
	}

	return H{"users": users}, nil
}

func isUserInGroup(username, groupname string) bool {
	if mock {
		return username == "admin" || username == "usuario"
	}
	grpFile := sysPath("/etc/group")
	f, err := os.Open(grpFile)
	if err != nil {
		return false
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		parts := strings.Split(sc.Text(), ":")
		if len(parts) >= 4 && parts[0] == groupname {
			members := strings.Split(parts[3], ",")
			for _, m := range members {
				if strings.TrimSpace(m) == username {
					return true
				}
			}
		}
	}
	return false
}

func validUserPass(p string) error {
	if len(p) < 6 {
		return bad("La contraseña debe tener al menos 6 caracteres")
	}
	if len(p) > 256 || strings.ContainsAny(p, "\r\n\x00") {
		return bad("Caracteres inválidos en la contraseña")
	}
	return nil
}

func lookupUID(username string) (int, bool) {
	f, err := os.Open(sysPath("/etc/passwd"))
	if err != nil {
		return -1, false
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		parts := strings.Split(sc.Text(), ":")
		if len(parts) >= 3 && parts[0] == username {
			uid, err := strconv.Atoi(parts[2])
			return uid, err == nil
		}
	}
	return -1, false
}

func postUserAdd(r *http.Request) (any, error) {
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
		Smb      bool   `json:"smb"`
		Admin    bool   `json:"admin"`
	}
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	if !reUsername.MatchString(req.Username) {
		return nil, bad("Nombre de usuario inválido (letras minúsculas, números, _, -)")
	}
	if err := validUserPass(req.Password); err != nil {
		return nil, err
	}

	// Crear usuario Linux
	if mock {
		mockAddUser(req.Username, req.Smb, req.Admin)
		return H{"ok": true}, nil
	}

	groups := "users"
	if req.Admin {
		groups = "users,sudo"
	}
	_, err := run("useradd", "-m", "-s", "/bin/bash", "-G", groups, "--", req.Username)
	if err != nil {
		return nil, fmt.Errorf("error al crear usuario: %w", err)
	}

	// Configurar contraseña Linux
	_, err = runIn(fmt.Sprintf("%s:%s\n", req.Username, req.Password), "chpasswd")
	if err != nil {
		return nil, fmt.Errorf("error al asignar contraseña: %w", err)
	}

	// Sincronizar con Samba si está marcado
	if req.Smb {
		_, err = runIn(fmt.Sprintf("%s\n%s\n", req.Password, req.Password), "smbpasswd", "-a", "-s", "--", req.Username)
		if err != nil {
			logCmd(fmt.Sprintf("smbpasswd error: %v", err))
		}
	}

	return H{"ok": true}, nil
}

func postUserPasswd(r *http.Request) (any, error) {
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
		SyncSmb  bool   `json:"syncSmb"`
	}
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	if !reUsername.MatchString(req.Username) {
		return nil, bad("Usuario inválido")
	}
	if req.Username == "root" {
		return nil, bad("El usuario 'root' está bloqueado por seguridad")
	}
	if req.Username == "admin" {
		return nil, bad("Usa el botón 'Clave' de la barra superior (/api/auth/password) para cambiar la contraseña de admin")
	}
	if err := validUserPass(req.Password); err != nil {
		return nil, err
	}

	if mock {
		if req.SyncSmb {
			mockSetUserSmb(req.Username, true)
		}
		return H{"ok": true}, nil
	}

	if uid, ok := lookupUID(req.Username); !ok || uid < 1000 {
		return nil, bad("Solo se puede cambiar la contraseña de usuarios normales (UID >= 1000)")
	}

	_, err := runIn(fmt.Sprintf("%s:%s\n", req.Username, req.Password), "chpasswd")
	if err != nil {
		return nil, fmt.Errorf("error cambiando contraseña: %w", err)
	}

	if req.SyncSmb {
		_, err = runIn(fmt.Sprintf("%s\n%s\n", req.Password, req.Password), "smbpasswd", "-s", "--", req.Username)
		if err != nil {
			// Si no existía en smbpasswd, añadirlo
			_, _ = runIn(fmt.Sprintf("%s\n%s\n", req.Password, req.Password), "smbpasswd", "-a", "-s", "--", req.Username)
		}
	}

	return H{"ok": true}, nil
}

func postUserDelete(r *http.Request) (any, error) {
	var req struct {
		Username string `json:"username"`
		DelHome  bool   `json:"delHome"`
	}
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	if !reUsername.MatchString(req.Username) {
		return nil, bad("Nombre de usuario inválido")
	}
	if req.Username == "root" || req.Username == "admin" || req.Username == "nobody" || req.Username == "airdcpp" || req.Username == "transmission" || req.Username == "nut" {
		return nil, bad("No se puede eliminar un usuario protegido del sistema")
	}

	if mock {
		mockDelUser(req.Username)
		return H{"ok": true}, nil
	}
	if uid, ok := lookupUID(req.Username); !ok || uid < 1000 || uid == 65534 {
		return nil, bad("Solo se pueden eliminar cuentas de usuario estándar (UID >= 1000)")
	}

	// Eliminar de Samba primero
	_, _ = run("smbpasswd", "-x", "--", req.Username)

	args := []string{}
	if req.DelHome {
		args = append(args, "-r")
	}
	args = append(args, "--", req.Username)
	_, err := run("userdel", args...)
	if err != nil {
		return nil, fmt.Errorf("error al eliminar usuario: %w", err)
	}

	return H{"ok": true}, nil
}

func postUserSmb(r *http.Request) (any, error) {
	var req struct {
		Username string `json:"username"`
		Enable   bool   `json:"enable"`
		Password string `json:"password"`
	}
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	if !reUsername.MatchString(req.Username) {
		return nil, bad("Nombre de usuario inválido")
	}
	if req.Username == "root" || req.Username == "nobody" || req.Username == "airdcpp" || req.Username == "transmission" || req.Username == "nut" {
		return nil, bad("No se permite modificar acceso Samba de usuarios protegidos del sistema")
	}
	if mock {
		mockSetUserSmb(req.Username, req.Enable)
		return H{"ok": true}, nil
	}
	if uid, ok := lookupUID(req.Username); !ok || uid < 1000 || uid == 65534 {
		return nil, bad("Solo se puede configurar Samba para cuentas de usuario estándar (UID >= 1000)")
	}

	if req.Enable {
		if err := validUserPass(req.Password); err != nil {
			return nil, err
		}
		_, err := runIn(fmt.Sprintf("%s\n%s\n", req.Password, req.Password), "smbpasswd", "-a", "-s", "--", req.Username)
		if err != nil {
			return nil, err
		}
	} else {
		_, err := run("smbpasswd", "-x", "--", req.Username)
		if err != nil {
			return nil, err
		}
	}

	return H{"ok": true}, nil
}

// ---------------------------------------------------------------- Grupos del sistema

type GroupInfo struct {
	Name    string   `json:"name"`
	GID     int      `json:"gid"`
	Members []string `json:"members"`
	System  bool     `json:"system"`
}

var protectedGroups = map[string]bool{
	"root": true, "admin": true, "users": true, "sudo": true,
	"airdcpp": true, "transmission": true, "nut": true, "nogroup": true, "input": true,
	"shadow": true, "adm": true,
}

func readSystemGroups() ([]GroupInfo, error) {
	if mock {
		return mockGroups(), nil
	}
	f, err := os.Open(sysPath("/etc/group"))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []GroupInfo
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		parts := strings.Split(strings.TrimSpace(sc.Text()), ":")
		if len(parts) < 4 {
			continue
		}
		name := parts[0]
		gid, err := strconv.Atoi(parts[2])
		if err != nil {
			continue
		}
		// Mostrar grupo 'users', 'sudo' y grupos personalizados (GID >= 1000 sin 'nogroup')
		if name != "users" && name != "sudo" && (gid < 1000 || name == "nogroup") {
			continue
		}
		var members []string
		for _, m := range strings.Split(parts[3], ",") {
			m = strings.TrimSpace(m)
			if m != "" {
				members = append(members, m)
			}
		}
		out = append(out, GroupInfo{
			Name:    name,
			GID:     gid,
			Members: members,
			System:  gid < 1000 || protectedGroups[name],
		})
	}
	return out, nil
}

func getGroups(r *http.Request) (any, error) {
	gs, err := readSystemGroups()
	if err != nil {
		return nil, err
	}
	return H{"groups": gs}, nil
}

func postGroupAdd(r *http.Request) (any, error) {
	var req struct {
		Name string `json:"name"`
	}
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	req.Name = strings.TrimSpace(req.Name)
	if !reUsername.MatchString(req.Name) || protectedGroups[req.Name] {
		return nil, bad("nombre de grupo inválido o reservado")
	}
	if mock {
		if err := mockAddGroup(req.Name); err != nil {
			return nil, err
		}
		return H{"ok": true}, nil
	}
	if lookupGID(req.Name) >= 0 {
		return nil, bad("el grupo '%s' ya existe", req.Name)
	}
	if _, err := run("groupadd", "--", req.Name); err != nil {
		return nil, fmt.Errorf("error creando grupo: %w", err)
	}
	return H{"ok": true}, nil
}

func postGroupMembers(r *http.Request) (any, error) {
	var req struct {
		Name    string   `json:"name"`
		Members []string `json:"members"`
	}
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	req.Name = strings.TrimSpace(req.Name)
	if !reUsername.MatchString(req.Name) {
		return nil, bad("nombre de grupo inválido")
	}
	var clean []string
	seen := map[string]bool{}
	for _, m := range req.Members {
		m = strings.TrimSpace(m)
		if m == "" {
			continue
		}
		if !reUsername.MatchString(m) {
			return nil, bad("usuario inválido en lista de miembros: %s", m)
		}
		if !seen[m] {
			seen[m] = true
			clean = append(clean, m)
		}
	}
	if mock {
		if err := mockSetGroupMembers(req.Name, clean); err != nil {
			return nil, err
		}
		return H{"ok": true}, nil
	}
	gid := lookupGID(req.Name)
	if gid < 0 {
		return nil, bad("grupo no encontrado")
	}
	if gid < 1000 && req.Name != "users" {
		return nil, bad("no se permite modificar miembros del grupo de sistema '%s'", req.Name)
	}
	if _, err := run("gpasswd", "-M", strings.Join(clean, ","), "--", req.Name); err != nil {
		return nil, fmt.Errorf("error actualizando miembros: %w", err)
	}
	return H{"ok": true}, nil
}

func postGroupDelete(r *http.Request) (any, error) {
	var req struct {
		Name string `json:"name"`
	}
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	req.Name = strings.TrimSpace(req.Name)
	if !reUsername.MatchString(req.Name) || protectedGroups[req.Name] {
		return nil, bad("no se puede eliminar este grupo protegido")
	}
	if mock {
		if err := mockDelGroup(req.Name); err != nil {
			return nil, err
		}
		return H{"ok": true}, nil
	}
	if gid := lookupGID(req.Name); gid < 1000 {
		return nil, bad("solo se pueden eliminar grupos personalizados (GID >= 1000)")
	}
	if _, err := run("groupdel", "--", req.Name); err != nil {
		return nil, fmt.Errorf("error eliminando grupo: %w", err)
	}
	return H{"ok": true}, nil
}

var _ = user.Current
