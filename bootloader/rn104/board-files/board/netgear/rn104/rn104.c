// SPDX-License-Identifier: GPL-2.0+
/*
 * NETGEAR ReadyNAS RN104 (Marvell Armada 370 / MV6710)
 * JecoNAS v2.0.0 U-Boot Port (Phase 2: Cold-boot hardware init)
 */

#include <config.h>
#include <dm/uclass.h>
#include <env.h>
#include <event.h>
#include <fdt_support.h>
#include <i2c.h>
#include <init.h>
#include <miiphy.h>
#include <phy.h>
#include <linux/delay.h>
#include <linux/libfdt.h>
#include <linux/string.h>
#include <stdio.h>
#include <asm/global_data.h>
#include <asm/io.h>
#include <asm/arch/cpu.h>
#include <asm/arch/soc.h>

DECLARE_GLOBAL_DATA_PTR;

#define RN104_FDT_ADDR		0x01000000
#define RN104_FDT_BUFSZ		0x00010000

#define RN104_I2C_RTC_ADDR	0x68
#define RN104_I2C_G762_ADDR	0x3e
#define RN104_I2C_PCA9554_ADDR	0x23

#define GPIO_DATA_IN_POL_OFF	0x0c
#define GPIO_DATA_IN_OFF	0x10

#define RN104_BACKUP_BTN_BIT	BIT(20) /* MPP52 on GPIO1, active-low */

int board_early_init_f(void)
{
	static const u32 rn104_mpp_ctrl[9] = {
		0x11111111, /* MPP  0.. 7: uart0, i2c0, vdd, ge0 */
		0x11111111, /* MPP  8..15: ge0 */
		0x22222111, /* MPP 16..23: ge0, mdio, ge1 */
		0x02222222, /* MPP 24..31: ge1, gpio */
		0x11111110, /* MPP 32..39: gpio(32), NAND/devbus(33..39) */
		0x01111111, /* MPP 40..47: NAND/devbus(40..46), gpio(47) */
		0x00000000, /* MPP 48..55: gpio (HDD detect 48..51, backup btn 52, LCD) */
		0x00000000, /* MPP 56..63: gpio (LCD, poweroff 60, pwr btn 62, backup led 63) */
		0x00000000, /* MPP 64..65: gpio (power led 64, reset btn 65) */
	};
	int i;

	for (i = 0; i < ARRAY_SIZE(rn104_mpp_ctrl); i++)
		writel(rn104_mpp_ctrl[i], MVEBU_MPP_BASE + (i * 4));

	/*
	 * Ensure raw input polarity on GPIO1/GPIO2 matches between cold boot
	 * and RAM chainload. NEVER touch GPIO1_DATA_OUT_EN_CTRL bit 28 (mpp60,
	 * active-low gpio-poweroff) or board power cuts immediately.
	 */
	writel(0, MVEBU_GPIO1_BASE + GPIO_DATA_IN_POL_OFF);
	writel(0, MVEBU_GPIO2_BASE + GPIO_DATA_IN_POL_OFF);

	/* Turn on LCD backlight (MPP53 = GPIO1 bit 21, active-low).
	 * Do NOT touch bit 28 (MPP60 = gpio-poweroff). */
	clrbits_le32(MVEBU_GPIO1_BASE + 0x00, BIT(21));
	clrbits_le32(MVEBU_GPIO1_BASE + 0x04, BIT(21));

	return 0;
}

int board_init(void)
{
	gd->bd->bi_boot_params = mvebu_sdram_bar(0) + 0x100;
	return 0;
}

