package main

import (
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

var espSyncMu sync.Mutex

// OSBootHealth describes the health of the OS RAID 1 array (/dev/md0 or /dev/md127)
// and dual-ESP synchronization on x86-64 UEFI systems (Modes 2 and 3).
type OSBootHealth struct {
	Arch        string `json:"arch"`
	UEFI        bool   `json:"uefi"`
	MDDevice    string `json:"mdDevice,omitempty"`
	MDLevel     string `json:"mdLevel,omitempty"`
	MDState     string `json:"mdState,omitempty"`
	MDStatus    string `json:"mdStatus,omitempty"`
	MDDegraded  bool   `json:"mdDegraded"`
	ESPDual     bool   `json:"espDual"`
	ESPSynced   bool   `json:"espSynced"`
	ESPDetail   string `json:"espDetail,omitempty"`
	LastSync    string `json:"lastSync,omitempty"`
	NeedsAction bool   `json:"needsAction"`
}

func selectOSBootArray(arrays []MdArray) (*MdArray, bool) {
	var first, md0, degradedArr *MdArray
	anyDegraded := false
	for i := range arrays {
		a := &arrays[i]
		if !isSystemArray(a.Name) {
			continue
		}
		if first == nil {
			first = a
		}
		if a.Name == "md0" {
			md0 = a
		}
		if strings.Contains(a.Status, "_") {
			anyDegraded = true
			if degradedArr == nil || a.Name == "md0" {
				degradedArr = a
			}
		}
	}
	switch {
	case degradedArr != nil:
		return degradedArr, true
	case md0 != nil:
		return md0, anyDegraded
	default:
		return first, anyDegraded
	}
}

func getOSBootHealth() OSBootHealth {
	h := OSBootHealth{
		Arch: runtime.GOARCH,
	}
	if mock {
		return h
	}
	if primary, degraded := selectOSBootArray(parseMdstat()); primary != nil {
		h.MDDevice = primary.Name
		h.MDLevel = primary.Level
		h.MDState = primary.State
		h.MDStatus = primary.Status
		h.MDDegraded = degraded
	}
	if runtime.GOARCH == "amd64" {
		if _, err := os.Stat("/sys/firmware/efi"); err == nil {
			h.UEFI = true
		}
		confPath := sysPath("/etc/jeconas/esp-mirror.conf")
		if raw, err := os.ReadFile(confPath); err == nil && strings.TrimSpace(string(raw)) != "" {
			h.ESPDual = true
			h.ESPSynced = true
			if st, err := os.Stat(sysPath("/usr/local/sbin/jeconas-sync-esp")); err == nil && st.Mode()&0o111 != 0 {
				espSyncMu.Lock()
				out, err := run("/usr/local/sbin/jeconas-sync-esp", "--check")
				espSyncMu.Unlock()
				line := strings.TrimSpace(out)
				if err != nil {
					h.ESPSynced = false
					if line == "" {
						line = "La segunda partición EFI (ESP) está desincronizada o inaccesible"
					}
				} else if line == "" {
					line = "ESP principal y secundaria sincronizadas"
				}
				h.ESPDetail = line
			} else {
				h.ESPSynced = false
				h.ESPDetail = "Utilidad jeconas-sync-esp no disponible"
			}
			if ts := readFileTrim(sysPath("/run/jeconas/esp-last-sync")); ts != "" {
				h.LastSync = ts
			}
		}
	}
	h.NeedsAction = h.MDDegraded || (h.ESPDual && !h.ESPSynced)
	return h
}

func getOSBootHealthAPI(r *http.Request) (any, error) {
	return getOSBootHealth(), nil
}

func postESPSync(r *http.Request) (any, error) {
	if runtime.GOARCH != "amd64" && !mock {
		return nil, apiErr{http.StatusNotImplemented, "La sincronización de ESP dual solo aplica en x86-64 UEFI"}
	}
	if mock {
		return H{"ok": true, "output": "Sincronización ESP simulada", "health": getOSBootHealth()}, nil
	}
	st, err := os.Stat("/usr/local/sbin/jeconas-sync-esp")
	if err != nil || st.Mode()&0o111 == 0 {
		return nil, bad("El equipo no dispone de /usr/local/sbin/jeconas-sync-esp ejecutable")
	}
	espSyncMu.Lock()
	out, err := run("/usr/local/sbin/jeconas-sync-esp")
	espSyncMu.Unlock()
	if err != nil {
		return nil, fmt.Errorf("error sincronizando ESP: %s (%w)", strings.TrimSpace(out), err)
	}
	_ = os.MkdirAll("/run/jeconas", 0o755)
	_ = os.WriteFile("/run/jeconas/esp-last-sync", []byte(time.Now().Format("2006-01-02 15:04:05")+"\n"), 0o644)
	return H{"ok": true, "output": strings.TrimSpace(out), "health": getOSBootHealth()}, nil
}

// ---------------------------------------------------------------- Asistente guiado de reemplazo RAID

func baseBlockName(dev string) string {
	dev = strings.TrimPrefix(strings.TrimSpace(dev), "/dev/")
	if strings.HasPrefix(dev, "nvme") || strings.HasPrefix(dev, "mmcblk") || strings.HasPrefix(dev, "loop") || strings.HasPrefix(dev, "nbd") {
		if idx := strings.LastIndex(dev, "p"); idx > 0 {
			if _, err := strconv.Atoi(dev[idx+1:]); err == nil {
				return dev[:idx]
			}
		}
		return dev
	}
	return strings.TrimRight(dev, "0123456789")
}

func minRaidMemberBytes(arr MdArray) int64 {
	if arr.Level == "raid1" && arr.Blocks > 0 {
		return arr.Blocks * 1024
	}
	return 0
}

func hasExistingFSOrChildren(d lsblkDev) bool {
	if d.Mountpoint != "" || d.Fstype != "" {
		return true
	}
	for _, c := range d.Children {
		if hasExistingFSOrChildren(c) {
			return true
		}
	}
	return false
}

func raidReplaceCandidateDisks(arr MdArray, allDevs []lsblkDev, allDisks []Disk) []H {
	inUse := map[string]bool{}
	for _, m := range arr.Devices {
		inUse[baseBlockName(m.Name)] = true
	}
	minMemberBytes := minRaidMemberBytes(arr)
	mounted := map[string]bool{}
	var markMounted func(devs []lsblkDev, root string)
	markMounted = func(devs []lsblkDev, root string) {
		for _, d := range devs {
			curRoot := root
			if curRoot == "" {
				curRoot = d.Name
			}
			if d.Mountpoint != "" || d.Fstype == "btrfs" || d.Fstype == "LVM2_member" {
				mounted[curRoot] = true
			}
			if len(d.Children) > 0 {
				markMounted(d.Children, curRoot)
			}
		}
	}
	markMounted(allDevs, "")

	var cands []H
	for _, d := range allDisks {
		if inUse[d.Name] || d.System || mounted[d.Name] || len(d.Members) > 0 {
			continue
		}
		if d.Health == "FAILED" {
			continue
		}
		if minMemberBytes > 0 && d.Size > 0 && d.Size < minMemberBytes {
			continue
		}
		cands = append(cands, H{
			"name":   d.Name,
			"dev":    "/dev/" + d.Name,
			"model":  d.Model,
			"serial": d.Serial,
			"size":   d.Size,
			"health": d.Health,
			"rota":   d.Rota,
			"tran":   d.Tran,
		})
	}
	return cands
}

func getRaidReplacePlan(r *http.Request) (any, error) {
	arrName := strings.TrimSpace(r.URL.Query().Get("array"))
	if !reMdName.MatchString(arrName) {
		return nil, bad("array inválido")
	}
	var target *MdArray
	for _, a := range parseMdstat() {
		if a.Name == arrName {
			ac := a
			target = &ac
			break
		}
	}
	if target == nil {
		return nil, bad("array no encontrado: %s", arrName)
	}
	var allDevs []lsblkDev
	var allDisks []Disk
	if mock {
		allDisks = disks()
	} else {
		allDevs = lsblk()
		allDisks = disksFrom(allDevs)
	}
	target.Detail = mdDetail(target.Name)
	target.System = isSystemArrayFrom(target.Name, allDevs)

	degraded := strings.Contains(target.Status, "_")
	var faulty []MdDev
	for _, m := range target.Devices {
		if m.Faulty {
			faulty = append(faulty, m)
		}
	}
	cands := raidReplaceCandidateDisks(*target, allDevs, allDisks)
	hint := "1) Marca fallido y retira el disco dañado. 2) Inserta o elige un disco sano compatible. 3) Añádelo para iniciar la reconstrucción."
	if target.System && runtime.GOARCH == "amd64" {
		hint = "Array de sistema x86-64: prepara las particiones con el mismo esquema GPT (sgdisk -R) y añade la partición RAID correspondiente mediante mdadm o el instalador en modo rescate."
	}
	return H{
		"array":      target,
		"degraded":   degraded,
		"faulty":     faulty,
		"candidates": cands,
		"isSystem":   target.System,
		"amd64Sys":   target.System && runtime.GOARCH == "amd64",
		"hint":       hint,
	}, nil
}

func postRaidReplaceStep(r *http.Request) (any, error) {
	defer invalidateHomeCache()
	var req struct {
		Array   string `json:"array"`
		Step    string `json:"step"` // mark-faulty | remove | add-replacement
		Device  string `json:"device"`
		Confirm string `json:"confirm"`
	}
	if err := readJSON(r, &req); err != nil {
		return nil, err
	}
	if !reMdName.MatchString(req.Array) {
		return nil, bad("array inválido")
	}
	if !reDevOrPart.MatchString(req.Device) {
		return nil, bad("dispositivo inválido")
	}
	if req.Step != "mark-faulty" && req.Step != "remove" && req.Step != "add-replacement" {
		return nil, bad("paso inválido (mark-faulty, remove o add-replacement)")
	}
	if req.Confirm != req.Array {
		return nil, bad("escribe '%s' para confirmar el paso %s", req.Array, req.Step)
	}
	rel, err := acquireStorageOp("reemplazo guiado RAID")
	if err != nil {
		return nil, err
	}
	defer rel()

	var target *MdArray
	for _, a := range parseMdstat() {
		if a.Name == req.Array {
			ac := a
			target = &ac
			break
		}
	}
	if target == nil {
		return nil, bad("array no encontrado: %s", req.Array)
	}
	if mock {
		act := map[string]string{"mark-faulty": "fail", "remove": "remove", "add-replacement": "add"}[req.Step]
		if err := mockArrayAction(req.Array, req.Device, act); err != nil {
			return nil, err
		}
		return H{"ok": true, "step": req.Step, "array": req.Array, "device": req.Device, "message": "Paso simulado correctamente"}, nil
	}

	// Fail closed if lsblk() returns empty on real hardware
	allDevs := lsblk()
	if len(allDevs) == 0 {
		return nil, bad("no se pudo leer el inventario de discos (lsblk vacío); operación abortada por seguridad")
	}
	isSys := isSystemArrayFrom(req.Array, allDevs)
	if (req.Step == "mark-faulty" || req.Step == "remove") && isSys {
		return nil, bad("no se permite marcar fallido ni retirar miembros del array de sistema %s desde el asistente", req.Array)
	}

	isMember := false
	for _, m := range target.Devices {
		if m.Name == req.Device {
			isMember = true
			break
		}
	}

	switch req.Step {
	case "mark-faulty":
		if !isMember {
			return nil, bad("/dev/%s no es miembro de /dev/%s", req.Device, req.Array)
		}
		out, err := run("mdadm", "/dev/"+req.Array, "--fail", "/dev/"+req.Device)
		if err != nil {
			return nil, fmt.Errorf("error marcando fallido /dev/%s: %s", req.Device, strings.TrimSpace(out))
		}
		return H{"ok": true, "step": req.Step, "message": fmt.Sprintf("/dev/%s marcado como fallido en /dev/%s", req.Device, req.Array)}, nil
	case "remove":
		if !isMember {
			return nil, bad("/dev/%s no es miembro de /dev/%s", req.Device, req.Array)
		}
		out, err := run("mdadm", "/dev/"+req.Array, "--remove", "/dev/"+req.Device)
		if err != nil {
			return nil, fmt.Errorf("error retirando /dev/%s: %s", req.Device, strings.TrimSpace(out))
		}
		return H{"ok": true, "step": req.Step, "message": fmt.Sprintf("/dev/%s retirado de /dev/%s", req.Device, req.Array)}, nil
	case "add-replacement":
		targetBase := baseBlockName(req.Device)
		for _, a := range parseMdstat() {
			for _, m := range a.Devices {
				if baseBlockName(m.Name) == targetBase {
					return nil, bad("el disco /dev/%s ya pertenece al array activo /dev/%s", targetBase, a.Name)
				}
			}
		}
		var candDisk *Disk
		for _, d := range disksFrom(allDevs) {
			if d.Name == targetBase {
				dc := d
				candDisk = &dc
				break
			}
		}
		if candDisk == nil {
			return nil, bad("disco no encontrado: /dev/%s", targetBase)
		}
		if candDisk.System {
			return nil, bad("el disco /dev/%s es un disco de sistema protegido", targetBase)
		}
		if candDisk.Health == "FAILED" {
			return nil, bad("el disco /dev/%s reporta fallo SMART; usa una unidad sana", targetBase)
		}
		if minB := minRaidMemberBytes(*target); minB > 0 && candDisk.Size > 0 && candDisk.Size < minB {
			return nil, bad("el disco /dev/%s es más pequeño que el tamaño requerido del array /dev/%s", targetBase, req.Array)
		}
		for _, d := range allDevs {
			if d.Name == targetBase && hasExistingFSOrChildren(d) {
				return nil, bad("el disco /dev/%s contiene particiones, sistemas de archivos o datos activos; límpialo explícitamente antes", d.Name)
			}
		}

		devTarget := req.Device
		if runtime.GOARCH == "arm" && reDev.MatchString(devTarget) && strings.HasPrefix(devTarget, "sd") && md0Exists() && !diskInArray(devTarget, "md0") {
			dataPart, err := prepareRN104DiskMirror(devTarget)
			if err != nil {
				return nil, err
			}
			// prepareRN104DiskMirror already joins p1->md0 and p2->md1; never pass dataPart (sdX3) to md0/md1!
			if req.Array == "md0" || req.Array == "md1" {
				return H{"ok": true, "step": req.Step, "message": fmt.Sprintf("/dev/%s preparado y unido automáticamente a md0/md1 (reconstrucción iniciada)", devTarget)}, nil
			}
			devTarget = dataPart
		} else if reDev.MatchString(devTarget) && isSys {
			return nil, bad("para el array de sistema x86-64 debes proporcionar la partición preparada correspondiente")
		} else if reDev.MatchString(devTarget) {
			if _, err := exec.LookPath("wipefs"); err == nil {
				if out, werr := run("wipefs", "-a", "/dev/"+devTarget); werr != nil {
					return nil, fmt.Errorf("error limpiando firmas previas en /dev/%s: %s", devTarget, strings.TrimSpace(out))
				}
			}
		}
		out, err := run("mdadm", "/dev/"+req.Array, "--add", "/dev/"+devTarget)
		if err != nil {
			return nil, fmt.Errorf("error añadiendo /dev/%s a /dev/%s: %s", devTarget, req.Array, strings.TrimSpace(out))
		}
		return H{"ok": true, "step": req.Step, "message": fmt.Sprintf("/dev/%s añadido a /dev/%s — reconstrucción iniciada", devTarget, req.Array)}, nil
	}
	return nil, bad("paso no soportado")
}
