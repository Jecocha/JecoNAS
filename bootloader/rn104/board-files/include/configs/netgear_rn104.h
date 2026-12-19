/* SPDX-License-Identifier: GPL-2.0+ */
#ifndef _CONFIG_NETGEAR_RN104_H
#define _CONFIG_NETGEAR_RN104_H

#define CFG_I2C_MVTWSI_BASE0		MVEBU_TWSI_BASE

#define RELOCATION_LIMITS_ENV_SETTINGS \
	"fdt_high=0x10000000\0" \
	"initrd_high=0x10000000\0"

#include "mv-common.h"

#ifndef CONFIG_XPL_BUILD

#define CFG_EXTRA_ENV_SETTINGS \
	RELOCATION_LIMITS_ENV_SETTINGS \
	"kernel_addr_r=0x02000000\0" \
	"ramdisk_addr_r=0x03000000\0" \
	"fdt_addr_r=0x01000000\0" \
	"loadaddr=0x02000000\0" \
	"console=console=ttyS0,115200\0" \
	"mtdids=nand0=pxa3xx_nand-0\0" \
	"mtdparts=mtdparts=pxa3xx_nand-0:0x180000(u-boot),0x20000(u-boot-env),0x600000(uImage),0x400000(minirootfs),-(ubifs)\0" \
	"bootcmd_legacy=nand read 0x02000000 0x200000 0x600000; nand read 0x03000000 0x800000 0x400000; bootm 0x02000000 0x03000000 0x01000000\0" \
	"bootcmd_ubi=ubi part ubifs; ubifsmount ubi0:rootfs; ubifsload 0x02000000 kernel; ubifsload 0x03000000 initrd.gz; bootm 0x02000000 0x03000000 0x01000000\0"

#endif /* CONFIG_XPL_BUILD */

#endif /* _CONFIG_NETGEAR_RN104_H */