static void rn104_i2c_hw_init(void)
{
	struct udevice *dev;
	u8 val;
	int ret, i;

	/* ISL12057 RTC (0x68): set reg 0x0e bit 2 if clear (matches stock 0x2738c) */
	ret = i2c_get_chip_for_busnum(0, RN104_I2C_RTC_ADDR, 1, &dev);
	if (ret) {
		printf("RN104: warn: ISL12057 (0x%02x) unavailable (0x%08x)\n",
		       RN104_I2C_RTC_ADDR, ret);
	} else {
		val = 0;
		ret = dm_i2c_read(dev, 0x0e, &val, 1);
		if (ret != 0) {
			printf("RN104: warn: ISL12057 read reg 0x0e failed (0x%08x)\n",
			       ret);
		} else if (!(val & 0x04)) {
			ret = dm_i2c_reg_write(dev, 0x0e, val | 0x04);
			if (ret != 0)
				printf("RN104: warn: ISL12057 write reg 0x0e failed (0x%08x)\n",
				       ret);
		}
	}

	/* G762 fan controller (0x3e): reg 0x00 = 0x5a, reg 0x05 |= 0x03 (matches stock 0x27b30) */
	ret = i2c_get_chip_for_busnum(0, RN104_I2C_G762_ADDR, 1, &dev);
	if (ret) {
		printf("RN104: warn: G762 (0x%02x) unavailable (0x%08x)\n",
		       RN104_I2C_G762_ADDR, ret);
	} else {
		ret = dm_i2c_reg_write(dev, 0x00, 0x5a);
		if (ret != 0)
			printf("RN104: warn: G762 write reg 0x00 failed (0x%08x)\n",
			       ret);
		ret = dm_i2c_reg_write(dev, 0x01, 0x5a);
		if (ret != 0)
			printf("RN104: warn: G762 write reg 0x01 failed (0x%08x)\n",
			       ret);
		val = 0;
		ret = dm_i2c_read(dev, 0x05, &val, 1);
		if (ret != 0) {
			printf("RN104: warn: G762 read reg 0x05 failed (0x%08x)\n",
			       ret);
		} else {
			ret = dm_i2c_reg_write(dev, 0x05, val | 0x03);
			if (ret != 0)
				printf("RN104: warn: G762 write reg 0x05 failed (0x%08x)\n",
				       ret);
		}
	}

	/*
	 * PCA9554 GPIO expander (0x23): staggered HDD spin-up & SATA LEDs
	 * (exact match to stock 0x273f0..0x274cc & 0x27de0..0x27e38).
	 */
	ret = i2c_get_chip_for_busnum(0, RN104_I2C_PCA9554_ADDR, 1, &dev);
	if (ret) {
		printf("RN104: warn: PCA9554 (0x%02x) unavailable (0x%08x)\n",
		       RN104_I2C_PCA9554_ADDR, ret);
		return;
	}

	ret = dm_i2c_reg_write(dev, 0x03, 0x00);
	if (ret != 0)
		printf("RN104: warn: PCA9554 config write failed (0x%08x)\n",
		       ret);

	u32 gpio1_in = readl(MVEBU_GPIO1_BASE + GPIO_DATA_IN_OFF);
	u8 bay_mask = (gpio1_in >> 16) & 0x0f; /* MPP48..51, active-low present */
	u8 final_out = 0xf0;
	int hdd_cnt = 0;

	for (i = 0; i < 4; i++) {
		if (bay_mask & BIT(i))
			final_out |= BIT(3 - i); /* empty bay: LED off (active-low) */
		else
			hdd_cnt++; /* present: LED on (0) */
	}

	u8 cur_out = 0;
	int cur_ret = dm_i2c_read(dev, 0x01, &cur_out, 1);
	if (cur_ret != 0)
		printf("RN104: warn: PCA9554 read reg 0x01 failed (0x%08x)\n",
		       cur_ret);

	if (hdd_cnt > 2 && cur_ret == 0 && (cur_out & 0x0f) == 0x0f) {
		int s;

		ret = dm_i2c_reg_write(dev, 0x01, 0x3f);
		if (ret != 0)
			printf("RN104: warn: PCA9554 group 0 write failed (0x%08x)\n",
			       ret);
		printf("RN104: Staggered HDD power-on (%d drives), waiting 7s...", hdd_cnt);
		for (s = 7; s > 0; s--) {
			printf(" %d", s);
			mdelay(1000);
		}
		puts("\n");
		ret = dm_i2c_reg_write(dev, 0x01, final_out);
		if (ret != 0)
			printf("RN104: warn: PCA9554 final write failed (0x%08x)\n",
			       ret);
	} else {
		ret = dm_i2c_reg_write(dev, 0x01, final_out);
		if (ret != 0)
			printf("RN104: warn: PCA9554 output write failed (0x%08x)\n",
			       ret);
		printf("RN104: HDD bays detected: %d (pca9554=0x%02x)\n",
		       hdd_cnt, final_out);
	}
}

