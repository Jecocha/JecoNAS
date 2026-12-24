package main

import (
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ---------------------------------------------------------------- CPU / RAM / RED / DISCOS

type netSeries struct {
	Rx []float64
	Tx []float64
}

type diskSeries struct {
	Read      []float64
	Write     []float64
	ReadIOPS  []float64
	WriteIOPS []float64
}

var reMdDisk = regexp.MustCompile(`^md[0-9]+$`)

var cpuStat = struct {
	sync.Mutex
	pct           float64
	hist          []float64
	ramHist       []float64
	swapHist      []float64
	netRxHist     []float64
	netTxHist     []float64
	diskReadHist  []float64
	diskWriteHist []float64
	cpuTempHist   []float64
	diskTempHist  []float64
	netMap        map[string]*netSeries
	diskMap       map[string]*diskSeries
}{
	hist:          []float64{0},
	ramHist:       []float64{0},
	swapHist:      []float64{0},
	netRxHist:     []float64{0},
	netTxHist:     []float64{0},
	diskReadHist:  []float64{0},
	diskWriteHist: []float64{0},
	cpuTempHist:   []float64{0},
	diskTempHist:  []float64{0},
	netMap:        map[string]*netSeries{"all": {Rx: []float64{0}, Tx: []float64{0}}},
	diskMap:       map[string]*diskSeries{"all": {Read: []float64{0}, Write: []float64{0}, ReadIOPS: []float64{0}, WriteIOPS: []float64{0}}},
}

func readNetByIface() map[string][2]uint64 {
	m := map[string][2]uint64{}
	b, err := os.ReadFile("/proc/net/dev")
	if err != nil {
		return m
	}
	lines := strings.Split(string(b), "\n")
	if len(lines) <= 2 {
		return m
	}
	for _, line := range lines[2:] {
		p := strings.SplitN(line, ":", 2)
		if len(p) != 2 {
			continue
		}
		ifn := strings.TrimSpace(p[0])
		if ifn == "lo" || strings.HasPrefix(ifn, "docker") || strings.HasPrefix(ifn, "veth") {
			continue
		}
		f := strings.Fields(p[1])
		if len(f) >= 9 {
			r, _ := strconv.ParseUint(f[0], 10, 64)
			t, _ := strconv.ParseUint(f[8], 10, 64)
			m[ifn] = [2]uint64{r, t}
		}
	}
	var lanRx, lanTx uint64
	if rc := loadRouterConf(); rc.Enabled && rc.LanIface != "" {
		if lv, ok := m[rc.LanIface]; ok {
			lanRx, lanTx = lv[0], lv[1]
		}
	} else if b0, ok := m["bond0"]; ok {
		lanRx, lanTx = b0[0], b0[1]
	} else if br0, ok := m["br0"]; ok {
		lanRx, lanTx = br0[0], br0[1]
	} else {
		for ifn, v := range m {
			if strings.HasPrefix(ifn, "wg") || strings.HasPrefix(ifn, "ppp") {
				continue
			}
			lanRx += v[0]
			lanTx += v[1]
		}
	}
	m["all"] = [2]uint64{lanRx, lanTx}
	return m
}

func readDiskByDev() map[string][4]uint64 {
	m := map[string][4]uint64{}
	b, err := os.ReadFile("/proc/diskstats")
	if err != nil {
		return m
	}
	var allRIO, allWIO, allRd, allWr uint64
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Fields(line)
		if len(f) < 10 {
			continue
		}
		dev := f[2]
		isPhys := reDev.MatchString(dev)
		isMd := reMdDisk.MatchString(dev)
		if !isPhys && !isMd {
			continue
		}
		rio, _ := strconv.ParseUint(f[3], 10, 64)
		r, _ := strconv.ParseUint(f[5], 10, 64)
		wio, _ := strconv.ParseUint(f[7], 10, 64)
		w, _ := strconv.ParseUint(f[9], 10, 64)
		m[dev] = [4]uint64{rio, wio, r, w}
		if isPhys {
			allRIO += rio
			allWIO += wio
			allRd += r
			allWr += w
		}
	}
	m["all"] = [4]uint64{allRIO, allWIO, allRd, allWr}
	return m
}

func appendRing(s []float64, v float64, max int) []float64 {
	s = append(s, v)
	if len(s) > max {
		return s[len(s)-max:]
	}
	return s
}

func readCPUTimes() (idle, total uint64) {
	b, err := os.ReadFile("/proc/stat")
	if err != nil {
		return
	}
	line := strings.SplitN(string(b), "\n", 2)[0]
	f := strings.Fields(line)
	if len(f) < 2 {
		return
	}
	for i, v := range f[1:] {
		n, _ := strconv.ParseUint(v, 10, 64)
		total += n
		if i == 3 || i == 4 { // idle + iowait
			idle += n
		}
	}
	return
}

