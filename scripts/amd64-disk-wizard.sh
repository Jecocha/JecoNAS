#!/bin/sh
# JecoNAS OS x86-64 — Asistente TUI de particionado nativo para Debian Installer (d-i).
# Se ejecuta desde partman/early_command usando cdebconf (compatible con VGA y consola serie).
set -eu

TPL_FILE="/cdrom/jeconas/amd64-wizard.templates"
CHOICE_ENV="/tmp/jeconas-disk-choice.env"
MIN_BYTES=16000000000

. /usr/share/debconf/confmodule

if [ -f "$TPL_FILE" ]; then
    debconf-loadtemplate jeconas "$TPL_FILE"
fi

# 1. Bloqueo fail-closed del medio de instalacion (/cdrom, /hd-media, dm-*/slaves, JECONAS_*, iso9660)
EXCLUDED_DISKS=""
PROTECTED_LINES=""

add_excluded() {
    d="$1"
    reason="$2"
    [ -n "$d" ] || return 0
    case " $EXCLUDED_DISKS " in
        *" $d "*) return 0 ;;
    esac
    EXCLUDED_DISKS="$EXCLUDED_DISKS $d"
    PROTECTED_LINES="${PROTECTED_LINES}/dev/${d} [MEDIO DE INSTALACION - PROTEGIDO: ${reason}] "
}

resolve_parent_disks() {
    dev="$1"
    reason="$2"
    dev="${dev#/dev/}"
    [ -n "$dev" ] || return 0
    if [ -d "/sys/block/$dev/slaves" ]; then
        found_slave=0
        for sl in "/sys/block/$dev/slaves"/*; do
            [ -e "$sl" ] || continue
            found_slave=1
            resolve_parent_disks "${sl##*/}" "$reason"
        done
        if [ "$found_slave" -eq 1 ]; then
            return 0
        fi
    fi
    if [ -e "/sys/class/block/$dev/partition" ]; then
        p=$(readlink -f "/sys/class/block/$dev/.." 2>/dev/null || true)
        p="${p##*/}"
        if [ -n "$p" ] && [ -d "/sys/block/$p" ]; then
            if [ -d "/sys/block/$p/slaves" ]; then
                found_slave=0
                for sl in "/sys/block/$p/slaves"/*; do
                    [ -e "$sl" ] || continue
                    found_slave=1
                    resolve_parent_disks "${sl##*/}" "$reason"
                done
                [ "$found_slave" -eq 1 ] && return 0
            fi
            add_excluded "$p" "$reason"
            return 0
        fi
    fi
    if [ -d "/sys/block/$dev" ]; then
        add_excluded "$dev" "$reason"
    fi
}

while read -r msrc mpt _rest; do
    case "$mpt" in
        /cdrom|/hd-media)
            case "$msrc" in
                /dev/*) resolve_parent_disks "$msrc" "$mpt" ;;
            esac
            ;;
    esac
done < /proc/mounts

if command -v blkid >/dev/null 2>&1; then
    for bdev in $(blkid -o device 2>/dev/null || true); do
        lbl=$(blkid -s LABEL -o value "$bdev" 2>/dev/null || true)
        fst=$(blkid -s TYPE -o value "$bdev" 2>/dev/null || true)
        case "$lbl" in
            JECONAS_*) resolve_parent_disks "$bdev" "$lbl" ;;
        esac
        if [ "$fst" = "iso9660" ]; then
            resolve_parent_disks "$bdev" "iso9660"
        fi
    done
fi

is_excluded() {
    case " $EXCLUDED_DISKS " in
        *" $1 "*) return 0 ;;
    esac
    return 1
}

is_valid_disk() {
    case " $VALID_DISKS " in
        *" $1 "*) return 0 ;;
    esac
    return 1
}

disk_part_prefix() {
    case "$1" in
        nvme*|mmcblk*) echo "${1}p" ;;
        *) echo "$1" ;;
    esac
}

disk_bus() {
    d="$1"
    case "$d" in
        nvme*) echo "NVMe"; return ;;
        vd*) echo "VirtIO"; return ;;
        hd*) echo "IDE"; return ;;
    esac
    rp=$(readlink -f "/sys/block/$d" 2>/dev/null || true)
    case "$rp" in
        *usb*) echo "USB" ;;
        *sas*|*scsi*)
            tr=$(cat "/sys/block/$d/device/transport" 2>/dev/null || true)
            if [ -n "$tr" ]; then echo "$tr"; else echo "SATA/SCSI"; fi
            ;;
        *) echo "SATA" ;;
    esac
}

disk_size_gb() {
    sec=$(cat "/sys/block/$1/size" 2>/dev/null || echo 0)
    LC_ALL=C awk -v s="$sec" 'BEGIN { printf "%.1f", (s * 512) / 1000000000 }'
}

disk_size_bytes() {
    sec=$(cat "/sys/block/$1/size" 2>/dev/null || echo 0)
    LC_ALL=C awk -v s="$sec" 'BEGIN { printf "%.0f", s * 512 }'
}

disk_model() {
    d="$1"
    m=$(tr -d '\r\n' < "/sys/block/$d/device/model" 2>/dev/null || true)
    m=$(echo "$m" | sed 's/^[[:space:]]*//; s/[[:space:]]*$//; s/,/ /g')
    [ -z "$m" ] && m="Disco"
    echo "$m"
}

