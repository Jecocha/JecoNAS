package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

var mockMu sync.Mutex

type mockDiskSpec struct {
	Name   string
	Model  string
	Serial string
	HCTL   string
	Size   int64
}

type mockArraySpec struct {
	Name    string
	Level   string
	Devices []MdDev
	Blocks  int64
	Action  string
}

var mockDiskSpecs = []mockDiskSpec{
	{Name: "sda", Model: "WDC WD40EFRX-68N", Serial: "WD-WCC7K1JN7XYZ", HCTL: "0:0:0:0", Size: 4000787030016},
	{Name: "sdb", Model: "WDC WD40EFRX-68N", Serial: "WD-WCC7K2AB8ABC", HCTL: "1:0:0:0", Size: 4000787030016},
	{Name: "sdc", Model: "WDC WD40EFRX-68N", Serial: "WD-WCC7K3CD9DEF", HCTL: "2:0:0:0", Size: 4000787030016},
	{Name: "sdd", Model: "WDC WD40EFRX-68N", Serial: "WD-WCC7K4EF0GHI", HCTL: "3:0:0:0", Size: 4000787030016},
}

var mockArrays = []mockArraySpec{
	{
		Name:  "md127",
		Level: "raid5",
		Devices: []MdDev{
			{Name: "sda", Role: "0"},
			{Name: "sdb", Role: "1"},
			{Name: "sdc", Role: "2"},
			{Name: "sdd", Role: "3"},
		},
		Blocks: 11720641536,
	},
}

var mockVols = []Volume{
	{
		Mount:   "/data",
		Source:  "/dev/md127",
		Dev:     "md127",
		Label:   "jeconas:data",
		UUID:    "e74e4c29-37e4-41d3-9bc2-4c8d5a1352a1",
		Fstype:  "btrfs",
		IsBtrfs: true,
		Size:    12002361901056,
		Used:    2613000000000,
		Avail:   9389361901056,
		Scrub:          "scrub finished after 02:42:15 — 0 errors found",
		Running:        false,
		Balance:        "No balance found on '/data'",
		BalanceRunning: false,
		Mounted:        true,
	},
}

var mockSnaps = []Snapshot{
	{Mount: "/data", Name: "daily-20261122", Path: "/data/.snapshots/daily-20261122", Created: "2026-11-22 04:00"},
	{Mount: "/data", Name: "pre-upgrade-7.0.0", Path: "/data/.snapshots/pre-upgrade-7.0.0", Created: "2026-11-23 18:30"},
}

var mockFanState = FanInfo{
	RPM:     1120,
	PWM:     135,
	Mode:    "auto",
	MinRPM:  450,
	MaxRPM:  2150,
	Hwmon:   "g762 (simulado)",
	PWMPath: "/mock/sys/class/hwmon/hwmon0/pwm1",
}

var mockWOLState = []WOLStatus{
	{Iface: "eth0", Supported: "pumbg", Enabled: true},
	{Iface: "eth1", Supported: "pumbg", Enabled: false},
}

var mockLEDState = []LEDInfo{
	{Name: "rn104:blue:pwr", Label: "Power (Frontal)", Brightness: 1, MaxBright: 1, Trigger: "default-on"},
	{Name: "rn104:blue:backup", Label: "Backup / USB", Brightness: 0, MaxBright: 1, Trigger: "none"},
	{Name: "rn104:blue:sata1", Label: "Bahía 1 (sda)", Brightness: 1, MaxBright: 1, Trigger: "disk-activity"},
	{Name: "rn104:blue:sata2", Label: "Bahía 2 (sdb)", Brightness: 1, MaxBright: 1, Trigger: "disk-activity"},
	{Name: "rn104:blue:sata3", Label: "Bahía 3 (sdc)", Brightness: 1, MaxBright: 1, Trigger: "disk-activity"},
	{Name: "rn104:blue:sata4", Label: "Bahía 4 (sdd)", Brightness: 1, MaxBright: 1, Trigger: "disk-activity"},
}

var mockUserList = []UserInfo{
	{Username: "admin", UID: 0, GID: 0, Home: "/root", Shell: "/bin/bash", SmbUser: true, Admin: true},
	{Username: "usuario", UID: 1000, GID: 1000, Home: "/home/usuario", Shell: "/bin/bash", SmbUser: true, Admin: true},
	{Username: "media", UID: 1001, GID: 1001, Home: "/home/media", Shell: "/bin/bash", SmbUser: true, Admin: false},
	{Username: "backup", UID: 1002, GID: 1002, Home: "/home/backup", Shell: "/usr/sbin/nologin", SmbUser: false, Admin: false},
}

