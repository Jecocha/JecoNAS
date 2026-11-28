# Notas de sincronización para el firmware RN104 (`armhf`)

Durante el port de JecoNAS 1.6.3 a `x86-64` (`amd64`), se han adoptado convenciones oficiales compartidas y mejoras en `/home/phenom/jeconas-1.0.0/panel/` que aplican también al **ReadyNAS RN104**:

## 1. Convención oficial de versiones SemVer 2.0 (`+armhf` / `+amd64`)
- **Versión base (`config.env`)**: mantener `JN_VERSION="1.6.3"` limpia (`MAJOR.MINOR.PATCH`, sin `-arm` ni sufijos de letra).
- **Formato de texto único**: usar metadatos de compilación SemVer 2.0 **`1.6.3+armhf`** (RN104) y **`1.6.3+amd64`** (PC x86-64), lo cual no altera el orden de comparación SemVer.
  - Ya implementado en el código Go compartido (`panel/system.go` → `fullVersion()`, enviado en `/api/session` y `/api/home`, y mostrado en `#top-version`, `#sys-version` y `#chg-current-badge`).
  - **Nota para RN104**: en la próxima compilación de la rama RN104 (`scripts/03-rootfs-assemble.sh` / `04-package-img.sh`), si queréis que `/etc/os-release` y `/etc/motd` del RN104 coincidan también en consola, usad `VERSION="${JN_VERSION}+armhf"` y `PRETTY_NAME="JecoNAS ${JN_VERSION}+armhf (Debian 13 trixie)"` (sin tocar `JN_HDR_VERSION="7.0.0"` ni la cabecera `.img`, que siguen siendo `"arm"` / `"7.0.0"`).
- **Artefactos por plataforma**:
  - **RN104**: `JecoNAS-<ver>-arm.img` (subida NAND en panel).
  - **PC x86-64**: `JecoNAS-<ver>-amd64.iso` (instalador BIOS+UEFI) + `JecoNAS-<ver>-amd64.jup` (paquete ligero de actualización offline en panel).

## 2. Changelog multi-plataforma (`panel/web/changelog.json` y `scripts/gen-changelog.py`)
- Añadido `"platforms": ["rn104"]` / `["rn104", "amd64"]` en cada release de `changelog.json` para pintar chips **`RN104`** / **`x86-64`** en el visor del panel y la columna `Plataformas` en `CHANGELOG.md`.
- Al añadir nuevas versiones compartidas o de RN104 en `changelog.json`, incluir `"platforms": ["rn104"]` (o `["rn104", "amd64"]`).

## 3. Mejoras compartidas ya aplicadas en `panel/` (código ARM + amd64)
1. **Botón `Refrescar` en Almacenamiento** (`panel/web/index.html`): añadido en **`ARRAYS RAID (MDADM)`** y **`VOLÚMENES DE ARCHIVOS BTRFS`**.
2. **Protección de arrays del sistema (`md0` / `md1`)** (`panel/storage.go`, `panel/web/app.js`): `isSystemArray()` oculta `Eliminar` y bloquea `Marcar Fallido` / `Retirar` en `Miembros`.
3. **Etiqueta `HDD` vs `SSD`** (`panel/web/app.js`): muestra `HDD` en discos rotacionales cuando `rpm === 0`.
4. **Actualizaciones y Reinstalación separadas por plataforma** (`panel/advanced.go`, `panel/web/index.html`, `panel/web/app.js`):
   - **RN104 (`armhf`)** conserva 100% intactos su flasheador `.img` NAND y tarjetas `OS Reinstall` / `Factory Reset`.
   - **PC (`amd64`)** acepta paquetes `.jup`, oculta `OS Reinstall / Factory Reset` de NAND y bloquea `POST /api/system/reset`.