func cpuSampler() {
	pi, pt := readCPUTimes()
	pNet := readNetByIface()
	pDisk := readDiskByDev()
	step := 0
	var lastCPUTemp, lastDiskTemp float64
	var sumCPU, sumRAM, sumSwap, sumNetRx, sumNetTx, sumDiskRd, sumDiskWr float64
	nTicks := 0
	for {
		time.Sleep(2 * time.Second)
		step++
		i, t := readCPUTimes()
		curNet := readNetByIface()
		curDisk := readDiskByDev()

		var pct float64
		if t > pt && i >= pi {
			pct = 100 * (1 - float64(i-pi)/float64(t-pt))
			if pct < 0 {
				pct = 0
			} else if pct > 100 {
				pct = 100
			}
		}
		mem := memInfo()
		var ramPct, swapPct float64
		if mem["MemTotal"] > 0 && mem["MemTotal"] >= mem["MemAvailable"] {
			used := mem["MemTotal"] - mem["MemAvailable"]
			ramPct = float64(used) / float64(mem["MemTotal"]) * 100.0
		}
		if mem["SwapTotal"] > 0 && mem["SwapTotal"] >= mem["SwapFree"] {
			swUsed := mem["SwapTotal"] - mem["SwapFree"]
			swapPct = float64(swUsed) / float64(mem["SwapTotal"]) * 100.0
		}

		netKBs := map[string][2]float64{}
		for k, v := range curNet {
			var rxK, txK float64
			if pv, ok := pNet[k]; ok {
				if v[0] >= pv[0] {
					rxK = float64(v[0]-pv[0]) / 1024.0 / 2.0
				}
				if v[1] >= pv[1] {
					txK = float64(v[1]-pv[1]) / 1024.0 / 2.0
				}
			}
			netKBs[k] = [2]float64{rxK, txK}
		}

		diskStats := map[string][4]float64{}
		for k, v := range curDisk {
			var rdIOPS, wrIOPS, rdK, wrK float64
			if pv, ok := pDisk[k]; ok {
				if v[0] >= pv[0] {
					rdIOPS = float64(v[0]-pv[0]) / 2.0
				}
				if v[1] >= pv[1] {
					wrIOPS = float64(v[1]-pv[1]) / 2.0
				}
				if v[2] >= pv[2] {
					rdK = float64(v[2]-pv[2]) * 512.0 / 1024.0 / 2.0
				}
				if v[3] >= pv[3] {
					wrK = float64(v[3]-pv[3]) * 512.0 / 1024.0 / 2.0
				}
			}
			diskStats[k] = [4]float64{rdK, wrK, rdIOPS, wrIOPS}
		}

		if mock {
			phase := float64(step % 12)
			pct = 4 + 9*float64(time.Now().Unix()%7)/7 + pct*0.1
			ramPct = 27.5 + float64(step%5)*0.6
			swapPct = 0.4 + float64(step%3)*0.15
			netKBs = map[string][2]float64{
				"all":  {420 + phase*85, 160 + float64((step*5)%9)*45},
				"eth0": {420 + phase*85, 160 + float64((step*5)%9)*45},
				"eth1": {0, 0},
				"wg0":  {35 + float64((step*4)%7)*18, 22 + float64((step*3)%6)*14},
			}
			diskStats = map[string][4]float64{
				"all":   {650 + float64((step*7)%11)*110, 240 + float64((step*3)%8)*60, 28 + phase*4, 14 + float64((step*3)%7)*3},
				"md127": {610 + float64((step*7)%11)*105, 220 + float64((step*3)%8)*55, 25 + phase*3, 12 + float64((step*3)%7)*2},
				"sda":   {165 + phase*26, 62 + float64((step*2)%6)*15, 7 + phase, 4 + float64(step%4)},
				"sdb":   {160 + phase*27, 58 + float64((step*3)%6)*14, 7 + phase, 3 + float64(step%4)},
				"sdc":   {168 + phase*25, 61 + float64((step*4)%6)*16, 7 + phase, 4 + float64(step%3)},
				"sdd":   {157 + phase*28, 59 + float64((step*5)%6)*15, 7 + phase, 3 + float64(step%3)},
			}
		}

		pi, pt = i, t
		pNet = curNet
		pDisk = curDisk

		if step == 1 || step%15 == 0 {
			lastCPUTemp, lastDiskTemp = sampleThermalSummary(temps())
		}

		cpuStat.Lock()
		cpuStat.pct = pct
		cpuStat.hist = appendRing(cpuStat.hist, pct, 60)
		cpuStat.ramHist = appendRing(cpuStat.ramHist, ramPct, 30)
		cpuStat.swapHist = appendRing(cpuStat.swapHist, swapPct, 30)
		cpuStat.cpuTempHist = appendRing(cpuStat.cpuTempHist, lastCPUTemp, 30)
		cpuStat.diskTempHist = appendRing(cpuStat.diskTempHist, lastDiskTemp, 30)
		for k, v := range netKBs {
			s := cpuStat.netMap[k]
			if s == nil {
				s = &netSeries{}
				cpuStat.netMap[k] = s
			}
			s.Rx = appendRing(s.Rx, v[0], 30)
			s.Tx = appendRing(s.Tx, v[1], 30)
		}
		for k := range cpuStat.netMap {
			if _, ok := netKBs[k]; !ok {
				delete(cpuStat.netMap, k)
			}
		}
		if allN := cpuStat.netMap["all"]; allN != nil {
			cpuStat.netRxHist = append([]float64(nil), allN.Rx...)
			cpuStat.netTxHist = append([]float64(nil), allN.Tx...)
		}
		for k, v := range diskStats {
			s := cpuStat.diskMap[k]
			if s == nil {
				s = &diskSeries{}
				cpuStat.diskMap[k] = s
			}
			s.Read = appendRing(s.Read, v[0], 30)
			s.Write = appendRing(s.Write, v[1], 30)
			s.ReadIOPS = appendRing(s.ReadIOPS, v[2], 30)
			s.WriteIOPS = appendRing(s.WriteIOPS, v[3], 30)
		}
		for k := range cpuStat.diskMap {
			if _, ok := diskStats[k]; !ok {
				delete(cpuStat.diskMap, k)
			}
		}
		if allD := cpuStat.diskMap["all"]; allD != nil {
			cpuStat.diskReadHist = append([]float64(nil), allD.Read...)
			cpuStat.diskWriteHist = append([]float64(nil), allD.Write...)
		}
		cpuStat.Unlock()

		sumCPU += pct
		sumRAM += ramPct
		sumSwap += swapPct
		if netAll, ok := netKBs["all"]; ok {
			sumNetRx += netAll[0]
			sumNetTx += netAll[1]
		}
		if diskAll, ok := diskStats["all"]; ok {
			sumDiskRd += diskAll[0]
			sumDiskWr += diskAll[1]
		}
		nTicks++
		if nTicks >= 30 {
			dn := float64(nTicks)
			metricsRecordMinute(MetricsPoint{
				TS:          time.Now().Unix(),
				CPU:         sumCPU / dn,
				RAM:         sumRAM / dn,
				Swap:        sumSwap / dn,
				NetRxKB:     sumNetRx / dn,
				NetTxKB:     sumNetTx / dn,
				DiskRdKB:    sumDiskRd / dn,
				DiskWrKB:    sumDiskWr / dn,
				CPUTempC:    lastCPUTemp,
				MaxDiskTemp: lastDiskTemp,
			})
			sumCPU, sumRAM, sumSwap, sumNetRx, sumNetTx, sumDiskRd, sumDiskWr = 0, 0, 0, 0, 0, 0, 0
			nTicks = 0
		}
	}
}