#define RN104_LCD_BL		BIT(21) /* MPP53, active-low */
#define RN104_LCD_RS		BIT(22) /* MPP54 */
#define RN104_LCD_RW		BIT(23) /* MPP55 */
#define RN104_LCD_E		BIT(24) /* MPP56 */
#define RN104_LCD_D4		BIT(25) /* MPP57 */
#define RN104_LCD_D5		BIT(26) /* MPP58 */
#define RN104_LCD_D6		BIT(27) /* MPP59 */
#define RN104_LCD_D7		BIT(29) /* MPP61 (BIT 28 = MPP60 poweroff!) */
#define RN104_LCD_DATA_MASK	(RN104_LCD_D4 | RN104_LCD_D5 | RN104_LCD_D6 | RN104_LCD_D7)
#define RN104_LCD_ALL_MASK	(RN104_LCD_BL | RN104_LCD_RS | RN104_LCD_RW | RN104_LCD_E | RN104_LCD_DATA_MASK)

static void rn104_lcd_pulse_nibble(u8 nib, int rs)
{
	u32 set = 0;

	if (rs)
		set |= RN104_LCD_RS;
	if (nib & 0x1)
		set |= RN104_LCD_D4;
	if (nib & 0x2)
		set |= RN104_LCD_D5;
	if (nib & 0x4)
		set |= RN104_LCD_D6;
	if (nib & 0x8)
		set |= RN104_LCD_D7;

	clrsetbits_le32(MVEBU_GPIO1_BASE + 0x00, RN104_LCD_ALL_MASK, set);
	udelay(2);
	setbits_le32(MVEBU_GPIO1_BASE + 0x00, RN104_LCD_E);
	udelay(2);
	clrbits_le32(MVEBU_GPIO1_BASE + 0x00, RN104_LCD_E);
	udelay(50);
}

static void rn104_lcd_write(u8 val, int rs)
{
	rn104_lcd_pulse_nibble((val >> 4) & 0x0f, rs);
	rn104_lcd_pulse_nibble(val & 0x0f, rs);
}

static void rn104_lcd_print(const char *line1, const char *line2)
{
	int i;

	/* Configure only LCD pins as outputs (0 = output), keep BL low (on).
	 * BIT(28) (MPP60 = gpio-poweroff) is NOT in RN104_LCD_ALL_MASK. */
	clrbits_le32(MVEBU_GPIO1_BASE + 0x00, RN104_LCD_ALL_MASK);
	clrbits_le32(MVEBU_GPIO1_BASE + 0x04, RN104_LCD_ALL_MASK);
	mdelay(50);

	/* Standard HD44780 4-bit wake-up and initialization sequence */
	rn104_lcd_pulse_nibble(0x03, 0);
	mdelay(5);
	rn104_lcd_pulse_nibble(0x03, 0);
	udelay(200);
	rn104_lcd_pulse_nibble(0x03, 0);
	udelay(200);
	rn104_lcd_pulse_nibble(0x02, 0);
	udelay(200);

	rn104_lcd_write(0x28, 0); /* 4-bit, 2 lines, 5x8 font */
	rn104_lcd_write(0x0c, 0); /* display on, cursor off */
	rn104_lcd_write(0x06, 0); /* entry mode: increment */
	rn104_lcd_write(0x01, 0); /* clear display */
	mdelay(3);

	rn104_lcd_write(0x80, 0); /* line 1 */
	for (i = 0; i < 16 && line1[i]; i++)
		rn104_lcd_write((u8)line1[i], 1);
	for (; i < 16; i++)
		rn104_lcd_write(' ', 1);

	rn104_lcd_write(0xc0, 0); /* line 2 */
	for (i = 0; i < 16 && line2[i]; i++)
		rn104_lcd_write((u8)line2[i], 1);
	for (; i < 16; i++)
		rn104_lcd_write(' ', 1);
}

static void rn104_stage_fdt(void)
{
	int ret;

	if (!gd->fdt_blob) {
		printf("RN104: error: gd->fdt_blob is NULL\n");
		return;
	}

	ret = fdt_open_into(gd->fdt_blob, (void *)RN104_FDT_ADDR,
			    RN104_FDT_BUFSZ);
	if (ret) {
		printf("RN104: error: failed to stage FDT at 0x%08x (%d)\n",
		       RN104_FDT_ADDR, ret);
		return;
	}

	printf("RN104: Embedded FDT staged at 0x%08x (%u bytes)\n",
	       RN104_FDT_ADDR, fdt_totalsize((void *)RN104_FDT_ADDR));
}

