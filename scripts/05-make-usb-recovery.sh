#!/bin/bash
# [5] Genera RECUPERACION-JECONAS usando la estructura y binarios oficiales de
#     usbrecovery.v2.0.T14.support/arm para NETGEAR ReadyNAS 104 (RN104)
set -euo pipefail
. "$(dirname "$0")/../config.env"

OFF_ARM="/mnt/j/Google Antigravity/JecoNAS OS/usbrecovery.v2.0.T14.support/arm"
OFF_UIMAGE="$OFF_ARM/rn10x/uImage-recovery"
OFF_INITRD="$OFF_ARM/initrd-recovery.gz"
OFF_INFO="$OFF_ARM/NTGR_USBBOOT_INFO.txt"

USB_REC_DIR="/mnt/j/Google Antigravity/JecoNAS OS/RECUPERACION-JECONAS"
USB_INITRD_WORK="$BUILD/initrd-usb-recovery"
USB_CPIO_LZMA="$BUILD/initrd-usb-recovery.cpio.lzma"
SRC_IMG="/mnt/j/Google Antigravity/JecoNAS OS/firmware/JecoNAS-${JN_VERSION}-arm.img"
OUT_IMG_USB="$USB_REC_DIR/ReadyNASOS-${JN_HDR_VERSION}-arm.img"

echo "=== [1/4] Verificando binarios oficiales USB Recovery y .img JecoNAS ==="
[ -f "$OFF_UIMAGE" ] || { echo "ERROR: falta $OFF_UIMAGE"; exit 1; }
[ -f "$OFF_INITRD" ] || { echo "ERROR: falta $OFF_INITRD"; exit 1; }
[ -f "$OFF_INFO" ]   || { echo "ERROR: falta $OFF_INFO"; exit 1; }
[ -f "$SRC_IMG" ]    || { echo "ERROR: falta $SRC_IMG"; exit 1; }

HDR_LINE=$(dd if="$SRC_IMG" bs=512 count=1 status=none | tr -d '\0' | head -n 1 || true)
echo "[img] Cabecera: $HDR_LINE"
echo "$HDR_LINE" | grep -q "info::name=ReadyNASOS,version=${JN_HDR_VERSION}," || {
    echo "ERROR: $SRC_IMG no tiene cabecera valida para version ${JN_VERSION}"
    exit 1
}

ROOT_MAGIC=$(python3 - "$SRC_IMG" <<'PYEOF'
import sys, tarfile
with open(sys.argv[1], "rb") as f:
    f.seek(16384)
    with tarfile.open(fileobj=f, mode="r|") as tf:
        for m in tf:
            if m.name.lstrip("./") == "root.tlz":
                print(tf.extractfile(m).read(3).hex())
                sys.exit(0)
sys.exit(1)
PYEOF
)
echo "[img] root.tlz magic: $ROOT_MAGIC"
[ "$ROOT_MAGIC" = "5d0000" ] || {
    echo "ERROR: root.tlz en $SRC_IMG no tiene cabecera LZMA-Alone 5d0000 ($ROOT_MAGIC)"
    exit 1
}

echo "=== [2/4] Parcheando initrd-recovery.gz oficial (sin tocar discos ni mtd0) ==="
rm -rf "$USB_INITRD_WORK"
mkdir -p "$USB_INITRD_WORK"
cd "$USB_INITRD_WORK"

dd if="$OFF_INITRD" bs=64 skip=1 status=none | unlzma -dc | cpio -idm --no-absolute-filenames --quiet
[ -f "$USB_INITRD_WORK/init" ] || { echo "ERROR: no se encontro /init en initrd-recovery.gz oficial"; exit 1; }

python3 - "$USB_INITRD_WORK/init" "$JN_VERSION" <<'PYEOF'
import sys

p, ver = sys.argv[1], sys.argv[2]
s = open(p, "r", encoding="utf-8").read()

# 1. Helper LCD robusto en /init oficial
old_rescue_lcd = """  if [ -e /proc/LCD ]; then
    echo '1 "  DEBUG: $PORT "' > /proc/LCD
    echo '2 "  $IP "' > /proc/LCD
  fi"""
