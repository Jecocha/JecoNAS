#!/bin/bash
# [4] Generacion de initrd.gz, csums.md5, cabecera de 16 KB y empaquetado final .img
set -euo pipefail
. "$(dirname "$0")/../config.env"

STOCK_P="${STOCK_P:-$(dirname "$TOP")/rn104-fw/payload}"
mkdir -p "$PAYLOAD" "$INITRD_DIR"

echo "=== [1/5] Verificando SHA256 de binarios stock Netgear y preparando payload ==="
(cd "$STOCK_P" && sha256sum -c - <<'EOF'
9a8471dd52b9a5b8b3980bda692fd016bc95d7c1c8f1f4a0eb2029ba04da2f06  initrd.gz
5a684cd022497b22d816ed642ad910ffbc6e10a8393a7c78e9199dd192fb71b4  kernel.alpine
e7a505ea7a85bbb3bac2ffa1065f18c147389b759d8021914735e04fa1a66ae8  u-boot-rn102-2.0.img
91e2874a30d1b3ff174515649fdc3b9bd52fa4c1ed8f3957d876b233985ff8dc  u-boot-rn104-2.0.img
9b1297aa2ae49b389046f655b63197ecd4bacb8a5f19d28b1900a57c421f53eb  u-boot-rn202-1.2.img
32b943a8819f75894ec94ee8996cc3f8803503172461405ff177b46c24415803  u-boot-rn204-1.2.img
529af07980b41f7045d023314b438396d195c8638051a902fefa4aa8db8e9dc9  u-boot-rn2120-2.0.img
df2c344d55da8f83fa70893dabb34db9ce9de16fed6741d538398cb879d3f44b  u-boot-rn25-2.0.img
EOF
)
# kernel ya fue compilado por 02-kernel.sh
# Re-etiquetar el uImage con la version actual (sin recompilar: mismo zImage-dtb)
if [ -f "$KSRC_DIR/zImage-dtb" ] && [ -f "$KSRC_DIR/KREL" ]; then
    KREL_TAG=$(cat "$KSRC_DIR/KREL")
    echo "Re-etiquetando uImage: JecoNAS-$JN_VERSION Linux-$KREL_TAG"
    mkimage -A arm -O linux -T kernel -C none -a 0x00008000 -e 0x00008000 \
      -n "JecoNAS-$JN_VERSION Linux-$KREL_TAG" -d "$KSRC_DIR/zImage-dtb" "$PAYLOAD/kernel.new" >/dev/null
    [ "$(stat -c %s "$PAYLOAD/kernel.new")" -le 4194304 ] || { echo "ERROR: uImage > 4 MiB"; exit 1; }
    rm -f "$PAYLOAD/kernel" && mv "$PAYLOAD/kernel.new" "$PAYLOAD/kernel"
fi
[ -f "$PAYLOAD/kernel" ] || { echo "ERROR: $PAYLOAD/kernel no existe"; exit 1; }
# Hardlink kernel.arm -> kernel (como el firmware oficial Netgear: ahorra 4 MB en payload y RAM)
ln -f "$PAYLOAD/kernel" "$PAYLOAD/kernel.arm"
if [ -f "$STOCK_P/kernel.alpine" ]; then
    cp -f "$STOCK_P/kernel.alpine" "$PAYLOAD/kernel.alpine"
else
    cp -f "$PAYLOAD/kernel" "$PAYLOAD/kernel.alpine"
fi

# Copiar bootloaders U-Boot oficiales de Netgear
for ub in "$STOCK_P"/u-boot-*.img; do
    [ -f "$ub" ] && cp -f "$ub" "$PAYLOAD/"
done

echo "=== [2/5] Preparando initrd.gz (con soporte kernel 6.18 LTS) ==="
rm -rf "$INITRD_DIR"
mkdir -p "$INITRD_DIR"
cd "$INITRD_DIR"
# Descomprimir initrd stock de forma segura (sin rutas absolutas)
dd if="$STOCK_P/initrd.gz" bs=64 skip=1 status=none | lzma -dc | cpio -idm --no-absolute-filenames --quiet

# Inyectar modulos del kernel 6.18 LTS (zram + su dependencia zsmalloc) y generar modules.dep
KREL=$(cat "$KSRC_DIR/KREL")
KMOD_INITRD="$INITRD_DIR/lib/modules/$KREL/initramfs"
mkdir -p "$KMOD_INITRD"
if [ -d "$BUILD/kmods/lib/modules/$KREL" ]; then
    find "$BUILD/kmods/lib/modules/$KREL" \( -name "zram.ko" -o -name "zsmalloc.ko" -o -name "vpd.ko" \) -exec cp -f {} "$KMOD_INITRD/" \; 2>/dev/null || true
    depmod -b "$INITRD_DIR" "$KREL"
fi

# Sincronizar /etc/os_version del initrd con rootfs usando el mismo BUILD_TIME
if [ -f "$BUILD/BUILD_TIME" ]; then
    BUILD_TIME=$(cat "$BUILD/BUILD_TIME")
else
    BUILD_TIME=$(date +%s)
fi
echo "ReadyNASOS!!version=${JN_HDR_VERSION},time=${BUILD_TIME},arch=arm,descr=${JN_NAME}" > "$INITRD_DIR/etc/os_version"
ROOTFS_MB=$(du -sm "$ROOTFS" | awk '{print $1}')
[ "${ROOTFS_MB:-0}" -gt 0 ] || ROOTFS_MB=380
[ -f "$PAYLOAD/root.tlz" ] || { echo "ERROR: falta $PAYLOAD/root.tlz"; exit 1; }
ROOT_TLZ_MD5=$(md5sum "$PAYLOAD/root.tlz" | awk '{print $1}')

# Compilar asistente web/finder ligero para initrd (discos nuevos o rescate en :80 + UDP 57750)
echo "[initrd] Compilando jeconas-initrd-web (ARMv7)..."
${CROSS}gcc -Os -s -static -Wall -Wextra -ffunction-sections -fdata-sections -Wl,--gc-sections \
    -o "$INITRD_DIR/usr/sbin/jeconas-initrd-web" "$TOP/initrd/jeconas-initrd-web.c"
chmod 755 "$INITRD_DIR/usr/sbin/jeconas-initrd-web"

cat > "$INITRD_DIR/sbin/jeconas-disk-init" <<'DISKEOF'
#!/bin/sh
set -eu
export PATH=/sbin:/usr/sbin:/bin:/usr/bin
[ "$#" -ge 1 ] || { echo "Uso: jeconas-disk-init sda [sdb ...]"; exit 1; }

DISKS=""
for d in "$@"; do
    case "$d" in
        sd[a-z])
            [ -b "/dev/$d" ] || { echo "ERROR: no existe /dev/$d"; exit 1; }
            [ "$(cat "/sys/block/$d/removable" 2>/dev/null || echo 1)" = "0" ] || { echo "ERROR: /dev/$d es extraible o ilegible"; exit 1; }
            case " $DISKS " in *" $d "*) continue ;; esac
            DISKS="$DISKS $d"
            ;;
        *) echo "ERROR: nombre de disco invalido: $d"; exit 1 ;;
    esac
