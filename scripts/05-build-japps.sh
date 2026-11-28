#!/bin/bash
# [5] Empaquetado offline de aplicaciones modulares JecoNAS (.japp) para volumen de datos
set -euo pipefail
. "$(dirname "$0")/../config.env"

APPS_OUT="/mnt/j/Google Antigravity/JecoNAS OS/apps"
mkdir -p "$BUILD/cache" "$APPS_OUT"

# 1. RustDesk Server 1.1.16 (hbbs + hbbr estáticos ARMv7)
RD_ZIP="$BUILD/cache/rustdesk-server-linux-armv7.zip"
RD_SHA="2e832e901680bc4eb8d5d17df867e2bc9731c0bdf064b27c35084494fc279be2"
if [ ! -f "$RD_ZIP" ]; then
    echo "[japp] Descargando RustDesk Server 1.1.16 armv7..."
    curl -fsSL "https://github.com/rustdesk/rustdesk-server/releases/download/1.1.16/rustdesk-server-linux-armv7.zip" -o "${RD_ZIP}.part"
    mv -f "${RD_ZIP}.part" "$RD_ZIP"
fi
echo "${RD_SHA}  ${RD_ZIP}" | sha256sum -c -

WORK=$(mktemp -d)
trap 'rm -rf "$WORK"' EXIT

mkdir -p "$WORK/rd/payload"
python3 - "$RD_ZIP" "$WORK/rd/payload" <<'PYEOF'
import sys, zipfile, shutil, os
with zipfile.ZipFile(sys.argv[1]) as zf:
    for name in ("hbbs", "hbbr"):
        with zf.open("armv7/" + name) as src, open(os.path.join(sys.argv[2], name), "wb") as dst:
            shutil.copyfileobj(src, dst)
PYEOF
chmod 755 "$WORK/rd/payload/hbbs" "$WORK/rd/payload/hbbr"
HBBS_SHA=$(sha256sum "$WORK/rd/payload/hbbs" | awk '{print $1}')
HBBR_SHA=$(sha256sum "$WORK/rd/payload/hbbr" | awk '{print $1}')
cat > "$WORK/rd/manifest.json" <<EOF
{
  "id": "rustdesk",
  "name": "RustDesk Server",
  "version": "1.1.16",
  "arch": "armhf",
  "description": "Servidor propio ID (hbbs) y Relay (hbbr) con cifrado Ed25519.",
  "binaries": [
    {"path": "hbbs", "sha256": "${HBBS_SHA}"},
    {"path": "hbbr", "sha256": "${HBBR_SHA}"}
  ]
}
EOF
RD_JAPP="$APPS_OUT/rustdesk-server-1.1.16-armhf.japp"
tar --owner=0 --group=0 -czf "$RD_JAPP" -C "$WORK/rd" manifest.json payload

# 2. AirDC++ Web Client 2.14.0 (armhf VFPv3-D16 sin NEON + web-resources)
ADC_TAR="$BUILD/cache/airdcpp_2.14.0_webui-2.14.0_armhf_portable.tar.gz"
ADC_SHA="7ed56200762c23dc5a86881dfd4972706018ff268561873cf002adcefe333176"
if [ ! -f "$ADC_TAR" ]; then
    echo "[japp] Descargando AirDC++ 2.14.0 armhf..."
    curl -fsSL "https://web-builds.airdcpp.net/stable/airdcpp_2.14.0_webui-2.14.0_armhf_portable.tar.gz" -o "${ADC_TAR}.part"
    mv -f "${ADC_TAR}.part" "$ADC_TAR"
fi
echo "${ADC_SHA}  ${ADC_TAR}" | sha256sum -c -

mkdir -p "$WORK/adc/payload"
tar -xzf "$ADC_TAR" --strip-components=1 -C "$WORK/adc/payload"
chmod 755 "$WORK/adc/payload/airdcppd"
[ -x "$WORK/adc/payload/airdcppd" ] && [ -d "$WORK/adc/payload/web-resources" ] || { echo "ERROR: AirDC++ incompleto"; exit 1; }
ADC_BIN_SHA=$(sha256sum "$WORK/adc/payload/airdcppd" | awk '{print $1}')
cat > "$WORK/adc/manifest.json" <<EOF
{
  "id": "airdcpp",
  "name": "AirDC++ Web Client",
  "version": "2.14.0",
  "arch": "armhf",
  "description": "Cliente web Direct Connect ARMv7 (compatible Armada 370 sin NEON).",
  "binaries": [
    {"path": "airdcppd", "sha256": "${ADC_BIN_SHA}"}
  ]
}
EOF
ADC_JAPP="$APPS_OUT/airdcpp-2.14.0-armhf.japp"
tar --owner=0 --group=0 -czf "$ADC_JAPP" -C "$WORK/adc" manifest.json payload

echo "=== Paquetes .japp generados ==="
ls -lh "$RD_JAPP" "$ADC_JAPP"
sha256sum "$RD_JAPP" "$ADC_JAPP"