static void env_set_default_if_missing(const char *name, const char *val)
{
	if (!env_get(name))
		env_set(name, val);
}

int board_late_init(void)
{
	const char *bd = env_get("bootdelay");
	const char *ba = env_get("bootargs");
	const char *br = env_get("boot_reason");

	rn104_i2c_hw_init();
	rn104_stage_fdt();
	rn104_lcd_print("JecoNAS U-Boot", "Booting...");

	/* Never overwrite mtd1; all env adjustments stay strictly in RAM */
	if (!bd || strcmp(bd, "0") == 0)
		env_set("bootdelay", "2");

	if (!ba || !strstr(ba, "bdtype=")) {
		char buf[256];

		snprintf(buf, sizeof(buf), "%s reason=%s bdtype=rn104 cpuidle.off=1",
			 (ba && ba[0]) ? ba : "console=ttyS0,115200",
			 (br && br[0]) ? br : "normal");
		env_set("bootargs", buf);
	}

	env_set_default_if_missing("bootcmd_usb",
		"usb start; "
		"if fatload usb 0:1 0x2000000 /uImage-recovery; then "
		"fatload usb 0:1 0x3000000 /initrd-recovery.gz && "
		"bootm 0x2000000 0x3000000 0x1000000; "
		"elif fatload usb 0:1 0x2000000 /zImage-recovery; then "
		"fatload usb 0:1 0x1000000 /RN104-recovery.dtb && "
		"fatload usb 0:1 0x3000000 /initrd-recovery.gz && "
		"bootz 0x2000000 0x3000000 0x1000000; "
		"else echo USB recovery files not found; fi");
	env_set_default_if_missing("bootcmd_6m",
		"nand read 0x2000000 0x200000 0x600000; "
		"nand read 0x3000000 0x800000 0x400000; "
		"bootm 0x2000000 0x3000000 0x1000000");
	env_set_default_if_missing("bootcmd_ubi_jn",
		"ubi part ubifs; ubifsmount ubi0:rootfs; "
		"ubifsload 0x2000000 kernel; ubifsload 0x3000000 initrd.gz; "
		"bootm 0x2000000 0x3000000 0x1000000");
	env_set_default_if_missing("altbootcmd",
		"echo BOOTCOUNT LIMIT REACHED; run bootcmd_usb; run bootcmd_6m");
	env_set_default_if_missing("netconsole_on",
		"setenv stdin nc; setenv stdout nc; setenv stderr nc");

	/* Backup button (mpp52 = GPIO1 bit 20, active-low) held 1s -> USB recovery */
	if ((readl(MVEBU_GPIO1_BASE + GPIO_DATA_IN_OFF) & RN104_BACKUP_BTN_BIT) == 0) {
		int i;
		bool held = true;

		for (i = 0; i < 10; i++) {
			mdelay(100);
			if (readl(MVEBU_GPIO1_BASE + GPIO_DATA_IN_OFF) & RN104_BACKUP_BTN_BIT) {
				held = false;
				break;
			}
		}
		if (held) {
			puts("RN104: Backup button held -> USB Recovery boot\n");
			env_set("bootcmd", "run bootcmd_usb");
		}
	}

	return 0;
}

int checkboard(void)
{
	puts("Board: NETGEAR ReadyNAS RN104 (JecoNAS U-Boot)\n");
	return 0;
}

static int rn104_last_stage_init(void)
{
	struct udevice *dev;
	struct phy_device *phydev;
	int ret;

	ret = uclass_get_device_by_name(UCLASS_ETH, "ethernet@70000", &dev);
	if (ret) {
		printf("RN104: eth0 device lookup failed (%d)\n", ret);
		return 0;
	}

	phydev = dm_eth_phy_connect(dev);
	if (!phydev) {
		printf("RN104: eth0 PHY connect failed\n");
		return 0;
	}

	phy_config(phydev);
	printf("RN104: eth0 PHY ready (addr %d, id 0x%08x)\n",
	       phydev->addr, phydev->phy_id);

	return 0;
}
EVENT_SPY_SIMPLE(EVT_LAST_STAGE_INIT, rn104_last_stage_init);