disk_flags() {
    d="$1"
    fl=""
    rem=$(cat "/sys/block/$d/removable" 2>/dev/null || echo 0)
    [ "$rem" = "1" ] && fl="${fl}[USB] "
    rota=$(cat "/sys/block/$d/queue/rotational" 2>/dev/null || echo 1)
    if [ "$rota" = "0" ]; then fl="${fl}[SSD] "; else fl="${fl}[HDD] "; fi
    has_data=0
    for ch in /sys/block/"$d"/"$d"*; do
        [ -e "$ch" ] && has_data=1 && break
    done
    if [ "$has_data" -eq 0 ] && command -v blkid >/dev/null 2>&1; then
        [ -n "$(blkid -o value "/dev/$d" 2>/dev/null || true)" ] && has_data=1
    fi
    [ "$has_data" -eq 1 ] && fl="${fl}[CON DATOS]"
    echo "${fl% }"
}

# 2. Escanear todos los bloques reales (SATA, NVMe, SAS, IDE, USB, VirtIO)
VALID_DISKS=""
VALID_COUNT=0
DISKS_TABLE=""

for path in /sys/block/*; do
    d="${path##*/}"
    case "$d" in
        loop*|ram*|sr*|fd*|dm-*|md*|zram*) continue ;;
    esac
    [ -d "$path/device" ] || continue
    if is_excluded "$d"; then
        continue
    fi
    sz_b=$(disk_size_bytes "$d")
    sz_ok=$(LC_ALL=C awk -v b="$sz_b" -v min="$MIN_BYTES" 'BEGIN { print (b >= min) ? 1 : 0 }')
    [ "$sz_ok" -eq 1 ] || continue
    sz_gb=$(disk_size_gb "$d")
    bus=$(disk_bus "$d")
    mdl=$(disk_model "$d")
    flg=$(disk_flags "$d")
    VALID_DISKS="$VALID_DISKS $d"
    VALID_COUNT=$((VALID_COUNT + 1))
    DISKS_TABLE="${DISKS_TABLE}/dev/${d} | ${mdl} | ${sz_gb} GB | ${bus} | ${flg}  ||  "
done
DISKS_TABLE="${DISKS_TABLE%  ||  }"

if [ -z "$PROTECTED_LINES" ]; then
    PROTECTED_INFO="Medio protegido: ninguno detectado como disco de bloques."
else
    PROTECTED_INFO="Protegido: ${PROTECTED_LINES}"
fi

if [ "$VALID_COUNT" -lt 1 ]; then
    db_subst jeconas/no_disks INFO "$PROTECTED_INFO"
    db_fset jeconas/no_disks seen false
    db_input critical jeconas/no_disks || true
    db_go || true
    exit 1
fi

VER="$(cat /cdrom/jeconas/VERSION 2>/dev/null || echo '2.1.0')"

disk_label() {
    d="$1"
    echo "/dev/${d} ($(disk_model "$d") - $(disk_size_gb "$d") GB - $(disk_bus "$d") $(disk_flags "$d"))"
}

build_choices() {
    CHOICES_C=""
    CHOICES_TXT=""
    skip_d="${1:-}"
    for d in $VALID_DISKS; do
        [ -n "$skip_d" ] && [ "$d" = "$skip_d" ] && continue
        lbl=$(disk_label "$d")
        if [ -z "$CHOICES_C" ]; then
            CHOICES_C="$d"
            CHOICES_TXT="$lbl"
        else
            CHOICES_C="${CHOICES_C}, ${d}"
            CHOICES_TXT="${CHOICES_TXT}, ${lbl}"
        fi
    done
}

