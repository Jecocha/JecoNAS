# JecoNAS OS

> **Proyecto desarrollado íntegramente con Antigravity (IA)** bajo la dirección, requisitos y pruebas en hardware real de **@Jecocha**. Todo el sistema —backend en Go, interfaz web, scripts de ensamblaje, initrd/kernel, cliente Windows y documentación— ha sido diseñado, programado y verificado asistido por IA.

**JecoNAS OS** es un sistema NAS completo y ligero basado en **Debian 13 (Trixie)** con un panel web único escrito en Go e inspirado en **MikroTik WinBox**, pensado como reemplazo limpio de sistemas propietarios pesados (sin Frontview, `readynasd` ni Apache).

---

## Plataformas soportadas

| Plataforma | Versión | Base Linux | Artefacto | Características clave |
|---|---|---|---|---|
| **NETGEAR ReadyNAS 104** (`armhf`) | `2.1.1+armhf` | Debian 13 + Kernel `6.18.65-rn104` | `JecoNAS-<ver>-arm.img` | 512 MB RAM, 128 MB NAND (límites estrictos: `kernel ≤ 4 MiB`, `initrd.gz ≤ 4 MiB`, `root.tlz ≤ 92 MiB`), **U-Boot moderno `2027.01-rc3`** con transición *fail-closed* de `mtd0` y utilidad UART `kwboot_win`, cabecera `.img` fija `7.0.0` + `jeconas::version`, pantalla LCD frontal HD44780 con **JecoNAS Boot Menu** (7 opciones), LEDs SATA, asistente web en `initrd` y botón de copia USB. |
| **PC / Servidor `x86-64`** (`amd64`) | `2.1.1+amd64` | Debian 13 + Kernel `6.12 LTS` | `JecoNAS-<ver>-amd64.iso` / `.jup` | Instalador híbrido BIOS + UEFI (`.iso`) con **asistente TUI de particionado `debconf`** (3 modos + bloqueo *fail-closed* del medio de instalación + ESP dual sincronizada por `PARTUUID`), consola `tty1` dinámica, vigilancia RAID 1 OS / ESP dual, **Gestor Docker / Docker Compose** (exclusivo `x86-64`) y paquetes `.jup` offline/online con verificación `manifest.json`, SHA-256 y binario ELF64. |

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
- **Btrfs, volúmenes no-Btrfs y RAID MDADM:** pestaña unificada **Unidades y Volúmenes** con secciones plegables persistentes, creación y gestión de volúmenes `Single`, `JBOD` nativo Btrfs, `RAID0/1/5/6/10`, ampliación de Btrfs (`+ Añadir disco` o añadiendo unidades desde el desplegable de volúmenes existentes), migración/expansión `mdadm` (`RAID1 → RAID5 → RAID6` y `--size=max`), **asistente guiado paso a paso para reemplazo de disco RAID degradado**, montaje/lectura de `NTFS/ext4/exFAT/FAT32`, protección de arrays del sistema (`md0` / `md1`) y de particiones de arranque (`biosgrub`/EFI) contra borrado (`wipe`), y serialización segura de operaciones destructivas.
- **Vigilancia RAID 1 OS y ESP dual (`x86-64`):** monitor de salud del array de arranque priorizando arrays degradados y `md0` (`/`) sobre `md1` (`swap`), más sincronización de ESP dual por `PARTUUID` con hook APT automático (`99jeconas-sync-esp`) y botón en el panel.
- **Soporte completo para SSD y TRIM:** detección HDD vs SSD, vida útil restante SMART con alerta `≤ 15 %`, `TRIM` manual y `fstrim.timer` automático, aviso *pass-through* RAID 5/6 y exclusión automática de SSD en reposo mecánico `hdparm`.
- **Automontaje persistente tras actualizaciones:** `jeconas-mount-btrfs.service`, modo **Volume Read-Only** desde Boot Menu, respaldo/restauración de `/etc/fstab` y `/etc/mdadm/mdadm.conf`, más respaldo redundante `/etc/jeconas/mounts.json`.
- **Mantenimiento, Cuotas, Snapshots, Backup de Config y Nube Encriptada:** instantáneas manuales y programadas (`systemd` timer), cuotas `Btrfs qgroups / SMB`, purga automática de papelera `.recycle`, Btrfs `scrub` / `balance`, monitorización **SMART** programada respetando reposo (`smartctl -n standby`), **backup automático programado de la configuración del NAS** a un volumen de datos POSIX con retención y alertas en fallo, y copias programadas (`local`, USB, Rsync y **Nube cifrada `rclone crypt`** hacia B2/S3/Drive/OneDrive/SFTP).

### Red, Router y VPN
- **Interfaces dinámicas y modos avanzados:** IPv4 estática/DHCP (con IP de rescate si no hay servidor DHCP), IPv6 desactivado por defecto con rescate automático temporal al arrancar si falta IPv4.
- **Bonding (`bond0`) / Modo Bridge L2 (`br0`):** conmutación mutua con VLANs o enlace hacia Switch/PC.
- **Modo Router completo + PPPoE:** salida WAN directa (incluyendo etiquetado VLAN 802.1Q para ONT de fibra), NAT + Firewall `nftables`, reenvío de puertos (DNAT) y servidor DHCP LAN integrado.
- **WireGuard VPN, Cliente DDNS y Servidor PXE / iPXE:** gestión completa de interfaces/pares/QR WireGuard, cliente DDNS integrado (`RED → DDNS`: DuckDNS, Cloudflare DNS, Dynu, No-IP y Webhook HTTPS) y **Servidor PXE / iPXE integrado** (`dnsmasq` en modo `proxy-DHCP` + TFTP + menú HTTP `/pxe/boot.ipxe` y `/pxe/iso/`) para arrancar e instalar ISOs Linux/Windows en red sin USB.

### Shares, Almacenamiento y Apps Modulares
- **SHARES, WebDAV/SFTP, Time Machine y Enlaces Temporales:** servicios Samba (`SMB2/SMB3` con cifrado, Papelera `.recycle` con presets rápidos `7 / 15 / 30` días, Apple **Time Machine** `vfs_fruit` + `_adisk._tcp`, WS-Discovery/mDNS), `NFS`, `FTP (vsftpd)`, `Rsync`, servidor **WebDAV** nativo en Go (RFC 4918) y **SFTP** (`internal-sftp` con `chroot`), además del **Explorador de Archivos** con compartición por **enlace temporal** (`/s/{token}` con contraseña, caducidad y ZIP al vuelo).
- **JecoNAS Sync y JecoNAS Mirror:** sincronización bidireccional PC ↔ NAS con cliente Windows nativo (`JecoNAS-Sync-Setup.exe` `v2.1.0`, auto-actualizable desde el NAS vinculado con verificación `SHA-256`, **Wake-on-LAN** con lista offline de NAS guardados, columna `MAC`, reconexión automática por MAC ante cambios DHCP, cierre limpio desde bandeja, accesos rápidos y refresco instantáneo `?force=1`), historial `.jbd-versions` y replicación NAS ↔ NAS (**JecoNAS Mirror**) con pinning obligatorio de huella TLS SHA-256 y fallo cerrado.
- **JecoNAS DLNA:** servidor multimedia DLNA/UPnP AV 1.0 en Go puro sin dependencias externas.
- **Gestor Docker / Docker Compose (exclusivo `x86-64`):** oculto y bloqueado (`HTTP 501`) en RN104 `armhf` para respetar los límites de NAND y 512 MB RAM; en equipos `x86-64` ofrece instalación 1-clic con `data-root` en un volumen de datos, gestión de contenedores/logs/imágenes/`prune` y stacks Compose con **5 plantillas listas** (Jellyfin, Home Assistant, Pi-hole, Vaultwarden e Immich).
- **Gestor modular de paquetes `.japp` (0 KB en NAND):** instala aplicaciones directamente en tu volumen de datos (con verificación SHA-256 + ELF y `ProtectSystem=strict`):
  - **AirDC++ Web Client 2.14.0** (con `dcppboot.xml` en almacenamiento persistente para idioma español `es-ES.xml` y descargas).
  - **RustDesk Server 1.1.16** (`hbbs` + `hbbr` con cifrado Ed25519, selector de modo Internet DDNS / WireGuard VPN / LAN, diagnóstico externo DNS/WAN/CGNAT/NAT Hairpinning, auto-configurador `JecoNAS-RustDesk-Setup.exe` con test TCP en directo y QR móvil).
  - **Transmission 4.1.4** (cliente BitTorrent ligero para `armhf` sin NEON y `amd64`, con aislamiento `User=transmission` y `chattr +C` Btrfs).