done
N=$(set -- $DISKS; echo $#)

lcd_msg() {
    if [ -c /dev/lcd ]; then
        printf '\033[L+\014%-16.16s\n%-16.16s' "$1" "$2" >/dev/lcd 2>/dev/null || true
    elif [ -w /proc/LCD ]; then
        printf '1 "%-16.16s"\n2 "%-16.16s"\n' "$1" "$2" >/proc/LCD 2>/dev/null || true
    fi
}

: > /tmp/jeconas-lcd-busy
if [ -f /tmp/jeconas-lcd-loop.pid ]; then
    kill "$(cat /tmp/jeconas-lcd-loop.pid 2>/dev/null || true)" >/dev/null 2>&1 || true
    rm -f /tmp/jeconas-lcd-loop.pid
fi

DONE=0
trap 'rm -f /tmp/.jn_installing; [ "$DONE" -eq 1 ] || lcd_msg "Error init disco" "Revisa la web"' EXIT

echo "[disk-init] Inicializando $N disco(s):$DISKS"
lcd_msg "Inicializando..." "$N unidad(es)"

mdadm --stop --scan >/dev/null 2>&1 || true
for m in /dev/md*; do
    [ -b "$m" ] && mdadm --stop "$m" >/dev/null 2>&1 || true
done

P1=""
P2=""
idx=0
for d in $DISKS; do
    idx=$((idx + 1))
    echo "[disk-init] Limpiando /dev/$d..."
    lcd_msg "Limpiando $d..." "Unidad $idx/$N"
    for p in /dev/${d}[0-9]*; do
        [ -b "$p" ] || continue
        mdadm --zero-superblock --force "$p" >/dev/null 2>&1 || true
        wipefs -a -f "$p" >/dev/null 2>&1 || wipefs -a "$p" >/dev/null 2>&1 || true
    done
    mdadm --zero-superblock --force "/dev/$d" >/dev/null 2>&1 || true
    wipefs -a -f "/dev/$d" >/dev/null 2>&1 || wipefs -a "/dev/$d" >/dev/null 2>&1 || true
    sgdisk -Z "/dev/$d" >/dev/null 2>&1 || true
    dd if=/dev/zero of="/dev/$d" bs=1M count=4 >/dev/null 2>&1 || true
    echo "[disk-init] Particionando GPT /dev/$d (4 GiB root + 512 MiB swap + particion datos)..."
    lcd_msg "Partic. $d..." "GPT ($idx/$N)"
    sgdisk -o "/dev/$d" >/dev/null
    sgdisk -n 1:2048:+4096M -t 1:fd00 -c 1:root "/dev/$d" >/dev/null
    sgdisk -n 2:0:+512M -t 2:fd00 -c 2:swap "/dev/$d" >/dev/null
    sgdisk -n 3:0:0 -t 3:fd00 -c 3:data "/dev/$d" >/dev/null
    blockdev --rereadpt "/dev/$d" >/dev/null 2>&1 || true
    mdev -s >/dev/null 2>&1 || true
    w=0
    while [ "$w" -lt 10 ] && [ ! -b "/dev/${d}1" ]; do
        usleep 500000 2>/dev/null || sleep 1
        mdev -s >/dev/null 2>&1 || true
        w=$((w + 1))
    done
    for p in "/dev/${d}1" "/dev/${d}2" "/dev/${d}3"; do
        [ -b "$p" ] || continue
        mdadm --zero-superblock --force "$p" >/dev/null 2>&1 || true
        wipefs -a -f "$p" >/dev/null 2>&1 || wipefs -a "$p" >/dev/null 2>&1 || true
        dd if=/dev/zero of="$p" bs=1M count=2 >/dev/null 2>&1 || true
    done
    P1="$P1 /dev/${d}1"
    P2="$P2 /dev/${d}2"
done
sleep 2

echo "[disk-init] Creando RAID-1 sistema /dev/md0 (raid-devices=$N)..."
lcd_msg "Creando md0..." "RAID-1 sistema"
mdadm --create /dev/md0 --level=1 --raid-devices="$N" --metadata=1.2 --name=jeconas:0 --force --run $P1
lcd_msg "Formateando..." "ext4 /dev/md0"
mkfs.ext4 -F -q -L root /dev/md0

echo "[disk-init] Creando RAID-1 swap /dev/md1..."
lcd_msg "Creando md1..." "RAID-1 swap"
mdadm --create /dev/md1 --level=1 --raid-devices="$N" --metadata=1.2 --name=jeconas:1 --force --run $P2 >/dev/null 2>&1 || true
[ -b /dev/md1 ] && mkswap /dev/md1 >/dev/null 2>&1 || true

mkdir -p /sysroot
mount -o rw /dev/md0 /sysroot
: > /sysroot/.os_update
sync
umount /sysroot
mdadm --stop /dev/md0 >/dev/null 2>&1 || true
mdadm --stop /dev/md1 >/dev/null 2>&1 || true
DONE=1
lcd_msg "Listo! Reinicio" "Instalando SO..."
echo "[disk-init] Particionado completo. Reiniciando para instalar JecoNAS OS..."
sleep 2
/sbin/reboot -f
DISKEOF
chmod 755 "$INITRD_DIR/sbin/jeconas-disk-init"

# /init transparente JecoNAS: LCD en vivo (2 lineas), instalacion directa sin caja negra y switch_root a systemd
mv -f "$INITRD_DIR/init" "$INITRD_DIR/init.netgear"
chmod 755 "$INITRD_DIR/init.netgear"
cat > "$INITRD_DIR/init" <<'EOF'
#!/bin/sh
export PATH=/sbin:/usr/sbin:/bin:/usr/bin
mount -t proc proc /proc 2>/dev/null || true
mount -t sysfs sysfs /sys 2>/dev/null || true
mount -t devtmpfs devtmpfs /dev 2>/dev/null || true
mkdir -p /dev/pts 2>/dev/null || true
mount -t devpts devpts /dev/pts 2>/dev/null || true

LOG="/tmp/jeconas-initrd.log"

log_msg() {
    echo "[initrd] $*" >> "$LOG" 2>/dev/null || true
    echo "[JecoNAS initrd] $*" >/dev/console 2>/dev/null || true
}

lcd_msg() {
    echo "[LCD] $1 | $2" >> "$LOG" 2>/dev/null || true
    if [ -c /dev/lcd ]; then
        printf '\033[L+\014%-16.16s\n%-16.16s' "$1" "$2" >/dev/lcd 2>/dev/null || true
    elif [ -w /proc/LCD ]; then
        printf '1 "%-16.16s"\n2 "%-16.16s"\n' "$1" "$2" >/proc/LCD 2>/dev/null || true
    fi
}

rescue_shell() {
    e1="$1"
    e2="$2"
    wstate="${3:-foreigndisks}"
    log_msg "RESCATE: $e1 | $e2 (state=$wstate)"
    lcd_msg "$e1" "$e2"
    ifconfig lo up 2>/dev/null || true
    ifconfig eth0 up 2>/dev/null || true
    ifconfig eth1 up 2>/dev/null || true
    udhcpc -i eth0 -n -q -t 6 -T 2 >/dev/null 2>&1 || udhcpc -i eth1 -n -q -t 6 -T 2 >/dev/null 2>&1 || true
    mkdir -p /dev/pts 2>/dev/null || true
    mount -t devpts devpts /dev/pts 2>/dev/null || true
    /usr/sbin/telnetd -l /bin/sh 2>>"$LOG" || true
    if [ -x /usr/sbin/jeconas-initrd-web ]; then
        /usr/sbin/jeconas-initrd-web --version "__JN_VERSION__" --state "$wstate" >>"$LOG" 2>&1 &
    fi
    RIP=$(ifconfig 2>/dev/null | awk '/inet addr:/ && $2 != "addr:127.0.0.1" {sub(/addr:/,"",$2); print $2; exit}')
    (
        while :; do
            [ -f /tmp/jeconas-lcd-busy ] && break
            lcd_msg "$e1" "$e2"
            sleep 4
            [ -f /tmp/jeconas-lcd-busy ] && break
            if [ -n "$RIP" ]; then
                lcd_msg "$e1" "http://$RIP"
                sleep 4
            fi
        done
    ) &
    echo $! > /tmp/jeconas-lcd-loop.pid
    exec /bin/sh
}

copy_root_to_ubifs() {
    src_root="$1"
    src_csums="$2"
    dst_dir="$3"
    [ -f "$src_csums" ] || { log_msg "ERROR UBIFS: falta csums.md5 ($src_csums)"; return 1; }
    exp_md5=$(awk '{f=$2; sub(/^\*/,"",f)} f ~ /(^|\/)root\.tlz$/{print $1; exit}' "$src_csums" 2>/dev/null || true)
    [ -n "$exp_md5" ] || { log_msg "ERROR UBIFS: no se encontro entrada root.tlz en $src_csums"; return 1; }
    rm -f "$dst_dir/root.tlz.new" "$dst_dir/csums.md5.new"
    root_bytes=$(stat -c %s "$src_root" 2>/dev/null || wc -c < "$src_root")
    case "$root_bytes" in [0-9]*) ;; *) root_bytes=0 ;; esac
    [ "$root_bytes" -gt 0 ] || return 1
    root_kb=$(( (root_bytes + 1023) / 1024 ))
    avail_kb=$(df -Pk "$dst_dir" 2>/dev/null | awk 'NR>1 && NF>=4{a=$(NF-2)} END{print a+0}')
    case "$avail_kb" in [0-9]*) ;; *) avail_kb=0 ;; esac
    copied=0
    if [ "$avail_kb" -gt $((root_kb + 4096)) ]; then
        log_msg "UBIFS: copia atomica root.tlz (${root_kb} KiB, libre ${avail_kb} KiB)"
        if cp -f "$src_root" "$dst_dir/root.tlz.new" >>"$LOG" 2>&1; then
            sync
            if mv -f "$dst_dir/root.tlz.new" "$dst_dir/root.tlz" >>"$LOG" 2>&1; then
                copied=1
            else
                rm -f "$dst_dir/root.tlz.new"
                return 1
            fi
        else
            log_msg "UBIFS: fallo copia atomica root.tlz.new; reintentando liberando root.tlz previo"
            rm -f "$dst_dir/root.tlz.new"
        fi
    fi
    if [ "$copied" -eq 0 ]; then
        log_msg "UBIFS: libre ${avail_kb} KiB (requiere ${root_kb}+4096 KiB para copia doble); liberando root.tlz previo"
        rm -f "$dst_dir/root.tlz" "$dst_dir/csums.md5"
        sync
        if ! cp -f "$src_root" "$dst_dir/root.tlz" >>"$LOG" 2>&1; then
            rm -f "$dst_dir/root.tlz"
            sync
            return 1
        fi
    fi
    sync
    got_md5=$(md5sum "$dst_dir/root.tlz" | awk '{print $1}')
    if [ "$got_md5" != "$exp_md5" ]; then
        log_msg "ERROR UBIFS MD5 post-copia: esperado=$exp_md5 actual=$got_md5"
        rm -f "$dst_dir/root.tlz"
        sync
        return 1
    fi
    cp -f "$src_csums" "$dst_dir/csums.md5" 2>/dev/null || true
    sync
    return 0
}

KREL_SHORT=$(uname -r 2>/dev/null | sed 's/-.*//' | cut -c1-10)
[ -n "$KREL_SHORT" ] || KREL_SHORT="6.18"
lcd_msg "JecoNAS __JN_VERSION__" "Linux $KREL_SHORT"
log_msg "Inicio initrd JecoNAS __JN_VERSION__ (kernel $(uname -r 2>/dev/null))"

BOOT_RO=0
FORCE_REINSTALL=0
RESET_ADMIN_PASS=0
mdev -s >/dev/null 2>&1 || true
MENU_RC=0
if [ -x /usr/sbin/jeconas-initrd-web ]; then
    /usr/sbin/jeconas-initrd-web --boot-menu || MENU_RC=$?