new_rescue_lcd = """  if [ -e /proc/LCD ]; then
    printf '1 "%-16.16s"\\n2 "%-16.16s"\\n' "${ERR_MSG:-DEBUG $PORT}" "${IP:-sin IP}" > /proc/LCD 2>/dev/null || true
  fi"""
assert old_rescue_lcd in s, "old_rescue_lcd not found"
s = s.replace(old_rescue_lcd, new_rescue_lcd, 1)

old_show_error = """show_error() {
  echo "ERROR: ${1}!"
  rescue_shell
}"""
new_show_error = """lcd_msg() {
  if [ -e /proc/LCD ]; then
    printf '1 "%-16.16s"\\n2 "%-16.16s"\\n' "$1" "$2" > /proc/LCD 2>/dev/null || true
  fi
}

show_error() {
  ERR_MSG="$1"
  echo "ERROR: ${1}!"
  lcd_msg "Error USB Recov" "$1"
  rescue_shell
}"""
assert old_show_error in s, "old_show_error not found"
s = s.replace(old_show_error, new_show_error, 1)

# 2. Buscar ReadyNASOS-*-arm.img o JecoNAS-*-arm.img en el pendrive
old_find = "IMAGE=`ls /sysroot/ReadyNASOS-*-arm.img 2>/dev/null | head -n1`"
new_find = "IMAGE=`ls /sysroot/ReadyNASOS-*-arm.img /sysroot/JecoNAS-*-arm.img 2>/dev/null | head -n1`"
assert s.count(old_find) == 3, f"expected 3 occurrences of old_find, got {s.count(old_find)}"
s = s.replace(old_find, new_find)

old_img_wf = "IMAGE=`ls /sysroot/ReadyNASOS-*-arm.img | head -n1`"
new_img_wf = "IMAGE=`ls /sysroot/ReadyNASOS-*-arm.img /sysroot/JecoNAS-*-arm.img 2>/dev/null | head -n1`"
assert s.count(old_img_wf) == 1, "old_img_wf not found"
s = s.replace(old_img_wf, new_img_wf, 1)

# 3. En update_flash: avisos LCD + verificar MD5 + NO flashear /dev/mtd0 (proteger U-Boot) + copiar csums.md5
old_upd_head = """update_flash() {
  MD5SUM=$(dd if=$IMAGE bs=16384 count=1 2>/dev/null | grep -a info:: | sed -e 's/.*md5sum=//' -e 's/,.*//')
  if ! [ "$MD5SUM" = "`dd if=$IMAGE bs=16384 skip=1 2>/dev/null | md5sum | awk '{ print $1 }'`" ]; then
    show_error "flash image checksum does not match!"
  fi
  [ ! -d /tmp/flash ] && mkdir /tmp/flash
  cd /tmp/flash
  dd if=$IMAGE bs=16384 skip=1 2>/dev/null | tar x || show_error "OS image extraction failed!"

  for fl in /sysroot/u-boot-${SYSTYPE}-*; do
    [ -f $fl ] || break
    cp -f $fl /tmp/flash
    echo "done"
  done
    
  for fl in /tmp/flash/u-boot-${SYSTYPE}-*; do
    [ -f $fl ] || break
    FLNAME=$(basename $fl)
    flash_erase /dev/mtd0 0 0
    nandwrite -p /dev/mtd0 ./$FLNAME
    echo "done"
  done"""

