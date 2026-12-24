package main

import (
	"encoding/json"
	"fmt"
	"log"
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
	"syscall"
	"time"
)

type Disk struct {
	Bay      int      `json:"bay"`
	Name     string   `json:"name"`
	Dev      string   `json:"dev"`
	Size     int64    `json:"size"`
	Model    string   `json:"model"`
	Serial   string   `json:"serial"`
	HCTL     string   `json:"hctl"`
	Tran          string   `json:"tran"`
	Rota          bool     `json:"rota"`
	Temp          float64  `json:"temp"`
	Health        string   `json:"health"` // PASSED / FAILED / STANDBY / ?
	PowerOn       int64    `json:"powerOnHours"`
	Realloc       int64    `json:"realloc"`
	Pending       int64    `json:"pending"`
	SSDLifePct    int      `json:"ssdLifePct"`    // -1 si HDD o sin dato; 0-100 (% vida restante SSD)
	TrimSupported bool     `json:"trimSupported"` // true si disc-gran/disc-max > 0
	Firmware      string   `json:"firmware"`
	RPM           int      `json:"rpm"`
	Members       []string `json:"members"` // arrays md a los que pertenece
	Spindown      int      `json:"spindown"`
	System        bool     `json:"system"`
	DataFree      bool     `json:"dataFree,omitempty"`
}

type lsblkDev struct {
	Name       string      `json:"name"`
	Kname      string      `json:"kname"`
	Size       json.Number `json:"size"`
	Model      string      `json:"model"`
	Serial     string      `json:"serial"`
	Type       string      `json:"type"`
	Tran       string      `json:"tran"`
	Hctl       string      `json:"hctl"`
	Rota       any         `json:"rota"`
	DiscGran   any         `json:"disc-gran"`
	DiscMax    any         `json:"disc-max"`
	Fstype     string      `json:"fstype"`
	Label      string      `json:"label"`
	UUID       string      `json:"uuid"`
	Parttype   string      `json:"parttype"`
	Mountpoint string      `json:"mountpoint"`
	Children   []lsblkDev  `json:"children"`
}

func isSystemBootParttype(pt string) bool {
	switch strings.ToLower(strings.TrimSpace(pt)) {
	case "c12a7328-f81f-11d2-ba4b-00a0c93ec93b", // GPT EFI System Partition
		"21686148-6449-6e6f-744e-656564454649", // GPT BIOS boot partition (biosgrub)
		"0xef", "ef":                           // MBR EFI System Partition
		return true
	}
	return false
}

func lsblk() []lsblkDev {
	out, err := run("lsblk", "-J", "-b", "-o", "NAME,KNAME,SIZE,MODEL,SERIAL,TYPE,TRAN,HCTL,ROTA,DISC-GRAN,DISC-MAX,FSTYPE,LABEL,UUID,PARTTYPE,MOUNTPOINT", "-e", "1,7,31,179")
	if err != nil {
		return nil
	}
	var v struct {
		Blockdevices []lsblkDev `json:"blockdevices"`
	}
	json.Unmarshal([]byte(out), &v)
	return v.Blockdevices
}

func jsonBytesVal(v any) int64 {
	switch t := v.(type) {
	case json.Number:
		n, _ := t.Int64()
		return n
	case float64:
		return int64(t)
	case int64:
		return t
	case int:
		return int64(t)
	case string:
		n, _ := strconv.ParseInt(strings.TrimSpace(t), 10, 64)
		return n
	}
	return 0
}

func truthy(v any) bool {
	switch t := v.(type) {
	case bool:
		return t
	case string:
		return t == "1" || t == "true"
	case float64:
		return t != 0
	}
	return false
}

// ---------------------------------------------------------------- SMART (cache 180 s + stale-while-revalidate)

const smartCacheTTL = 180 * time.Second

type smartRes struct {
	at   time.Time
	raw  map[string]any
	text string
}

var smartCache = struct {
	sync.Mutex
	m          map[string]smartRes
	refreshing map[string]bool
}{
	m:          map[string]smartRes{},
	refreshing: map[string]bool{},
}

var smartProbeFn = func(dev string) map[string]any {
	out, _ := run("smartctl", "-n", "standby", "-j", "-a", "/dev/"+dev)
	var m map[string]any
	_ = json.Unmarshal([]byte(out), &m)
	if m == nil {
		m = map[string]any{}
	}
	return m
}

func smart(dev string, force bool) map[string]any {
	smartCache.Lock()
	c, ok := smartCache.m[dev]
	if ok && !force {
		if time.Since(c.at) < smartCacheTTL {
			smartCache.Unlock()
			return c.raw
		}
		if !smartCache.refreshing[dev] {
			smartCache.refreshing[dev] = true
			go func(d string) {
				m := smartProbeFn(d)
				smartCache.Lock()
				smartCache.m[d] = smartRes{at: time.Now(), raw: m}
				delete(smartCache.refreshing, d)
				smartCache.Unlock()
			}(dev)
		}
		smartCache.Unlock()
		return c.raw
	}
	smartCache.Unlock()

	m := smartProbeFn(dev)
	smartCache.Lock()
	smartCache.m[dev] = smartRes{at: time.Now(), raw: m}
	delete(smartCache.refreshing, dev)
	smartCache.Unlock()
	return m
}

func jget(m map[string]any, path ...string) any {
	var cur any = m
	for _, p := range path {
		mm, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		cur = mm[p]
	}
	return cur
}

func jnum(v any) float64 {
	f, _ := v.(float64)
	return f
}

func smartAttr(m map[string]any, id int) int64 {
	tbl, _ := jget(m, "ata_smart_attributes", "table").([]any)
	for _, a := range tbl {
		am, _ := a.(map[string]any)
		if int(jnum(am["id"])) == id {
			return int64(jnum(jget(am, "raw", "value")))
		}
	}
	return 0
}

// extractSSDLifeLeft devuelve % de vida útil restante del SSD (0-100) o -1 si no está disponible.
func extractSSDLifeLeft(m map[string]any) int {
	if len(m) == 0 {
		return -1
	}
	if nv, ok := jget(m, "nvme_smart_health_information_log").(map[string]any); ok {
		if pu, exists := nv["percentage_used"]; exists {
			used := int(jnum(pu))
			rem := 100 - used
			if rem < 0 {
				rem = 0
			} else if rem > 100 {
				rem = 100
			}
			return rem
		}
	}
	tbl, _ := jget(m, "ata_smart_attributes", "table").([]any)
	prefOrder := []int{231, 233, 177, 202}
	byID := map[int]int{}
	for _, a := range tbl {
		am, _ := a.(map[string]any)
		id := int(jnum(am["id"]))
		val := int(jnum(am["value"]))
		if val >= 0 && val <= 100 {
			byID[id] = val
		}
	}
	for _, id := range prefOrder {
		if v, ok := byID[id]; ok {
			return v
		}
	}
	return -1
}

const defaultSpindown = 60 // 5 minutos (-S 60)

func loadSpindownMap() map[string]int {
	m := map[string]int{}
	err := loadJSON("spindown.json", &m)
	if os.IsNotExist(err) {
		for _, d := range lsblk() {
			if d.Type == "disk" && isBlockDiskName(d.Name) && d.Tran != "usb" && truthy(d.Rota) {
				m[d.Name] = defaultSpindown
			}
		}
		if len(m) == 0 && mock {
			m["sda"] = defaultSpindown
		}
	}
	return m
}

func applyHdparmStandby(dev string, val int) error {
	if val > 0 {
		// Permitir standby en discos con APM restrictivo (>=128 desactiva reposo en muchos WD/Seagate)
		_, _ = run("hdparm", "-B", "127", "/dev/"+dev)
	}
	if _, err := run("hdparm", "-S", strconv.Itoa(val), "/dev/"+dev); err != nil {
		return err
	}
	return nil
}

func applySavedSpindown() {
	if mock {
		return
	}
	rotaMap := map[string]bool{}
	for _, d := range lsblk() {
		if d.Type == "disk" {
			rotaMap[d.Name] = truthy(d.Rota)
		}
	}
	for dev, val := range loadSpindownMap() {
		if rota, known := rotaMap[dev]; known && !rota {
			continue // No aplicar hdparm spindown a SSD
		}
		if reDev.MatchString(dev) && val >= 0 && val <= 255 {
			if err := applyHdparmStandby(dev, val); err != nil {
				log.Printf("spindown hdparm -S %d /dev/%s: %v", val, dev, err)
			}
		}
	}
}

func isBlockDiskName(name string) bool {
	return strings.HasPrefix(name, "sd") ||
		strings.HasPrefix(name, "nvme") ||
		strings.HasPrefix(name, "vd") ||
		strings.HasPrefix(name, "hd")
}

func isSystemMount(mp string) bool {
	return mp == "/" || mp == "/boot" || mp == "/boot/efi" || mp == "[SWAP]"
}

func deviceHasSystemMount(d lsblkDev) bool {
	if isSystemMount(d.Mountpoint) {
		return true
	}
	for _, ch := range d.Children {
		if deviceHasSystemMount(ch) {
			return true
		}
	}
	return false
}

func isSystemDisk(devName string) bool {
	if mock {
		return false
	}
	for _, d := range lsblk() {
		if d.Name == devName {
			return deviceHasSystemMount(d)
		}
	}
	return false
}

func disks() []Disk {
	return disksFrom(lsblk())
}

func disksFrom(allDevs []lsblkDev) []Disk {
	var ds []Disk
	md := parseMdstat()
	sp := loadSpindownMap()
	freeSet := map[string]bool{}
	for _, f := range freeDevicesFrom(allDevs) {
		if fn, ok := f["name"].(string); ok {
			freeSet[fn] = true
		}
	}
	for _, d := range allDevs {
		if d.Type != "disk" || !isBlockDiskName(d.Name) {
			continue
		}
		size, _ := d.Size.Int64()
		sysDisk := deviceHasSystemMount(d)
		dataFree := false
		if sysDisk {
			if freeSet[d.Name] || freeSet["prep:"+d.Name] {
				dataFree = true
			} else {
				for _, ch := range d.Children {
					if freeSet[ch.Name] {
						dataFree = true
						break
					}
				}
			}
		}
		rota := truthy(d.Rota)
		trimOK := jsonBytesVal(d.DiscGran) > 0 && jsonBytesVal(d.DiscMax) > 0
		x := Disk{Name: d.Name, Dev: "/dev/" + d.Name, Size: size, Model: strings.TrimSpace(d.Model), Serial: d.Serial, HCTL: d.Hctl, Tran: d.Tran, Rota: rota, SSDLifePct: -1, TrimSupported: trimOK, Spindown: sp[d.Name], System: sysDisk, DataFree: dataFree}
		if x.Tran == "usb" && !sysDisk {
			continue
		}
		s := smart(d.Name, false)
		if st, ok := jget(s, "smart_status", "passed").(bool); ok {
			x.Health = map[bool]string{true: "PASSED", false: "FAILED"}[st]
		} else if strings.Contains(fmt.Sprint(jget(s, "smartctl", "messages")), "STANDBY") {
			x.Health = "STANDBY"
		} else {
			x.Health = "?"
		}
		x.Temp = jnum(jget(s, "temperature", "current"))
		x.PowerOn = int64(jnum(jget(s, "power_on_time", "hours")))
		x.Firmware, _ = jget(s, "firmware_version").(string)
		x.RPM = int(jnum(jget(s, "rotation_rate")))
		x.Realloc = smartAttr(s, 5)
		x.Pending = smartAttr(s, 197)
		if !rota {
			x.SSDLifePct = extractSSDLifeLeft(s)
		}
		for _, a := range md {
			for _, m := range a.Devices {
				if strings.HasPrefix(m.Name, d.Name) {
					x.Members = append(x.Members, a.Name)
				}
			}
		}
		ds = append(ds, x)
	}
	sort.Slice(ds, func(i, j int) bool { return hctlKey(ds[i].HCTL) < hctlKey(ds[j].HCTL) })
	for i := range ds {
		ds[i].Bay = i + 1
	}
	return ds
}

func hctlKey(h string) string {
	p := strings.Split(h, ":")
	k := ""
	for _, x := range p {
		n, _ := strconv.Atoi(x)
		k += fmt.Sprintf("%04d", n)
	}
	return k
}

func baySummary() []H {
	return baySummaryFrom(lsblk())
}

func baySummaryFrom(allDevs []lsblkDev) []H {
	ds := disksFrom(allDevs)
	slots := 4
	if !mock && runtime.GOARCH != "arm" {
		slots = len(ds)
		if slots < 1 {
			slots = 1
		}
	}
	out := make([]H, slots)
	for i := range out {
		out[i] = H{"bay": i + 1, "present": false}
	}
	for i, d := range ds {
		if i >= slots {
			break
		}
		out[i] = H{"bay": i + 1, "present": true, "name": d.Name, "model": d.Model, "size": d.Size, "temp": d.Temp, "health": d.Health, "members": d.Members, "system": d.System}
	}
	return out
}

