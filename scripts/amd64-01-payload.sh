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
URIs: http://security.debian.org/debian-security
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
while [ "\$i" -lt 10 ]; do
    IPS=\$(ip -4 -o addr show scope global 2>/dev/null | awk '{print \$4}' | cut -d/ -f1 | tr '\n' ' ')
    [ -n "\$IPS" ] && break
    sleep 1
    i=\$((i + 1))
done
[ -z "\$IPS" ] && IPS="<sin IP - revisa cable Ethernet>"
PRIMARY_IP=\$(echo "\$IPS" | awk '{print \$1}')
cat > /etc/issue <<ISSUE

  JecoNAS ${JN_VERSION}+amd64 (Debian 13 trixie)
  Panel Web : https://\$PRIMARY_IP
  IPs       : \$IPS
  SSH       : usuario 'admin' (usa 'sudo -i' para root)

ISSUE
ISSEOF
chmod 0755 /usr/local/sbin/jeconas-update-issue

cat > /lib/systemd/system/jeconas-issue.service <<'ISSSVCEOF'
[Unit]
Description=Update /etc/issue with JecoNAS IP
After=systemd-networkd.service network-online.target
Wants=systemd-networkd.service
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
After=jeconas-issue.service jeconas-panel.service systemd-user-sessions.service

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

# Redundancia UEFI en RAID 1: solo copiar a particiones GPT ESP (c12a7328-...) en discos miembro de RAID
if [ -d /sys/firmware/efi ] && mountpoint -q /boot/efi 2>/dev/null; then
    ESP1=\$(findmnt -n -o SOURCE /boot/efi 2>/dev/null || true)
    RAID_DISKS=""
    for sl in /sys/block/md*/slaves/*; do
        [ -e "\$sl" ] || continue
        pk=\$(lsblk -ndo PKNAME "/dev/\${sl##*/}" 2>/dev/null || true)
        [ -n "\$pk" ] && RAID_DISKS="\$RAID_DISKS \$pk"
    done
    RAID_DISKS=\$(printf '%s\n' \$RAID_DISKS | sort -u)
    for ESP_C in \$(blkid -t PARTTYPE=c12a7328-f81f-11d2-ba4b-00a0c93ec93b -o device 2>/dev/null || true); do
        [ -n "\$ESP_C" ] && [ -b "\$ESP_C" ] && [ "\$ESP_C" != "\$ESP1" ] || continue
        epk=\$(lsblk -ndo PKNAME "\$ESP_C" 2>/dev/null || true)
        in_raid=0
        for rd in \$RAID_DISKS; do
            [ "\$epk" = "\$rd" ] && in_raid=1 && break
        done
        [ "\$in_raid" -eq 1 ] || continue
        mkdir -p /tmp/jeconas-esp2
        if mount "\$ESP_C" /tmp/jeconas-esp2 2>/dev/null; then
            cp -a /boot/efi/. /tmp/jeconas-esp2/ 2>/dev/null || true
            umount /tmp/jeconas-esp2 2>/dev/null || true
        fi
        rmdir /tmp/jeconas-esp2 2>/dev/null || true
    done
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
d-i pkgsel/include string ca-certificates openssh-server sudo systemd-resolved systemd-timesyncd less nano procps psmisc wireguard-tools mdadm btrfs-progs e2fsprogs dosfstools samba nfs-kernel-server vsftpd rsync smartmontools hdparm ethtool iperf3 htop mc tmux ncdu xz-utils nftables util-linux-extra nut-client nut-server ppp gdisk tzdata cpio file lsof zram-tools pciutils dmidecode curl firmware-linux-free firmware-realtek firmware-bnx2 firmware-misc-nonfree
d-i pkgsel/upgrade select safe-upgrade
popularity-contest popularity-contest/participate boolean false

d-i grub-installer/only_debian boolean true
d-i grub-installer/with_other_os boolean false
d-i finish-install/reboot_in_progress note

