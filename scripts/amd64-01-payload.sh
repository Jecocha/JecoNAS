#!/bin/bash
# [amd64-1] Prepara payload JecoNAS y preseeds para Debian Installer (d-i)
set -euo pipefail
. "$(dirname "$0")/../config-amd64.env"

rm -rf "$PAYLOAD_AMD64"
mkdir -p "$PAYLOAD_AMD64"

echo "[amd64-payload] Copiando jeconas-panel-amd64 (${JN_VERSION})..."
[ -x "$TOP/panel/jeconas-panel-amd64" ] || { echo "ERROR: falta $TOP/panel/jeconas-panel-amd64"; exit 1; }
cp -f "$TOP/panel/jeconas-panel-amd64" "$PAYLOAD_AMD64/jeconas-panel"
chmod 755 "$PAYLOAD_AMD64/jeconas-panel"

echo "[amd64-payload] Verificando JecoNAS-Sync-Setup.exe..."
[ -f "$WIN_DRV_EXE" ] || { echo "ERROR: falta $WIN_DRV_EXE"; exit 1; }
echo "${WIN_DRV_SHA}  ${WIN_DRV_EXE}" | sha256sum -c -
cp -f "$WIN_DRV_EXE" "$PAYLOAD_AMD64/JecoNAS-Sync-Setup.exe"
chmod 644 "$PAYLOAD_AMD64/JecoNAS-Sync-Setup.exe"

echo "[amd64-payload] Verificando JecoNAS-RustDesk-Setup.exe..."
[ -f "$WIN_RD_EXE" ] || { echo "ERROR: falta $WIN_RD_EXE"; exit 1; }
echo "${WIN_RD_SHA}  ${WIN_RD_EXE}" | sha256sum -c -
cp -f "$WIN_RD_EXE" "$PAYLOAD_AMD64/JecoNAS-RustDesk-Setup.exe"
chmod 644 "$PAYLOAD_AMD64/JecoNAS-RustDesk-Setup.exe"

echo "[amd64-payload] Copiando asistente TUI de discos y templates debconf..."
cp -f "$TOP/scripts/amd64-disk-wizard.sh" "$PAYLOAD_AMD64/amd64-disk-wizard.sh"
chmod 755 "$PAYLOAD_AMD64/amd64-disk-wizard.sh"
cp -f "$TOP/scripts/amd64-wizard.templates" "$PAYLOAD_AMD64/amd64-wizard.templates"
chmod 644 "$PAYLOAD_AMD64/amd64-wizard.templates"
printf '%s\n' "${JN_VERSION}" > "$PAYLOAD_AMD64/VERSION"
chmod 644 "$PAYLOAD_AMD64/VERSION"

echo "[amd64-payload] Generando install-jeconas-target.sh..."
cat > "$PAYLOAD_AMD64/install-jeconas-target.sh" <<TARGET_EOF
#!/bin/bash
# Configura JecoNAS ${JN_VERSION} dentro del sistema Debian 13 amd64 instalado (/target)
set -euo pipefail
export DEBIAN_FRONTEND=noninteractive

SCRIPT_DIR="\$(cd "\$(dirname "\${BASH_SOURCE[0]}")" && pwd)"
JN_VERSION="${JN_VERSION}"
JN_HOSTNAME="${JN_HOSTNAME}"

echo "=== [JecoNAS \${JN_VERSION}] Instalando binarios ==="
install -m 0755 "\$SCRIPT_DIR/jeconas-panel" /usr/local/bin/jeconas-panel
mkdir -p /usr/share/jeconas
install -m 0644 "\$SCRIPT_DIR/JecoNAS-Sync-Setup.exe" /usr/share/jeconas/JecoNAS-Sync-Setup.exe
printf '%s\n' "${WIN_SYNC_VERSION}" > /usr/share/jeconas/JecoNAS-Sync-Setup.version
chmod 0644 /usr/share/jeconas/JecoNAS-Sync-Setup.version
install -m 0644 "\$SCRIPT_DIR/JecoNAS-RustDesk-Setup.exe" /usr/share/jeconas/JecoNAS-RustDesk-Setup.exe

echo "=== [JecoNAS \${JN_VERSION}] Configurando APT (sin CD-ROM) ==="
rm -f /etc/apt/sources.list
cat > /etc/apt/sources.list.d/debian.sources <<'APTEOF'
Types: deb
URIs: https://deb.debian.org/debian
Suites: trixie trixie-updates
Components: main contrib non-free-firmware
Signed-By: /usr/share/keyrings/debian-archive-keyring.gpg

Types: deb
URIs: https://security.debian.org/debian-security
Suites: trixie-security
Components: main contrib non-free-firmware
Signed-By: /usr/share/keyrings/debian-archive-keyring.gpg
APTEOF

