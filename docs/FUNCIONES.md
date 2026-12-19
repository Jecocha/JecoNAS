# Catálogo Completo de Funciones — JecoNAS OS v1.16.3

JecoNAS OS es un sistema operativo NAS completo, ligero y orientado a la privacidad basado en **Debian 13 (Trixie)** con panel web propio en Go + HTML/JS/CSS sin frameworks pesados, disponible para:

- **NETGEAR ReadyNAS RN104 (`armhf`):** Kernel Linux 6.18 LTS (Marvell Armada 370 1.2 GHz mononúcleo, 512 MB RAM, flash NAND con límites `kernel <= 4 MiB`, `initrd.gz <= 4 MiB`, `root.tlz <= 92 MiB`).
- **Servidores / PCs `x86-64` (`amd64`):** ISO arrancable BIOS + UEFI con instalador automático RAID 1 / 1 disco / interactivo y paquete de actualización offline `.jup`.

---

## 1. Inicio (Dashboard) y Monitorización

- **Resumen en tiempo real:** Uso de CPU, memoria RAM, swap (`zram0` prio `100` + RAID swap prio `10`), tiempo encendido (*uptime*), nombre de host, arquitectura/plataforma y versión SemVer (`1.16.3+armhf` / `1.16.3+amd64`).
- **Indicador de sesión inactiva (`#top-idle`):** Cuenta atrás visible en la barra superior con cierre automático de sesión según el tiempo configurado.
- **Monitor de recursos histórico (`En vivo`, `1 h`, `6 h`, `24 h`):** Gráficas de actividad CPU (%), RAM/Swap (%), tráfico de red (RX/TX por interfaz o total LAN), E/S de discos y volúmenes (KB/s e IOPS) y temperaturas (CPU + discos HDD/NVMe).
- **Estado de volúmenes y RAID:** Barras de capacidad, nivel RAID, alerta visual en **Inicio** si `/dev/md0` o `/dev/md1` está degradado, estado de discos y lista dinámica de apps/servicios instalados.
- **Pantalla LCD y botones físicos (RN104):** Carrusel configurable de pantallas (nombre, IP, temperaturas con separación real `CPU:` vs `HD:`, capacidad de volúmenes, snapshots, reloj), brillo/contraste y modo reposo.
- **Avisos y notificaciones:** Registro persistente de eventos (firmware nuevo detectado, alertas RAID/SMART/UPS, reinicios/apagados), con contador en barra superior.
- **Overlay de tareas y energía:** Bloqueo visual durante tareas críticas (`modal-task-lock`) y durante reinicio/apagado (`sawDown` + `AbortController` + recarga automática).
- **Diseño adaptable:** Interfaz web en español compatible con escritorio y móvil (incluyendo Chrome en Android).

---

## 2. Almacenamiento y Archivos

- **Discos y Volúmenes unificados:**
  - Gestión de discos SATA/NVMe, tablas GPT (`sgdisk`), estado SMART, temperatura (`drivetemp`/`nvme`) y pruebas SMART cortas/largas bajo demanda o programadas.
  - Creación de volúmenes **Single, JBOD, RAID 1, RAID 5, RAID 6 y RAID 10** sobre **Btrfs** (con respuesta homogénea `"ok": true`).
  - Ampliación de volúmenes Btrfs multi-disco, eliminación con borrado completo de superbloques Btrfs y limpieza automática de shares huérfanos.
  - Detección y gestión de volúmenes no-Btrfs (`ext4`, `exFAT`, `NTFS`) con validaciones explícitas antes de ejecutar operaciones exclusivas de Btrfs.
- **Operaciones Btrfs:**
  - **Scrub** manual, cancelación (`HTTP 400` si ya terminó) y programación periódica.
  - **Balance** manual y cancelación (`HTTP 400` si no hay balance activo).
  - **Snapshots** manuales (solo lectura o lectura/escritura), borrado y programación (`hourly`, `daily`, `weekly`, `monthly`) con retención configurable.
  - **Cuotas Btrfs** y control de espacio.