d-i preseed/late_command string \
    mkdir -p /target/tmp/jeconas-payload; \
    cp -a /cdrom/jeconas/* /target/tmp/jeconas-payload/; \
    chmod +x /target/tmp/jeconas-payload/install-jeconas-target.sh; \
    in-target /tmp/jeconas-payload/install-jeconas-target.sh; \
    rm -rf /target/tmp/jeconas-payload
EOF

cat > "$PAYLOAD_AMD64/preseed-interactive.cfg" <<'EOF'
# JecoNAS - Instalacion interactiva (elegir discos/RAID manualmente)
d-i preseed/include string preseed-common.cfg
d-i grub-installer/bootdev string default
EOF

cat > "$PAYLOAD_AMD64/preseed-raid1.cfg" <<'EOF'
# JecoNAS - Instalacion automatica RAID 1 espejo (2 primeros discos fijos -> 16G / ext4 + resto /data btrfs)
d-i preseed/include string preseed-common.cfg

d-i partman/early_command string \
  INST_DISKS=""; \
  BOOT_SRC=$(grep -E ' (/cdrom|/hd-media) ' /proc/mounts 2>/dev/null | awk '{print $1}'); \
  for b in /sys/block/*; do \
    dn=${b##*/}; \
    case "$dn" in loop*|ram*|sr*|fd*|dm-*|md*|zram*) continue;; esac; \
    [ -d "$b/device" ] || continue; \
    [ "$(cat "$b/removable" 2>/dev/null || echo 1)" = "0" ] || continue; \
    skip=0; \
    for bs in $BOOT_SRC; do case "$bs" in /dev/${dn}*) skip=1;; esac; done; \
    [ "$skip" -eq 1 ] && continue; \
    INST_DISKS="$INST_DISKS $dn"; \
  done; \
  set -- $INST_DISKS; \
  if [ "$#" -lt 2 ]; then echo "ERROR: Auto RAID 1 requiere al menos 2 discos fijos no extraibles (encontrados: $#)" >&2; exit 1; fi; \
  D1="$1"; D2="$2"; \
  case "$D1" in nvme*|mmcblk*) P1="${D1}p";; *) P1="${D1}";; esac; \
  case "$D2" in nvme*|mmcblk*) P2="${D2}p";; *) P2="${D2}";; esac; \
  debconf-set partman-auto/disk "/dev/$D1 /dev/$D2"; \
  debconf-set partman-auto-raid/recipe "1 2 0 ext4 / /dev/${P1}1#/dev/${P2}1 . 1 2 0 btrfs /data /dev/${P1}2#/dev/${P2}2 ."; \
  debconf-set grub-installer/bootdev "/dev/$D1 /dev/$D2"

d-i partman-auto/disk string /dev/sda /dev/sdb
d-i partman-auto/method string raid
d-i partman-lvm/device_remove_lvm boolean true
d-i partman-md/device_remove_md boolean true
d-i partman-md/confirm boolean true
d-i partman-auto/purge_lvm_from_device boolean true
d-i partman-md/confirm_nooverwrite boolean true
d-i partman-md/confirm_nochanges boolean true
d-i partman-basicfilesystems/no_swap boolean false
d-i mdadm/boot_degraded boolean true

d-i partman-auto/expert_recipe string \
  jeconas-raid1 :: \
    16384 16384 16384 raid \
      $primary{ } method{ raid } \
    . \
    1024 10000 -1 raid \
      method{ raid } \
    . \
    512 512 512 free \
      $iflabel{ gpt } \
      $reusemethod{ } \
      method{ efi } format{ } \
    .

d-i partman-auto/choose_recipe select jeconas-raid1
d-i partman-auto-raid/recipe string \
  1 2 0 ext4 / \
    /dev/sda1#/dev/sdb1 \
  . \
  1 2 0 btrfs /data \
    /dev/sda2#/dev/sdb2 \
  .

d-i partman-partitioning/confirm_write_new_label boolean true
d-i partman/choose_partition select finish
d-i partman/confirm boolean true
d-i partman/confirm_nooverwrite boolean true

d-i grub-installer/bootdev string /dev/sda /dev/sdb
EOF

cat > "$PAYLOAD_AMD64/preseed-single.cfg" <<'EOF'
# JecoNAS - Instalacion automatica 1 disco (sda -> 16G / ext4 + resto /data btrfs)
d-i preseed/include string preseed-common.cfg

d-i partman-auto/disk string /dev/sda
d-i partman-auto/method string regular
d-i partman-lvm/device_remove_lvm boolean true
d-i partman-md/device_remove_md boolean true
d-i partman-basicfilesystems/no_swap boolean false

d-i partman-auto/expert_recipe string \
  jeconas-single :: \
    16384 16384 16384 ext4 \
      $primary{ } $bootable{ } \
      method{ format } format{ } \
      use_filesystem{ } filesystem{ ext4 } \
      mountpoint{ / } \
    . \
    512 512 512 free \
      $iflabel{ gpt } \
      $reusemethod{ } \
      method{ efi } format{ } \
    . \
    1024 10000 -1 btrfs \
      method{ format } format{ } \
      use_filesystem{ } filesystem{ btrfs } \
      mountpoint{ /data } \
    .

d-i partman-auto/choose_recipe select jeconas-single
d-i partman-partitioning/confirm_write_new_label boolean true
d-i partman/choose_partition select finish
d-i partman/confirm boolean true
d-i partman/confirm_nooverwrite boolean true

d-i grub-installer/bootdev string /dev/sda
EOF

echo "[amd64-payload] OK"