// ---------------------------------------------------------------- mdadm

type MdDev struct {
	Name   string `json:"name"`
	Role   string `json:"role"`
	Faulty bool   `json:"faulty"`
	Spare  bool   `json:"spare"`
}

type MdArray struct {
	Name     string            `json:"name"`
	State    string            `json:"state"`
	Level    string            `json:"level"`
	Devices  []MdDev           `json:"devices"`
	Blocks   int64             `json:"blocks"`
	Status   string            `json:"status"`
	Action   string            `json:"action"`
	Progress string            `json:"progress"`
	Detail   map[string]string `json:"detail"`
	System   bool              `json:"system,omitempty"`
}

var reMdDev = regexp.MustCompile(`^([a-z0-9]+)\[(\d+)\](\((F|S|W|R)\))?$`)
var reMdName = regexp.MustCompile(`^md[0-9]{1,3}$`)

func parseMdstat() []MdArray {
	txt := readSys("/proc/mdstat")
	if mock {
		txt = mockMdstat()
	}
	var arrs []MdArray
	lines := strings.Split(txt, "\n")
	for i := 0; i < len(lines); i++ {
		l := lines[i]
		if !strings.HasPrefix(l, "md") || !strings.Contains(l, " : ") {
			continue
		}
		p := strings.SplitN(l, " : ", 2)
		f := strings.Fields(p[1])
		a := MdArray{Name: p[0]}
		if len(f) > 0 {
			a.State = f[0]
			f = f[1:]
		}
		if len(f) > 0 && (f[0] == "(read-only)" || f[0] == "(auto-read-only)") {
			a.State += " " + f[0]
			f = f[1:]
		}
		if len(f) > 0 && (strings.HasPrefix(f[0], "raid") || f[0] == "linear") {
			a.Level = f[0]
			f = f[1:]
		}
		for _, d := range f {
			if m := reMdDev.FindStringSubmatch(d); m != nil {
				a.Devices = append(a.Devices, MdDev{Name: m[1], Role: m[2], Faulty: m[4] == "F", Spare: m[4] == "S"})
			}
		}
		for j := i + 1; j < len(lines) && strings.HasPrefix(lines[j], " "); j++ {
			s := strings.TrimSpace(lines[j])
			if strings.Contains(s, "blocks") {
				bf := strings.Fields(s)
				a.Blocks, _ = strconv.ParseInt(bf[0], 10, 64)
				if k := strings.LastIndex(s, "["); k >= 0 {
					a.Status = s[k:]
				}
			}
			for _, act := range []string{"recovery", "resync", "reshape", "check", "repair"} {
				if strings.Contains(s, act+" =") {
					a.Action = act
					a.Progress = s
				}
			}
			i = j
		}
		arrs = append(arrs, a)
	}
	return arrs
}

func mdDetail(name string) map[string]string {
	out, _ := run("mdadm", "--detail", "/dev/"+name)
	m := map[string]string{}
	for _, l := range strings.Split(out, "\n") {
		if p := strings.SplitN(l, " : ", 2); len(p) == 2 {
			m[strings.TrimSpace(p[0])] = strings.TrimSpace(p[1])
		}
	}
	return m
}

// ---------------------------------------------------------------- btrfs

type Volume struct {
	Mount          string   `json:"mount"`
	Source         string   `json:"source"`
	Devices        []string `json:"devices,omitempty"`
	Label          string   `json:"label"`
	UUID           string `json:"uuid"`
	Fstype         string `json:"fstype"`
	IsBtrfs        bool   `json:"isBtrfs"`
	ReadOnly       bool   `json:"readOnly"`
	Removable      bool   `json:"removable"`
	TrimSupported  bool   `json:"trimSupported"`
	TrimRaidWarn   bool   `json:"trimRaidWarn"`
	Size           uint64 `json:"size"`
	Used           uint64 `json:"used"`
	Avail          uint64 `json:"avail"`
	Scrub          string `json:"scrub"`
	Running        bool   `json:"scrubRunning"`
	Balance        string `json:"balance"`
	BalanceRunning bool   `json:"balanceRunning"`
	Mounted        bool   `json:"mounted"`
	Dev            string `json:"dev"`
}

var supportedVolumeFS = map[string]bool{
	"btrfs": true,
	"ext4":  true,
	"ext3":  true,
	"ext2":  true,
	"ntfs":  true,
	"ntfs3": true,
	"exfat": true,
	"vfat":  true,
}

func procMountROMap() map[string]bool {
	roMap := map[string]bool{}
	b, err := os.ReadFile("/proc/mounts")
	if err != nil {
		return roMap
	}
	for _, line := range strings.Split(string(b), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 4 {
			continue
		}
		mp := filepath.Clean(unescapeProcMountPath(fields[1]))
		for _, opt := range strings.Split(fields[3], ",") {
			if opt == "ro" {
				roMap[mp] = true
				break
			}
		}
	}
	return roMap
}

func volumes() []Volume {
	if mock {
		return mockVolumesList()
	}
	return volumesFrom(lsblk())
}

func volumesFrom(allDevs []lsblkDev) []Volume {
	if mock {
		return mockVolumesList()
	}
	var vs []Volume
	idxByUUID := map[string]int{}
	roMap := procMountROMap()
	sysMds := map[string]bool{"md0": true, "md1": true}
	sysParts := map[string]bool{}
	diskSSDOrTrim := map[string]bool{}
	for _, d := range allDevs {
		if d.Type == "disk" && (!truthy(d.Rota) || (jsonBytesVal(d.DiscGran) > 0 && jsonBytesVal(d.DiscMax) > 0)) {
			diskSSDOrTrim[d.Name] = true
		}
	}
	mdRaid56SSDWarn := map[string]bool{}
	for _, a := range parseMdstat() {
		if isSystemArrayFrom(a.Name, allDevs) {
			sysMds[a.Name] = true
			for _, m := range a.Devices {
				sysParts[m.Name] = true
			}
		} else if a.Level == "raid5" || a.Level == "raid6" {
			for _, m := range a.Devices {
				base := baseBlockName(m.Name)
				if diskSSDOrTrim[m.Name] || diskSSDOrTrim[base] {
					mdRaid56SSDWarn[a.Name] = true
					break
				}
			}
		}
	}
	populateMounted := func(v *Volume) {
		var st syscall.Statfs_t
		if syscall.Statfs(v.Mount, &st) == nil {
			v.Size = st.Blocks * uint64(st.Bsize)
			v.Avail = st.Bavail * uint64(st.Bsize)
			v.Used = v.Size - st.Bfree*uint64(st.Bsize)
		}
		v.ReadOnly = roMap[filepath.Clean(v.Mount)]
		if v.IsBtrfs {
			out, _ := run("btrfs", "scrub", "status", v.Mount)
			v.Scrub = strings.TrimSpace(out)
			v.Running = strings.Contains(out, "running")
			bout, _ := run("btrfs", "balance", "status", v.Mount)
			v.Balance = strings.TrimSpace(strings.SplitN(strings.TrimSpace(bout), "\n", 2)[0])
			v.BalanceRunning = strings.Contains(strings.ToLower(bout), "in progress") || strings.Contains(strings.ToLower(bout), "running")
		} else {
			v.Scrub = "-"
			v.Balance = "-"
		}
	}
	var walk func(ds []lsblkDev, parentTran string, parentTrim bool)
	walk = func(ds []lsblkDev, parentTran string, parentTrim bool) {
		for _, d := range ds {
			tran := strings.ToLower(d.Tran)
			if tran == "" {
				tran = parentTran
			}
			trimOK := (jsonBytesVal(d.DiscGran) > 0 && jsonBytesVal(d.DiscMax) > 0) || (parentTrim && !strings.HasPrefix(d.Name, "md"))
			fst := strings.ToLower(strings.TrimSpace(d.Fstype))
			if supportedVolumeFS[fst] && !sysMds[d.Name] && !sysParts[d.Name] {
				if d.Mountpoint != "" && (isSystemMount(d.Mountpoint) || strings.HasPrefix(d.Mountpoint, "/boot/") || isForbiddenSystemPrefix(d.Mountpoint)) {
					walk(d.Children, tran, trimOK)
					continue
				}
				// Omitir particiones EFI / BIOS boot no montadas (incluidas ESP secundarias en espejo)
				if isSystemBootParttype(d.Parttype) || (fst == "vfat" && (strings.EqualFold(d.Label, "EFI") || strings.EqualFold(d.Label, "EFI2")) && d.Mountpoint == "") {
					walk(d.Children, tran, trimOK)
					continue
				}
				if fst == "btrfs" && d.UUID != "" {
					devPath := "/dev/" + d.Name
					if idx, ok := idxByUUID[d.UUID]; ok {
						// En JBOD Btrfs multi-disco, lsblk solo informa mountpoint en uno de los miembros;
						// en arrays mdadm el mismo /dev/mdX aparece bajo cada partición esclava.
						dup := false
						for _, existing := range vs[idx].Devices {
							if existing == devPath {
								dup = true
								break
							}
						}
						if !dup {
							vs[idx].Devices = append(vs[idx].Devices, devPath)
						}
						if trimOK {
							vs[idx].TrimSupported = true
						}
						if !vs[idx].Mounted && d.Mountpoint != "" {
							vs[idx].Source = devPath
							vs[idx].Dev = d.Name
							vs[idx].Mount = d.Mountpoint
							vs[idx].Mounted = true
							populateMounted(&vs[idx])
						}
					} else {
						sz, _ := d.Size.Int64()
						v := Volume{
							Source: devPath, Devices: []string{devPath}, Dev: d.Name, Label: d.Label, UUID: d.UUID,
							Fstype: "btrfs", IsBtrfs: true, Removable: tran == "usb",
							TrimSupported: trimOK, TrimRaidWarn: mdRaid56SSDWarn[d.Name],
							Mount: d.Mountpoint, Mounted: d.Mountpoint != "", Size: uint64(sz),
						}
						if v.Mounted {
							populateMounted(&v)
						}
						idxByUUID[d.UUID] = len(vs)
						vs = append(vs, v)
					}
				} else if fst != "btrfs" {
					sz, _ := d.Size.Int64()
					devPath := "/dev/" + d.Name
					v := Volume{
						Source: devPath, Devices: []string{devPath}, Dev: d.Name, Label: d.Label, UUID: d.UUID,
						Fstype: fst, IsBtrfs: false, Removable: tran == "usb",
						TrimSupported: trimOK, TrimRaidWarn: mdRaid56SSDWarn[d.Name],
						Mount: d.Mountpoint, Mounted: d.Mountpoint != "", Size: uint64(sz),
					}
					if v.Mounted {
						populateMounted(&v)
					}
					vs = append(vs, v)
				}
			}
			walk(d.Children, tran, trimOK)
		}
	}
	walk(allDevs, "", false)
	for i := range vs {
		if vs[i].IsBtrfs && vs[i].Mounted && vs[i].UUID != "" {
			seenDev := map[string]bool{}
			for _, dp := range vs[i].Devices {
				seenDev[dp] = true
			}
			if ents, err := os.ReadDir(sysPath("/sys/fs/btrfs/" + vs[i].UUID + "/devices")); err == nil {
				for _, ent := range ents {
					bn := filepath.Base(ent.Name())
					if bn == "" || strings.HasPrefix(bn, ".") {
						continue
					}
					dp := "/dev/" + bn
					if !seenDev[dp] {
						seenDev[dp] = true
						vs[i].Devices = append(vs[i].Devices, dp)
					}
				}
			}
		}
	}
	return vs
}

func nextPartitionName(diskName string, partNum int) string {
	if strings.HasPrefix(diskName, "nvme") {
		return fmt.Sprintf("%sp%d", diskName, partNum)
	}
	return fmt.Sprintf("%s%d", diskName, partNum)
}

func nextFreePartNum(d lsblkDev) int {
	used := map[string]bool{}
	for _, ch := range d.Children {
		used[ch.Name] = true
	}
	for n := 3; n <= 8; n++ {
		if !used[nextPartitionName(d.Name, n)] {
			return n
		}
	}
	return 0
}

func unallocatedSystemDisks() []H {
	return unallocatedSystemDisksFrom(lsblk())
}