- **Soporte SSD / TRIM:** Ejecución manual de `fstrim` con respuesta clara `HTTP 400` cuando se intenta sobre HDD mecánicos sin soporte `DISCARD`.
- **Reposo de discos mecánicos (HDD Spindown):** Montaje `/dev/md0` con `noatime,nodiratime,commit=600`, writeback `600 s`, omisión de lecturas `drivetemp` en discos en standby y configuración de tiempo de reposo por unidad.
- **Explorador web de archivos:** Navegación, creación de carpetas, subida/descarga, renombrado, borrado, selector visual de carpetas (*Examinar*) y papelera de reciclaje con purga configurable.
- **Copias de seguridad (Backup):** Tareas locales, hacia USB y remotas `rsync` con revalidación de rutas y bloqueo de enlaces simbólicos (`EvalSymlinks` / `Lstat`) en ejecución.

---

## 3. Compartido (Shares) y Protocolos

- **Gestión de carpetas compartidas (Shares):** Creación, edición, permisos por usuario/grupo, cuotas, papelera y eliminación segura.
- **SMB / Samba:** Acceso compartido Windows/macOS/Linux, gestión de claves por usuario con bloqueo explícito de `root` y cuentas del sistema (`UID < 1000` / `nobody`).
- **NFS:** Exportación de carpetas con parada automática de `rpcbind.socket`, `rpcbind.service` y `nfs-blkmap.service` al deshabilitar NFS.
- **FTP / FTPS (`vsftpd`):** Servidor FTP configurable con control de usuarios y modo pasivo.
- **WebDAV (HTTPS):** Acceso directo HTTP/WebDAV protegido con `O_NOFOLLOW`, verificación de archivos regulares y límite de tamaño en `GET`/`COPY`.
- **SFTP (OpenSSH):** Chroot seguro por usuario, validación de propiedad de `ChrootDirectory` y generación automática de hostkeys (`ssh-keygen -A`) tras *Factory Reset*.
- **Rsync Daemon:** Módulo `rsyncd` con autenticación por usuario y limpieza automática de secretos en *OS Reinstall*.
- **Time Machine:** Compartición compatible con copias de seguridad de macOS sobre SMB.
- **Enlaces públicos temporales (`/s/`):** Compartición de archivos o carpetas con caducidad, contraseña opcional (PBKDF2-SHA256), *rate-limit* y límite de descargas (`HEAD` y continuaciones `Range > 0` no consumen el contador; `bytes=0-` no permite bypass).

---

## 4. Red, Acceso Remoto y Seguridad

- **Interfaces de red:** Detección dinámica de interfaces físicas (`eth*`, `enp*`, `eno*`, `ens*`, `enx*` en RN104 y `x86-64`), configuración DHCP IPv4 o IP estática, DNS, MTU y desactivación IPv6 por defecto.
- **Agregación de enlaces (Bonding), Bridge y Router:** Creación de `bond0`, `br0`, modo router NAT (`nftables`) y cliente **PPPoE** con VLAN opcional.
- **Rutas estáticas:** Alta y borrado (con confirmación) persistente en red.
- **Redirecciones del router (UPnP / NAT-PMP):** Gestión de puertos expuestos y confirmación al eliminar redirecciones.
- **Firewall integrado (`nftables`):** Reglas de entrada/salida, bloqueo/desbloqueo de IPs (con confirmación) y tabla dedicada `inet jeconas_fw`.
- **WireGuard VPN:** Gestión de interfaz, pares, claves y códigos QR con interfaz completamente en español.
- **DDNS nativo:** Soporte para DuckDNS y proveedores personalizados con validación SSRF y ocultación de tokens.
- **Puertos del panel:** Personalización de puertos HTTP/HTTPS con comprobación de colisiones.
- **Certificados TLS / HTTPS:**
  - CA local autogenerada (`jeconas-ca.crt`) con detección automática de cambios de IP LAN y emisión dinámica sin SNI.
  - Emisión/renovación automática **ACME / Let's Encrypt** no bloqueante (sin retener `acmeMu` durante validaciones externas).