echo "=== [JecoNAS \${JN_VERSION}] Migrando red a systemd-networkd + systemd-resolved ==="
cat > /etc/network/interfaces <<'IFEOF'
# JecoNAS gestiona las interfaces Ethernet con systemd-networkd
source /etc/network/interfaces.d/*

auto lo
iface lo inet loopback
IFEOF
systemctl disable networking.service >/dev/null 2>&1 || true

mkdir -p /etc/systemd/network /etc/systemd/resolved.conf.d
cat > /etc/systemd/network/90-ether-dhcp.network <<'NETEOF'
[Match]
Type=ether

[Link]
RequiredForOnline=no

[Network]
DHCP=ipv4
IPv6AcceptRA=no
LinkLocalAddressing=no
NETEOF

cat > /etc/systemd/resolved.conf.d/99-jeconas.conf <<'RESEOF'
[Resolve]
FallbackDNS=1.1.1.1 8.8.8.8
RESEOF

systemctl enable systemd-networkd.service systemd-networkd.socket systemd-resolved.service
systemctl disable systemd-networkd-wait-online.service >/dev/null 2>&1 || true
systemctl mask systemd-networkd-wait-online.service >/dev/null 2>&1 || true
ln -sf /run/systemd/resolve/stub-resolv.conf /etc/resolv.conf

echo "=== [JecoNAS \${JN_VERSION}] Instalando servicios systemd JecoNAS ==="
cat > /lib/systemd/system/jeconas-panel.service <<'SVCEOF'
[Unit]
Description=JecoNAS Web Control Panel (x86-64)
After=local-fs.target
Wants=systemd-networkd.service systemd-resolved.service

[Service]
Type=simple
ExecStart=/usr/local/bin/jeconas-panel -listen :80 -tls :443 -data /etc/jeconas
Restart=always
RestartSec=3s
LimitNOFILE=65536

[Install]
WantedBy=multi-user.target
SVCEOF

mkdir -p /usr/local/sbin
cat > /usr/local/sbin/jeconas-router.sh <<'RTEOF'
#!/bin/sh
set -e
if [ -f /etc/jeconas/router.nft ]; then
    modprobe nf_tables 2>/dev/null || true
    modprobe nft_ct 2>/dev/null || true
    modprobe nft_nat 2>/dev/null || true
    modprobe nft_masq 2>/dev/null || true
    modprobe nft_chain_nat 2>/dev/null || true
    sysctl -w net.ipv4.ip_forward=1 >/dev/null 2>&1 || true
    nft -f /etc/jeconas/router.nft
fi
RTEOF
chmod 0755 /usr/local/sbin/jeconas-router.sh

cat > /lib/systemd/system/jeconas-router.service <<'RTSVCEOF'
[Unit]
Description=JecoNAS Router NAT & Firewall
DefaultDependencies=no
ConditionPathExists=/etc/jeconas/router.nft
After=local-fs.target systemd-modules-load.service systemd-sysctl.service
Before=network-pre.target systemd-networkd.service jeconas-pppoe.service

[Service]
Type=oneshot
RemainAfterExit=yes
ExecStart=/usr/local/sbin/jeconas-router.sh
ExecStop=/bin/sh -c 'nft delete table inet jeconas_router 2>/dev/null || true'

[Install]
WantedBy=sysinit.target
RTSVCEOF

cat > /usr/local/sbin/jeconas-mount-btrfs.sh <<'MTEOF'
#!/bin/sh
export PATH=/sbin:/usr/sbin:/bin:/usr/bin
[ -r /etc/fstab ] || exit 0
ENTRIES=\$(awk '!/^[[:space:]]*#/ && \$3=="btrfs" && \$2 ~ /^\// {print \$1 "|" \$2}' /etc/fstab)
[ -n "\$ENTRIES" ] || exit 0

RO_VOLUMES=0
[ -f /run/jeconas-ro-volumes ] && RO_VOLUMES=1
if [ -f /.boot_readonly ]; then
    RO_VOLUMES=1
    rm -f /.boot_readonly 2>/dev/null || true
fi
grep -qw 'jeconas.ro_volumes=1' /proc/cmdline 2>/dev/null && RO_VOLUMES=1
[ "\$RO_VOLUMES" -eq 1 ] && logger -t jeconas-mount-btrfs "Modo Read-Only activo: montando volumenes Btrfs en solo lectura" 2>/dev/null || true

attempt=1
while [ "\$attempt" -le 15 ]; do
    mdadm --assemble --scan --config=partitions >/dev/null 2>&1 || true
    mdadm --assemble --scan >/dev/null 2>&1 || true
    udevadm settle --timeout=10 >/dev/null 2>&1 || true
    btrfs device scan >/dev/null 2>&1 || true
    pending=0
    for ent in \$ENTRIES; do
        spec=\${ent%%|*}
        mp=\${ent#*|}
        [ -n "\$mp" ] || continue
        mkdir -p "\$mp" 2>/dev/null || true
        if ! mountpoint -q "\$mp" 2>/dev/null; then
            if [ "\$RO_VOLUMES" -eq 1 ]; then
                mount -o ro "\$mp" >/dev/null 2>&1 || true
                if ! mountpoint -q "\$mp" 2>/dev/null; then
                    case "\$spec" in
                        UUID=*)
                            dev=\$(blkid -t "\$spec" -o device 2>/dev/null | head -n 1 || true)
                            [ -n "\$dev" ] && mount -t btrfs -o ro,degraded,noatime,nosuid,nodev "\$dev" "\$mp" >/dev/null 2>&1 || true
                            ;;
                    esac
                fi
            else
                mount "\$mp" >/dev/null 2>&1 || true
                if ! mountpoint -q "\$mp" 2>/dev/null; then
                    case "\$spec" in
                        UUID=*)
                            dev=\$(blkid -t "\$spec" -o device 2>/dev/null | head -n 1 || true)
                            [ -n "\$dev" ] && mount -t btrfs -o defaults,noatime,nosuid,nodev "\$dev" "\$mp" >/dev/null 2>&1 || true
                            ;;
                    esac
                fi
            fi
        fi
        mountpoint -q "\$mp" 2>/dev/null || pending=\$((pending + 1))
    done
    if [ "\$pending" -eq 0 ]; then
        logger -t jeconas-mount-btrfs "Volumenes Btrfs montados (intento \$attempt)" 2>/dev/null || true
        exit 0
    fi
    sleep 2
    attempt=\$((attempt + 1))
done
logger -t jeconas-mount-btrfs "Aviso: \$pending volumen(es) Btrfs siguieron sin montar tras 15 intentos" 2>/dev/null || true
MTEOF
chmod 0755 /usr/local/sbin/jeconas-mount-btrfs.sh

cat > /lib/systemd/system/jeconas-mount-btrfs.service <<'MTSVCEOF'
[Unit]
Description=JecoNAS Multi-Device Btrfs Automount
After=local-fs.target systemd-udev-trigger.service
Before=smbd.service nfs-server.service vsftpd.service rsync.service jeconas-panel.service

[Service]
Type=oneshot
ExecStart=/usr/local/sbin/jeconas-mount-btrfs.sh
RemainAfterExit=yes
TimeoutStartSec=90

[Install]
WantedBy=multi-user.target
MTSVCEOF

cat > /lib/systemd/system/jeconas-pppoe.service <<'PPPEOF'
[Unit]
Description=JecoNAS PPPoE Client (pppd)
After=systemd-networkd.service network-online.target
Wants=systemd-networkd.service

[Service]
Type=simple
ExecStartPre=-/sbin/modprobe pppoe
ExecStartPre=-/sbin/modprobe 8021q
ExecStart=/usr/sbin/pppd call jeconas-pppoe nodetach
Restart=always
RestartSec=5s

[Install]
WantedBy=multi-user.target
PPPEOF

cat > /usr/local/sbin/jeconas-update-issue <<'ISSEOF'
#!/bin/sh
i=0
IPS=""
while [ "\$i" -lt 3 ]; do
    IPS=\$(ip -4 -o addr show scope global 2>/dev/null | awk '{print \$2 ": " \$4}' | cut -d/ -f1 | tr '\n' ' ')
    [ -n "\$IPS" ] && break
    sleep 1
    i=\$((i + 1))
done
PRIMARY_IP=\$(ip -4 -o addr show scope global 2>/dev/null | awk '{print \$4}' | cut -d/ -f1 | head -n 1)
[ -z "\$PRIMARY_IP" ] && PRIMARY_IP="<sin IP - revisa cable Ethernet>"
[ -z "\$IPS" ] && IPS="Sin IP asignada"
HW_MODEL=\$(cat /sys/class/dmi/id/product_name 2>/dev/null | tr -d '\r\n' || true)
[ -z "\$HW_MODEL" ] && HW_MODEL="PC x86-64"
HN=\$(hostname 2>/dev/null || echo "jeconas")
RAID_INFO=\$(awk '/^md[0-9]+ /{st=\$0; getline; match(\$0, /\[[0-9]+\/[0-9]+\] \[[U_]+\]/); hp=substr(\$0, RSTART, RLENGTH); print st " " hp}' /proc/mdstat 2>/dev/null | head -n 3 | sed '2,\$s/^/               /')
[ -z "\$RAID_INFO" ] && RAID_INFO="Sin arrays mdadm activos"
ESP_INFO=""
if [ -f /etc/jeconas/esp-mirror.conf ] && [ -x /usr/local/sbin/jeconas-sync-esp ]; then
    if /usr/local/sbin/jeconas-sync-esp --check >/dev/null 2>&1; then
        ESP_INFO="ESP dual  : Sincronizada"
    else
        ESP_INFO="ESP dual  : AVISO — desincronizada (ejecuta jeconas-sync-esp)"
    fi
fi
VOL_INFO=\$(df -h -x tmpfs -x devtmpfs -x efivarfs -x squashfs 2>/dev/null | awk 'NR>1 && (\$6=="/" || \$6 ~ /^\/data|^\/mnt\//){printf "%s (%s/%s)  ", \$6, \$3, \$2}')
[ -z "\$VOL_INFO" ] && VOL_INFO="/ (ok)"
{
    printf '\n'
    printf '  ============================================================\n'
    printf '   JecoNAS OS %s+amd64 — %s (%s)\n' "${JN_VERSION}" "\$HN" "\$HW_MODEL"
    printf '  ============================================================\n'
    printf '   Panel Web : https://%s\n' "\$PRIMARY_IP"
    printf '   Red (IP)  : %s\n' "\$IPS"
    printf '   Volumenes : %s\n' "\$VOL_INFO"
    printf '   RAID      : %s\n' "\$RAID_INFO"
    [ -n "\$ESP_INFO" ] && printf '   %s\n' "\$ESP_INFO"
    printf "   SSH       : desactivado hasta habilitar en Panel ('admin')\n"
    printf '  ============================================================\n\n'
} > /etc/issue
if command -v agetty >/dev/null 2>&1; then
    agetty --reload >/dev/null 2>&1 || true
fi
ISSEOF
chmod 0755 /usr/local/sbin/jeconas-update-issue

mkdir -p /etc/network/if-up.d
cat > /etc/network/if-up.d/jeconas-issue <<'IFUPEOF'
#!/bin/sh
[ -x /usr/local/sbin/jeconas-update-issue ] && /usr/local/sbin/jeconas-update-issue >/dev/null 2>&1 &
IFUPEOF
chmod 0755 /etc/network/if-up.d/jeconas-issue

cat > /usr/local/sbin/jeconas-sync-esp <<'ESPEOF'
#!/bin/sh
set -eu
CONF="/etc/jeconas/esp-mirror.conf"
[ -f "\$CONF" ] || { echo "No hay ESP secundaria configurada"; exit 0; }
[ -d /sys/firmware/efi ] || { echo "Sistema BIOS Legacy (sin UEFI)"; exit 0; }
mountpoint -q /boot/efi 2>/dev/null || { echo "/boot/efi no montado"; exit 1; }
mkdir -p /run/lock /run/jeconas
exec 9>/run/lock/jeconas-sync-esp.lock
if command -v flock >/dev/null 2>&1; then
    flock -w 30 9 || { echo "Otro proceso jeconas-sync-esp sigue en ejecucion"; exit 1; }
fi
ESP_LIST=\$(grep -vE '^[[:space:]]*(#|\$)' "\$CONF" 2>/dev/null | tr '\n' ' ' || true)
[ -n "\$ESP_LIST" ] || { echo "No hay ESP secundaria listada"; exit 0; }
CHECK_ONLY=0
[ "\${1:-}" = "--check" ] && CHECK_ONLY=1

MP=""
cleanup() {
    if [ -n "\$MP" ]; then
        umount "\$MP" 2>/dev/null || true
        rmdir "\$MP" 2>/dev/null || true
    fi
}
trap cleanup EXIT INT TERM

esp_manifest_hash() {
    base="\$1"
    (
        for rel in EFI/debian/grubx64.efi EFI/debian/shimx64.efi EFI/debian/grub.cfg EFI/BOOT/BOOTX64.EFI; do
            if [ -f "\$base/\$rel" ]; then
                sha256sum "\$base/\$rel" | awk -v r="\$rel" '{print \$1 " " r}'
            fi
        done
    ) | sort | sha256sum | awk '{print \$1}'
}

resolve_esp_entry() {
    entry="\$1"
    case "\$entry" in
        PARTUUID=*)
            pu=\$(printf '%s' "\${entry#PARTUUID=}" | tr 'A-Z' 'a-z')
            [ -n "\$pu" ] || return 1
            if [ -e "/dev/disk/by-partuuid/\$pu" ]; then
                readlink -f "/dev/disk/by-partuuid/\$pu"
                return 0
            fi
            found=\$(blkid -o device -t "PARTUUID=\$pu" 2>/dev/null | head -n 1 || true)
            if [ -n "\$found" ] && [ -b "\$found" ]; then
                readlink -f "\$found"
                return 0
            fi
            if command -v sgdisk >/dev/null 2>&1; then
                for b in /sys/block/*; do
                    bn="\${b##*/}"
                    case "\$bn" in loop*|ram*|sr*|fd*|md*|dm-*|zram*) continue ;; esac
                    case "\$bn" in nvme*|mmcblk*) p1="/dev/\${bn}p1" ;; *) p1="/dev/\${bn}1" ;; esac
                    [ -b "\$p1" ] || continue
                    gu=\$(sgdisk -i 1 "/dev/\$bn" 2>/dev/null | awk -F': ' '/Partition unique GUID/{print tolower(\$2); exit}' | tr -d ' \r\n' || true)
                    if [ "\$gu" = "\$pu" ]; then
                        readlink -f "\$p1"
                        return 0
                    fi
                done
            fi
            return 1
            ;;
        /dev/*)
            [ -b "\$entry" ] || return 1
            readlink -f "\$entry"
            return 0
            ;;
        *)
            return 1
            ;;
    esac
}

if [ "\$CHECK_ONLY" -eq 0 ] && [ ! -f /boot/efi/EFI/BOOT/BOOTX64.EFI ]; then
    mkdir -p /boot/efi/EFI/BOOT
    if [ -f /boot/efi/EFI/debian/shimx64.efi ]; then
        cp -f /boot/efi/EFI/debian/shimx64.efi /boot/efi/EFI/BOOT/BOOTX64.EFI || true
    elif [ -f /boot/efi/EFI/debian/grubx64.efi ]; then
        cp -f /boot/efi/EFI/debian/grubx64.efi /boot/efi/EFI/BOOT/BOOTX64.EFI || true
    fi
fi

RET=0
SRC_DEV=\$(findmnt -n -o SOURCE /boot/efi 2>/dev/null || true)
SRC_REAL=\$(readlink -f "\$SRC_DEV" 2>/dev/null || echo "\$SRC_DEV")
SRC_SUM=\$(esp_manifest_hash /boot/efi)
if [ -z "\$SRC_SUM" ] || [ ! -f /boot/efi/EFI/debian/grubx64.efi ]; then
    echo "No se encontro cargador EFI principal en /boot/efi"
    exit 1
fi
for entry in \$ESP_LIST; do
    dev=\$(resolve_esp_entry "\$entry" || true)
    if [ -z "\$dev" ] || [ ! -b "\$dev" ]; then
        echo "ESP secundaria ausente: \$entry"
        RET=1
        continue
    fi
    if [ -n "\$SRC_REAL" ] && [ "\$dev" = "\$SRC_REAL" ]; then
        continue
    fi
    MP=\$(mktemp -d /run/jeconas-esp-sync.XXXXXX)
    if [ "\$CHECK_ONLY" -eq 1 ]; then
        MOPTS="ro,nosuid,nodev,noexec"
    else
        MOPTS="nosuid,nodev,noexec"
    fi
    if mount -t vfat -o "\$MOPTS" "\$dev" "\$MP" 2>/dev/null; then
        if [ "\$CHECK_ONLY" -eq 1 ]; then
            DST_SUM=\$(esp_manifest_hash "\$MP")
            if [ ! -f "\$MP/EFI/debian/grubx64.efi" ] || [ "\$SRC_SUM" != "\$DST_SUM" ]; then
                echo "ESP \$entry (\$dev) desincronizada respecto a /boot/efi"
                RET=1
            fi
        else
            if ! cp -r --no-preserve=ownership,mode /boot/efi/. "\$MP/"; then
                echo "Error copiando ficheros EFI hacia \$entry (\$dev)"
                RET=1
            else
                sync
            fi
        fi
        umount "\$MP" 2>/dev/null || true
    else
        echo "No se pudo montar ESP secundaria: \$entry (\$dev)"
        RET=1
    fi
    rmdir "\$MP" 2>/dev/null || true
    MP=""
done
if [ "\$CHECK_ONLY" -eq 0 ] && [ "\$RET" -eq 0 ]; then
    date '+%Y-%m-%d %H:%M:%S' > /run/jeconas/esp-last-sync
    echo "ESP secundaria sincronizada correctamente"
fi
exit "\$RET"
ESPEOF
chmod 0755 /usr/local/sbin/jeconas-sync-esp

mkdir -p /etc/apt/apt.conf.d
cat > /etc/apt/apt.conf.d/99jeconas-sync-esp <<'APTSYNCEOF'
DPkg::Post-Invoke { "if [ -x /usr/local/sbin/jeconas-sync-esp ] && [ -f /etc/jeconas/esp-mirror.conf ]; then /usr/local/sbin/jeconas-sync-esp >/dev/null 2>&1 || true; fi"; };
APTSYNCEOF

cat > /lib/systemd/system/jeconas-issue.service <<'ISSSVCEOF'
[Unit]
Description=Update /etc/issue with JecoNAS IP
After=local-fs.target network.target
Before=getty@tty1.service

[Service]
Type=oneshot
ExecStart=/usr/local/sbin/jeconas-update-issue

[Install]
WantedBy=multi-user.target
ISSSVCEOF

mkdir -p /etc/systemd/system/getty@tty1.service.d
cat > /etc/systemd/system/getty@tty1.service.d/jeconas-banner.conf <<'BANEOF'
[Unit]
After=jeconas-issue.service systemd-user-sessions.service

[Service]
TTYVTDisallocate=yes
BANEOF

systemctl enable jeconas-panel.service jeconas-router.service jeconas-mount-btrfs.service jeconas-issue.service

echo "=== [JecoNAS \${JN_VERSION}] Usuarios, SSH y servicios opcionales ==="
for app_spec in "airdcpp:AirDC++ Web Client" "rustdesk:RustDesk Server" "transmission:Transmission BitTorrent"; do
    APP_USER="\${app_spec%%:*}"
    APP_DESC="\${app_spec#*:}"
    if ! id "\$APP_USER" >/dev/null 2>&1; then
        APP_ID=\$(awk -F: '{used[\$3]=1} END {for(i=950;i>=500;i--) if(!used[i]){print i; exit}}' /etc/passwd /etc/group)
        groupadd -g "\$APP_ID" "\$APP_USER"
        useradd -u "\$APP_ID" -g "\$APP_ID" -d /nonexistent -s /usr/sbin/nologin -c "\$APP_DESC" "\$APP_USER"
    fi
done

if ! id admin >/dev/null 2>&1; then
    groupadd -g 1000 admin 2>/dev/null || true
    useradd -u 1000 -g 1000 -m -s /bin/bash -c "JecoNAS Admin" admin
    echo "admin:password" | chpasswd
fi
usermod -aG sudo,users admin || true
passwd -l root >/dev/null 2>&1 || true

mkdir -p /etc/ssh/sshd_config.d /etc/systemd/system/ssh.service.d
cat > /etc/ssh/sshd_config.d/jeconas.conf <<'SSHEOF'
PermitRootLogin prohibit-password
PasswordAuthentication yes
SSHEOF
cat > /etc/systemd/system/ssh.service.d/jeconas-keys.conf <<'SSHKEYEOF'
[Service]
ExecStartPre=
ExecStartPre=/usr/bin/ssh-keygen -A
ExecStartPre=/usr/sbin/sshd -t
SSHKEYEOF

# Paridad de seguridad con RN104: SSH y servicios de comparticion permanecen
# deshabilitados por defecto tras la instalacion inicial hasta que el usuario
# complete el asistente y los active desde el panel web.
for svc in ssh smbd nmbd nfs-server nfs-blkmap rpcbind rpcbind.socket vsftpd rsync nut-server nut-monitor nut.target nut-driver.target nut-driver-enumerator.service nut-driver-enumerator.path apt-daily.timer apt-daily-upgrade.timer; do
    systemctl disable "\$svc" >/dev/null 2>&1 || true
done

if [ -d /etc/nut ]; then
    echo "MODE=none" > /etc/nut/nut.conf
    chmod 0750 /etc/nut 2>/dev/null || true
    chmod 640 /etc/nut/*.conf /etc/nut/upsd.users 2>/dev/null || true
    chown 0:nut /etc/nut /etc/nut/* 2>/dev/null || true
fi

if [ -f /etc/smartd.conf ]; then
    cat > /etc/smartd.conf <<'SMARTEOF'
# JecoNAS: no despertar discos en reposo (STANDBY) al comprobar SMART
DEVICESCAN -n standby,q
SMARTEOF
fi
if [ -d /etc/default ]; then
    cat > /etc/default/smartmontools <<'SMARTDEF'
# Intervalo de comprobacion smartd (3600 s = 1 h)
smartd_opts="--interval=3600"
SMARTDEF
fi

echo "=== [JecoNAS \${JN_VERSION}] Directorios, zram, sysctl, os-release y GRUB ==="
mkdir -p /etc/jeconas /etc/wireguard
chmod 0700 /etc/jeconas /etc/wireguard

cat > /etc/default/zramswap <<'ZRAMEOF'
ALGO=zstd
PERCENT=50
PRIORITY=100
ZRAMEOF
systemctl enable zramswap.service >/dev/null 2>&1 || true

cat > /etc/rsyncd.conf <<'RSYNCEOF'
uid = nobody
gid = nogroup
use chroot = yes
max connections = 10
pid file = /run/rsyncd.pid
hosts allow = 10.0.0.0/8 172.16.0.0/12 192.168.0.0/16 127.0.0.1
RSYNCEOF

cat > /etc/sysctl.d/90-jeconas.conf <<'SYSEOF'
vm.swappiness = 10
vm.vfs_cache_pressure = 50
net.core.default_qdisc = fq_codel
net.ipv4.ip_forward = 0
net.ipv6.conf.all.forwarding = 0
net.ipv4.conf.all.accept_redirects = 0
net.ipv4.conf.all.send_redirects = 0
SYSEOF

cat > /etc/os-release <<OSEOF
PRETTY_NAME="JecoNAS \${JN_VERSION}+amd64 (Debian 13 trixie)"
NAME="JecoNAS"
VERSION_ID="\${JN_VERSION}"
VERSION="\${JN_VERSION}+amd64"
ID=jeconas
ID_LIKE=debian
HOME_URL="https://github.com/Jecocha/JecoNAS"
OSEOF

cat > /etc/motd <<'MOTDEOF'
      _                 _   _    _    ____
     | | ___  ___ ___  | \\ | |  / \\  / ___|
  _  | |/ _ \\/ __/ _ \\ |  \\| | / _ \\ \\___ \\
 | |_| |  __/ (_| (_) || |\\  |/ ___ \\ ___) |
  \\___/ \\___|\\___\\___/ |_| \\_/_/   \\_\\____/
MOTDEOF
cat >> /etc/motd <<MOTDEOF
              JecoNAS \${JN_VERSION}+amd64 - x86-64
                   (amd64, Debian 13 trixie)

 Panel Web activo en: https://<IP-DEL-NAS>
 Acceso SSH: usuario admin (usa 'sudo -i' para root)
MOTDEOF

if [ -f /etc/default/grub ]; then
    sed -i 's/^GRUB_CMDLINE_LINUX_DEFAULT=.*/GRUB_CMDLINE_LINUX_DEFAULT="quiet nowatchdog"/' /etc/default/grub
    if grep -q '^GRUB_DISTRIBUTOR=' /etc/default/grub; then
        sed -i 's/^GRUB_DISTRIBUTOR=.*/GRUB_DISTRIBUTOR="JecoNAS"/' /etc/default/grub
    else
        echo 'GRUB_DISTRIBUTOR="JecoNAS"' >> /etc/default/grub
    fi
    update-grub || true