var mockSvcList = []SystemdUnit{
	{Name: "jeconas-panel", LoadState: "loaded", ActiveState: "active", SubState: "running", Description: "JecoNAS Web Control Panel", Enabled: true},
	{Name: "smbd", LoadState: "loaded", ActiveState: "active", SubState: "running", Description: "Samba SMB Daemon", Enabled: true},
	{Name: "nmbd", LoadState: "loaded", ActiveState: "active", SubState: "running", Description: "Samba NetBIOS Name Server", Enabled: true},
	{Name: "nfs-server", LoadState: "loaded", ActiveState: "active", SubState: "running", Description: "NFS Server Kernel Daemon", Enabled: true},
	{Name: "vsftpd", LoadState: "loaded", ActiveState: "inactive", SubState: "dead", Description: "vsftpd Lightweight FTP Server", Enabled: false},
	{Name: "rsync", LoadState: "loaded", ActiveState: "active", SubState: "running", Description: "Fast Remote File Copy Daemon", Enabled: true},
	{Name: "ssh", LoadState: "loaded", ActiveState: "active", SubState: "running", Description: "OpenBSD Secure Shell Server", Enabled: true},
	{Name: "systemd-timesyncd", LoadState: "loaded", ActiveState: "active", SubState: "running", Description: "Network Time Synchronization", Enabled: true},
	{Name: "systemd-resolved", LoadState: "loaded", ActiveState: "active", SubState: "running", Description: "Network Name Resolution", Enabled: true},
	{Name: "smartmontools", LoadState: "loaded", ActiveState: "active", SubState: "running", Description: "S.M.A.R.T. Disk Health Monitor", Enabled: true},
	{Name: "mdmonitor", LoadState: "loaded", ActiveState: "active", SubState: "running", Description: "Software RAID Monitoring", Enabled: true},
	{Name: "jeconas-pppoe", LoadState: "loaded", ActiveState: "inactive", SubState: "dead", Description: "JecoNAS PPPoE Client (pppd)", Enabled: false},
	{Name: "jeconas-router", LoadState: "loaded", ActiveState: "active", SubState: "exited", Description: "JecoNAS Router NAT & Firewall", Enabled: true},
	{Name: "rustdesk-hbbs", LoadState: "loaded", ActiveState: "inactive", SubState: "dead", Description: "JecoNAS RustDesk ID Server", Enabled: false},
	{Name: "rustdesk-hbbr", LoadState: "loaded", ActiveState: "inactive", SubState: "dead", Description: "JecoNAS RustDesk Relay Server", Enabled: false},
	{Name: "airdcppd", LoadState: "loaded", ActiveState: "inactive", SubState: "dead", Description: "AirDC++ Web Client 2.14.0 (P2P)", Enabled: false},
	{Name: "transmission-daemon", LoadState: "loaded", ActiveState: "inactive", SubState: "dead", Description: "Transmission 4.1.4 (BitTorrent)", Enabled: false},
}

func mockInit() {
	_ = os.MkdirAll(fsRoot, 0o755)
	_ = os.MkdirAll(filepath.Join(fsRoot, "etc", "systemd", "network"), 0o755)
	_ = os.MkdirAll(filepath.Join(fsRoot, "etc", "wireguard"), 0o755)
	_ = os.MkdirAll(filepath.Join(fsRoot, "data"), 0o755)
	_ = os.MkdirAll(filepath.Join(fsRoot, "data", "multimedia"), 0o755)
	_ = os.MkdirAll(filepath.Join(fsRoot, "data", "backups"), 0o755)

	if _, err := os.Stat(filepath.Join(fsRoot, "etc", "fstab")); os.IsNotExist(err) {
		fstab := "# /etc/fstab JecoNAS simulado\nUUID=e74e4c29-37e4-41d3-9bc2-4c8d5a1352a1 /data btrfs defaults,noatime,nofail 0 0\n"
		_ = writeSys("/etc/fstab", fstab, 0o644)
	}
}

func mockTemps() []Temp {
	base := 43.5 + float64(time.Now().Unix()%5)*0.3
	return []Temp{
		{Name: "Armada 370 SoC", C: base + 4.2, Src: "thermal_zone0"},
		{Name: "SATA Bahia 1 (sda)", C: 37.0, Src: "drivetemp"},
		{Name: "SATA Bahia 2 (sdb)", C: 38.0, Src: "drivetemp"},
		{Name: "SATA Bahia 3 (sdc)", C: 36.5, Src: "drivetemp"},
		{Name: "SATA Bahia 4 (sdd)", C: 39.0, Src: "drivetemp"},
	}
}