fi
log_msg "JecoNAS Boot Menu codigo=$MENU_RC"
case "$MENU_RC" in
    10) rescue_shell "JecoNAS Rescate" "Modo Rescate Web" "foreigndisks" ;;
    11) BOOT_RO=1; lcd_msg "Boot Menu:" "Vol. Read-Only"; sleep 1 ;;
    12) FORCE_REINSTALL=1; lcd_msg "Boot Menu:" "OS Reinstall"; sleep 1 ;;
    13) lcd_msg "Boot Menu:" "Factory Reset!" ;;
    15) RESET_ADMIN_PASS=1; lcd_msg "Boot Menu:" "Reset AdminPass"; sleep 1 ;;
    14)
        lcd_msg "USB Recovery..." "Buscando USB"
        mkdir -p /mnt/usb
        USB_IMG=""
        for b in /sys/block/sd[a-z]; do
            [ -d "$b" ] || continue
            [ "$(cat "$b/removable" 2>/dev/null || echo 0)" = "1" ] || continue
            dn="${b##*/}"
            for up in "/dev/${dn}" "/dev/${dn}1" "/dev/${dn}2"; do
                [ -b "$up" ] || continue
                if mount -o ro "$up" /mnt/usb 2>/dev/null; then
                    USB_IMG=$(ls -1 /mnt/usb/JecoNAS-*.img /mnt/usb/ReadyNASOS-*.img 2>/dev/null | head -n 1 || true)
                    [ -n "$USB_IMG" ] && break
                    umount /mnt/usb 2>/dev/null || true
                fi
            done
            [ -n "$USB_IMG" ] && break
        done
        if [ -z "$USB_IMG" ]; then
            rescue_shell "Sin USB JecoNAS" "Inserta USB FAT32" "fwerror"
        fi
        U_MTD=""
        usb_opt14_fail() {
            umount /media/usbboot 2>/dev/null || true
            [ -n "$U_MTD" ] && ubidetach -m "$U_MTD" 2>/dev/null || true
            umount /mnt/usb 2>/dev/null || true
            rm -rf /tmp/usbflash
            rescue_shell "$1" "$2" "fwerror"
        }
        lcd_msg "USB Recovery..." "Verificando img"
        USB_HDR=$(dd if="$USB_IMG" bs=16384 count=1 2>/dev/null | tr -d '\0' | grep -a 'info::' | head -n 1 || true)
        USB_MD5=$(echo "$USB_HDR" | sed -e 's/.*md5sum=//' -e 's/,.*//')
        USB_ARCH=$(echo "$USB_HDR" | sed -e 's/.*arch=//' -e 's/,.*//')
        [ "$USB_ARCH" = "arm" ] || usb_opt14_fail "ERR USB arch" "No es ARM"
        ACT_USB_MD5=$(dd if="$USB_IMG" bs=16384 skip=1 2>/dev/null | md5sum | awk '{print $1}')
        if [ -z "$USB_MD5" ] || [ "$ACT_USB_MD5" != "$USB_MD5" ]; then
            usb_opt14_fail "ERR USB MD5" "Imagen corrupta"
        fi
        lcd_msg "USB Recovery..." "Extrayendo img"
        rm -rf /tmp/usbflash
        mkdir -p /tmp/usbflash
        if ! dd if="$USB_IMG" bs=16384 skip=1 2>/dev/null | tar -xf - -C /tmp/usbflash 2>>"$LOG"; then
            usb_opt14_fail "ERR USB tar" "Imagen invalida"
        fi
        if [ ! -f /tmp/usbflash/csums.md5 ]; then
            usb_opt14_fail "ERR USB csums" "Falta csums.md5"
        fi
        lcd_msg "USB Recovery..." "Check csums.md5"
        if ! (cd /tmp/usbflash && md5sum -c csums.md5 >>"$LOG" 2>&1); then
            usb_opt14_fail "ERR MD5 USB" "Checksum invalido"
        fi
        if [ ! -s /tmp/usbflash/kernel ] || [ ! -s /tmp/usbflash/initrd.gz ] || [ ! -s /tmp/usbflash/root.tlz ]; then
            usb_opt14_fail "ERR USB incompl." "Faltan binarios"
        fi
        lcd_msg "USB Recovery..." "Copiando rootfs"
        U_MTD=$(awk -F: '/"ubifs"/{gsub(/^mtd/,"",$1); print $1; exit}' /proc/mtd)
        [ -n "$U_MTD" ] || U_MTD=$(awk -F: '/ubifs/{gsub(/^mtd/,"",$1); print $1; exit}' /proc/mtd)
        if [ -n "$U_MTD" ]; then
            ubiattach -m "$U_MTD" >>"$LOG" 2>&1 || true
            uw=0
            while [ "$uw" -lt 12 ] && [ ! -c /dev/ubi0_0 ]; do
                usleep 500000 2>/dev/null || sleep 1
                uw=$((uw + 1))
            done
        fi
        [ -c /dev/ubi0_0 ] || usb_opt14_fail "ERR USB ubi0_0" "Fallo UBI NAND"
        mkdir -p /media/usbboot
        mount -t ubifs /dev/ubi0_0 /media/usbboot >>"$LOG" 2>&1 || usb_opt14_fail "ERR USB mount" "Fallo mount UBI"
        copy_root_to_ubifs /tmp/usbflash/root.tlz /tmp/usbflash/csums.md5 /media/usbboot || usb_opt14_fail "ERR USB copy" "Fallo copiar SO"
        umount /media/usbboot 2>/dev/null || true
        [ -n "$U_MTD" ] && ubidetach -m "$U_MTD" 2>/dev/null || true
        U_MTD=""
        lcd_msg "USB Recovery..." "Flasheando mtd2"
        flash_erase -q /dev/mtd2 0 0 >>"$LOG" 2>&1 || usb_opt14_fail "ERR mtd2" "Usa USB Backup"
        nandwrite -pq /dev/mtd2 /tmp/usbflash/kernel >>"$LOG" 2>&1 || usb_opt14_fail "ERR mtd2" "Usa USB Backup"
        lcd_msg "USB Recovery..." "Flasheando mtd3"
        flash_erase -q /dev/mtd3 0 0 >>"$LOG" 2>&1 || usb_opt14_fail "ERR mtd3" "Usa USB Backup"
        nandwrite -pq /dev/mtd3 /tmp/usbflash/initrd.gz >>"$LOG" 2>&1 || usb_opt14_fail "ERR mtd3" "Usa USB Backup"
        rm -rf /tmp/usbflash
        umount /mnt/usb 2>/dev/null || true
        lcd_msg "USB Recovery..." "Listo! Reinicio"
        sync
        /sbin/reboot -f
        ;;
esac

wait_for_sata_disks() {
    w_i=0
    while [ "$w_i" -lt 24 ]; do
        mdev -s >/dev/null 2>&1 || true
        has_sd=0
        for b in /sys/block/sd[a-z]; do
            [ -d "$b" ] || continue
            [ "$(cat "$b/removable" 2>/dev/null || echo 1)" = "0" ] || continue
            has_sd=1 && break
        done
        [ "$has_sd" -eq 1 ] && [ "$w_i" -ge 10 ] && break
        usleep 500000 2>/dev/null || sleep 1
        w_i=$((w_i + 1))
    done
}