new_upd_head = f"""usb_fail() {{
  umount /boot_flash 2>/dev/null || true
  ubidetach -m 4 2>/dev/null || true
  umount /sysroot 2>/dev/null || true
  rm -rf /tmp/flash
  show_error "$1"
}}

update_flash() {{
  lcd_msg "JecoNAS {ver}" "Verificando MD5"
  MD5SUM=$(dd if=$IMAGE bs=16384 count=1 2>/dev/null | grep -a info:: | sed -e 's/.*md5sum=//' -e 's/,.*//')
  if ! [ "$MD5SUM" = "`dd if=$IMAGE bs=16384 skip=1 2>/dev/null | md5sum | awk '{{ print $1 }}'`" ]; then
    usb_fail "flash image checksum does not match!"
  fi
  lcd_msg "JecoNAS {ver}" "Extrayendo img"
  [ ! -d /tmp/flash ] && mkdir /tmp/flash
  cd /tmp/flash
  dd if="$IMAGE" bs=16384 skip=1 2>/dev/null | tar x || usb_fail "OS image extraction failed!"
  if [ -f /tmp/flash/csums.md5 ]; then
    (cd /tmp/flash && md5sum -c csums.md5) || usb_fail "OS payload checksum failed!"
  else
    usb_fail "OS payload missing csums.md5!"
  fi
  ROOT=$(ls /tmp/flash/root* | head -n1)
  [ -s "$ROOT" ] || usb_fail "missing root.tlz in image!"
  EXP_MD5=$(awk '{{f=$2; sub(/^\\*/,"",f)}} f ~ /(^|\\/)root\\.tlz$/{{print $1; exit}}' /tmp/flash/csums.md5 2>/dev/null || true)
  [ -n "$EXP_MD5" ] || usb_fail "csums.md5 missing root.tlz entry!"
  lcd_msg "JecoNAS {ver}" "Copiando rootfs"
  rm -f /boot_flash/root.tlz.new /boot_flash/csums.md5.new
  ROOT_BYTES=$(wc -c < "$ROOT")
  case "$ROOT_BYTES" in [0-9]*) ;; *) ROOT_BYTES=0 ;; esac
  [ "$ROOT_BYTES" -gt 0 ] || usb_fail "invalid root.tlz size!"
  ROOT_KB=$(( (ROOT_BYTES + 1023) / 1024 ))
  AVAIL_KB=$(df -Pk /boot_flash 2>/dev/null | awk 'NR>1 && NF>=4{{a=$(NF-2)}} END{{print a+0}}')
  case "$AVAIL_KB" in [0-9]*) ;; *) AVAIL_KB=0 ;; esac
  COPIED=0
  if [ "$AVAIL_KB" -gt $((ROOT_KB + 4096)) ]; then
    if cp -f "$ROOT" /boot_flash/root.tlz.new; then
      sync
      if mv -f /boot_flash/root.tlz.new /boot_flash/root.tlz; then
        COPIED=1
      else
        rm -f /boot_flash/root.tlz.new
        usb_fail "could not move root.tlz!"
      fi
    else
      rm -f /boot_flash/root.tlz.new
    fi
  fi
  if [ "$COPIED" -eq 0 ]; then
    rm -f /boot_flash/root.tlz /boot_flash/csums.md5
    sync
    if ! cp -f "$ROOT" /boot_flash/root.tlz; then
      rm -f /boot_flash/root.tlz
      sync
      usb_fail "could not update flash device!"
    fi
  fi
  sync
  GOT_MD5=$(md5sum /boot_flash/root.tlz | awk '{{print $1}}')
  if [ "$GOT_MD5" != "$EXP_MD5" ]; then
    rm -f /boot_flash/root.tlz
    sync
    usb_fail "root.tlz post-copy checksum mismatch!"
  fi
  cp -f /tmp/flash/csums.md5 /boot_flash/csums.md5 2>/dev/null || true
  sync
  echo "JecoNAS USB Recovery: protegiendo U-Boot (/dev/mtd0 sin cambios)" """

assert old_upd_head in s, "old_upd_head not found"
s = s.replace(old_upd_head, new_upd_head, 1)

s = s.replace("""     if [ -f /tmp/flash/kernel ]; then
       flash_erase /dev/mtd2 0 0
       nandwrite -p /dev/mtd2 ./kernel
     fi""", f"""     if [ -f /tmp/flash/kernel ]; then
       lcd_msg "JecoNAS {ver}" "Flasheando mtd2"
       flash_erase /dev/mtd2 0 0 || usb_fail "could not erase kernel mtd2!"
       nandwrite -p /dev/mtd2 ./kernel || usb_fail "could not flash kernel mtd2!"
     fi""", 1)

