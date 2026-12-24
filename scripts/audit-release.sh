#!/bin/bash
# JecoNAS OS — Auditoría automatizada en 4 bloques previa a compilación/release.
set -euo pipefail

TOP="$(cd "$(dirname "$0")/.." && pwd)"
. "$TOP/config.env"

FAILS=0
WARNS=0

pass() { echo "  [PASS] $*"; }
warn() { echo "  [WARN] $*"; WARNS=$((WARNS + 1)); }
fail() { echo "  [FAIL] $*"; FAILS=$((FAILS + 1)); }

echo "================================================================="
echo " JecoNAS OS Release Audit (v${JN_VERSION}) — $TOP"
echo "================================================================="

echo ""
echo "=== [Bloque 1/4] Código Go, Tests (-race), Seguridad y Frontend ==="

for mod in "$TOP/panel" "$TOP/drive-client/app" "$TOP/tools/rustdesk-setup" "$TOP/tools/jeconas-finder" "$TOP/tools/finderlib"; do
  rel="${mod#$TOP/}"
  if (cd "$mod" && go vet ./...); then
    pass "go vet ($rel)"
  else
    fail "go vet ($rel)"
  fi
done

for mod in "$TOP/drive-client/app" "$TOP/drive-client/installer" "$TOP/tools/rustdesk-setup" "$TOP/tools/jeconas-finder" "$TOP/tools/finderlib"; do
  rel="${mod#$TOP/}"
  if (cd "$mod" && GOOS=windows GOARCH=amd64 go vet ./...); then
    pass "GOOS=windows GOARCH=amd64 go vet ($rel)"
  else
    fail "GOOS=windows GOARCH=amd64 go vet ($rel)"
  fi
done

for mod in "$TOP/panel" "$TOP/drive-client/app" "$TOP/tools/rustdesk-setup" "$TOP/tools/jeconas-finder" "$TOP/tools/finderlib"; do
  rel="${mod#$TOP/}"
  if (cd "$mod" && go test -count=1 -race ./... >/tmp/jn_test.log 2>&1); then
    pass "go test -count=1 -race ($rel)"
  else
    fail "go test -count=1 -race ($rel)"
    tail -n 20 /tmp/jn_test.log || true
  fi
done

if command -v node >/dev/null 2>&1; then
  if node --check "$TOP/panel/web/app.js" 2>/tmp/jn_js.log; then
    pass "node --check panel/web/app.js"
  else
    fail "node --check panel/web/app.js"
    cat /tmp/jn_js.log || true
  fi
else
  warn "node no instalado; omitiendo sintaxis JS"
fi

if python3 - "$TOP" <<'PY'
import re, sys
from pathlib import Path
from html.parser import HTMLParser

top = Path(sys.argv[1])
html_text = (top / "panel/web/index.html").read_text(encoding="utf-8")
js_text = (top / "panel/web/app.js").read_text(encoding="utf-8")

# Recoger todos los IDs estáticos en index.html y verificar que no haya IDs duplicados
raw_html_ids = re.findall(r'\bid=["\']([A-Za-z0-9_-]+)["\']', html_text)
dup_ids = sorted({x for x in raw_html_ids if raw_html_ids.count(x) > 1})
if dup_ids:
    print("IDs duplicados en index.html:", ", ".join(dup_ids))
    sys.exit(1)
html_ids = set(raw_html_ids)
dyn_ids = set(re.findall(r'\bid=["\']([A-Za-z0-9_-]+)["\']', js_text))
dyn_ids.update(re.findall(r'\bid=([A-Za-z0-9_-]+)', js_text))
dyn_ids.update(re.findall(r'\.id\s*=\s*["\']([A-Za-z0-9_-]+)["\']', js_text))
all_ids = html_ids | dyn_ids

