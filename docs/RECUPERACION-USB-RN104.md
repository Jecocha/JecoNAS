# Recuperación por USB para NETGEAR ReadyNAS RN104 (JecoNAS OS)

Esta guía explica cómo recuperar un **NETGEAR ReadyNAS RN104** si la flash NAND (`kernel`, `initrd.gz` o `root.tlz`) ha quedado dañada o quieres restaurar JecoNAS OS desde un pendrive USB usando el cargador oficial **USB Recovery** de NETGEAR.

> **Seguridad ante todo:** el entorno generado por `scripts/05-make-usb-recovery.sh` (y empaquetado en `JecoNAS-<version>-RN104-USB-Recovery.zip`) **no formatea tus discos ni sobreescribe `/dev/mtd0` (U-Boot)**. Solo reescribe las particiones de sistema en la NAND (`mtd2` kernel, `mtd3` initrd y volumen `ubifs` `root.tlz`) y preserva tu array de datos.

---

## 1. Qué necesitas
1. Un pendrive USB de **entre 512 MB y 32 GB** formateado en **FAT32** (tabla de particiones **MBR**).
2. Dos descargas de la última [Release de JecoNAS](https://github.com/Jecocha/JecoNAS/releases):
   - `JecoNAS-<ver>-RN104-USB-Recovery.zip` (~6 MB — contiene `uImage-recovery`, `initrd-recovery.gz` parcheado con salida LCD y `NTGR_USBBOOT_INFO.txt`).
   - `JecoNAS-<ver>-arm.img` (~89 MB — la imagen completa del firmware para RN104).

---

## 2. Preparar el pendrive USB
1. Formatea el pendrive en **FAT32** con esquema **MBR** (en Windows, clic derecho → Formatear → `FAT32`).
2. Descomprime el contenido de `JecoNAS-<ver>-RN104-USB-Recovery.zip` directamente en la **raíz** del pendrive.
3. Copia el archivo `JecoNAS-<ver>-arm.img` a la **raíz** del pendrive y **renómbralo** a **`ReadyNASOS-7.0.0-arm.img`** *(el recovery oficial busca `ReadyNASOS-*.img` que coincida con la cabecera interna `7.0.0`)*.

La raíz del pendrive debe quedar exactamente con estos **4 archivos**:
```text
X:\
├── uImage-recovery
├── initrd-recovery.gz
├── NTGR_USBBOOT_INFO.txt
└── ReadyNASOS-7.0.0-arm.img
```

---

## 3. Ejecutar la recuperación en el ReadyNAS RN104
1. **Apaga completamente** el ReadyNAS RN104 y desconecta otros pendrives USB.
2. Conecta el pendrive FAT32 en el **puerto USB frontal** (o uno trasero USB 2.0/3.0; se recomienda el frontal o el USB 2.0 trasero superior si el BIOS USB 3.0 falla con algún pendrive).
3. **Mantén pulsado el botón físico `Backup`** (el botón situado debajo del puerto USB frontal) y, **sin soltarlo**, pulsa el botón **Power** para encender el NAS.
4. Mantén pulsado **`Backup` durante ~5 segundos** hasta que en la pantalla LCD aparezca **`Boot Menu`** o **`USB Recovery`** / **`TFTP Boot`**, y entonces **suelta el botón `Backup`** *(en el modo USB Recovery de este paquete arrancará directamente sin exigir pulsar más teclas)*.
5. Sigue el progreso en la **pantalla LCD**:
   - Cargará `uImage-recovery` y `initrd-recovery.gz` desde el pendrive.
   - Verificará la integridad de `ReadyNASOS-7.0.0-arm.img` (`MD5 Payload` + `csums.md5`).
   - Flasheará `kernel`, `initrd.gz` y `root.tlz` en la NAND (`mtd2`/`mtd3`/`ubi0_0`).
   - Cuando el proceso termine, retirará las marcas temporales y **apagará o reiniciará** el NAS automáticamente (tarda ~2–4 minutos).
6. Retira el pendrive USB y enciende el NAS con normalidad.

---

## 4. ¿Y si además metes discos nuevos o sin partición `/dev/md0`?
Desde **JecoNAS OS v1.9.0**, si arrancas el RN104 con discos nuevos o discos sin partición `/dev/md0`:
- Con **discos completamente vírgenes**, el `initrd` crea automáticamente el espejo de sistema `/dev/md0` (4 GiB) e instala `root.tlz` sin intervención.
- Con **discos que ya tenían particiones ajenas**, nunca borra tus datos: asigna IP por DHCP, anuncia el equipo en **`JecoNAS-Finder.exe`**, y levanta un **asistente web temporal en `http://<IP>`** (más Telnet `:23`) para que revises los discos e inicies la instalación limpia solo si marcas la confirmación.

---

## 5. Regenerar el USB Recovery desde las fuentes
En WSL / Linux dentro del repositorio `jeconas-1.0.0`:
```bash
# Requiere los binarios oficiales de Netgear en "JecoNAS OS/usbrecovery.v2.0.T14.support/arm/"
# y haber compilado previamente JecoNAS-<ver>-arm.img con ./build.sh
bash scripts/05-make-usb-recovery.sh
```
Generará los archivos listos en `JecoNAS OS/RECUPERACION-JECONAS/`.
