# JecoNAS OS

> **Proyecto desarrollado íntegramente con Antigravity (IA)** bajo la dirección, requisitos y pruebas en hardware real de **@Jecocha**. Todo el sistema —backend en Go, interfaz web, scripts de ensamblaje, initrd/kernel, cliente Windows y documentación— ha sido diseñado, programado y verificado asistido por IA.

**JecoNAS OS** es un sistema NAS completo y ligero basado en **Debian 13 (Trixie)** con un panel web único escrito en Go e inspirado en **MikroTik WinBox**, pensado como reemplazo limpio de sistemas propietarios pesados (sin Frontview, `readynasd` ni Apache).

---

## Plataformas soportadas

| Plataforma | Versión | Base Linux | Artefacto | Características clave |
|---|---|---|---|---|
| **NETGEAR ReadyNAS 104** (`armhf`) | `1.16.3+armhf` | Debian 13 + Kernel `6.18.65-rn104` | `JecoNAS-<ver>-arm.img` | 512 MB RAM, 128 MB NAND (límites estrictos: `kernel ≤ 4 MiB`, `initrd.gz ≤ 4 MiB`, `root.tlz ≤ 92 MiB`), cabecera `.img` fija `7.0.0` + `jeconas::version`, pantalla LCD frontal HD44780 con **JecoNAS Boot Menu** (7 opciones), LEDs SATA, asistente web en `initrd` para unidades nuevas y botón de copia USB. |
| **PC / Servidor `x86-64`** (`amd64`) | `1.16.3+amd64` | Debian 13 + Kernel `6.12 LTS` | `JecoNAS-<ver>-amd64.iso` / `.jup` | Instalador híbrido BIOS + UEFI (`.iso`) y paquetes ligeros offline/online de actualización del panel (`.jup`) con validación `manifest.json`, SHA-256 y binario ELF64. |

---

## Capturas de pantalla

### Panel de Inicio y Monitorización
![JecoNAS OS — Panel de Inicio y Monitorización](docs/screenshots/dashboard.png)

### Almacenamiento: Unidades, RAID, Volúmenes y SSD/TRIM
![JecoNAS OS — Unidades y Volúmenes](docs/screenshots/storage.png)

### Red: Servidor PXE / iPXE integrado (`proxy-DHCP`)
![JecoNAS OS — Servidor PXE / iPXE](docs/screenshots/network-pxe.png)

---

## Características principales

### Almacenamiento y Copias de Seguridad
- **Btrfs, volúmenes no-Btrfs y RAID MDADM:** pestaña unificada **Unidades y Volúmenes** con secciones plegables persistentes, creación y gestión de volúmenes `Single`, `JBOD` nativo Btrfs, `RAID0/1/5/6/10`, ampliación de Btrfs (`+ Añadir disco` o añadiendo unidades desde el desplegable de volúmenes existentes), migración/expansión `mdadm` (`RAID1 → RAID5 → RAID6` y `--size=max`), montaje/lectura de `NTFS/ext4/exFAT/FAT32`, protección de arrays del sistema (`md0` / `md1`) y serialización segura de operaciones destructivas.
- **Soporte completo para SSD y TRIM:** detección HDD vs SSD, vida útil restante SMART con alerta `≤ 15 %`, `TRIM` manual y `fstrim.timer` automático, aviso *pass-through* RAID 5/6 y exclusión automática de SSD en reposo mecánico `hdparm`.
- **Automontaje persistente tras actualizaciones:** `jeconas-mount-btrfs.service`, modo **Volume Read-Only** desde Boot Menu, respaldo/restauración de `/etc/fstab` y `/etc/mdadm/mdadm.conf`, más respaldo redundante `/etc/jeconas/mounts.json`.
- **Mantenimiento, Cuotas, Snapshots y Nube Encriptada:** instantáneas manuales y programadas (`systemd` timer), cuotas `Btrfs qgroups / SMB`, purga automática de papelera `.recycle`, Btrfs `scrub` / `balance`, monitorización **SMART**, reposo (`hdparm` spindown) y copias programadas (`local`, USB, Rsync y **Nube cifrada `rclone crypt`** hacia B2/S3/Drive/OneDrive/SFTP).

