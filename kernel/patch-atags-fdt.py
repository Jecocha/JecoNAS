#!/usr/bin/env python3
"""Parche JecoNAS para arch/arm/boot/compressed/atags_to_fdt.c

El U-Boot de Netgear arranca con 'bootm <kernel> <initrd> <fdt>', pasando SU propio
FDT en r2. Con CONFIG_ARM_APPENDED_DTB el kernel usa el DTB concatenado (mainline)
y descartaria el del bootloader. Este parche importa desde el FDT de U-Boot:
  1) /chosen/linux,initrd-start y linux,initrd-end (para cargar el initrd)
  2) /chosen/bootargs (para conservar reason=factory/os_reinstall/normal y bdtype del Bootmenu LCD)
  3) local-mac-address / mac-address de ethernet@70000 y ethernet@74000 (MACs de fabrica)
"""
import re, sys, shutil, os

p = sys.argv[1]
orig = p + ".orig"
if not os.path.exists(orig):
    shutil.copy2(p, orig)
s = open(orig).read()

pat = re.compile(
    r"(/\* if we get a DTB here we're done already \*/\s*\n\s*if \(\*\(__be32 \*\)atag_list == cpu_to_fdt32\(FDT_MAGIC\)\)\s*\n\s*)return 0;"
)
new = r"""\1return jeconas_import_uboot_fdt(atag_list, fdt, total_space); /* JECONAS v2 */"""
s2, n = pat.subn(new, s)
if n != 1:
    print("[patch] ERROR: patron no encontrado")
    sys.exit(1)

helper = r'''
/* JECONAS v2: importar initrd, bootargs (reason=/bdtype=) y MACs desde el FDT de U-Boot */
static int jeconas_copy_prop(void *src, void *dst, const char *path, const char *prop)
{
	int off, doff, len, ret;
	const void *val;

	off = fdt_path_offset(src, path);
	if (off < 0)
		return 0;
	doff = fdt_path_offset(dst, path);
	if (doff < 0)
		return 0;
	val = fdt_getprop(src, off, prop, &len);
	if (val && len > 0) {
		ret = fdt_setprop(dst, doff, prop, val, len);
		if (ret == -FDT_ERR_NOSPACE)
			return 1;
	}
	return 0;
}

static int jeconas_import_uboot_fdt(void *bl_fdt, void *fdt, int total_space)
{
	int off, ls, le, ret;
	const void *s, *e;

	if (bl_fdt == fdt || fdt_check_header(bl_fdt) != 0)
		return 0;
	off = fdt_path_offset(bl_fdt, "/chosen");
	if (off < 0)
		return 0;
	ret = fdt_open_into(fdt, fdt, total_space);
	if (ret == -FDT_ERR_NOSPACE)
		return 1;
	if (ret < 0)
		return 0;

	/* 1. Ubicacion del initrd */
	s = fdt_getprop(bl_fdt, off, "linux,initrd-start", &ls);
	e = fdt_getprop(bl_fdt, off, "linux,initrd-end", &le);
	if (s && e && ls > 0 && le > 0) {
		if (setprop(fdt, "/chosen", "linux,initrd-start", (void *)s, ls) == -FDT_ERR_NOSPACE)
			return 1;
		if (setprop(fdt, "/chosen", "linux,initrd-end", (void *)e, le) == -FDT_ERR_NOSPACE)
			return 1;
	}

	/* 2. bootargs dinamicos de U-Boot (reason=factory/os_reinstall/normal, bdtype=) con terminacion NUL */
	s = fdt_getprop(bl_fdt, off, "bootargs", &ls);
	if (s && ls > 1 && ((const char *)s)[0] != '\0' && ((const char *)s)[ls - 1] == '\0') {
		if (setprop(fdt, "/chosen", "bootargs", (void *)s, ls) == -FDT_ERR_NOSPACE)
			return 1;
	}

	/* 3. MACs de fabrica de eth0 y eth1 si U-Boot las inyecto en el FDT */
	if (jeconas_copy_prop(bl_fdt, fdt, "/soc/internal-regs/ethernet@70000", "local-mac-address"))
		return 1;
	if (jeconas_copy_prop(bl_fdt, fdt, "/soc/internal-regs/ethernet@70000", "mac-address"))
		return 1;
	if (jeconas_copy_prop(bl_fdt, fdt, "/soc/internal-regs/ethernet@74000", "local-mac-address"))
		return 1;
	if (jeconas_copy_prop(bl_fdt, fdt, "/soc/internal-regs/ethernet@74000", "mac-address"))
		return 1;

	return fdt_pack(fdt) < 0 ? 1 : 0;
}

int atags_to_fdt('''

s2 = s2.replace("\nint atags_to_fdt(", helper, 1)
if "jeconas_import_uboot_fdt(void" not in s2:
    print("[patch] ERROR: no se pudo insertar helper")
    sys.exit(1)
open(p, "w").write(s2)
print("[patch] atags_to_fdt.c parcheado (JECONAS v2: initrd + bootargs + MACs)")