# 3. Bucle principal del asistente (captura Cancelar/Atras y revalida contra VALID_DISKS)
while true; do
    if [ "$VALID_COUNT" -ge 2 ]; then
        db_subst jeconas/mode VER "$VER"
        db_subst jeconas/mode DISKS_TABLE "$DISKS_TABLE"
        db_subst jeconas/mode PROTECTED_INFO "$PROTECTED_INFO"
        db_fset jeconas/mode seen false
        db_input critical jeconas/mode || true
        if ! db_go; then
            continue
        fi
        db_get jeconas/mode
        MODE="$RET"
    else
        db_subst jeconas/mode_single_only VER "$VER"
        db_subst jeconas/mode_single_only DISKS_TABLE "$DISKS_TABLE"
        db_subst jeconas/mode_single_only PROTECTED_INFO "$PROTECTED_INFO"
        db_fset jeconas/mode_single_only seen false
        db_input critical jeconas/mode_single_only || true
        if ! db_go; then
            continue
        fi
        MODE="single"
    fi

    SELECTED=""
    MODE_LABEL=""
    OS_MB=16384
    WARNINGS=""

    if [ "$MODE" = "single" ]; then
        MODE_LABEL="1 unidad dedicada al OS (ext4 / + swap 2 GB + zram)"
        build_choices ""
        db_subst jeconas/pick_single CHOICES_C "$CHOICES_C"
        db_subst jeconas/pick_single CHOICES_TXT "$CHOICES_TXT"
        db_fset jeconas/pick_single seen false
        db_input critical jeconas/pick_single || true
        if ! db_go; then
            continue
        fi
        db_get jeconas/pick_single
        SELECTED="$(echo "$RET" | tr -d ',')"
        [ -n "$SELECTED" ] || continue
    elif [ "$MODE" = "raid1" ]; then
        if [ -d /sys/firmware/efi ]; then
            MODE_LABEL="2 unidades en RAID 1 solo para OS (/dev/md0 + swap 2 GB + ESP/GRUB en ambos)"
        else
            MODE_LABEL="2 unidades en RAID 1 solo para OS (/dev/md0 + swap 2 GB + GRUB BIOS en ambos)"
        fi
        build_choices ""
        db_subst jeconas/pick_raid1_a CHOICES_C "$CHOICES_C"
        db_subst jeconas/pick_raid1_a CHOICES_TXT "$CHOICES_TXT"
        db_fset jeconas/pick_raid1_a seen false
        db_input critical jeconas/pick_raid1_a || true
        if ! db_go; then
            continue
        fi
        db_get jeconas/pick_raid1_a
        D1="$RET"
        [ -n "$D1" ] || continue

        build_choices "$D1"
        db_subst jeconas/pick_raid1_b CHOICES_C "$CHOICES_C"
        db_subst jeconas/pick_raid1_b CHOICES_TXT "$CHOICES_TXT"
        db_subst jeconas/pick_raid1_b FIRST_DISK "$D1"
        db_fset jeconas/pick_raid1_b seen false
        db_input critical jeconas/pick_raid1_b || true
        if ! db_go; then
            continue
        fi
        db_get jeconas/pick_raid1_b
        D2="$RET"
        if [ -z "$D2" ] || [ "$D1" = "$D2" ]; then
            db_fset jeconas/need_two seen false
            db_input critical jeconas/need_two || true
            db_go || true
            continue
        fi
        SELECTED="$D1 $D2"
    elif [ "$MODE" = "rn104" ]; then
        MODE_LABEL="Estilo RN104 (RAID 1 OS + swap 2 GB + resto libre para datos)"
        build_choices ""
        db_subst jeconas/pick_rn104 CHOICES_C "$CHOICES_C"
        db_subst jeconas/pick_rn104 CHOICES_TXT "$CHOICES_TXT"
        db_subst jeconas/pick_rn104 OS_GB "12-16"
        db_fset jeconas/pick_rn104 seen false
        db_input critical jeconas/pick_rn104 || true
        if ! db_go; then
            continue
        fi
        db_get jeconas/pick_rn104
        SELECTED=$(echo "$RET" | tr ',' ' ')
        SEL_CNT=0
        for sd in $SELECTED; do SEL_CNT=$((SEL_CNT + 1)); done
        if [ "$SEL_CNT" -lt 2 ]; then
            db_fset jeconas/need_two seen false
            db_input critical jeconas/need_two || true
            db_go || true
            continue
        fi
        # Calcular MIN_GB solo sobre los discos seleccionados
        MIN_GB=999999
        for sd in $SELECTED; do
            is_valid_disk "$sd" || continue
            g=$(disk_size_gb "$sd" | cut -d. -f1)
            [ "$g" -lt "$MIN_GB" ] && MIN_GB="$g"
        done
        if [ "$MIN_GB" -lt 32 ]; then
            OS_MB=12288
        else
            OS_MB=16384
        fi
    else
        continue
    fi

    # Revalidacion estricta fail-closed: cada disco elegido debe estar en VALID_DISKS y NO en EXCLUDED_DISKS
    ALL_OK=1
    for sd in $SELECTED; do
        if ! is_valid_disk "$sd" || is_excluded "$sd"; then
            ALL_OK=0
        fi
    done
    [ "$ALL_OK" -eq 1 ] || continue

    HAS_SSD=0
    HAS_HDD=0
    ERASE_LIST=""
    for sd in $SELECTED; do
        ERASE_LIST="${ERASE_LIST}/dev/${sd} ($(disk_size_gb "$sd") GB $(disk_bus "$sd"))  "
        rota=$(cat "/sys/block/$sd/queue/rotational" 2>/dev/null || echo 1)
        if [ "$rota" = "0" ]; then HAS_SSD=1; else HAS_HDD=1; fi
        rem=$(cat "/sys/block/$sd/removable" 2>/dev/null || echo 0)
        [ "$rem" = "1" ] && WARNINGS="${WARNINGS}AVISO: /dev/${sd} es un dispositivo USB extraible. "
    done
    [ "$HAS_SSD" -eq 1 ] && [ "$HAS_HDD" -eq 1 ] && WARNINGS="${WARNINGS}AVISO: Mezclas discos SSD/NVMe y HDD mecanicos en RAID 1. "

    KEEP_LIST=""
    for kd in $VALID_DISKS; do
        case " $SELECTED " in
            *" $kd "*) continue ;;
        esac
        KEEP_LIST="${KEEP_LIST}/dev/${kd} ($(disk_size_gb "$kd") GB)  "
    done
    [ -z "$KEEP_LIST" ] && KEEP_LIST="(ninguno — todos los discos validos estan seleccionados)"

    db_subst jeconas/confirm MODE_LABEL "$MODE_LABEL"
    db_subst jeconas/confirm ERASE_LIST "$ERASE_LIST"
    db_subst jeconas/confirm KEEP_LIST "$KEEP_LIST"
    db_subst jeconas/confirm WARNINGS "$WARNINGS"
    db_subst jeconas/confirm PROTECTED_INFO "$PROTECTED_INFO"
    db_fset jeconas/confirm seen false
    db_input critical jeconas/confirm || true
    if ! db_go; then
        continue
    fi
    db_get jeconas/confirm
    [ "$RET" = "true" ] && break