func unallocatedSystemDisksFrom(allDevs []lsblkDev) []H {
	var out []H
	for _, d := range allDevs {
		if d.Type != "disk" || !isBlockDiskName(d.Name) || d.Tran == "usb" || !deviceHasSystemMount(d) {
			continue
		}
		if len(d.Children) == 0 {
			continue
		}
		var usedBytes int64
		hasDataPart := false
		for _, ch := range d.Children {
			csz, _ := ch.Size.Int64()
			usedBytes += csz
			if ch.Fstype == "btrfs" || (ch.Mountpoint != "" && !isSystemMount(ch.Mountpoint)) {
				hasDataPart = true
			}
		}
		if hasDataPart {
			continue
		}
		diskSize, _ := d.Size.Int64()
		freeBytes := diskSize - usedBytes
		// Al menos 1 GiB libre no particionado al final del disco de sistema
		if freeBytes < (1 << 30) {
			continue
		}
		pnum := nextFreePartNum(d)
		if pnum == 0 {
			continue
		}
		partName := nextPartitionName(d.Name, pnum)
		out = append(out, H{
			"name":  "prep:" + d.Name,
			"disk":  d.Name,
			"part":  partName,
			"size":  freeBytes,
			"type":  "free_space",
			"model": strings.TrimSpace(d.Model),
			"prep":  true,
		})
	}
	return out
}

func rereadPartitionTable(devPath string) {
	_, _ = run("partx", "-u", devPath)
	_, _ = run("blockdev", "--rereadpt", devPath)
	_, _ = run("partprobe", devPath)
	_, _ = run("udevadm", "settle", "--timeout=5")
}

func sfdiskScriptRN104Mirror() string {
	return "label: gpt\n" +
		"start=2048, size=4096M, type=A19D880F-05FC-4D3B-A006-743F0F84911E, name=\"root\"\n" +
		"size=512M, type=A19D880F-05FC-4D3B-A006-743F0F84911E, name=\"swap\"\n" +
		"type=A19D880F-05FC-4D3B-A006-743F0F84911E, name=\"data\"\n"
}

func shouldGrowMirrorAfterAdd(degraded, raidDisks int) bool {
	return degraded == 0 && raidDisks > 0
}

func runStdin(input, name string, args ...string) (string, error) {
	return runCtx(60*time.Second, input, name, args...)
}

