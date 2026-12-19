#!/usr/bin/env python3
"""Repack mkimage NAND kwbimage v1 for Marvell BootROM 1.08 (ReadyNAS RN104).

Aligns headersz and srcaddr to 0x014000 (2 KiB / 4 KiB aligned), zero-pads the
header gap, keeps nandpagesz=0x0000, and recomputes the 8-bit header checksum.

Usage:
    fix_kwb_nand.py <input.kwb> [output.kwb]
"""
import hashlib
import shutil
import struct
import sys


def main() -> int:
    if len(sys.argv) not in (2, 3):
        print(f"Usage: {sys.argv[0]} <input.kwb> [output.kwb]", file=sys.stderr)
        return 2

    in_path = sys.argv[1]
    out_path = sys.argv[2] if len(sys.argv) == 3 else in_path
    if out_path == in_path:
        shutil.copy2(in_path, in_path + ".raw")

    with open(in_path, "rb") as f:
        buf = f.read()

    blockid = buf[0x00]
    blocksize = struct.unpack_from("<I", buf, 0x04)[0]
    version = buf[0x08]
    hdrsz_msb = buf[0x09]
    hdrsz_lsb = struct.unpack_from("<H", buf, 0x0A)[0]
    hdrsz_orig = (hdrsz_msb << 16) | hdrsz_lsb
    srcaddr_orig = struct.unpack_from("<I", buf, 0x0C)[0]

    print(
        f"RAW_KWB: len={len(buf)} (0x{len(buf):x}) blockid=0x{blockid:02x} "
        f"ver={version} hdrsz=0x{hdrsz_orig:x} srcaddr=0x{srcaddr_orig:x} "
        f"blocksize=0x{blocksize:x} ({blocksize})"
    )

    assert blockid == 0x8B and version == 1, "Unexpected header magic/version (expected NAND kwbimage v1)"
    assert hdrsz_orig <= 0x14000, f"hdrsz_orig exceeds 0x14000: 0x{hdrsz_orig:x}"
    assert srcaddr_orig >= hdrsz_orig, f"srcaddr_orig < hdrsz_orig: 0x{srcaddr_orig:x} < 0x{hdrsz_orig:x}"
    assert all(b == 0 for b in buf[hdrsz_orig:srcaddr_orig]), "Expected zero gap between hdrsz and srcaddr"

    payload_end = srcaddr_orig + blocksize
    assert payload_end <= len(buf), "Truncated payload"
    trailer_pad = buf[payload_end:]
    print(f"RAW_TRAILER_PAD: len={len(trailer_pad)} all_zero={all(b == 0 for b in trailer_pad)}")
    assert all(b == 0 for b in trailer_pad), "Expected zero trailing pad bytes after blocksize"

    hdr_raw = buf[:hdrsz_orig]
    payload = buf[srcaddr_orig:payload_end]

    hdr = bytearray(hdr_raw) + bytearray(0x14000 - len(hdr_raw))
    assert len(hdr) == 0x14000

    # Set headersz = 0x014000 (MSB at 0x09, LSB LE at 0x0a..0x0b)
    hdr[0x09] = 0x01
    struct.pack_into("<H", hdr, 0x0A, 0x4000)

    # Set srcaddr = 0x00014000 (LE uint32 at 0x0c..0x0f)
    struct.pack_into("<I", hdr, 0x0C, 0x00014000)

    # Recompute 8-bit header checksum over full 0x14000 bytes (byte 0x1f zeroed)
    hdr[0x1F] = 0
    csum = sum(hdr) & 0xFF
    hdr[0x1F] = csum

    out = bytes(hdr) + payload
    assert len(out) == 0x14000 + blocksize

    with open(out_path, "wb") as f:
        f.write(out)

    sha = hashlib.sha256(out).hexdigest()
    aligned_nand_sz = ((len(out) + 0x1FFFF) // 0x20000) * 0x20000
    print(f"WROTE: {out_path}")
    print(f"SIZE: {len(out)} bytes (0x{len(out):x})  NAND_ERASE_ALIGNED_128K: 0x{aligned_nand_sz:x}")
    print(f"HDR_CSUM8: 0x{csum:02x}")
    print(f"SHA256: {sha}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