- **Autenticación y control de acceso:**
  - Asistente inicial (*Setup Wizard*), cambio obligatorio de clave por defecto, cookies `HttpOnly` + `SameSite`, protección CSRF en API.
  - **2FA / TOTP** opcional y recuperación segura de clave admin (código de un solo uso consumido atómicamente bajo mutex).
  - Bloqueo de cierre con `Escape` en modales obligatorios (`modal-admin-pass`, `modal-setup-wizard`, `modal-task-lock`, `modal-login`, overlay de energía).
  - Diálogos de confirmación explícitos para todas las acciones destructivas o críticas.

---

## 5. Usuarios

- **Cuentas de usuario:** Alta, edición, cambio de contraseña, permisos por share, activación/desactivación de acceso SMB y eliminación.
- **Usuario administrador:** Renombrado configurable, cambio de contraseña y política de inactividad.
- **Protección de cuentas del sistema:** Bloqueo explícito de `root`, `nobody`, `airdcpp`, `transmission` y `nut` en operaciones Samba.

---

## 6. Aplicaciones Integradas

- **JecoNAS Sync (PC ↔ NAS):**
  - Sincronización bidireccional, copia o descarga de carpetas seleccionadas con historial de versiones interno, exclusiones por patrón y verificación SHA-256 en subida y bajada.
  - Token de dispositivo con prefijo `jn_` (almacenado solo como hash SHA-256).
  - Estado en tiempo real (`LastSeen`/`LastIP`) guardado en RAM/tmpfs (`/run/jeconas/drive-status.json`) sin reescribir `drive.json` en NAND.
  - Versión de cliente desacoplada (`SyncClientVersion` + `/usr/share/jeconas/JecoNAS-Sync-Setup.version`), eliminando bucles de actualización falsa.
- **JecoNAS Mirror (NAS ↔ NAS):**
  - Replicación programable o manual entre dos servidores JecoNAS (bidireccional, copia o descarga).
  - **Pinning TLS SHA-256 obligatorio** (*fail-closed* si falta huella o no coincide) y límites de lectura en respuestas/streams.
- **JecoNAS DLNA (UPnP AV):**
  - Servidor multimedia ligero sin transcodificación para Smart TVs y reproductores, con validación de colisión de puertos, *rollback* si falla el *bind* y cabeceras HTTP de seguridad.
- **RustDesk Server (hbbs / hbbr):**
  - Servidor propio de escritorio remoto con descarga de auto-configurador Windows personalizado al vuelo (IP/dominio y clave pública) y diagnóstico de conectividad.
- **Transmission:** Cliente BitTorrent opcional.
- **AirDC++ Web Client:** Cliente DC++ opcional.
- **Servidor PXE / iPXE (`wimboot`):** Arranque por red con subida de imágenes ISO desde la interfaz.

---

## 7. Energía y Hardware

- **Control de energía:** Reinicio y apagado seguro con overlay bloqueante (`sawDown`), Wake-on-LAN (WOL) y programación horaria.
- **Control térmico y ventilador (RN104 GMT G762):** Curva térmica proporcional por software (`pwm1_enable = 1`, 70–255 según CPU + HDD) persistente en `fan.json`.
- **SAI / UPS (NUT):** Autodetección de SAI USB, monitorización de batería/carga, apagado controlado y preservación de permisos `0750 root:nut` en `/etc/nut` tras actualizaciones.
- **Alertas por correo (SMTP):** Notificaciones ante eventos críticos con protección frente a sobrescritura concurrente (`alertCfgMu`).

---

## 8. Avanzado y Mantenimiento

- **Consola y Logs (Modo Desarrollo):** Terminal web y visor de logs (`#modal-devlog` con `z-index` prioritario y cierre con `Escape`).
- **Actualizaciones del sistema base (Debian Trixie APT):** Política automática `auto-security` por defecto, bloqueo de kernel/U-Boot RN104 (`99-jeconas-no-kernel`), búsqueda manual, instalación de parches y limpieza de caché; `01-jeconas-nodoc` preserva locales `es*`/`en*` sin `90jeconas-nodoc`.
- **Actualizaciones de firmware JecoNAS:**
  - **Online (GitHub Releases):** Comprobación manual o programada, descarga con verificación `SHA256SUMS.txt` (*fail-closed* si falta) + `MD5` + `csums.md5`.
  - **Offline (`.img` / `.jup`):** Subida en streaming (límite 128 MiB ARM / 64 MiB amd64), limpieza de imagen *staged* previa y opción de descartar con confirmación.
