package main

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type ProcItem struct {
	PID    int     `json:"pid"`
	User   string  `json:"user"`
	CPUPct float64 `json:"cpuPct"`
	MemPct float64 `json:"memPct"`
	RSSMB  float64 `json:"rssMB"`
	State  string  `json:"state"`
	Comm   string  `json:"comm"`
	Cmd    string  `json:"cmd"`
	Kernel bool    `json:"kernel,omitempty"`
}

type rawProc struct {
	pid    int
	uid    int
	rssKB  uint64
	ticks  uint64
	state  string
	comm   string
	cmd    string
	kernel bool
}

var procSnap = struct {
	mu        sync.Mutex
	sampleMu  sync.Mutex
	prevTotal uint64
	prevTicks map[int]uint64
	prevAt    time.Time
}{}

// parseProcStatLine extrae comm, state, utime y stime soportando espacios o ')' en comm.
func parseProcStatLine(line string) (comm, state string, utime, stime uint64, ok bool) {
	openIdx := strings.IndexByte(line, '(')
	closeIdx := strings.LastIndexByte(line, ')')
	if openIdx < 0 || closeIdx <= openIdx+1 {
		return "", "", 0, 0, false
	}
	comm = line[openIdx+1 : closeIdx]
	rest := strings.Fields(strings.TrimSpace(line[closeIdx+1:]))
	// Tras ')': [0]=state, [1]=ppid ... [11]=utime (pid field 14), [12]=stime (field 15)
	if len(rest) < 13 {
		return "", "", 0, 0, false
	}
	state = rest[0]
	utime, _ = strconv.ParseUint(rest[11], 10, 64)
	stime, _ = strconv.ParseUint(rest[12], 10, 64)
	return comm, state, utime, stime, true
}

func loadUIDNames() map[int]string {
	m := map[int]string{0: "root"}
	b, err := os.ReadFile("/etc/passwd")
	if err != nil {
		return m
	}
	for _, l := range strings.Split(string(b), "\n") {
		f := strings.Split(l, ":")
		if len(f) < 3 {
			continue
		}
		if uid, err := strconv.Atoi(f[2]); err == nil && f[0] != "" {
			m[uid] = f[0]
		}
	}
	return m
}

func readProcSnapshot() (uint64, map[int]uint64, []rawProc) {
	_, totalCPU := readCPUTimes()
	ents, err := os.ReadDir("/proc")
	if err != nil {
		return totalCPU, nil, nil
	}
	ticks := make(map[int]uint64, len(ents))
	list := make([]rawProc, 0, len(ents))
	for _, e := range ents {
		if !e.IsDir() {
			continue
		}
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid <= 0 {
			continue
		}
		pdir := filepath.Join("/proc", e.Name())
		statB, err := os.ReadFile(filepath.Join(pdir, "stat"))
		if err != nil {
			continue
		}
		comm, state, ut, st, ok := parseProcStatLine(string(statB))
		if !ok {
			continue
		}
		rp := rawProc{
			pid:   pid,
			ticks: ut + st,
			state: state,
			comm:  comm,
		}
		ticks[pid] = rp.ticks

		if statusB, err := os.ReadFile(filepath.Join(pdir, "status")); err == nil {
			for _, ln := range strings.Split(string(statusB), "\n") {
				if strings.HasPrefix(ln, "Uid:") {
					if f := strings.Fields(ln); len(f) >= 2 {
						rp.uid, _ = strconv.Atoi(f[1])
					}
				} else if strings.HasPrefix(ln, "VmRSS:") {
					if f := strings.Fields(ln); len(f) >= 2 {
						rp.rssKB, _ = strconv.ParseUint(f[1], 10, 64)
					}
				}
			}
		}

		if cmdB, err := os.ReadFile(filepath.Join(pdir, "cmdline")); err == nil && len(cmdB) > 0 {
			cmd := strings.TrimSpace(strings.ReplaceAll(string(cmdB), "\x00", " "))
			if len(cmd) > 160 {
				cmd = cmd[:157] + "..."
			}
			rp.cmd = cmd
		}
		if rp.cmd == "" {
			rp.cmd = "[" + comm + "]"
			rp.kernel = true
		}
		list = append(list, rp)
	}
	return totalCPU, ticks, list
}

func readLoadAvgShort() string {
	f := strings.Fields(readFileTrim("/proc/loadavg"))
	if len(f) >= 3 {
		return f[0] + " / " + f[1] + " / " + f[2]
	}
	return "0.00 / 0.00 / 0.00"
}

func round1(v float64) float64 {
	return float64(int(v*10+0.5)) / 10.0
}

