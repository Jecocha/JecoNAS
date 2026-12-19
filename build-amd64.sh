#!/bin/bash
# Build maestro JecoNAS x86-64 (amd64) sobre Debian 13 netinst ISO (BIOS+UEFI)
set -euo pipefail
cd "$(dirname "$0")"
. ./config-amd64.env

echo "=== Compilando panel Go (amd64 v${JN_VERSION}) ==="
(cd panel && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "-s -w -X main.Version=${JN_VERSION} -X main.SyncClientVersion=${WIN_SYNC_VERSION}" -o jeconas-panel-amd64 .)

bash scripts/amd64-01-payload.sh
bash scripts/amd64-02-remaster-iso.sh
bash scripts/amd64-03-update-pkg.sh