# Buscar document.getElementById('...') literales sin interpolación usados sin ? ni guarda
missing = []
for m in re.finditer(r"document\.getElementById\(\s*(['\"])([A-Za-z0-9_-]+)\1\s*\)", js_text):
    ident = m.group(2)
    if ident not in all_ids:
        after = js_text[m.end():m.end()+4]
        before = js_text[max(0, m.start()-40):m.start()]
        # Permitir comprobaciones opcionales (const el = getElementById(...); if (el) ...)
        if re.search(r'(?:const|let|var)\s+\w+\s*=\s*$', before) or after.startswith("?."):
            continue
        line = js_text.count("\n", 0, m.start()) + 1
        missing.append(f"L{line}: #{ident}")

if missing:
    print("IDs huérfanos en app.js:", ", ".join(missing))
    sys.exit(1)

class SanityParser(HTMLParser):
    def __init__(self):
        super().__init__()
        self.stack = []
        self.void = {"meta","link","input","br","hr","img","source","area","base","col","embed","param","track","wbr"}
    def handle_starttag(self, tag, attrs):
        if tag not in self.void:
            self.stack.append(tag)
    def handle_endtag(self, tag):
        if tag in self.void:
            return
        if tag in self.stack:
            while self.stack:
                t = self.stack.pop()
                if t == tag:
                    break

p = SanityParser()
p.feed(html_text)
if p.stack:
    print("Etiquetas HTML sin cerrar:", p.stack)
    sys.exit(1)
PY
then
  pass "Integridad DOM getElementById + balance HTML (panel/web/)"
else
  fail "Integridad DOM / HTML en panel/web/"
fi

# Privacidad: cero rastros personales en archivos trackeados y nuevos (untracked)
if git -C "$TOP" grep --untracked -nI -E 'COSAS_JESUS|PELICULAS_Y_SERIES|NAS_18TB|Movil-Phenom|jeronas|192\.168\.2\.' -- . ':!build' ':!build-amd64' ':!*.exe' ':!*.ico' ':!*.syso' ':!scripts/audit-release.sh' >/tmp/jn_priv.log 2>/dev/null; then
  fail "Se encontraron posibles datos personales en archivos trackeados:"
  cat /tmp/jn_priv.log
else
  pass "Escaneo de privacidad limpio (0 referencias personales)"
fi

# SAST rápido en Go
if grep -rnE 'exec\.Command\(\s*"sh"\s*,\s*"-c"' "$TOP/panel" "$TOP/drive-client" "$TOP/tools" 2>/dev/null | grep -v '_test\.go:' | grep -v 'updater_other' >/tmp/jn_sast.log; then
  warn "Revisar llamadas sh -c en Go:"
  cat /tmp/jn_sast.log
else
  pass "SAST Go: sin exec.Command(\"sh\", \"-c\") en handlers"
fi

if grep -qE 'HttpOnly:\s*true' "$TOP/panel/util.go" && grep -qE 'SameSite:\s*http\.SameSite(Strict|Lax)Mode' "$TOP/panel/util.go"; then
  pass "Cookies de sesión con HttpOnly y SameSite Strict/Lax"
else
  fail "Faltan flags HttpOnly/SameSite en panel/util.go"
fi

echo ""
echo "=== [Bloque 2/4] Scripts, Python e Initrd BusyBox ==="

