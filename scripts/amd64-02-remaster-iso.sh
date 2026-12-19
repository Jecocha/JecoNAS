#!/bin/bash
# [amd64-2] Remasteriza debian-13.8.0-amd64-netinst.iso con JecoNAS + preseeds (BIOS + UEFI)
set -euo pipefail
. "$(dirname "$0")/../config-amd64.env"

[ -f "$BASE_ISO" ] || { echo "ERROR: falta ISO base $BASE_ISO"; exit 1; }

echo "=== [1/4] Extrayendo $BASE_ISO ==="
rm -rf "$ISO_ROOT"
mkdir -p "$ISO_ROOT" "$BUILD_AMD64"
xorriso -osirrox on -indev "$BASE_ISO" -extract / "$ISO_ROOT"
chmod -R u+w "$ISO_ROOT"

echo "=== [2/4] Inyectando payload JecoNAS (${JN_VERSION}) y menus BIOS/UEFI ==="
rm -rf "$ISO_ROOT/jeconas"
cp -a "$PAYLOAD_AMD64" "$ISO_ROOT/jeconas"

# Menu BIOS Legacy (ISOLINUX)
cat > "$ISO_ROOT/isolinux/isolinux.cfg" <<ISOEOF
default vesamenu.c32
prompt 0
timeout 80
MENU TITLE JecoNAS ${JN_VERSION} (x86-64 / Debian 13 Trixie)
MENU WIDTH 78
MENU MARGIN 1

LABEL jeconas-interactive
    MENU LABEL Instalar JecoNAS ${JN_VERSION} (Interactivo - elegir discos/RAID)
    MENU DEFAULT
    KERNEL /install.amd/vmlinuz
    APPEND initrd=/install.amd/initrd.gz priority=high preseed/file=/cdrom/jeconas/preseed-interactive.cfg locale=es_ES.UTF-8 keymap=es vga=788 --- nowatchdog

LABEL jeconas-raid1
    MENU LABEL Instalar JecoNAS ${JN_VERSION} (Auto RAID 1 espejo: 2 discos -> OS + /data)
    KERNEL /install.amd/vmlinuz
    APPEND initrd=/install.amd/initrd.gz auto=true priority=critical preseed/file=/cdrom/jeconas/preseed-raid1.cfg locale=es_ES.UTF-8 keymap=es vga=788 --- nowatchdog

LABEL jeconas-single
    MENU LABEL Instalar JecoNAS ${JN_VERSION} (Auto 1 disco: sda -> OS + /data)
    KERNEL /install.amd/vmlinuz
    APPEND initrd=/install.amd/initrd.gz auto=true priority=critical preseed/file=/cdrom/jeconas/preseed-single.cfg locale=es_ES.UTF-8 keymap=es vga=788 --- nowatchdog

LABEL rescue
    MENU LABEL Modo Rescate Debian 13
    KERNEL /install.amd/vmlinuz
    APPEND initrd=/install.amd/initrd.gz rescue/enable=true vga=788 --- nowatchdog
ISOEOF

# Menu UEFI (GRUB2)
cat > "$ISO_ROOT/boot/grub/grub.cfg" <<GRUBEOF
if [ x\$feature_default_font_path = xy ] ; then
   font=unicode
else
   font=\$prefix/font.pf2
fi

if loadfont \$font ; then
  set gfxmode=800x600
  set gfxpayload=keep
  insmod efi_gop
  insmod efi_uga
  insmod video_bochs
  insmod video_cirrus
  insmod gfxterm
  terminal_output gfxterm
fi

set menu_color_normal=cyan/blue
set menu_color_highlight=white/blue
set timeout=8
set default=0

menuentry "Instalar JecoNAS ${JN_VERSION} (Interactivo - elegir discos/RAID)" {
    set background_color=black
    linux    /install.amd/vmlinuz priority=high preseed/file=/cdrom/jeconas/preseed-interactive.cfg locale=es_ES.UTF-8 keymap=es vga=788 --- nowatchdog
    initrd   /install.amd/initrd.gz
}

menuentry "Instalar JecoNAS ${JN_VERSION} (Auto RAID 1 espejo: 2 discos -> OS + /data)" {
    set background_color=black
    linux    /install.amd/vmlinuz auto=true priority=critical preseed/file=/cdrom/jeconas/preseed-raid1.cfg locale=es_ES.UTF-8 keymap=es vga=788 --- nowatchdog
    initrd   /install.amd/initrd.gz
}

menuentry "Instalar JecoNAS ${JN_VERSION} (Auto 1 disco: sda -> OS + /data)" {
    set background_color=black
    linux    /install.amd/vmlinuz auto=true priority=critical preseed/file=/cdrom/jeconas/preseed-single.cfg locale=es_ES.UTF-8 keymap=es vga=788 --- nowatchdog
    initrd   /install.amd/initrd.gz
}

menuentry "Modo Rescate Debian 13" {
    set background_color=black
    linux    /install.amd/vmlinuz rescue/enable=true vga=788 --- nowatchdog
    initrd   /install.amd/initrd.gz
}
GRUBEOF

echo "=== [3/4] Regenerando md5sum.txt y MBR hibrido ==="
(cd "$ISO_ROOT" && chmod u+w md5sum.txt && find . -type f ! -name md5sum.txt ! -path './isolinux/boot.cat' -print0 | xargs -0 md5sum > md5sum.txt)
dd if="$BASE_ISO" bs=1 count=432 of="$BUILD_AMD64/isohdpfx.bin" status=none

echo "=== [4/4] Generando ISO hibrida BIOS + UEFI: $OUT_ISO ==="
mkdir -p "$(dirname "$OUT_ISO")"
rm -f "$OUT_ISO"
VOLID="JECONAS_$(echo "$JN_VERSION" | tr '.' '_')_AMD64"

xorriso -as mkisofs \
  -r -J -joliet-long \
  -V "$VOLID" \
  -isohybrid-mbr "$BUILD_AMD64/isohdpfx.bin" \
  -partition_cyl_align on \
  -partition_offset 0 \
  -partition_hd_cyl 64 \
  -partition_sec_hd 32 \
  --mbr-force-bootable \
  -iso_mbr_part_type 0x00 \
  -c isolinux/boot.cat \
  -b isolinux/isolinux.bin \
  -no-emul-boot \
  -boot-load-size 4 \
  -boot-info-table \
  -eltorito-alt-boot \
  -e boot/grub/efi.img \
  -no-emul-boot \
  -isohybrid-gpt-basdat \
  -o "$OUT_ISO" \
  "$ISO_ROOT"

echo "=== Verificando registros El Torito de $OUT_ISO ==="
xorriso -indev "$OUT_ISO" -report_el_torito plain 2>&1
ISO_SIZE=$(stat -c %s "$OUT_ISO")
echo "================================================================"
echo " ISO JecoNAS ${JN_VERSION} lista: $OUT_ISO ($(numfmt --to=iec "$ISO_SIZE"))"
echo "================================================================"