// ---------------------------------------------------------------- memoria / uptime

func memInfo() map[string]uint64 {
	m := map[string]uint64{}
	b, _ := os.ReadFile("/proc/meminfo")
	for _, l := range strings.Split(string(b), "\n") {
		f := strings.Fields(l)
		if len(f) >= 2 {
			v, _ := strconv.ParseUint(f[1], 10, 64)
			m[strings.TrimSuffix(f[0], ":")] = v * 1024
		}
	}
	if mock { // RN104: 512 MB
		m["MemTotal"] = 512 << 20
		m["MemAvailable"] = 371 << 20
		m["SwapTotal"] = 511 << 20
		m["SwapFree"] = 509 << 20
		m["Buffers"], m["Cached"] = 18<<20, 142<<20
	}
	return m
}

func uptimeSec() float64 {
	f := strings.Fields(readFileTrim("/proc/uptime"))
	if len(f) == 0 {
		return 0
	}
	v, _ := strconv.ParseFloat(f[0], 64)
	return v
}

// ---------------------------------------------------------------- temperaturas

type Temp struct {
	Name string  `json:"name"`
	C    float64 `json:"c"`
	Src  string  `json:"src"`
}

type standbyCacheEntry struct {
	at      time.Time
	standby bool
}

var standbyProbeMu sync.Mutex
var standbyProbeMap = map[string]standbyCacheEntry{}
var standbyProbeFn = func(dev string) string {
	out, _ := run("hdparm", "-C", "/dev/"+dev)
	return out
}

func isDiskStandbyOutput(out string) bool {
	return strings.Contains(strings.ToLower(out), "standby")
}

func isDiskInStandby(dev string) bool {
	if !reDev.MatchString(dev) {
		return false
	}
	standbyProbeMu.Lock()
	if c, ok := standbyProbeMap[dev]; ok && c.standby && time.Since(c.at) < 30*time.Second {
		standbyProbeMu.Unlock()
		return true
	}
	standbyProbeMu.Unlock()
	st := isDiskStandbyOutput(standbyProbeFn(dev))
	standbyProbeMu.Lock()
	if st {
		standbyProbeMap[dev] = standbyCacheEntry{at: time.Now(), standby: true}
	} else {
		delete(standbyProbeMap, dev)
	}
	standbyProbeMu.Unlock()
	return st
}

