# JecoNAS OS

> **Proyecto desarrollado íntegramente con Antigravity (IA)** bajo la dirección, requisitos y pruebas en hardware real de **@Jecocha**. Todo el sistema —backend en Go, interfaz web, scripts de ensamblaje, initrd/kernel, cliente Windows y documentación— ha sido diseñado, programado y verificado asistido por IA.

**JecoNAS OS** es un sistema NAS completo y ligero basado en **Debian 13 (Trixie)** con un panel web único escrito en Go e inspirado en **MikroTik WinBox**, pensado como reemplazo limpio de sistemas propietarios pesados (sin Frontview, `readynasd` ni Apache).

---

## Plataformas soportadas

| Plataforma | Versión | Base Linux | Artefacto | Características clave |
|---|---|---|---|---|
| **NETGEAR ReadyNAS 104** (`armhf`) | `1.6.3+armhf` | Debian 13 + Kernel `6.18.63-jeconas` | `JecoNAS-<ver>-arm.img` | 512 MB RAM, 128 MB NAND (límites estrictos: `kernel ≤ 4 MiB`, `initrd.gz ≤ 4 MiB`, `root.tlz ≤ 92 MiB`), cabecera `.img` fija `7.0.0` + `jeconas::version`, pantalla LCD frontal HD44780, LEDs SATA y botón de copia USB. |
| **PC / Servidor `x86-64`** (`amd64`) | `1.6.3+amd64` | Debian 13 + Kernel `6.12 LTS` | `JecoNAS-<ver>-amd64.iso` / `.jup` | Instalador híbrido BIOS + UEFI (`.iso`) y paquetes ligeros offline de actualización del panel (`.jup`) con validación `manifest.json`, SHA-256 y binario ELF64. |

---

## Características principales

### Almacenamiento y Copias de Seguridad
- **Btrfs y RAID MDADM:** creación y gestión de volúmenes `Single`, `JBOD` nativo Btrfs, `RAID0/1/5/6/10` y protección automática de arrays del sistema (`md0` / `md1`) en backend y UI.
- **Automontaje persistente tras actualizaciones:** `jeconas-mount-btrfs.service`, respaldo/restauración de `/etc/fstab` y `/etc/mdadm/mdadm.conf`, más respaldo redundante `/etc/jeconas/mounts.json`.
- **Mantenimiento y Snapshots:** instantáneas manuales y programadas (`systemd` timer), Btrfs `scrub` / `balance`, monitorización **SMART**, control de reposo (`hdparm` spindown) y tareas de copia (`local`, disco USB o Rsync remoto).

### Red, Router y VPN
- **Interfaces dinámicas y modos avanzados:** IPv4 estática/DHCP (con IP de rescate si no hay servidor DHCP), IPv6 desactivado por defecto con rescate automático temporal al arrancar si falta IPv4.
- **Bonding (`bond0`) / Modo Bridge L2 (`br0`):** conmutación mutua con VLANs o enlace hacia Switch/PC.
- **Modo Router completo + PPPoE:** salida WAN directa (incluyendo etiquetado VLAN 802.1Q para ONT de fibra), NAT + Firewall `nftables`, reenvío de puertos (DNAT) y servidor DHCP LAN integrado.
- **WireGuard VPN:** gestión completa de interfaces, pares, claves y exportación de configuración + código QR para clientes.

### Compartido, Explorador y Apps Modulares
- **Servicios de red:** Samba (`SMB` compatible con Windows 11 + Papelera de red `.recycle` + WS-Discovery/mDNS), `NFS`, `FTP (vsftpd)` y `Rsync`, además de Explorador Web de archivos integrado.
- **JecoBackUp Drive:** sincronización bidireccional PC ↔ NAS con cliente Windows nativo (`JecoBackUpDrive-Setup.exe`), historial de versiones `.jbd-versions` y replicación NAS ↔ NAS (*ShareSync*).
- **JecoDLNA:** servidor multimedia DLNA/UPnP integrado en Go sin dependencias externas.
- **Gestor modular de paquetes `.japp` (0 KB en NAND):** instala aplicaciones directamente en tu volumen de datos (con verificación SHA-256 + ELF ARMv7 y `ProtectSystem=strict`):
  - **AirDC++ Web Client 2.14.0** (con `dcppboot.xml` en almacenamiento persistente para idioma español `es-ES.xml` y descargas).
  - **RustDesk Server 1.1.16** (`hbbs` + `hbbr` propio con cifrado Ed25519).

### Seguridad, Hardware y Administración
- **HTTPS con CA local (`jeconas-ca.crt`):** elimina avisos de certificado autofirmado en navegadores al instalar la raíz local.
- **Sesión segura:** hashing PBKDF2-SHA256, protección CSRF (`X-JN` + `Sec-Fetch-Site`), control de fuerza bruta y cierre por inactividad configurable/desactivable (por defecto **5 minutos**) compartido entre pestañas.
- **Centro de Tareas y Changelog integrado:** barra de progreso y porcentaje (`%`) en vivo por etapas + historial SemVer multi-plataforma (`RN104` / `x86-64`).
- **Alertas y Hardware:** notificaciones por Email (SMTP), Telegram, Discord o `ntfy` (SMART, RAID, cortes SAI/UPS, intentos de login); soporte para SAI (`NUT`), reloj RTC (`hwclock`), ventilador, LEDs y LCD frontal en el RN104.

---

## Estructura del repositorio

```text
├── build.sh                  # Compilación completa del firmware RN104 (.img)
├── build-amd64.sh            # Compilación completa x86-64 (.iso + .jup)
├── config.env                # Versión (JN_VERSION), límites NAND y rutas RN104
├── config-amd64.env          # Configuración de compilación x86-64
├── CHANGELOG.md              # Historial generado desde panel/web/changelog.json
├── NOTAS-RN104-SYNC.md       # Notas de sincronización compartida RN104 <-> x86-64
├── kernel/                   # Configuración Linux 6.18 RN104 y parche ATAGS/FDT
├── drive-client/             # Cliente de escritorio e instalador Windows (JecoBackUp Drive)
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
  go build -trimpath -ldflags "-s -w -X main.Version=1.6.3" -o jeconas-panel-arm .
cd .. && bash scripts/03-rootfs-assemble.sh && bash scripts/04-package-img.sh
```

### Compilar imagen y actualización x86-64 (`amd64`)
```bash
./build-amd64.sh
```

---

## Versionado y Descargas

- **Esquema SemVer 2.0:** `MAJOR.MINOR.PATCH+armhf` (RN104) y `MAJOR.MINOR.PATCH+amd64` (PC x86-64). En las imágenes `.img` del RN104 la cabecera interna conserva la versión fija de compatibilidad `7.0.0` (para permitir la migración directa desde ReadyNAS OS 6.10.10 sin error de versión anterior) mientras que `jeconas::version` y el sistema muestran la versión real (`1.x.x`).
- **Descargas binarias:** los archivos compilados (`.img` de RN104, `.iso` / `.jup` de x86-64, instalador Windows `.exe` y paquetes `.japp`) se publican en la sección **[Releases](../../releases)** de este repositorio junto con su `SHA256SUMS.txt`.
- **Historial completo:** consulta [CHANGELOG.md](CHANGELOG.md).
