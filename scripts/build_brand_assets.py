#!/usr/bin/env python3
"""Deterministic pure-stdlib Windows .ico and Go COFF .rsrc (.syso) generator.

Packs pre-rendered square RGBA PNG frames (16, 24, 32, 48, 64, 256 px) into a
multi-resolution Windows .ico (32-bit BGRA DIB BMP for <= 64 px, PNG-in-ICO for
256 px per Microsoft Win32 icon guidelines), and compiles that .ico into
deterministic COFF .rsrc object files for Go's native linker (`CGO_ENABLED=0`,
zero external Go dependencies):
  - cmd/mpvhub/rsrc_windows_amd64.syso (IMAGE_FILE_MACHINE_AMD64 = 0x8664)
  - cmd/mpvhub/rsrc_windows_arm64.syso (IMAGE_FILE_MACHINE_ARM64 = 0xAA64)
"""

from __future__ import annotations

import argparse
import struct
import zlib
from pathlib import Path

ICO_SIZES = (16, 24, 32, 48, 64, 256)
PNG_SIG = b"\x89PNG\r\n\x1a\n"

IMAGE_FILE_MACHINE_AMD64 = 0x8664
IMAGE_FILE_MACHINE_ARM64 = 0xAA64
IMAGE_REL_AMD64_ADDR32NB = 0x0003
IMAGE_REL_ARM64_ADDR32NB = 0x0002
IMAGE_SCN_CNT_INITIALIZED_DATA = 0x00000040
IMAGE_SCN_MEM_READ = 0x40000000
IMAGE_SYM_CLASS_STATIC = 3

RT_ICON = 3
RT_GROUP_ICON = 14
LANG_ENGLISH_US = 0x0409


def _paeth(a: int, b: int, c: int) -> int:
    p = a + b - c
    pa, pb, pc = abs(p - a), abs(p - b), abs(p - c)
    if pa <= pb and pa <= pc:
        return a
    return b if pb <= pc else c


def _unfilter_scanline(ftype: int, row: bytearray, prev: bytes, stride: int) -> None:
    if ftype == 0:
        return
    if ftype == 1:
        for i in range(4, stride):
            row[i] = (row[i] + row[i - 4]) & 0xFF
    elif ftype == 2:
        for i in range(stride):
            row[i] = (row[i] + prev[i]) & 0xFF
    elif ftype == 3:
        for i in range(stride):
            left = row[i - 4] if i >= 4 else 0
            row[i] = (row[i] + ((left + prev[i]) >> 1)) & 0xFF
    elif ftype == 4:
        for i in range(stride):
            left = row[i - 4] if i >= 4 else 0
            ul = prev[i - 4] if i >= 4 else 0
            row[i] = (row[i] + _paeth(left, prev[i], ul)) & 0xFF
    else:
        raise ValueError(f"Unsupported PNG scanline filter type: {ftype}")


def decode_rgba_png(png_bytes: bytes) -> tuple[int, int, bytes]:
    """Decode an 8-bit non-interlaced RGBA PNG using pure Python stdlib."""
    if not png_bytes.startswith(PNG_SIG):
        raise ValueError("Input is not a valid PNG file")
    pos = len(PNG_SIG)
    width = height = 0
    idat_parts: list[bytes] = []
    while pos + 8 <= len(png_bytes):
        length, ctype = struct.unpack(">I4s", png_bytes[pos : pos + 8])
        chunk = png_bytes[pos + 8 : pos + 8 + length]
        pos += 12 + length
        if ctype == b"IHDR":
            width, height, depth, ctype_id, comp, filt, interlace = struct.unpack(">IIBBBBB", chunk)
            if (depth, ctype_id, comp, filt, interlace) != (8, 6, 0, 0, 0):
                raise ValueError(
                    f"Unsupported PNG format (expected 8-bit RGBA): depth={depth} type={ctype_id}"
                )
        elif ctype == b"IDAT":
            idat_parts.append(chunk)
        elif ctype == b"IEND":
            break
    if width <= 0 or height <= 0:
        raise ValueError("PNG missing IHDR dimensions")

    raw = zlib.decompress(b"".join(idat_parts))
    stride = width * 4
    out = bytearray(height * stride)
    prev = bytes(stride)
    idx = 0
    for y in range(height):
        ftype = raw[idx]
        idx += 1
        row = bytearray(raw[idx : idx + stride])
        idx += stride
        _unfilter_scanline(ftype, row, prev, stride)
        out[y * stride : (y + 1) * stride] = row
        prev = bytes(row)
    return width, height, bytes(out)