func temps() []Temp {
	if mock {
		return mockTemps()
	}
	var out []Temp
	hw, _ := filepath.Glob("/sys/class/hwmon/hwmon*")
	for _, d := range hw {
		name := readFileTrim(d + "/name")
		if name == "drivetemp" {
			if blks, _ := filepath.Glob(d + "/device/block/*"); len(blks) > 0 {
				blk := filepath.Base(blks[0])
				if isDiskInStandby(blk) {
					continue
				}
				name = "SATA (" + blk + ")"
			}
		} else if name == "nvme" {
			if blks, _ := filepath.Glob(d + "/device/nvme*n*"); len(blks) > 0 {
				blk := filepath.Base(blks[0])
				name = "NVMe (" + blk + ")"
			} else if mdl := readFileTrim(d + "/device/model"); mdl != "" {
				name = "NVMe (" + mdl + ")"
			} else {
				name = "NVMe"
			}
		} else if name == "coretemp" || name == "k10temp" || name == "zenpower" {
			name = "CPU (" + name + ")"
		}
		ins, _ := filepath.Glob(d + "/temp*_input")
		for _, in := range ins {
			v, err := strconv.ParseFloat(readFileTrim(in), 64)
			if err != nil {
				continue
			}
			label := readFileTrim(strings.TrimSuffix(in, "_input") + "_label")
			n := name
			if label != "" {
				n += " " + label
			}
			out = append(out, Temp{Name: n, C: v / 1000, Src: filepath.Base(d)})
		}
	}
	tz, _ := filepath.Glob("/sys/class/thermal/thermal_zone*")
	for _, d := range tz {
		v, err := strconv.ParseFloat(readFileTrim(d+"/temp"), 64)
		if err != nil {
			continue
		}
		t := readFileTrim(d + "/type")
		dup := false
		for _, o := range out {
			if strings.HasPrefix(o.Name, t) {
				dup = true
			}
		}
		if !dup {
			out = append(out, Temp{Name: t, C: v / 1000, Src: filepath.Base(d)})
		}
	}
	return out
}

// ---------------------------------------------------------------- IPs

type IfAddr struct {
	Iface string   `json:"iface"`
	MAC   string   `json:"mac"`
	Up    bool     `json:"up"`
	Addrs []string `json:"addrs"`
}

func ifAddrs() []IfAddr {
	if mock {
		return mockIfAddrs()
	}
	var out []IfAddr
	ifs, _ := net.Interfaces()
	for _, i := range ifs {
		if i.Flags&net.FlagLoopback != 0 || strings.HasPrefix(i.Name, "sit") || strings.HasPrefix(i.Name, "ip6tnl") || strings.HasPrefix(i.Name, "gre") || strings.HasPrefix(i.Name, "erspan") {
			continue
		}
		a := IfAddr{Iface: i.Name, MAC: i.HardwareAddr.String(), Up: i.Flags&net.FlagUp != 0}
		addrs, _ := i.Addrs()
		for _, ad := range addrs {
			a.Addrs = append(a.Addrs, ad.String())
		}
		out = append(out, a)
	}
	sort.Slice(out, func(x, y int) bool { return out[x].Iface < out[y].Iface })
	return out
}

func fullVersion() string {
	return Version + "+" + nativeAppArch()
}

func platformName() string {
	if mock || runtime.GOARCH == "arm" {
		return "rn104"
	}
	if _, err := os.Stat("/dev/lcd"); err == nil {
		return "rn104"
	}
	return "pc"
}

func model() string {
	if mock {
		return "NETGEAR ReadyNAS 104 (simulado)"
	}
	if m := strings.Trim(readFileTrim("/proc/device-tree/model"), "\x00"); m != "" {
		return m
	}
	vendor := strings.TrimSpace(readFileTrim("/sys/class/dmi/id/sys_vendor"))
	prod := strings.TrimSpace(readFileTrim("/sys/class/dmi/id/product_name"))
	if prod == "" || strings.EqualFold(prod, "System Product Name") || strings.EqualFold(prod, "To Be Filled By O.E.M.") {
		prod = strings.TrimSpace(readFileTrim("/sys/class/dmi/id/board_name"))
	}
	if vendor != "" && prod != "" && !strings.EqualFold(vendor, "To Be Filled By O.E.M.") {
		return vendor + " " + prod
	}
	if prod != "" {
		return prod
	}
	return "PC x86-64 (" + runtime.GOARCH + ")"
}

type systemdUnitInfo struct {
	ID            string
	ActiveState   string
	UnitFileState string
	MemoryCurrent uint64
	HasMemory     bool
}