fi

if grep -q '^md[0-9]' /proc/mdstat 2>/dev/null; then
    mkdir -p /etc/mdadm
    {
        echo "# Generado por JecoNAS Installer"
        echo "HOMEHOST <ignore>"
        echo "MAILADDR root"
        mdadm --detail --scan
    } > /etc/mdadm/mdadm.conf
    update-initramfs -u || true
    if [ ! -d /sys/firmware/efi ] && command -v grub-install >/dev/null 2>&1; then
        RAID_PARENTS=""
        for sl in /sys/block/md*/slaves/*; do
            [ -e "\$sl" ] || continue
            sdev="/dev/\${sl##*/}"
            pk=\$(lsblk -ndo PKNAME "\$sdev" 2>/dev/null || true)
            [ -n "\$pk" ] && RAID_PARENTS="\$RAID_PARENTS /dev/\$pk"
        done
        for bd in \$(printf '%s\n' \$RAID_PARENTS | sort -u); do
            [ -b "\$bd" ] && grub-install "\$bd" || true
        done
    fi
fi

# Redundancia UEFI / BIOS y limpieza de particion placeholder en Modo 3 (rn104)
if [ -f "\$SCRIPT_DIR/jeconas-disk-choice.env" ]; then
    . "\$SCRIPT_DIR/jeconas-disk-choice.env"
