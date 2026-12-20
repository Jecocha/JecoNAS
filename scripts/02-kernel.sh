#!/bin/bash
# [2] Kernel LTS para el RN104 (Armada 370) -> uImage (zImage + DTB concatenado)
#
# Por que no linux-image-marvell / linux-image-armmp de Debian:
#  * linux-image-marvell solo existe para armel (Kirkwood/Orion, ARMv5).
#  * linux-image-armmp (armhf) pesa ~5.5 MiB y el U-Boot del RN104 solo lee
#    0x400000 (4 MiB) de la particion uImage ('nand read 0x2000000 0x200000 0x400000').
#  * Ademas U-Boot pasa su propio FDT (bootm k i fdt): hace falta el parche
#    patch-atags-fdt.py para que un DTB concatenado conserve el initrd.
# Por eso se compila el ultimo kernel LTS de kernel.org con config mvebu recortada.
set -euo pipefail
. "$(dirname "$0")/../config.env"
mkdir -p "$KSRC_DIR" "$PAYLOAD"
cd "$KSRC_DIR"
export ARCH=arm CROSS_COMPILE="$CROSS"

# --- 1. version LTS fijada + verificacion SHA256 obligatoria ----------------
KVER="${KVER:-6.18.65}"
PINNED_SHA256="c92606f956f09dc50b5a0e2af9e86763fce27ada1647de97f8d1ac8cfc95801d"
echo "[kernel] Version LTS fijada: $KVER"
MAJ=${KVER%%.*}
TARBALL="linux-$KVER.tar.xz"
if [ ! -f "$TARBALL" ]; then
  curl -fL -o "$TARBALL.part" "https://cdn.kernel.org/pub/linux/kernel/v${MAJ}.x/$TARBALL"
  mv "$TARBALL.part" "$TARBALL"
fi
if [ "$KVER" = "6.18.65" ]; then
  echo "${PINNED_SHA256}  ${TARBALL}" | sha256sum -c -
elif [ -n "${KVER_SHA256:-}" ]; then
  echo "${KVER_SHA256}  ${TARBALL}" | sha256sum -c -
else
  echo "[kernel] ERROR: define KVER_SHA256 para compilar una version distinta de 6.18.65"
  exit 1
fi
SRC="$KSRC_DIR/linux-$KVER"
if [ ! -d "$SRC" ]; then tar -xf "$TARBALL"; fi
echo "$KVER" > "$KSRC_DIR/KVER"

# --- 2. parches: initrd desde el FDT de U-Boot + DTS (bootargs, LCD) --------
python3 "$TOP/kernel/patch-atags-fdt.py" "$SRC/arch/arm/boot/compressed/atags_to_fdt.c"

DTS="$SRC/arch/arm/boot/dts/marvell/armada-370-netgear-rn104.dts"
[ -f "$DTS" ] || DTS="$SRC/arch/arm/boot/dts/armada-370-netgear-rn104.dts"
if ! grep -q JECONAS "$DTS"; then
  cp "$DTS" "$DTS.orig"
  # bootargs propios: el DTB concatenado manda sobre los del U-Boot
  cat >> "$DTS" <<'EOF'

/* JECONAS: linea de comandos del kernel */
/ {
	chosen {
		bootargs = "console=ttyS0,115200 panic=10 loglevel=5";
	};
};
EOF
  # LCD frontal 2x16 (HD44780 por GPIO, pinout publicado en forum.doozan.com).
  # Solo se anade si esas GPIO no las usa ya el DTS oficial.
  if [ "${LCD:-1}" = "1" ] && ! grep -Eq "&gpio1 (2[1-79])[^0-9]" "$DTS.orig"; then
    cat >> "$DTS" <<'EOF'