func parseSystemdShowOutput(out string) map[string]systemdUnitInfo {
	res := map[string]systemdUnitInfo{}
	norm := strings.ReplaceAll(out, "\r\n", "\n")
	for _, block := range strings.Split(norm, "\n\n") {
		block = strings.TrimSpace(block)
		if block == "" {
			continue
		}
		var u systemdUnitInfo
		for _, line := range strings.Split(block, "\n") {
			p := strings.SplitN(strings.TrimSpace(line), "=", 2)
			if len(p) != 2 {
				continue
			}
			switch p[0] {
			case "Id":
				u.ID = strings.TrimSpace(p[1])
			case "ActiveState":
				u.ActiveState = strings.TrimSpace(p[1])
			case "UnitFileState":
				u.UnitFileState = strings.TrimSpace(p[1])
			case "MemoryCurrent":
				if v, err := strconv.ParseUint(strings.TrimSpace(p[1]), 10, 64); err == nil && v < (1<<40) {
					u.MemoryCurrent = v
					u.HasMemory = true
				}
			}
		}
		if u.ID != "" {
			res[u.ID] = u
			res[strings.TrimSuffix(u.ID, ".service")] = u
		}
	}
	return res
}

func batchSystemdUnits(units []string) map[string]systemdUnitInfo {
	if len(units) == 0 {
		return map[string]systemdUnitInfo{}
	}
	if mock {
		res := make(map[string]systemdUnitInfo, len(units)*2)
		for _, u := range units {
			short := strings.TrimSuffix(u, ".service")
			r, en := mockServiceState(short)
			st := "inactive"
			if r {
				st = "active"
			}
			enStr := "disabled"
			if en {
				enStr = "enabled"
			}
			info := systemdUnitInfo{ID: u, ActiveState: st, UnitFileState: enStr}
			res[u] = info
			res[short] = info
		}
		return res
	}
	args := make([]string, 0, 3+len(units))
	args = append(args, "show", "--no-pager", "--property=Id,ActiveState,UnitFileState,MemoryCurrent")
	args = append(args, units...)
	out, err := run("systemctl", args...)
	if err != nil && strings.TrimSpace(out) == "" {
		return map[string]systemdUnitInfo{}
	}
	return parseSystemdShowOutput(out)
}

const (
	homeAppsCacheTTL = 25 * time.Second
	homeHWCacheTTL   = 25 * time.Second
)

var homeCache = struct {
	mu       sync.Mutex
	appsAt   time.Time
	apps     []H
	hwAt     time.Time
	bays     []H
	extPorts []H
	vols     []Volume
}{}

func invalidateHomeCache() {
	homeCache.mu.Lock()
	homeCache.appsAt = time.Time{}
	homeCache.hwAt = time.Time{}
	homeCache.mu.Unlock()
}

var homeAppsBuilderFn = homeAppsSummary

func getHomeAppsSummaryCached() []H {
	homeCache.mu.Lock()
	if !homeCache.appsAt.IsZero() && time.Since(homeCache.appsAt) < homeAppsCacheTTL && homeCache.apps != nil {
		out := append([]H(nil), homeCache.apps...)
		homeCache.mu.Unlock()
		return out
	}
	homeCache.mu.Unlock()

	fresh := homeAppsBuilderFn()
	homeCache.mu.Lock()
	homeCache.apps = fresh
	homeCache.appsAt = time.Now()
	out := append([]H(nil), fresh...)
	homeCache.mu.Unlock()
	return out
}

func getHomeHardwareSummaryCached() (bays, extPorts []H, vols []Volume) {
	homeCache.mu.Lock()
	if !homeCache.hwAt.IsZero() && time.Since(homeCache.hwAt) < homeHWCacheTTL && homeCache.bays != nil {
		bays = append([]H(nil), homeCache.bays...)
		extPorts = append([]H(nil), homeCache.extPorts...)
		vols = append([]Volume(nil), homeCache.vols...)
		homeCache.mu.Unlock()
		return bays, extPorts, vols
	}
	homeCache.mu.Unlock()

	allDevs := lsblk()
	vols = lcdMountedVolumes()
	bays = baySummaryFrom(allDevs)
	extPorts = externalPortsSummaryFrom(allDevs)

	homeCache.mu.Lock()
	homeCache.bays = bays
	homeCache.extPorts = extPorts
	homeCache.vols = vols
	homeCache.hwAt = time.Now()
	homeCache.mu.Unlock()
	return bays, extPorts, vols
}

