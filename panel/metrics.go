package main

// Histórico ligero de métricas (anillo circular en RAM de 1440 puntos = 24 h a 1 min/muestra).
// En hardware real se respalda opcionalmente en /run (tmpfs en RAM, cero escrituras en flash NAND).

import (
	"encoding/json"
	"math"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

const (
	metrics24hMaxPoints = 1440
	metricsTmpPath      = "/run/jeconas-metrics24h.json"
)

type MetricsPoint struct {
	TS          int64   `json:"ts"`
	CPU         float64 `json:"cpu"`
	RAM         float64 `json:"ram"`
	Swap        float64 `json:"swap"`
	NetRxKB     float64 `json:"netRxKb"`
	NetTxKB     float64 `json:"netTxKb"`
	DiskRdKB    float64 `json:"diskRdKb"`
	DiskWrKB    float64 `json:"diskWrKb"`
	CPUTempC    float64 `json:"cpuTempC"`
	MaxDiskTemp float64 `json:"maxDiskTemp"`
}

var (
	metricsMu       sync.Mutex
	metricsHist     []MetricsPoint
	metricsSaveTick int
)

func metricsInit() {
	metricsMu.Lock()
	defer metricsMu.Unlock()
	metricsHist = nil
	metricsSaveTick = 0

	if mock {
		now := time.Now().Unix()
		start := now - int64(metrics24hMaxPoints-1)*60
		metricsHist = make([]MetricsPoint, 0, metrics24hMaxPoints)
		for i := 0; i < metrics24hMaxPoints; i++ {
			t := float64(i) / 40.0
			metricsHist = append(metricsHist, MetricsPoint{
				TS:          start + int64(i)*60,
				CPU:         math.Round((11+8*math.Sin(t)+4*math.Cos(t*0.35))*10) / 10,
				RAM:         math.Round((29+3.5*math.Sin(t*0.4))*10) / 10,
				Swap:        math.Round((0.5+0.25*math.Cos(t*0.2))*100) / 100,
				NetRxKB:     math.Round((540+380*math.Sin(t*0.9)+160*math.Cos(t*2.1))*10) / 10,
				NetTxKB:     math.Round((210+140*math.Cos(t*0.7)+70*math.Sin(t*1.7))*10) / 10,
				DiskRdKB:    math.Round((620+410*math.Abs(math.Sin(t*0.8)))*10) / 10,
				DiskWrKB:    math.Round((260+180*math.Abs(math.Cos(t*0.6)))*10) / 10,
				CPUTempC:    math.Round((46.5+3.5*math.Sin(t*0.25))*10) / 10,
				MaxDiskTemp: math.Round((35.5+2.0*math.Sin(t*0.2))*10) / 10,
			})
		}
		return
	}

	b, err := os.ReadFile(sysPath(metricsTmpPath))
	if err != nil || len(b) == 0 {
		return
	}
	var pts []MetricsPoint
	if json.Unmarshal(b, &pts) == nil && len(pts) > 0 {
		if len(pts) > metrics24hMaxPoints {
			pts = pts[len(pts)-metrics24hMaxPoints:]
		}
		metricsHist = pts
	}
}

func sampleThermalSummary(ts []Temp) (cpuTemp, maxDiskTemp float64) {
	for _, t := range ts {
		if t.C <= 0 || t.C > 130 {
			continue
		}
		nm := strings.ToLower(t.Name)
		sr := strings.ToLower(t.Src)
		if strings.HasPrefix(nm, "sata (") || strings.Contains(nm, "drivetemp") || strings.Contains(nm, "nvme") {
			if t.C > maxDiskTemp {
				maxDiskTemp = t.C
			}
			continue
		}
		if strings.Contains(nm, "armada") || strings.Contains(nm, "thermal") ||
			strings.Contains(nm, "coretemp") || strings.Contains(nm, "k10temp") ||
			strings.Contains(nm, "cpu") || strings.Contains(nm, "soc") ||
			strings.Contains(nm, "acpitz") || strings.HasPrefix(sr, "thermal_zone") {
			if t.C > cpuTemp {
				cpuTemp = t.C
			}
		}
	}
	return cpuTemp, maxDiskTemp
}

func metricsRecordMinute(p MetricsPoint) {
	if p.TS == 0 {
		p.TS = time.Now().Unix()
	}
	metricsMu.Lock()
	if len(metricsHist) >= metrics24hMaxPoints {
		excess := len(metricsHist) - metrics24hMaxPoints + 1
		copy(metricsHist, metricsHist[excess:])
		metricsHist[metrics24hMaxPoints-1] = p
		metricsHist = metricsHist[:metrics24hMaxPoints]
	} else {
		metricsHist = append(metricsHist, p)
	}
	metricsSaveTick++
	shouldFlush := !mock && metricsSaveTick%5 == 0
	var snap []byte
	if shouldFlush {
		snap, _ = json.Marshal(metricsHist)
	}
	metricsMu.Unlock()

	if shouldFlush && len(snap) > 0 {
		_ = writeFileAtomic(sysPath(metricsTmpPath), snap, 0o600)
	}
}

func downsampleMetrics(pts []MetricsPoint, windowPts, bucketSize int) []MetricsPoint {
	if len(pts) == 0 {
		return nil
	}
	if windowPts > 0 && len(pts) > windowPts {
		pts = pts[len(pts)-windowPts:]
	}
	if bucketSize <= 1 {
		out := make([]MetricsPoint, len(pts))
		copy(out, pts)
		return out
	}
	var out []MetricsPoint
	for i := 0; i < len(pts); i += bucketSize {
		end := i + bucketSize
		if end > len(pts) {
			end = len(pts)
		}
		chunk := pts[i:end]
		n := float64(len(chunk))
		var agg MetricsPoint
		agg.TS = chunk[len(chunk)-1].TS
		for _, pt := range chunk {
			agg.CPU += pt.CPU
			agg.RAM += pt.RAM
			agg.Swap += pt.Swap
			agg.NetRxKB += pt.NetRxKB
			agg.NetTxKB += pt.NetTxKB
			agg.DiskRdKB += pt.DiskRdKB
			agg.DiskWrKB += pt.DiskWrKB
			if pt.CPUTempC > agg.CPUTempC {
				agg.CPUTempC = pt.CPUTempC
			}
			if pt.MaxDiskTemp > agg.MaxDiskTemp {
				agg.MaxDiskTemp = pt.MaxDiskTemp
			}
		}
		agg.CPU /= n
		agg.RAM /= n
		agg.Swap /= n
		agg.NetRxKB /= n
		agg.NetTxKB /= n
		agg.DiskRdKB /= n
		agg.DiskWrKB /= n
		out = append(out, agg)
	}
	return out
}

func queryMetricsHistory(rng string) (H, error) {
	rng = strings.ToLower(strings.TrimSpace(rng))
	if rng == "" {
		rng = "24h"
	}
	var windowPts, bucketSize int
	switch rng {
	case "1h":
		windowPts, bucketSize = 60, 1
	case "6h":
		windowPts, bucketSize = 360, 5
	case "24h":
		windowPts, bucketSize = 1440, 10
	default:
		return nil, bad("rango inválido (usa 1h, 6h o 24h)")
	}

	metricsMu.Lock()
	raw := make([]MetricsPoint, len(metricsHist))
	copy(raw, metricsHist)
	metricsMu.Unlock()

	ds := downsampleMetrics(raw, windowPts, bucketSize)
	n := len(ds)
	tsArr := make([]int64, n)
	cpuArr := make([]float64, n)
	ramArr := make([]float64, n)
	swapArr := make([]float64, n)
	rxArr := make([]float64, n)
	txArr := make([]float64, n)
	rdArr := make([]float64, n)
	wrArr := make([]float64, n)
	cpuTempArr := make([]float64, n)
	diskTempArr := make([]float64, n)
	for i, p := range ds {
		tsArr[i] = p.TS
		cpuArr[i] = math.Round(p.CPU*10) / 10
		ramArr[i] = math.Round(p.RAM*10) / 10
		swapArr[i] = math.Round(p.Swap*10) / 10
		rxArr[i] = math.Round(p.NetRxKB*10) / 10
		txArr[i] = math.Round(p.NetTxKB*10) / 10
		rdArr[i] = math.Round(p.DiskRdKB*10) / 10
		wrArr[i] = math.Round(p.DiskWrKB*10) / 10
		cpuTempArr[i] = math.Round(p.CPUTempC*10) / 10
		diskTempArr[i] = math.Round(p.MaxDiskTemp*10) / 10
	}

	spanSec := bucketSize * 60
	if n > 1 {
		spanSec = (n - 1) * bucketSize * 60
	}
	return H{
		"range":       rng,
		"bucketSec":   bucketSize * 60,
		"windowSec":   spanSec,
		"pointCount":  n,
		"ts":          tsArr,
		"cpu":         cpuArr,
		"ram":         ramArr,
		"swap":        swapArr,
		"netRx":       rxArr,
		"netTx":       txArr,
		"diskRead":    rdArr,
		"diskWrite":   wrArr,
		"cpuTemp":     cpuTempArr,
		"diskTemp":    diskTempArr,
	}, nil
}

func getMetricsHistory(r *http.Request) (any, error) {
	return queryMetricsHistory(r.URL.Query().Get("range"))
}