func mockIfAddrs() []IfAddr {
	return []IfAddr{
		{Iface: "eth0", MAC: "28:c6:8e:24:b1:10", Up: true, Addrs: []string{"192.168.1.150/24", "fe80::2ac6:8eff:fe24:b110/64"}},
		{Iface: "eth1", MAC: "28:c6:8e:24:b1:11", Up: false, Addrs: []string{}},
	}
}

func mockMdstat() string {
	mockMu.Lock()
	defer mockMu.Unlock()
	var b strings.Builder
	b.WriteString("Personalities : [raid0] [raid1] [raid6] [raid5] [raid4] [raid10]\n")
	for _, a := range mockArrays {
		var devs []string
		okCnt := 0
		for _, d := range a.Devices {
			sfx := ""
			if d.Faulty {
				sfx = "(F)"
			} else if d.Spare {
				sfx = "(S)"
			} else {
				okCnt++
			}
			devs = append(devs, fmt.Sprintf("%s[%s]%s", d.Name, d.Role, sfx))
		}
		slots := strings.Repeat("U", okCnt)
		if okCnt < len(a.Devices) {
			slots += strings.Repeat("_", len(a.Devices)-okCnt)
		}
		fmt.Fprintf(&b, "%s : active %s %s\n", a.Name, a.Level, strings.Join(devs, " "))
		fmt.Fprintf(&b, "      %d blocks super 1.2 level %s, 512k chunk [%d/%d] [%s]\n",
			a.Blocks, strings.TrimPrefix(a.Level, "raid"), len(a.Devices), okCnt, slots)
		if a.Action != "" {
			fmt.Fprintf(&b, "      [=========>...........]  %s = 46.2%% (5412000/11720641) finish=12.4min speed=98500K/sec\n", a.Action)
		}
	}
	b.WriteString("\nunused devices: <none>\n")
	return b.String()
}

func mockVolumesList() []Volume {
	mockMu.Lock()
	defer mockMu.Unlock()
	out := make([]Volume, len(mockVols))
	copy(out, mockVols)
	return out
}

func mockSetScrub(mount string, running bool) {
	mockMu.Lock()
	defer mockMu.Unlock()
	for i := range mockVols {
		if mockVols[i].Mount == mount {
			mockVols[i].Running = running
			if running {
				mockVols[i].Scrub = "scrub started just now (running: 14.2%, 0 errors)"
			} else {
				mockVols[i].Scrub = "scrub cancelled — 0 errors found"
			}
		}
	}
}

func mockSetBalance(mount string, running bool) {
	mockMu.Lock()
	defer mockMu.Unlock()
	for i := range mockVols {
		if mockVols[i].Mount == mount {
			mockVols[i].BalanceRunning = running
			if running {
				mockVols[i].Balance = "Balance in progress: 18% left"
			} else {
				mockVols[i].Balance = "Balance cancelled"
			}
		}
	}
}

func mockMountVolume(dev, mount string, doMount bool) {
	mockMountVolumeMode(dev, mount, doMount, false)
}

func mockMountVolumeMode(dev, mount string, doMount, readOnly bool) {
	mockMu.Lock()
	defer mockMu.Unlock()
	for i := range mockVols {
		if doMount && mockVols[i].Dev == dev {
			mockVols[i].Mounted = true
			mockVols[i].Mount = mount
			mockVols[i].ReadOnly = readOnly
		} else if !doMount && mockVols[i].Mount == mount {
			mockVols[i].Mounted = false
			mockVols[i].Mount = ""
			mockVols[i].ReadOnly = false
		}
	}
}

func mockVolumeAddDisk(mount, dev, profile string) []string {
	mockMu.Lock()
	defer mockMu.Unlock()
	for i := range mockVols {
		if mockVols[i].Mount == mount {
			mockVols[i].Size += 4000787030016
			mockVols[i].Avail += 4000787030016
			if !strings.Contains(mockVols[i].Source, dev) {
				mockVols[i].Source += "+" + dev
			}
			mockVolMembers[mockVols[i].UUID] = append(mockVolMembers[mockVols[i].UUID], dev)
		}
	}
	steps := []string{"btrfs device add /dev/" + dev + " " + mount}
	if profile != "" && profile != "none" {
		steps = append(steps, "balance ("+profile+")")
	}
	return steps
}

