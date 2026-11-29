#!/usr/bin/env python3
"""Generate JecoNAS Windows multi-resolution .ico icons and amd64 COFF .syso resources."""

import math
import struct
import zlib
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]

SIZES = [16, 32, 48, 64, 256]

# Palette (JecoNAS Opción A)
C_CHASSIS_FILL = (15, 23, 42)     # #0f172a
C_CHASSIS_STROKE = (14, 165, 233) # #0ea5e9
C_BAY_FILL = (30, 41, 59)         # #1e293b
C_BAY_STROKE = (51, 65, 85)       # #334155
C_LED_CYAN = (56, 189, 248)       # #38bdf8
C_LED_GREEN = (34, 197, 94)       # #22c55e
C_HALO = (9, 14, 26)              # #090e1a
C_WHITE = (255, 255, 255)

C_FINDER_FILL = (2, 132, 199)     # #0284c7
C_FINDER_RIM = (56, 189, 248)     # #38bdf8
C_FINDER_GLASS = (12, 74, 110)    # #0c4a6e

C_DRIVE_FILL = (22, 163, 74)      # #16a34a
C_DRIVE_RIM = (74, 222, 128)      # #4ade80


def clamp01(v: float) -> float:
    return 0.0 if v <= 0.0 else (1.0 if v >= 1.0 else v)


def sdf_round_rect(px: float, py: float, x: float, y: float, w: float, h: float, r: float) -> float:
    cx = x + w * 0.5
    cy = y + h * 0.5
    dx = abs(px - cx) - (w * 0.5 - r)
    dy = abs(py - cy) - (h * 0.5 - r)
    out = math.hypot(max(dx, 0.0), max(dy, 0.0))
    ins = min(max(dx, dy), 0.0)
    return out + ins - r


def sdf_circle(px: float, py: float, cx: float, cy: float, r: float) -> float:
    return math.hypot(px - cx, py - cy) - r


def sdf_segment(px: float, py: float, ax: float, ay: float, bx: float, by: float, r: float) -> float:
    pax, pay = px - ax, py - ay
    bax, bay = bx - ax, by - ay
    denom = bax * bax + bay * bay
    h = clamp01((pax * bax + pay * bay) / denom) if denom > 0 else 0.0
    return math.hypot(pax - bax * h, pay - bay * h) - r


def sdf_triangle(px: float, py: float, p0, p1, p2) -> float:
    pts = (p0, p1, p2)
    d = float("inf")
    s = 1.0
    for i in range(3):
        a = pts[i]
        b = pts[(i + 1) % 3]
        ex, ey = b[0] - a[0], b[1] - a[1]
        wx, wy = px - a[0], py - a[1]
        denom = ex * ex + ey * ey
        t = clamp01((wx * ex + wy * ey) / denom) if denom > 0 else 0.0
        qx, qy = wx - ex * t, wy - ey * t
        d = min(d, qx * qx + qy * qy)
    # Winding check via cross products
    area_sign = (p1[0] - p0[0]) * (p2[1] - p0[1]) - (p1[1] - p0[1]) * (p2[0] - p0[0])
    inside = True
    for i in range(3):
        a = pts[i]
        b = pts[(i + 1) % 3]
        cross = (b[0] - a[0]) * (py - a[1]) - (b[1] - a[1]) * (px - a[0])
        if (cross < 0) if area_sign >= 0 else (cross > 0):
            inside = False
            break
    return (-1.0 if inside else 1.0) * math.sqrt(d)


def sdf_arc(px: float, py: float, cx: float, cy: float, r: float, a0: float, a1: float, half_w: float) -> float:
    """Distance to an arc centered at (cx, cy) from angle a0 to a1 (radians, a0 < a1)."""
    vx = px - cx
    vy = py - cy
    ang = math.atan2(vy, vx)
    # Normalize ang near [a0, a1]
    mid = 0.5 * (a0 + a1)
    while ang < mid - math.pi:
        ang += 2.0 * math.pi
    while ang > mid + math.pi:
        ang -= 2.0 * math.pi
    if a0 <= ang <= a1:
        return abs(math.hypot(vx, vy) - r) - half_w
    d0 = math.hypot(px - (cx + r * math.cos(a0)), py - (cy + r * math.sin(a0)))
    d1 = math.hypot(px - (cx + r * math.cos(a1)), py - (cy + r * math.sin(a1)))
    return min(d0, d1) - half_w