- **Historial de cambios (Changelog SemVer):** Desplegable que muestra la última versión por defecto.
- **Servicios (`systemd`):** Listado, inicio, parada, reinicio, habilitación y deshabilitación en español con confirmación para `stop`/`disable`.
- **Backup y restauración de configuración:** Exportación/importación `.tar.gz` con invalidación automática de cachés y recarga de servicios tras restaurar (sin sobrescribir `staged_update.tar.gz`).
- **Restablecimiento de fábrica y Reinstalación del OS:**
  - **OS Reinstall:** Preserva volúmenes de datos Btrfs y limpia configuraciones de red/apps/seguridad (`firewall.*`, `wireguard.json`, `wg.json`, `panel-ports.json`, `ports.json`, `rsyncd.secrets`, `/etc/wireguard/*.conf`).
  - **Factory Reset:** Limpia por completo los discos SATA fijos (excluyendo USB extraíbles `removable=1`) y deja el NAS en `firstBoot: true`.

---

## 9. Recuperación, Boot Menu LCD e Instaladores

- **Boot Menu LCD nativo en `initrd` (RN104, sin modificar U-Boot):**
  - Activación **exclusiva** con el botón físico **Backup** (`KEY_COPY=133`), tanto mantenido al encender (`EVIOCGKEY`) como pulsado durante los `2,5 s` iniciales; temporizadores `CLOCK_MONOTONIC` precisos.
  - 7 opciones: `1: Normal`, `2: Rescate Web`, `3: Vol Read-Only`, `4: OS Reinstall`, `5: Factory Reset` (confirmación 5 s con Backup), `6: USB Recovery`, `7: Reset Admin` (confirmación 5 s con Backup).
- **Instalador web de rescate `initrd` (`jeconas-initrd-web`):**
  - Solo acepta clientes de subredes LAN privadas, protegido con token CSRF, timeouts de lectura/escritura y lectura POST completa.
  - Excluye automáticamente dispositivos USB extraíbles (`removable=1`) al listar y al inicializar discos.
  - Consola de rescate Telnet en puerto 23 y descubrimiento UDP `57750`.
- **USB Recovery (RN104):** Kit `RN104-USB-Recovery.zip` con comprobación estricta de binarios antes de borrar NAND, espera a `/dev/ubi0_0` y verificación de errores en `flash_erase`/`nandwrite`/`mount`/`cp`.
- **Instalador `x86-64` (ISO BIOS + UEFI):**
  - Modos Interactivo, Auto RAID 1 dinámico (detecta los 2 primeros discos fijos sin depender de `sda`/`sdb`, partición `16 GiB /` ext4 + resto `/data` btrfs + EFI al final en GPT, GRUB y ESP redundantes) y Auto 1 disco.
  - Soporte de arranque `Read-Only` (`ro-volumes`) igual que RN104.

---

## 10. Clientes Windows Oficiales (v1.16.3)

- **JecoNAS Finder (`JecoNAS-Finder.exe`):** Descubrimiento LAN (UDP `57750` + mDNS) mostrando modelo, plataforma, versión exacta y estado (incluyendo modo Instalador), apertura de panel web (HTTP/HTTPS según modo), Ping y apertura de SMB mediante `%SystemRoot%\System32\rundll32.exe` con control de errores.
- **JecoNAS Sync (`JecoNAS-Sync-Setup.exe`):** Cliente de bandeja con ventana única, buscador Finder integrado (sin `onclick` inline), verificación SHA-256 en descargas, reseteo de estado ante errores en `syncAllPairs`, auto-actualizador sincronizado sin bucles falsos y limpieza automática de `JecoNAS-Sync-Setup-update.exe` al iniciar.
- **JecoNAS RustDesk Setup (`JecoNAS-RustDesk-Setup.exe`):** Auto-configurador seguro con directorio temporal aleatorio (`os.MkdirTemp`), creación exclusiva (`O_EXCL`), verificación de tamaño, SHA-256 (`digest` oficial de GitHub) y firma Authenticode (`WinVerifyTrust`, fallo cerrado), más diagnóstico TCP de `hbbs`/`hbbr`.