func mockArrayGrow(array, action, targetLevel, device string) []string {
	mockMu.Lock()
	defer mockMu.Unlock()
	for i := range mockArrays {
		if mockArrays[i].Name != array {
			continue
		}
		if action == "expand" {
			mockArrays[i].Blocks += 1000000000
			return []string{"mdadm --grow /dev/" + array + " --size=max", "btrfs filesystem resize max"}
		}
		if device != "" {
			mockArrays[i].Devices = append(mockArrays[i].Devices, MdDev{
				Name: device,
				Role: fmt.Sprintf("%d", len(mockArrays[i].Devices)),
			})
		}
		if targetLevel != "" {
			mockArrays[i].Level = targetLevel
		}
		mockArrays[i].Action = "reshape"
		return []string{"mdadm --grow /dev/" + array + " -> " + strings.ToUpper(mockArrays[i].Level)}
	}
	return nil
}

var mockVolMembers = map[string][]string{} // vol.UUID -> []diskName para JBOD/Single

func mockCreateVolume(name, level string, devices []string) error {
	mockMu.Lock()
	defer mockMu.Unlock()
	diskSize := int64(4000787030016)
	n := int64(len(devices))
	var usable int64
	switch level {
	case "single", "jbod", "raid0":
		usable = diskSize * n
	case "raid1":
		usable = diskSize
	case "raid5":
		usable = diskSize * (n - 1)
	case "raid6":
		usable = diskSize * (n - 2)
	case "raid10":
		usable = diskSize * (n / 2)
	}
	devName := devices[0]
	uuid := fmt.Sprintf("mock-%08x-41d3-9bc2-4c8d5a1352a1", time.Now().UnixNano()&0xffffffff)
	if level != "single" && level != "jbod" {
		used := map[string]bool{}
		for _, a := range mockArrays {
			used[a.Name] = true
		}
		mdNum := 127
		for used[fmt.Sprintf("md%d", mdNum)] {
			mdNum--
		}
		devName = fmt.Sprintf("md%d", mdNum)
		var mdevs []MdDev
		for i, d := range devices {
			mdevs = append(mdevs, MdDev{Name: d, Role: fmt.Sprintf("%d", i)})
		}
		mockArrays = append(mockArrays, mockArraySpec{
			Name:    devName,
			Level:   level,
			Devices: mdevs,
			Blocks:  usable / 1024,
		})
	} else {
		mockVolMembers[uuid] = append([]string(nil), devices...)
	}
	src := "/dev/" + devName
	if level == "jbod" && len(devices) > 1 {
		src = "JBOD (" + strings.Join(devices, "+") + ")"
	}
	mockVols = append(mockVols, Volume{
		Mount:   "/" + name,
		Source:  src,
		Dev:     devName,
		Label:   "jeconas:" + name,
		UUID:    uuid,
		Fstype:  "btrfs",
		IsBtrfs: true,
		Size:    uint64(usable),
		Used:    134217728,
		Avail:   uint64(usable) - 134217728,
		Scrub:   "never scrubbed",
		Running: false,
		Mounted: true,
	})
	return nil
}

func mockDeleteVolume(uuid string) {
	mockMu.Lock()
	defer mockMu.Unlock()
	delete(mockVolMembers, uuid)
	var keepV []Volume
	for _, v := range mockVols {
		if v.UUID != uuid {
			keepV = append(keepV, v)
		}
	}
	mockVols = keepV
}

func mockDeleteArray(name string) {
	mockMu.Lock()
	defer mockMu.Unlock()
	var keepA []mockArraySpec
	for _, a := range mockArrays {
		if a.Name != name {
			keepA = append(keepA, a)
		}
	}
	mockArrays = keepA
	var keepV []Volume
	for _, v := range mockVols {
		if v.Dev != name {
			keepV = append(keepV, v)
		}
	}
	mockVols = keepV
}

func mockArrayAction(array, dev, action string) error {
	mockMu.Lock()
	defer mockMu.Unlock()
	for i := range mockArrays {
		if mockArrays[i].Name != array {
			continue
		}
		switch action {
		case "check", "repair":
			mockArrays[i].Action = action
			return nil
		case "fail":
			for j := range mockArrays[i].Devices {
				if mockArrays[i].Devices[j].Name == dev {
					mockArrays[i].Devices[j].Faulty = true
					return nil
				}
			}
			return bad("disco no encontrado en el array")
		case "remove":
			var keep []MdDev
			for _, d := range mockArrays[i].Devices {
				if d.Name != dev {
					keep = append(keep, d)
				}
			}
			mockArrays[i].Devices = keep
			return nil
		case "add":
			mockArrays[i].Devices = append(mockArrays[i].Devices, MdDev{Name: dev, Role: fmt.Sprintf("%d", len(mockArrays[i].Devices))})
			mockArrays[i].Action = "recovery"
			return nil
		}
	}
	return bad("array no encontrado")
}