func homeAppsSummary() []H {
	uMap := batchSystemdUnits([]string{
		"airdcppd.service",
		"smbd.service",
		"rustdesk-hbbs.service",
		"rustdesk-hbbr.service",
		"transmission-daemon.service",
	})
	airInstalled := airDCPPBinDir() != ""
	airRunning := uMap["airdcppd.service"].ActiveState == "active"
	smbRunning := uMap["smbd.service"].ActiveState == "active"
	rdInstalled := rustDeskBinDir() != ""
	hbbsRunning := uMap["rustdesk-hbbs.service"].ActiveState == "active"
	hbbrRunning := uMap["rustdesk-hbbr.service"].ActiveState == "active"
	trInstalled := transmissionBinDir() != ""
	trRunning := uMap["transmission-daemon.service"].ActiveState == "active"

	pppoeCfg := loadPPPoEConfig()
	wgMu.Lock()
	wgLoad()
	wgTotal := len(wg.Interfaces)
	wgActive := 0
	for _, w := range wg.Interfaces {
		if !w.Disabled {
			wgActive++
		}
	}
	wgMu.Unlock()
	bkpCnt := backupJobsCount()

	airLbl := "Detenido"
	if airRunning {
		airLbl = "Activo"
	} else if !airInstalled {
		airLbl = "No instalado"
	}
	smbLbl := "Detenido"
	if smbRunning {
		smbLbl = "Activo (:445)"
	}
	wgLbl := "Sin túneles"
	if wgTotal > 0 {
		wgLbl = strconv.Itoa(wgActive) + "/" + strconv.Itoa(wgTotal) + " activos"
	}
	pppLbl := "Desactivado"
	if pppoeCfg.Enabled {
		pppLbl = "Habilitado (" + pppoeCfg.Iface + ")"
	}
	bkpLbl := "Sin tareas"
	if bkpCnt > 0 {
		bkpLbl = strconv.Itoa(bkpCnt) + " programada(s)"
	}

	brCfg := loadBridgeConf()
	rtCfg := loadRouterConf()
	topoLbl := "Estándar"
	topoOn := false
	if rtCfg.Enabled {
		topoLbl = "Router (" + rtCfg.WanIface + " → " + rtCfg.LanIface + ")"
		topoOn = true
	} else if brCfg.Enabled {
		topoLbl = "Bridge L2 (br0)"
		topoOn = true
	}
	rdLbl := "No instalado"
	rdRun := hbbsRunning && hbbrRunning
	if rdInstalled {
		if rdRun {
			rdLbl = "Activo (hbbs+hbbr)"
		} else if hbbsRunning || hbbrRunning {
			rdLbl = "Parcial"
		} else {
			rdLbl = "Detenido"
		}
	}
	rdSubtab := "pkg"
	if rdInstalled {
		rdSubtab = "rustdesk"
	}
	airSubtab := "pkg"
	if airInstalled {
		airSubtab = "airdcpp"
	}
	trLbl := "No instalado"
	if trInstalled {
		if trRunning {
			trLbl = "Activo"
		} else {
			trLbl = "Detenido"
		}
	}
	trSubtab := "pkg"
	if trInstalled {
		trSubtab = "transmission"
	}
	topoSubtab := "link"
	if rtCfg.Enabled {
		topoSubtab = "router"
	}
	out := []H{
		{"id": "rustdesk", "name": "RustDesk Server", "status": rdLbl, "running": rdRun, "tab": "apps", "subtab": rdSubtab},
		{"id": "airdcpp", "name": "AirDC++ 2.14.0", "status": airLbl, "running": airRunning, "tab": "apps", "subtab": airSubtab},
		{"id": "transmission", "name": "Transmission 4.1.4", "status": trLbl, "running": trRunning, "tab": "apps", "subtab": trSubtab},
		{"id": "smb", "name": "Samba (SMB)", "status": smbLbl, "running": smbRunning, "tab": "compartido", "subtab": "shares"},
		{"id": "wg", "name": "WireGuard VPN", "status": wgLbl, "running": wgActive > 0, "tab": "red", "subtab": "wg"},
		{"id": "pppoe", "name": "Cliente PPPoE", "status": pppLbl, "running": pppoeCfg.Enabled, "tab": "red", "subtab": "pppoe"},
	}
	if len(physEthIfaces()) >= 2 {
		out = append(out, H{"id": "router", "name": "Modo Router / Bridge", "status": topoLbl, "running": topoOn, "tab": "red", "subtab": topoSubtab})
	}
	out = append(out, H{"id": "backups", "name": "Copias Seguridad", "status": bkpLbl, "running": bkpCnt > 0, "tab": "almacenamiento", "subtab": "backups"})
	if uc := loadUPSConfig(); uc.Mode != "disabled" {
		ust := readUPSStatus()
		upsLbl := "Sin comunicación"
		if ust.Connected {
			if strings.Contains(ust.Status, "OB") || strings.Contains(ust.Status, "LB") {
				upsLbl = "Batería (" + strconv.Itoa(ust.BatteryCharge) + "%)"
			} else {
				upsLbl = "En línea (" + strconv.Itoa(ust.BatteryCharge) + "%)"
			}
		}
		out = append(out, H{"id": "ups", "name": "SAI / UPS (NUT)", "status": upsLbl, "running": ust.Connected, "tab": "energia", "subtab": "ups"})
	}
	return out
}