/* JECONAS: LCD frontal (hd44780 + charlcd -> /dev/lcd) */
/ {
	auxdisplay {
		compatible = "hit,hd44780";
		data-gpios = <&gpio1 25 GPIO_ACTIVE_HIGH>,
			     <&gpio1 26 GPIO_ACTIVE_HIGH>,
			     <&gpio1 27 GPIO_ACTIVE_HIGH>,
			     <&gpio1 29 GPIO_ACTIVE_HIGH>;
		enable-gpios = <&gpio1 24 GPIO_ACTIVE_HIGH>;
		rs-gpios = <&gpio1 22 GPIO_ACTIVE_HIGH>;
		rw-gpios = <&gpio1 23 GPIO_ACTIVE_HIGH>;
		backlight-gpios = <&gpio1 21 GPIO_ACTIVE_LOW>;
		display-height-chars = <2>;
		display-width-chars = <16>;
	};
};
EOF
    echo "[kernel] Nodo LCD anadido al DTS"
  else
    echo "[kernel] AVISO: LCD no anadido (conflicto de GPIO o LCD=0)"
  fi
fi

# --- 3. configuracion y compilacion -------------------------------------------
cd "$SRC"
make -s mvebu_v7_defconfig
./scripts/kconfig/merge_config.sh -m .config "$TOP/kernel/jeconas.config" >/dev/null
make -s olddefconfig
for opt in ARM_APPENDED_DTB ARM_ATAG_DTB_COMPAT KERNEL_XZ BTRFS_FS MD_RAID1 SATA_MV MTD_NAND_MARVELL UBIFS_FS MVNETA HD44780 RD_XZ CGROUPS RTC_DRV_DS1307 SENSORS_DRIVETEMP SENSORS_G762 ARMADA_THERMAL; do
  grep -q "^CONFIG_$opt=y" .config || { echo "[kernel] ERROR: CONFIG_$opt no quedo =y"; exit 1; }
done
grep -q "^CONFIG_WIREGUARD=[ym]" .config || { echo "[kernel] ERROR: WIREGUARD"; exit 1; }
grep -q "^CONFIG_PPPOE=[ym]" .config || { echo "[kernel] ERROR: PPPOE"; exit 1; }
grep -q "^CONFIG_VLAN_8021Q=[ym]" .config || { echo "[kernel] ERROR: VLAN_8021Q"; exit 1; }
cp .config "$KSRC_DIR/config-$KVER-rn104"

echo "[kernel] compilando $(nproc) hilos..."
make -j"$(nproc)" zImage modules marvell/armada-370-netgear-rn104.dtb 2>&1 | grep -E "error|warning: .*atags|^  (LD|OBJCOPY|Kernel)" || true
[ -f arch/arm/boot/zImage ] || { echo "[kernel] ERROR: no hay zImage"; exit 1; }
KREL=$(make -s kernelrelease)
DTB=arch/arm/boot/dts/marvell/$DTB_NAME

rm -rf "$BUILD/kmods"; mkdir -p "$BUILD/kmods"
make -s modules_install INSTALL_MOD_PATH="$BUILD/kmods" INSTALL_MOD_STRIP=1 >/dev/null
rm -f "$BUILD/kmods/lib/modules/$KREL/build" "$BUILD/kmods/lib/modules/$KREL/source"
# Permitir transicion fail-closed de U-Boot (mtd0) desde initrd v2.x
fdtput -d "$DTB" /soc/internal-regs/nand-controller@d0000/nand@0/partitions/partition@0 read-only 2>/dev/null || true
cp "$DTB" "$KSRC_DIR/$DTB_NAME"
cp System.map "$KSRC_DIR/System.map-$KREL"

# --- 4. zImage + DTB -> uImage (kernel / kernel.arm del payload) -------------
cat arch/arm/boot/zImage "$DTB" > "$KSRC_DIR/zImage-dtb"
mkimage -A arm -O linux -T kernel -C none -a 0x00008000 -e 0x00008000 \
  -n "JecoNAS-$JN_VERSION Linux-$KREL" -d "$KSRC_DIR/zImage-dtb" "$PAYLOAD/kernel" >/dev/null
SZ=$(stat -c %s "$PAYLOAD/kernel")
echo "[kernel] uImage: $SZ bytes (limite $KERNEL_MAX) | release $KREL"
[ "$SZ" -le "$KERNEL_MAX" ] || { echo "[kernel] ERROR: uImage supera los 4 MiB que lee U-Boot"; exit 1; }
echo "$KREL" > "$KSRC_DIR/KREL"
mkimage -l "$PAYLOAD/kernel"
echo "[kernel] OK"