func mockWipeDisk(dev string) {
	mockMu.Lock()
	defer mockMu.Unlock()
	var keepV []Volume
	for _, v := range mockVols {
		if v.Dev != dev {
			keepV = append(keepV, v)
		}
	}
	mockVols = keepV
}

func mockSnapshotsList() []Snapshot {
	mockMu.Lock()
	defer mockMu.Unlock()
	out := make([]Snapshot, len(mockSnaps))
	copy(out, mockSnaps)
	return out
}

func mockSnapshotAction(action, mount, name string) error {
	mockMu.Lock()
	defer mockMu.Unlock()
	switch action {
	case "create":
		mockSnaps = append(mockSnaps, Snapshot{
			Mount:   mount,
			Name:    name,
			Path:    filepath.Join(mount, ".snapshots", name),
			Created: time.Now().Format("2006-01-02 15:04"),
		})
	case "delete":
		var keep []Snapshot
		for _, s := range mockSnaps {
			if !(s.Mount == mount && s.Name == name) {
				keep = append(keep, s)
			}
		}
		mockSnaps = keep
	}
	return nil
}

func mockLsblkJSON() string {
	mockMu.Lock()
	defer mockMu.Unlock()
	// Construir mapa disco -> array y dev -> volumen
	diskToArr := map[string]*mockArraySpec{}
	for i := range mockArrays {
		a := &mockArrays[i]
		for _, d := range a.Devices {
			diskToArr[d.Name] = a
		}
	}
	devToVol := map[string]*Volume{}
	for i := range mockVols {
		v := &mockVols[i]
		devToVol[v.Dev] = v
		for _, m := range mockVolMembers[v.UUID] {
			devToVol[m] = v
		}
	}

	var devs []map[string]any
	for _, d := range mockDiskSpecs {
		item := map[string]any{
			"name":   d.Name,
			"kname":  d.Name,
			"size":   fmt.Sprintf("%d", d.Size),
			"model":  d.Model,
			"serial": d.Serial,
			"type":   "disk",
			"tran":   "sata",
			"hctl":   d.HCTL,
			"rota":   true,
		}
		if a, ok := diskToArr[d.Name]; ok {
			item["fstype"] = "linux_raid_member"
			child := map[string]any{
				"name":  a.Name,
				"kname": a.Name,
				"size":  fmt.Sprintf("%d", a.Blocks*1024),
				"type":  a.Level,
			}
			if v, ok := devToVol[a.Name]; ok {
				child["fstype"] = "btrfs"
				child["label"] = v.Label
				child["uuid"] = v.UUID
				child["mountpoint"] = v.Mount
			}
			item["children"] = []any{child}
		} else if v, ok := devToVol[d.Name]; ok {
			item["fstype"] = "btrfs"
			item["label"] = v.Label
			item["uuid"] = v.UUID
			item["mountpoint"] = v.Mount
		}
		devs = append(devs, item)
	}
	b, _ := json.Marshal(map[string]any{"blockdevices": devs})
	return string(b)
}

func mockSysNet(iface, attr string) string {
	switch iface {
	case "eth0":
		switch attr {
		case "carrier":
			return "1"
		case "speed":
			return "1000"
		case "duplex":
			return "full"
		case "statistics/rx_bytes":
			return fmt.Sprintf("%d", 1458292019+time.Now().Unix()*12500)
		case "statistics/tx_bytes":
			return fmt.Sprintf("%d", 984129583+time.Now().Unix()*8200)
		}
	case "eth1":
		switch attr {
		case "carrier":
			return "0"
		case "speed":
			return "-1"
		case "duplex":
			return "unknown"
		case "statistics/rx_bytes":
			return "0"
		case "statistics/tx_bytes":
			return "0"
		}
	}
	return ""
}

func mockWGDump() string {
	now := time.Now().Unix()
	var b strings.Builder
	for _, ifc := range wg.Interfaces {
		if ifc.Disabled {
			continue
		}
		fmt.Fprintf(&b, "%s\t%s\t%s\t%d\toff\n", ifc.Name, ifc.PrivateKey, ifc.PublicKey, ifc.ListenPort)
		for _, p := range wg.Peers {
			if p.Interface != ifc.Name || p.Disabled {
				continue
			}
			ep := peerEndpoint(p)
			if ep == "" {
				ep = "192.168.1.185:51820"
			}
			psk := p.PresharedKey
			if psk == "" {
				psk = "(none)"
			}
			allowed := p.AllowedAddress
			if allowed == "" {
				allowed = "10.10.0.2/32"
			}
			hs := now - 28
			rx := uint64(58492014) + uint64(now%60)*1024
			tx := uint64(142958102) + uint64(now%60)*3072
			fmt.Fprintf(&b, "%s\t%s\t%s\t%s\t%s\t%d\t%d\t%d\t%d\n",
				ifc.Name, p.PublicKey, psk, ep, allowed, hs, rx, tx, p.PersistentKeepalive)
		}
	}
	return b.String()
}

