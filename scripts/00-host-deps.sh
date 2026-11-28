#!/bin/bash
# Dependencias del host de compilacion (Debian 13 / WSL2)
set -euo pipefail
export DEBIAN_FRONTEND=noninteractive
apt-get update -qq
apt-get install -y -qq --no-install-recommends \
  debootstrap qemu-user-static binfmt-support u-boot-tools device-tree-compiler \
  golang-go git curl ca-certificates xz-utils lzma cpio file rsync python3 \
  gcc-arm-linux-gnueabihf libc6-dev-armhf-cross make bc bison flex libssl-dev libelf-dev kmod \
  build-essential perl >/dev/null
update-binfmts --enable qemu-arm 2>/dev/null || true
echo "[deps] OK: $(go version) | $(arm-linux-gnueabihf-gcc --version | head -1) | $(mkimage -V)"