- **Descubridor de Red (`JecoNAS-Finder.exe`):** utilidad portátil para Windows (`v2.1.0`, con icono propio, UDP `57750` + mDNS `_jeconas._tcp.local`, columna `MAC`, Wake-on-LAN y refresco forzado `?force=1`) que localiza al instante cualquier RN104 o servidor x86-64 en la LAN e incluye monitor **Ping continuo** (ICMP + sondeo TCP del panel).

### Seguridad, Hardware y Administración
- **HTTPS con CA local, Let's Encrypt ACME, Puertos, 2FA y Firewall:** CA raíz local (`jeconas-ca.crt`), renovación automática **Let's Encrypt / ACME v2** (`http-01`/`dns-01`), puertos HTTP/HTTPS personalizables, autenticación en dos pasos **2FA TOTP** con códigos de recuperación, y gestor de **Firewall (`nftables`)** con desbloqueo unificado de IPs.
- **Asistente Inicial, PWA ligera, Hostname pre-login y Modo Desarrollo:** asistente guiado de 5 pasos en el primer arranque (RN104 + x86-64), **PWA ligera** (`manifest.json` + iconos `192/512`), hostname visible en la pestaña antes del login (sin exponer versión ni secretos), Factory Reset nativo en `initrd`, hashing PBKDF2-SHA256, protección CSRF (`X-JN` + `Sec-Fetch-Site`), cierre por inactividad configurable (**5 min**) y **Modo Desarrollo** (`AVANZADO → Consola y Logs`) con activación directa en 1 clic, descarga de `.log` bajo demanda, aviso antes de detener/reiniciar/apagar y redacción automática de secretos.
- **Centro de Tareas con bloqueo crítico, Historial de Avisos (`🔔 Avisos`) y Selector Visual (`📂 Examinar`):** overlay difuminado no descartable en operaciones críticas (almacenamiento destructivo, firmware, topología de red, reinicio e instalación de paquetes), barra de progreso por etapas, historial persistente de notificaciones agrupadas (`×N`), explorador de carpetas del NAS en formularios y changelog SemVer integrado.
- **JecoNAS Boot Menu LCD (RN104) y Monitorización:** menú interactivo en el LCD con 7 opciones activado exclusivamente con el botón físico **Backup** (`KEY_COPY=133`: `Normal`, `Rescate Web`, `Vol Read-Only`, `OS Reinstall`, `Factory Reset`, `USB Recovery` y `Reset Admin`), gráficas en vivo con ejes X/Y, auto-escala `KB/s → MB/s → GB/s` e **IOPS** de lectura/escritura, sensores térmicos `x86-64` (`NVMe` / `coretemp` / `k10temp`) y `RN104` (`g762` / `d0018300.thermal` / `drivetemp`), subpestaña **Procesos (CPU/RAM)** en vivo desde `/proc`, estado compacto de bahías SATA + **puertos externos** (`eSATA`, `USB 2.0`, `USB 3.0`), alertas (Email, Telegram, Discord, `ntfy` y **Webhook JSON con firma `HMAC-SHA256`** anti-SSRF), SAI (`NUT`), reloj RTC (`hwclock`), ventilador, LEDs y LCD frontal RN104.

---

## Estructura del repositorio

```text
├── build.sh                  # Compilación completa del firmware RN104 (.img)
├── build-amd64.sh            # Compilación completa x86-64 (.iso + .jup)
├── config.env                # Versión (JN_VERSION), límites NAND y rutas RN104
├── config-amd64.env          # Configuración de compilación x86-64
├── CHANGELOG.md              # Historial generado desde panel/web/changelog.json
├── NOTAS-RN104-SYNC.md       # Notas de sincronización compartida RN104 <-> x86-64
├── bootloader/rn104/         # U-Boot 2027.01-rc3 (parches, board files, fix_kwb_nand.py y kwboot_win)
├── docs/                     # Guías técnicas (incl. [FUNCIONES.md](docs/FUNCIONES.md) y Recuperación USB RN104)
├── initrd/                   # Asistente web C estático del initrd (RN104)
├── kernel/                   # Configuración Linux 6.18 RN104 y parche ATAGS/FDT
├── drive-client/             # Cliente de escritorio e instalador Windows (JecoNAS Sync)
├── tools/jeconas-finder/     # Utilidad portátil Windows JecoNAS Finder (UDP 57750 + mDNS + WoL + Ping)
├── panel/                    # Servidor web único en Go + SPA embebida (panel/web/)
└── scripts/                  # Scripts de rootfs, asistente TUI x86-64, empaquetado .img/.iso/.jup, USB Recovery y auditoría
```

---

## Compilación y tests

### Auditoría y tests unitarios
```bash
node --check panel/web/app.js
for f in scripts/*.sh; do bash -n "$f"; done
cd panel && go vet ./... && go test -race -v -count=1 ./...
cd .. && bash scripts/audit-release.sh
```

