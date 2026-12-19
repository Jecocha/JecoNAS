#!/bin/bash
# [3] Ensamblaje y personalizacion final del RootFS JecoNAS 7.0.0 (armhf)
set -euo pipefail
. "$(dirname "$0")/../config.env"

echo "=== [1/5] Extrayendo rootfs base limpio ==="
rm -rf "$ROOTFS"
mkdir -p "$ROOTFS" "$PAYLOAD"
tar --numeric-owner -xpf "$BUILD/rootfs-base.tar" -C "$ROOTFS"

echo "=== [2/5] Instalando Kernel Modules 6.18 LTS y Panel Web JecoNAS ==="
# Modulos del kernel (crear directorio primero para no renombrar 6.18.63-jeconas -> modules!)
mkdir -p "$ROOTFS/lib/modules"
cp -a "$BUILD/kmods/lib/modules/"* "$ROOTFS/lib/modules/"
KREL=$(cat "$KSRC_DIR/KREL")
[ -f "$ROOTFS/lib/modules/$KREL/modules.dep" ] || { echo "ERROR: falta /lib/modules/$KREL/modules.dep"; exit 1; }
echo "[rootfs] Modulos instalados y verificados para release: $KREL"

# Binario compilado en Go (estático para ARMv7)
cp -f "$TOP/panel/jeconas-panel-arm" "$ROOTFS/usr/local/bin/jeconas-panel"
chmod 755 "$ROOTFS/usr/local/bin/jeconas-panel"

# Instalador cliente Windows JecoNAS Sync (servido en streaming desde disco bajo /api/apps/drive/client/windows)
[ -f "$WIN_DRV_EXE" ] || { echo "ERROR: falta $WIN_DRV_EXE"; exit 1; }
echo "${WIN_DRV_SHA}  ${WIN_DRV_EXE}" | sha256sum -c -
mkdir -p "$ROOTFS/usr/share/jeconas"
cp -f "$WIN_DRV_EXE" "$ROOTFS/usr/share/jeconas/JecoNAS-Sync-Setup.exe"
chmod 644 "$ROOTFS/usr/share/jeconas/JecoNAS-Sync-Setup.exe"
printf '%s\n' "${WIN_SYNC_VERSION}" > "$ROOTFS/usr/share/jeconas/JecoNAS-Sync-Setup.version"
chmod 644 "$ROOTFS/usr/share/jeconas/JecoNAS-Sync-Setup.version"
echo "[rootfs] JecoNAS-Sync-Setup.exe v${WIN_SYNC_VERSION} incluido (SHA256 OK)"

# Auto-configurador Windows RustDesk (personalizado al vuelo con IP y clave publica al descargar)
[ -f "$WIN_RD_EXE" ] || { echo "ERROR: falta $WIN_RD_EXE"; exit 1; }
echo "${WIN_RD_SHA}  ${WIN_RD_EXE}" | sha256sum -c -
cp -f "$WIN_RD_EXE" "$ROOTFS/usr/share/jeconas/JecoNAS-RustDesk-Setup.exe"
chmod 644 "$ROOTFS/usr/share/jeconas/JecoNAS-RustDesk-Setup.exe"
echo "[rootfs] JecoNAS-RustDesk-Setup.exe incluido (SHA256 OK)"

# Servicio systemd para el panel web (arranca pronto tras local-fs.target sin bloquearse)
cat > "$ROOTFS/lib/systemd/system/jeconas-panel.service" <<'EOF'
[Unit]
Description=JecoNAS Web Control Panel (RN104)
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
EOF

mkdir -p "$ROOTFS/etc/systemd/system/multi-user.target.wants" "$ROOTFS/etc/systemd/system/sysinit.target.wants" "$ROOTFS/etc/systemd/system/sockets.target.wants"
ln -sf /lib/systemd/system/jeconas-panel.service "$ROOTFS/etc/systemd/system/multi-user.target.wants/jeconas-panel.service"