def blend_over(dst_r: float, dst_g: float, dst_b: float, dst_a: float,
               src_rgb, src_a: float):
    if src_a <= 0.0:
        return dst_r, dst_g, dst_b, dst_a
    inv = 1.0 - src_a
    out_r = src_rgb[0] * src_a + dst_r * inv
    out_g = src_rgb[1] * src_a + dst_g * inv
    out_b = src_rgb[2] * src_a + dst_b * inv
    out_a = src_a + dst_a * inv
    return out_r, out_g, out_b, out_a


def sample_icon(x64: float, y64: float, variant: str, aa_unit: float):
    r, g, b, a = 0.0, 0.0, 0.0, 0.0

    def cov(dist: float) -> float:
        return clamp01(0.5 - dist / aa_unit)

    # 1. NAS chassis (64x64 space, shifted slightly upper-left so badge stands out)
    d_ch = sdf_round_rect(x64, y64, 3.0, 6.0, 52.0, 44.0, 7.0)
    ca = cov(d_ch)
    if ca > 0.0:
        # Border vs fill
        border_cov = cov(d_ch) * (1.0 - cov(d_ch + 3.0))
        r, g, b, a = blend_over(r, g, b, a, C_CHASSIS_FILL, ca)
        if border_cov > 0.0:
            r, g, b, a = blend_over(r, g, b, a, C_CHASSIS_STROKE, border_cov)

        # 4 Drive bays
        for i in range(4):
            bx = 8.5 + i * 10.75
            by = 13.0
            bw = 8.2
            bh = 26.5
            db = sdf_round_rect(x64, y64, bx, by, bw, bh, 1.8)
            bc = cov(db)
            if bc > 0.0:
                r, g, b, a = blend_over(r, g, b, a, C_BAY_FILL, bc)
                bs = bc * (1.0 - cov(db + 1.3))
                if bs > 0.0:
                    r, g, b, a = blend_over(r, g, b, a, C_BAY_STROKE, bs)
                # Top cyan LED bar
                dl = sdf_round_rect(x64, y64, bx + 1.8, by + 2.6, bw - 3.6, 3.2, 0.9)
                lc = cov(dl)
                if lc > 0.0:
                    r, g, b, a = blend_over(r, g, b, a, C_LED_CYAN, lc)

        # Chassis bottom status LEDs
        for lx, ly, lr, lcol in (
            (12.6, 44.8, 2.2, C_LED_GREEN),
            (21.2, 44.8, 2.0, C_LED_CYAN),
        ):
            dc = sdf_circle(x64, y64, lx, ly, lr)
            cc = cov(dc)
            if cc > 0.0:
                r, g, b, a = blend_over(r, g, b, a, lcol, cc)

    # 2. Bottom-right circular badge
    bcx, bcy, br = 46.5, 46.5, 15.0
    halo_cov = cov(sdf_circle(x64, y64, bcx, bcy, br + 2.0))
    if halo_cov > 0.0:
        r, g, b, a = blend_over(r, g, b, a, C_HALO, halo_cov * 0.92)

    badge_d = sdf_circle(x64, y64, bcx, bcy, br)
    badge_cov = cov(badge_d)
    if badge_cov > 0.0:
        if variant == "finder":
            fill_c, rim_c = C_FINDER_FILL, C_FINDER_RIM
        else:
            fill_c, rim_c = C_DRIVE_FILL, C_DRIVE_RIM
        r, g, b, a = blend_over(r, g, b, a, fill_c, badge_cov)
        rim_cov = badge_cov * (1.0 - cov(badge_d + 1.9))
        if rim_cov > 0.0:
            r, g, b, a = blend_over(r, g, b, a, rim_c, rim_cov)

        if variant == "finder":
            # Magnifying glass
            hx0, hy0, hx1, hy1 = 47.9, 47.9, 53.7, 53.7
            hd = sdf_segment(x64, y64, hx0, hy0, hx1, hy1, 1.8)
            hc = cov(hd)
            if hc > 0.0:
                r, g, b, a = blend_over(r, g, b, a, C_WHITE, hc)
            lx, ly = 44.0, 44.0
            glass_in = cov(sdf_circle(x64, y64, lx, ly, 4.1))
            if glass_in > 0.0:
                r, g, b, a = blend_over(r, g, b, a, C_FINDER_GLASS, glass_in * 0.7)
            ring_d = abs(sdf_circle(x64, y64, lx, ly, 5.2)) - 1.55
            rc = cov(ring_d)
            if rc > 0.0:
                r, g, b, a = blend_over(r, g, b, a, C_WHITE, rc)
        else:
            # Dual circular sync arrows
            ar = 7.4
            aw = 1.45
            # Arc 1: top clockwise (-160 deg to -25 deg)
            a1_start, a1_end = math.radians(-160), math.radians(-28)
            d_arc1 = sdf_arc(x64, y64, bcx, bcy, ar, a1_start, a1_end, aw)
            # Arrowhead at a1_end pointing clockwise (tangent = a1_end + 90 deg)
            tx1 = bcx + ar * math.cos(a1_end)
            ty1 = bcy + ar * math.sin(a1_end)
            dir1 = a1_end + math.pi * 0.5
            tip1 = (tx1 + 3.0 * math.cos(dir1), ty1 + 3.0 * math.sin(dir1))
            n1x, n1y = math.cos(a1_end), math.sin(a1_end)
            back1x = tx1 - 1.2 * math.cos(dir1)
            back1y = ty1 - 1.2 * math.sin(dir1)
            tri1 = sdf_triangle(
                x64, y64,
                tip1,
                (back1x + 3.1 * n1x, back1y + 3.1 * n1y),
                (back1x - 3.1 * n1x, back1y - 3.1 * n1y),
            )

            # Arc 2: bottom clockwise (20 deg to 152 deg)
            a2_start, a2_end = math.radians(20), math.radians(152)
            d_arc2 = sdf_arc(x64, y64, bcx, bcy, ar, a2_start, a2_end, aw)
            tx2 = bcx + ar * math.cos(a2_end)
            ty2 = bcy + ar * math.sin(a2_end)
            dir2 = a2_end + math.pi * 0.5
            tip2 = (tx2 + 3.0 * math.cos(dir2), ty2 + 3.0 * math.sin(dir2))
            n2x, n2y = math.cos(a2_end), math.sin(a2_end)
            back2x = tx2 - 1.2 * math.cos(dir2)
            back2y = ty2 - 1.2 * math.sin(dir2)
            tri2 = sdf_triangle(
                x64, y64,
                tip2,
                (back2x + 3.1 * n2x, back2y + 3.1 * n2y),
                (back2x - 3.1 * n2x, back2y - 3.1 * n2y),
            )

            sync_d = min(d_arc1, tri1, d_arc2, tri2)
            sc = cov(sync_d)
            if sc > 0.0:
                r, g, b, a = blend_over(r, g, b, a, C_WHITE, sc)

    if a <= 1e-6:
        return 0, 0, 0, 0
    # Un-premultiply? blend_over produced straight-weighted premultiplied sum:
    # r,g,b are already multiplied by total coverage when dst starts at 0.
    ur = min(255, max(0, int(round(r / a))))
    ug = min(255, max(0, int(round(g / a))))
    ub = min(255, max(0, int(round(b / a))))
    ua = min(255, max(0, int(round(a * 255.0))))
    return ur, ug, ub, ua