### Red, Router y VPN
- **Interfaces dinámicas y modos avanzados:** IPv4 estática/DHCP (con IP de rescate si no hay servidor DHCP), IPv6 desactivado por defecto con rescate automático temporal al arrancar si falta IPv4.
- **Bonding (`bond0`) / Modo Bridge L2 (`br0`):** conmutación mutua con VLANs o enlace hacia Switch/PC.
- **Modo Router completo + PPPoE:** salida WAN directa (incluyendo etiquetado VLAN 802.1Q para ONT de fibra), NAT + Firewall `nftables`, reenvío de puertos (DNAT) y servidor DHCP LAN integrado.
- **WireGuard VPN, Cliente DDNS y Servidor PXE / iPXE:** gestión completa de interfaces/pares/QR WireGuard, cliente DDNS integrado (`RED → DDNS`: DuckDNS, Cloudflare DNS, Dynu, No-IP y Webhook HTTPS) y **Servidor PXE / iPXE integrado** (`dnsmasq` en modo `proxy-DHCP` + TFTP + menú HTTP `/pxe/boot.ipxe` y `/pxe/iso/`) para arrancar e instalar ISOs Linux/Windows en red sin USB.

### Shares, Almacenamiento y Apps Modulares
- **SHARES, WebDAV/SFTP, Time Machine y Enlaces Temporales:** servicios Samba (`SMB2/SMB3` con cifrado, Papelera `.recycle`, Apple **Time Machine** `vfs_fruit` + `_adisk._tcp`, WS-Discovery/mDNS), `NFS`, `FTP (vsftpd)`, `Rsync`, servidor **WebDAV** nativo en Go (RFC 4918) y **SFTP** (`internal-sftp` con `chroot`), además del **Explorador de Archivos** con compartición por **enlace temporal** (`/s/{token}` con contraseña, caducidad y ZIP al vuelo).
- **JecoNAS Sync y JecoNAS Mirror:** sincronización bidireccional PC ↔ NAS con cliente Windows nativo (`JecoNAS-Sync-Setup.exe`, auto-actualizable desde el propio NAS con verificación `SHA-256` e instalación `--silent`, selector de carpetas Win32 y foco de bandeja fiable), historial `.jbd-versions` y replicación NAS ↔ NAS (**JecoNAS Mirror**).
- **JecoNAS DLNA:** servidor multimedia DLNA/UPnP AV 1.0 en Go puro sin dependencias externas.
- **Gestor modular de paquetes `.japp` (0 KB en NAND):** instala aplicaciones directamente en tu volumen de datos (con verificación SHA-256 + ELF y `ProtectSystem=strict`):
  - **AirDC++ Web Client 2.14.0** (con `dcppboot.xml` en almacenamiento persistente para idioma español `es-ES.xml` y descargas).
  - **RustDesk Server 1.1.16** (`hbbs` + `hbbr` con cifrado Ed25519, selector de modo Internet DDNS / WireGuard VPN / LAN, diagnóstico externo DNS/WAN/CGNAT/NAT Hairpinning, auto-configurador `JecoNAS-RustDesk-Setup.exe` con test TCP en directo y QR móvil).
  - **Transmission 4.1.4** (cliente BitTorrent ligero para `armhf` sin NEON y `amd64`, con aislamiento `User=transmission` y `chattr +C` Btrfs).
- **Descubridor de Red (`JecoNAS-Finder.exe`):** utilidad portátil para Windows (con icono propio, UDP `57750` + mDNS `_jeconas._tcp.local`) que localiza al instante cualquier RN104 o servidor x86-64 en la LAN e incluye monitor **Ping continuo** (ICMP + sondeo TCP del panel).

### Seguridad, Hardware y Administración
- **HTTPS con CA local, Let's Encrypt ACME, Puertos, 2FA y Firewall:** CA raíz local (`jeconas-ca.crt`), renovación automática **Let's Encrypt / ACME v2** (`http-01`/`dns-01`), puertos HTTP/HTTPS personalizables, autenticación en dos pasos **2FA TOTP** con códigos de recuperación, y gestor de **Firewall (`nftables`)** con desbloqueo unificado de IPs.
- **Asistente Inicial, Sesión Segura y Modo Desarrollo:** asistente guiado de 5 pasos en el primer arranque (RN104 + x86-64), Factory Reset nativo en `initrd`, hashing PBKDF2-SHA256, protección CSRF (`X-JN` + `Sec-Fetch-Site`), cierre por inactividad configurable (**5 min**) y **Modo Desarrollo** (`AVANZADO → Consola y Logs`) con activación directa en 1 clic, descarga de `.log` bajo demanda, aviso antes de detener/reiniciar/apagar y redacción automática de secretos.
- **Centro de Tareas con bloqueo crítico, Historial de Avisos (`🔔 Avisos`) y Selector Visual (`📂 Examinar`):** overlay difuminado no descartable en operaciones críticas (almacenamiento destructivo, firmware, topología de red, reinicio e instalación de paquetes), barra de progreso por etapas, historial persistente de notificaciones agrupadas (`×N`), explorador de carpetas del NAS en formularios y changelog SemVer integrado.
- **JecoNAS Boot Menu LCD (RN104) y Monitorización:** menú interactivo en el LCD con 7 opciones activado exclusivamente con el botón físico **Backup** (`KEY_COPY=133`: `Normal`, `Rescate Web`, `Vol Read-Only`, `OS Reinstall`, `Factory Reset`, `USB Recovery` y `Reset Admin`), gráficas en vivo con ejes X/Y, auto-escala `KB/s → MB/s → GB/s` e **IOPS** de lectura/escritura, subpestaña **Procesos (CPU/RAM)** en vivo desde `/proc`, estado compacto de bahías SATA + **puertos externos** (`eSATA`, `USB 2.0`, `USB 3.0`), alertas (Email, Telegram, Discord, `ntfy`), SAI (`NUT`), reloj RTC (`hwclock`), ventilador, LEDs y LCD frontal RN104.