# Demonio ligero LCD de arranque temprano en systemd (cede el LCD en cuanto arranca jeconas-panel)
mkdir -p "$ROOTFS/usr/local/sbin"
cat > "$ROOTFS/usr/local/sbin/jeconas-boot-lcd.sh" <<'EOF'
#!/bin/sh
export LC_ALL=C
lcd_out() {
    [ -c /dev/lcd ] && printf '[L+%-16.16s
%-16.16s' "$1" "$2" >/dev/lcd 2>/dev/null || true
}
lcd_out "Arrancando SO..." "systemd activo"
i=0
while [ "$i" -lt 40 ]; do
    if systemctl is-active --quiet jeconas-panel.service 2>/dev/null; then
        exit 0
    fi
    ip4=$(ip -4 -o addr show scope global 2>/dev/null | awk '{print $4; exit}' | cut -d/ -f1)
    if [ -n "$ip4" ]; then
        lcd_out "Arrancando SO..." "IP $ip4"
    elif systemctl is-active --quiet systemd-networkd.service 2>/dev/null; then
        lcd_out "Arrancando SO..." "Esperando IP..."
    elif systemctl is-active --quiet systemd-udevd.service 2>/dev/null; then
        lcd_out "Arrancando SO..." "Configurando red"
    else
        lcd_out "Arrancando SO..." "Iniciando udev.."
    fi
    sleep 1.5 2>/dev/null || sleep 2
    i=$((i + 1))
done
EOF
chmod 755 "$ROOTFS/usr/local/sbin/jeconas-boot-lcd.sh"

cat > "$ROOTFS/lib/systemd/system/jeconas-boot-lcd.service" <<'EOF'
[Unit]
Description=JecoNAS Early Boot LCD Progress
DefaultDependencies=no
After=local-fs.target
Before=sysinit.target

[Service]
Type=simple
ExecStart=/usr/local/sbin/jeconas-boot-lcd.sh
TimeoutStartSec=5

[Install]
WantedBy=sysinit.target
EOF
ln -sf /lib/systemd/system/jeconas-boot-lcd.service "$ROOTFS/etc/systemd/system/sysinit.target.wants/jeconas-boot-lcd.service"

# Cortafuegos NAT temprano para Modo Router (carga /etc/jeconas/router.nft antes de levantar WAN/PPPoE)
cat > "$ROOTFS/usr/local/sbin/jeconas-router.sh" <<'EOF'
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
EOF
chmod 755 "$ROOTFS/usr/local/sbin/jeconas-router.sh"

cat > "$ROOTFS/lib/systemd/system/jeconas-router.service" <<'EOF'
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
EOF
ln -sf /lib/systemd/system/jeconas-router.service "$ROOTFS/etc/systemd/system/sysinit.target.wants/jeconas-router.service"

echo "=== [3/5] Configuracion de Red, Hostname, SSH y Usuarios ==="
# Hostname y hosts
echo "$JN_HOSTNAME" > "$ROOTFS/etc/hostname"
cat > "$ROOTFS/etc/hosts" <<EOF
127.0.0.1       localhost
127.0.1.1       $JN_HOSTNAME
::1             localhost ip6-localhost ip6-loopback
EOF

# Red automatica con systemd-networkd (mantener nombres kernel eth0/eth1 + DHCP de respaldo)
mkdir -p "$ROOTFS/etc/systemd/network"
cat > "$ROOTFS/etc/systemd/network/10-keep-eth.link" <<'EOF'
[Match]
OriginalName=*

[Link]
NamePolicy=kernel
EOF

cat > "$ROOTFS/etc/systemd/network/10-eth0.network" <<'EOF'
[Match]
Name=eth0

[Link]
RequiredForOnline=no

[Network]
DHCP=ipv4
IPv6AcceptRA=no
LinkLocalAddressing=no
EOF

cat > "$ROOTFS/etc/systemd/network/10-eth1.network" <<'EOF'
[Match]
Name=eth1

[Link]
RequiredForOnline=no

[Network]
DHCP=ipv4
IPv6AcceptRA=no
LinkLocalAddressing=no
EOF

cat > "$ROOTFS/etc/systemd/network/90-ether-dhcp.network" <<'EOF'
[Match]
Type=ether

[Link]
RequiredForOnline=no

[Network]
DHCP=ipv4
IPv6AcceptRA=no
LinkLocalAddressing=no
EOF

# Habilitar systemd-networkd, systemd-networkd.socket y systemd-resolved
ln -sf /lib/systemd/system/systemd-networkd.service "$ROOTFS/etc/systemd/system/multi-user.target.wants/systemd-networkd.service"
ln -sf /usr/lib/systemd/system/systemd-networkd.socket "$ROOTFS/etc/systemd/system/sockets.target.wants/systemd-networkd.socket" 2>/dev/null ||     ln -sf /lib/systemd/system/systemd-networkd.socket "$ROOTFS/etc/systemd/system/sockets.target.wants/systemd-networkd.socket"
ln -sf /lib/systemd/system/systemd-resolved.service "$ROOTFS/etc/systemd/system/multi-user.target.wants/systemd-resolved.service"
ln -sf /run/systemd/resolve/stub-resolv.conf "$ROOTFS/etc/resolv.conf"

