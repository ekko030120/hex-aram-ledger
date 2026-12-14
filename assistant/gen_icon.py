#!/usr/bin/env python3
"""
Generate a crisp multi-resolution Windows .ico (16/32/48 BMP-DIB + 256 PNG)
and an amd64 COFF .syso resource file (RT_ICON + RT_GROUP_ICON + RT_MANIFEST)
for HexAramAssistant.exe using pure Python + Pillow.
"""

from __future__ import annotations

import io
import math
import struct
from pathlib import Path

from PIL import Image, ImageDraw

OUT_DIR = Path(__file__).resolve().parent / "cmd" / "hex-aram-assistant"
ICO_PATH = OUT_DIR / "app.ico"
SYSO_PATH = OUT_DIR / "resource_windows_amd64.syso"
PNG_PREVIEW_PATH = Path(__file__).resolve().parent / "internal" / "ui" / "favicon.png"

MANIFEST_XML = b"""<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<assembly xmlns="urn:schemas-microsoft-com:asm.v1" manifestVersion="1.0">
  <assemblyIdentity version="2.0.0.0" processorArchitecture="amd64" name="HexAramAssistant" type="win32"/>
  <description>HexAramAssistant - Hextech ARAM Damage Match Companion</description>
  <trustInfo xmlns="urn:schemas-microsoft-com:asm.v3">
    <security>
      <requestedPrivileges>
        <requestedExecutionLevel level="asInvoker" uiAccess="false"/>
      </requestedPrivileges>
    </security>
  </trustInfo>
  <application xmlns="urn:schemas-microsoft-com:asm.v3">
    <windowsSettings>
      <dpiAwareness xmlns="http://schemas.microsoft.com/SMI/2016/WindowsSettings">PerMonitorV2, PerMonitor</dpiAwareness>
      <dpiAware xmlns="http://schemas.microsoft.com/SMI/2005/WindowsSettings">true/pm</dpiAware>
    </windowsSettings>
  </application>
</assembly>
"""


def render_emblem(size: int) -> Image.Image:
    """Render high-DPI supersampled warm-charcoal & terracotta Hextech hexagon crest."""
    ss = max(size * 4, 256)
    img = Image.new("RGBA", (ss, ss), (0, 0, 0, 0))
    draw = ImageDraw.Draw(img)

    pad = int(ss * 0.05)
    rad = int(ss * 0.22)
    # Outer rounded square in deep warm charcoal
    draw.rounded_rectangle(
        [pad, pad, ss - pad, ss - pad],
        radius=rad,
        fill=(38, 38, 36, 255),
        outline=(217, 119, 87, 255),
        width=max(2, int(ss * 0.032)),
    )

    # Subtle inner warm terracotta ring glow
    in_pad = int(ss * 0.11)
    draw.rounded_rectangle(
        [in_pad, in_pad, ss - in_pad, ss - in_pad],
        radius=int(ss * 0.16),
        fill=(48, 46, 42, 255),
        outline=(217, 119, 87, 72),
        width=max(1, int(ss * 0.012)),
    )

    cx, cy = ss / 2.0, ss / 2.0

    def hex_pts(r: float) -> list[tuple[float, float]]:
        pts = []
        for i in range(6):
            ang = math.radians(60 * i - 90)
            pts.append((cx + r * math.cos(ang), cy + r * math.sin(ang)))
        return pts

    # Outer hexagon stroke in warm terracotta
    outer_r = ss * 0.34
    draw.polygon(hex_pts(outer_r), fill=(62, 46, 39, 255))
    outer_pts = hex_pts(outer_r)
    for i in range(6):
        draw.line(
            [outer_pts[i], outer_pts[(i + 1) % 6]],
            fill=(217, 119, 87, 255),
            width=max(2, int(ss * 0.042)),
        )

    # Inner bright cream/gold Hextech crystal diamond
    d_r = ss * 0.185
    diamond = [
        (cx, cy - d_r * 1.15),
        (cx + d_r * 0.88, cy),
        (cx, cy + d_r * 1.15),
        (cx - d_r * 0.88, cy),
    ]
    draw.polygon(diamond, fill=(217, 119, 87, 255))

    core_r = ss * 0.092
    core = [
        (cx, cy - core_r * 1.15),
        (cx + core_r * 0.88, cy),
        (cx, cy + core_r * 1.15),
        (cx - core_r * 0.88, cy),
    ]
    draw.polygon(core, fill=(250, 249, 245, 255))

    return img.resize((size, size), Image.Resampling.LANCZOS)