func prepareDataPartition(diskName string) (string, error) {
	if !reDev.MatchString(diskName) {
		return "", bad("nombre de disco inválido: %s", diskName)
	}
	var targetDisk *lsblkDev
	for _, d := range lsblk() {
		if d.Name == diskName && d.Type == "disk" {
			dCopy := d
			targetDisk = &dCopy
			break
		}
	}
	if targetDisk == nil {
		return "", bad("no se encontró el disco /dev/%s", diskName)
	}
	pnum := nextFreePartNum(*targetDisk)
	if pnum == 0 {
		return "", bad("no quedan ranuras GPT libres en /dev/%s", diskName)
	}
	partName := nextPartitionName(diskName, pnum)
	if mock {
		return partName, nil
	}
	devPath := "/dev/" + diskName
	if _, err := exec.LookPath("sgdisk"); err == nil {
		if _, err := run("sgdisk", fmt.Sprintf("-n%d:0:0", pnum), fmt.Sprintf("-t%d:fd00", pnum), fmt.Sprintf("-c%d:data", pnum), devPath); err != nil {
			return "", fmt.Errorf("error particionando %s: %w", devPath, err)
		}
	} else if _, err := exec.LookPath("sfdisk"); err == nil {
		if _, err := runStdin("type=A19D880F-05FC-4D3B-A006-743F0F84911E, name=\"data\"\n", "sfdisk", "--append", "--no-reread", devPath); err != nil {
			return "", fmt.Errorf("error particionando %s (sfdisk): %w", devPath, err)
		}
	} else {
		return "", bad("no se encontró herramienta GPT (ni sgdisk ni sfdisk) en el sistema")
	}
	rereadPartitionTable(devPath)
	partPath := "/dev/" + partName
	for i := 0; i < 6; i++ {
		if _, err := os.Stat(partPath); err == nil {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	if _, err := os.Stat(partPath); err != nil {
		return "", fmt.Errorf("la partición %s no apareció en el kernel tras particionar", partPath)
	}
	if fst, _ := run("blkid", "-o", "value", "-s", "TYPE", partPath); strings.TrimSpace(fst) != "" {
		return "", bad("la partición %s ya contiene un sistema de archivos (%s)", partPath, strings.TrimSpace(fst))
	}
	return partName, nil
}

func md0Exists() bool {
	for _, a := range parseMdstat() {
		if a.Name == "md0" && a.Level == "raid1" {
			return true
		}
	}
	return false
}

func diskInArray(diskName, arrName string) bool {
	for _, a := range parseMdstat() {
		if a.Name != arrName {
			continue
		}
		for _, m := range a.Devices {
			if m.Name == diskName || strings.HasPrefix(m.Name, diskName) {
				return true
			}
		}
	}
	return false
}

// prepareRN104DiskMirror particiona un disco SATA nuevo con el esquema estándar RN104
// (4 GiB root + 512 MiB swap + datos), une p1/p2 al espejo RAID-1 del SO (/dev/md0 y /dev/md1)
// y devuelve la partición de datos (sdX3).
func prepareRN104DiskMirror(diskName string) (string, error) {
	if !reDev.MatchString(diskName) {
		return "", bad("nombre de disco inválido: %s", diskName)
	}
	if isSystemDisk(diskName) {
		return "", bad("%s ya contiene particiones activas del sistema", diskName)
	}
	p1, p2, p3 := nextPartitionName(diskName, 1), nextPartitionName(diskName, 2), nextPartitionName(diskName, 3)
	if mock {
		return p3, nil
	}
	devPath := "/dev/" + diskName
	_, _ = run("mdadm", "--zero-superblock", "--force", devPath)
	_, _ = run("wipefs", "-a", devPath)
	if _, err := exec.LookPath("sgdisk"); err == nil {
		if _, err := run("sgdisk", "-Z", devPath); err != nil {
			return "", fmt.Errorf("error limpiando tabla GPT de %s: %w", devPath, err)
		}
		if _, err := run("sgdisk", "-o",
			"-n", "1:0:+4096M", "-t", "1:fd00", "-c", "1:root",
			"-n", "2:0:+512M", "-t", "2:fd00", "-c", "2:swap",
			"-n", "3:0:0", "-t", "3:fd00", "-c", "3:data",
			devPath,
		); err != nil {
			if _, sfErr := exec.LookPath("sfdisk"); sfErr == nil {
				if _, sfRunErr := runStdin(sfdiskScriptRN104Mirror(), "sfdisk", "--wipe", "always", "--wipe-partitions", "always", devPath); sfRunErr != nil {
					return "", fmt.Errorf("error creando particiones en %s (sgdisk: %v; sfdisk: %w)", devPath, err, sfRunErr)
				}
			} else {
				return "", fmt.Errorf("error creando tabla GPT en %s: %w", devPath, err)
			}
		}
	} else if _, err := exec.LookPath("sfdisk"); err == nil {
		if _, err := runStdin(sfdiskScriptRN104Mirror(), "sfdisk", "--wipe", "always", "--wipe-partitions", "always", devPath); err != nil {
			return "", fmt.Errorf("error particionando %s (sfdisk): %w", devPath, err)
		}
	} else {
		return "", bad("no se encontró herramienta GPT (ni sgdisk ni sfdisk) en el sistema")
	}
	rereadPartitionTable(devPath)
	for _, p := range []string{p1, p2, p3} {
		pp := "/dev/" + p
		for i := 0; i < 8; i++ {
			if _, err := os.Stat(pp); err == nil {
				break
			}
			time.Sleep(500 * time.Millisecond)
		}
		if _, err := os.Stat(pp); err != nil {
			return "", fmt.Errorf("la partición %s no apareció tras particionar %s", pp, devPath)
		}
		_, _ = run("mdadm", "--zero-superblock", "--force", pp)
		_, _ = run("wipefs", "-a", pp)
	}

	addToMirror := func(arr, part string) error {
		if diskInArray(part, arr) {
			return nil
		}
		degraded := 0
		if raw, err := os.ReadFile("/sys/block/" + arr + "/md/degraded"); err == nil {
			if n, errConv := strconv.Atoi(strings.TrimSpace(string(raw))); errConv == nil {
				degraded = n
			}
		}
		cur := 1
		if raw, err := os.ReadFile("/sys/block/" + arr + "/md/raid_disks"); err == nil {
			if n, errConv := strconv.Atoi(strings.TrimSpace(string(raw))); errConv == nil && n > 0 {
				cur = n
			}
		}
		if _, err := run("mdadm", "--add", "/dev/"+arr, "/dev/"+part); err != nil {
			return fmt.Errorf("error añadiendo %s al espejo /dev/%s: %w", part, arr, err)
		}
		if shouldGrowMirrorAfterAdd(degraded, cur) {
			_, _ = run("mdadm", "--grow", "/dev/"+arr, fmt.Sprintf("--raid-devices=%d", cur+1))
		}
		return nil
	}

	if md0Exists() {
		if err := addToMirror("md0", p1); err != nil {
			return "", err
		}
	}
	for _, a := range parseMdstat() {
		if a.Name == "md1" && a.Level == "raid1" {
			_ = addToMirror("md1", p2)
			break
		}
	}
	if out, err := run("mdadm", "--detail", "--scan"); err == nil {
		conf := "# generado por JecoNAS\nHOMEHOST <ignore>\nMAILADDR root\n" + out
		_ = writeSys("/etc/mdadm/mdadm.conf", conf, 0o644)
	}
	return p3, nil
}

func freeDevices() []H {
	return freeDevicesFrom(lsblk())
}

func freeDevicesFrom(allDevs []lsblkDev) []H {
	var out []H
	md := parseMdstat()
	inMd := map[string]bool{}
	for _, a := range md {
		for _, d := range a.Devices {
			inMd[d.Name] = true
		}
	}
	var walk func(ds []lsblkDev, parentIsSystem bool)
	walk = func(ds []lsblkDev, parentIsSystem bool) {
		for _, d := range ds {
			isSys := parentIsSystem || (d.Type == "disk" && deviceHasSystemMount(d))
			if (d.Type == "disk" || d.Type == "part") && isBlockDiskName(d.Name) && len(d.Children) == 0 && d.Fstype == "" && d.Mountpoint == "" && !inMd[d.Name] {
				if d.Type == "disk" && isSys {
					continue
				}
				if d.Type == "part" && isSystemBootParttype(d.Parttype) {
					continue
				}
				sz, _ := d.Size.Int64()
				if d.Type == "part" && isSys && sz < 8<<20 {
					continue
				}
				out = append(out, H{"name": d.Name, "size": sz, "type": d.Type, "model": strings.TrimSpace(d.Model)})
			}
			walk(d.Children, isSys)
		}
	}
	walk(allDevs, false)
	out = append(out, unallocatedSystemDisksFrom(allDevs)...)
	return out
}

func externalPortsSummary() []H {
	if mock {
		return externalPortsSummaryFrom(nil)
	}
	return externalPortsSummaryFrom(lsblk())
}

func externalPortsSummaryFrom(allDevs []lsblkDev) []H {
	if mock {
		return []H{
			{"id": "esata", "label": "eSATA (Trasero)", "connected": false, "status": "Libre"},
			{"id": "usb2_front", "label": "USB 2.0 (Frontal)", "connected": false, "status": "Libre"},
			{"id": "usb3_1", "label": "USB 3.0 #1 (Trasero)", "connected": true, "status": "SanDisk Ultra", "detail": "USB 3.0 · 32 GB (/dev/sde)"},
			{"id": "usb3_2", "label": "USB 3.0 #2 (Trasero)", "connected": false, "status": "Libre"},
		}
	}

	type usbStorageInfo struct {
		dev  string
		size int64
	}
	usbDisks := map[string]usbStorageInfo{}
	var esataDisks []H
	sataCount := 0
	for _, d := range allDevs {
		if d.Type != "disk" || !isBlockDiskName(d.Name) {
			continue
		}
		sz, _ := d.Size.Int64()
		if d.Tran == "usb" {
			if target, err := filepath.EvalSymlinks("/sys/block/" + d.Name + "/device"); err == nil {
				usbDisks[target] = usbStorageInfo{dev: d.Name, size: sz}
			}
			continue
		}
		if d.Tran == "sata" {
			sataCount++
			if runtime.GOARCH == "arm" && sataCount > 4 {
				mdl := strings.TrimSpace(d.Model)
				if mdl == "" {
					mdl = "Disco eSATA"
				}
				esataDisks = append(esataDisks, H{
					"model":  mdl,
					"detail": fmt.Sprintf("/dev/%s · %.1f GB", d.Name, float64(sz)/1e9),
				})
			}
		}
	}

	var usb2Devs, usb3Devs []H
	if entries, err := os.ReadDir("/sys/bus/usb/devices"); err == nil {
		for _, ent := range entries {
			nm := ent.Name()
			if strings.HasPrefix(nm, "usb") || strings.Contains(nm, ":") {
				continue
			}
			base := filepath.Join("/sys/bus/usb/devices", nm)
			cls := readFileTrim(filepath.Join(base, "bDeviceClass"))
			if cls == "09" { // USB hub
				continue
			}
			spdStr := readFileTrim(filepath.Join(base, "speed"))
			if spdStr == "" {
				continue
			}
			spd, _ := strconv.Atoi(spdStr)
			prod := strings.TrimSpace(readFileTrim(filepath.Join(base, "product")))
			mfg := strings.TrimSpace(readFileTrim(filepath.Join(base, "manufacturer")))
			name := prod
			if name == "" {
				name = mfg
			}
			if name == "" {
				name = "Dispositivo USB"
			}
			var detail string
			if realUSB, err := filepath.EvalSymlinks(base); err == nil {
				for sysBlk, ui := range usbDisks {
					if strings.HasPrefix(sysBlk, realUSB+"/") {
						detail = fmt.Sprintf("/dev/%s · %.1f GB", ui.dev, float64(ui.size)/1e9)
						break
					}
				}
			}
			if spd >= 5000 {
				if detail == "" {
					detail = fmt.Sprintf("USB 3.0 (%d Mbps)", spd)
				}
				usb3Devs = append(usb3Devs, H{"name": name, "detail": detail})
			} else {
				if detail == "" {
					detail = fmt.Sprintf("USB 2.0 (%d Mbps)", spd)
				}
				usb2Devs = append(usb2Devs, H{"name": name, "detail": detail})
			}
		}
	}

	if runtime.GOARCH == "arm" {
		slots := []H{
			{"id": "esata", "label": "eSATA (Trasero)", "connected": false, "status": "Libre"},
			{"id": "usb2_front", "label": "USB 2.0 (Frontal)", "connected": false, "status": "Libre"},
			{"id": "usb3_1", "label": "USB 3.0 #1 (Trasero)", "connected": false, "status": "Libre"},
			{"id": "usb3_2", "label": "USB 3.0 #2 (Trasero)", "connected": false, "status": "Libre"},
		}
		if len(esataDisks) > 0 {
			slots[0]["connected"] = true
			slots[0]["status"] = esataDisks[0]["model"]
			slots[0]["detail"] = esataDisks[0]["detail"]
		}
		if len(usb2Devs) > 0 {
			slots[1]["connected"] = true
			slots[1]["status"] = usb2Devs[0]["name"]
			slots[1]["detail"] = usb2Devs[0]["detail"]
		}
		for i := 0; i < 2 && i < len(usb3Devs); i++ {
			slots[2+i]["connected"] = true
			slots[2+i]["status"] = usb3Devs[i]["name"]
			slots[2+i]["detail"] = usb3Devs[i]["detail"]
		}
		return slots
	}

	// x86-64 PC: lista dinamica de dispositivos USB conectados
	var out []H
	for idx, u := range usb3Devs {
		out = append(out, H{"id": fmt.Sprintf("usb3_%d", idx+1), "label": "USB 3.0", "connected": true, "status": u["name"], "detail": u["detail"]})
	}
	for idx, u := range usb2Devs {
		out = append(out, H{"id": fmt.Sprintf("usb2_%d", idx+1), "label": "USB 2.0", "connected": true, "status": u["name"], "detail": u["detail"]})
	}
	return out
}

func isSystemArray(name string) bool {
	if name == "md0" || name == "md1" {
		return true
	}
	if mock {
		return false
	}
	return isSystemArrayFrom(name, lsblk())
}

func isSystemArrayFrom(name string, allDevs []lsblkDev) bool {
	if name == "md0" || name == "md1" {
		return true
	}
	if mock {
		return false
	}
	var walk func(ds []lsblkDev) bool
	walk = func(ds []lsblkDev) bool {
		for _, d := range ds {
			if d.Name == name && deviceHasSystemMount(d) {
				return true
			}
			if walk(d.Children) {
				return true
			}
		}
		return false
	}
	return walk(allDevs)
}

var (
	storageOpMu      sync.Mutex
	storageOpLabelMu sync.Mutex
	storageOpActive  string
)

// acquireStorageOp serializa operaciones destructivas o exclusivas de almacenamiento (HTTP 409 si ya hay una en curso).
func acquireStorageOp(label string) (func(), error) {
	if !storageOpMu.TryLock() {
		storageOpLabelMu.Lock()
		cur := storageOpActive
		storageOpLabelMu.Unlock()
		if cur == "" {
			cur = "operación de almacenamiento"
		}
		return nil, apiErr{code: 409, msg: fmt.Sprintf("ya hay otra operación de almacenamiento en curso (%s); espera a que termine", cur)}
	}
	storageOpLabelMu.Lock()
	storageOpActive = label
	storageOpLabelMu.Unlock()
	return func() {
		storageOpLabelMu.Lock()
		storageOpActive = ""
		storageOpLabelMu.Unlock()
		storageOpMu.Unlock()
	}, nil
}

type trimStatusRecord struct {
	LastManualRun string `json:"lastManualRun"`
	LastManualOut string `json:"lastManualOut"`
	Mount         string `json:"mount"`
}

func getTrimStatus() H {
	var rec trimStatusRecord
	_ = loadJSON("trim.json", &rec)
	if mock {
		return H{
			"timerEnabled":  true,
			"timerActive":   true,
			"lastTrigger":   "Semanal (fstrim.timer)",
			"lastManualRun": rec.LastManualRun,
			"lastManualOut": rec.LastManualOut,
			"lastMount":     rec.Mount,
		}
	}
	out, _ := run("systemctl", "show", "fstrim.timer", "--no-pager", "--property=UnitFileState,ActiveState,LastTriggerUSec")
	kv := map[string]string{}
	for _, line := range strings.Split(out, "\n") {
		if k, v, ok := strings.Cut(strings.TrimSpace(line), "="); ok {
			kv[k] = strings.TrimSpace(v)
		}
	}
	enabled := strings.EqualFold(kv["UnitFileState"], "enabled")
	active := strings.EqualFold(kv["ActiveState"], "active")
	lastTrig := strings.TrimSpace(kv["LastTriggerUSec"])
	if lastTrig == "" || lastTrig == "n/a" {
		lastTrig = ""
	}
	return H{
		"timerEnabled":  enabled,
		"timerActive":   active,
		"lastTrigger":   lastTrig,
		"lastManualRun": rec.LastManualRun,
		"lastManualOut": rec.LastManualOut,
		"lastMount":     rec.Mount,
	}
}

func getStorage(r *http.Request) (any, error) {
	arrs := parseMdstat()
	if mock {
		for i := range arrs {
			arrs[i].Detail = mdDetail(arrs[i].Name)
			arrs[i].System = isSystemArrayFrom(arrs[i].Name, nil)
		}
		vols := volumesFrom(nil)
		return H{"disks": disks(), "arrays": arrs, "volumes": vols, "free": freeDevices(), "snapshots": listAllSnapshotsFor(vols), "snapSchedule": loadSnapSchedule(), "trim": getTrimStatus(), "osBootHealth": getOSBootHealth()}, nil
	}
	allDevs := lsblk()
	for i := range arrs {
		arrs[i].Detail = mdDetail(arrs[i].Name)
		arrs[i].System = isSystemArrayFrom(arrs[i].Name, allDevs)
	}
	vols := volumesFrom(allDevs)
	return H{
		"disks":        disksFrom(allDevs),
		"arrays":       arrs,
		"volumes":      vols,
		"free":         freeDevicesFrom(allDevs),
		"snapshots":    listAllSnapshotsFor(vols),
		"snapSchedule": loadSnapSchedule(),
		"trim":         getTrimStatus(),
		"osBootHealth": getOSBootHealth(),
	}, nil
}

var (
	reDev       = regexp.MustCompile(`^(sd[a-z]{1,2}|nvme[0-9]+n[0-9]+|vd[a-z]{1,2}|hd[a-z]{1,2})$`)
	reDevOrPart = regexp.MustCompile(`^(sd[a-z]{1,2}[0-9]{0,2}|nvme[0-9]+n[0-9]+(p[0-9]{1,2})?|vd[a-z]{1,2}[0-9]{0,2}|hd[a-z]{1,2}[0-9]{0,2})$`)
)

func getSmartDetail(r *http.Request) (any, error) {
	dev := r.URL.Query().Get("dev")
	if !reDev.MatchString(dev) {
		return nil, bad("dispositivo inválido")
	}
	out, _ := run("smartctl", "-a", "/dev/"+dev)
	return H{"dev": dev, "text": out, "json": smart(dev, true)}, nil
}

func postSmartTest(r *http.Request) (any, error) {
	var req struct{ Dev, Type string }
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	if !reDev.MatchString(req.Dev) || (req.Type != "short" && req.Type != "long") {
		return nil, bad("parámetros inválidos")
	}
	out, err := run("smartctl", "-t", req.Type, "/dev/"+req.Dev)
	return H{"output": out}, err
}

func mountedVolume(p string) bool {
	for _, v := range volumes() {
		if v.Mounted && v.Mount == p {
			return true
		}
	}
	return false
}

func mountedBtrfsVolume(p string) bool {
	for _, v := range volumes() {
		if v.Mounted && v.IsBtrfs && v.Mount == p {
			return true
		}
	}
	return false
}

func postScrub(r *http.Request) (any, error) {
	var req struct{ Mount, Action string }
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	if !mountedBtrfsVolume(req.Mount) || req.Mount == "/" {
		return nil, bad("volumen Btrfs no montado: %s", req.Mount)
	}
	if mock {
		mockSetScrub(req.Mount, req.Action == "start")
		return H{"ok": true}, nil
	}
	switch req.Action {
	case "start":
		_, err := run("btrfs", "scrub", "start", req.Mount)
		return nil, err
	case "cancel":
		out, err := run("btrfs", "scrub", "cancel", req.Mount)
		if err != nil {
			low := strings.ToLower(out + " " + err.Error())
			if strings.Contains(low, "not running") || strings.Contains(low, "exit status 2") {
				return nil, bad("No hay ninguna comprobación scrub en curso")
			}
			return nil, err
		}
		return H{"ok": true}, nil
	}
	return nil, bad("acción inválida")
}

var balanceMu sync.Mutex

func isBalanceNotRunningErr(out string, err error) bool {
	if err == nil {
		return false
	}
	low := strings.ToLower(out + " " + err.Error())
	return strings.Contains(low, "not in progress") ||
		strings.Contains(low, "no balance found") ||
		strings.Contains(low, "exit status 2")
}

func postBalance(r *http.Request) (any, error) {
	var req struct{ Mount, Action string }
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	if !mountedBtrfsVolume(req.Mount) || req.Mount == "/" {
		return nil, bad("volumen Btrfs no montado: %s", req.Mount)
	}
	balanceMu.Lock()
	defer balanceMu.Unlock()
	if mock {
		mockSetBalance(req.Mount, req.Action == "start")
		return H{"ok": true}, nil
	}
	switch req.Action {
	case "start":
		mp := req.Mount
		go func() {
			_, _ = runCtx(6*time.Hour, "", "btrfs", "balance", "start", "-dusage=50", "-musage=50", mp)
		}()
		return H{"ok": true, "msg": "Btrfs balance iniciado en segundo plano (-dusage=50 -musage=50)"}, nil
	case "cancel":
		out, err := run("btrfs", "balance", "cancel", req.Mount)
		if err != nil {
			if isBalanceNotRunningErr(out, err) {
				return nil, bad("No hay ningún balance Btrfs en curso")
			}
			return nil, err
		}
		return H{"ok": true}, nil
	}
	return nil, bad("acción inválida")
}

var reVolName = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_-]{0,23}$`)

func reservedMount(name string) bool {
	switch name {
	case "bin", "boot", "dev", "etc", "home", "lib", "media", "mnt", "opt", "proc", "root", "run", "sbin", "srv", "sys", "tmp", "usr", "var", "lost+found":
		return true
	}
	return false
}

func validateMountExistingVolume(devOrUUID, name string) (*Volume, error) {
	if !reVolName.MatchString(name) || reservedMount(name) {
		return nil, bad("nombre de punto de montaje inválido")
	}
	var vol *Volume
	for _, v := range volumes() {
		if v.Dev == devOrUUID || (v.UUID != "" && v.UUID == devOrUUID) {
			vCopy := v
			vol = &vCopy
			break
		}
	}
	if vol == nil || vol.Mounted {
		return nil, bad("volumen no encontrado o ya montado")
	}
	if vol.IsBtrfs && (vol.UUID == "" || strings.ContainsAny(vol.UUID, " \t\r\n")) {
		return nil, bad("el volumen no tiene un UUID válido")
	}
	if !vol.IsBtrfs && !reDevOrPart.MatchString(vol.Dev) {
		return nil, bad("dispositivo inválido para montaje")
	}
	return vol, nil
}

func mountExistingVolumeInternal(vol *Volume, name string) (string, error) {
	isBtrfs := vol.IsBtrfs || vol.Fstype == "" || vol.Fstype == "btrfs"
	return mountExistingVolumeWithOptions(vol, name, !isBtrfs, isBtrfs)
}

func mountExistingVolumeWithOptions(vol *Volume, name string, readOnly bool, persist bool) (string, error) {
	mp := "/" + name
	isBtrfs := vol.IsBtrfs || vol.Fstype == "" || vol.Fstype == "btrfs"
	if mock {
		mockMountVolumeMode(vol.Dev, mp, true, readOnly)
		return mp, nil
	}
	os.MkdirAll(sysPath(mp), 0o755)
	if isBtrfs {
		if err := fstabAdd(vol.UUID, mp); err != nil {
			return "", err
		}
		if _, err := run("mount", mp); err != nil {
			return "", err
		}
		return mp, nil
	}

	fsType := strings.ToLower(strings.TrimSpace(vol.Fstype))
	switch fsType {
	case "ntfs", "ntfs3":
		_, _ = run("modprobe", "ntfs3")
		fsType = "ntfs3"
	case "exfat":
		_, _ = run("modprobe", "exfat")
	case "vfat":
		_, _ = run("modprobe", "vfat")
	}
	modeOpt := "ro"
	if !readOnly {
		modeOpt = "rw"
	}
	opts := modeOpt + ",nosuid,nodev"
	if fsType == "ntfs3" || fsType == "exfat" || fsType == "vfat" {
		opts += ",uid=0,gid=100,umask=0002"
	}
	if persist && vol.UUID != "" && !strings.ContainsAny(vol.UUID, " \t\r\n") {
		if err := fstabAddWithFS(vol.UUID, mp, fsType, opts+",nofail,x-systemd.device-timeout=30s"); err != nil {
			return "", err
		}
		if _, err := run("mount", mp); err != nil {
			return "", err
		}
		return mp, nil
	}
	if _, err := run("mount", "-t", fsType, "-o", opts, "/dev/"+vol.Dev, mp); err != nil {
		if fsType == "ntfs3" {
			if _, err2 := run("mount", "-t", "ntfs-3g", "-o", opts, "/dev/"+vol.Dev, mp); err2 == nil {
				return mp, nil
			}
		}
		return "", err
	}
	return mp, nil
}

func postMount(r *http.Request) (any, error) {
	defer invalidateHomeCache()
	var req struct {
		Dev      string `json:"dev"`
		Name     string `json:"name"`
		ReadOnly *bool  `json:"readOnly"`
		Persist  bool   `json:"persist"`
	}
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	vol, err := validateMountExistingVolume(req.Dev, req.Name)
	if err != nil {
		return nil, err
	}
	isBtrfs := vol.IsBtrfs || vol.Fstype == "" || vol.Fstype == "btrfs"
	ro := !isBtrfs
	if req.ReadOnly != nil {
		ro = *req.ReadOnly
	}
	if isBtrfs {
		ro = false
	}
	mp, err := mountExistingVolumeWithOptions(vol, req.Name, ro, isBtrfs || req.Persist)
	if err != nil {
		return nil, err
	}
	return H{"ok": true, "mount": mp, "readOnly": ro, "fstype": vol.Fstype}, nil
}

var mountsMu sync.Mutex

func loadSavedMounts() map[string]string {
	mountsMu.Lock()
	defer mountsMu.Unlock()
	m := map[string]string{}
	_ = loadJSON("mounts.json", &m)
	return m
}

func saveSavedMounts(m map[string]string) {
	mountsMu.Lock()
	defer mountsMu.Unlock()
	_ = saveJSON("mounts.json", m)
}

func recordSavedMount(uuid, mp string) {
	if uuid == "" || mp == "" {
		return
	}
	mountsMu.Lock()
	defer mountsMu.Unlock()
	m := map[string]string{}
	_ = loadJSON("mounts.json", &m)
	for u, p := range m {
		if p == mp && u != uuid {
			delete(m, u)
		}
	}
	m[uuid] = mp
	_ = saveJSON("mounts.json", m)
}

func deleteSavedMount(uuid, mp string) {
	mountsMu.Lock()
	defer mountsMu.Unlock()
	m := map[string]string{}
	if err := loadJSON("mounts.json", &m); err != nil {
		return
	}
	changed := false
	for u, p := range m {
		if (uuid != "" && u == uuid) || (mp != "" && p == mp) {
			delete(m, u)
			changed = true
		}
	}
	if changed {
		_ = saveJSON("mounts.json", m)
	}
}

func fstabAdd(uuid, mp string) error {
	return fstabAddWithFS(uuid, mp, "btrfs", "defaults,noatime,nosuid,nodev,nofail,x-systemd.device-timeout=60s")
}

func fstabAddWithFS(uuid, mp, fstype, opts string) error {
	line := fmt.Sprintf("UUID=%s %s %s %s 0 0", uuid, mp, fstype, opts)
	fs := readSys("/etc/fstab")
	var out []string
	replaced := false
	for _, l := range strings.Split(fs, "\n") {
		trim := strings.TrimSpace(l)
		if trim == "" || strings.HasPrefix(trim, "#") {
			if trim != "" || len(out) > 0 {
				out = append(out, l)
			}
			continue
		}
		f := strings.Fields(trim)
		if len(f) >= 2 && (f[1] == mp || f[0] == "UUID="+uuid) {
			if !replaced {
				out = append(out, line)
				replaced = true
			}
			continue
		}
		out = append(out, l)
	}
	if !replaced {
		out = append(out, line)
	}
	txt := strings.TrimRight(strings.Join(out, "\n"), "\n") + "\n"
	err := writeSys("/etc/fstab", txt, 0o644)
	if err == nil && fstype == "btrfs" {
		recordSavedMount(uuid, mp)
	}
	if !mock {
		_, _ = run("systemctl", "daemon-reload")
	}
	return err
}

func fstabRemove(uuid, mp string) {
	fs := readSys("/etc/fstab")
	var out []string
	for _, l := range strings.Split(fs, "\n") {
		trim := strings.TrimSpace(l)
		if trim != "" && !strings.HasPrefix(trim, "#") {
			f := strings.Fields(trim)
			if len(f) >= 2 && ((mp != "" && f[1] == mp) || (uuid != "" && f[0] == "UUID="+uuid)) {
				continue
			}
		}
		out = append(out, l)
	}
	_ = writeSys("/etc/fstab", strings.Join(out, "\n"), 0o644)
	deleteSavedMount(uuid, mp)
	if !mock {
		_, _ = run("systemctl", "daemon-reload")
	}
}

type fstabBtrfsEntry struct {
	UUID  string
	Mount string
}

func parseFstabBtrfsEntries(fstabTxt string) []fstabBtrfsEntry {
	var out []fstabBtrfsEntry
	seen := map[string]bool{}
	for _, l := range strings.Split(fstabTxt, "\n") {
		trim := strings.TrimSpace(l)
		if trim == "" || strings.HasPrefix(trim, "#") {
			continue
		}
		f := strings.Fields(trim)
		if len(f) < 3 || f[2] != "btrfs" || !strings.HasPrefix(f[1], "/") || f[1] == "/" {
			continue
		}
		uuid := ""
		if strings.HasPrefix(f[0], "UUID=") {
			uuid = strings.TrimPrefix(f[0], "UUID=")
		}
		if seen[f[1]] {
			continue
		}
		seen[f[1]] = true
		out = append(out, fstabBtrfsEntry{UUID: uuid, Mount: f[1]})
	}
	return out
}

func ensureBtrfsMountsOnBoot() {
	if mock {
		return
	}
	// Si /etc/fstab perdió entradas respecto a mounts.json (ej. tras una actualización antigua), restaurarlas
	saved := loadSavedMounts()
	currFstab := parseFstabBtrfsEntries(readSys("/etc/fstab"))
	byMp := map[string]bool{}
	for _, e := range currFstab {
		byMp[e.Mount] = true
	}
	for uuid, mp := range saved {
		if uuid != "" && strings.HasPrefix(mp, "/") && mp != "/" && !byMp[mp] {
			_ = fstabAdd(uuid, mp)
		}
	}
	entries := parseFstabBtrfsEntries(readSys("/etc/fstab"))
	if len(entries) == 0 {
		// Sembrar mounts.json con volúmenes btrfs ya montados para proteger futuras actualizaciones
		for _, mp := range dataMounts() {
			if out, err := run("findmnt", "-no", "FSTYPE,UUID", "-T", mp); err == nil {
				f := strings.Fields(out)
				if len(f) >= 2 && f[0] == "btrfs" {
					recordSavedMount(f[1], mp)
				}
			}
		}
		return
	}
	mountedAny := false
	for attempt := 0; attempt < 15; attempt++ {
		mntSet := map[string]bool{}
		for _, m := range dataMounts() {
			mntSet[filepath.Clean(m)] = true
		}
		pending := 0
		for _, e := range entries {
			if mntSet[filepath.Clean(e.Mount)] {
				if e.UUID != "" {
					recordSavedMount(e.UUID, e.Mount)
				}
				continue
			}
			pending++
		}
		if pending == 0 {
			break
		}
		_, _ = run("mdadm", "--assemble", "--scan", "--config=partitions")
		_, _ = run("mdadm", "--assemble", "--scan")
		_, _ = run("btrfs", "device", "scan")
		for _, e := range entries {
			if mntSet[filepath.Clean(e.Mount)] {
				continue
			}
			_ = os.MkdirAll(sysPath(e.Mount), 0o755)
			if _, err := run("mount", e.Mount); err == nil {
				mountedAny = true
				continue
			}
			if e.UUID != "" {
				if dev, derr := run("blkid", "-t", "UUID="+e.UUID, "-o", "device"); derr == nil {
					firstDev := strings.Fields(strings.TrimSpace(dev))
					if len(firstDev) > 0 {
						if _, merr := run("mount", "-t", "btrfs", "-o", "defaults,noatime,nosuid,nodev", firstDev[0], e.Mount); merr == nil {
							mountedAny = true
						}
					}
				}
			}
		}
		time.Sleep(3 * time.Second)
	}
	if mountedAny {
		logCmd("Automontaje Btrfs completado desde jeconas-panel; recargando Samba")
		_, _ = run("systemctl", "try-reload-or-restart", "smbd")
	}
}

func postUmount(r *http.Request) (any, error) {
	defer invalidateHomeCache()
	var req struct{ Mount string }
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	if !mountedVolume(req.Mount) || req.Mount == "/" {
		return nil, bad("volumen no montado")
	}
	if mock {
		mockMountVolume("", req.Mount, false)
		return H{"ok": true}, nil
	}
	_, err := run("umount", req.Mount)
	return nil, err
}

func validateCreateVolumeReq(name, level string, devices []string, confirm string) error {
	if !reVolName.MatchString(name) || reservedMount(name) {
		return bad("nombre de volumen inválido")
	}
	if confirm != name {
		return bad("escribe el nombre del volumen para confirmar")
	}
	free := map[string]bool{}
	for _, f := range freeDevices() {
		free[f["name"].(string)] = true
	}
	seen := map[string]bool{}
	for _, d := range devices {
		if seen[d] {
			return bad("dispositivo duplicado: %s", d)
		}
		seen[d] = true
		if !free[d] {
			return bad("%s no está libre", d)
		}
	}
	min := map[string]int{"single": 1, "jbod": 1, "raid0": 2, "raid1": 2, "raid5": 3, "raid6": 4, "raid10": 4}
	n, ok := min[level]
	if !ok {
		return bad("nivel RAID inválido")
	}
	if len(devices) < n {
		return bad("%s necesita al menos %d dispositivos", level, n)
	}
	if level == "single" && len(devices) != 1 {
		return bad("'single' usa exactamente un dispositivo (usa JBOD para varios discos sin RAID)")
	}
	return nil
}

func createVolumeInternal(name, level string, devices []string) ([]string, error) {
	var resolvedShort, devs []string
	for _, d := range devices {
		short := d
		if strings.HasPrefix(d, "prep:") {
			part, err := prepareDataPartition(strings.TrimPrefix(d, "prep:"))
			if err != nil {
				return nil, err
			}
			short = part
		} else if !mock && runtime.GOARCH == "arm" && reDev.MatchString(short) && strings.HasPrefix(short, "sd") && md0Exists() && !diskInArray(short, "md0") {
			part, err := prepareRN104DiskMirror(short)
			if err != nil {
				return nil, err
			}
			short = part
		}
		resolvedShort = append(resolvedShort, short)
		devs = append(devs, "/dev/"+short)
	}
	if mock {
		if err := mockCreateVolume(name, level, resolvedShort); err != nil {
			return nil, err
		}
		return []string{"mkfs.btrfs (" + level + ")", "montado en /" + name}, nil
	}
	target := devs[0]
	steps := []string{}
	label := "jeconas:" + name
	if level == "jbod" {
		metaProfile := "dup"
		if len(devs) >= 2 {
			metaProfile = "raid1"
		}
		bargs := append([]string{"-f", "-d", "single", "-m", metaProfile, "-L", label}, devs...)
		if _, err := run("mkfs.btrfs", bargs...); err != nil {
			return nil, err
		}
		steps = append(steps, "mkfs.btrfs JBOD ("+strings.Join(devs, " ")+")")
	} else {
		if level != "single" {
			target = "/dev/md/" + name
			args := append([]string{"--create", target, "--run", "--metadata=1.2", "--homehost=jeconas", "--name=" + name,
				"--level=" + strings.TrimPrefix(level, "raid"), fmt.Sprintf("--raid-devices=%d", len(devs))}, devs...)
			if _, err := run("mdadm", args...); err != nil {
				return nil, err
			}
			steps = append(steps, "mdadm --create "+target)
			if out, err := run("mdadm", "--detail", "--scan"); err == nil {
				conf := "# generado por JecoNAS\nHOMEHOST <ignore>\nMAILADDR root\n" + out
				writeSys("/etc/mdadm/mdadm.conf", conf, 0o644)
			}
		}
		if _, err := run("mkfs.btrfs", "-f", "-L", label, target); err != nil {
			return nil, err
		}
		steps = append(steps, "mkfs.btrfs "+target)
	}
	_, _ = run("udevadm", "settle")
	uuid, _ := run("blkid", "-p", "-s", "UUID", "-o", "value", target)
	uuid = strings.TrimSpace(uuid)
	if uuid == "" {
		time.Sleep(2 * time.Second)
		uuid, _ = run("blkid", "-s", "UUID", "-o", "value", target)
		uuid = strings.TrimSpace(uuid)
	}
	if uuid == "" {
		return nil, fmt.Errorf("no se pudo obtener el UUID Btrfs de %s", target)
	}
	mp := "/" + name
	os.MkdirAll(sysPath(mp), 0o755)
	if err := fstabAdd(uuid, mp); err != nil {
		return nil, err
	}
	if _, err := run("mount", mp); err != nil {
		return nil, err
	}
	steps = append(steps, "montado en "+mp)
	return steps, nil
}

func isTrimUnsupportedErr(out string, err error) bool {
	if err == nil {
		return false
	}
	low := strings.ToLower(out + " " + err.Error())
	return strings.Contains(low, "discard operation is not supported") ||
		strings.Contains(low, "operation not supported") ||
		strings.Contains(low, "not a discardable device") ||
		strings.Contains(low, "enotsup") ||
		strings.Contains(low, "eopnotsupp")
}

// postVolumeTrim ejecuta fstrim -v manualmente en un volumen montado que soporte TRIM/discard.
func postVolumeTrim(r *http.Request) (any, error) {
	rel, err := acquireStorageOp("TRIM")
	if err != nil {
		return nil, err
	}
	defer rel()
	var req struct {
		Mount string `json:"mount"`
	}
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	req.Mount = filepath.Clean(strings.TrimSpace(req.Mount))
	if req.Mount == "/" || !strings.HasPrefix(req.Mount, "/") {
		return nil, bad("punto de montaje inválido para TRIM")
	}
	var target *Volume
	for _, v := range volumes() {
		if v.Mounted && v.Mount == req.Mount && v.Mount != "/" {
			vc := v
			target = &vc
			break
		}
	}
	if target == nil {
		return nil, bad("volumen montado no encontrado: %s", req.Mount)
	}
	var out string
	if mock {
		out = fmt.Sprintf("%s: 12.4 GiB (13314398617 bytes) trimmed", req.Mount)
	} else {
		rawOut, trimErr := runCtx(5*time.Minute, "", "fstrim", "-v", "--", req.Mount)
		out = strings.TrimSpace(rawOut)
		if trimErr != nil {
			if isTrimUnsupportedErr(out, trimErr) {
				return nil, bad("TRIM/discard no soportado en %s (disco mecánico o controlador sin soporte DISCARD)", req.Mount)
			}
			return nil, fmt.Errorf("error ejecutando fstrim en %s: %w (%s)", req.Mount, trimErr, out)
		}
	}
	rec := trimStatusRecord{
		LastManualRun: time.Now().Format("2006-01-02 15:04:05"),
		LastManualOut: out,
		Mount:         req.Mount,
	}
	_ = saveJSON("trim.json", rec)
	return H{"ok": true, "mount": req.Mount, "output": out, "trim": getTrimStatus()}, nil
}

// postCreateVolume: mdadm (si >1 dispositivo) + mkfs.btrfs + fstab. Destructivo.
func postCreateVolume(r *http.Request) (any, error) {
	rel, err := acquireStorageOp("crear volumen")
	if err != nil {
		return nil, err
	}
	defer rel()
	defer invalidateHomeCache()
	var req struct {
		Name    string   `json:"name"`
		Level   string   `json:"level"`
		Devices []string `json:"devices"`
		Confirm string   `json:"confirm"`
	}
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	if err := validateCreateVolumeReq(req.Name, req.Level, req.Devices, req.Confirm); err != nil {
		return nil, err
	}
	steps, err := createVolumeInternal(req.Name, req.Level, req.Devices)
	if err != nil {
		return nil, err
	}
	return H{"ok": true, "steps": steps}, nil
}

var reBtrfsDevPath = regexp.MustCompile(`\bpath\s+(/dev/\S+)`)

func parseBtrfsShowDevices(out string) []string {
	var devs []string
	seen := map[string]bool{}
	for _, m := range reBtrfsDevPath.FindAllStringSubmatch(out, -1) {
		p := filepath.Clean(m[1])
		if strings.HasPrefix(p, "/dev/") && !seen[p] {
			seen[p] = true
			devs = append(devs, p)
		}
	}
	return devs
}

func btrfsVolumeMemberDevs(vol *Volume, allDevs []lsblkDev) []string {
	seen := map[string]bool{}
	var out []string
	addDev := func(p string) {
		p = filepath.Clean(strings.TrimSpace(p))
		if !strings.HasPrefix(p, "/dev/") {
			return
		}
		base := strings.TrimPrefix(p, "/dev/")
		if isSystemArray(base) || !reDevOrPart.MatchString(base) || seen[p] {
			return
		}
		seen[p] = true
		out = append(out, p)
	}
	if vol != nil {
		addDev(vol.Source)
		for _, p := range vol.Devices {
			addDev(p)
		}
		if vol.UUID != "" {
			if entries, err := os.ReadDir("/sys/fs/btrfs/" + vol.UUID + "/devices"); err == nil {
				for _, e := range entries {
					addDev("/dev/" + e.Name())
				}
			}
			if bOut, err := run("btrfs", "filesystem", "show", vol.UUID); err == nil {
				for _, p := range parseBtrfsShowDevices(bOut) {
					addDev(p)
				}
			}
			var walk func(ds []lsblkDev)
			walk = func(ds []lsblkDev) {
				for _, d := range ds {
					if d.UUID == vol.UUID {
						addDev("/dev/" + d.Name)
					}
					walk(d.Children)
				}
			}
			walk(allDevs)
		}
	}
	return out
}

func wipeBtrfsDeviceAndSuperblock(devPath string, wipeBtrfsMagic bool) {
	_, _ = run("wipefs", "-a", devPath)
	if wipeBtrfsMagic {
		// Borrar el superbloque primario Btrfs en offset 64 KiB por si wipefs deja trazas tras expandir
		_, _ = run("dd", "if=/dev/zero", "of="+devPath, "bs=4096", "seek=16", "count=1", "conv=notrunc,fsync")
		_, _ = run("wipefs", "-a", devPath)
	}
}

// postDeleteVolume: desmonta y borra un volumen Btrfs (incluidos JBOD y Single)
func postDeleteVolume(r *http.Request) (any, error) {
	rel, err := acquireStorageOp("eliminar volumen")
	if err != nil {
		return nil, err
	}
	defer rel()
	defer invalidateHomeCache()
	var req struct {
		UUID    string `json:"uuid"`
		Label   string `json:"label"`
		Confirm string `json:"confirm"`
	}
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	allDevs := lsblk()
	var vol *Volume
	for _, v := range volumesFrom(allDevs) {
		if (req.UUID != "" && v.UUID == req.UUID) || (req.Label != "" && v.Label == req.Label) {
			vc := v
			vol = &vc
			break
		}
	}
	if vol == nil {
		return nil, bad("volumen no encontrado")
	}
	if vol.Mount == "/" {
		return nil, bad("no se puede eliminar el volumen raíz")
	}
	expected := strings.TrimPrefix(vol.Mount, "/")
	if expected == "" {
		expected = vol.Dev
	}
	if req.Confirm != expected && req.Confirm != vol.Dev && req.Confirm != vol.Label {
		return nil, bad("escribe '%s' para confirmar el borrado del volumen", expected)
	}
	if mock {
		mockDeleteVolume(vol.UUID)
		return H{"ok": true}, nil
	}
	// Recoger TODOS los dispositivos miembro antes de desmontar (incluye discos añadidos con btrfs device add)
	memberDevs := btrfsVolumeMemberDevs(vol, allDevs)
	if vol.Mounted {
		if _, err := run("umount", vol.Mount); err != nil {
			return nil, fmt.Errorf("no se pudo desmontar %s: %w", vol.Mount, err)
		}
	}
	fstabRemove(vol.UUID, vol.Mount)
	if vol.Mount != "" {
		pruneOrphanedSharesForMount(vol.Mount)
	}
	for _, devPath := range memberDevs {
		wipeBtrfsDeviceAndSuperblock(devPath, vol.IsBtrfs)
	}
	_, _ = run("udevadm", "settle", "--timeout=5")
	return H{"ok": true}, nil
}

// postDeleteArray: desmonta volumen asociado, para mdadm, limpia superbloques y fstab.
func postDeleteArray(r *http.Request) (any, error) {
	rel, err := acquireStorageOp("eliminar array")
	if err != nil {
		return nil, err
	}
	defer rel()
	defer invalidateHomeCache()
	var req struct {
		Name    string `json:"name"`
		Confirm string `json:"confirm"`
	}
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	if !reMdName.MatchString(req.Name) {
		return nil, bad("nombre de array inválido")
	}
	if isSystemArray(req.Name) {
		return nil, bad("no se puede eliminar el array del sistema (%s)", req.Name)
	}
	if req.Confirm != req.Name {
		return nil, bad("escribe '%s' para confirmar el borrado", req.Name)
	}
	var target *MdArray
	for _, a := range parseMdstat() {
		if a.Name == req.Name {
			aCopy := a
			target = &aCopy
			break
		}
	}
	if target == nil {
		return nil, bad("array no encontrado: %s", req.Name)
	}
	if mock {
		mockDeleteArray(req.Name)
		return H{"ok": true}, nil
	}
	// Desmontar cualquier volumen asociado al array
	for _, v := range volumes() {
		if v.Dev == req.Name {
			if v.Mounted {
				if _, err := run("umount", v.Mount); err != nil {
					return nil, fmt.Errorf("no se pudo desmontar %s: %w", v.Mount, err)
				}
			}
			fstabRemove(v.UUID, v.Mount)
			if v.Mount != "" {
				pruneOrphanedSharesForMount(v.Mount)
			}
		}
	}
	if _, err := run("mdadm", "--stop", "/dev/"+req.Name); err != nil {
		return nil, err
	}
	for _, d := range target.Devices {
		_, _ = run("mdadm", "--zero-superblock", "/dev/"+d.Name)
		_, _ = run("wipefs", "-a", "/dev/"+d.Name)
	}
	if out, err := run("mdadm", "--detail", "--scan"); err == nil {
		conf := "# generado por JecoNAS\nHOMEHOST <ignore>\nMAILADDR root\n" + out
		_ = writeSys("/etc/mdadm/mdadm.conf", conf, 0o644)
	}
	return H{"ok": true}, nil
}

// postArrayMember: fail / remove / add / check / repair en un array RAID
func postArrayMember(r *http.Request) (any, error) {
	defer invalidateHomeCache()
	var req struct {
		Array  string `json:"array"`
		Device string `json:"device"`
		Action string `json:"action"` // fail | remove | add | check | repair
	}
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	if !reMdName.MatchString(req.Array) {
		return nil, bad("array inválido")
	}
	switch req.Action {
	case "check", "repair":
		if mock {
			mockArrayAction(req.Array, "", req.Action)
			return H{"ok": true}, nil
		}
		err := os.WriteFile("/sys/block/"+req.Array+"/md/sync_action", []byte(req.Action+"\n"), 0o644)
		return H{"ok": err == nil}, err
	case "fail", "remove", "add":
		rel, err := acquireStorageOp("miembro RAID")
		if err != nil {
			return nil, err
		}
		defer rel()
		if !reDevOrPart.MatchString(req.Device) {
			return nil, bad("dispositivo inválido")
		}
		if (req.Action == "fail" || req.Action == "remove") && isSystemArray(req.Array) {
			return nil, bad("no se permite retirar o marcar fallido miembros del array de sistema %s", req.Array)
		}
		if mock {
			return H{"ok": true}, mockArrayAction(req.Array, req.Device, req.Action)
		}
		devTarget := req.Device
		if req.Action == "add" && runtime.GOARCH == "arm" && reDev.MatchString(devTarget) && strings.HasPrefix(devTarget, "sd") && md0Exists() && !diskInArray(devTarget, "md0") {
			part, err := prepareRN104DiskMirror(devTarget)
			if err != nil {
				return nil, err
			}
			devTarget = part
		}
		flag := "--" + req.Action
		_, err = run("mdadm", "/dev/"+req.Array, flag, "/dev/"+devTarget)
		return H{"ok": err == nil}, err
	default:
		return nil, bad("acción inválida")
	}
}

func postArrayGrow(r *http.Request) (any, error) {
	rel, err := acquireStorageOp("expandir/migrar array")
	if err != nil {
		return nil, err
	}
	defer rel()
	defer invalidateHomeCache()
	var req struct {
		Array       string `json:"array"`
		Action      string `json:"action"`      // migrate | expand
		TargetLevel string `json:"targetLevel"` // raid1 | raid5 | raid6
		Device      string `json:"device"`
		Confirm     string `json:"confirm"`
	}
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	if !reMdName.MatchString(req.Array) {
		return nil, bad("array inválido")
	}
	if isSystemArray(req.Array) {
		return nil, bad("no se permite migrar o redimensionar el array de sistema %s", req.Array)
	}
	if req.Confirm != req.Array {
		return nil, bad("escribe '%s' para confirmar la operación sobre %s", req.Array, req.Array)
	}
	var targetArr *MdArray
	for _, a := range parseMdstat() {
		if a.Name == req.Array {
			ac := a
			targetArr = &ac
			break
		}
	}
	if targetArr == nil {
		return nil, bad("array no encontrado: %s", req.Array)
	}
	for _, d := range targetArr.Devices {
		if d.Faulty {
			return nil, bad("el array %s tiene un disco fallido (%s); repáralo antes de expandir o migrar", req.Array, d.Name)
		}
	}
	if targetArr.Action != "" {
		return nil, bad("el array %s ya está ejecutando una tarea (%s)", req.Array, targetArr.Action)
	}

	switch req.Action {
	case "expand":
		if mock {
			return H{"ok": true, "steps": mockArrayGrow(req.Array, "expand", "", "")}, nil
		}
		if _, err := runCtx(5*time.Minute, "", "mdadm", "--grow", "/dev/"+req.Array, "--size=max"); err != nil {
			return nil, fmt.Errorf("error expandiendo tamaño de /dev/%s: %w", req.Array, err)
		}
		steps := []string{"mdadm --grow /dev/" + req.Array + " --size=max"}
		for _, v := range volumes() {
			if v.Mounted && (v.Dev == req.Array || v.Source == "/dev/"+req.Array) {
				if v.IsBtrfs {
					if _, err := runCtx(5*time.Minute, "", "btrfs", "filesystem", "resize", "max", v.Mount); err != nil {
						return nil, fmt.Errorf("array expandido pero falló resize Btrfs en %s: %w", v.Mount, err)
					}
					steps = append(steps, "btrfs filesystem resize max "+v.Mount)
				} else if v.Fstype == "ext4" || v.Fstype == "ext3" || v.Fstype == "ext2" {
					if _, err := runCtx(5*time.Minute, "", "resize2fs", "/dev/"+req.Array); err != nil {
						return nil, fmt.Errorf("array expandido pero falló resize2fs en /dev/%s: %w", req.Array, err)
					}
					steps = append(steps, "resize2fs /dev/"+req.Array)
				}
			}
		}
		return H{"ok": true, "steps": steps}, nil

	case "migrate":
		cur := strings.ToLower(targetArr.Level)
		tgt := strings.ToLower(strings.TrimSpace(req.TargetLevel))
		if tgt == "" {
			tgt = cur
		}
		validTrans := (cur == "raid1" && (tgt == "raid1" || tgt == "raid5")) ||
			(cur == "raid5" && (tgt == "raid5" || tgt == "raid6"))
		if !validTrans {
			return nil, bad("transición RAID no soportada (%s -> %s); permitidas: raid1->raid1/raid5, raid5->raid5/raid6", cur, tgt)
		}
		if req.Device != "" {
			free := map[string]bool{}
			for _, f := range freeDevices() {
				free[f["name"].(string)] = true
			}
			if !free[req.Device] {
				return nil, bad("el disco %s no está libre", req.Device)
			}
		}
		activeCnt := 0
		for _, d := range targetArr.Devices {
			if !d.Faulty && !d.Spare {
				activeCnt++
			}
		}
		totalAfter := len(targetArr.Devices)
		if req.Device != "" {
			totalAfter++
		}
		minNeed := map[string]int{"raid1": 2, "raid5": 3, "raid6": 4}[tgt]
		if totalAfter < minNeed {
			return nil, bad("%s requiere al menos %d discos", strings.ToUpper(tgt), minNeed)
		}
		if tgt == cur && req.Device == "" && totalAfter <= activeCnt {
			return nil, bad("selecciona un disco libre para expandir el array %s", req.Array)
		}
		if mock {
			return H{"ok": true, "steps": mockArrayGrow(req.Array, "migrate", tgt, req.Device)}, nil
		}
		steps := []string{}
		if req.Device != "" {
			short, err := prepareFreeDeviceForData(req.Device)
			if err != nil {
				return nil, err
			}
			_, _ = run("wipefs", "-a", "/dev/"+short)
			if _, err := run("mdadm", "/dev/"+req.Array, "--add", "/dev/"+short); err != nil {
				return nil, fmt.Errorf("error añadiendo /dev/%s a /dev/%s: %w", short, req.Array, err)
			}
			steps = append(steps, "mdadm --add /dev/"+short)
		}
		growArgs := []string{"--grow", "/dev/" + req.Array}
		if tgt != cur {
			growArgs = append(growArgs, "--level="+strings.TrimPrefix(tgt, "raid"))
		}
		growArgs = append(growArgs, fmt.Sprintf("--raid-devices=%d", totalAfter))
		if tgt != cur || tgt == "raid5" || tgt == "raid6" {
			bak := filepath.Join(dataDir, "md-grow-"+req.Array+".bak")
			_ = os.Remove(bak)
			growArgs = append(growArgs, "--backup-file="+bak)
		}
		if _, err := runCtx(2*time.Minute, "", "mdadm", growArgs...); err != nil {
			return nil, fmt.Errorf("error iniciando mdadm --grow en /dev/%s: %w", req.Array, err)
		}
		steps = append(steps, fmt.Sprintf("mdadm --grow -> %s (%d discos)", strings.ToUpper(tgt), totalAfter))
		if out, err := run("mdadm", "--detail", "--scan"); err == nil {
			conf := "# generado por JecoNAS\nHOMEHOST <ignore>\nMAILADDR root\n" + out
			_ = writeSys("/etc/mdadm/mdadm.conf", conf, 0o644)
		}
		return H{"ok": true, "steps": steps}, nil
	default:
		return nil, bad("acción inválida (usa 'migrate' o 'expand')")
	}
}

func prepareFreeDeviceForData(d string) (string, error) {
	if strings.HasPrefix(d, "prep:") {
		return prepareDataPartition(strings.TrimPrefix(d, "prep:"))
	}
	if !mock && runtime.GOARCH == "arm" && reDev.MatchString(d) && strings.HasPrefix(d, "sd") && md0Exists() && !diskInArray(d, "md0") {
		return prepareRN104DiskMirror(d)
	}
	if !reDevOrPart.MatchString(d) {
		return "", bad("dispositivo inválido: %s", d)
	}
	return d, nil
}

// postVolumeAddDisk añade un disco libre a un volumen Btrfs montado (ampliando JBOD/Single y replicando SO en RN104).
func postVolumeAddDisk(r *http.Request) (any, error) {
	rel, err := acquireStorageOp("añadir unidad a volumen")
	if err != nil {
		return nil, err
	}
	defer rel()
	defer invalidateHomeCache()
	var req struct {
		Mount   string `json:"mount"`
		Device  string `json:"device"`
		Profile string `json:"profile"` // none | meta-raid1 | full-raid1
		Confirm string `json:"confirm"`
	}
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	if req.Profile == "" {
		req.Profile = "none"
	}
	if req.Profile != "none" && req.Profile != "meta-raid1" && req.Profile != "full-raid1" {
		return nil, bad("perfil de balance inválido")
	}
	var targetVol *Volume
	for _, v := range volumes() {
		if v.Mounted && v.IsBtrfs && v.Mount == req.Mount && v.Mount != "/" {
			vc := v
			targetVol = &vc
			break
		}
	}
	if targetVol == nil {
		return nil, bad("volumen Btrfs montado no encontrado: %s", req.Mount)
	}
	free := map[string]bool{}
	for _, f := range freeDevices() {
		free[f["name"].(string)] = true
	}
	if !free[req.Device] {
		return nil, bad("el dispositivo '%s' no está libre", req.Device)
	}
	if req.Confirm != req.Device {
		return nil, bad("escribe '%s' para confirmar añadir el disco a %s", req.Device, req.Mount)
	}
	if mock {
		steps := mockVolumeAddDisk(req.Mount, req.Device, req.Profile)
		return H{"ok": true, "steps": steps}, nil
	}
	short, err := prepareFreeDeviceForData(req.Device)
	if err != nil {
		return nil, err
	}
	_, _ = run("wipefs", "-a", "/dev/"+short)
	if _, err := run("btrfs", "device", "add", "-f", "/dev/"+short, req.Mount); err != nil {
		return nil, fmt.Errorf("error ejecutando btrfs device add /dev/%s %s: %w", short, req.Mount, err)
	}
	_, _ = run("udevadm", "settle")
	steps := []string{"btrfs device add /dev/" + short + " " + req.Mount}
	if req.Profile == "meta-raid1" || req.Profile == "full-raid1" {
		mp := req.Mount
		prof := req.Profile
		go func() {
			op := "/api/storage/volume/add-disk"
			setTaskProgress(op, 15, "Rebalanceando Btrfs ("+prof+") en "+mp)
			defer clearTaskProgress(op)
			if prof == "full-raid1" {
				_, _ = runCtx(12*time.Hour, "", "btrfs", "balance", "start", "-dconvert=raid1", "-mconvert=raid1", mp)
			} else {
				_, _ = runCtx(6*time.Hour, "", "btrfs", "balance", "start", "-mconvert=raid1", mp)
			}
		}()
		steps = append(steps, "balance en segundo plano ("+req.Profile+")")
	}
	return H{"ok": true, "steps": steps}, nil
}

// postDiskWipe: limpia firmas de sistema de archivos y superbloque RAID de un disco libre
func postDiskWipe(r *http.Request) (any, error) {
	rel, err := acquireStorageOp("limpiar unidad")
	if err != nil {
		return nil, err
	}
	defer rel()
	defer invalidateHomeCache()
	var req struct {
		Dev     string `json:"dev"`
		Confirm string `json:"confirm"`
	}
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	if !reDevOrPart.MatchString(req.Dev) {
		return nil, bad("dispositivo inválido")
	}
	baseDev := baseBlockName(req.Dev)
	if isSystemDisk(req.Dev) || isSystemDisk(baseDev) {
		return nil, bad("%s es un dispositivo del sistema y está protegido contra borrado", req.Dev)
	}
	if req.Confirm != req.Dev {
		return nil, bad("escribe '%s' para confirmar el borrado de %s", req.Dev, req.Dev)
	}
	for _, a := range parseMdstat() {
		for _, m := range a.Devices {
			if m.Name == req.Dev || (reDev.MatchString(req.Dev) && strings.HasPrefix(m.Name, req.Dev)) {
				return nil, bad("%s pertenece al array %s; elimínalo o retíralo antes", req.Dev, a.Name)
			}
		}
	}
	mountedUUIDs := map[string]string{}
	for _, v := range volumes() {
		if v.Mounted {
			if v.UUID != "" {
				mountedUUIDs[v.UUID] = v.Mount
			}
			if v.Dev == req.Dev || strings.HasPrefix(v.Dev, req.Dev) {
				return nil, bad("%s está montado en %s; desmóntalo antes de limpiar", req.Dev, v.Mount)
			}
		}
	}
	if !mock {
		var checkBusy func(d lsblkDev) error
		checkBusy = func(d lsblkDev) error {
			if d.Type == "part" && isSystemBootParttype(d.Parttype) {
				return bad("%s es una partición de arranque protegida contra borrado", d.Name)
			}
			if d.Mountpoint != "" {
				return bad("%s está montado en %s; desmóntalo antes de limpiar", d.Name, d.Mountpoint)
			}
			if d.UUID != "" {
				if mp, ok := mountedUUIDs[d.UUID]; ok {
					return bad("%s forma parte del volumen Btrfs montado en %s; desmóntalo antes de limpiar", d.Name, mp)
				}
			}
			for _, ch := range d.Children {
				if err := checkBusy(ch); err != nil {
					return err
				}
			}
			return nil
		}
		var findAndCheck func(ds []lsblkDev) error
		findAndCheck = func(ds []lsblkDev) error {
			for _, d := range ds {
				if d.Name == req.Dev {
					if err := checkBusy(d); err != nil {
						return err
					}
				} else if err := findAndCheck(d.Children); err != nil {
					return err
				}
			}
			return nil
		}
		if err := findAndCheck(lsblk()); err != nil {
			return nil, err
		}
	}
	if mock {
		mockWipeDisk(req.Dev)
		return H{"ok": true}, nil
	}
	_, _ = run("mdadm", "--zero-superblock", "/dev/"+req.Dev)
	_, err = run("wipefs", "-a", "/dev/"+req.Dev)
	return H{"ok": err == nil}, err
}

// postDiskSpindown: configura reposo de discos mecánicos (HDD) con hdparm -S, excluyendo SSD.
func postDiskSpindown(r *http.Request) (any, error) {
	var req struct {
		Dev   string `json:"dev"`   // sdX o "all"
		Value int    `json:"value"` // 0=desactivado, 60=5m, 120=10m, 180=15m, 241=30m, 242=1h
	}
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	if req.Value < 0 || req.Value > 255 {
		return nil, bad("valor hdparm -S fuera de rango (0-255)")
	}
	sp := loadSpindownMap()
	allDisks := disks()
	isRota := map[string]bool{}
	for _, d := range allDisks {
		isRota[d.Name] = d.Rota
	}
	targets := []string{}
	skippedSSD := 0
	if req.Dev == "all" {
		for _, d := range allDisks {
			if !d.Rota {
				delete(sp, d.Name)
				skippedSSD++
				continue
			}
			targets = append(targets, d.Name)
		}
	} else {
		if !reDev.MatchString(req.Dev) {
			return nil, bad("dispositivo inválido")
		}
		if rota, known := isRota[req.Dev]; known && !rota {
			return nil, bad("/dev/%s es un SSD y no utiliza reposo mecánico hdparm", req.Dev)
		}
		targets = []string{req.Dev}
	}
	var errs []string
	for _, dev := range targets {
		sp[dev] = req.Value
		if !mock {
			if err := applyHdparmStandby(dev, req.Value); err != nil {
				errs = append(errs, fmt.Sprintf("/dev/%s: %v", dev, err))
			}
		}
	}
	if len(targets) > 0 && len(errs) == len(targets) {
		return nil, bad("hdparm falló al aplicar reposo: %s", strings.Join(errs, "; "))
	}
	_ = saveJSON("spindown.json", sp)
	res := H{"ok": true, "spindown": sp, "skippedSSD": skippedSSD}
	if len(errs) > 0 {
		res["warnings"] = errs
	}
	return res, nil
}

// ---------------------------------------------------------------- Snapshots Btrfs

type Snapshot struct {
	Mount   string `json:"mount"`
	Name    string `json:"name"`
	Path    string `json:"path"`
	Created string `json:"created"`
}

func listAllSnapshots() []Snapshot {
	if mock {
		return mockSnapshotsList()
	}
	return listAllSnapshotsFor(volumes())
}

func listAllSnapshotsFor(vols []Volume) []Snapshot {
	if mock {
		return mockSnapshotsList()
	}
	var out []Snapshot
	for _, v := range vols {
		if !v.Mounted || !v.IsBtrfs || v.Mount == "/" {
			continue
		}
		snapDir := filepath.Join(v.Mount, ".snapshots")
		entries, err := os.ReadDir(snapDir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if !e.IsDir() || !reSnapName.MatchString(e.Name()) {
				continue
			}
			info, _ := e.Info()
			created := ""
			if info != nil {
				created = info.ModTime().Format("2006-01-02 15:04")
			}
			out = append(out, Snapshot{Mount: v.Mount, Name: e.Name(), Path: filepath.Join(snapDir, e.Name()), Created: created})
		}
	}
	return out
}

func getSnapshots(r *http.Request) (any, error) {
	return H{"snapshots": listAllSnapshots()}, nil
}

var (
	reSnapName  = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,47}$`)
	reSafeMount = regexp.MustCompile(`^/[a-zA-Z0-9._/-]{1,128}$`)
)