# DNS de respaldo en systemd-resolved (solo actua si hay salida a Internet y el router no pasa DNS)
mkdir -p "$ROOTFS/etc/systemd/resolved.conf.d"
cat > "$ROOTFS/etc/systemd/resolved.conf.d/99-jeconas.conf" <<'EOF'
[Resolve]
FallbackDNS=1.1.1.1 8.8.8.8
EOF

# Activacion automatica de swap (prioriza zram0 256M prio 100 antes que md swap prio 10)
cat > "$ROOTFS/usr/local/sbin/jeconas-swap.sh" <<'EOF'
#!/bin/sh
# Prioriza zram0 (256M, prio 100) y añade RAID swap existente (md*, prio 10) como respaldo
if ! grep -q '^/dev/zram0[[:space:]]' /proc/swaps 2>/dev/null; then
    if modprobe zram 2>/dev/null && [ -w /sys/block/zram0/disksize ]; then
        echo 268435456 > /sys/block/zram0/disksize 2>/dev/null || true
        mkswap /dev/zram0 >/dev/null 2>&1 && swapon -p 100 /dev/zram0 2>/dev/null || true
    fi
fi
for dev in /dev/md*; do
    [ -b "$dev" ] || continue
    if ! grep -q "^${dev}[[:space:]]" /proc/swaps 2>/dev/null; then
        if blkid -o value -s TYPE "$dev" 2>/dev/null | grep -qx swap; then
            swapon -p 10 "$dev" 2>/dev/null || true
        fi
    fi
done
EOF
chmod 755 "$ROOTFS/usr/local/sbin/jeconas-swap.sh"
cat > "$ROOTFS/lib/systemd/system/jeconas-swap.service" <<'EOF'
[Unit]
Description=JecoNAS Auto Swap (MD swap / zram0)
After=local-fs.target

[Service]
Type=oneshot
ExecStart=/usr/local/sbin/jeconas-swap.sh
RemainAfterExit=yes

[Install]
WantedBy=multi-user.target
EOF
ln -sf /lib/systemd/system/jeconas-swap.service "$ROOTFS/etc/systemd/system/multi-user.target.wants/jeconas-swap.service"

# Automontaje garantizado de volumenes Btrfs multi-disco (espera a mdadm + udev + btrfs device scan antes de Samba)
cat > "$ROOTFS/usr/local/sbin/jeconas-mount-btrfs.sh" <<'EOF'
#!/bin/sh
export PATH=/sbin:/usr/sbin:/bin:/usr/bin
[ -r /etc/fstab ] || exit 0
ENTRIES=$(awk '!/^[[:space:]]*#/ && $3=="btrfs" && $2 ~ /^\// {print $1 "|" $2}' /etc/fstab)
[ -n "$ENTRIES" ] || exit 0

RO_VOLUMES=0
[ -f /run/jeconas-ro-volumes ] && RO_VOLUMES=1
[ "$RO_VOLUMES" -eq 1 ] && logger -t jeconas-mount-btrfs "Modo Volume Read-Only activo: montando volumenes Btrfs en solo lectura" 2>/dev/null || true

attempt=1
while [ "$attempt" -le 15 ]; do
    mdadm --assemble --scan --config=partitions >/dev/null 2>&1 || true
    mdadm --assemble --scan >/dev/null 2>&1 || true
    udevadm settle --timeout=10 >/dev/null 2>&1 || true
    btrfs device scan >/dev/null 2>&1 || true
    pending=0
    for ent in $ENTRIES; do
        spec=${ent%%|*}
        mp=${ent#*|}
        [ -n "$mp" ] || continue
        mkdir -p "$mp" 2>/dev/null || true
        if ! mountpoint -q "$mp" 2>/dev/null; then
            if [ "$RO_VOLUMES" -eq 1 ]; then
                mount -o ro "$mp" >/dev/null 2>&1 || true
                if ! mountpoint -q "$mp" 2>/dev/null; then
                    case "$spec" in
                        UUID=*)
                            dev=$(blkid -t "$spec" -o device 2>/dev/null | head -n 1 || true)
                            [ -n "$dev" ] && mount -t btrfs -o ro,degraded,noatime,nosuid,nodev "$dev" "$mp" >/dev/null 2>&1 || true
                            ;;
                    esac
                fi
            else
                mount "$mp" >/dev/null 2>&1 || true
                if ! mountpoint -q "$mp" 2>/dev/null; then
                    case "$spec" in
                        UUID=*)
                            dev=$(blkid -t "$spec" -o device 2>/dev/null | head -n 1 || true)
                            [ -n "$dev" ] && mount -t btrfs -o defaults,noatime,nosuid,nodev "$dev" "$mp" >/dev/null 2>&1 || true
                            ;;
                    esac
                fi
            fi
        fi
        mountpoint -q "$mp" 2>/dev/null || pending=$((pending + 1))
    done
    if [ "$pending" -eq 0 ]; then
        logger -t jeconas-mount-btrfs "Volumenes Btrfs montados (intento $attempt)" 2>/dev/null || true
        exit 0
    fi
    sleep 2
    attempt=$((attempt + 1))
