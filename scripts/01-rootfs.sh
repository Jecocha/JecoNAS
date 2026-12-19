#!/bin/bash
# [1] Rootfs Debian estable armhf limpio con debootstrap + qemu-arm-static
#     Resultado: build/rootfs-base.tar (cache reutilizable)
set -euo pipefail
. "$(dirname "$0")/../config.env"
BASE="$BUILD/rootfs-base"
OUT="$BUILD/rootfs-base.tar"

if [ -f "$OUT" ] && [ "${FORCE:-0}" != "1" ]; then
  echo "[rootfs] $OUT ya existe (FORCE=1 para regenerar)"; exit 0
fi

umount_all() {
  for m in dev/pts dev proc sys run; do mountpoint -q "$BASE/$m" && umount -l "$BASE/$m" || true; done
}
trap umount_all EXIT

umount_all
rm -rf "$BASE"; mkdir -p "$BASE"

echo "[rootfs] debootstrap stage 1 ($SUITE/$ARCH minbase)"
debootstrap --arch="$ARCH" --variant=minbase --foreign "$SUITE" "$BASE" "$MIRROR"
cp /usr/bin/qemu-arm-static "$BASE/usr/bin/"
echo "[rootfs] debootstrap stage 2 (qemu-arm-static)"
chroot "$BASE" /debootstrap/debootstrap --second-stage

# --- APT: estable + updates + security, sin recomendados, sin docs -----------
rm -f "$BASE/etc/apt/sources.list"
cat > "$BASE/etc/apt/sources.list.d/debian.sources" <<EOF
Types: deb
URIs: $MIRROR
Suites: $SUITE $SUITE-updates
Components: main contrib non-free-firmware
Signed-By: /usr/share/keyrings/debian-archive-keyring.gpg

Types: deb
URIs: http://security.debian.org/debian-security
Suites: $SUITE-security
Components: main contrib non-free-firmware
Signed-By: /usr/share/keyrings/debian-archive-keyring.gpg
EOF
cat > "$BASE/etc/apt/apt.conf.d/90jeconas" <<'EOF'
APT::Install-Recommends "false";
APT::Install-Suggests "false";
Acquire::Languages "none";
EOF
cat > "$BASE/etc/dpkg/dpkg.cfg.d/01-jeconas-nodoc" <<'EOF'
path-exclude=/usr/share/doc/*
path-include=/usr/share/doc/*/copyright
path-exclude=/usr/share/man/*
path-exclude=/usr/share/info/*
path-exclude=/usr/share/lintian/*
path-exclude=/usr/share/locale/*
path-include=/usr/share/locale/es*
path-include=/usr/share/locale/en*
path-include=/usr/share/locale/locale.alias
path-exclude=/usr/share/groff/*
path-exclude=/usr/share/linda/*
EOF
printf '#!/bin/sh\nexit 101\n' > "$BASE/usr/sbin/policy-rc.d"; chmod 755 "$BASE/usr/sbin/policy-rc.d"
cp -L /etc/resolv.conf "$BASE/etc/resolv.conf"

mount -t proc proc "$BASE/proc"; mount -t sysfs sys "$BASE/sys"
mount --bind /dev "$BASE/dev"; mount --bind /dev/pts "$BASE/dev/pts"
mount -t tmpfs tmpfs "$BASE/run"

echo "[rootfs] apt-get install paquetes JecoNAS"
chroot "$BASE" /usr/bin/env DEBIAN_FRONTEND=noninteractive apt-get update
chroot "$BASE" /usr/bin/env DEBIAN_FRONTEND=noninteractive apt-get -y -o Dpkg::Options::=--force-confdef dist-upgrade
# mdadm/samba preguntan por debconf: respuestas no interactivas
chroot "$BASE" /usr/bin/env DEBIAN_FRONTEND=noninteractive apt-get install -y $PKGS
# busybox-static armhf para el initrd (solo se descarga, no se instala)
mkdir -p "$BUILD/debs"
chroot "$BASE" /bin/sh -c "cd /tmp && apt-get download busybox-static" 
mv "$BASE"/tmp/busybox-static_*.deb "$BUILD/debs/"

chroot "$BASE" apt-get clean
rm -rf "$BASE"/var/lib/apt/lists/* "$BASE"/var/cache/apt/*.bin "$BASE"/tmp/*
umount_all
trap - EXIT

echo "[rootfs] empaquetando cache $OUT"
tar --numeric-owner -cpf "$OUT" -C "$BASE" .
du -sh "$BASE"
echo "[rootfs] OK"
