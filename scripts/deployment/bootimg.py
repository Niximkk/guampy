"""Structural checks for Android boot image header version 2."""
from __future__ import annotations

import os
import struct
from pathlib import Path
from typing import Any


class BootImageError(ValueError):
    pass


def _align(value: int, page: int) -> int:
    if value < 0 or page <= 0 or value > (1 << 63) - page:
        raise BootImageError("boot image component offset overflows")
    return ((value + page - 1) // page) * page


def _zero_range(stream, start: int, end: int) -> bool:
    stream.seek(start)
    remaining = end - start
    while remaining > 0:
        block = stream.read(min(1024 * 1024, remaining))
        if not block or any(block):
            return False
        remaining -= len(block)
    return True


def inspect_boot_image(path: Path) -> dict[str, Any]:
    """Validate the supported v2 layout and return structural facts.

    AVB footers are bounds-checked and reported as structurally present. This
    function does not authenticate vbmeta, firmware provenance, or bootability.
    """
    st = path.stat(follow_symlinks=False)
    if not path.is_file() or path.is_symlink():
        raise BootImageError("boot image must be a regular non-symlink file")
    size = st.st_size
    if size < 4096:
        raise BootImageError("boot image is shorter than one header page")
    with path.open("rb") as stream:
        header = stream.read(1660)
        if len(header) != 1660 or header[:8] != b"ANDROID!":
            raise BootImageError("Android boot magic or v2 header is missing/truncated")
        kernel_size, = struct.unpack_from("<I", header, 8)
        ramdisk_size, = struct.unpack_from("<I", header, 16)
        second_size, = struct.unpack_from("<I", header, 24)
        page_size, = struct.unpack_from("<I", header, 36)
        version, = struct.unpack_from("<I", header, 40)
        recovery_size, recovery_offset, header_size = struct.unpack_from("<IQI", header, 1632)
        dtb_size, = struct.unpack_from("<I", header, 1648)
    if version != 2:
        raise BootImageError(f"unsupported Android boot header version {version}; expected 2")
    if page_size != 4096:
        raise BootImageError(f"unsupported boot image page size {page_size}; expected 4096")
    if header_size != 1660 or header_size > page_size:
        raise BootImageError("boot v2 header_size is invalid")
    if kernel_size == 0 or ramdisk_size == 0 or dtb_size == 0:
        raise BootImageError("kernel, ramdisk, and DTB components must be non-empty")
    cursor = page_size
    components: list[dict[str, int | str]] = []
    for name, component_size in (("kernel", kernel_size), ("ramdisk", ramdisk_size),
                                 ("second", second_size), ("recovery_dtbo", recovery_size),
                                 ("dtb", dtb_size)):
        if name == "recovery_dtbo" and recovery_size and recovery_offset != cursor:
            raise BootImageError("recovery_dtbo_offset does not match the aligned component layout")
        if name == "recovery_dtbo" and recovery_size == 0 and recovery_offset != 0:
            raise BootImageError("empty recovery DTBO has a nonzero offset")
        start = cursor
        end = start + component_size
        if end < start or end > size:
            raise BootImageError(f"{name} component exceeds the image bounds")
        components.append({"name": name, "offset": start, "size_bytes": component_size})
        cursor = _align(end, page_size)
    layout_end = cursor
    if layout_end > size:
        raise BootImageError("aligned component layout exceeds the image bounds")
    avb: dict[str, Any] = {"status": "absent"}
    trailer_size = 0
    if size >= 64:
        with path.open("rb") as stream:
            stream.seek(size - 64)
            footer = stream.read(64)
        if footer[:4] == b"AVBf":
            major, minor, original_size, vbmeta_offset, vbmeta_size = struct.unpack_from(">IIQQQ", footer, 4)
            footer_offset = size - 64
            if (major != 1 or original_size < layout_end or original_size > vbmeta_offset or
                    original_size % page_size or vbmeta_offset % page_size or footer[36:] != bytes(28)):
                raise BootImageError("AVB footer version or original image bounds are invalid")
            if vbmeta_size == 0 or vbmeta_offset + vbmeta_size < vbmeta_offset or vbmeta_offset + vbmeta_size > footer_offset:
                raise BootImageError("AVB vbmeta bounds are invalid")
            with path.open("rb") as stream:
                stream.seek(vbmeta_offset)
                if stream.read(4) != b"AVB0":
                    raise BootImageError("AVB footer points to missing vbmeta magic")
                if not _zero_range(stream, layout_end, original_size):
                    raise BootImageError("nonzero data appears between boot components and AVB original_image_size")
                if not _zero_range(stream, vbmeta_offset + vbmeta_size, footer_offset):
                    raise BootImageError("unexpected nonzero bytes follow AVB vbmeta")
            avb = {"status": "structurally_bounded_not_cryptographically_verified", "version": f"{major}.{minor}",
                   "original_image_size": original_size, "vbmeta_offset": vbmeta_offset,
                   "vbmeta_size": vbmeta_size, "footer_offset": footer_offset}
            trailer_size = size - layout_end
    if avb["status"] == "absent" and layout_end != size:
        raise BootImageError(f"unexpected trailing bytes after aligned boot components: {size - layout_end}")
    return {"format": "android-boot", "header_version": version, "header_size": header_size,
            "page_size": page_size, "size_bytes": size, "components": components,
            "aligned_payload_end": layout_end, "trailing_metadata_bytes": trailer_size,
            "avb": avb, "structural_status": "valid"}


def check_capacity(info: dict[str, Any], capacity_bytes: int | None, *, evidence: str) -> dict[str, Any]:
    if capacity_bytes is None:
        return {"status": "unknown", "capacity_bytes": None, "evidence": evidence,
                "reason": "target partition capacity is unavailable"}
    if type(capacity_bytes) is not int or capacity_bytes <= 0:
        raise BootImageError("partition capacity must be a positive integer")
    fits = info["size_bytes"] <= capacity_bytes
    return {"status": "fits_observed_capacity" if fits else "oversized", "capacity_bytes": capacity_bytes,
            "evidence": evidence, "size_bytes": info["size_bytes"],
            "difference_bytes": max(0, info["size_bytes"] - capacity_bytes)}


def resolve_partition_capacity(inventory: dict[str, Any] | None, profile: dict[str, Any]) -> dict[str, Any]:
    boot = (inventory or {}).get("boot", {})
    slot = boot.get("active_slot")
    target_name = "boot" + slot if slot in ("_a", "_b") else None
    partitions = boot.get("partitions", [])
    partition = next((item for item in partitions if isinstance(item, dict) and item.get("name") == target_name), None)
    fresh = partition.get("size_bytes") if isinstance(partition, dict) else None
    if type(fresh) is not int or fresh <= 0:
        fresh = None
    declared = profile.get("reported_device", {}).get("boot_metadata", {}).get("partition_capacity", {})
    historical = declared.get("bytes") if isinstance(declared, dict) and type(declared.get("bytes")) is int and declared.get("bytes") > 0 else None
    firmware = (inventory or {}).get("firmware", {}).get("profile_family_match_status", "unknown")
    if fresh and historical and fresh != historical:
        return {"status": "conflict", "target_partition": target_name or "unknown",
                "freshly_observed_bytes": fresh, "historically_observed_bytes": historical,
                "firmware_status": firmware}
    if fresh:
        return {"status": "available", "bytes": fresh, "evidence": "freshly_observed",
                "target_partition": target_name or "unknown", "firmware_status": firmware}
    if historical:
        return {"status": "available", "bytes": historical,
                "evidence": declared.get("evidence_class", "historically_observed"),
                "target_partition": target_name or "unknown", "firmware_status": firmware}
    return {"status": "unknown", "bytes": None, "evidence": "unknown",
            "target_partition": target_name or "unknown", "firmware_status": firmware}