done
logger -t jeconas-mount-btrfs "Aviso: $pending volumen(es) Btrfs siguieron sin montar tras 15 intentos" 2>/dev/null || true
EOF
chmod 755 "$ROOTFS/usr/local/sbin/jeconas-mount-btrfs.sh"
cat > "$ROOTFS/lib/systemd/system/jeconas-mount-btrfs.service" <<'EOF'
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
EOF
ln -sf /lib/systemd/system/jeconas-mount-btrfs.service "$ROOTFS/etc/systemd/system/multi-user.target.wants/jeconas-mount-btrfs.service"

# SSH: impedir login de root por contraseña y mantener desactivado en el primer arranque hasta cambiar clave
mkdir -p "$ROOTFS/etc/ssh/sshd_config.d" "$ROOTFS/etc/systemd/system/ssh.service.d"
cat > "$ROOTFS/etc/ssh/sshd_config.d/jeconas.conf" <<'EOF'
PermitRootLogin prohibit-password
PasswordAuthentication yes
EOF
cat > "$ROOTFS/etc/systemd/system/ssh.service.d/jeconas-keys.conf" <<'EOF'
[Service]
ExecStartPre=
ExecStartPre=/usr/bin/ssh-keygen -A
ExecStartPre=/usr/sbin/sshd -t
EOF
rm -f "$ROOTFS/etc/systemd/system/multi-user.target.wants/ssh.service" \
    "$ROOTFS/etc/systemd/system/multi-user.target.wants/nfs-server.service" \
    "$ROOTFS/etc/systemd/system/multi-user.target.wants/vsftpd.service"
# Limpiar machine-id y claves SSH heredadas del rootfs base para que cada unidad genere identidad unica en primer arranque
: > "$ROOTFS/etc/machine-id"
chmod 0644 "$ROOTFS/etc/machine-id"
rm -f "$ROOTFS/var/lib/dbus/machine-id" "$ROOTFS/etc/ssh/ssh_host_"*

# Proteger kernel 6.18-rn104, initrd y U-Boot del RN104 frente a apt upgrade
mkdir -p "$ROOTFS/etc/apt/preferences.d"
cat > "$ROOTFS/etc/apt/preferences.d/99-jeconas-no-kernel" <<'EOF'
# Proteger kernel 6.18-rn104, initrd y U-Boot del ReadyNAS RN104 frente a apt upgrade
Package: linux-image-* linux-headers-* linux-kbuild-* flash-kernel u-boot* initramfs-tools*
Pin: release *
Pin-Priority: -1
EOF
chmod 644 "$ROOTFS/etc/apt/preferences.d/99-jeconas-no-kernel"