func mockUsers() []UserInfo {
	mockMu.Lock()
	defer mockMu.Unlock()
	out := make([]UserInfo, len(mockUserList))
	copy(out, mockUserList)
	return out
}

func mockAddUser(username string, smb, admin bool) {
	mockMu.Lock()
	defer mockMu.Unlock()
	mockUserList = append(mockUserList, UserInfo{
		Username: username,
		UID:      1000 + len(mockUserList),
		GID:      1000 + len(mockUserList),
		Home:     "/home/" + username,
		Shell:    "/bin/bash",
		SmbUser:  smb,
		Admin:    admin,
	})
}

func mockDelUser(username string) {
	mockMu.Lock()
	defer mockMu.Unlock()
	var keep []UserInfo
	for _, u := range mockUserList {
		if u.Username != username {
			keep = append(keep, u)
		}
	}
	mockUserList = keep
}

func mockSetUserSmb(username string, enable bool) {
	mockMu.Lock()
	defer mockMu.Unlock()
	for i := range mockUserList {
		if mockUserList[i].Username == username {
			mockUserList[i].SmbUser = enable
		}
	}
}

var mockGroupList = []GroupInfo{
	{Name: "users", GID: 100, Members: []string{"admin", "usuario", "media"}, System: true},
	{Name: "familia", GID: 1001, Members: []string{"usuario"}, System: false},
	{Name: "media", GID: 1002, Members: []string{"media"}, System: false},
}

func mockGroups() []GroupInfo {
	mockMu.Lock()
	defer mockMu.Unlock()
	out := make([]GroupInfo, len(mockGroupList))
	for i, g := range mockGroupList {
		g.Members = append([]string(nil), g.Members...)
		out[i] = g
	}
	return out
}

func mockAddGroup(name string) error {
	mockMu.Lock()
	defer mockMu.Unlock()
	for _, g := range mockGroupList {
		if g.Name == name {
			return bad("el grupo '%s' ya existe", name)
		}
	}
	mockGroupList = append(mockGroupList, GroupInfo{
		Name:    name,
		GID:     1000 + len(mockGroupList),
		Members: []string{},
		System:  false,
	})
	return nil
}

func mockSetGroupMembers(name string, members []string) error {
	mockMu.Lock()
	defer mockMu.Unlock()
	for i := range mockGroupList {
		if mockGroupList[i].Name == name {
			mockGroupList[i].Members = append([]string(nil), members...)
			return nil
		}
	}
	return bad("grupo no encontrado")
}

func mockDelGroup(name string) error {
	mockMu.Lock()
	defer mockMu.Unlock()
	var keep []GroupInfo
	found := false
	for _, g := range mockGroupList {
		if g.Name == name {
			found = true
		} else {
			keep = append(keep, g)
		}
	}
	if !found {
		return bad("grupo no encontrado")
	}
	mockGroupList = keep
	return nil
}

func mockServices() []SystemdUnit {
	mockMu.Lock()
	defer mockMu.Unlock()
	out := make([]SystemdUnit, len(mockSvcList))
	copy(out, mockSvcList)
	return out
}

func mockServiceState(name string) (running, enabled bool) {
	mockMu.Lock()
	defer mockMu.Unlock()
	for _, s := range mockSvcList {
		if s.Name == name {
			return s.ActiveState == "active", s.Enabled
		}
	}
	return false, false
}

func mockServiceAction(name, action string) {
	mockMu.Lock()
	defer mockMu.Unlock()
	for i := range mockSvcList {
		if mockSvcList[i].Name != name {
			continue
		}
		switch action {
		case "start", "restart":
			mockSvcList[i].ActiveState = "active"
			mockSvcList[i].SubState = "running"
		case "stop":
			mockSvcList[i].ActiveState = "inactive"
			mockSvcList[i].SubState = "dead"
		case "enable":
			mockSvcList[i].Enabled = true
		case "disable":
			mockSvcList[i].Enabled = false
		}
	}
}

func mockFan() FanInfo {
	mockMu.Lock()
	defer mockMu.Unlock()
	return mockFanState
}

func mockSetFan(mode string, pwm int) {
	mockMu.Lock()
	defer mockMu.Unlock()
	mockFanState.Mode = mode
	if mode == "manual" {
		mockFanState.PWM = pwm
		mockFanState.RPM = 400 + (pwm * 1750 / 255)
	} else {
		mockFanState.RPM = 1120
		mockFanState.PWM = 135
	}
}