func postSnapshot(r *http.Request) (any, error) {
	var req struct {
		Action   string `json:"action"` // create | delete
		Mount    string `json:"mount"`
		Name     string `json:"name"`
		ReadOnly bool   `json:"readOnly"`
	}
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	if !mountedBtrfsVolume(req.Mount) || req.Mount == "/" || !reSafeMount.MatchString(req.Mount) {
		return nil, bad("volumen Btrfs no montado: %s", req.Mount)
	}
	if req.Name == "" && req.Action == "create" {
		req.Name = "snap-" + time.Now().Format("20060102-150405")
	}
	if !reSnapName.MatchString(req.Name) || req.Name == "." || req.Name == ".." {
		return nil, bad("nombre de snapshot inválido")
	}
	snapDir := filepath.Join(req.Mount, ".snapshots")
	dest := filepath.Join(snapDir, req.Name)
	if filepath.Dir(dest) != snapDir {
		return nil, bad("ruta de snapshot inválida")
	}
	if mock {
		return H{"ok": true}, mockSnapshotAction(req.Action, req.Mount, req.Name)
	}
	switch req.Action {
	case "create":
		if err := os.MkdirAll(snapDir, 0o750); err != nil {
			return nil, err
		}
		_ = os.Chmod(snapDir, 0o750)
		args := []string{"subvolume", "snapshot"}
		if req.ReadOnly {
			args = append(args, "-r")
		}
		args = append(args, req.Mount, dest)
		_, err := run("btrfs", args...)
		return H{"ok": err == nil, "name": req.Name}, err
	case "delete":
		_, err := run("btrfs", "subvolume", "delete", dest)
		return H{"ok": err == nil}, err
	default:
		return nil, bad("acción inválida")
	}
}