---

## Estructura del repositorio

```text
├── build.sh                  # Compilación completa del firmware RN104 (.img)
├── build-amd64.sh            # Compilación completa x86-64 (.iso + .jup)
├── config.env                # Versión (JN_VERSION), límites NAND y rutas RN104
├── config-amd64.env          # Configuración de compilación x86-64
├── CHANGELOG.md              # Historial generado desde panel/web/changelog.json
├── NOTAS-RN104-SYNC.md       # Notas de sincronización compartida RN104 <-> x86-64
├── docs/                     # Guías técnicas (incl. [FUNCIONES.md](docs/FUNCIONES.md) y Recuperación USB RN104)
├── initrd/                   # Asistente web C estático del initrd (RN104)
├── kernel/                   # Configuración Linux 6.18 RN104 y parche ATAGS/FDT
├── drive-client/             # Cliente de escritorio e instalador Windows (JecoNAS Sync)
├── tools/jeconas-finder/     # Utilidad portátil Windows JecoNAS Finder (UDP 57750 + mDNS + Ping)
├── panel/                    # Servidor web único en Go + SPA embebida (panel/web/)
└── scripts/                  # Scripts de rootfs, empaquetado .img/.iso/.jup y USB Recovery
```

---

## Compilación y tests

### Auditoría y tests unitarios
```bash
node --check panel/web/app.js
for f in scripts/*.sh; do bash -n "$f"; done
cd panel && go vet ./... && go test -race -v -count=1 ./...
```

### Compilar firmware ReadyNAS RN104 (`armhf`)
```bash
cd panel && CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=7 \
  go build -trimpath -ldflags "-s -w -X main.Version=1.16.3 -X main.SyncClientVersion=1.16.3" -o jeconas-panel-arm .
cd .. && bash scripts/03-rootfs-assemble.sh && bash scripts/04-package-img.sh
```

### Compilar imagen y actualización x86-64 (`amd64`)
```bash
./build-amd64.sh
```

---

### Recuperación por USB del ReadyNAS RN104
Si la flash NAND necesita restauración o recuperación completa sin tocar tus discos ni `mtd0` (U-Boot), consulta la guía paso a paso en **[docs/RECUPERACION-USB-RN104.md](docs/RECUPERACION-USB-RN104.md)** junto al paquete `JecoNAS-<ver>-RN104-USB-Recovery.zip` de cada Release.

## Versionado y Descargas

- **Esquema SemVer 2.0:** `MAJOR.MINOR.PATCH+armhf` (RN104) y `MAJOR.MINOR.PATCH+amd64` (PC x86-64). En las imágenes `.img` del RN104 la cabecera interna conserva la versión fija de compatibilidad `7.0.0` (para permitir la migración directa desde ReadyNAS OS 6.10.10 sin error de versión anterior) mientras que `jeconas::version` y el sistema muestran la versión real (`1.x.x`).
- **Descargas binarias:** los archivos compilados (`.img` de RN104, `.iso` / `.jup` de x86-64, instalador Windows `.exe` y paquetes `.japp`) se publican en la sección **[Releases](../../releases)** de este repositorio junto con su `SHA256SUMS.txt`.
- **Catálogo completo de funciones:** consulta [docs/FUNCIONES.md](docs/FUNCIONES.md).
- **Historial completo:** consulta [CHANGELOG.md](CHANGELOG.md).