def render_rgba(size: int, variant: str) -> bytes:
    ss = 4 if size >= 64 else 8
    aa_unit = 64.0 / float(size)
    out = bytearray(size * size * 4)
    inv_ss2 = 1.0 / float(ss * ss)
    for py in range(size):
        for px in range(size):
            sr = sg = sb = sa = 0.0
            for sy in range(ss):
                y64 = ((py + (sy + 0.5) / ss) / size) * 64.0
                for sx in range(ss):
                    x64 = ((px + (sx + 0.5) / ss) / size) * 64.0
                    cr, cg, cb, ca = sample_icon(x64, y64, variant, aa_unit)
                    af = ca / 255.0
                    sr += cr * af
                    sg += cg * af
                    sb += cb * af
                    sa += af
            sa *= inv_ss2
            off = (py * size + px) * 4
            if sa > 1e-5:
                inv_sa = inv_ss2 / sa
                out[off] = min(255, int(round(sr * inv_sa)))
                out[off + 1] = min(255, int(round(sg * inv_sa)))
                out[off + 2] = min(255, int(round(sb * inv_sa)))
                out[off + 3] = min(255, int(round(sa * 255.0)))
    return bytes(out)


def encode_png(size: int, rgba: bytes) -> bytes:
    def chunk(tag: bytes, data: bytes) -> bytes:
        return struct.pack(">I", len(data)) + tag + data + struct.pack(">I", zlib.crc32(tag + data) & 0xFFFFFFFF)

    ihdr = struct.pack(">IIBBBBB", size, size, 8, 6, 0, 0, 0)
    raw = bytearray()
    stride = size * 4
    for y in range(size):
        raw.append(0)
        raw.extend(rgba[y * stride:(y + 1) * stride])
    idat = zlib.compress(bytes(raw), 9)
    return b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", ihdr) + chunk(b"IDAT", idat) + chunk(b"IEND", b"")