## Estado del repo RN104
- `config.env`, `build.sh` y `scripts/00..05` **no se han modificado**.
- **Pendiente para la rama RN104**: actualizar `HOME_URL="https://github.com/jeconas"` → `HOME_URL="https://github.com/Jecocha/JecoNAS"` en `scripts/03-rootfs-assemble.sh:487` (las referencias de `x86-64` en `scripts/amd64-01-payload.sh` y `panel/advanced.go` ya están actualizadas).
- `go test -race ./...`, `go vet ./...` y `/home/phenom/jeconas-1.0.0/panel/jeconas-panel-arm` ya están compilados y actualizados; en la conversación del RN104 solo falta regenerar el `.img` (`./build.sh` o `03` + `04`) cuando queráis empaquetar estos cambios.

## 4. Actualizador Online desde GitHub Releases (v1.7.0)
- **Versión subida a `1.7.0` (MINOR)** en `config.env`, `panel/web/index.html` y `panel/web/changelog.json` (`platforms: ["rn104", "amd64"]`).
- **Nuevo módulo compartido `panel/fw_online.go`** + rutas `/api/firmware/online`, `/api/firmware/online/check`, `/api/firmware/online/download` (soporta `armhf` -> `.img` y `amd64` -> `.jup` con verificación contra `SHA256SUMS.txt`).
- **Completado en `x86-64` (1.7.0+amd64)**:
  - Corregido en `panel/fw_online.go` el staging PC para descargar y validar `.jup` sin depender de `.pc-up-staging` inexistente (`verifyPCUpdateArchive(tmpPath, "")`) y adaptados los textos PC en `index.html` / `app.js`.
  - Recompilado también `jeconas-panel-arm` (`v1.7.0`) y pasados los 20 tests Go con `-race` + `go vet`. *(Nota para RN104: `panel/fw_online.go` ahora solo corrigió la rama `platformName() != "rn104"`; `jeconas-panel-arm` ya quedó recompilado con ello).*
  - Archivados `JecoNAS-1.6.3-amd64.iso` y `JecoNAS-1.6.3-amd64.jup` en `firmware/historico/`.
  - Generados y verificados:
    - `firmware/JecoNAS-1.7.0-amd64.iso` (`962M`, BIOS+UEFI, SHA-256: `d59090754840a392b762d849b6b932c2fd9778db32c343c3d4f1f02c62f9911c`)
    - `firmware/JecoNAS-1.7.0-amd64.jup` (`7.4M`, SHA-256: `32892ed491a89be28c9428cc6d75c8daa8361e7ed451a9cfd5d14a179c2f4a18`)
- **Para `Github`**: siguiendo la separación por conversaciones, no se ha hecho `git commit` / `git push` ni Release `v1.7.0` desde aquí. Todos los artefactos `1.7.0` (`-arm.img`, `-amd64.iso`, `-amd64.jup`), `CHANGELOG.md` y el fix de `fw_online.go` están listos para que la conversación de `Github` haga commit/push y publique la Release `v1.7.0` con `SHA256SUMS.txt`.

## 5. Ramas en GitHub (`main`, `rn104`, `amd64`)
- `main`: rama principal compartida con las mejoras comunes y el código unificado.
- `rn104`: rama específica del firmware ReadyNAS RN104 (`armhf`).
- `amd64`: rama específica para PC/servidor `x86-64` (`.iso` y `.jup`).
- Desarrollo centralizado (core + RN104 + x86-64 + GitHub) en una única conversación, manteniendo `apps/` en la conversación dedicada a `.japp`.