func getHome(r *http.Request) (any, error) {
	host := getHostname()
	bays, extPorts, vols := getHomeHardwareSummaryCached()
	bayLabel := map[string]string{}
	for _, b := range bays {
		if present, _ := b["present"].(bool); present {
			nm, _ := b["name"].(string)
			num, _ := b["bay"].(int)
			if nm != "" {
				bayLabel[nm] = "Bahía " + strconv.Itoa(num) + " (" + nm + ")"
			}
		}
	}
	mdLabel := map[string]string{}
	for _, v := range vols {
		if v.Mounted && v.Dev != "" && v.Mount != "" {
			mdLabel[v.Dev] = "Volumen " + v.Mount + " (" + v.Dev + ")"
		}
	}

	cpuStat.Lock()
	pct, hist := cpuStat.pct, append([]float64(nil), cpuStat.hist...)
	ramHist := append([]float64(nil), cpuStat.ramHist...)
	swapHist := append([]float64(nil), cpuStat.swapHist...)
	netRx := append([]float64(nil), cpuStat.netRxHist...)
	netTx := append([]float64(nil), cpuStat.netTxHist...)
	diskRd := append([]float64(nil), cpuStat.diskReadHist...)
	diskWr := append([]float64(nil), cpuStat.diskWriteHist...)
	cpuTempHist := append([]float64(nil), cpuStat.cpuTempHist...)
	diskTempHist := append([]float64(nil), cpuStat.diskTempHist...)

	netSeriesOut := make(map[string]H, len(cpuStat.netMap))
	var netKeys []string
	for k, s := range cpuStat.netMap {
		netSeriesOut[k] = H{
			"rx": append([]float64(nil), s.Rx...),
			"tx": append([]float64(nil), s.Tx...),
		}
		if k != "all" {
			netKeys = append(netKeys, k)
		}
	}
	sort.Strings(netKeys)
	netChoices := []H{{"id": "all", "label": "Total LAN"}}
	for _, k := range netKeys {
		lbl := k
		switch {
		case strings.HasPrefix(k, "wg"):
			lbl = k + " (WireGuard)"
		case strings.HasPrefix(k, "bond"):
			lbl = k + " (Bonding)"
		case strings.HasPrefix(k, "br"):
			lbl = k + " (Bridge)"
		case strings.HasPrefix(k, "ppp"):
			lbl = k + " (PPPoE)"
		}
		netChoices = append(netChoices, H{"id": k, "label": lbl})
	}

	diskSeriesOut := make(map[string]H, len(cpuStat.diskMap))
	var mdKeys, physKeys []string
	for k, s := range cpuStat.diskMap {
		diskSeriesOut[k] = H{
			"read":      append([]float64(nil), s.Read...),
			"write":     append([]float64(nil), s.Write...),
			"readIops":  append([]float64(nil), s.ReadIOPS...),
			"writeIops": append([]float64(nil), s.WriteIOPS...),
		}
		if k == "all" {
			continue
		}
		if reMdDisk.MatchString(k) {
			mdKeys = append(mdKeys, k)
		} else {
			physKeys = append(physKeys, k)
		}
	}
	sort.Strings(mdKeys)
	sort.Strings(physKeys)
	diskChoices := []H{{"id": "all", "label": "Total Discos SATA"}}
	for _, k := range mdKeys {
		lbl := mdLabel[k]
		if lbl == "" {
			lbl = "RAID " + k
		}
		diskChoices = append(diskChoices, H{"id": k, "label": lbl})
	}
	for _, k := range physKeys {
		lbl := bayLabel[k]
		if lbl == "" {
			lbl = k
		}
		diskChoices = append(diskChoices, H{"id": k, "label": lbl})
	}
	cpuStat.Unlock()
	load := strings.Fields(readFileTrim("/proc/loadavg"))
	if len(load) > 3 {
		load = load[:3]
	}
	kernel := readFileTrim("/proc/sys/kernel/osrelease")
	if mock {
		kernel = "6.18.y-rn104 (simulado)"
	}
	cpuModel := "Marvell Armada 370 (ARMv7 PJ4B) @ 1.2 GHz"
	if runtime.GOARCH == "amd64" {
		cpuModel = "x86-64"
	}
	if !mock {
		for _, l := range strings.Split(readSys("/proc/cpuinfo"), "\n") {
			if strings.HasPrefix(l, "model name") || strings.HasPrefix(l, "Hardware") {
				if p := strings.SplitN(l, ":", 2); len(p) == 2 {
					cpuModel = strings.TrimSpace(p[1])
				}
			}
		}
	}
	updTot, updSec := aptCounts()
	fwAvail, fwTag := fwOnlineUpdateSummary()
	degradedSys := make([]H, 0)
	if !mock {
		for _, a := range parseMdstat() {
			if !isSystemArray(a.Name) {
				continue
			}
			hasFaulty := false
			for _, md := range a.Devices {
				if md.Faulty {
					hasFaulty = true
					break
				}
			}
			if strings.Contains(a.Status, "_") || hasFaulty || (a.Progress != "" && !strings.Contains(strings.ToLower(a.Progress), "ok")) {
				degradedSys = append(degradedSys, H{
					"name":     a.Name,
					"status":   a.Status,
					"state":    a.State,
					"progress": a.Progress,
				})
			}
		}
	}
	return H{
		"product": "JecoNAS", "version": Version, "fullVersion": fullVersion(), "arch": runtime.GOARCH, "platform": platformName(),
		"hostname": host, "model": model(), "kernel": kernel,
		"cpuModel": cpuModel, "cpu": pct, "cpuHist": hist, "ramHist": ramHist, "swapHist": swapHist, "load": load,
		"netRxHist": netRx, "netTxHist": netTx, "diskReadHist": diskRd, "diskWriteHist": diskWr,
		"cpuTempHist": cpuTempHist, "diskTempHist": diskTempHist,
		"netSeries": netSeriesOut, "netChoices": netChoices, "diskSeries": diskSeriesOut, "diskChoices": diskChoices,
		"mem": memInfo(), "uptime": uptimeSec(), "time": time.Now().Format("2006-01-02 15:04:05 MST"),
		"temps": temps(), "bays": bays, "extPorts": extPorts, "sampleIntervalSec": 2, "volumes": vols,
		"appsSummary": getHomeAppsSummaryCached(), "ifaces": ifAddrs(), "lcd": lcdState(),
		"degradedSysArrays": degradedSys,
		"osBootHealth":      getOSBootHealth(),
		"dockerSupported":   isDockerSupported(),
		"pendingUpdates":    updTot, "securityUpdates": updSec,
		"fwUpdateAvailable": fwAvail, "fwLatestVersion": fwTag,
	}, nil
}