old_mtd3_root = """  for fl in /tmp/flash/initrd*; do
    [ -f $fl ] || break
    FLNAME=$(basename $fl)
    flash_erase /dev/mtd3 0 0
    nandwrite -p /dev/mtd3 ./$FLNAME
  done
  ROOT=`ls /tmp/flash/root* | head -n1`
  [ -s "$ROOT" ] &&  cp $ROOT /boot_flash || show_error "could not update flash device!\""""
assert old_mtd3_root in s, "old_mtd3_root not found"
new_mtd3_root = f"""  for fl in /tmp/flash/initrd*; do
    [ -f $fl ] || break
    FLNAME=$(basename $fl)
    lcd_msg "JecoNAS {ver}" "Flasheando mtd3"
    flash_erase /dev/mtd3 0 0 || usb_fail "could not erase initrd mtd3!"
    nandwrite -p /dev/mtd3 ./$FLNAME || usb_fail "could not flash initrd mtd3!"
  done
  rm -rf /tmp/flash"""
s = s.replace(old_mtd3_root, new_mtd3_root, 1)

old_rm = """  if mount -t ubifs ${BOOT_FLASH} /boot_flash; then
     rm -f /boot_flash/root.tlz
  fi"""
new_rm = """  if ! mount -t ubifs ${BOOT_FLASH} /boot_flash; then
     ubidetach -m 4 2>/dev/null || true
     umount /sysroot 2>/dev/null || true
     show_error "could not mount boot_flash!"
  fi"""
assert old_rm in s, "old_rm not found"
s = s.replace(old_rm, new_rm, 1)

old_banner = """if [ -e /proc/LCD ]; then
  echo '1 "    ReadyNAS    "' > /proc/LCD
  echo '2 "  USB Recovery  "' > /proc/LCD
fi"""
new_banner = f"""if [ -e /proc/LCD ]; then
  lcd_msg "JecoNAS {ver}" "Buscando USB..."
fi"""
assert old_banner in s, "old_banner not found"
s = s.replace(old_banner, new_banner, 1)

old_end = """write_flash
/sbin/poweroff -f"""
new_end = f"""write_flash
lcd_msg "JecoNAS {ver}" "Listo! Apagando"
sleep 2
/sbin/poweroff -f"""
assert old_end in s, "old_end not found"
s = s.replace(old_end, new_end, 1)

open(p, "w", encoding="utf-8", newline="\n").write(s)
print("Patched official recovery /init cleanly")
PYEOF

chmod 755 "$USB_INITRD_WORK/init"
sh -n "$USB_INITRD_WORK/init"
if command -v qemu-arm-static >/dev/null 2>&1; then
    qemu-arm-static -L "$USB_INITRD_WORK" "$USB_INITRD_WORK/bin/sh" -n "$USB_INITRD_WORK/init"
fi
echo "[initrd] Sintaxis /init oficial parcheado OK"

rm -f "$USB_CPIO_LZMA"
find . | cpio -o -H newc --quiet | xz --format=lzma -9 > "$USB_CPIO_LZMA"

mkdir -p "$USB_REC_DIR"
rm -f "$USB_REC_DIR/JecoNAS-"*.img
mkimage -A arm -O linux -T ramdisk -C lzma -a 0x00000000 -e 0x00000000 \
    -n "initramfs" -d "$USB_CPIO_LZMA" "$USB_REC_DIR/initrd-recovery.gz" >/dev/null

INITRD_SZ=$(stat -c %s "$USB_REC_DIR/initrd-recovery.gz")
echo "[initrd-recovery.gz] Tamano: $INITRD_SZ bytes (limite $INITRD_MAX)"
[ "$INITRD_SZ" -le "$INITRD_MAX" ] || { echo "ERROR: initrd-recovery.gz excede 4 MiB"; exit 1; }

echo "=== [3/4] Copiando uImage-recovery, NTGR_USBBOOT_INFO.txt y ReadyNASOS-${JN_HDR_VERSION}-arm.img ==="
cp -f "$OFF_UIMAGE" "$USB_REC_DIR/uImage-recovery"
cp -f "$OFF_INFO"   "$USB_REC_DIR/NTGR_USBBOOT_INFO.txt"
cp -f "$SRC_IMG"    "$OUT_IMG_USB"