fi
if [ "\${JECONAS_MODE:-}" = "rn104" ] && command -v sgdisk >/dev/null 2>&1; then
    for d in \${JECONAS_OS_DISKS:-}; do
        case "\$d" in
            sd[a-z]|sd[a-z][a-z]|vd[a-z]|hd[a-z]|nvme[0-9]*n[0-9]*|mmcblk[0-9]*) ;;
            *) echo "AVISO: disco omitido por nombre invalido en Modo 3: \$d"; continue ;;
        esac
        case "\$d" in nvme*|mmcblk*) p4="/dev/\${d}p4" ;; *) p4="/dev/\${d}4" ;; esac
        [ -b "\$p4" ] || continue
        if ! grep -q "^\$p4 " /proc/mounts /proc/swaps 2>/dev/null && \
           ! grep -qw "\${p4#/dev/}" /proc/mdstat 2>/dev/null && \
           [ -z "\$(findmnt -n -S "\$p4" 2>/dev/null || true)" ] && \
           [ -z "\$(blkid -s TYPE -o value "\$p4" 2>/dev/null || true)" ]; then
            if ! sgdisk -d 4 "/dev/\$d"; then
                echo "AVISO: no se pudo eliminar particion placeholder \$p4"
            fi
            partprobe "/dev/\$d" >/dev/null 2>&1 || true
        else
            echo "AVISO: \$p4 esta en uso o contiene sistema de archivos; se conserva intacta"
        fi
    done