done

# 4. Escribir configuracion para late_command
dset() {
    var="$1"
    val="$2"
    if ! db_set "$var" "$val"; then
        db_register debian-installer/dummy "$var"
        db_set "$var" "$val"
        db_subst "$var" ID "$var"
    fi
    db_fset "$var" seen true || true
}

IS_UEFI=0
[ -d /sys/firmware/efi ] && IS_UEFI=1

DISKS_DEV=""
for sd in $SELECTED; do
    DISKS_DEV="${DISKS_DEV}/dev/${sd} "
done
DISKS_DEV="${DISKS_DEV% }"

cat > "$CHOICE_ENV" <<ENVEOF
JECONAS_MODE="${MODE}"
JECONAS_OS_DISKS="${SELECTED}"
JECONAS_IS_UEFI="${IS_UEFI}"
JECONAS_OS_MB="${OS_MB}"
ENVEOF

# 5. Generar receta partman-auto dinamica (UEFI o BIOS Legacy, GPT consistente, swap 2 GB)
REC_FILE="/tmp/jeconas-partman-recipe"
if [ "$MODE" = "single" ]; then
    if [ "$IS_UEFI" -eq 1 ]; then
        cat > "$REC_FILE" <<'EOF'
jeconas-auto ::
    512 512 512 free
        $iflabel{ gpt }
        $reusemethod{ }
        method{ efi } format{ }
    .
    10240 20000 -1 ext4
        $primary{ } $bootable{ }
        method{ format } format{ }
        use_filesystem{ } filesystem{ ext4 }
        mountpoint{ / }
    .
    2048 2048 2048 linux-swap
        method{ swap } format{ }
    .