def encode_dib_32(size: int, rgba: bytes) -> bytes:
    xor_buf = bytearray(size * size * 4)
    and_stride = ((size + 31) // 32) * 4
    and_buf = bytearray(and_stride * size)
    for y in range(size):
        src_y = size - 1 - y  # bottom-up DIB
        for x in range(size):
            si = (src_y * size + x) * 4
            r, g, b, a = rgba[si], rgba[si + 1], rgba[si + 2], rgba[si + 3]
            di = (y * size + x) * 4
            if a == 0:
                xor_buf[di:di + 4] = b"\x00\x00\x00\x00"
            else:
                xor_buf[di] = b
                xor_buf[di + 1] = g
                xor_buf[di + 2] = r
                xor_buf[di + 3] = a
            if a < 128:
                and_buf[y * and_stride + (x >> 3)] |= 0x80 >> (x & 7)

    bih = struct.pack(
        "<IiiHHIIiiII",
        40,
        size,
        size * 2,
        1,
        32,
        0,
        len(xor_buf) + len(and_buf),
        0,
        0,
        0,
        0,
    )
    return bih + bytes(xor_buf) + bytes(and_buf)


def build_ico(images):
    header = struct.pack("<HHH", 0, 1, len(images))
    entries = bytearray()
    offset = 6 + 16 * len(images)
    blobs = bytearray()
    for size, blob in images:
        sb = 0 if size == 256 else size
        entries.extend(struct.pack("<BBBBHHII", sb, sb, 0, 0, 1, 32, len(blob), offset))
        blobs.extend(blob)
        offset += len(blob)
    return header + bytes(entries) + bytes(blobs)


def build_coff_rsrc_amd64(images) -> bytes:
    """Build a valid Windows amd64 COFF .syso object with RT_ICON (3) and RT_GROUP_ICON (14)."""
    grp = bytearray(struct.pack("<HHH", 0, 1, len(images)))
    for idx, (size, blob) in enumerate(images, start=1):
        sb = 0 if size == 256 else size
        grp.extend(struct.pack("<BBBBHHIH", sb, sb, 0, 0, 1, 32, len(blob), idx))
    grp_bytes = bytes(grp)

    # Compute exact offsets inside .rsrc section:
    # Root dir: 16 + 2*8 = 32
    # Type RT_ICON(3) dir: 16 + N*8
    # Type RT_GROUP_ICON(14) dir: 16 + 1*8 = 24
    # Lang dirs: (N + 1) * (16 + 1*8) = (N + 1) * 24
    # Data entries: (N + 1) * 16
    # Followed by aligned blobs (4-byte aligned)
    n = len(images)
    off_root = 0
    off_dir_icon = off_root + 16 + 2 * 8
    off_dir_grp = off_dir_icon + 16 + n * 8
    off_lang_start = off_dir_grp + 16 + 1 * 8
    off_data_entries = off_lang_start + (n + 1) * 24
    off_blobs_start = off_data_entries + (n + 1) * 16

    blob_list = [blob for _, blob in images] + [grp_bytes]
    blob_offsets = []
    cur = off_blobs_start
    for b in blob_list:
        blob_offsets.append(cur)
        cur += len(b)
        if cur & 3:
            cur += 4 - (cur & 3)
    rsrc_size = cur
    rsrc = bytearray(rsrc_size)

    def write_dir(pos: int, entries):
        struct.pack_into("<IIHHHH", rsrc, pos, 0, 0, 0, 0, 0, len(entries))
        ep = pos + 16
        for eid, target in entries:
            struct.pack_into("<II", rsrc, ep, eid, target)
            ep += 8

    # Root (IDs sorted ascending: 3 before 14)
    write_dir(off_root, [
        (3, 0x80000000 | off_dir_icon),
        (14, 0x80000000 | off_dir_grp),
    ])

    # RT_ICON directory (IDs 1..N)
    write_dir(off_dir_icon, [
        (idx, 0x80000000 | (off_lang_start + (idx - 1) * 24))
        for idx in range(1, n + 1)
    ])

    # RT_GROUP_ICON directory (ID 1)
    write_dir(off_dir_grp, [
        (1, 0x80000000 | (off_lang_start + n * 24)),
    ])

    # Language directories (0x0409) & IMAGE_RESOURCE_DATA_ENTRY + relocations
    relocs = []
    for idx in range(n + 1):
        lang_pos = off_lang_start + idx * 24
        de_pos = off_data_entries + idx * 16
        write_dir(lang_pos, [(0x0409, de_pos)])
        b_off = blob_offsets[idx]
        b_bytes = blob_list[idx]
        struct.pack_into("<IIII", rsrc, de_pos, b_off, len(b_bytes), 0, 0)
        rsrc[b_off:b_off + len(b_bytes)] = b_bytes
        relocs.append((de_pos, 0, 0x0003))  # IMAGE_REL_AMD64_ADDR32NB relative to .rsrc sym 0

    ptr_raw = 20 + 40
    ptr_reloc = ptr_raw + rsrc_size
    ptr_symtab = ptr_reloc + len(relocs) * 10

    coff_hdr = struct.pack(
        "<HHIIIHH",
        0x8664,       # IMAGE_FILE_MACHINE_AMD64
        1,            # NumberOfSections
        0,            # TimeDateStamp
        ptr_symtab,   # PointerToSymbolTable
        1,            # NumberOfSymbols
        0,            # SizeOfOptionalHeader
        0x0104,       # Characteristics
    )
    sec_hdr = struct.pack(
        "<8sIIIIIIHHI",
        b".rsrc\x00\x00\x00",
        0,            # VirtualSize
        0,            # VirtualAddress
        rsrc_size,    # SizeOfRawData
        ptr_raw,      # PointerToRawData
        ptr_reloc,    # PointerToRelocations
        0,            # PointerToLinenumbers
        len(relocs),  # NumberOfRelocations
        0,            # NumberOfLinenumbers
        0x40000040,   # IMAGE_SCN_CNT_INITIALIZED_DATA | IMAGE_SCN_MEM_READ
    )
    reloc_bytes = b"".join(struct.pack("<IIH", va, sym, rtype) for va, sym, rtype in relocs)
    sym_bytes = struct.pack("<8sIhHBB", b".rsrc\x00\x00\x00", 0, 1, 0, 3, 0)
    strtab = struct.pack("<I", 4)

    return coff_hdr + sec_hdr + bytes(rsrc) + reloc_bytes + sym_bytes + strtab


def make_variant(variant: str, ico_path: Path, syso_paths):
    images = []
    for size in SIZES:
        rgba = render_rgba(size, variant)
        blob = encode_png(size, rgba) if size == 256 else encode_dib_32(size, rgba)
        images.append((size, blob))
    ico_bytes = build_ico(images)
    syso_bytes = build_coff_rsrc_amd64(images)
    ico_path.write_bytes(ico_bytes)
    for sp in syso_paths:
        sp.write_bytes(syso_bytes)
    print(f"{variant}: wrote {ico_path} ({len(ico_bytes)} B) and {[str(p) for p in syso_paths]} ({len(syso_bytes)} B)")


def main():
    make_variant(
        "finder",
        ROOT / "tools/jeconas-finder/jeconas-finder.ico",
        [ROOT / "tools/jeconas-finder/rsrc_windows_amd64.syso"],
    )
    make_variant(
        "drive",
        ROOT / "drive-client/jeconas-drive.ico",
        [
            ROOT / "drive-client/app/rsrc_windows_amd64.syso",
            ROOT / "drive-client/installer/rsrc_windows_amd64.syso",
        ],
    )


if __name__ == "__main__":
    main()
