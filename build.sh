#!/bin/bash
# Master build script for JecoNAS 7.0.0 (ReadyNAS RN104)
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
cd "$SCRIPT_DIR"

. "$SCRIPT_DIR/config.env"
echo "=========================================================="
echo "    INICIANDO CONSTRUCCION JECONAS ${JN_VERSION} (RN104 ARMHF)   "
echo "=========================================================="

# 1. Dependencias del host
bash scripts/00-host-deps.sh

# 2. RootFS Base Debian 13 (armhf)
bash scripts/01-rootfs.sh

# 3. Kernel LTS Marvell Armada 370 + DTB
bash scripts/02-kernel.sh

# 4. Compilacion Panel Web en Go
echo "=== Compilando Panel Web (Go ${JN_VERSION}) para x86_64 y ARMv7 ==="
cd "$SCRIPT_DIR/panel"
go mod tidy
# Compilacion x86_64 (para pruebas en host)
go build -ldflags "-s -w -X main.Version=${JN_VERSION} -X main.SyncClientVersion=${WIN_SYNC_VERSION}" -o jeconas-panel-amd64
# Compilacion ARMv7 estática para el firmware
CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=7 go build -trimpath -ldflags "-s -w -X main.Version=${JN_VERSION} -X main.SyncClientVersion=${WIN_SYNC_VERSION}" -o jeconas-panel-arm
cd "$SCRIPT_DIR"

# 5. Ensamblaje y personalizacion del rootfs
bash scripts/03-rootfs-assemble.sh

# 6. Empaquetado final en formato Netgear .img
bash scripts/04-package-img.sh

echo "=========================================================="
echo "    CONSTRUCCION FINALIZADA CON EXITO                     "
echo "=========================================================="