// ---------------------------------------------------------------- LCD frontal

var lcd = struct {
	sync.Mutex
	L1, L2    string
	When      string
	Backlight bool
}{Backlight: true}

func lcdState() H {
	lcd.Lock()
	defer lcd.Unlock()
	dev := "/dev/lcd"
	_, err := os.Stat(dev)
	return H{"line1": lcd.L1, "line2": lcd.L2, "when": lcd.When, "backlight": lcd.Backlight, "present": err == nil || mock, "device": dev}
}

func getLCD(r *http.Request) (any, error) { return lcdState(), nil }

func lcdClean(s string) string {
	b := make([]rune, 0, 16)
	for _, c := range s {
		if c >= 32 && c < 127 && len(b) < 16 {
			b = append(b, c)
		}
	}
	return string(b)
}

// Escribe en el LCD HD44780 a traves de charlcd (/dev/lcd) serializando el acceso
// porque charlcd_open() impone apertura exclusiva (-EBUSY si dos goroutines abren a la vez).
// ESC[L+ = retroiluminacion ON, ESC[L- = OFF, \f = borrar, \n = linea 2.
func lcdWriteWithBacklight(l1, l2 string, backlight bool) error {
	l1, l2 = lcdClean(l1), lcdClean(l2)
	lcd.Lock()
	defer lcd.Unlock()
	lcd.L1, lcd.L2, lcd.When, lcd.Backlight = l1, l2, time.Now().Format("15:04:05"), backlight
	if mock {
		return nil
	}
	f, err := os.OpenFile("/dev/lcd", os.O_WRONLY, 0)
	if err != nil {
		return bad("LCD no disponible (/dev/lcd): %v", err)
	}
	defer f.Close()
	bl := "\x1b[L+"
	if !backlight {
		bl = "\x1b[L-"
	}
	_, err = f.WriteString(bl + "\f" + l1 + "\n" + l2)
	return err
}

func lcdWrite(l1, l2 string) error {
	if mock {
		logCmd("lcd <- " + lcdClean(l1) + " | " + lcdClean(l2))
	}
	return lcdWriteWithBacklight(l1, l2, true)
}

func postLCD(r *http.Request) (any, error) {
	var req struct{ Line1, Line2 string }
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	lcdCfgMu.Lock()
	lcdPinUntil = time.Now().Add(30 * time.Second)
	lcdWakeUntil = time.Now().Add(30 * time.Second)
	lcdCfgMu.Unlock()
	err := lcdWrite(req.Line1, req.Line2)
	return lcdState(), err
}


// getTopbar devuelve solo métricas ligeras para la barra superior (0 subprocesos).
func getTopbar(r *http.Request) (any, error) {
	cpuStat.Lock()
	pct := cpuStat.pct
	cpuStat.Unlock()
	return H{
		"hostname": getHostname(),
		"cpu":      pct,
		"mem":      memInfo(),
		"uptime":   uptimeSec(),
	}, nil
}
