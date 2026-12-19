#!/bin/bash
# [amd64-3] Empaqueta actualizacion offline ligera (.jup) para JecoNAS x86-64
set -euo pipefail
. "$(dirname "$0")/../config-amd64.env"

STAGE="$BUILD_AMD64/update-pkg"
rm -rf "$STAGE"
mkdir -p "$STAGE" "$(dirname "$OUT_UPDATE_JUP")"

echo "[amd64-update] Preparando paquete .jup v${JN_VERSION}+amd64..."
[ -x "$TOP/panel/jeconas-panel-amd64" ] || { echo "ERROR: falta $TOP/panel/jeconas-panel-amd64"; exit 1; }
install -m 0755 "$TOP/panel/jeconas-panel-amd64" "$STAGE/jeconas-panel"
PANEL_SHA=$(sha256sum "$STAGE/jeconas-panel" | awk '{print $1}')

[ -f "$WIN_DRV_EXE" ] || { echo "ERROR: falta $WIN_DRV_EXE"; exit 1; }
echo "${WIN_DRV_SHA}  ${WIN_DRV_EXE}" | sha256sum -c -
install -m 0644 "$WIN_DRV_EXE" "$STAGE/JecoNAS-Sync-Setup.exe"

[ -f "$WIN_RD_EXE" ] || { echo "ERROR: falta $WIN_RD_EXE"; exit 1; }
echo "${WIN_RD_SHA}  ${WIN_RD_EXE}" | sha256sum -c -
install -m 0644 "$WIN_RD_EXE" "$STAGE/JecoNAS-RustDesk-Setup.exe"

NOW_TS=$(date +%s)
cat > "$STAGE/manifest.json" <<EOF
{
  "product": "JecoNAS",
  "version": "${JN_VERSION}",
  "arch": "amd64",
  "descr": "JecoNAS ${JN_VERSION}+amd64 (x86-64)",
  "time": ${NOW_TS},
  "panelSha256": "${PANEL_SHA}",
  "winDriveSha256": "${WIN_DRV_SHA}",
  "winRustDeskSha256": "${WIN_RD_SHA}",
  "winSyncVersion": "${WIN_SYNC_VERSION:-${JN_VERSION}}"
}
EOF
chmod 0644 "$STAGE/manifest.json"

rm -f "$OUT_UPDATE_JUP" "$(dirname "$OUT_UPDATE_JUP")/JecoNAS-${JN_VERSION}-amd64-update.tar.gz"
tar --numeric-owner --owner=0 --group=0 -C "$STAGE" -czf "$OUT_UPDATE_JUP" manifest.json jeconas-panel JecoNAS-Sync-Setup.exe JecoNAS-RustDesk-Setup.exe
JUP_SIZE=$(stat -c %s "$OUT_UPDATE_JUP")
JUP_SHA=$(sha256sum "$OUT_UPDATE_JUP" | awk '{print $1}')
echo "================================================================"
echo " Actualizacion JecoNAS ${JN_VERSION}+amd64: $OUT_UPDATE_JUP ($(numfmt --to=iec "$JUP_SIZE"))"
echo " SHA-256: $JUP_SHA"
echo "================================================================"