fi
if [ -d /sys/firmware/efi ] && mountpoint -q /boot/efi 2>/dev/null; then
    ESP1=\$(findmnt -n -o SOURCE /boot/efi 2>/dev/null || true)
    ESP1_REAL=\$(readlink -f "\$ESP1" 2>/dev/null || echo "\$ESP1")
    if [ ! -f /boot/efi/EFI/BOOT/BOOTX64.EFI ]; then
        mkdir -p /boot/efi/EFI/BOOT
        if [ -f /boot/efi/EFI/debian/shimx64.efi ]; then
            cp -f /boot/efi/EFI/debian/shimx64.efi /boot/efi/EFI/BOOT/BOOTX64.EFI || true
        elif [ -f /boot/efi/EFI/debian/grubx64.efi ]; then
            cp -f /boot/efi/EFI/debian/grubx64.efi /boot/efi/EFI/BOOT/BOOTX64.EFI || true
        fi
    fi
    RAID_DISKS=""
    for sl in /sys/block/md*/slaves/*; do
        [ -e "\$sl" ] || continue
        sl_real=\$(readlink -f "\$sl" 2>/dev/null || true)
        pk=\$(basename "\$(dirname "\$sl_real")" 2>/dev/null || true)
        if [ -z "\$pk" ] || [ "\$pk" = "block" ] || [ "\$pk" = "devices" ]; then
            pk=\$(lsblk -ndo PKNAME "/dev/\${sl##*/}" 2>/dev/null || true)
        fi
        case "\$pk" in ""|md*|dm-*|loop*) continue ;; esac
        RAID_DISKS="\$RAID_DISKS \$pk"
    done
    RAID_DISKS=\$(printf '%s\n' \$RAID_DISKS | sort -u)
    : > /etc/jeconas/esp-mirror.conf
    for rd in \$RAID_DISKS; do
        case "\$rd" in nvme*|mmcblk*) p1="/dev/\${rd}p1" ;; *) p1="/dev/\${rd}1" ;; esac
        [ -b "\$p1" ] || continue
        p1_real=\$(readlink -f "\$p1" 2>/dev/null || echo "\$p1")
        [ "\$p1_real" != "\$ESP1_REAL" ] || continue
        SG_OUT=\$(sgdisk -i 1 "/dev/\$rd" 2>/dev/null || true)
        printf '%s\n' "\$SG_OUT" | grep -qi 'C12A7328-F81F-11D2-BA4B-00A0C93EC93B' || continue
        PUUID=\$(printf '%s\n' "\$SG_OUT" | awk -F': ' '/Partition unique GUID/{print tolower(\$2); exit}' | tr -d ' \r\n' || true)
        [ -n "\$PUUID" ] || continue
        if ! blkid -s TYPE -o value "\$p1" 2>/dev/null | grep -qi vfat; then
            mkfs.vfat -F32 -n EFI2 "\$p1" >/dev/null 2>&1 || true
        fi
        echo "PARTUUID=\$PUUID" >> /etc/jeconas/esp-mirror.conf
    done
    if [ -s /etc/jeconas/esp-mirror.conf ]; then
        /usr/local/sbin/jeconas-sync-esp || true
    else
        rm -f /etc/jeconas/esp-mirror.conf
    fi