def encode_bmp_dib_icon(img: Image.Image) -> bytes:
    """Encode a 32-bit BGRA bottom-up DIB + 1-bit AND mask for Win32 tray/Explorer icons."""
    w, h = img.size
    rgba = img.convert("RGBA")
    px = rgba.load()

    # BITMAPINFOHEADER (40 bytes): height is doubled (XOR + AND)
    header = struct.pack(
        "<IiiHHIIiiII",
        40,
        w,
        h * 2,
        1,
        32,
        0,  # BI_RGB
        0,
        0,
        0,
        0,
        0,
    )

    xor_rows = bytearray()
    for y in range(h - 1, -1, -1):
        for x in range(w):
            r, g, b, a = px[x, y]
            xor_rows.extend((b, g, r, a))

    # 1-bit AND mask rows padded to 32-bit boundary
    and_stride = ((w + 31) // 32) * 4
    and_rows = bytearray()
    for y in range(h - 1, -1, -1):
        row = bytearray(and_stride)
        for x in range(w):
            _, _, _, a = px[x, y]
            if a < 16:
                row[x // 8] |= 0x80 >> (x % 8)
        and_rows.extend(row)

    return header + bytes(xor_rows) + bytes(and_rows)


def encode_png_bytes(img: Image.Image) -> bytes:
    buf = io.BytesIO()
    img.save(buf, format="PNG", optimize=True)
    return buf.getvalue()


def build_ico_and_entries() -> tuple[bytes, list[tuple[int, bytes]]]:
    sizes = [16, 32, 48, 256]
    entries: list[tuple[int, bytes]] = []
    for sz in sizes:
        im = render_emblem(sz)
        if sz == 256:
            data = encode_png_bytes(im)
        else:
            data = encode_bmp_dib_icon(im)
        entries.append((sz, data))

    # Also save crisp 64x64 favicon PNG for embedded HTML UI
    render_emblem(64).save(PNG_PREVIEW_PATH, format="PNG", optimize=True)

    # Assemble .ico file
    header = struct.pack("<HHH", 0, 1, len(entries))
    dir_entries = bytearray()
    payloads = bytearray()
    offset = 6 + 16 * len(entries)
    for sz, data in entries:
        dim = 0 if sz >= 256 else sz
        dir_entries.extend(
            struct.pack("<BBBBHHII", dim, dim, 0, 0, 1, 32, len(data), offset)
        )
        payloads.extend(data)
        offset += len(data)
    return header + bytes(dir_entries) + bytes(payloads), entries


def build_group_icon_resource(entries: list[tuple[int, bytes]]) -> bytes:
    """Build RT_GROUP_ICON payload referencing RT_ICON IDs 1..N."""
    buf = bytearray(struct.pack("<HHH", 0, 1, len(entries)))
    for idx, (sz, data) in enumerate(entries, start=1):
        dim = 0 if sz >= 256 else sz
        buf.extend(
            struct.pack("<BBBBHHIH", dim, dim, 0, 0, 1, 32, len(data), idx)
        )
    return bytes(buf)


def build_rsrc_coff_amd64(resources: dict[int, dict[int, bytes]]) -> bytes:
    """
    Build a valid x86-64 COFF .syso file containing a single .rsrc section.
    `resources` maps type_id -> {res_id -> payload_bytes}.
    """
    LANG_EN_US = 0x0409

    sorted_types = sorted(resources.keys())
    # Pass 1: compute offsets of directories, data entries, and raw payloads inside .rsrc
    # Directory size = 16 + 8 * num_entries
    def dir_size(n: int) -> int:
        return 16 + 8 * n

    cursor = 0
    root_off = cursor
    cursor += dir_size(len(sorted_types))

    type_dir_offs: dict[int, int] = {}
    for tid in sorted_types:
        type_dir_offs[tid] = cursor
        cursor += dir_size(len(resources[tid]))

    lang_dir_offs: dict[tuple[int, int], int] = {}
    for tid in sorted_types:
        for rid in sorted(resources[tid].keys()):
            lang_dir_offs[(tid, rid)] = cursor
            cursor += dir_size(1)

    data_entry_offs: dict[tuple[int, int], int] = {}
    for tid in sorted_types:
        for rid in sorted(resources[tid].keys()):
            data_entry_offs[(tid, rid)] = cursor
            cursor += 16  # IMAGE_RESOURCE_DATA_ENTRY

    # Align payloads to 8 bytes
    if cursor % 8:
        cursor += 8 - (cursor % 8)

    payload_offs: dict[tuple[int, int], int] = {}
    for tid in sorted_types:
        for rid in sorted(resources[tid].keys()):
            payload_offs[(tid, rid)] = cursor
            cursor += len(resources[tid][rid])
            if cursor % 4:
                cursor += 4 - (cursor % 4)

    rsrc = bytearray(cursor)

    def write_dir_header(off: int, id_count: int) -> None:
        struct.pack_into("<IIHHHH", rsrc, off, 0, 0, 0, 0, 0, id_count)

    # Write Root directory
    write_dir_header(root_off, len(sorted_types))
    for i, tid in enumerate(sorted_types):
        struct.pack_into(
            "<II", rsrc, root_off + 16 + i * 8, tid, 0x80000000 | type_dir_offs[tid]
        )

    # Write Level-2 (Name/ID) directories
    for tid in sorted_types:
        rids = sorted(resources[tid].keys())
        off = type_dir_offs[tid]
        write_dir_header(off, len(rids))
        for i, rid in enumerate(rids):
            struct.pack_into(
                "<II",
                rsrc,
                off + 16 + i * 8,
                rid,
                0x80000000 | lang_dir_offs[(tid, rid)],
            )

    # Write Level-3 (Language) directories + Data Entries + Payloads + Relocations
    relocs: list[int] = []
    for tid in sorted_types:
        for rid in sorted(resources[tid].keys()):
            loff = lang_dir_offs[(tid, rid)]
            doff = data_entry_offs[(tid, rid)]
            poff = payload_offs[(tid, rid)]
            data = resources[tid][rid]

            write_dir_header(loff, 1)
            struct.pack_into("<II", rsrc, loff + 16, LANG_EN_US, doff)

            # IMAGE_RESOURCE_DATA_ENTRY: OffsetToData (relocated), Size, CodePage, Reserved
            struct.pack_into("<IIII", rsrc, doff, poff, len(data), 0, 0)
            relocs.append(doff)

            rsrc[poff : poff + len(data)] = data

    # Pad .rsrc raw data to 4-byte boundary
    while len(rsrc) % 4:
        rsrc.append(0)

    rsrc_raw_off = 20 + 40  # COFF header + 1 section header
    reloc_off = rsrc_raw_off + len(rsrc)
    symtab_off = reloc_off + len(relocs) * 10

    coff_hdr = struct.pack(
        "<HHIIIHH",
        0x8664,  # IMAGE_FILE_MACHINE_AMD64
        1,       # NumberOfSections
        0,       # TimeDateStamp
        symtab_off,
        1,       # NumberOfSymbols
        0,       # SizeOfOptionalHeader
        0x0000,  # Characteristics
    )

    sec_hdr = struct.pack(
        "<8sIIIIIIHHI",
        b".rsrc\x00\x00\x00",
        0,
        0,
        len(rsrc),
        rsrc_raw_off,
        reloc_off,
        0,
        len(relocs),
        0,
        0x40000040,  # IMAGE_SCN_CNT_INITIALIZED_DATA | IMAGE_SCN_MEM_READ
    )

    reloc_bytes = bytearray()
    for r_va in relocs:
        # IMAGE_REL_AMD64_ADDR32NB = 3
        reloc_bytes.extend(struct.pack("<IIH", r_va, 0, 3))

    # 1 static section symbol for ".rsrc"
    sym_bytes = struct.pack(
        "<8sIhHBB",
        b".rsrc\x00\x00\x00",
        0,
        1,  # 1-based section index
        0,
        3,  # IMAGE_SYM_CLASS_STATIC
        0,
    )
    strtab = struct.pack("<I", 4)

    return coff_hdr + sec_hdr + bytes(rsrc) + bytes(reloc_bytes) + sym_bytes + strtab


def main() -> None:
    OUT_DIR.mkdir(parents=True, exist_ok=True)
    ico_bytes, entries = build_ico_and_entries()
    ICO_PATH.write_bytes(ico_bytes)

    rt_icons = {idx: data for idx, (_, data) in enumerate(entries, start=1)}
    rt_group = {1: build_group_icon_resource(entries)}
    rt_manifest = {1: MANIFEST_XML}

    syso_bytes = build_rsrc_coff_amd64(
        {
            3: rt_icons,     # RT_ICON
            14: rt_group,    # RT_GROUP_ICON
            24: rt_manifest, # RT_MANIFEST
        }
    )
    SYSO_PATH.write_bytes(syso_bytes)
    print(f"[OK] Generated {ICO_PATH} ({len(ico_bytes)} bytes)")
    print(f"[OK] Generated {SYSO_PATH} ({len(syso_bytes)} bytes)")
    print(f"[OK] Generated {PNG_PREVIEW_PATH}")


if __name__ == "__main__":
    main()