type SnapSchedule struct {
	Enabled   bool   `json:"enabled"`
	Mount     string `json:"mount"`
	Frequency string `json:"frequency"` // hourly | daily | weekly | monthly
	Keep      int    `json:"keep"`      // max snapshots auto-* a conservar
}

func loadSnapSchedule() SnapSchedule {
	var s SnapSchedule
	if err := loadJSON("snap_schedule.json", &s); err != nil {
		s = SnapSchedule{Enabled: false, Mount: "/data", Frequency: "daily", Keep: 7}
	}
	if s.Keep < 1 {
		s.Keep = 7
	}
	if s.Frequency == "" {
		s.Frequency = "daily"
	}
	return s
}

func postSnapshotSchedule(r *http.Request) (any, error) {
	var req SnapSchedule
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	calMap := map[string]string{
		"hourly":  "hourly",
		"daily":   "*-*-* 03:00:00",
		"weekly":  "Sun *-*-* 03:00:00",
		"monthly": "*-*-01 03:00:00",
	}
	cal, ok := calMap[req.Frequency]
	if !ok {
		return nil, bad("periodicidad inválida (hourly, daily, weekly, monthly)")
	}
	if req.Keep < 1 || req.Keep > 365 {
		return nil, bad("retención fuera de rango (1-365)")
	}
	if req.Mount != "" && (!reSafeMount.MatchString(req.Mount) || strings.Contains(req.Mount, "..") || req.Mount == "/") {
		return nil, bad("punto de montaje inválido")
	}
	if req.Enabled && (!mountedBtrfsVolume(req.Mount) || req.Mount == "/") {
		return nil, bad("selecciona un volumen Btrfs montado")
	}
	if err := saveJSON("snap_schedule.json", req); err != nil {
		return nil, err
	}
	if !req.Enabled {
		if !mock {
			_, _ = run("systemctl", "disable", "--now", "jeconas-snapshots.timer")
		}
		return H{"ok": true, "schedule": req}, nil
	}

	script := fmt.Sprintf(`#!/bin/bash
set -euo pipefail
MOUNT=%q
FREQ=%q
KEEP=%d
DIR="$MOUNT/.snapshots"
mkdir -p -m 0750 "$DIR"
NAME="auto-${FREQ}-$(date +%%Y%%m%%d-%%H%%M%%S)"
btrfs subvolume snapshot -r "$MOUNT" "$DIR/$NAME"
# Podar snapshots automaticos antiguos
mapfile -t SNAPS < <(ls -1dt "$DIR"/auto-* 2>/dev/null || true)
if [ "${#SNAPS[@]}" -gt "$KEEP" ]; then
  for old in "${SNAPS[@]:$KEEP}"; do
    btrfs subvolume delete "$old" || true
  done
fi
`, req.Mount, req.Frequency, req.Keep)
	_ = writeSys("/usr/local/sbin/jeconas-snap-run.sh", script, 0o755)

	svc := `[Unit]
Description=JecoNAS Btrfs Automatic Snapshot

[Service]
Type=oneshot
ExecStart=/usr/local/sbin/jeconas-snap-run.sh
`
	tmr := fmt.Sprintf(`[Unit]
Description=JecoNAS Btrfs Snapshot Timer (%s)

[Timer]
OnCalendar=%s
Persistent=true

[Install]
WantedBy=timers.target
`, req.Frequency, cal)

	_ = writeSys("/etc/systemd/system/jeconas-snapshots.service", svc, 0o644)
	_ = writeSys("/etc/systemd/system/jeconas-snapshots.timer", tmr, 0o644)

	if !mock {
		_, _ = run("systemctl", "daemon-reload")
		if req.Enabled {
			_, err := run("systemctl", "enable", "--now", "jeconas-snapshots.timer")
			if err != nil {
				return nil, err
			}
		} else {
			_, _ = run("systemctl", "disable", "--now", "jeconas-snapshots.timer")
		}
	}
	return H{"ok": true, "schedule": req}, nil
}