# Adelgazamiento seguro para flash NAND del RN104 (aplicado ya antes de apt-get upgrade)
mkdir -p "$ROOTFS/etc/dpkg/dpkg.cfg.d"
rm -f "$ROOTFS/etc/dpkg/dpkg.cfg.d/90jeconas-nodoc"
cat > "$ROOTFS/etc/dpkg/dpkg.cfg.d/01-jeconas-nodoc" <<'NODOCEOF'
path-exclude=/usr/share/doc/*
path-include=/usr/share/doc/*/copyright
path-exclude=/usr/share/man/*
path-exclude=/usr/share/info/*
path-exclude=/usr/share/lintian/*
path-exclude=/usr/share/locale/*
path-include=/usr/share/locale/es*
path-include=/usr/share/locale/en*
path-include=/usr/share/locale/locale.alias
NODOCEOF

# Asegurar paquetes requeridos y parches de seguridad/estables Debian 13 en la imagen base
echo "[rootfs] Sincronizando paquetes y parches de seguridad Debian 13 ARM..."
cp -L /usr/bin/qemu-arm-static "$ROOTFS/usr/bin/qemu-arm-static"
cp -L /etc/resolv.conf "$ROOTFS/etc/resolv.conf.jn"
rm -f "$ROOTFS/etc/resolv.conf" && mv "$ROOTFS/etc/resolv.conf.jn" "$ROOTFS/etc/resolv.conf"
printf '#!/bin/sh\nexit 101\n' > "$ROOTFS/usr/sbin/policy-rc.d"; chmod 755 "$ROOTFS/usr/sbin/policy-rc.d"
chroot "$ROOTFS" /usr/bin/env DEBIAN_FRONTEND=noninteractive apt-get update -qq
if [ ! -x "$ROOTFS/usr/sbin/nft" ] || [ ! -x "$ROOTFS/usr/sbin/hwclock" ] || [ ! -x "$ROOTFS/usr/bin/upsc" ] || [ ! -x "$ROOTFS/usr/sbin/pppd" ] || { [ ! -x "$ROOTFS/usr/sbin/sgdisk" ] && [ ! -x "$ROOTFS/sbin/sgdisk" ]; }; then
    chroot "$ROOTFS" /usr/bin/env DEBIAN_FRONTEND=noninteractive apt-get install -y -qq --no-install-recommends nftables util-linux-extra nut-client nut-server ppp gdisk
fi
chroot "$ROOTFS" /usr/bin/env DEBIAN_FRONTEND=noninteractive apt-get upgrade -y -qq --no-install-recommends
chroot "$ROOTFS" apt-get clean
rm -rf "$ROOTFS/var/lib/apt/lists/"* "$ROOTFS/usr/sbin/policy-rc.d" "$ROOTFS/usr/bin/qemu-arm-static"
ln -sf /run/systemd/resolve/stub-resolv.conf "$ROOTFS/etc/resolv.conf"
# Evitar bloqueos de dpkg/apt-daily en segundo plano (JecoNAS gestiona las actualizaciones)
rm -f "$ROOTFS/etc/systemd/system/timers.target.wants/apt-daily.timer" \
      "$ROOTFS/etc/systemd/system/timers.target.wants/apt-daily-upgrade.timer"
# Evitar que journald y smartd escriban/despierten los discos SATA del RN104 constantemente
mkdir -p "$ROOTFS/etc/systemd/journald.conf.d"
cat > "$ROOTFS/etc/systemd/journald.conf.d/jeconas.conf" <<'JCFGEOF'
[Journal]
Storage=volatile
RuntimeMaxUse=16M
SyncIntervalSec=300
JCFGEOF

if [ -f "$ROOTFS/etc/smartd.conf" ]; then
    cat > "$ROOTFS/etc/smartd.conf" <<'SMARTEOF'
# JecoNAS: no despertar discos en reposo (STANDBY) al comprobar SMART
DEVICESCAN -n standby,q
SMARTEOF
fi
if [ -d "$ROOTFS/etc/default" ]; then
    cat > "$ROOTFS/etc/default/smartmontools" <<'SMARTDEF'
# Intervalo de comprobacion smartd (3600 s = 1 h)
smartd_opts="--interval=3600"
SMARTDEF
fi

# Mantener servicios de comparticion de red, SSH y SAI desactivados hasta que el administrador los active
for svc in ssh smbd nmbd samba-ad-dc nfs-server nfs-blkmap rpcbind rpcbind.socket vsftpd rsync nut-server nut-monitor nut.target nut-driver.target nut-driver-enumerator.service nut-driver-enumerator.path; do
    rm -f "$ROOTFS/etc/systemd/system/multi-user.target.wants/${svc}.service" \
          "$ROOTFS/etc/systemd/system/multi-user.target.wants/${svc}"
    chroot "$ROOTFS" systemctl disable "$svc" >/dev/null 2>&1 || true
done

# Servicio systemd para Cliente PPPoE (desactivado por defecto hasta habilitarlo en RED)
cat > "$ROOTFS/lib/systemd/system/jeconas-pppoe.service" <<'EOF'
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
EOF

# Apps modulares (.japp en volumen de datos, 0 bytes en NAND): pre-crear usuarios dedicados sin privilegios
for app_spec in "airdcpp:AirDC++ Web Client" "rustdesk:RustDesk Server" "transmission:Transmission BitTorrent"; do
    APP_USER="${app_spec%%:*}"
    APP_DESC="${app_spec#*:}"
    if ! grep -q "^${APP_USER}:" "$ROOTFS/etc/passwd"; then
        APP_ID=$(awk -F: '{used[$3]=1} END {for(i=950;i>=500;i--) if(!used[i]){print i; exit}}' "$ROOTFS/etc/passwd" "$ROOTFS/etc/group")
        [ -n "$APP_ID" ] || { echo "ERROR: sin UID/GID libre para ${APP_USER}"; exit 1; }
        echo "${APP_USER}:x:${APP_ID}:" >> "$ROOTFS/etc/group"
        [ -f "$ROOTFS/etc/gshadow" ] && echo "${APP_USER}:!::" >> "$ROOTFS/etc/gshadow"
        echo "${APP_USER}:x:${APP_ID}:${APP_ID}:${APP_DESC}:/nonexistent:/usr/sbin/nologin" >> "$ROOTFS/etc/passwd"
        echo "${APP_USER}:*:19800:0:99999:7:::" >> "$ROOTFS/etc/shadow"
        echo "[rootfs] Usuario ${APP_USER} creado con UID/GID=${APP_ID} (sin colisiones)"
    fi
done

# Dejar NUT en MODE=none con permisos root:nut (0640) y desactivado hasta habilitarlo en el panel
if [ -d "$ROOTFS/etc/nut" ]; then
    NUT_GID=$(awk -F: '$1=="nut"{print $3}' "$ROOTFS/etc/group")
    echo "MODE=none" > "$ROOTFS/etc/nut/nut.conf"
    chmod 0750 "$ROOTFS/etc/nut" 2>/dev/null || true
    chmod 640 "$ROOTFS/etc/nut/"*.conf "$ROOTFS/etc/nut/upsd.users" 2>/dev/null || true
    if [ -n "$NUT_GID" ]; then
        chown "0:${NUT_GID}" "$ROOTFS/etc/nut" "$ROOTFS/etc/nut/"* 2>/dev/null || true
    fi
    rm -f "$ROOTFS/etc/systemd/system/multi-user.target.wants/nut-server.service" \
          "$ROOTFS/etc/systemd/system/multi-user.target.wants/nut-monitor.service" \
          "$ROOTFS/etc/systemd/system/multi-user.target.wants/nut.target" \
          "$ROOTFS/etc/systemd/system/multi-user.target.wants/nut-driver.target" \
          "$ROOTFS/etc/systemd/system/multi-user.target.wants/nut-driver-enumerator.service" \
          "$ROOTFS/etc/systemd/system/multi-user.target.wants/nut-driver-enumerator.path"
fi

# Bloquear acceso por contraseña a root (usar admin + sudo) y configurar admin inicial en /etc/shadow
sed -i 's|^root:[^:]*:|root:!:|' "$ROOTFS/etc/shadow"
PW_HASH=$(openssl passwd -6 "password")

if ! grep -q "^admin:" "$ROOTFS/etc/passwd"; then
    echo "admin:x:1000:1000:JecoNAS Admin:/home/admin:/bin/bash" >> "$ROOTFS/etc/passwd"
    echo "admin:${PW_HASH}:19800:0:99999:7:::" >> "$ROOTFS/etc/shadow"
    echo "admin:x:1000:" >> "$ROOTFS/etc/group"
    [ -f "$ROOTFS/etc/gshadow" ] && echo "admin:!::" >> "$ROOTFS/etc/gshadow"
    mkdir -p "$ROOTFS/home/admin"
    chown -R 1000:1000 "$ROOTFS/home/admin"
fi

# Añadir admin a los grupos sudo y users (para escritura en carpetas compartidas 2775 root:users)
if ! grep -q "^sudo:" "$ROOTFS/etc/group"; then
    echo "sudo:x:27:" >> "$ROOTFS/etc/group"
fi
for grp in sudo users; do
    if grep -q "^${grp}:" "$ROOTFS/etc/group"; then
        awk -F: -v OFS=: -v g="$grp" '$1==g { if ($4=="") $4="admin"; else if (("," $4 ",") !~ /,admin,/) $4=$4 ",admin" } {print}' \
            "$ROOTFS/etc/group" > "$ROOTFS/etc/group.tmp" && mv "$ROOTFS/etc/group.tmp" "$ROOTFS/etc/group"
    fi
done

# Directorios de datos, consola serie UART y rsyncd inicial
mkdir -p "$ROOTFS/etc/jeconas" "$ROOTFS/etc/wireguard" "$ROOTFS/etc/systemd/system/getty.target.wants"
chmod 700 "$ROOTFS/etc/jeconas" "$ROOTFS/etc/wireguard"
rm -f "$ROOTFS/etc/systemd/system/getty.target.wants/getty@tty1.service"
ln -sf /lib/systemd/system/serial-getty@.service "$ROOTFS/etc/systemd/system/getty.target.wants/serial-getty@ttyS0.service"

cat > "$ROOTFS/etc/rsyncd.conf" <<'EOF'
# Configuracion inicial rsyncd JecoNAS
uid = nobody
gid = nogroup
use chroot = yes
max connections = 10
pid file = /run/rsyncd.pid
hosts allow = 10.0.0.0/8 172.16.0.0/12 192.168.0.0/16 127.0.0.1
EOF

# /etc/fstab inicial (sin /dev/root para evitar bloqueo en systemd-fsck-root; initrd ya monta md0 en / RW)
cat > "$ROOTFS/etc/fstab" <<'EOF'
# /etc/fstab JecoNAS
tmpfs           /dev/shm       tmpfs    mode=1777,nosuid,nodev,noexec      0 0
tmpfs           /tmp           tmpfs    defaults                           0 0
EOF

# Tuning de sysctl para 512 MB de RAM y Marvell Armada 370 (ip_forward se activa solo al habilitar NAT WireGuard)
cat > "$ROOTFS/etc/sysctl.d/90-jeconas.conf" <<'EOF'
vm.swappiness = 10
vm.vfs_cache_pressure = 50
vm.dirty_writeback_centisecs = 60000
vm.dirty_expire_centisecs = 60000
net.core.default_qdisc = fq_codel
net.ipv4.ip_forward = 0
net.ipv6.conf.all.forwarding = 0
dev.raid.speed_limit_min = 1000
dev.raid.speed_limit_max = 45000
net.ipv4.conf.all.accept_redirects = 0
net.ipv4.conf.all.send_redirects = 0
EOF

# Banner de consola (sin credenciales en claro en /etc/issue) y versiones
cat > "$ROOTFS/etc/issue" <<EOF
JecoNAS ${JN_VERSION}+armhf - ReadyNAS RN104 (Marvell Armada 370, Debian trixie)
Panel Web: https://<IP-DEL-NAS> | SSH: usuario 'admin' (sudo -i)

EOF

cat > "$ROOTFS/etc/motd" <<'EOF'
      _                 _   _    _    ____
     | | ___  ___ ___  | \ | |  / \  / ___|
  _  | |/ _ \/ __/ _ \ |  \| | / _ \ \___ \
 | |_| |  __/ (_| (_) || |\  |/ ___ \ ___) |
  \___/ \___|\___\___/ |_| \_/_/   \_\____/
EOF
cat >> "$ROOTFS/etc/motd" <<EOF
          JecoNAS ${JN_VERSION}+armhf - ReadyNAS RN104
       (Marvell Armada 370, armhf, Debian 13 trixie)

 Panel Web activo en: http://<IP-DEL-NAS> / https://<IP-DEL-NAS>
 Acceso SSH: usuario admin (usa 'sudo -i' para root)
EOF

# Timestamp unico compartido entre /etc/os_version y la cabecera de 16 KB del .img
# (evita que el initrd del RN104 detecte discordancia y re-extraiga root.tlz en bucle)
BUILD_TIME=$(date +%s)
echo "$BUILD_TIME" > "$BUILD/BUILD_TIME"

echo "ReadyNASOS!!version=${JN_HDR_VERSION},time=${BUILD_TIME},arch=arm,descr=${JN_NAME}" > "$ROOTFS/etc/os_version"
cat > "$ROOTFS/etc/os-release" <<EOF
PRETTY_NAME="JecoNAS ${JN_VERSION}+armhf (Debian 13 trixie)"
NAME="JecoNAS"
VERSION_ID="${JN_VERSION}"
VERSION="${JN_VERSION}+armhf"
ID=jeconas
ID_LIKE=debian
HOME_URL="https://github.com/Jecocha/JecoNAS"
EOF

# Copias base en /etc/default/config/etc/ para compatibilidad con OS Reinstall / Factory Default del initrd RN104
mkdir -p "$ROOTFS/etc/default/config/etc"
for f in passwd shadow group gshadow hostname fstab; do
    [ -f "$ROOTFS/etc/$f" ] && cp -a "$ROOTFS/etc/$f" "$ROOTFS/etc/default/config/etc/$f"
done


# Adelgazamiento seguro de restos y locales extra en el rootfs RN104
rm -f "$ROOTFS/etc/dpkg/dpkg.cfg.d/90jeconas-nodoc"

rm -rf "$ROOTFS/usr/share/doc/"*        "$ROOTFS/usr/share/man/"*        "$ROOTFS/usr/share/info/"*        "$ROOTFS/usr/share/lintian/"*        "$ROOTFS/usr/share/zsh/"*        "$ROOTFS/usr/share/fish/"*        "$ROOTFS/usr/share/bug/"*        "$ROOTFS/usr/share/doc-base/"*        "$ROOTFS/var/cache/apt/archives/"*.deb        "$ROOTFS/var/cache/apt/"*.bin        "$ROOTFS/var/lib/apt/lists/"*        "$ROOTFS/var/log/"*.log        "$ROOTFS/var/log/apt/"*        "$ROOTFS/tmp/"* 2>/dev/null || true

if [ -d "$ROOTFS/usr/share/locale" ]; then
    find "$ROOTFS/usr/share/locale" -mindepth 1 -maxdepth 1         ! -name 'es' ! -name 'es_*' ! -name 'en' ! -name 'en_*' ! -name 'locale.alias'         -exec rm -rf {} + 2>/dev/null || true
fi
echo "[rootfs] Adelgazamiento NAND aplicado (docs/man/info/locales extra y cache apt limpiados)."

# Embeber U-Boot moderno RN104 (para transicion fail-closed de mtd0 en initrd v2.0.0)
[ -n "${UBOOT_RN104_KWB:-}" ] && [ -s "$UBOOT_RN104_KWB" ] || { echo "ERROR: falta UBOOT_RN104_KWB (${UBOOT_RN104_KWB:-<unset>})"; exit 1; }
UBOOT_KWB_SZ=$(stat -c %s "$UBOOT_RN104_KWB")
[ "$UBOOT_KWB_SZ" -gt 0 ] && [ "$UBOOT_KWB_SZ" -le $((0x180000)) ] || { echo "ERROR: u-boot-rn104.kwb tamano invalido ($UBOOT_KWB_SZ bytes)"; exit 1; }
mkdir -p "$ROOTFS/usr/share/jeconas"
cp -f "$UBOOT_RN104_KWB" "$ROOTFS/usr/share/jeconas/u-boot-rn104.kwb"
chmod 644 "$ROOTFS/usr/share/jeconas/u-boot-rn104.kwb"
(cd "$ROOTFS/usr/share/jeconas" && sha256sum u-boot-rn104.kwb > u-boot-rn104.kwb.sha256 && md5sum u-boot-rn104.kwb > u-boot-rn104.kwb.md5)
echo "[rootfs] U-Boot RN104 embebido: $UBOOT_KWB_SZ bytes (md5=$(awk '{print $1}' "$ROOTFS/usr/share/jeconas/u-boot-rn104.kwb.md5"))"

echo "=== [4/5] Verificacion de limpieza (sin Frontview / readynasd / Apache) ==="
for bad in frontview apache2 readynasd leafp2p readycloud; do
    if [ -e "$ROOTFS/usr/sbin/$bad" ] || [ -e "$ROOTFS/etc/$bad" ] || [ -e "$ROOTFS/$bad" ]; then
        echo "AVISO: Se encontro rastro de $bad, eliminando..."
        rm -rf "$ROOTFS/usr/sbin/$bad" "$ROOTFS/etc/$bad" "$ROOTFS/$bad"
    fi
done
echo "[rootfs] Verificado: Frontview/Apache/readynasd inexistentes en JecoNAS."

echo "=== [5/5] Compresion LZMA clasica (.lzma) del rootfs (root.tlz) ==="
chown -R 0:0 "$ROOTFS/lib/modules" "$ROOTFS/usr/local/bin" "$ROOTFS/usr/local/sbin" "$ROOTFS/usr/share/jeconas"
rm -f "$PAYLOAD/root.tlz"
tar --numeric-owner --format=gnu -cpf - -C "$ROOTFS" . | xz --format=lzma -6 > "$PAYLOAD/root.tlz"
TLZ_MAGIC=$(head -c 3 "$PAYLOAD/root.tlz" | od -An -tx1 | tr -d ' \n')
[ "$TLZ_MAGIC" = "5d0000" ] || { echo "ERROR: root.tlz debe tener cabecera LZMA-Alone (5d0000), obtenido $TLZ_MAGIC"; exit 1; }
TLZ_SIZE=$(stat -c %s "$PAYLOAD/root.tlz")
echo "[rootfs] root.tlz generado (magic=$TLZ_MAGIC): $TLZ_SIZE bytes ($(numfmt --to=iec $TLZ_SIZE))"
[ "$TLZ_SIZE" -le "$ROOTTLZ_MAX" ] || { echo "ERROR: root.tlz excede el tamano maximo"; exit 1; }
echo "[rootfs] Ensamblaje completado con exito."