func sampleLiveProcesses(sortBy string, limit int) H {
	procSnap.sampleMu.Lock()
	defer procSnap.sampleMu.Unlock()

	procSnap.mu.Lock()
	prevTotal := procSnap.prevTotal
	prevTicks := procSnap.prevTicks
	prevAt := procSnap.prevAt
	procSnap.mu.Unlock()

	var t2 uint64
	var curTicks map[int]uint64
	var rawList []rawProc

	elapsed := time.Since(prevAt)
	if !prevAt.IsZero() && elapsed >= 150*time.Millisecond && elapsed <= 15*time.Second && len(prevTicks) > 0 {
		t2, curTicks, rawList = readProcSnapshot()
	} else {
		prevTotal, prevTicks, _ = readProcSnapshot()
		time.Sleep(250 * time.Millisecond)
		t2, curTicks, rawList = readProcSnapshot()
	}

	procSnap.mu.Lock()
	procSnap.prevTotal = t2
	procSnap.prevTicks = curTicks
	procSnap.prevAt = time.Now()
	procSnap.mu.Unlock()

	var totalDelta uint64
	if t2 > prevTotal {
		totalDelta = t2 - prevTotal
	}
	mem := memInfo()
	memTotal := mem["MemTotal"]
	var memUsed uint64
	if memTotal > 0 && memTotal >= mem["MemAvailable"] {
		memUsed = memTotal - mem["MemAvailable"]
	}
	uidMap := loadUIDNames()

	items := make([]ProcItem, 0, len(rawList))
	running := 0
	for _, rp := range rawList {
		if rp.state == "R" {
			running++
		}
		var cpuPct float64
		if totalDelta > 0 {
			if pt, ok := prevTicks[rp.pid]; ok && rp.ticks >= pt {
				cpuPct = float64(rp.ticks-pt) / float64(totalDelta) * 100.0
				if cpuPct > 100 {
					cpuPct = 100
				}
			}
		}
		rssBytes := rp.rssKB * 1024
		var memPct float64
		if memTotal > 0 {
			memPct = float64(rssBytes) / float64(memTotal) * 100.0
		}
		uname := uidMap[rp.uid]
		if uname == "" {
			uname = strconv.Itoa(rp.uid)
		}
		items = append(items, ProcItem{
			PID:    rp.pid,
			User:   uname,
			CPUPct: round1(cpuPct),
			MemPct: round1(memPct),
			RSSMB:  round1(float64(rssBytes) / (1024 * 1024)),
			State:  rp.state,
			Comm:   rp.comm,
			Cmd:    rp.cmd,
			Kernel: rp.kernel,
		})
	}

	sortProcItems(items, sortBy)
	totalCount := len(items)
	if len(items) > limit {
		items = items[:limit]
	}

	cpuStat.Lock()
	sysCPU := round1(cpuStat.pct)
	cpuStat.Unlock()

	return H{
		"total":      totalCount,
		"running":    running,
		"loadAvg":    readLoadAvgShort(),
		"cpuPct":     sysCPU,
		"memUsedMB":  int(memUsed >> 20),
		"memTotalMB": int(memTotal >> 20),
		"sort":       sortBy,
		"items":      items,
	}
}

func sortProcItems(items []ProcItem, sortBy string) {
	if sortBy == "mem" {
		sort.Slice(items, func(i, j int) bool {
			if items[i].RSSMB != items[j].RSSMB {
				return items[i].RSSMB > items[j].RSSMB
			}
			if items[i].CPUPct != items[j].CPUPct {
				return items[i].CPUPct > items[j].CPUPct
			}
			return items[i].PID < items[j].PID
		})
		return
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].CPUPct != items[j].CPUPct {
			return items[i].CPUPct > items[j].CPUPct
		}
		if items[i].RSSMB != items[j].RSSMB {
			return items[i].RSSMB > items[j].RSSMB
		}
		return items[i].PID < items[j].PID
	})
}

func getProcesses(r *http.Request) (any, error) {
	sortBy := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("sort")))
	if sortBy != "mem" {
		sortBy = "cpu"
	}
	limit := 50
	if ls := r.URL.Query().Get("limit"); ls != "" {
		if v, err := strconv.Atoi(ls); err == nil {
			limit = v
		}
	}
	if limit < 10 {
		limit = 10
	} else if limit > 150 {
		limit = 150
	}

	if mock {
		items := []ProcItem{
			{PID: 412, User: "root", CPUPct: 24.5, MemPct: 5.1, RSSMB: 26.2, State: "R", Comm: "smbd", Cmd: "/usr/sbin/smbd --foreground --no-process-group"},
			{PID: 198, User: "root", CPUPct: 14.2, MemPct: 0.0, RSSMB: 0.0, State: "S", Comm: "btrfs-transacti", Cmd: "[btrfs-transacti]", Kernel: true},
			{PID: 284, User: "root", CPUPct: 6.4, MemPct: 3.4, RSSMB: 17.4, State: "S", Comm: "jeconas-panel", Cmd: "/usr/local/bin/jeconas-panel -listen :80 -tls :443"},
			{PID: 105, User: "root", CPUPct: 3.8, MemPct: 0.0, RSSMB: 0.0, State: "S", Comm: "md0_raid1", Cmd: "[md0_raid1]", Kernel: true},
			{PID: 612, User: "rustdesk", CPUPct: 2.1, MemPct: 2.3, RSSMB: 11.8, State: "S", Comm: "hbbs", Cmd: "/data/.jeconas-apps/rustdesk/bin/hbbs -p 21116 -k _"},
			{PID: 1, User: "root", CPUPct: 0.4, MemPct: 1.9, RSSMB: 9.7, State: "S", Comm: "systemd", Cmd: "/sbin/init"},
			{PID: 530, User: "root", CPUPct: 0.2, MemPct: 1.4, RSSMB: 7.2, State: "S", Comm: "nmbd", Cmd: "/usr/sbin/nmbd --foreground --no-process-group"},
		}
		sortProcItems(items, sortBy)
		if len(items) > limit {
			items = items[:limit]
		}
		return H{
			"total":      len(items),
			"running":    1,
			"loadAvg":    fmt.Sprintf("%.2f / %.2f / %.2f", 0.54, 0.42, 0.31),
			"cpuPct":     51.6,
			"memUsedMB":  141,
			"memTotalMB": 512,
			"sort":       sortBy,
			"items":      items,
		}, nil
	}

	return sampleLiveProcesses(sortBy, limit), nil
}