### Compilar firmware ReadyNAS RN104 (`armhf`)
```bash
cd panel && CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=7 \
  go build -trimpath -ldflags "-s -w -X main.Version=2.1.1 -X main.SyncClientVersion=2.1.0" -o jeconas-panel-arm .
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

- **Esquema SemVer 2.0:** `MAJOR.MINOR.PATCH+armhf` (RN104) y `MAJOR.MINOR.PATCH+amd64` (PC x86-64). En las imágenes `.img` del RN104 la cabecera interna conserva la versión fija de compatibilidad `7.0.0` (para permitir la migración directa desde ReadyNAS OS 6.10.10 sin error de versión anterior) mientras que `jeconas::version` y el sistema muestran la versión real (`2.x.x`).
- **Descargas binarias:** los archivos compilados (`.img` de RN104, `.iso` / `.jup` de x86-64, instalador Windows `.exe` y paquetes `.japp`) se publican en la sección **[Releases](../../releases)** de este repositorio junto con su `SHA256SUMS.txt`.
- **Catálogo completo de funciones:** consulta [docs/FUNCIONES.md](docs/FUNCIONES.md).
- **Historial completo:** consulta [CHANGELOG.md](CHANGELOG.md).

---

<!-- CHANGELOG:START -->
## Historial de cambios (Changelog — SemVer X.Y.Z)

Esquema `MAJOR.MINOR.PATCH`: **MAJOR** cambios mayores de plataforma/SO · **MINOR** nuevas funciones compatibles · **PATCH** correcciones de bugs y seguridad.

### v2.1.1 — Fixes matriz QA KVM x86-64: protección biosgrub/ESP, partman Modo 3, networkd y md0 (`PATCH` · RN104 · x86-64 · 2026-12-24)

- Seguridad de almacenamiento: freeDevices() oculta ahora particiones de arranque GPT BIOS boot (biosgrub 1 MiB), EFI System y particiones pequeñas (<8 MiB) en discos de sistema para impedir sobrescribir GRUB desde el panel en BIOS Legacy.
- Almacenamiento: volumes() filtra particiones ESP secundarias desmontadas (PARTTYPE EFI / EFI2) en Modos 2 y 3 UEFI y deduplica entradas /dev/mdX repetidas en el campo devices de volúmenes Btrfs sobre mdadm.
- Instalador x86-64: preseed partman-basicmethods/method_only=false en amd64-disk-wizard.sh para suprimir el aviso manual por disco en Modo 3 (Estilo RN104); etiqueta dinámica 'GRUB BIOS en ambos' vs 'ESP/GRUB en ambos' en Modo 2.
- Sistema x86-64: desactivación/enmascaramiento de systemd-networkd-wait-online.service en scripts/amd64-01-payload.sh para eliminar el fallo por timeout de 120 s cuando la red ya está operativa.
- Salud OS: getOSBootHealth() prioriza ahora arrays degradados y md0 (/) sobre md1 (swap) independientemente del orden en /proc/mdstat.

<details>
<summary><strong>Ver versiones anteriores (37)</strong></summary>

### v2.1.0 — Nuevo asistente TUI de discos x86-64, Docker/Compose (x86-64), WoL, backup automático y PWA (`MINOR` · RN104 · x86-64 · 2026-12-24)

- Instalador x86-64: nuevo asistente TUI nativo debconf con detección universal (SATA/NVMe/SAS/IDE/USB/VirtIO), bloqueo fail-closed del medio de instalación (/cdrom, JECONAS_*), 3 modos (1 unidad OS, 2 unidades RAID 1 con ESP dual sincronizada, y estilo RN104 con espacio libre para datos), swap fija 2 GB + zram, preseed iperf3/start_daemon=false y confirmación explícita BORRAR vs INTACTOS.
- Consola tty1 dinámica en x86-64 (jeconas-update-issue + hook if-up.d) mostrando modelo, IPs, URL HTTPS, volúmenes, RAID y estado de sincronización ESP dual; paridad de seguridad SSH deshabilitado por defecto hasta activarlo en el panel.
- Gestor Docker / Docker Compose integrado (EXCLUSIVO x86-64, HTTP 501 y oculto en RN104 armhf): instalación 1-clic con data-root en volumen de datos, control de contenedores y logs, stacks Compose con 5 plantillas seguras (Jellyfin, Home Assistant, Pi-hole, Vaultwarden, Immich) e imágenes/prune.
- Almacenamiento y mantenimiento: vigilancia de RAID 1 OS y ESP dual con botón de sincronización y alertas, sensores térmicos NVMe/coretemp/k10temp claros, asistente guiado paso a paso para reemplazo de disco RAID degradado y SMART programado respetando reposo (smartctl -n standby).
- Panel web y clientes Windows v2.1.0: hostname visible en pestaña antes del login, PWA ligera (manifest.json + iconos), backup automático programado de configuración a volumen de datos con retención, canal Webhook JSON con firma HMAC-SHA256 anti-SSRF, presets rápidos 7/15/30d en papelera Samba, cierre limpio de ventana desde bandeja en JecoNAS Sync, refresco instantáneo de GitHub Releases (?force=1), Wake-on-LAN con NAS offline guardados, reconexión automática por MAC ante cambios DHCP y accesos rápidos en bandeja.
- Auditoría: scripts/audit-release.sh ampliado con validación MBR 55 AA, El Torito BIOS+UEFI, preseed iperf3 y sintaxis/guardia fail-closed del asistente TUI de discos.

### v2.0.2 — Fix escritura mtd0 (DTB read-only) y arranque seguro de Fase 7 en RN104 (`PATCH` · RN104 · x86-64 · 2026-12-20)

- Eliminada la propiedad read-only de partition@0 (u-boot / mtd0) en el DTB del kernel RN104 (scripts/02-kernel.sh y uImage) para permitir la transición automática desde JecoNAS 1.x / ReadyNAS OS 6.
- Fase 7 del initrd endurecida: si mtd0 no es escribible pero permanece intacto (mismo MD5), registra aviso y continúa el arranque normal en lugar de entrar en modo rescate (rescue_shell queda reservado solo a fallos tras escritura).

### v2.0.1 — Sincronización de Changelog web v2.0.0/v2.0.1 y columna MAC en Finder de JecoNAS Sync (`PATCH` · RN104 · x86-64 · 2026-12-20)

- Historial de cambios integrado en el panel web actualizado con las entradas v2.0.0 y v2.0.1 y regenerado CHANGELOG.md mediante scripts/gen-changelog.py.
- Columna MAC añadida en la tabla Buscar NAS (Finder) de JecoNAS Sync para Windows (paridad con JecoNAS Finder).
- Cliente Windows JecoNAS Sync (JecoNAS-Sync-Setup.exe) recompilado y sincronizado en v2.0.1.

### v2.0.0 — Mainline U-Boot 2027.01-rc3 en RN104 (transición fail-closed mtd0) y pulidos visuales/UX (`MAJOR` · RN104 · x86-64 · 2026-12-20)

- Bootloader moderno en ReadyNAS RN104 (U-Boot 2027.01-rc3 validado en hardware real desde arranque en frío 0 V por NAND): 5 correcciones upstream Armada 370/RN104 (orion-timer 18.75 MHz, mvtwsi t_BUF, NAND Hynix 0xf1ad, PHY USB 2.0/3.0 y GE0_PUP_EN | GE1_PUP_EN en cpu.c, cpuidle.off=1 en bootargs), mvneta_port_power_up() + inicialización de PHY eth0 (0x01410e90) en EVT_LAST_STAGE_INIT para arranque directo sin pasar por ping, pantalla LCD HD44780 (JecoNAS U-Boot / Booting...), control PWM inicial g762, bootdelay=2, mkimage -a 0x00800000 -e 0x00800000 + realineación BootROM 1.08 (0x014000) y utilidad nativa Windows kwboot_win para recuperación por UART TTL.
- Imagen única de transición (JN_HDR_VERSION=7.0.0 fijo para compatibilidad directa desde ReadyNAS OS 6.10.10 o JecoNAS 1.x): la Fase 7 del initrd actualiza /dev/mtd0 de forma fail-closed e idempotente (comprobación de modelo/geometría, verificación MD5 compatible con BusyBox 1.24.1, backup obligatorio de mtd0 en /var/backups/mtd0-factory-backup.bin, lectura de verificación bit a bit con reintento y rescue_shell ante fallo), preservando intacto /dev/mtd1 (ethaddr/eth1addr/SerialNum/UUID).
- Pulidos visuales y UX: tabla SATA de 12 columnas compactada en <= 1200px; white-space: nowrap y flex-wrap en botones de Red y Energía; min-width y etiquetas sin salto en Política automática y selectores de frecuencia/día en Actualizaciones y Firmware; mejor espaciado de columnas y ancho del selector .japp en Apps; estado inicial Cargando... en Zona Horaria; nota orientativa de JecoNAS Mirror cuando JecoNAS Sync está desactivado.

### v1.16.3 — Auditoría integral v1.16.2: seguridad, paridad x86-64, Boot Menu LCD, UX y clientes Windows v1.16.3 (`PATCH` · RN104 · x86-64 · 2026-12-19)

- Seguridad crítica y alta: propiedad root:root garantizada en /lib/modules, /usr/local/{bin,sbin} y /usr/share/jeconas antes de empaquetar root.tlz; exclusión de unidades USB extraíbles (removable=1) en escaneos SATA, Factory Reset e instalador initrd; Boot Menu LCD restringido exclusivamente al botón Backup (KEY_COPY=133) con temporizadores CLOCK_MONOTONIC; huella TLS SHA-256 obligatoria y fallo cerrado en JecoNAS Mirror; consumo atómico de código en recuperación de clave admin (TOCTOU); revalidación de symlinks en backups rsync; bloqueo de root y cuentas de sistema en postUserSmb; bloqueo de cierre con Escape en modales forzados; endurecimiento de jeconas-initrd-web (solo IP LAN privada, CSRF, lectura POST completa con timeouts, SOCK_CLOEXEC, sin fugas de memoria).
- Bugs funcionales y paridad RN104 / x86-64: generación automática de hostkeys SSH (ssh-keygen -A) y validación ChrootDirectory en SFTP tras factory reset; clasificación CPU vs HDD real en pantalla LCD (d0018300.thermal vs drivetemp/nvme); HTTP 400 claro en TRIM sobre HDD mecánicos y validación IsBtrfs en snapshots/scrub/balance; eliminación de nombres eth0/eth1 fijos en panel/network.go; estado dinámico de JecoNAS Sync en /run/jeconas/drive-status.json para no desgastar la NAND; zram0 (prio 100) priorizado sobre md* swap (prio 10); corrección de USB Recovery, .flash_update, /etc/nut 0750 root:nut, mdadm --grow solo si degraded==0 y limpieza extra en OS Reinstall; modo Read-Only y preseed RAID1 dinámico en x86-64; eliminación de 90jeconas-nodoc; corrección de límites NAND kernel/initrd/root.tlz en audit-release.sh.
- Backend medio y enlaces: fallo cerrado en fw_online si falta SHA256SUMS.txt; limpieza de staged previo en handleFWUpload; HEAD y continuaciones Range no queman MaxDownloads en /s/; liberación de acmeMu durante emisión ACME; invalidación de cachés y recarga de servicios tras restaurar configuración; validación de colisión de puertos, rollback y cabeceras de seguridad en JecoNAS DLNA; O_NOFOLLOW en WebDAV GET/COPY; protección ante lost updates en maintenance.json y alerts.json; respuesta ok:true homogénea en postCreateVolume.
- Interfaz web, UX y clientes Windows v1.16.3: indicador #top-idle en barra superior; corrección de tarjeta anidada en Avanzado -> Sistema; cierre Escape corregido en 12 modales y z-index de #modal-devlog; control sawDown en overlay de reinicio; manejo seguro de errores HTTP/JSON; confirmación explícita en 8 acciones destructivas; unificación de idioma español (SHARES->COMPARTIDO, ENERGÍA, modales WireGuard, Servicios, timeAgo), erratas y tildes; sincronización de versión de JecoNAS Sync (v1.16.3) para eliminar el bucle de actualización falsa, verificación SHA-256 en descargas Sync y RustDesk Setup, ruta absoluta rundll32 y limpieza automática del actualizador residual.

### v1.16.2 — Pulido spindown HDD, balance cancel HTTP 400, parada RPC en NFS y Boot Menu LCD (`PATCH` · RN104 · x86-64 · 2026-12-18)

- Reposo de discos mecánicos: isDiskInStandby() ya no cachea estado activo/idle durante 30 s, evitando despertar un HDD recién dormido en la siguiente lectura térmica drivetemp.
- Almacenamiento Btrfs: POST /api/storage/balance (cancel) devuelve HTTP 400 claro cuando no hay ningún balance en curso (en lugar de HTTP 500), igual que scrub cancel.
- Shares y Servicios NFS: al detener o deshabilitar nfs-server desde Shares o Servicios se detienen también en caliente rpcbind.socket, rpcbind.service y nfs-blkmap.service.
- Boot Menu LCD en initrd (sin modificar U-Boot): muestra aviso 'JecoNAS Boot / Pulsa Backup...' durante 2,5 s y detecta tecla ya mantenida vía EVIOCGKEY.

### v1.16.1 — Curva térmica g762, reposo real HDD, recarga TZ en vivo, overlay reinicio y aviso en Avisos (`PATCH` · RN104 · x86-64 · 2026-12-17)

- Ventilador RN104 (GMT G762): modo automático reescrito con curva térmica proporcional por software (pwm1_enable = 1, 70–255 según temperatura CPU + HDD) y persistencia en fan.json en lugar de pwm1_enable = 2 sin sensor.
- Reposo real de discos mecánicos (spindown HDD): montaje de /dev/md0 con noatime,nodiratime,commit=600, writeback en sysctl cada 600 s y omisión de lectura drivetemp en discos que ya están en standby.
- Zona horaria dinámica: recarga de time.Local en caliente con time.LoadLocation() al cambiar timezone o al arrancar, evitando que las tareas programadas queden en UTC hasta reiniciar.
- Overlay persistente al reiniciar o apagar desde Energía: mantiene aviso bloqueante en pantalla con contador y recarga automática cuando el NAS vuelve a estar accesible.
- Notificaciones de firmware: al detectar una nueva versión disponible en la barra superior, queda registrada una entrada única en Avisos y notificaciones.

### v1.16.0 — Recuperación admin, modo silencioso, adaptación móvil/Chrome Android, clientes Windows v1.16.0 y pulidos QA dual (`MINOR` · RN104 · x86-64 · 2026-12-17)

- Reseteo rápido de contraseña admin sin perder configuración: nueva opción '7: Reset Admin' en el JecoNAS Boot Menu LCD (RN104) y soporte de pulsación de 5 s en el botón físico trasero Reset (devuelve admin/password con cambio obligatorio conservando red, usuarios y shares).
- Recuperación de contraseña por correo SMTP en el login: enlace '¿Olvidaste tu contraseña?' cuando hay SMTP configurado, con código temporal CSPRNG de 6 dígitos (10 min, un solo uso, límite de intentos por IP).
- Interfaz responsive y panel: rejilla simétrica 2+2+1 en Inicio -> Monitor de Recursos, adaptación móvil para Chrome Android (@media <= 768px, 100dvh, scroll táctil en tablas/subpestañas), etiqueta 'SISTEMA · Datos libres' en Unidades y Volúmenes y desplegable colapsable para versiones anteriores en el Historial de cambios.
- Seguridad y red: modo silencioso en Descubrimiento en Red (oculta UDP 57750, WSDD y mDNS), rate-limit por IP en /s/{token} ante tokens inválidos, servicios rpcbind (:111) y nfs-blkmap detenidos por defecto sin NFS, y suite automatizada security_audit_test.go.
- Clientes Windows (JecoNAS Finder y JecoNAS Sync 1.16.0): indicador amarillo 'Sin inicializar' cuando el NAS aún no completó el asistente inicial y aviso automático en amarillo (⬆ versión) cuando existe una release más nueva en GitHub.
- Pulidos de almacenamiento (QA dual): cancelación de scrub sin ejecución devuelve HTTP 400 claro (no 500) y refresco inmediato de miembros en Volume.Devices desde /sys/fs/btrfs tras añadir discos con btrfs device add.

### v1.15.3 — Correcciones QA RN104: TLS por IP, modales z-index, resync RAID, limpieza Btrfs multi-disco y mejoras UI (`PATCH` · RN104 · x86-64 · 2026-12-17)

- TLS HTTPS local: eliminado Certificates estático en TLSConfig para que GetCertificate sirva siempre el certificado regenerado incluso al conectar por IP sin SNI, y autorregeneración automática si cambian las IPs locales.
- Estabilidad RN104 bajo resync RAID: techo dev.raid.speed_limit_max (45 MB/s) en 90-jeconas.conf, limitación dinámica durante systemctl start/stop/enable/disable, omisión de enable/disable redundante y recargas selectivas solo en demonios activos para evitar timeouts signal: killed en smbd y vsftpd.
- Almacenamiento e higiene de shares: listado de dispositivos miembro en volúmenes multi-disco (+N ud.), borrado completo de superbloques Btrfs en todas las particiones miembro al eliminar un volumen y limpieza automática de shares huérfanos.
- Interfaz y modales: z-index corregido en #modal-dialog (409 en login y devlog), cierre con Escape en modales descartables, ocultación de apps no instaladas en Inicio -> APPS Y SERVICIOS, banner de aviso en Inicio si md0/md1 están degradados y fallback=1 sin 400 en Explorador / Examinar.
- Servicios y responsive: ConditionPathExists=/etc/jeconas/router.nft en jeconas-router.service, ajustes responsive en SMART y Scrub, Rutas y Actualizaciones, pista de formato en Nuevo Usuario e indicación explícita de almacén Raíz al instalar jeconas-ca.crt.

### v1.15.2 — Política APT auto-security por defecto y búsqueda automática programable de firmware (`PATCH` · RN104 · x86-64 · 2026-12-16)

- Actualizaciones Debian APT: la política por defecto pasa a ser 'auto-security' (Automático: solo parches de seguridad sin reiniciar, todos los días a las 04:00).
- Comprobación automática programable de firmware de JecoNAS OS en GitHub Releases (AVANZADO -> Actualizaciones & Firmware): configurable en periodicidad (Desactivada / Diaria / Semanal / Mensual), día de la semana/mes y hora.
- Programación por defecto: 1 vez a la semana, los lunes a las 00:00, con aviso en la barra superior, flash en pantalla LCD RN104 y alertas únicas por versión vía SMTP, Telegram, Discord o ntfy (nunca instala firmware sin confirmación).

### v1.15.1 — Histórico 24 h + temperaturas, PXE wimboot con subida ISO, autodetector SAI USB, selector Examinar completo y auditoría Cloudflare (`PATCH` · RN104 · x86-64 · 2026-12-16)

- Selector visual '📂 Examinar' completado en todos los campos de ruta restantes: recurso SMB de Windows en PXE (recorte automático de montaje), raíz FTP, mantenimiento Btrfs Scrub y botón físico Snapshot.
- Pulido de PXE / iPXE: desplegable dinámico de interfaz LAN, subida en streaming de .iso (búfer 32 KiB) y borrado desde Red -> Servidor PXE, arranque de instalador Windows vía wimboot BIOS/UEFI (initrd --name), reglas nftables por interfaz y resincronización tras cambiar el puerto HTTP.
- Botón físico frontal: selector dinámico de interfaz WireGuard (wgIfaces) en lugar de campo manual.
- Mejoras SAI / UPS (NUT): autodetector USB (POST /api/power/ups/detect), opción de servidor NUT en red LAN :3493 (exposeLan + regla nftables), estado en Inicio y apagado seguro ante estado LB.
- Histórico ligero de métricas (24 h) en anillo RAM de 1440 puntos (respaldo en /run tmpfs sin desgaste NAND), selector En vivo / 1 h / 6 h / 24 h y nueva gráfica de temperaturas CPU y Discos.
- Auditoría Cloudflare de 4 fases: anti-inyección iPXE en nombres .iso, O_NOFOLLOW + verificación estricta de volumen en descargas PXE, bloqueo de renovación de sesión en /api/metrics/history, detección de IDs HTML duplicados y validación busybox ash -n.

### v1.15.0 — Auto-actualizador JecoNAS Sync, bloqueo visual en tareas críticas, servidor PXE/iPXE, Boot Menu LCD y banner JecoNAS (`MINOR` · RN104 · x86-64 · 2026-12-04)

- Auto-actualizador de JecoNAS Sync desde tu NAS: el panel expone clientVersion/clientSha256 en /api/drive/sync/info y descarga autenticada (/api/drive/sync/client); el cliente Windows avisa en interfaz y actualiza en modo --silent verificando SHA-256 (conservará vinculación y carpetas).
- Bloqueo visual difuminado en tareas críticas (TASKS_BLOCKING): overlay no descartable con barra de progreso y tiempo transcurrido durante creación/eliminación/modificación de volúmenes y RAID, formateos, flasheos, reinicio/apagado, puertos, topología de red e instalación de paquetes/APT.
- Servidor PXE / iPXE integrado en Red (dnsmasq en modo proxy-DHCP + TFTP + HTTP /pxe/boot.ipxe y /pxe/iso/): arranque e instalación en red de ISOs Linux/Windows sin usar pendrives USB ni interferir con el DHCP del router.
- JecoNAS Boot Menu (6 opciones en LCD RN104) y montaje Volume Read-Only: menú interactivo al arrancar con botón frontal (Normal, Rescate Web, Volume Read-Only, OS Reinstall, Factory Reset con doble confirmación y USB Recovery JecoNAS).
- Banner SSH/consola /etc/motd renovado con tipografía JecoNAS clara en RN104 y x86-64.

### v1.14.1 — Corrección de arranque SSH, progreso LCD en disk-init y foco Win32 de bandeja (`PATCH` · RN104 · x86-64 · 2026-12-04)

- SSH en primer arranque (RN104 y amd64): corregido ssh.service.d/jeconas-keys.conf reiniciando ExecStartPre= y ejecutando ssh-keygen -A antes que sshd -t para que ssh.service arranque sin fallos en instalaciones limpias.
- LCD en vivo durante jeconas-disk-init (RN104): detenido el bucle LCD de rescate al iniciar jeconas-disk-init para mostrar el progreso real por unidad/etapa en /dev/lcd (limpieza, particionado GPT, md0, ext4, md1, reinicio y error).
- Panel Web (Avanzado -> Servicios): eliminado el botón duplicado Arrancar en servicios detenidos dejando únicamente Iniciar.
- JecoNAS Sync y JecoNAS Finder (Windows): añadido AllowSetForegroundWindow(ASFW_ANY), AttachThreadInput y SetWindowPos en tools/finderlib/cmd_windows.go para traer la ventana al frente aunque ya esté abierta detrás de otras ventanas o minimizada.
- Auditoría de Release: añadida en scripts/audit-release.sh la validación automática del orden de ExecStartPre= en ssh-keygen, binarios de unidades jeconas-*.service y ficheros de configuración de demonios en RootFS.

### v1.14.0 — Unidades y Volúmenes unificados, soporte SSD/TRIM, bloqueo concurrente de almacenamiento, arranque limpio y endurecimiento Cloudflare (`MINOR` · RN104 · x86-64 · 2026-12-04)

- Almacenamiento y Concurrencia: serialización de operaciones destructivas/exclusivas (HTTP 409 si hay otra operación en curso + bloqueo de doble clic en modal), particionado GPT atómico con sgdisk (1:0:+4096M) y despliegue automático de la fila sin fallos en /dev/sdb.
- Interfaz Unidades y Volúmenes: unificación de Discos y RAID + Volúmenes en la pestaña Unidades y Volúmenes, secciones plegables persistentes con autoplegado cuando están vacías, formato multilínea en Estado Scrub, selector en modal para crear volumen nuevo o añadir unidades a un volumen existente, y terminología unificada (Unidad / Array / Volumen / Partición).
- Soporte completo para SSD y TRIM: detección automática HDD vs SSD, porcentaje de vida útil SSD en SMART con alerta por desgaste <= 15%, indicador de soporte TRIM, estado de fstrim.timer, botón TRIM manual (POST /api/storage/trim), aviso pass-through RAID 5/6 y exclusión automática de SSD en reposo mecánico hdparm.
- Sistema y Arranque RN104/amd64: corregido error fatal de sintaxis (-i 3600) en /etc/smartd.conf moviendo el intervalo a smartd_opts en /etc/default/smartmontools, y eliminado aviso deprecated de systemd-udev-settle.service en jeconas-mount-btrfs.service.
- Endurecimiento de seguridad (Auditoría Cloudflare): corrección de cuotas SMB jeconas-dfree (/run/jeconas/quotas.tsv + resolución pwd -P), prevención de inyección INI en rclone.conf, bloqueo de reutilización de token DDNS al cambiar proveedor, enmascaramiento de tokens DuckDNS/Telegram en logs/errores, recarga de sshd al desactivar SFTP, eliminación de XSS + añadido CSRF/Host check en JecoNAS Finder, verificación IsRegular() y poda anti-DoS.

### v1.13.1 — Corrección de sgdisk/particionado GPT en almacenamiento y ventana única en JecoNAS Sync y Finder (`PATCH` · RN104 · x86-64 · 2026-12-03)

- Almacenamiento (RN104 + amd64): incluido el paquete gdisk (sgdisk) en el rootfs RN104 y en el instalador amd64, añadido respaldo automático con sfdisk + relectura de tabla de particiones (partx -u/blockdev/partprobe) al crear volúmenes o ampliar discos, y corregido mdadm --grow al reemplazar un disco faltante en espejos RAID-1 degradados.
- JecoNAS Sync y JecoNAS Finder (Windows): limpieza automática de sesiones acumuladas de Edge/Chrome (--app) al abrir e instalar, instancia única señalizada al icono de bandeja sin lanzar decenas de pestañas ni disparar múltiples clics en doble clic, y apertura de enlaces al Panel NAS en el navegador predeterminado normal con validación estricta de URL LAN privada.

### v1.13.0 — Volúmenes no-Btrfs, ampliación Btrfs/RAID, cuotas y purga papelera, nube rclone, puertos/ACME/2FA/Firewall, WebDAV/SFTP, Time Machine y enlaces temporales (`MINOR` · RN104 · x86-64 · 2026-12-03)

- Redirección automática al aplicar una IP estática nueva en RED -> Interfaces / Bonding / Bridge.
- Montaje y lectura de volúmenes no-Btrfs (NTFS/ntfs3, ext4/ext3/ext2, exFAT y FAT32) en bahías internas y USB (solo lectura por defecto o R/W controlada), exploración directa y uso como origen de copias.
- Ampliación en caliente de volúmenes Btrfs (+ Añadir disco, con espejo automático del SO en RN104 y rebalanceo opcional a RAID1) y migración/expansión de arrays mdadm (RAID1 -> RAID5 -> RAID6 y --size=max + resize).
- Cuotas de espacio (Btrfs qgroups + dfree por carpeta SMB sin dependencias Python en RN104) y purga automática programada de papelera SMB (.recycle) por antigüedad/tamaño.
- Copias a la nube encriptadas con rclone (Backblaze B2, S3/R2, Google Drive, OneDrive y SFTP) con instalación en 1 clic verificada por SHA-256 (0 KB en NAND en RN104) y cifrado extremo a extremo rclone crypt.
- Puertos HTTP/HTTPS configurables desde AVANZADO -> Seguridad y Acceso, certificados HTTPS automáticos Let's Encrypt / ACME v2 (http-01 y dns-01 integrado con DuckDNS/Cloudflare) y autenticación en dos pasos 2FA TOTP (RFC 6238 + QR + códigos de recuperación).
- Gestor de Firewall (nftables en tabla independiente jeconas_fw) y control unificado de IPs bloqueadas (fuerza bruta en login + bloqueo manual) en RED -> Firewall y Bloqueos.
- Apple Time Machine completo (vfs_fruit + tamaño máximo + anuncio mDNS _adisk._tcp), servidor WebDAV nativo en Go (RFC 4918), servidor SFTP (OpenSSH internal-sftp con chroot) y compartición por enlace temporal (/s/{token}) con contraseña, caducidad y ZIP al vuelo para carpetas.

### v1.12.0 — Espejo automático del SO al añadir discos, reposo SATA por defecto, sesión única, usuario admin editable y JecoNAS Finder integrado en Sync (`MINOR` · RN104 · x86-64 · 2026-12-03)

- Espejo automático del SO en RN104 (/dev/md0 y /dev/md1) al añadir o formatear discos SATA nuevos desde el panel, creando la tabla GPT de 3 particiones y evitando desalineaciones o pérdida de redundancia; borrado seguro de particiones de datos libres (sdX3).
- Reposo de discos SATA (hdparm -S 60 = 5 min) activado por defecto en nuevas instalaciones, desbloqueo previo de APM (-B 127), notificación de errores reales y configuración de journald en RAM + smartd -n standby para no despertar los discos.
- Seguridad de acceso: aviso con credenciales iniciales (admin/password) en el primer arranque, detección de sesión activa en otro dispositivo (con diálogo para cerrarla antes de entrar) y cambio de nombre de usuario administrador desde el Asistente (sincronizado con Linux/SSH/Samba).
- Modo Desarrollo: confirmación automática de descarga de .log antes de ejecutar Reinstalar Sistema o Factory Reset; columna Serie renombrada a S/N y limpieza de textos residuales 1.9.1.
- Diseño responsive (<1100 px) en barra superior y RustDesk, y corrección de las bahías SATA en modo --mock.
- JecoNAS Sync y JecoNAS Finder (Windows): motor de descubrimiento compartido integrado como pestaña Buscar NAS, botón Detectar en la red y acceso en bandeja, instancia única (CreateMutexW) trayendo al frente la ventana existente en ambas apps, y ventana inicial de Sync sin scroll.

### v1.11.1 — Modo Desarrollo v2 en Consola y Logs y optimización de Servicios, Shares y Almacenamiento en RN104 (`PATCH` · RN104 · x86-64 · 2026-11-29)

- Modo Desarrollo trasladado a AVANZADO -> Consola y Logs: activación directa en 1 clic sin pedir ruta de Escritorio, registro continuo listo para descargar bajo demanda y diálogo automático para descargar el .log antes de detenerlo, reiniciar, apagar o actualizar firmware.
- Optimización de velocidad en RN104 (telemetría de log real): GET /api/services unifica las 17 consultas systemd en una sola llamada (~5 s -> ~0,3 s) y GET /api/shares consulta SMB/NFS/FTP/Rsync en lote (~2,4 s -> ~0,2 s sin falsos errores en el log).
- Almacenamiento y Sesiones sin lecturas duplicadas: GET /api/storage comparte una sola lectura lsblk y una sola comprobación btrfs scrub status por volumen, y GET /api/sessions/active omite smbstatus cuando Samba está detenido.

### v1.11.0 — Optimización CPU RN104, Cliente DDNS Nativo, Diagnóstico Internet RustDesk, Selector Visual de Carpetas, Historial de Avisos y Unificación de Marca JecoNAS (`MINOR` · RN104 · x86-64 · 2026-11-29)

- Optimización drástica de CPU en RN104 (hasta ~76% -> ~3-5% en reposo con el panel abierto): consultas systemctl unificadas en una sola llamada, caché en memoria de 25 s para bahías/puertos/apps invalidada en tiempo real, lectura única lsblk(), smartctl en segundo plano con TTL de 180 s (sin picos cada 60 s) y sondeo ligero al ver INICIO -> Procesos.
- Cliente DDNS nativo ligero en RED -> DDNS (DuckDNS, Cloudflare DNS, Dynu, No-IP y Webhook HTTPS) con detección de IP pública WAN bajo demanda, aceptación automática del dominio DDNS en HTTPS (421) y rellenado en 1 clic en RustDesk, WireGuard y JecoNAS Mirror.
- RustDesk preparado para Internet: selector de modo de acceso (Internet DDNS / WireGuard VPN / LAN), aviso automático de IP privada, diagnóstico «Comprobar acceso externo» (DNS vs WAN, puertos 21115-21117, alerta CGNAT y nota NAT Hairpinning) y test TCP en directo desde JecoNAS-RustDesk-Setup.exe.
- Selector visual de carpetas del NAS (📂 Examinar) reutilizable en JecoNAS Sync (Ruta en el NAS), JecoNAS DLNA, Shares, Copias de Seguridad, Botón USB y Apps (navegación por volúmenes y creación de carpetas).
- Nuevo historial persistente de notificaciones (🔔 Avisos en barra superior con contador por severidad y filtros) y agrupación automática de toasts consecutivos idénticos (×N), además de «Ocultar 0% CPU» activo por defecto en el monitor de procesos.
- Corrección del error JS «Cannot set properties of null» en la vista previa del LCD frontal y limpieza de versiones residuales.
- Unificación completa de marca: JecoNAS OS, JecoNAS Finder, JecoNAS Sync (con migración transparente de configuraciones previas de Windows), JecoNAS Mirror y JecoNAS DLNA.

### v1.10.0 — Asistente de Configuración Inicial, Modo Desarrollo, Auto-Configurador RustDesk + QR, App JecoBackUp Drive nativa y corrección Factory Reset RN104 (`MINOR` · RN104 · x86-64 · 2026-11-29)

- Asistente de Configuración Inicial unificado de 5 pasos (RN104 y x86-64): cambio obligatorio de contraseña admin, hostname, zona horaria/NTP, red (DHCP o IP fija), almacenamiento (Single/JBOD/RAID y montaje existente) y alertas; relanzable desde Avanzado → Sistema y Config.
- Modo Desarrollo con registro en vivo (navegador + NAS): oculta contraseñas/tokens automáticamente, escribe en tiempo real en tu Escritorio por HTTPS (Edge/Chrome), permite anotar pasos manuales y descargar un .log diagnóstico unificado.
- Auto-configurador de clientes RustDesk: descarga JecoNAS-RustDesk-Setup.exe personalizado en 1 clic (instala si falta y aplica ID/Relay/clave automáticamente), copia de cadena --config y código QR para móvil Android/iOS.
- Interfaz renovada y corrección de gráficas: arreglo de Tráfico Red y E/S Discos (KB/s → MB/s → GB/s + IOPS), pestaña COMPARTIDO renombrada a SHARES, Explorador de Archivos movido a ALMACENAMIENTO y particiones internas del sistema (/dev/md0 y /dev/md1) separadas en el desplegable Particiones del sistema.
- RN104 Factory Reset nativo en initrd (sin cuelgues en /init.netgear ni fallos por spin-up SATA) y preservación explícita de entradas Btrfs en /etc/fstab al usar OS Reinstall.
- Herramientas Windows mejoradas: JecoNAS-Finder.exe con tamaño inicial compacto (840×460 redimensionable), JecoBackUp Drive como aplicación de escritorio independiente (960×640) con selector de carpetas nativo inmediato y exclusiones temporales por defecto (*.tmp, *.temp, ~$*, *~, *.bak, etc.), además de refuerzo explícito Samba (server min protocol = SMB2).
- Monitor de procesos en vivo (INICIO → Procesos CPU/RAM) con consumo instantáneo de CPU %, carga (Load Avg), RAM, hilos de kernel ([md0_raid1], [btrfs-transacti]) y acceso directo desde la gráfica de CPU, junto con adelgazamiento del rootfs RN104 (sin docs/man/locales extra).

### v1.9.1 — Correcciones de arranque SMB/Almacenamiento, puertos externos, gráficas con ejes e IOPS, iconos Windows y Ping en Finder (`PATCH` · RN104 · x86-64 · 2026-11-28)

- Servicios de compartición (SMB/NFS/FTP/Rsync), SSH y SAI desactivados por defecto al primer arranque (sin carpeta compartida fantasma 'data' en shares.json cuando aún no existe volumen).
- Almacenamiento inteligente en RN104 y x86-64: los discos inicializados crean directamente la partición 3 para datos (/dev/sd*3), y el panel detecta automáticamente espacio libre sin particionar al final de discos del sistema para crear el RAID/JBOD sin errores.
- Resumen del sistema (INICIO) renovado: tarjetas compactas de bahías SATA + fila de puertos externos físicos (eSATA, USB 2.0 Frontal y USB 3.0 #1/#2), gráficas con ejes X (tiempo en s) e Y con auto-escala KB/s → MB/s → GB/s, IOPS de lectura/escritura en discos, y tarjeta LCD movida únicamente a su subpestaña dedicada.
- Actualización Online (GitHub) y Actualización Offline Manual colocadas lado a lado en Avanzado → Actualizaciones.
- Asistente web initrd del RN104 mejorado con favicon propio, consola de progreso con scroll fluido sin saltos al actualizarse y aviso de reinicio con botón al panel.
- Herramientas Windows (JecoNAS-Finder.exe y JecoBackUpDrive-Setup.exe + bandeja del sistema) con iconos propios embebidos, keepalive SSE en Finder y nuevo monitor Ping continuo (ICMP + sondeo TCP del panel) para seguir reinicios en vivo.

### v1.9.0 — JecoNAS Finder LAN, Kernel 6.18.65-rn104, Asistente de discos nuevos en initrd y mejoras UI (`MINOR` · RN104 · x86-64 · 2026-11-28)

- Nuevo descubridor de red local (UDP 57750 + mDNS _jeconas._tcp.local) y utilidad portátil JecoNAS-Finder.exe para Windows con apertura directa del Panel, carpetas Samba (\\IP) y detección incluso en modo instalador.
- Kernel RN104 actualizado a Linux 6.18.65-rn104 (LTS) y rootfs ARM sincronizado con las últimas actualizaciones de seguridad y sistema base de Debian 13.8.
- Initrd inteligente en ReadyNAS RN104: auto-instalación en discos vírgenes, mini-asistente web en http://<IP> (con re-escaneo hot-plug y confirmación de borrado) si hay particiones ajenas, agrupación por Array UUID y asimilación segura del espejo md0 antiguo sin perder datos, además de soporte para Factory Default físico y usuario Transmission.
- Mejoras UI y seguridad: doble confirmación de contraseña nueva (si está oculta), favicon NAS propio + título dinámico 'JecoNAS OS <ver> | <host>', subida manual de firmware con botón compacto, versión +armhf/+amd64 en Actualización Online, reordenación de Avanzado (1.ª Consola y Logs, 2.ª Actualizaciones y Firmware) y barra superior más limpia sin contador de sesión.
- Documentación completa y paquete ligero de Recuperación USB para ReadyNAS RN104 (docs/RECUPERACION-USB-RN104.md y JecoNAS-1.9.0-RN104-USB-Recovery.zip).

### v1.8.0 — Transmission 4.1.4 (BitTorrent) y auditoría de seguridad profunda (RN104 + x86-64) (`MINOR` · RN104 · x86-64 · 2026-11-28)

- Nueva app modular Transmission 4.1.4 (.japp con 0 KB en NAND) para ReadyNAS RN104 (armhf sin NEON) y PC x86-64 (amd64), con instalación 1-clic online desde paquetes Debian 13 verificados por SHA-256 o subida offline .japp.
- Servicio systemd aislado bajo usuario dedicado transmission:users (UMask=0002 para compatibilidad directa con Samba), ProtectSystem=strict, Nice=10, MemoryMax configurable dinámicamente y aplicación automática de chattr +C (NOCOW) en descargas sobre Btrfs.
- Subpestaña Transmission en Apps estilo AirDC++: acceso directo a la WebUI oficial, puerto Web/RPC (9091) y puerto P2P (51413 TCP/UDP + UPnP) configurables, carpetas de descargas completas/incompletas/vigilada (.torrent) y preservación de ajustes avanzados de settings.json.
- Auditoría profunda de seguridad: verificación criptográfica fail-closed contra SHA256SUMS.txt en descargas online de firmware, bloqueo de redirecciones HTTP inseguras o a IPs locales/privadas en descargas .deb/.japp, validación previa de enlaces simbólicos y limpieza atómica de temporales.

### v1.7.0 — Actualizador online directo desde GitHub Releases (Jecocha/JecoNAS) (`MINOR` · RN104 · x86-64 · 2026-11-28)

- Nuevo bloque Actualización Online en Avanzado → Actualizaciones y Firmware: comprueba la última Release pública en GitHub (Jecocha/JecoNAS), muestra notas de la versión y permite descargar en streaming el paquete compatible (.img en RN104, .jup en x86-64).
- Verificación criptográfica automática contra SHA256SUMS.txt, lista blanca HTTPS anti-SSRF de dominios GitHub y validación completa de cabecera 16 KB, MD5/csums.md5 y límites NAND (RN104) o manifest.json + ELF64 (x86-64) antes de preparar la instalación.
- Progreso en tiempo real tanto en el bloque de firmware como en el Centro de Tareas y pantalla LCD.

### v1.6.3 — Idioma español y rutas de recursos en AirDC++ (`PATCH` · RN104 · x86-64 · 2026-11-28)

- AirDC++ configura dcppboot.xml con LocalMode=0, ResourcePath y TempPath dentro de su carpeta persistente en el volumen de datos (<ConfigDir>/Language y <ConfigDir>/tmp), evitando el error 'es-ES.xml: No such file or directory' bajo ProtectSystem=strict.
- En el arranque tras actualizar, jeconas-panel regenera dcppboot.xml, ajusta permisos a airdcpp:airdcpp y reinicia airdcppd si estaba habilitado.
- Rutas de scripts auxiliares actualizadas a la estructura JecoNAS OS/.
- [x86-64] Port oficial a PC x86-64 (amd64) sobre Debian 13 (Kernel 6.12 LTS): instalador híbrido BIOS+UEFI (JecoNAS-1.6.3-amd64.iso), paquete ligero de actualización offline (JecoNAS-1.6.3-amd64.jup), versionado SemVer 2.0 (+amd64 / +armhf), detección dinámica de discos (OS vs Datos), NICs y protección de md0.

### v1.6.2 — Automontaje Btrfs fiable tras actualizar, timeout de sesión configurable (5 min) y progreso en Tareas (`PATCH` · RN104 · 2026-11-28)

- Automontaje Btrfs tras actualizaciones reforzado: jeconas-mount-btrfs reintenta hasta 15 veces tras mdadm/udev/btrfs scan, se preserva /etc/mdadm/mdadm.conf y /etc/fstab explícitamente en el initrd y jeconas-panel respalda/restaura mounts.json en arranque.
- Tiempo de inactividad de sesión configurable o desactivable desde Avanzado → Sistema y Config (por defecto 5 min), con sincronización real /api/session/ping sin falsos cierres mientras trabajas.
- Centro de Tareas con barra de progreso y porcentaje (%) en tiempo real para desinstalación/instalación/subida de paquetes .japp, subida de firmware y tareas en curso.

### v1.6.1 — Corrección: inactividad de sesión y temporizador de actualización (`PATCH` · RN104 · 2026-11-27)

- Cierre de sesión por inactividad reescrito: reloj independiente del polling, compartido entre pestañas y comprobado cada segundo y al volver a la pestaña; ya no se salta con la clave por defecto.
- Contador visible 'SESIÓN mm:ss' en la barra superior (rojo en los 2 últimos minutos) y aviso en el login al cerrar por inactividad.
- Pantalla de actualización calibrada al RN104 real: corte de red a los ~14–15 s y panel accesible a los ~240 s.

### v1.6.0 — Interfaz estilo WinBox, IPv6 rescate en arranque, Changelog integrado y adopción SemVer (`MINOR` · RN104 · 2026-11-27)

- Rediseño de la interfaz con menú lateral izquierdo colapsable estilo MikroTik WinBox y tarjetas organizadas en pestañas con indicadores de estado.
- Apps modulares (.japp) no instaladas ocultas hasta instalarse, botón Desinstalar en la cabecera de cada app y carga instantánea de volúmenes vía /proc/mounts.
- Bonding (bond0) y Modo Bridge (br0) unificados en una única tarjeta mutua; configuraciones desactivadas (Router, PPPoE, Bonding/Bridge, Drive, DLNA, Alertas, RTC, SAI) ocultas por defecto.
- IPv6 desactivado por defecto en eth0/eth1/bond0/br0 con rescate automático temporal en arranque si tras 18 s hay enlace pero no llega IPv4 real (sin interferencia con IP Fallback DHCP).
- Preservación efectiva de /etc/machine-id y /etc/nut en actualizaciones (evita cambios de IP DHCP) y limpieza de machine-id/claves SSH en instalaciones limpias.
- Redirección automática de /admin y /admin/ hacia /, overlay de actualización calibrado (~14 s corte de red, 5–6 min proceso completo) y visor Changelog integrado en Actualizaciones y Firmware.

### v1.5.0 — Gestor modular .japp (0 KB en NAND) y RustDesk Server propio (`MINOR` · RN104 · 2026-11-27)

- Gestor de paquetes modulares (.japp) instalado exclusivamente en el volumen de datos: instalación 1-clic online verificada por SHA-256 + ELF ARMv7 o subida offline sin consumir flash NAND.
- Extracción de AirDC++ Web Client 2.14.0 fuera del rootfs base (~11 MiB ahorrados en root.tlz) conservando usuario y configuración previa.
- Integración de RustDesk Server 1.1.16 (hbbs + hbbr) compatible con Armada 370 sin NEON, usuario aislado, límite MemoryMax y clave pública Ed25519 obligatoria (-k _).
- Descarga directa de JecoBackUpDrive-Setup.exe embebido desde la tarjeta de JecoBackUp Drive.

### v1.4.0 — Modo Bridge L2 (br0) y Modo Router completo (NAT + Firewall WAN + DHCP LAN) (`MINOR` · RN104 · 2026-11-27)

- Nuevo Modo Bridge L2 (br0) para unir eth0 ↔ eth1 en el mismo segmento de red con STP opcional y exclusión mutua respecto a Bonding y Router.
- Nuevo Modo Router completo entre WAN (ppp0/eth0/eth1) y LAN: NAT nftables, firewall stateful bloqueando entradas WAN al NAS, servidor DHCP LAN integrado en systemd-networkd, Reenvío de Puertos (DNAT) y lista de clientes LAN/DHCP.
- Servicio temprano jeconas-router.service para aplicar reglas nftables y forwarding antes de levantar las interfaces de red.

### v1.3.0 — JecoDLNA, CA HTTPS local, alertas instantáneas al móvil y cierre de sesión 30 min (`MINOR` · RN104 · 2026-11-27)

- Servidor multimedia JecoDLNA (UPnP AV) nativo en Go para Smart TVs, VLC y Kodi con mínimo consumo de RAM (~2 MB).
- Autoridad Certificadora HTTPS local descargable (jeconas-ca.crt) para eliminar el aviso de sitio no seguro en Edge/Chrome sobre IP local.
- Notificaciones instantáneas por Telegram, Discord y ntfy, mantenimiento automático SMART semanal + Btrfs Scrub mensual y restaurador visual de versiones (.jbd-versions).
- Cierre automático de sesión tras 30 minutos de inactividad real sin renovación por sondeos de gráficas ni barra superior.

### v1.2.1 — Auditoría de seguridad profunda (15 correcciones en NAS y cliente Windows) (`PATCH` · RN104 · 2026-11-26)

- Protección anti DNS Rebinding y CSRF/Origin en JecoBackUp Drive (cliente Windows 127.0.0.1:47890) y validación estricta de rutas anti Path Traversal.
- Endurecimiento de handlers HTTP raw del NAS, desinstalador Windows corregido y ampliación de la batería de tests Go con detector -race.

### v1.2.0 — JecoBackUp Drive (PC ↔ NAS + ShareSync NAS ↔ NAS), progreso de subida FW y LCD Mostrar (`MINOR` · RN104 · 2026-11-26)

- Lanzamiento de JecoBackUp Drive con sincronización bidireccional/copia/descarga, versionado automático, exclusiones y cliente nativo Windows (JecoBackUpDrive-Setup.exe).
- ShareSync HTTPS entre dos NAS JecoNAS con verificación de huella TLS.
- Botón Mostrar inmediato por pantalla del carrusel LCD y ventana de progreso en tiempo real al subir imágenes .img.

### v1.1.0 — Automontaje Btrfs JBOD, LEDs SATA automáticos, IP Fallback DHCP y Centro de Tareas (`MINOR` · RN104 · 2026-11-26)

- Servicio jeconas-mount-btrfs.service para escanear dispositivos y montar volúmenes Btrfs multi-disco tras udev.
- Barra superior de CPU/RAM/Uptime en tiempo real cada 3 s, IP Fallback automática en DHCP tras pérdida de servidor DHCP y corrección de enlaces 169.254.x.x.
- LEDs frontales de bahías SATA automáticos con parpadeo por actividad I/O, pantalla personalizada en LCD y modal de Centro de Tareas.

### v1.0.2 — Flasheador NAND web propio en initrd con progreso en pantalla LCD (`PATCH` · RN104 · 2026-11-26)

- Actualización offline directa desde el panel web escribiendo kernel (mtd2), initrd (mtd3) y root.tlz preservando configuraciones del usuario.
- Progreso detallado en 2 líneas en la pantalla LCD frontal 2×16 durante extracción y flasheo.

### v1.0.1 — Compatibilidad SMB Windows 11, WS-Discovery/mDNS y sincronización RTC con PC (`PATCH` · RN104 · 2026-11-26)

- Ajuste map to guest = Never cuando no hay recursos invitados para login directo desde Windows 11 sin error 0xc05d0003.
- Enlace explícito WS-Discovery y mDNS/Bonjour en interfaz LAN y botón Sincronizar con este PC grabando hora en RTC hardware.

### v1.0.0 — Lanzamiento inicial JecoNAS (Debian 13 Trixie + Kernel 6.18 LTS) (`MAJOR` · RN104 · 2026-11-26)

- Sistema operativo propio basado en Debian 13 (trixie armhf) y Linux 6.18 LTS para NETGEAR ReadyNAS RN104 (Armada 370), reemplazando ReadyNAS OS 6 / Frontview.
- Panel web único en Go con almacenamiento Btrfs/mdadm, SMART, snapshots, copias, SMB/NFS/FTP/Rsync, red (bond0, PPPoE, WireGuard VPN), SAI/NUT, RTC ISL12057, LCD 2×16 y consola web.

</details>

<!-- CHANGELOG:END -->