sh_fail=0
for f in "$TOP/build.sh" "$TOP/build-amd64.sh" "$TOP"/scripts/*.sh; do
  [ -f "$f" ] || continue
  if grep -q $'\r' "$f"; then
    fail "CRLF detectado en ${f#$TOP/}"
    sh_fail=1
  fi
  if ! bash -n "$f"; then
    fail "Error de sintaxis bash -n en ${f#$TOP/}"
    sh_fail=1
  fi
done
[ "$sh_fail" -eq 0 ] && pass "bash -n y finales LF correctos en todos los scripts"

if python3 -m py_compile "$TOP"/scripts/*.py; then
  rm -rf "$TOP/scripts/__pycache__"
  pass "py_compile en scripts/*.py"
else
  rm -rf "$TOP/scripts/__pycache__"
  fail "py_compile en scripts/*.py"
fi

if [ -f "$TOP/build/initrd/init" ]; then
  if command -v busybox >/dev/null 2>&1; then
    for isrc in "$TOP/build/initrd/init" "$TOP/build/initrd/sbin/jeconas-disk-init" "$TOP/build/initrd-usb-recovery/init"; do
      [ -f "$isrc" ] || continue
      if busybox ash -n "$isrc"; then
        pass "busybox ash -n ${isrc#$TOP/}"
      else
        fail "busybox ash -n ${isrc#$TOP/}"
      fi
    done
    if grep -Eq 'removable.*echo 0.*=[[:space:]]*"1"[[:space:]]*\][[:space:]]*&&' "$TOP/build/initrd/init"; then
      fail "build/initrd/init contiene fallback fail-open removable || echo 0"
    else
      pass "build/initrd/init usa removable fail-closed en rutas SATA y USB"
    fi
  else
    warn "busybox no disponible para ash -n"
  fi
else
  warn "build/initrd/init aún no generado (se omite ash -n)"
fi

echo ""
echo "=== [Bloque 3/4] RootFS ensamblado y Binarios ==="

if [ -d "$ROOTFS" ] && [ -f "$ROOTFS/usr/local/bin/jeconas-panel" ]; then
  ft=$(file -b "$ROOTFS/usr/local/bin/jeconas-panel" || true)
  if echo "$ft" | grep -q "ELF 32-bit LSB executable, ARM"; then
    pass "RootFS ARMv7 jeconas-panel ($ft)"
  else
    fail "RootFS jeconas-panel arquitectura inesperada: $ft"
  fi
  if [ -f "$ROOTFS/usr/share/jeconas/JecoNAS-Sync-Setup.exe" ] && [ -f "$ROOTFS/usr/share/jeconas/JecoNAS-RustDesk-Setup.exe" ]; then
    pass "Instaladores Windows embebidos en RootFS ARM (/usr/share/jeconas/)"
  else
    fail "Faltan instaladores Windows en $ROOTFS/usr/share/jeconas/"
  fi
  if [ -x "$ROOTFS/usr/sbin/sgdisk" ] || [ -x "$ROOTFS/sbin/sgdisk" ]; then
    pass "gdisk/sgdisk presente en RootFS ARM"
  else
    fail "Falta sgdisk (paquete gdisk) en RootFS ARM"
  fi
  if [ -f "$ROOTFS/etc/smartd.conf" ] && grep -Eq 'DEVICESCAN.*-i[[:space:]]+[0-9]+' "$ROOTFS/etc/smartd.conf"; then
    fail "smartd.conf contiene directiva invalida -i <N> (usar smartd_opts en /etc/default/smartmontools)"
  elif [ -f "$ROOTFS/etc/smartd.conf" ]; then
    pass "smartd.conf valido en RootFS ARM"
  else
    fail "Falta smartd.conf en RootFS ARM"
  fi
  if python3 - "$TOP" "$ROOTFS" <<'PY' >/tmp/jn_svc.log 2>&1
import glob, os, re, sys
top, rootfs = sys.argv[1], sys.argv[2]
errs = []

for rel in ["scripts/03-rootfs-assemble.sh", "scripts/amd64-01-payload.sh"]:
    txt = open(os.path.join(top, rel), encoding="utf-8").read()
    m = re.search(r"jeconas-keys\.conf.*?\n(.*?)\n[A-Z]*EOF", txt, re.S)
    blk = m.group(1) if m else ""
    lines = [l.strip() for l in blk.splitlines() if l.strip()]
    if "ExecStartPre=" not in lines or "ExecStartPre=/usr/bin/ssh-keygen -A" not in lines or "ExecStartPre=/usr/sbin/sshd -t" not in lines:
        errs.append(f"{rel}: ssh.service.d/jeconas-keys.conf debe limpiar ExecStartPre= y ejecutar ssh-keygen -A antes de sshd -t")
    elif lines.index("ExecStartPre=") > lines.index("ExecStartPre=/usr/bin/ssh-keygen -A") or lines.index("ExecStartPre=/usr/bin/ssh-keygen -A") > lines.index("ExecStartPre=/usr/sbin/sshd -t"):
        errs.append(f"{rel}: orden invalido en ExecStartPre de ssh.service.d/jeconas-keys.conf")

ssh_dropin = os.path.join(rootfs, "etc/systemd/system/ssh.service.d/jeconas-keys.conf")
if os.path.isfile(ssh_dropin):
    lines = [l.strip() for l in open(ssh_dropin, encoding="utf-8") if l.strip()]
    if "ExecStartPre=" not in lines or "ExecStartPre=/usr/bin/ssh-keygen -A" not in lines or "ExecStartPre=/usr/sbin/sshd -t" not in lines:
        errs.append("RootFS ssh.service.d/jeconas-keys.conf incompleto")
    elif lines.index("ExecStartPre=") > lines.index("ExecStartPre=/usr/bin/ssh-keygen -A") or lines.index("ExecStartPre=/usr/bin/ssh-keygen -A") > lines.index("ExecStartPre=/usr/sbin/sshd -t"):
        errs.append("RootFS ssh.service.d/jeconas-keys.conf orden invalido")
else:
    errs.append("Falta etc/systemd/system/ssh.service.d/jeconas-keys.conf en RootFS")

for unit in sorted(glob.glob(os.path.join(rootfs, "lib/systemd/system/jeconas-*.service"))):
    for line in open(unit, encoding="utf-8"):
        m = re.match(r"^Exec(?:Start|StartPre|StartPost|Reload|Stop)=(.+)$", line.strip())
        if m:
            exe = m.group(1).lstrip("-+@!").split()[0]
            if not (os.path.exists(rootfs + exe) or os.path.exists(rootfs + "/usr" + exe)):
                errs.append(f"{os.path.basename(unit)}: binario faltante {exe}")

for cfg in [
    "/etc/smartd.conf",
    "/etc/default/smartmontools",
    "/etc/ssh/sshd_config.d/jeconas.conf",
    "/etc/rsyncd.conf",
    "/etc/vsftpd.conf",
    "/etc/samba/smb.conf",
]:
    if not os.path.isfile(rootfs + cfg):
        errs.append(f"Falta configuracion de servicio: {cfg}")

nut_conf = os.path.join(rootfs, "etc/nut/nut.conf")
if os.path.isdir(os.path.join(rootfs, "etc/nut")):
    if not os.path.isfile(nut_conf) or "MODE=none" not in open(nut_conf, encoding="utf-8", errors="ignore").read():
        errs.append("etc/nut/nut.conf no contiene MODE=none")
    if (os.stat(os.path.join(rootfs, "etc/nut")).st_mode & 0o777) != 0o750:
        errs.append("etc/nut no tiene permisos 0750")

if errs:
    print("\n".join(errs))
    sys.exit(1)
PY
  then
    pass "Unidades systemd, ExecStartPre (ssh-keygen) y configs de demonios OK"
  else
    fail "Fallo validando servicios systemd/configs en RootFS:"
    cat /tmp/jn_svc.log || true
  fi
  if [ -f "$ROOTFS/etc/dpkg/dpkg.cfg.d/90jeconas-nodoc" ] || [ ! -f "$ROOTFS/etc/dpkg/dpkg.cfg.d/01-jeconas-nodoc" ]; then
    fail "Config dpkg nodoc inválida en RootFS (debe existir 01-jeconas-nodoc y NO 90jeconas-nodoc)"
  else
    pass "Config dpkg 01-jeconas-nodoc correcta en RootFS"
  fi
  if [ "$JN_HDR_VERSION" = "7.0.0" ]; then
    pass "JN_HDR_VERSION fijo en 7.0.0"
  else
    fail "JN_HDR_VERSION debe permanecer en 7.0.0 (actual: $JN_HDR_VERSION)"
  fi
  if arm-linux-gnueabihf-gcc -Os -Wall -Wextra -Werror -static -o /tmp/jn_initrd_chk "$TOP/initrd/jeconas-initrd-web.c" 2>/tmp/jn_c.log; then
    rm -f /tmp/jn_initrd_chk /tmp/jn_c.log
    pass "initrd/jeconas-initrd-web.c compila limpio (-Wall -Wextra -Werror)"
  else
    fail "initrd/jeconas-initrd-web.c falló compilación:"
    cat /tmp/jn_c.log || true
    rm -f /tmp/jn_initrd_chk /tmp/jn_c.log
  fi
  bad_own=$(find "$ROOTFS/lib/modules" "$ROOTFS/usr/local/bin" "$ROOTFS/usr/local/sbin" "$ROOTFS/usr/share/jeconas" \( ! -uid 0 -o ! -gid 0 \) 2>/dev/null | head -n 5 || true)
  if [ -z "$bad_own" ]; then
    pass "Propiedad root:root verificada en módulos, binarios y assets"
  else
    fail "Archivos con UID/GID != 0:0 en RootFS: $bad_own"
  fi
else
  warn "RootFS no ensamblado todavía (ejecutar scripts/03-rootfs-assemble.sh)"
fi

echo ""
echo "=== [Bloque 4/4] Límites NAND RN104 y Checksums de Release ==="

if [ -d "$PAYLOAD" ]; then
  check_limit() {
    local path="$1" max="$2" label="$3"
    if [ -f "$path" ]; then
      local sz
      sz=$(stat -c%s "$path")
      if [ "$sz" -le "$max" ]; then
        pass "$label: $((sz / 1024)) KiB <= $((max / 1024)) KiB"
      else
        fail "$label EXCEDE límite NAND: $sz > $max bytes"
      fi
    else
      fail "$label ausente en $PAYLOAD ($path)"
    fi
  }
  check_limit "$PAYLOAD/kernel" "$KERNEL_MAX" "kernel"
  check_limit "$PAYLOAD/initrd.gz" "$INITRD_MAX" "initrd.gz"
  check_limit "$PAYLOAD/root.tlz" "$ROOTTLZ_MAX" "root.tlz"
else
  warn "build/payload aún no generado"
fi

# Validación ISO x86-64 (El Torito BIOS+UEFI, MBR 55 AA) y preseed/TUI wizard
if [ -f "$TOP/scripts/amd64-disk-wizard.sh" ]; then
  if sh -n "$TOP/scripts/amd64-disk-wizard.sh" && grep -q '/cdrom' "$TOP/scripts/amd64-disk-wizard.sh" && grep -q 'JECONAS_' "$TOP/scripts/amd64-disk-wizard.sh"; then
    pass "amd64-disk-wizard.sh sintaxis sh -n y guardia fail-closed (/cdrom, JECONAS_) OK"
  else
    fail "amd64-disk-wizard.sh inválido o sin guardia fail-closed del medio de instalación"
  fi
fi
if grep -q 'iperf3 iperf3/start_daemon boolean false' "$TOP/scripts/amd64-01-payload.sh"; then
  pass "preseed-common.cfg preconfigura iperf3/start_daemon boolean false"
else
  fail "falta preseed iperf3/start_daemon boolean false en scripts/amd64-01-payload.sh"
fi

FW_DIR="/mnt/j/Google Antigravity/JecoNAS OS/firmware"
APP_WIN_DIR="/mnt/j/Google Antigravity/JecoNAS OS/apps/windows"
ISO_FILE="$FW_DIR/JecoNAS-${JN_VERSION}-amd64.iso"
if [ -f "$ISO_FILE" ]; then
  if python3 - "$ISO_FILE" <<'PY' >/tmp/jn_iso.log 2>&1
import sys
with open(sys.argv[1], "rb") as f:
    mbr = f.read(512)
if len(mbr) < 512 or mbr[510:512] != b"\x55\xaa":
    print("MBR signature 55 AA missing")
    sys.exit(1)
print("MBR 55 AA OK")
PY
  then
    pass "ISO $JN_VERSION firma MBR 55 AA válida"
  else
    fail "ISO $JN_VERSION sin firma MBR 55 AA válida"
    cat /tmp/jn_iso.log || true
  fi
  if command -v xorriso >/dev/null 2>&1; then
    et_out=$(xorriso -indev "$ISO_FILE" -report_el_torito plain 2>&1 || true)
    if echo "$et_out" | grep -qi 'BIOS' && echo "$et_out" | grep -qi 'UEFI'; then
      pass "ISO $JN_VERSION El Torito BIOS Legacy + UEFI presentes"
    else
      fail "ISO $JN_VERSION faltan entradas El Torito BIOS+UEFI"
      echo "$et_out" | head -n 20 || true
    fi
  fi
  rm -f /tmp/jn_iso.log
fi

if [ -f "$FW_DIR/SHA256SUMS.txt" ]; then
  if python3 - "$FW_DIR" "$APP_WIN_DIR" "$JN_VERSION" "$WIN_DRV_SHA" "$WIN_RD_SHA" <<'PY' >/tmp/jn_sha.log 2>&1
import hashlib, sys
from pathlib import Path

fw_dir = Path(sys.argv[1])
app_dir = Path(sys.argv[2])
ver, want_drv, want_rd = sys.argv[3], sys.argv[4].lower(), sys.argv[5].lower()
bad = False
seen = {}
for raw in (fw_dir / "SHA256SUMS.txt").read_text(encoding="utf-8").splitlines():
    line = raw.strip()
    if not line:
        continue
    parts = line.split(None, 1)
    if len(parts) != 2:
        continue
    expected, fname = parts[0].lower(), parts[1].strip().lstrip("*")
    cand = fw_dir / fname
    if not cand.is_file() and (app_dir / fname).is_file():
        cand = app_dir / fname
    if not cand.is_file():
        print(f"{fname}: MISSING")
        bad = True
        continue
    h = hashlib.sha256()
    with cand.open("rb") as f:
        for chunk in iter(lambda: f.read(1 << 20), b""):
            h.update(chunk)
    got = h.hexdigest().lower()
    seen[fname] = got
    if got != expected:
        print(f"{fname}: MISMATCH (got {got}, expected {expected})")
        bad = True
    else:
        print(f"{fname}: OK")
for req in [
    f"JecoNAS-{ver}-arm.img",
    f"JecoNAS-{ver}-amd64.jup",
    f"JecoNAS-{ver}-amd64.iso",
    f"JecoNAS-{ver}-RN104-USB-Recovery.zip",
    "JecoNAS-Finder.exe",
    "JecoNAS-RustDesk-Setup.exe",
    "JecoNAS-Sync-Setup.exe",
]:
    if req not in seen:
        print(f"REQUIRED_MISSING_IN_SHA256SUMS: {req}")
        bad = True
if seen.get("JecoNAS-Sync-Setup.exe") != want_drv:
    print("WIN_DRV_SHA mismatch vs config.env")
    bad = True
if seen.get("JecoNAS-RustDesk-Setup.exe") != want_rd:
    print("WIN_RD_SHA mismatch vs config.env")
    bad = True
sys.exit(1 if bad else 0)
PY
  then
    pass "SHA256SUMS.txt verificado al 100%"
  else
    fail "Fallo verificando SHA256SUMS.txt:"
    cat /tmp/jn_sha.log || true
  fi
else
  warn "No existe $FW_DIR/SHA256SUMS.txt"
fi

echo ""
echo "================================================================="
echo " RESULTADO AUDITORÍA: $FAILS fallo(s), $WARNS aviso(s)"
echo "================================================================="
rm -f /tmp/jn_test.log /tmp/jn_js.log /tmp/jn_priv.log /tmp/jn_sast.log /tmp/jn_sha.log /tmp/jn_svc.log
[ "$FAILS" -eq 0 ]