func mockWOLList() []WOLStatus {
	mockMu.Lock()
	defer mockMu.Unlock()
	out := make([]WOLStatus, len(mockWOLState))
	copy(out, mockWOLState)
	return out
}

func mockSetWOL(iface string, enable bool) {
	mockMu.Lock()
	defer mockMu.Unlock()
	for i := range mockWOLState {
		if mockWOLState[i].Iface == iface {
			mockWOLState[i].Enabled = enable
		}
	}
}

func mockLEDsList() []LEDInfo {
	mockMu.Lock()
	defer mockMu.Unlock()
	out := make([]LEDInfo, len(mockLEDState))
	copy(out, mockLEDState)
	return out
}

func mockSetLED(name string, brightness int, trigger string) {
	mockMu.Lock()
	defer mockMu.Unlock()
	for i := range mockLEDState {
		if mockLEDState[i].Name == name {
			if trigger != "" {
				mockLEDState[i].Trigger = trigger
			}
			mockLEDState[i].Brightness = brightness
		}
	}
}

func mockExec(stdin string, name string, args ...string) (string, error) {
	cmdStr := name + " " + strings.Join(args, " ")
	logCmd("mock: " + cmdStr)

	switch name {
	case "lsblk":
		return mockLsblkJSON(), nil

	case "smartctl":
		isJSON := false
		for _, a := range args {
			if a == "-j" {
				isJSON = true
			}
		}
		if isJSON {
			return `{
  "smart_status": {"passed": true},
  "temperature": {"current": 37},
  "power_on_time": {"hours": 18450},
  "rotation_rate": 5400,
  "firmware_version": "82.00A82",
  "ata_smart_attributes": {
    "table": [
      {"id": 1, "name": "Raw_Read_Error_Rate", "raw": {"value": 0}},
      {"id": 5, "name": "Reallocated_Sector_Ct", "raw": {"value": 0}},
      {"id": 9, "name": "Power_On_Hours", "raw": {"value": 18450}},
      {"id": 194, "name": "Temperature_Celsius", "raw": {"value": 37}},
      {"id": 197, "name": "Current_Pending_Sector", "raw": {"value": 0}}
    ]
  }
}`, nil
		}
		return `smartctl 7.4 (arm-unknown-linux-gnueabihf) [simulado]
=== START OF INFORMATION SECTION ===
Model Family:     Western Digital Red
Device Model:     WDC WD40EFRX-68N32N0
Firmware Version: 82.00A82
User Capacity:    4,000,787,030,016 bytes [4.00 TB]
Rotation Rate:    5400 rpm
SATA Version is:  SATA 3.0, 6.0 Gb/s (current: 3.0 Gb/s)
SMART support is: Enabled

=== START OF READ SMART DATA SECTION ===
SMART overall-health self-assessment test result: PASSED

ID# ATTRIBUTE_NAME          FLAG     VALUE WORST THRESH TYPE      UPDATED  WHEN_FAILED RAW_VALUE
  1 Raw_Read_Error_Rate     0x002f   200   200   051    Pre-fail  Always       -       0
  3 Spin_Up_Time            0x0027   181   178   021    Pre-fail  Always       -       5925
  5 Reallocated_Sector_Ct   0x0033   200   200   140    Pre-fail  Always       -       0
  7 Seek_Error_Rate         0x002e   200   200   000    Old_age   Always       -       0
  9 Power_On_Hours          0x0032   075   075   000    Old_age   Always       -       18450
 12 Power_Cycle_Count       0x0032   100   100   000    Old_age   Always       -       92
194 Temperature_Celsius     0x0022   113   101   000    Old_age   Always       -       37
197 Current_Pending_Sector  0x0032   200   200   000    Old_age   Always       -       0
198 Offline_Uncorrectable   0x0030   100   253   000    Old_age   Offline      -       0
199 UDMA_CRC_Error_Count    0x0032   200   200   000    Old_age   Always       -       0`, nil

	case "btrfs":
		if len(args) >= 3 && args[0] == "scrub" && args[1] == "status" {
			return "scrub finished after 02:42:15 — 0 errors found", nil
		}
		return "ok", nil

	case "mdadm":
		if len(args) >= 2 && args[0] == "--detail" {
			return `        Version : 1.2
     Raid Level : raid5
          State : clean
 Active Devices : 4
 Failed Devices : 0
  Spare Devices : 0`, nil
		}
		return "ok", nil

	case "ip":
		if len(args) >= 2 && args[0] == "-j" && args[1] == "addr" {
			return `[
  {"ifname": "eth0", "address": "28:c6:8e:24:b1:10", "mtu": 1500, "operstate": "up", "addr_info": [
    {"family": "inet", "local": "192.168.1.150", "prefixlen": 24}
  ]},
  {"ifname": "eth1", "address": "28:c6:8e:24:b1:11", "mtu": 1500, "operstate": "down", "addr_info": []}
]`, nil
		}
		if len(args) >= 2 && args[0] == "-j" && args[1] == "route" {
			return `[{"dst": "default", "gateway": "192.168.1.1", "dev": "eth0"}]`, nil
		}
		if len(args) >= 2 && args[0] == "-j" && args[1] == "neigh" {
			return `[]`, nil
		}
		return "ok", nil

	case "ethtool":
		return "Supports Wake-on: pumbg\nWake-on: g\nSpeed: 1000Mb/s\nDuplex: Full\nLink detected: yes", nil
	}

	return "ok", nil
}