fi

echo "=== [JecoNAS \${JN_VERSION}] Configuracion finalizada ==="
TARGET_EOF
chmod 755 "$PAYLOAD_AMD64/install-jeconas-target.sh"

echo "[amd64-payload] Generando preseeds..."
cat > "$PAYLOAD_AMD64/preseed-common.cfg" <<'EOF'
# JecoNAS - Preseed comun (Debian 13 trixie amd64)
d-i debian-installer/language string es
d-i debian-installer/country string ES
d-i debian-installer/locale string es_ES.UTF-8
d-i keyboard-configuration/xkb-keymap select es

d-i netcfg/choose_interface select auto
d-i netcfg/get_hostname string jeconas
d-i netcfg/get_domain string local
d-i netcfg/wireless_wep string

d-i mirror/country string manual
d-i mirror/http/hostname string deb.debian.org
d-i mirror/http/directory string /debian
d-i mirror/http/proxy string

d-i apt-setup/non-free-firmware boolean true
d-i apt-setup/contrib boolean true
d-i apt-setup/cdrom/set-first boolean false
d-i apt-setup/cdrom/set-next boolean false
d-i apt-setup/cdrom/set-failed boolean false
d-i apt-setup/services-select multiselect security, updates
d-i apt-setup/security_host string security.debian.org