do_factory_reset() {
    lcd_msg "Factory Reset..." "Deteniendo RAID"
    log_msg "Ejecutando Factory Reset nativo JecoNAS..."
    umount /sysroot 2>/dev/null || true
    mdadm --stop --scan >/dev/null 2>&1 || true
    for m in /dev/md*; do
        [ -b "$m" ] && mdadm --stop "$m" >/dev/null 2>&1 || true
    done

    lcd_msg "Factory Reset..." "Buscando discos"
    wait_for_sata_disks
    FR_DISKS=""
    for b in /sys/block/sd[a-z]; do
        [ -d "$b" ] || continue
        [ "$(cat "$b/removable" 2>/dev/null || echo 1)" = "0" ] || continue
        FR_DISKS="$FR_DISKS ${b##*/}"
    done
    if [ -z "$FR_DISKS" ]; then
        rescue_shell "Sin discos SATA" "Inserta un disco" "nodisks"
    fi

    FR_P1=""
    FR_P2=""
    for FR_D in $FR_DISKS; do
        lcd_msg "Factory Reset..." "Limpiando $FR_D"
        log_msg "Factory Reset: limpiando y particionando /dev/$FR_D..."
        for p in /dev/${FR_D}[0-9]*; do
            [ -b "$p" ] || continue
            mdadm --zero-superblock --force "$p" >/dev/null 2>&1 || true
            wipefs -a -f "$p" >/dev/null 2>&1 || wipefs -a "$p" >/dev/null 2>&1 || true
        done
        mdadm --zero-superblock --force "/dev/$FR_D" >/dev/null 2>&1 || true
        wipefs -a -f "/dev/$FR_D" >/dev/null 2>&1 || wipefs -a "/dev/$FR_D" >/dev/null 2>&1 || true
        sgdisk -Z "/dev/$FR_D" >/dev/null 2>&1 || true
        dd if=/dev/zero of="/dev/$FR_D" bs=1M count=4 >/dev/null 2>&1 || true

        sgdisk -o "/dev/$FR_D" >/dev/null 2>&1 || rescue_shell "ERR sgdisk" "Fallo $FR_D" "foreigndisks"
        sgdisk -n 1:2048:+4096M -t 1:fd00 -c 1:root "/dev/$FR_D" >/dev/null 2>&1 || rescue_shell "ERR sgdisk" "Fallo $FR_D" "foreigndisks"
        sgdisk -n 2:0:+512M -t 2:fd00 -c 2:swap "/dev/$FR_D" >/dev/null 2>&1 || rescue_shell "ERR sgdisk" "Fallo $FR_D" "foreigndisks"
        sgdisk -n 3:0:0 -t 3:fd00 -c 3:data "/dev/$FR_D" >/dev/null 2>&1 || rescue_shell "ERR sgdisk" "Fallo $FR_D" "foreigndisks"
        blockdev --rereadpt "/dev/$FR_D" >/dev/null 2>&1 || true
        mdev -s >/dev/null 2>&1 || true
        w=0
        while [ "$w" -lt 10 ] && [ ! -b "/dev/${FR_D}1" ]; do
            usleep 500000 2>/dev/null || sleep 1
            mdev -s >/dev/null 2>&1 || true
            w=$((w + 1))
        done
        for p in "/dev/${FR_D}1" "/dev/${FR_D}2" "/dev/${FR_D}3"; do
            [ -b "$p" ] || continue
            mdadm --zero-superblock --force "$p" >/dev/null 2>&1 || true
            wipefs -a -f "$p" >/dev/null 2>&1 || wipefs -a "$p" >/dev/null 2>&1 || true
            dd if=/dev/zero of="$p" bs=1M count=2 >/dev/null 2>&1 || true
        done
        FR_P1="$FR_P1 /dev/${FR_D}1"
        FR_P2="$FR_P2 /dev/${FR_D}2"
    done
    sleep 2

    FR_N=$(set -- $FR_DISKS; echo $#)
    lcd_msg "Factory Reset..." "Creando RAID SO"
    log_msg "Factory Reset: creando /dev/md0 (raid-devices=$FR_N: $FR_P1)"
    mdadm --create /dev/md0 --level=1 --raid-devices="$FR_N" --metadata=1.2 --name=jeconas:0 --force --run $FR_P1 >>"$LOG" 2>&1 || rescue_shell "ERR crear md0" "Fallo Factory md0" "foreigndisks"
    mkfs.ext4 -F -q -L root /dev/md0 >>"$LOG" 2>&1 || rescue_shell "ERR mkfs.ext4" "Fallo formato md0" "foreigndisks"
    mdadm --create /dev/md1 --level=1 --raid-devices="$FR_N" --metadata=1.2 --name=jeconas:1 --force --run $FR_P2 >/dev/null 2>&1 || true
    [ -b /dev/md1 ] && mkswap /dev/md1 >/dev/null 2>&1 || true

    mkdir -p /sysroot
    mount -o rw /dev/md0 /sysroot >>"$LOG" 2>&1 || rescue_shell "ERR mount md0" "Fallo mount root"
    : > /sysroot/.os_reinstall
    sync
    FACTORY_DONE=1
    log_msg "Factory Reset: /dev/md0 listo y montado para instalacion limpia"
}

FACTORY_DONE=0
CMD_REINSTALL=0
if grep -Eq '(^|[[:space:]])(reason=)?os_reinstall([[:space:]]|$)' /proc/cmdline 2>/dev/null; then
    CMD_REINSTALL=1
fi
if grep -Eq '(^|[[:space:]])(reason=)?factory([[:space:]]|$)' /proc/cmdline 2>/dev/null; then
    do_factory_reset
elif [ "$MENU_RC" -eq 13 ]; then
    do_factory_reset
fi

if [ "$FACTORY_DONE" -eq 0 ]; then
# Fase 2: Busqueda y agrupacion por Array UUID de particiones sistema /dev/md0 (sd*1); NUNCA tocar particiones de datos (sd*3)
lcd_msg "Buscando discos" "Escaneando SATA"
rm -f /tmp/md0_parts.tsv
wait_for_sata_disks

: > /tmp/md0_parts.tsv
for b in /sys/block/sd[a-z]; do
    [ -d "$b" ] || continue
    [ "$(cat "$b/removable" 2>/dev/null || echo 1)" = "0" ] || continue
    p="/dev/${b##*/}1"
    [ -b "$p" ] || continue
    ex=$(mdadm --examine "$p" 2>/dev/null || true)
    if echo "$ex" | grep -Eq 'Name *: *([^ :]+:)?0( |$)'; then
        auuid=$(echo "$ex" | awk '/Array UUID/{print $NF; exit}')
        ev=$(echo "$ex" | awk '/Events/{print $NF; exit}' | tr -dc '0-9')
        [ -n "$ev" ] || ev=0
        utime_raw=$(echo "$ex" | sed -n 's/.*Update Time *: *//p' | head -n 1 | tr -s ' ')
        ut_ep=$(date -u -D "%a %b %d %H:%M:%S %Y" -d "$utime_raw" +%s 2>/dev/null || echo 0)
        [ -n "$auuid" ] && echo "$auuid|$ut_ep|$ev|$p" >> /tmp/md0_parts.tsv
    fi
done

if [ ! -s /tmp/md0_parts.tsv ]; then
    # Sin md0: comprobar si no hay discos, si son discos virgenes o discos con particiones/datos ajenos
    ALL_DISKS=""
    DCNT=0
    ALL_BLANK=1
    for b in /sys/block/sd[a-z]; do
        [ -d "$b" ] || continue
        [ "$(cat "$b/removable" 2>/dev/null || echo 1)" = "0" ] || continue
        dn="${b##*/}"
        ALL_DISKS="$ALL_DISKS $dn"
        DCNT=$((DCNT + 1))
        has_parts=0
        for sp in "$b/${dn}"[0-9]*; do
            [ -e "$sp" ] && has_parts=1 && break
        done
        blk_info=$(blkid "/dev/$dn" 2>/dev/null || true)
        if [ "$has_parts" -eq 1 ] || [ -n "$blk_info" ]; then
            ALL_BLANK=0
        fi
    done

    if [ "$DCNT" -eq 0 ]; then
        rescue_shell "Sin discos SATA" "Inserta un disco" "nodisks"
    elif [ "$ALL_BLANK" -eq 1 ]; then
        lcd_msg "Disco virgen!" "Creando md0 ($DCNT)"
        log_msg "Detectado(s) $DCNT disco(s) virgenes sin particiones ($ALL_DISKS); auto-inicializando..."
        BP1=""; BP2=""
        for d in $ALL_DISKS; do
            sgdisk -o "/dev/$d" >/dev/null 2>&1 || true
            sgdisk -n 1:2048:+4096M -t 1:fd00 -c 1:root "/dev/$d" >/dev/null 2>&1 || true
            sgdisk -n 2:0:+512M -t 2:fd00 -c 2:swap "/dev/$d" >/dev/null 2>&1 || true
            sgdisk -n 3:0:0 -t 3:fd00 -c 3:data "/dev/$d" >/dev/null 2>&1 || true
            blockdev --rereadpt "/dev/$d" >/dev/null 2>&1 || true
            mdev -s >/dev/null 2>&1 || true
            pw=0
            while [ "$pw" -lt 10 ] && [ ! -b "/dev/${d}1" ]; do
                usleep 500000 2>/dev/null || sleep 1
                mdev -s >/dev/null 2>&1 || true
                pw=$((pw + 1))
            done
            [ -b "/dev/${d}1" ] || rescue_shell "ERR part $d" "Fallo tabla GPT" "foreigndisks"
            BP1="$BP1 /dev/${d}1"
            BP2="$BP2 /dev/${d}2"
        done
        sleep 2
        mdadm --create /dev/md0 --level=1 --raid-devices="$DCNT" --metadata=1.2 --name=jeconas:0 --force --run $BP1 >>"$LOG" 2>&1 || rescue_shell "ERR crear md0" "Fallo init disco" "foreigndisks"
        mkfs.ext4 -F -q -L root /dev/md0 >>"$LOG" 2>&1 || rescue_shell "ERR mkfs.ext4" "Fallo formato md0" "foreigndisks"
        mdadm --create /dev/md1 --level=1 --raid-devices="$DCNT" --metadata=1.2 --name=jeconas:1 --force --run $BP2 >/dev/null 2>&1 || true
        [ -b /dev/md1 ] && mkswap /dev/md1 >/dev/null 2>&1 || true
        for bp in $BP1; do
            auuid=$(mdadm --examine "$bp" 2>/dev/null | awk '/Array UUID/{print $NF; exit}')
            echo "${auuid:-new}|9999999999|1|$bp" >> /tmp/md0_parts.tsv
        done
        mdadm --stop /dev/md0 >/dev/null 2>&1 || true
    else
        rescue_shell "Disco sin SO!" "Abre la web" "foreigndisks"
    fi
fi

# Seleccionar el Array UUID mas reciente (Update Time mas alto, luego Events, luego mayor numero de discos)
BEST_UUID=$(awk -F'|' '
{
    u=$1; t=$2+0; e=$3+0;
    cnt[u]++;
    if (t > max_t[u]) max_t[u]=t;
    if (e > max_e[u]) max_e[u]=e;
}
END {
    bu=""; bt=-1; be=-1; bc=-1;
    for (u in cnt) {
        if (max_t[u] > bt || (max_t[u] == bt && (max_e[u] > be || (max_e[u] == be && cnt[u] > bc)))) {
            bu=u; bt=max_t[u]; be=max_e[u]; bc=cnt[u];
        }
    }
    print bu;
}' /tmp/md0_parts.tsv)

BEST_PARTS=$(awk -F'|' -v u="$BEST_UUID" '$1==u {printf "%s ", $4}' /tmp/md0_parts.tsv)
OLD_PARTS=$(awk -F'|' -v u="$BEST_UUID" '$1!=u {printf "%s ", $4}' /tmp/md0_parts.tsv)
BEST_CNT=$(awk -F'|' -v u="$BEST_UUID" '$1==u {c++} END{print c+0}' /tmp/md0_parts.tsv)
lcd_msg "Buscando discos" "md0: $BEST_CNT discos"
log_msg "Array UUID seleccionado=$BEST_UUID ($BEST_CNT discos): $BEST_PARTS | Antiguos: ${OLD_PARTS:-ninguno}"

# Fase 3: Ensamblar y montar /dev/md0 seleccionado en /sysroot
lcd_msg "Montando md0..." "Ensamblando RAID"
mdadm --stop /dev/md0 >/dev/null 2>&1 || true
mdadm --assemble /dev/md0 --uuid="$BEST_UUID" $BEST_PARTS >>"$LOG" 2>&1 || mdadm --assemble /dev/md0 --uuid="$BEST_UUID" --force $BEST_PARTS >>"$LOG" 2>&1 || true
[ -b /dev/md0 ] || rescue_shell "ERR: mdadm md0" "Fallo RAID md0" "foreigndisks"

mkdir -p /sysroot
lcd_msg "Montando md0..." "Montando ext4..."
if ! mount -o rw,noatime,nodiratime,commit=600 /dev/md0 /sysroot >>"$LOG" 2>&1; then
    lcd_msg "Montando md0..." "Revisando ext4.."
    if [ -x /usr/sbin/e2fsck ]; then
        /usr/sbin/e2fsck -p /dev/md0 >>"$LOG" 2>&1 || true
    fi
    mount -o rw,noatime,nodiratime,commit=600 /dev/md0 /sysroot >>"$LOG" 2>&1 || rescue_shell "ERR: mount md0" "Fallo ext4 md0"
fi
lcd_msg "Montando md0..." "md0 montado OK"
if [ "${FORCE_REINSTALL:-0}" -eq 1 ]; then
    : > /sysroot/.os_reinstall
fi
if [ "${RESET_ADMIN_PASS:-0}" -eq 1 ]; then
    mkdir -p /sysroot/etc/jeconas
    : > /sysroot/etc/jeconas/.reset_admin_pass
    log_msg "Boot Menu: marcado /etc/jeconas/.reset_admin_pass (clave admin a password)"
fi
if [ -n "${OLD_PARTS:-}" ]; then
    lcd_msg "Unificando md0.." "Actualiz. espejo"
    log_msg "Asimilando particiones md0 antiguas ($OLD_PARTS) hacia UUID $BEST_UUID (solo sd*1, datos intactos)..."
    COMP_KB=$(cat /sys/block/md0/md/component_size 2>/dev/null || echo 0)
    COMP_BYTES=$((COMP_KB * 1024))
    for op in $OLD_PARTS; do
        PSZ=$(blockdev --getsize64 "$op" 2>/dev/null || echo 0)
        if [ "$COMP_BYTES" -gt 0 ] && [ "$PSZ" -lt "$COMP_BYTES" ]; then
            log_msg "Omitiendo $op (tamaño $PSZ < $COMP_BYTES)"
            continue
        fi
        PRE_DEG=$(cat /sys/block/md0/md/degraded 2>/dev/null || echo 1)
        mdadm --zero-superblock "$op" >>"$LOG" 2>&1 || true
        if mdadm --add /dev/md0 "$op" >>"$LOG" 2>&1; then
            POST_DEG=$(cat /sys/block/md0/md/degraded 2>/dev/null || echo 1)
            if [ "$PRE_DEG" = "0" ] && [ "$POST_DEG" = "0" ]; then
                CUR_RD=$(cat /sys/block/md0/md/raid_disks 2>/dev/null || echo 1)
                NEW_RD=$((CUR_RD + 1))
                mdadm --grow /dev/md0 --raid-devices="$NEW_RD" >>"$LOG" 2>&1 || true
                log_msg "Añadido $op a /dev/md0 (raid-devices=$NEW_RD)"
            else
                log_msg "Añadido $op a /dev/md0 como reemplazo de disco degradado (sin grow)"
            fi
        fi
    done
fi

# Fase 4: Flasheo directo de NAND por nuestro propio /init (sin /init.netgear y sin tocar U-Boot /dev/mtd0)
if [ -e /sysroot/etc/.flash_update ]; then
    FW_REL=$(head -n 1 /sysroot/etc/.flash_update 2>/dev/null | tr -d '\r\n')
    [ -n "$FW_REL" ] || FW_REL="/var/backups/current_os.img"
    case "$FW_REL" in
        /*) FW_IMG="/sysroot${FW_REL}" ;;
        *)  FW_IMG="/sysroot/${FW_REL}" ;;
    esac
    if [ ! -f "$FW_IMG" ]; then
        log_msg "AVISO: .flash_update apunta a $FW_IMG inexistente; limpiando flag"
        rm -f /sysroot/etc/.flash_update 2>/dev/null || true
    else
        FW_HDR=$(dd if="$FW_IMG" bs=16384 count=1 2>/dev/null | tr -d '\0' | grep -a 'info::' | head -n 1 || true)
        FW_MD5=$(echo "$FW_HDR" | sed -e 's/.*md5sum=//' -e 's/,.*//')
        FW_ARCH=$(echo "$FW_HDR" | sed -e 's/.*arch=//' -e 's/,.*//')
        FW_TIME=$(echo "$FW_HDR" | sed -e 's/.*time=//' -e 's/,.*//')
        FW_DESCR=$(echo "$FW_HDR" | sed -e 's/.*descr=//' -e 's/,.*//')
        INIT_TIME=$(sed -e 's/.*time=//' -e 's/,.*//' /etc/os_version 2>/dev/null || echo 0)
        SKIP_STALE=0
        if [ "$FW_DESCR" = "JecoNAS" ]; then
            if echo "$FW_TIME" | grep -Eq '^[0-9]+$' && echo "$INIT_TIME" | grep -Eq '^[0-9]+$'; then
                [ "$FW_TIME" -le "$INIT_TIME" ] && SKIP_STALE=1
            fi
        fi
        if [ "$SKIP_STALE" -eq 1 ]; then
            log_msg "Omitiendo .flash_update antiguo (img time=$FW_TIME <= initrd time=$INIT_TIME); limpiando flag"
            rm -f /sysroot/etc/.flash_update "$FW_IMG" 2>/dev/null || true
            sync
        else
            lcd_msg "Flasheando FW..." "Verificando MD5"
            log_msg "Flasheo directo NAND desde $FW_IMG ($FW_HDR)"
            if [ "$FW_ARCH" != "arm" ]; then
                rm -rf /tmp/flash
                rm -f /sysroot/etc/.flash_update 2>/dev/null || true
                sync
                rescue_shell "ERR FW arch" "No es ARM" "fwerror"
            fi
            ACT_FW_MD5=$(dd if="$FW_IMG" bs=16384 skip=1 2>/dev/null | md5sum | awk '{print $1}')
            if [ -z "$FW_MD5" ] || [ "$ACT_FW_MD5" != "$FW_MD5" ]; then
                rm -rf /tmp/flash
                rm -f /sysroot/etc/.flash_update 2>/dev/null || true
                sync
                rescue_shell "ERR MD5 FW.img" "Imagen corrupta" "fwerror"
            fi

            lcd_msg "Flasheando FW..." "Extrayendo img"
            rm -rf /tmp/flash
            mkdir -p /tmp/flash
            if ! (cd /tmp/flash && dd if="$FW_IMG" bs=16384 skip=1 2>/dev/null | tar x); then
                rm -rf /tmp/flash
                rm -f /sysroot/etc/.flash_update 2>/dev/null || true
                sync
                rescue_shell "ERR tar FW.img" "Fallo payload" "fwerror"
            fi
            if [ ! -s /tmp/flash/kernel ] || [ ! -s /tmp/flash/initrd.gz ] || [ ! -s /tmp/flash/root.tlz ]; then
                rm -rf /tmp/flash
                rm -f /sysroot/etc/.flash_update 2>/dev/null || true
                sync
                rescue_shell "ERR FW incompl." "Faltan binarios" "fwerror"
            fi

            if [ ! -f /tmp/flash/csums.md5 ]; then
                rm -rf /tmp/flash
                rm -f /sysroot/etc/.flash_update 2>/dev/null || true
                sync
                rescue_shell "ERR sin csums" "Falta csums.md5" "fwerror"
            fi
            lcd_msg "Flasheando FW..." "Check csums.md5"
            if ! (cd /tmp/flash && md5sum -c csums.md5) >>"$LOG" 2>&1; then
                rm -rf /tmp/flash
                rm -f /sysroot/etc/.flash_update 2>/dev/null || true
                sync
                rescue_shell "ERR csums.md5" "Payload danado" "fwerror"
            fi

            UBI_MTD=$(awk -F: '/"ubifs"/{sub(/^mtd/,"",$1); print $1; exit}' /proc/mtd 2>/dev/null || true)
            [ -n "$UBI_MTD" ] || UBI_MTD=4
            fw_fail() {
                umount /media/boot 2>/dev/null || true
                [ -n "$UBI_MTD" ] && ubidetach -m "$UBI_MTD" 2>/dev/null || true
                rm -rf /tmp/flash
                rm -f /sysroot/etc/.flash_update 2>/dev/null || true
                mkdir -p /sysroot/var/log 2>/dev/null || true
                cat "$LOG" >> /sysroot/var/log/jeconas-initrd.log 2>/dev/null || true
                sync
                rescue_shell "$1" "$2" "fwerror"
            }

            lcd_msg "Flasheando FW..." "Copiando rootfs"
            if [ ! -c /dev/ubi0_0 ]; then
                ubiattach -m "$UBI_MTD" >>"$LOG" 2>&1 || true
                u=0
                while [ "$u" -lt 12 ] && [ ! -c /dev/ubi0_0 ]; do
                    usleep 500000 2>/dev/null || sleep 1
                    u=$((u + 1))
                done
            fi
            [ -c /dev/ubi0_0 ] || fw_fail "ERR sin ubi0_0" "Fallo UBI NAND"
            mkdir -p /media/boot
            mount -t ubifs /dev/ubi0_0 /media/boot >>"$LOG" 2>&1 || fw_fail "ERR mount UBIFS" "Fallo /media/boot"
            copy_root_to_ubifs /tmp/flash/root.tlz /tmp/flash/csums.md5 /media/boot || fw_fail "ERR cp root.tlz" "Fallo copiar SO"
            umount /media/boot 2>/dev/null || true
            ubidetach -m "$UBI_MTD" 2>/dev/null || true
            UBI_MTD=""

            lcd_msg "Flasheando FW..." "Flasheando mtd2"
            flash_erase -q /dev/mtd2 0 0 >>"$LOG" 2>&1 || fw_fail "ERR erase mtd2" "Usa USB Backup"
            nandwrite -pq /dev/mtd2 /tmp/flash/kernel >>"$LOG" 2>&1 || fw_fail "ERR write mtd2" "Usa USB Backup"

            lcd_msg "Flasheando FW..." "Flasheando mtd3"
            flash_erase -q /dev/mtd3 0 0 >>"$LOG" 2>&1 || fw_fail "ERR erase mtd3" "Usa USB Backup"
            nandwrite -pq /dev/mtd3 /tmp/flash/initrd.gz >>"$LOG" 2>&1 || fw_fail "ERR write mtd3" "Usa USB Backup"

            rm -rf /tmp/flash
            rm -f /sysroot/etc/.flash_update "$FW_IMG" 2>/dev/null || true
            : > /sysroot/.os_update
            mkdir -p /sysroot/var/log
            cat "$LOG" >> /sysroot/var/log/jeconas-initrd.log 2>/dev/null || true
            sync
            umount /sysroot 2>/dev/null || true
            mdadm --stop /dev/md0 2>/dev/null || true
            lcd_msg "Flasheando FW..." "Listo! Reinicio"
            sleep 2
            /sbin/reboot -f
        fi
    fi
fi
if [ -e /sysroot/.os_install ]; then
    lcd_msg "Factory Reset..." "No apagar NAS!"
    log_msg "Detectado .os_install; ejecutando Factory Reset nativo JecoNAS"
    rm -f /sysroot/.os_install 2>/dev/null || true
    sync
    do_factory_reset
fi

if [ "$FACTORY_DONE" -eq 0 ] && [ "$CMD_REINSTALL" -eq 1 ]; then
    log_msg "Detectado reason=os_reinstall en /proc/cmdline; activando reinstalacion limpia"
    : > /sysroot/.os_reinstall
fi

# Fase 5: Limpiar ReadyNAS OS antiguo si /sysroot/lib es directorio real (sin symlink usr-merge)
if [ "$FACTORY_DONE" -eq 0 ] && [ -d /sysroot/lib ] && [ ! -L /sysroot/lib ]; then
    lcd_msg "Limpiando md0..." "Guardando hostid"
    log_msg "ReadyNAS OS antiguo detectado; limpiando solo /dev/md0"
    [ -f /sysroot/etc/hostid ] && cp -a /sysroot/etc/hostid /tmp/.jn_hostid 2>/dev/null || true
    lcd_msg "Limpiando md0..." "Borrando OS old"
    for item in /sysroot/* /sysroot/.[!.]* /sysroot/..?*; do
        case "$item" in
            */lost+found) continue ;;
        esac
        [ -e "$item" ] || [ -L "$item" ] || continue
        rm -rf "$item"
    done
    if [ -f /tmp/.jn_hostid ]; then
        mkdir -p /sysroot/etc
        mv -f /tmp/.jn_hostid /sysroot/etc/hostid
    fi
    : > /sysroot/.os_update
    sync
fi
fi # end FACTORY_DONE=0

# Fase 6: Instalacion directa de root.tlz desde NAND UBIFS con progreso en vivo en la fila 2 del LCD
CURR_OSV=""
[ -f /sysroot/etc/os_version ] && CURR_OSV=$(cat /sysroot/etc/os_version 2>/dev/null || true)
INIT_OSV=$(cat /etc/os_version 2>/dev/null || true)
if [ -e /sysroot/.os_update ] || [ -e /sysroot/.os_reinstall ] || [ ! -e /sysroot/sbin/init ] || [ -z "$CURR_OSV" ] || [ "$CURR_OSV" != "$INIT_OSV" ]; then
    REINSTALL_FLAG=0
    [ -e /sysroot/.os_reinstall ] && REINSTALL_FLAG=1

    UBI_MTD=$(awk -F: '/"ubifs"/{sub(/^mtd/,"",$1); print $1; exit}' /proc/mtd 2>/dev/null || true)
    [ -n "$UBI_MTD" ] || UBI_MTD=4

    if [ ! -c /dev/ubi0_0 ]; then
        lcd_msg "Instalando SO..." "Adjuntando NAND"
        ubiattach -m "$UBI_MTD" >>"$LOG" 2>&1 || true
        u=0
        while [ "$u" -lt 12 ] && [ ! -c /dev/ubi0_0 ]; do
            usleep 500000 2>/dev/null || sleep 1
            u=$((u + 1))
        done
    fi
    [ -c /dev/ubi0_0 ] || rescue_shell "ERR: sin ubi0_0" "Fallo UBI NAND" "fwerror"

    mkdir -p /media/boot
    lcd_msg "Instalando SO..." "Montando UBIFS.."
    mount -t ubifs -o ro /dev/ubi0_0 /media/boot >>"$LOG" 2>&1 || { ubidetach -m "$UBI_MTD" 2>/dev/null || true; rescue_shell "ERR: mount UBIFS" "Fallo /media/boot" "fwerror"; }
    [ -f /media/boot/root.tlz ] || { umount /media/boot 2>/dev/null || true; ubidetach -m "$UBI_MTD" 2>/dev/null || true; rescue_shell "ERR: sin root.tlz" "Falta en NAND" "fwerror"; }

    EXPECTED_ROOT_MD5="__ROOT_TLZ_MD5__"
    lcd_msg "Instalando SO..." "Verificando MD5"
    ACT_MD5=$(md5sum /media/boot/root.tlz | awk '{print $1}')
    log_msg "MD5 root.tlz: expected=$EXPECTED_ROOT_MD5 actual=$ACT_MD5"
    if [ "$ACT_MD5" != "$EXPECTED_ROOT_MD5" ]; then
        umount /media/boot 2>/dev/null || true
        ubidetach -m "$UBI_MTD" 2>/dev/null || true
        rescue_shell "ERR MD5 root.tlz" "Imagen corrupta" "fwerror"
    fi

    # Si ya habia JecoNAS instalado y NO es OS Reinstall, respaldar config del usuario (IP, fstab, usuarios, SMB, SSH)
    PRESERVE_CFG=0
    if [ "$REINSTALL_FLAG" -eq 0 ] && [ -f /sysroot/etc/os-release ] && grep -q '^ID=jeconas' /sysroot/etc/os-release 2>/dev/null; then
        PRESERVE_CFG=1
        lcd_msg "Instalando SO..." "Guardando config"
        rm -rf /tmp/.jn_keep
        mkdir -p /tmp/.jn_keep/etc/systemd /tmp/.jn_keep/etc/samba /tmp/.jn_keep/etc/ssh /tmp/.jn_keep/etc/mdadm
        for f in machine-id fstab hostname hosts passwd shadow group gshadow localtime timezone exports vsftpd.conf rsyncd.conf; do
            [ -e "/sysroot/etc/$f" ] && cp -a "/sysroot/etc/$f" "/tmp/.jn_keep/etc/$f" 2>/dev/null || true
        done
        BTRFS_KEEP=$(awk '!/^[[:space:]]*#/ && $3=="btrfs"{c++} END{print c+0}' /sysroot/etc/fstab 2>/dev/null || echo 0)
        log_msg "Entradas Btrfs respaldadas en fstab: $BTRFS_KEEP"
        [ -f /sysroot/etc/mdadm/mdadm.conf ] && cp -a /sysroot/etc/mdadm/mdadm.conf /tmp/.jn_keep/etc/mdadm/mdadm.conf 2>/dev/null || true
        [ -d /sysroot/etc/systemd/network ] && cp -a /sysroot/etc/systemd/network /tmp/.jn_keep/etc/systemd/ 2>/dev/null || true
        [ -f /sysroot/etc/samba/smb.conf ] && cp -a /sysroot/etc/samba/smb.conf /tmp/.jn_keep/etc/samba/ 2>/dev/null || true
        [ -d /sysroot/etc/nut ] && cp -a /sysroot/etc/nut /tmp/.jn_keep/etc/ 2>/dev/null || true
        for k in /sysroot/etc/ssh/ssh_host_*; do
            [ -e "$k" ] && cp -a "$k" /tmp/.jn_keep/etc/ssh/ 2>/dev/null || true
        done
        : > /tmp/.jn_keep/svc_disabled
        : > /tmp/.jn_keep/svc_enabled
        for s in smbd nfs-server vsftpd rsync ssh jeconas-pppoe nut-server nut-monitor; do
            if [ -e "/sysroot/etc/systemd/system/multi-user.target.wants/${s}.service" ]; then
                echo "$s" >> /tmp/.jn_keep/svc_enabled
            else
                echo "$s" >> /tmp/.jn_keep/svc_disabled
            fi
        done
        for w in /sysroot/etc/systemd/system/multi-user.target.wants/wg-quick@*.service; do
            [ -e "$w" ] && echo "$(basename "$w" .service)" >> /tmp/.jn_keep/svc_enabled
        done
        [ -e /sysroot/etc/systemd/system/timers.target.wants/jeconas-snapshots.timer ] && echo "1" > /tmp/.jn_keep/snap_timer
        log_msg "Configuracion de usuario JecoNAS respaldada en /tmp/.jn_keep"
    fi

    rm -f /tmp/.jn_reinst_btrfs /tmp/.jn_reinst_mdadm
    if [ "$REINSTALL_FLAG" -eq 1 ] && [ "$FACTORY_DONE" -eq 0 ]; then
        if [ -f /sysroot/etc/fstab ]; then
            awk '!/^[[:space:]]*#/ && $3=="btrfs" && $2 ~ /^\// && $2 != "/"{print $0}' /sysroot/etc/fstab > /tmp/.jn_reinst_btrfs 2>/dev/null || true
        fi
        if [ -f /sysroot/etc/mdadm/mdadm.conf ]; then
            cp -a /sysroot/etc/mdadm/mdadm.conf /tmp/.jn_reinst_mdadm 2>/dev/null || true
        fi
        BTRFS_REINST_CNT=$(wc -l < /tmp/.jn_reinst_btrfs 2>/dev/null || echo 0)
        log_msg "OS Reinstall: entradas Btrfs preservadas=$BTRFS_REINST_CNT"
    fi

    lcd_msg "Instalando SO..." "Extrayendo 0%"
    log_msg "Extrayendo /media/boot/root.tlz en /sysroot..."
    TLZ_BYTES=$(stat -c %s /media/boot/root.tlz 2>/dev/null || wc -c < /media/boot/root.tlz)
    case "$TLZ_BYTES" in
        [0-9]*) ;;
        *) TLZ_BYTES=85000000 ;;
    esac
    TOT_KB=$((TLZ_BYTES / 1024))
    [ "$TOT_KB" -lt 1 ] && TOT_KB=1
    TOT_MB=$((TLZ_BYTES / 1048576))
    [ "$TOT_MB" -lt 1 ] && TOT_MB=1
    rm -f /tmp/.tlz.fifo
    mknod /tmp/.tlz.fifo p
    (exec unlzma -c < /media/boot/root.tlz > /tmp/.tlz.fifo 2>/tmp/unlzma.log) &
    LZ_PID=$!
    : > /tmp/.extracting
    (
        while [ -f /tmp/.extracting ]; do
            POS=$(awk '/^pos:/{print $2}' "/proc/$LZ_PID/fdinfo/0" 2>/dev/null)
            case "$POS" in
                [0-9]*)
                    POS_KB=$((POS / 1024))
                    READ_MB=$((POS / 1048576))
                    PCT=$((POS_KB * 100 / TOT_KB))
                    [ "$PCT" -lt 1 ] && PCT=1
                    [ "$PCT" -gt 99 ] && PCT=99
                    lcd_msg "Instalando SO..." "Extr. ${READ_MB}/${TOT_MB}M ${PCT}%"
                    ;;
            esac
            sleep 2
        done
    ) &
    MON_PID=$!

    (cd /sysroot && tar xf /tmp/.tlz.fifo) >/tmp/tar.log 2>&1
    TAR_RC=$?
    wait "$LZ_PID" 2>/dev/null
    LZ_RC=$?
    rm -f /tmp/.extracting /tmp/.tlz.fifo
    kill "$MON_PID" 2>/dev/null || true
    wait "$MON_PID" 2>/dev/null || true

    if [ "$TAR_RC" -ne 0 ] || [ "$LZ_RC" -ne 0 ]; then
        cat /tmp/unlzma.log /tmp/tar.log >> "$LOG" 2>/dev/null || true
        umount /media/boot 2>/dev/null || true
        ubidetach -m "$UBI_MTD" 2>/dev/null || true
        rescue_shell "ERR tar=$TAR_RC lz=$LZ_RC" "Fallo extraer SO" "fwerror"
    fi

    lcd_msg "Instalando SO..." "Extr. ${TOT_MB}/${TOT_MB}M 100%"
    log_msg "Extraccion root.tlz completada (rc=0)"

    lcd_msg "Instalando SO..." "Verificando init"
    if [ ! -e /sysroot/sbin/init ] || [ ! -x /sysroot/usr/lib/systemd/systemd ]; then
        umount /media/boot 2>/dev/null || true
        ubidetach -m "$UBI_MTD" 2>/dev/null || true
        rescue_shell "ERR sin systemd" "Falta /sbin/init" "fwerror"
    fi
    rm -f /sysroot/etc/dpkg/dpkg.cfg.d/90jeconas-nodoc 2>/dev/null || true

    if [ "$PRESERVE_CFG" -eq 1 ] && [ -d /tmp/.jn_keep/etc ]; then
        lcd_msg "Instalando SO..." "Restaurando cfg"
        [ -e /tmp/.jn_keep/etc/machine-id ] && rm -f /sysroot/etc/machine-id
        cp -af /tmp/.jn_keep/etc/. /sysroot/etc/ 2>/dev/null || true
        if [ -d /sysroot/etc/nut ]; then
            chmod 0750 /sysroot/etc/nut 2>/dev/null || true
            chmod 0640 /sysroot/etc/nut/*.conf /sysroot/etc/nut/upsd.users 2>/dev/null || true
            NUT_GID=$(awk -F: '/^nut:/{print $3; exit}' /sysroot/etc/group 2>/dev/null || true)
            [ -n "$NUT_GID" ] && chown -R 0:"$NUT_GID" /sysroot/etc/nut 2>/dev/null || true
        fi
        [ -f /tmp/.jn_keep/etc/fstab ] && cp -f /tmp/.jn_keep/etc/fstab /sysroot/etc/fstab 2>/dev/null || true
        BTRFS_REST=$(awk '!/^[[:space:]]*#/ && $3=="btrfs"{c++} END{print c+0}' /sysroot/etc/fstab 2>/dev/null || echo 0)
        log_msg "Entradas Btrfs restauradas en /sysroot/etc/fstab: $BTRFS_REST"
        [ -e /sysroot/etc/machine-id ] && chmod 0444 /sysroot/etc/machine-id 2>/dev/null || true
        rm -f /sysroot/etc/sysctl.d/99-jeconas.conf 2>/dev/null || true
        for app_spec in "airdcpp:AirDC++ Web Client" "rustdesk:RustDesk Server" "transmission:Transmission BitTorrent"; do
            APP_U="${app_spec%%:*}"
            APP_D="${app_spec#*:}"
            if [ -f /sysroot/etc/passwd ] && ! grep -q "^${APP_U}:" /sysroot/etc/passwd 2>/dev/null; then
                APP_ID=$(awk -F: '{used[$3]=1} END {for(i=950;i>=500;i--) if(!used[i]){print i; exit}}' /sysroot/etc/passwd /sysroot/etc/group 2>/dev/null)
                if [ -n "$APP_ID" ]; then
                    grep -q "^${APP_U}:" /sysroot/etc/group 2>/dev/null || echo "${APP_U}:x:${APP_ID}:" >> /sysroot/etc/group
                    [ -f /sysroot/etc/gshadow ] && ! grep -q "^${APP_U}:" /sysroot/etc/gshadow 2>/dev/null && echo "${APP_U}:!::" >> /sysroot/etc/gshadow
                    echo "${APP_U}:x:${APP_ID}:${APP_ID}:${APP_D}:/nonexistent:/usr/sbin/nologin" >> /sysroot/etc/passwd
                    [ -f /sysroot/etc/shadow ] && ! grep -q "^${APP_U}:" /sysroot/etc/shadow 2>/dev/null && echo "${APP_U}:*:19800:0:99999:7:::" >> /sysroot/etc/shadow
                fi
            fi
        done
        if [ -f /tmp/.jn_keep/snap_timer ] && [ -e /sysroot/lib/systemd/system/jeconas-snapshots.timer ]; then
            mkdir -p /sysroot/etc/systemd/system/timers.target.wants
            ln -sf /lib/systemd/system/jeconas-snapshots.timer /sysroot/etc/systemd/system/timers.target.wants/jeconas-snapshots.timer
        fi
        for nf in /sysroot/etc/systemd/network/10-eth0.network /sysroot/etc/systemd/network/10-eth1.network /sysroot/etc/systemd/network/90-ether-dhcp.network; do
            if [ -f "$nf" ] && grep -q '^DHCP=yes$' "$nf" 2>/dev/null && grep -q '^IPv6AcceptRA=yes$' "$nf" 2>/dev/null; then
                if ! grep -q '^LinkLocalAddressing=' "$nf" 2>/dev/null || grep -q '^LinkLocalAddressing=ipv4$' "$nf" 2>/dev/null; then
                    sed -i 's/^DHCP=yes$/DHCP=ipv4/; s/^IPv6AcceptRA=yes$/IPv6AcceptRA=no/; s/^LinkLocalAddressing=ipv4$/LinkLocalAddressing=no/' "$nf" 2>/dev/null || true
                    grep -q '^LinkLocalAddressing=' "$nf" 2>/dev/null || echo "LinkLocalAddressing=no" >> "$nf"
                fi
            fi
        done
        sed -i "s/^LinkLocalAddressing=ipv4$/LinkLocalAddressing=no/" /sysroot/etc/systemd/network/*.network 2>/dev/null || true
        if [ -f /tmp/.jn_keep/svc_disabled ]; then
            while IFS= read -r s; do
                [ -n "$s" ] && rm -f "/sysroot/etc/systemd/system/multi-user.target.wants/${s}.service"
            done < /tmp/.jn_keep/svc_disabled
        fi
        if [ -f /tmp/.jn_keep/svc_enabled ]; then
            while IFS= read -r s; do
                for u in "/sysroot/usr/lib/systemd/system/${s}.service" "/sysroot/lib/systemd/system/${s}.service"; do
                    if [ -e "$u" ]; then
                        ln -sf "${u#/sysroot}" "/sysroot/etc/systemd/system/multi-user.target.wants/${s}.service"
                        break
                    fi
                done
            done < /tmp/.jn_keep/svc_enabled
        fi
        rm -rf /tmp/.jn_keep
        log_msg "Configuracion de usuario JecoNAS restaurada tras actualizacion"
    fi

    lcd_msg "Instalando SO..." "Limpiando flags"
    if [ "$REINSTALL_FLAG" -eq 1 ]; then
        rm -f /sysroot/etc/jeconas/auth.json \
            /sysroot/etc/jeconas/devmode.json \
            /sysroot/etc/jeconas/bridge.json \
            /sysroot/etc/jeconas/router.json \
            /sysroot/etc/jeconas/router.nft \
            /sysroot/etc/jeconas/firewall.* \
            /sysroot/etc/jeconas/wireguard.json \
            /sysroot/etc/jeconas/wg.json \
            /sysroot/etc/jeconas/panel-ports.json \
            /sysroot/etc/jeconas/ports.json \
            /sysroot/etc/jeconas/rsyncd.secrets \
            /sysroot/etc/jeconas/rclone.conf \
            /sysroot/etc/jeconas/cloud-backups.json \
            /sysroot/etc/jeconas/public-links.json \
            /sysroot/etc/jeconas/webdav.json \
            /sysroot/etc/jeconas/button-action.sh \
            /sysroot/etc/jeconas/ca.key \
            /sysroot/etc/jeconas/tls.key \
            /sysroot/etc/jeconas/acme.key \
            /sysroot/etc/jeconas/acme-account.key \
            /sysroot/etc/jeconas/staged_update.* \
            /sysroot/etc/jeconas/dev-debug.log \
            /sysroot/etc/wireguard/*.conf \
            /sysroot/etc/jeconas/apps-installed.json \
            /sysroot/etc/jeconas/rustdesk.json \
            /sysroot/etc/jeconas/transmission.json \
            /sysroot/etc/systemd/system/airdcppd.service \
            /sysroot/etc/systemd/system/transmission-daemon.service \
            /sysroot/etc/systemd/system/rustdesk-hbbs.service \
            /sysroot/etc/systemd/system/rustdesk-hbbr.service \
            /sysroot/etc/systemd/network/05-bond0.netdev \
            /sysroot/etc/systemd/network/06-bond0.network \
            /sysroot/etc/systemd/network/05-br0.netdev \
            /sysroot/etc/systemd/network/06-br0.network \
            /sysroot/etc/systemd/network/07-br0-eth0.network \
            /sysroot/etc/systemd/network/07-br0-eth1.network \
            /sysroot/etc/systemd/network/07-router-lan.network \
            /sysroot/etc/systemd/network/10-pppoe-vlan.* \
            /sysroot/etc/sysctl.d/98-jeconas-router.conf
        rm -f /sysroot/etc/jeconas/pppoe.json \
            /sysroot/etc/jeconas/airdcpp.json \
            /sysroot/etc/jeconas/bond.json \
            /sysroot/etc/ppp/peers/jeconas-pppoe \
            /sysroot/etc/ppp/pap-secrets \
            /sysroot/etc/ppp/chap-secrets \
            /sysroot/etc/ppp/ip-up.d/98-jeconas-dns \
            /sysroot/etc/ppp/ip-down.d/98-jeconas-dns \
            /sysroot/etc/ppp/ip-up.d/99-jeconas-mss \
            /sysroot/etc/ppp/ip-down.d/99-jeconas-mss \
            /sysroot/etc/systemd/system/multi-user.target.wants/jeconas-pppoe.service \
            /sysroot/etc/systemd/system/multi-user.target.wants/airdcppd.service \
            /sysroot/etc/systemd/system/multi-user.target.wants/transmission-daemon.service \
            /sysroot/etc/systemd/system/multi-user.target.wants/rustdesk-hbbs.service \
            /sysroot/etc/systemd/system/multi-user.target.wants/rustdesk-hbbr.service \
            /sysroot/etc/systemd/system/multi-user.target.wants/wg-quick@*.service
        rm -rf /sysroot/etc/systemd/network/*.network.d /sysroot/etc/systemd/system/airdcppd.service.d
        if [ "$FACTORY_DONE" -eq 0 ] && [ -s /tmp/.jn_reinst_btrfs ]; then
            mkdir -p /sysroot/etc
            while IFS= read -r bf_line; do
                [ -n "$bf_line" ] || continue
                bf_mp=$(echo "$bf_line" | awk '{print $2}')
                [ -n "$bf_mp" ] && mkdir -p "/sysroot${bf_mp}" 2>/dev/null || true
                if [ -n "$bf_mp" ] && ! awk -v mp="$bf_mp" '!/^[[:space:]]*#/ && $2==mp{found=1} END{exit !found}' /sysroot/etc/fstab 2>/dev/null; then
                    echo "$bf_line" >> /sysroot/etc/fstab
                fi
            done < /tmp/.jn_reinst_btrfs
            rm -f /tmp/.jn_reinst_btrfs
        fi
        if [ "$FACTORY_DONE" -eq 0 ] && [ -f /tmp/.jn_reinst_mdadm ]; then
            mkdir -p /sysroot/etc/mdadm
            cp -af /tmp/.jn_reinst_mdadm /sysroot/etc/mdadm/mdadm.conf 2>/dev/null || true
            rm -f /tmp/.jn_reinst_mdadm
        fi
    fi
    rm -f /sysroot/.os_update /sysroot/.os_reinstall /sysroot/.os_install

    lcd_msg "Instalando SO..." "Sincronizando..."
    mkdir -p /sysroot/var/log
    cat "$LOG" >> /sysroot/var/log/jeconas-initrd.log 2>/dev/null || true
    sync

    lcd_msg "Instalando SO..." "Desmontando NAND"
    umount /media/boot 2>/dev/null || true
    ubidetach -m "$UBI_MTD" 2>/dev/null || true
fi

# Fase 7: Actualizacion fail-closed de U-Boot (mtd0) en ReadyNAS RN104 (NUNCA toca mtd1)
read_mtd0_md5() {
    _sz="$1"
    _full=$((_sz / 4096))
    _rem=$((_sz % 4096))
    _tot="$_full"
    [ "$_rem" -gt 0 ] && _tot=$((_full + 1))
    rm -f /tmp/.mtd0_full /tmp/.mtd0_chk
    dd if=/dev/mtd0 of=/tmp/.mtd0_full bs=4096 count="$_tot" 2>/dev/null || return 1
    if [ "$_rem" -gt 0 ]; then
        dd if=/tmp/.mtd0_full of=/tmp/.mtd0_chk bs=4096 count="$_full" 2>/dev/null || { rm -f /tmp/.mtd0_full /tmp/.mtd0_chk; return 1; }
        dd if=/tmp/.mtd0_full bs=4096 skip="$_full" count=1 2>/dev/null | dd bs=1 count="$_rem" >> /tmp/.mtd0_chk 2>/dev/null || { rm -f /tmp/.mtd0_full /tmp/.mtd0_chk; return 1; }
        _h=$(md5sum /tmp/.mtd0_chk 2>/dev/null | awk '{print $1}')
    else
        _h=$(md5sum /tmp/.mtd0_full 2>/dev/null | awk '{print $1}')
    fi
    rm -f /tmp/.mtd0_full /tmp/.mtd0_chk
    [ -n "$_h" ] || return 1
    printf '%s\n' "$_h"
}

if grep -qi "ReadyNAS 104" /proc/device-tree/model 2>/dev/null && grep -Eq '^mtd0: 00180000 [0-9a-f]+ "u-boot"' /proc/mtd 2>/dev/null; then
    UB_KWB="/sysroot/usr/share/jeconas/u-boot-rn104.kwb"
    UB_MD5_FILE="/sysroot/usr/share/jeconas/u-boot-rn104.kwb.md5"
    if [ -s "$UB_KWB" ] && [ -s "$UB_MD5_FILE" ]; then
        UB_SZ=$(wc -c < "$UB_KWB" | tr -d ' \n')
        UB_EXP_MD5=$(awk '{print $1; exit}' "$UB_MD5_FILE")
        UB_FILE_MD5=$(md5sum "$UB_KWB" 2>/dev/null | awk '{print $1}')
        if [ -z "$UB_SZ" ] || [ "$UB_SZ" -le 0 ] || [ "$UB_SZ" -gt 1572864 ]; then
            log_msg "ERROR U-Boot mtd0: tamano invalido ($UB_SZ bytes); omitiendo actualizacion"
        elif [ -z "$UB_EXP_MD5" ] || [ "$UB_FILE_MD5" != "$UB_EXP_MD5" ]; then
            log_msg "ERROR U-Boot mtd0: MD5 de archivo no coincide (exp=$UB_EXP_MD5 act=$UB_FILE_MD5); omitiendo"
        else
            UB_CUR_MD5=$(read_mtd0_md5 "$UB_SZ" || true)
            if [ "$UB_CUR_MD5" = "$UB_EXP_MD5" ]; then
                log_msg "U-Boot RN104 ya actualizado (md5=$UB_CUR_MD5)"
            else
                log_msg "U-Boot RN104 requiere actualizacion (cur=$UB_CUR_MD5 new=$UB_EXP_MD5 size=$UB_SZ)"
                mkdir -p /sysroot/var/backups
                UB_BAK="/sysroot/var/backups/mtd0-factory-backup.bin"
                UB_BAK_OK=1
                if [ ! -s "$UB_BAK" ]; then
                    log_msg "Guardando backup previo de /dev/mtd0 en $UB_BAK"
                    if ! dd if=/dev/mtd0 of="$UB_BAK" bs=4096 2>>"$LOG"; then
                        UB_BAK_OK=0
                        rm -f "$UB_BAK"
                    fi
                    sync
                fi
                if [ "$UB_BAK_OK" -eq 1 ]; then
                    UB_BAK_SZ=$(wc -c < "$UB_BAK" | tr -d ' \n')
                    [ "$UB_BAK_SZ" = "1572864" ] || UB_BAK_OK=0
                fi
                if [ "$UB_BAK_OK" -ne 1 ]; then
                    log_msg "ERROR U-Boot mtd0: fallo backup previo (fail-closed); continuando sin tocar mtd0"
                else
                    UB_OK=0
                    for _try in 1 2; do
                        lcd_msg "Actualizando" "U-Boot (mtd0)..."
                        log_msg "Flasheando /dev/mtd0 (intento $_try/2, mtd1 intacto)..."
                        if flash_erase -q /dev/mtd0 0 0 >>"$LOG" 2>&1 && nandwrite -pq /dev/mtd0 "$UB_KWB" >>"$LOG" 2>&1; then
                            UB_VER_MD5=$(read_mtd0_md5 "$UB_SZ" || true)
                            log_msg "Verificacion lectura /dev/mtd0: exp=$UB_EXP_MD5 got=$UB_VER_MD5"
                            if [ "$UB_VER_MD5" = "$UB_EXP_MD5" ]; then
                                UB_OK=1
                                break
                            fi
                        fi
                        log_msg "AVISO: intento $_try de flasheo mtd0 fallo"
                    done
                    if [ "$UB_OK" -ne 1 ]; then
                        UB_AFTER_MD5=$(read_mtd0_md5 "$UB_SZ" || true)
                        if [ -n "$UB_CUR_MD5" ] && [ "$UB_AFTER_MD5" = "$UB_CUR_MD5" ]; then
                            log_msg "AVISO U-Boot mtd0: no se pudo escribir (mtd0 intacto, md5=$UB_AFTER_MD5); continuando arranque normal"
                            mkdir -p /sysroot/var/log
                            cat "$LOG" >> /sysroot/var/log/jeconas-initrd.log 2>/dev/null || true
                            sync
                        else
                            mkdir -p /sysroot/var/log
                            cat "$LOG" >> /sysroot/var/log/jeconas-initrd.log 2>/dev/null || true
                            sync
                            rescue_shell "ERR mtd0 U-Boot" "Usa kwboot UART" "fwerror"
                        fi
                    fi
                    if [ "$UB_OK" -eq 1 ]; then
                        log_msg "U-Boot RN104 actualizado y verificado OK; reiniciando"
                        mkdir -p /sysroot/var/log
                        cat "$LOG" >> /sysroot/var/log/jeconas-initrd.log 2>/dev/null || true
                        sync
                        umount /sysroot 2>/dev/null || true
                        lcd_msg "U-Boot OK!" "Reiniciando..."
                        sleep 2
                        reboot -f
                    fi
                fi
            fi
        fi
    else
        log_msg "AVISO U-Boot mtd0: artefactos no presentes en /sysroot/usr/share/jeconas; omitiendo"
    fi
fi

# Fase 8: Arranque limpio a Debian 13 systemd via switch_root
if [ "${BOOT_RO:-0}" -eq 1 ] || [ -e /sysroot/.boot_readonly ]; then
    mkdir -p /sysroot/run
    : > /sysroot/run/jeconas-ro-volumes
    rm -f /sysroot/.boot_readonly
fi
lcd_msg "Arrancando SO..." "Preparando /dev"
mkdir -p /sysroot/var/log
cat "$LOG" >> /sysroot/var/log/jeconas-initrd.log 2>/dev/null || true
sync

lcd_msg "Arrancando SO..." "Lanzando systemd"
mount --move /dev /sysroot/dev 2>/dev/null || mount -o move /dev /sysroot/dev 2>/dev/null || umount /dev 2>/dev/null || true
umount /sys 2>/dev/null || true
umount /proc 2>/dev/null || true

exec /sbin/switch_root /sysroot /sbin/init
rescue_shell "ERR switch_root" "Fallo PID 1"
EOF
sed -i "s|__JN_VERSION__|${JN_VERSION}|g; s|__ROOTFS_MB__|${ROOTFS_MB}|g; s|__ROOT_TLZ_MD5__|${ROOT_TLZ_MD5}|g" "$INITRD_DIR/init"
chmod 755 "$INITRD_DIR/init"
sh -n "$INITRD_DIR/init"
if command -v qemu-arm-static >/dev/null 2>&1; then
    qemu-arm-static -L "$INITRD_DIR" "$INITRD_DIR/bin/sh" -n "$INITRD_DIR/init"
fi

# Reempaquetar CPIO + LZMA
find . | cpio -o -H newc --quiet | xz --format=lzma -9 > "$BUILD/initrd.cpio.lzma"
mkimage -A arm -O linux -T ramdisk -C lzma -a 0x00000000 -e 0x00000000 \
    -n "initramfs" -d "$BUILD/initrd.cpio.lzma" "$PAYLOAD/initrd.gz" >/dev/null

INITRD_SZ=$(stat -c %s "$PAYLOAD/initrd.gz")
echo "[initrd] initrd.gz generado: $INITRD_SZ bytes (limite $INITRD_MAX)"
[ "$INITRD_SZ" -le "$INITRD_MAX" ] || { echo "ERROR: initrd.gz excede el limite de 4 MiB"; exit 1; }

echo "=== [3/5] Generando csums.md5 ==="
cd "$PAYLOAD"
rm -f csums.md5
md5sum \
    initrd.gz \
    kernel \
    kernel.alpine \
    kernel.arm \
    root.tlz \
    u-boot-*.img > csums.md5

echo "[payload] Verificacion de integridad csums.md5:"
md5sum -c csums.md5

echo "=== [4/5] Creando payload.tar ==="
PAYLOAD_TAR="$BUILD/payload.tar"
rm -f "$PAYLOAD_TAR"
tar --owner=0 --group=0 -cf "$PAYLOAD_TAR" -C "$PAYLOAD" \
    csums.md5 \
    initrd.gz \
    kernel \
    kernel.alpine \
    kernel.arm \
    root.tlz \
    u-boot-rn102-2.0.img \
    u-boot-rn104-2.0.img \
    u-boot-rn202-1.2.img \
    u-boot-rn204-1.2.img \
    u-boot-rn2120-2.0.img \
    u-boot-rn25-2.0.img

PAYLOAD_SIZE=$(stat -c %s "$PAYLOAD_TAR")
TOTAL_IMG_SIZE=$((PAYLOAD_SIZE + 16384))
PAYLOAD_MD5=$(md5sum "$PAYLOAD_TAR" | awk '{print $1}')
# Usar EXACTAMENTE el mismo timestamp que /etc/os_version dentro de root.tlz
if [ -f "$BUILD/BUILD_TIME" ]; then
    BUILD_TIME=$(cat "$BUILD/BUILD_TIME")
else
    BUILD_TIME=$(date +%s)
fi

echo "=== [5/5] Generando cabecera Netgear de 16 KB y archivo final .img ==="
HEADER_BIN="$BUILD/header.bin"
dd if=/dev/zero of="$HEADER_BIN" bs=16384 count=1 status=none
printf "info::name=ReadyNASOS,version=%s,time=%s,size=%s,md5sum=%s,arch=%s,descr=%s\n\n" \
    "$JN_HDR_VERSION" "$BUILD_TIME" "$TOTAL_IMG_SIZE" "$PAYLOAD_MD5" "arm" "$JN_NAME" | \
    dd of="$HEADER_BIN" bs=1 conv=notrunc status=none
# Version real JecoNAS en linea separada (offset 512), ignorada por ReadyNAS OS 6
printf "jeconas::version=%s\n" "$JN_VERSION" | dd of="$HEADER_BIN" bs=1 seek=512 conv=notrunc status=none

# Concatenar cabecera de 16 KB + payload.tar -> .img final
mkdir -p "$(dirname "$OUT_IMG")"
rm -f "$OUT_IMG"
cat "$HEADER_BIN" "$PAYLOAD_TAR" > "$OUT_IMG"
FINAL_SIZE=$(stat -c %s "$OUT_IMG")

echo "================================================================="
echo " FIRMWARE ${JN_NAME} ${JN_VERSION} EMPAQUETADO CON ÉXITO"
echo "================================================================="
echo " Archivo de salida: $OUT_IMG"
echo " Tamaño Total     : $FINAL_SIZE bytes ($(numfmt --to=iec $FINAL_SIZE))"
echo " Cabecera Netgear : 16,384 bytes"
echo " MD5 del Payload  : $PAYLOAD_MD5"
echo " Cabecera:"
tr -d '\000' < "$HEADER_BIN"
echo "================================================================="