EOF
    else
        cat > "$REC_FILE" <<'EOF'
jeconas-auto ::
    1 1 1 free
        $iflabel{ gpt }
        $reusemethod{ }
        method{ biosgrub }
    .
    10240 20000 -1 ext4
        $primary{ } $bootable{ }
        method{ format } format{ }
        use_filesystem{ } filesystem{ ext4 }
        mountpoint{ / }
    .
    2048 2048 2048 linux-swap
        method{ swap } format{ }
    .
EOF
    fi
    dset partman-auto/method regular
    dset partman-auto/disk "$DISKS_DEV"
    dset grub-installer/bootdev "$DISKS_DEV"
else
    N=0
    MD0_DEVS=""
    MD1_DEVS=""
    for sd in $SELECTED; do
        N=$((N + 1))
        px=$(disk_part_prefix "$sd")
        if [ -z "$MD0_DEVS" ]; then
            MD0_DEVS="/dev/${px}2"
            MD1_DEVS="/dev/${px}3"
        else
            MD0_DEVS="${MD0_DEVS}#/dev/${px}2"
            MD1_DEVS="${MD1_DEVS}#/dev/${px}3"
        fi
    done
    if [ "$MODE" = "raid1" ]; then
        if [ "$IS_UEFI" -eq 1 ]; then
            cat > "$REC_FILE" <<'EOF'
jeconas-auto ::
    512 512 512 free
        $iflabel{ gpt }
        $reusemethod{ }
        method{ efi } format{ }
    .
    10240 20000 -1 raid
        $primary{ } method{ raid }
    .
    2048 2048 2048 raid
        method{ raid }
    .
EOF
        else
            cat > "$REC_FILE" <<'EOF'
jeconas-auto ::
    1 1 1 free
        $iflabel{ gpt }
        $reusemethod{ }
        method{ biosgrub }
    .
    10240 20000 -1 raid
        $primary{ } method{ raid }
    .
    2048 2048 2048 raid
        method{ raid }
    .
EOF
        fi
    else
        if [ "$IS_UEFI" -eq 1 ]; then
            cat > "$REC_FILE" <<EOF
jeconas-auto ::
    512 512 512 free
        \$iflabel{ gpt }
        \$reusemethod{ }
        method{ efi } format{ }
    .
    ${OS_MB} ${OS_MB} ${OS_MB} raid
        \$primary{ } method{ raid }
    .
    2048 2048 2048 raid
        method{ raid }
    .
    100 1000 -1 ext4
        method{ keep }
    .
EOF
        else
            cat > "$REC_FILE" <<EOF
jeconas-auto ::
    1 1 1 free
        \$iflabel{ gpt }
        \$reusemethod{ }
        method{ biosgrub }
    .
    ${OS_MB} ${OS_MB} ${OS_MB} raid
        \$primary{ } method{ raid }
    .
    2048 2048 2048 raid
        method{ raid }
    .
    100 1000 -1 ext4
        method{ keep }
    .
EOF
        fi
    fi
    dset partman-auto/method raid
    dset partman-auto/disk "$DISKS_DEV"
    dset partman-auto-raid/recipe "1 ${N} 0 ext4 / ${MD0_DEVS} . 1 ${N} 0 swap - ${MD1_DEVS} ."
    dset grub-installer/bootdev "$DISKS_DEV"
fi

dset partman-partitioning/default_label gpt
dset partman-basicfilesystems/choose_label gpt
dset partman-auto/expert_recipe_file "$REC_FILE"
dset partman-auto/choose_recipe jeconas-auto
dset partman-lvm/device_remove_lvm true
dset partman-md/device_remove_md true
dset partman-md/confirm true
dset partman-md/confirm_nooverwrite true
dset partman-md/confirm_nochanges true
dset partman-auto/purge_lvm_from_device true
dset partman-partitioning/confirm_write_new_label true
dset partman/choose_partition finish
dset partman/confirm true
dset partman/confirm_nooverwrite true
dset partman-basicfilesystems/no_swap false
if [ "$MODE" = "rn104" ]; then
    dset partman-basicmethods/method_only false
fi
dset mdadm/boot_degraded true