d-i clock-setup/utc boolean true
d-i time/zone string Europe/Madrid
d-i clock-setup/ntp boolean true

d-i base-installer/install-recommends boolean false

d-i passwd/root-login boolean true
d-i passwd/root-password password password
d-i passwd/root-password-again password password
d-i passwd/make-user boolean false
d-i user-setup/allow-password-weak boolean true

tasksel tasksel/first multiselect
d-i pkgsel/include string ca-certificates openssh-server sudo systemd-resolved systemd-timesyncd less nano procps psmisc wireguard-tools mdadm btrfs-progs e2fsprogs dosfstools samba nfs-kernel-server vsftpd rsync smartmontools hdparm ethtool iperf3 htop mc tmux ncdu xz-utils nftables util-linux-extra nut-client nut-server ppp gdisk tzdata cpio file lsof zram-tools pciutils dmidecode curl efibootmgr firmware-linux-free firmware-realtek firmware-bnx2 firmware-misc-nonfree
iperf3 iperf3/start_daemon boolean false
d-i pkgsel/upgrade select safe-upgrade
popularity-contest popularity-contest/participate boolean false

d-i grub-installer/only_debian boolean true
d-i grub-installer/with_other_os boolean false
d-i finish-install/reboot_in_progress note

d-i preseed/late_command string \
    mkdir -p /target/tmp/jeconas-payload; \
    cp -a /cdrom/jeconas/* /target/tmp/jeconas-payload/; \
    [ -f /tmp/jeconas-disk-choice.env ] && cp -f /tmp/jeconas-disk-choice.env /target/tmp/jeconas-payload/jeconas-disk-choice.env || true; \
    chmod +x /target/tmp/jeconas-payload/install-jeconas-target.sh; \
    in-target /tmp/jeconas-payload/install-jeconas-target.sh; \
    rm -rf /target/tmp/jeconas-payload
EOF

cat > "$PAYLOAD_AMD64/preseed-wizard.cfg" <<'EOF'
# JecoNAS - Instalacion con asistente TUI nativo de discos (UEFI + BIOS Legacy)
d-i preseed/include string preseed-common.cfg
d-i partman/early_command string /bin/sh /cdrom/jeconas/amd64-disk-wizard.sh
EOF

cat > "$PAYLOAD_AMD64/preseed-interactive.cfg" <<'EOF'
# JecoNAS - Instalacion interactiva (elegir discos/RAID manualmente)
d-i preseed/include string preseed-common.cfg
d-i grub-installer/bootdev string default
EOF

cat > "$PAYLOAD_AMD64/preseed-raid1.cfg" <<'EOF'
# JecoNAS - Instalacion automatica RAID 1 (redirigido al asistente fail-closed por seguridad)
d-i preseed/include string preseed-wizard.cfg
EOF

cat > "$PAYLOAD_AMD64/preseed-single.cfg" <<'EOF'
# JecoNAS - Instalacion automatica 1 disco (redirigido al asistente fail-closed por seguridad)
d-i preseed/include string preseed-wizard.cfg
EOF

# Validar scripts generados en el payload
bash -n "$PAYLOAD_AMD64/install-jeconas-target.sh"
sh -n "$PAYLOAD_AMD64/amd64-disk-wizard.sh"

echo "[amd64-payload] OK"