## 6. Release unificada `v1.8.0` (`1.8.0+armhf` y `1.8.0+amd64`)
- **Contenido:** Actualizador online GitHub Releases *fail-closed* (`SHA256SUMS.txt` obligatorio cuando está publicado, bloqueo anti-SSRF/HTTP en descargas `.deb`/`.japp`), app modular **Transmission 4.1.4** (`armhf` sin NEON + `amd64`) con `User=transmission`, `ProtectSystem=strict` y `chattr +C` Btrfs, y auditoría profunda (`21/21` tests Go `-race` PASS + prueba en vivo en `JecoNAS-775`).
- **SHA-256 finales verificados (`v1.8.0`):**
  - `JecoNAS-1.8.0-arm.img` (`93,077,504` B): `a91818f08486fbc5bff1e961daba65787d7c3c925f8bd6d356b271e001b4de7a`
  - `JecoNAS-1.8.0-amd64.iso` (`1,008,730,112` B): `6938cc8103d6aa331ca53d653eb83607a2db13bfc97d574da697a2cdad19dd2e`
  - `JecoNAS-1.8.0-amd64.jup` (`7,694,988` B): `08775d80d977327a64362111543f2e7b7ab1a8d6909d48213cbc5a7572dea479`
  - `JecoBackUpDrive-Setup.exe` (`8,575,488` B): `553c63d3023aa610da4f5c037230226214ec8d6dca9e7516be583fe5a2f8d679`
  - `airdcpp-2.14.0-armhf.japp` (`14,620,430` B): `d8729ac6be3aa7ee0b3137359e7bd45f7f3e2bf3ab4cbf67cdded791c6ecc370`
  - `rustdesk-server-1.1.16-armhf.japp` (`5,060,396` B): `add19c56663e4c03bca72bab2e7a957289df6c0aec1dea3a84114da73f0dec2e`
  - `transmission-4.1.4-armhf.japp` (`1,860,162` B): `141d81d70ccf6e5bd68baeacc01b75a309b5c526dae597f389cdf055cd190881`
  - `transmission-4.1.4-amd64.japp` (`2,454,952` B): `cd413c3dfc9ff344974c4932a956972ccd1ee269442b767ab9df7ab755ed1d76`

## 7. Release unificada `v1.9.0` (`1.9.0+armhf` y `1.9.0+amd64`)
- **Novedades clave:** `JecoNAS Finder` (UDP `57750` + mDNS `_jeconas._tcp.local` + `JecoNAS-Finder.exe`), Kernel RN104 `6.18.65-rn104` + paquetes Debian 13.8 actualizados, asistente web/auto-inicialización en `initrd` y asimilación segura de `md0` por `Array UUID`, guía USB Recovery, favicon NAS + título dinámico, doble confirmación de clave, botón compacto de firmware manual, `+armhf`/`+amd64` en Actualización Online, reordenación de `Avanzado` y topbar sin contador de sesión.
- **SHA-256 finales verificados (`v1.9.0`):**
  - `JecoNAS-1.9.0-arm.img` (`92,114,944` B): `011c82b374afd14fdd425e89ea8568b6b63ec3e6464d309600e481391c361c47`
  - `JecoNAS-1.9.0-amd64.iso` (`1,008,730,112` B): `8fcaaba9489536d4779773abc2ba12e7708e185a57b5bcbe8edd34c72cd24ee1`
  - `JecoNAS-1.9.0-amd64.jup` (`7,698,644` B): `29511477cac90de2007296443dded3d463cdcda72c638338fb27c09635769f3c`
  - `JecoNAS-1.9.0-RN104-USB-Recovery.zip` (`5,890,423` B): `bbaa80045065a34a653268c6d336f64a18f73cb73f766daf139d4d194bc80b0e`
  - `JecoNAS-Finder.exe` (`6,165,504` B): `d8fd662b7bb38473edd33f2d784acaa056acef18de011c5a9b3675b8cb4e299f`
  - `JecoBackUpDrive-Setup.exe` (`8,575,488` B): `553c63d3023aa610da4f5c037230226214ec8d6dca9e7516be583fe5a2f8d679`
  - `airdcpp-2.14.0-armhf.japp` (`14,620,430` B): `d8729ac6be3aa7ee0b3137359e7bd45f7f3e2bf3ab4cbf67cdded791c6ecc370`
  - `rustdesk-server-1.1.16-armhf.japp` (`5,060,396` B): `add19c56663e4c03bca72bab2e7a957289df6c0aec1dea3a84114da73f0dec2e`
  - `transmission-4.1.4-armhf.japp` (`1,860,162` B): `141d81d70ccf6e5bd68baeacc01b75a309b5c526dae597f389cdf055cd190881`
  - `transmission-4.1.4-amd64.japp` (`2,454,952` B): `cd413c3dfc9ff344974c4932a956972ccd1ee269442b767ab9df7ab755ed1d76`
