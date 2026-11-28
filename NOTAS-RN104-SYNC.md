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
- **Para `x86-64`**: tras re-compilar `jeconas-panel-amd64` con `-X main.Version=1.7.0` y actualizar `config-amd64.env`, ya funcionará la comprobación y descarga directa de `.jup` desde GitHub Releases.
- **Para `Github`**: cuando el usuario indique subir la v1.7.0, recordar añadir también `CHANGELOG.md` actualizado y los artefactos `1.7.0` + `SHA256SUMS.txt`.

## 5. Ramas en GitHub (`main`, `rn104`, `amd64`)
- `main`: rama principal compartida con las mejoras comunes y el código unificado.
- `rn104`: rama específica del firmware ReadyNAS RN104 (`armhf`).
- `amd64`: rama específica para PC/servidor `x86-64` (`.iso` y `.jup`).
- En `/home/phenom/jeconas-1.0.0/` mantener `main` checked out para no pisar el trabajo de la conversación paralela, actualizando y haciendo push a `rn104` / `amd64` según corresponda.