def rgba_to_win32_dib(width: int, height: int, rgba: bytes) -> bytes:
    """Convert top-down RGBA pixels into a Win32 32-bit BGRA icon DIB + 1-bit AND mask."""
    xor_buf = bytearray(width * height * 4)
    and_stride = ((width + 31) // 32) * 4
    and_buf = bytearray(and_stride * height)
    for y in range(height):
        src_row = (height - 1 - y) * width * 4
        dst_row = y * width * 4
        and_row = y * and_stride
        for x in range(width):
            si = src_row + x * 4
            di = dst_row + x * 4
            r, g, b, a = rgba[si], rgba[si + 1], rgba[si + 2], rgba[si + 3]
            xor_buf[di] = b
            xor_buf[di + 1] = g
            xor_buf[di + 2] = r
            xor_buf[di + 3] = a
            if a < 128:
                and_buf[and_row + (x >> 3)] |= 0x80 >> (x & 7)
    header = struct.pack(
        "<IiiHHIIiiII",
        40,  # biSize
        width,
        height * 2,  # biHeight includes XOR + AND masks
        1,  # biPlanes
        32,  # biBitCount
        0,  # BI_RGB
        len(xor_buf) + len(and_buf),
        0,
        0,
        0,
        0,
    )
    return header + bytes(xor_buf) + bytes(and_buf)


def build_ico(frames: list[tuple[int, bytes]]) -> bytes:
    """Pack (size, png_bytes) frames into a multi-resolution Windows .ico."""
    entries: list[tuple[int, bytes]] = []
    for size, png_bytes in frames:
        if size >= 256:
            entries.append((size, png_bytes))
        else:
            w, h, rgba = decode_rgba_png(png_bytes)
            if w != size or h != size:
                raise ValueError(f"Expected {size}x{size} PNG, got {w}x{h}")
            entries.append((size, rgba_to_win32_dib(w, h, rgba)))

    header = struct.pack("<HHH", 0, 1, len(entries))
    offset = 6 + 16 * len(entries)
    dir_parts: list[bytes] = []
    payloads: list[bytes] = []
    for size, payload in entries:
        dim = 0 if size >= 256 else size
        dir_parts.append(struct.pack("<BBBBHHII", dim, dim, 0, 0, 1, 32, len(payload), offset))
        payloads.append(payload)
        offset += len(payload)
    return header + b"".join(dir_parts) + b"".join(payloads)


def parse_ico(ico_bytes: bytes) -> list[tuple[bytes, bytes]]:
    """Parse an ICO into (14-byte GRPICONDIRENTRY-without-id, payload) pairs."""
    reserved, img_type, count = struct.unpack("<HHH", ico_bytes[:6])
    if reserved != 0 or img_type != 1 or count == 0:
        raise ValueError("Invalid ICO header")
    out: list[tuple[bytes, bytes]] = []
    for i in range(count):
        base = 6 + i * 16
        entry = ico_bytes[base : base + 16]
        w, h, color_cnt, res, planes, bit_cnt, size, img_off = struct.unpack("<BBBBHHII", entry)
        meta = struct.pack("<BBBBHHI", w, h, color_cnt, res, planes, bit_cnt, size)
        out.append((meta, ico_bytes[img_off : img_off + size]))
    return out


def _align4(buf: bytearray) -> None:
    rem = len(buf) & 3
    if rem:
        buf.extend(b"\x00" * (4 - rem))


def _dir_header(id_entries: int) -> bytes:
    return struct.pack("<IIHHHH", 0, 0, 0, 0, 0, id_entries)


def build_rsrc_section(ico_bytes: bytes) -> tuple[bytes, list[int]]:
    """Build a PE .rsrc section containing RT_ICON (3) and RT_GROUP_ICON (14) + RVA offsets."""
    parsed = parse_ico(ico_bytes)
    n_icons = len(parsed)
    grp_parts = [struct.pack("<HHH", 0, 1, n_icons)]
    for idx, (meta, _payload) in enumerate(parsed, start=1):
        grp_parts.append(meta + struct.pack("<H", idx))
    grp_data = b"".join(grp_parts)

    # Resource tree layout:
    #   Root dir (2 types: RT_ICON=3, RT_GROUP_ICON=14)
    #   Type dir RT_ICON (n_icons IDs: 1..n_icons)
    #   Type dir RT_GROUP_ICON (1 ID: 1)
    #   Lang dirs: n_icons for RT_ICON + 1 for RT_GROUP_ICON
    #   Data entries: n_icons for RT_ICON + 1 for RT_GROUP_ICON
    #   Raw payloads (4-byte aligned)
    root_off = 0
    rt_icon_dir_off = root_off + 16 + 2 * 8
    rt_grp_dir_off = rt_icon_dir_off + 16 + n_icons * 8
    lang_dirs_off = rt_grp_dir_off + 16 + 1 * 8
    data_entries_off = lang_dirs_off + (n_icons + 1) * (16 + 8)
    payloads_off = data_entries_off + (n_icons + 1) * 16

    buf = bytearray()
    # Root directory
    buf.extend(_dir_header(2))
    buf.extend(struct.pack("<II", RT_ICON, 0x80000000 | rt_icon_dir_off))
    buf.extend(struct.pack("<II", RT_GROUP_ICON, 0x80000000 | rt_grp_dir_off))
    # RT_ICON type directory
    buf.extend(_dir_header(n_icons))
    for i in range(n_icons):
        buf.extend(struct.pack("<II", i + 1, 0x80000000 | (lang_dirs_off + i * 24)))
    # RT_GROUP_ICON type directory
    buf.extend(_dir_header(1))
    buf.extend(struct.pack("<II", 1, 0x80000000 | (lang_dirs_off + n_icons * 24)))
    # Language directories
    for i in range(n_icons + 1):
        buf.extend(_dir_header(1))
        buf.extend(struct.pack("<II", LANG_ENGLISH_US, data_entries_off + i * 16))
    if len(buf) != data_entries_off:
        raise RuntimeError(f"rsrc layout mismatch: {len(buf)} != {data_entries_off}")

    # Reserve data entries and pack payloads
    data_blobs = [payload for _meta, payload in parsed] + [grp_data]
    blob_offsets: list[int] = []
    payload_buf = bytearray()
    for blob in data_blobs:
        _align4(payload_buf)
        blob_offsets.append(payloads_off + len(payload_buf))
        payload_buf.extend(blob)
    _align4(payload_buf)

    reloc_offsets: list[int] = []
    for i, blob in enumerate(data_blobs):
        reloc_offsets.append(len(buf))  # OffsetToData field requires ADDR32NB relocation
        buf.extend(struct.pack("<IIII", blob_offsets[i], len(blob), 0, 0))
    if len(buf) != payloads_off:
        raise RuntimeError(f"rsrc payload offset mismatch: {len(buf)} != {payloads_off}")
    buf.extend(payload_buf)
    return bytes(buf), reloc_offsets


def build_coff_syso(ico_bytes: bytes, machine: int, reloc_type: int) -> bytes:
    """Wrap an ICO's .rsrc section into a deterministic Windows COFF .syso object file."""
    rsrc_data, reloc_offsets = build_rsrc_section(ico_bytes)
    n_relocs = len(reloc_offsets)
    raw_off = 20 + 40  # COFF header + 1 section header
    reloc_off = raw_off + len(rsrc_data)
    symtab_off = reloc_off + n_relocs * 10

    coff_hdr = struct.pack("<HHIIIHH", machine, 1, 0, symtab_off, 1, 0, 0)
    sect_hdr = struct.pack(
        "<8sIIIIIIHHI",
        b".rsrc\x00\x00\x00",
        0,
        0,
        len(rsrc_data),
        raw_off,
        reloc_off,
        0,
        n_relocs,
        0,
        IMAGE_SCN_CNT_INITIALIZED_DATA | IMAGE_SCN_MEM_READ,
    )
    relocs = b"".join(struct.pack("<IIH", off, 0, reloc_type) for off in reloc_offsets)
    section_sym = struct.pack("<8sIhHBB", b".rsrc\x00\x00\x00", 0, 1, 0, IMAGE_SYM_CLASS_STATIC, 0)
    string_table = struct.pack("<I", 4)
    return coff_hdr + sect_hdr + rsrc_data + relocs + section_sym + string_table


def main() -> int:
    ap = argparse.ArgumentParser(description="Build mpvhub Windows .ico and Go .syso icon resources.")
    ap.add_argument("--png-dir", type=Path, help="Directory containing logo-<size>.png frames (16..256)")
    ap.add_argument(
        "--ico",
        type=Path,
        default=Path("packaging/windows/mpvhub.ico"),
        help="Output/input .ico path",
    )
    ap.add_argument(
        "--out-dir",
        type=Path,
        default=Path("cmd/mpvhub"),
        help="Output directory for .syso files",
    )
    args = ap.parse_args()

    if args.png_dir is not None:
        frames = [(sz, (args.png_dir / f"logo-{sz}.png").read_bytes()) for sz in ICO_SIZES]
        ico_bytes = build_ico(frames)
        args.ico.parent.mkdir(parents=True, exist_ok=True)
        args.ico.write_bytes(ico_bytes)
        print(f"OK: wrote {args.ico} ({len(ico_bytes)} bytes, {len(frames)} frames)")
    else:
        ico_bytes = args.ico.read_bytes()

    args.out_dir.mkdir(parents=True, exist_ok=True)
    for name, machine, reloc in (
        ("rsrc_windows_amd64.syso", IMAGE_FILE_MACHINE_AMD64, IMAGE_REL_AMD64_ADDR32NB),
        ("rsrc_windows_arm64.syso", IMAGE_FILE_MACHINE_ARM64, IMAGE_REL_ARM64_ADDR32NB),
    ):
        syso_path = args.out_dir / name
        syso_bytes = build_coff_syso(ico_bytes, machine, reloc)
        syso_path.write_bytes(syso_bytes)
        print(f"OK: wrote {syso_path} ({len(syso_bytes)} bytes)")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