func mockConsoleExec(cmdline, cwd string) H {
	if cmdline == "cd" || strings.HasPrefix(cmdline, "cd ") {
		t := strings.TrimSpace(strings.TrimPrefix(cmdline, "cd"))
		if t == "" || t == "~" {
			t = "/root"
		} else if !strings.HasPrefix(t, "/") {
			t = filepath.ToSlash(filepath.Clean(filepath.Join(cwd, t)))
		}
		return H{"output": "", "cwd": t, "code": 0}
	}
	var out string
	switch {
	case cmdline == "help":
		out = "Consola JecoNAS (modo simulado). Comandos simulados: uname -a, free -m, df -h, cat /proc/mdstat, lsblk, ip a, wg show, uptime, ls, pwd, id, whoami, date, ps\nEn el RN104 real ejecuta cualquier comando bash del sistema.\n"
	case strings.HasPrefix(cmdline, "uname"):
		out = "Linux jeconas 6.18.63-jeconas #1 SMP armv7l GNU/Linux\n"
	case strings.HasPrefix(cmdline, "free"):
		out = "               total        used        free      shared  buff/cache   available\nMem:             512         141         211           4         160         371\nSwap:            511           2         509\n"
	case strings.HasPrefix(cmdline, "df"):
		out = "Filesystem      Size  Used Avail Use% Mounted on\n/dev/md0        4.0G  612M  3.4G  16% /\n/dev/md127       11T  2.4T  8.6T  22% /data\n"
	case cmdline == "cat /proc/mdstat":
		out = mockMdstat()
	case strings.HasPrefix(cmdline, "lsblk"):
		out = "NAME    MAJ:MIN RM  SIZE RO TYPE  MOUNTPOINTS\nsda       8:0    0  3.6T  0 disk\nsdb       8:16   0  3.6T  0 disk\nsdc       8:32   0  3.6T  0 disk\nsdd       8:48   0  3.6T  0 disk\n"
	case strings.HasPrefix(cmdline, "ip "):
		out = "2: eth0: <BROADCAST,MULTICAST,UP,LOWER_UP> mtu 1500 state UP\n    inet 192.168.1.150/24 brd 192.168.1.255 scope global eth0\n3: eth1: <NO-CARRIER,BROADCAST,MULTICAST,UP> mtu 1500 state DOWN\n"
	case strings.HasPrefix(cmdline, "wg"):
		d := mockWGDump()
		if d == "" {
			out = "(sin interfaces WireGuard activas)\n"
		} else {
			out = d
		}
	case cmdline == "uptime":
		out = fmt.Sprintf(" %s up 1 day,  4:12,  1 user,  load average: 0.14, 0.11, 0.08\n", time.Now().Format("15:04:05"))
	case cmdline == "pwd":
		out = cwd + "\n"
	case cmdline == "whoami":
		out = "root\n"
	case cmdline == "id":
		out = "uid=0(root) gid=0(root) groups=0(root)\n"
	case cmdline == "date":
		out = time.Now().Format(time.UnixDate) + "\n"
	case strings.HasPrefix(cmdline, "ls"):
		out = "bin  boot  data  dev  etc  home  lib  mnt  proc  root  run  sbin  sys  tmp  usr  var\n"
	case strings.HasPrefix(cmdline, "ps"):
		out = "  PID TTY          TIME CMD\n    1 ?        00:00:04 systemd\n  382 ?        00:00:12 jeconas-panel\n  412 ?        00:00:03 smbd\n  420 ?        00:00:01 smartd\n"
	default:
		out = fmt.Sprintf("[mock] '%s' ejecutado (en el ReadyNAS RN104 real se ejecuta directamente en /bin/bash)\n", cmdline)
	}
	return H{"output": out, "cwd": cwd, "code": 0}
}