echo "=== [4/4] Escribiendo LEEME-RECUPERACION-JECONAS.txt ==="
cat > "$USB_REC_DIR/LEEME-RECUPERACION-JECONAS.txt" <<EOF
================================================================================
  RECUPERACION OFICIAL USB - JecoNAS ${JN_VERSION} (NETGEAR ReadyNAS 104)
================================================================================

Este paquete esta generado directamente a partir de los binarios oficiales de
"usbrecovery.v2.0.T14.support/arm" (rn10x/uImage-recovery 3.0.101 +
initrd-recovery.gz oficial con soporte JecoNAS y proteccion de U-Boot /dev/mtd0).

NOTA DE SEGURIDAD PARA LOS DATOS:
Esta recuperacion USB flashea UNICAMENTE la memoria NAND interna (mtd2 kernel,
mtd3 initrd y mtd4/UBIFS root.tlz) sin tocar los discos duros ni tu volumen de
datos JBOD (/data).

--------------------------------------------------------------------------------
1. CONTENIDO OFICIAL EN ESTA CARPETA
--------------------------------------------------------------------------------
- uImage-recovery
    Kernel oficial de recuperacion NETGEAR (usbrecovery v2.0.T14 arm/rn10x).
- initrd-recovery.gz
    Initrd oficial NETGEAR de recuperacion USB parcheado para JecoNAS ${JN_VERSION}
    (no sobreescribe U-Boot /dev/mtd0, copia csums.md5 y muestra el avance en LCD).
- NTGR_USBBOOT_INFO.txt
    Archivo marcador oficial del modo USB Recovery de NETGEAR.
- ReadyNASOS-${JN_HDR_VERSION}-arm.img
    Imagen JecoNAS ${JN_VERSION} con nombre oficial ReadyNASOS-*-arm.img (valida
    tambien para usarla dentro de usbrecovery.exe si prefieres la app Windows).

--------------------------------------------------------------------------------
2. OPCION A - PREPARAR EL PENDRIVE MANUALMENTE (MAS RAPIDO)
--------------------------------------------------------------------------------
1) Formatea un pendrive USB (2 GB - 32 GB) en MBR + FAT32.
2) Copia en la RAIZ del pendrive los 4 archivos:
     - uImage-recovery
     - initrd-recovery.gz
     - NTGR_USBBOOT_INFO.txt
     - ReadyNASOS-${JN_HDR_VERSION}-arm.img
3) Expulsa el pendrive de forma segura.

OPCION B - USANDO usbrecovery.exe DE NETGEAR (DESDE WINDOWS)
--------------------------------------------------------------------------------
Si prefieres crear el pendrive con la utilidad grafica oficial:
1) Ejecuta usbrecovery.exe en usbrecovery.v2.0.T14.support/.
2) Elige "ReadyNAS OS 6 (Marvell)" -> "RN104" y tu unidad USB.
3) Tras crearlo, copia ReadyNASOS-${JN_HDR_VERSION}-arm.img en la raiz del pendrive
   (tambien funciona directamente con nuestro initrd mejorado).

--------------------------------------------------------------------------------
3. COMO EJECUTAR LA RECUPERACION EN EL RN104
--------------------------------------------------------------------------------
1) Apaga completamente el ReadyNAS 104.
2) Conecta el pendrive en el PUERTO USB 2.0 FRONTAL (junto al boton Backup).
3) Manten pulsado "Backup", pulsa "Power", y suelta "Backup" a los 5-10 s cuando
   el LCD ponga "USB Boot".
4) El NAS flasheara la NAND mostrando:
     Buscando USB... -> Verificando MD5 -> Extrayendo img ->
     Flasheando mtd2 -> Flasheando mtd3 -> Copiando rootfs -> Listo! Apagando
5) El NAS SE APAGARA SOLO al terminar. Retira el pendrive y pulsa "Power" para
   arrancar ya JecoNAS ${JN_VERSION} con progreso detallado en 2 lineas en el LCD.
================================================================================
EOF

echo "=== Listado final en $USB_REC_DIR ==="
ls -lh "$USB_REC_DIR"