var validDataMountFS = map[string]bool{
	"btrfs":   true,
	"ext4":    true,
	"ext3":    true,
	"ext2":    true,
	"xfs":     true,
	"f2fs":    true,
	"ntfs":    true,
	"ntfs3":   true,
	"fuseblk": true,
	"exfat":   true,
	"vfat":    true,
}

func unescapeProcMountPath(s string) string {
	r := strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`)
	return r.Replace(s)
}

func parseMountsFromProcWithMode(procMounts string, allowRO bool) []string {
	seen := map[string]bool{}
	var out []string
	for _, line := range strings.Split(procMounts, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 3 {
			continue
		}
		src := fields[0]
		mp := filepath.Clean(unescapeProcMountPath(fields[1]))
		fstype := strings.ToLower(fields[2])
		if !strings.HasPrefix(src, "/dev/") || !validDataMountFS[fstype] || hasControlOrNewline(mp) {
			continue
		}
		if !allowRO && len(fields) >= 4 {
			isRO := false
			for _, opt := range strings.Split(fields[3], ",") {
				if opt == "ro" {
					isRO = true
					break
				}
			}
			if isRO {
				continue
			}
		}
		if mp == "/" || mp == "/boot" || strings.HasPrefix(mp, "/boot/") ||
			mp == "/mnt/usb-backup" || mp == "/mnt/usb-backup-job" ||
			isForbiddenSystemPrefix(mp) {
			continue
		}
		if !seen[mp] {
			seen[mp] = true
			out = append(out, mp)
		}
	}
	sort.Strings(out)
	return out
}

func parseDataMountsFromProc(procMounts string) []string {
	return parseMountsFromProcWithMode(procMounts, false)
}

func parseReadableDataMountsFromProc(procMounts string) []string {
	return parseMountsFromProcWithMode(procMounts, true)
}

func dataMountsFromMode(allowRO bool) []string {
	if mock {
		var out []string
		for _, v := range volumes() {
			if v.Mounted && (allowRO || !v.ReadOnly) && v.Mount != "/" && v.Mount != "/mnt/usb-backup" && v.Mount != "/mnt/usb-backup-job" {
				out = append(out, v.Mount)
			}
		}
		sort.Strings(out)
		return out
	}
	b, err := os.ReadFile("/proc/mounts")
	if err != nil {
		return nil
	}
	return parseMountsFromProcWithMode(string(b), allowRO)
}

func dataMounts() []string         { return dataMountsFromMode(false) }
func readableDataMounts() []string { return dataMountsFromMode(true) }
