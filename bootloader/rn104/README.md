# JecoNAS U-Boot para NETGEAR ReadyNAS RN104 (Armada 370 / MV88F6710-A1)

Port de **Mainline U-Boot** validado en hardware real **NETGEAR ReadyNAS RN104** (arranque en frío desde 0 V por NAND flash, compatibilidad total con `mtd1` / `u-boot-env`, pantalla LCD HD44780, ventilador `g762`, red `eth0`/`eth1`, USB 2.0/3.0 y arranque completo de Linux 6.18.65 + JecoNAS OS).

## Base upstream

- **Repositorio:** `https://source.denx.de/u-boot/u-boot.git`
- **Commit base:** `3257d2b37be49c8570b31c0f56adfef15671f76b` (`U-Boot 2027.01-rc3`)

## Contenido

- `patches/0001-armada370-rn104-upstream-fixes.patch` — parche con las modificaciones sobre archivos upstream.
- `board-files/` — archivos nuevos de la placa (`board/netgear/rn104/`, `configs/netgear_rn104_defconfig`, `arch/arm/dts/armada-370-netgear-rn104-u-boot.dtsi`, `include/configs/netgear_rn104.h`), listos para superponer sobre el árbol upstream.
- `tools/fix_kwb_nand.py` — realinea la cabecera `kwbimage` v1 de NAND a `headersz = srcaddr = 0x014000` (requisito de Marvell BootROM 1.08).
- `tools/kwboot_win/main.go` — utilidad nativa de Windows (sin dependencias externas) para recuperación por UART TTL con `kwboot` (`115200 8N1`).

## Los 5 fallos upstream corregidos (Armada 370 / RN104)

1. **`drivers/timer/orion-timer.c`:** reloj de entrada incorrecto en Armada 370 (asumía 25 MHz en lugar de `NBCLK / 32 = 18.75 MHz`).
2. **`drivers/i2c/mvtwsi.c`:** faltaba `ndelay(tick * 2)` (`t_BUF`) en `twsi_stop()`.
3. **`drivers/mtd/nand/raw/pxa3xx_nand.c` + DTSI:** faltaba `{ 0xf1ad, 8, 8, &timing[0] }` (Hynix H27U1G8F2BTR-BC 128 MiB) en `builtin_flash_types[]`; además, `marvell,nand-keep-config;` mantenía el tamaño de página de 1024 B del BootROM.
4. **`arch/arm/mach-mvebu/cpu.c`:** `setup_usb_phys()` (2 canales en A370) y `GE0_PUP_EN | GE1_PUP_EN` estaban restringidos a `CONFIG_ARMADA_XP`, bloqueando USB 2.0 (`usb start` / `orion-ehci`) y dejando `eth0` PHY `addr 0` sin respuesta en arranque en frío desde 0 V.
5. **`board/netgear/rn104/rn104.c` (`bootargs`):** `cpuidle-armada-370` bloquea el arranque de Linux en `deferred_probe_initcall`; se añade `cpuidle.off=1` al `bootargs` por defecto.

## Requisito de Marvell BootROM 1.08 (`.kwb` NAND)

`mkimage` alinea `srcaddr` a 256 bytes (`ALIGN(headersz, 256)`), lo que produce `BootROM: Bad header`. Para que BootROM 1.08 arranque desde NAND:

- `headersz` y `srcaddr` **deben** valer ambos `0x014000` (alineación 2 KiB / 4 KiB).
- Rellenar con ceros el hueco `headersz_orig..0x14000`.
- Mantener `nandpagesz = 0x0000` y recalcular el checksum de 8 bits en el byte `0x1f`.

Ejecutar `python3 tools/fix_kwb_nand.py u-boot-rn104.kwb` tras generar la imagen con `mkimage`.

## Compilación

> [!IMPORTANT]
> Este repositorio **no** incluye el binario propietario de entrenamiento DDR3 (`binary.0`). Debe extraerse de una copia de seguridad propia de `mtd0` de fábrica de un RN104.

Plantilla `kwbimage-nand.cfg`:

```text
VERSION 1
BOOT_FROM nand
NAND_BLKSZ 0x20000
NAND_BADBLK_LOCATION 0x1
BINARY binary.0 0x0000005b 0x00000000
```

Plantilla `kwbimage-uart.cfg`:

```text
VERSION 1
BOOT_FROM uart
DEBUG 1
BINARY binary.0 0x0000005b 0x00000000
```

Pasos (con `arm-linux-gnueabihf-gcc`):

```bash
git checkout 3257d2b37be49c8570b31c0f56adfef15671f76b
git apply /ruta/a/bootloader/rn104/patches/0001-armada370-rn104-upstream-fixes.patch
cp -r /ruta/a/bootloader/rn104/board-files/* .

export ARCH=arm
export CROSS_COMPILE=arm-linux-gnueabihf-
make netgear_rn104_defconfig
make -j$(nproc)

./tools/mkimage -T kwbimage -a 0x00800000 -e 0x00800000 -n kwbimage-nand.cfg -d u-boot.bin u-boot-rn104.kwb
python3 /ruta/a/bootloader/rn104/tools/fix_kwb_nand.py u-boot-rn104.kwb

./tools/mkimage -T kwbimage -a 0x00800000 -e 0x00800000 -n kwbimage-uart.cfg -d u-boot.bin u-boot-rn104-uart.kwb
```

## Recuperación por UART TTL (Windows)

```powershell
go build -o kwboot_win.exe ./tools/kwboot_win
.\kwboot_win.exe --verify u-boot-rn104-uart.kwb
.\kwboot_win.exe COM3 u-boot-rn104-uart.kwb
```

Conectar el adaptador UART TTL 3.3 V (`115200 8N1`, sin VCC) antes de encender el NAS. `kwboot_win` espera el `NAK` limpio del BootROM (pausa 100 ms + purga RX + espera de `NAK` fresco) antes de iniciar XMODEM.

## Seguridad hardware (RN104)

- **Nunca** tocar `GPIO1 BIT(28)` (`MPP60`, `gpio-poweroff`, activo-bajo): corta la alimentación inmediatamente.
- **Nunca** borrar ni sobrescribir `mtd1` (`u-boot-env`): contiene `ethaddr`, `eth1addr`, `SerialNum` y `UUID` únicos de la unidad.
- Verificar siempre `cmp.b` byte a byte antes de ejecutar `reset` tras escribir `mtd0`.
