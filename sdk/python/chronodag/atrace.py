"""Pure-Python `.atrace` v1 (`CDAG\\x01`) binary archive encoder and decoder.

Implements the exact wire specification defined in `docs/SPEC_ATRACE.md` and
`core/internal/atrace/atrace.go`, including two-tier SHA-256 verification and
deterministic `mtime=0` gzip compression.
"""

from __future__ import annotations

import gzip
import hashlib
import json
import os
import struct
import tempfile
from pathlib import Path
from typing import Dict, Tuple, Union

from .models import Capsule

MAGIC_V1 = b"CDAG\x01"
FLAG_COMPRESSED = 0x01
MAX_MANIFEST_BYTES = 128 * 1024 * 1024
MAX_SINGLE_BLOB_BYTES = 256 * 1024 * 1024
MAX_BLOB_COUNT = 1_000_000


class AtraceFormatError(ValueError):
    """Raised when an `.atrace` binary stream fails framing or SHA-256 integrity checks."""


def _compress_deterministic(raw: bytes) -> bytes:
    return gzip.compress(raw, compresslevel=9, mtime=0)


def encode_atrace(
    capsule: Capsule,
    blobs: Dict[str, bytes] | None = None,
) -> bytes:
    """Encode a `Capsule` and optional content-addressed `blobs` map into `.atrace` v1 bytes."""
    manifest_dict = capsule.to_dict()
    manifest_dict.pop("blobs", None)
    manifest_json = json.dumps(
        manifest_dict, ensure_ascii=False, separators=(",", ":"), sort_keys=True
    ).encode("utf-8")
    comp_manifest = _compress_deterministic(manifest_json)

    dedup: Dict[str, bytes] = {}
    for key, raw in (blobs or {}).items():
        actual_hex = hashlib.sha256(raw).hexdigest()
        norm_key = key.strip().lower()
        if norm_key and norm_key != actual_hex:
            raise AtraceFormatError(
                f"Blob key {norm_key} does not match content SHA-256 {actual_hex}"
            )
        dedup[actual_hex] = raw

    sorted_keys = sorted(dedup.keys())
    chunks = [
        MAGIC_V1,
        bytes([FLAG_COMPRESSED, 0x00, 0x00]),
        struct.pack(">I", len(comp_manifest)),
        comp_manifest,
        struct.pack(">I", len(sorted_keys)),
    ]

    for hex_key in sorted_keys:
        raw_blob = dedup[hex_key]
        comp_blob = _compress_deterministic(raw_blob)
        hash_raw = bytes.fromhex(hex_key)
        chunks.append(hash_raw)
        chunks.append(struct.pack(">II", len(raw_blob), len(comp_blob)))
        chunks.append(comp_blob)

    body = b"".join(chunks)
    trailer = hashlib.sha256(body).digest()
    return body + trailer


def decode_atrace(data: bytes) -> Tuple[Capsule, Dict[str, bytes]]:
    """Decode and cryptographically verify an `.atrace` v1 binary archive."""
    if len(data) < 48:
        raise AtraceFormatError(f"Truncated .atrace archive ({len(data)} bytes < 48)")
    if data[:5] != MAGIC_V1:
        raise AtraceFormatError("Invalid .atrace magic header (expected CDAG\\x01)")

    payload_end = len(data) - 32
    expected_sum = data[payload_end:]
    actual_sum = hashlib.sha256(data[:payload_end]).digest()
    if expected_sum != actual_sum:
        raise AtraceFormatError("Archive SHA-256 trailer checksum mismatch")

    flags = data[5]
    is_compressed = (flags & FLAG_COMPRESSED) != 0
    offset = 8

    def read_u32() -> int:
        nonlocal offset
        if offset + 4 > payload_end:
            raise AtraceFormatError("Truncated uint32 frame in .atrace archive")
        val = struct.unpack(">I", data[offset : offset + 4])[0]
        offset += 4
        return int(val)

    manifest_len = read_u32()
    if manifest_len > MAX_MANIFEST_BYTES or offset + manifest_len > payload_end:
        raise AtraceFormatError(f"Invalid manifest length: {manifest_len}")
    manifest_frame = data[offset : offset + manifest_len]
    offset += manifest_len

    manifest_raw = gzip.decompress(manifest_frame) if is_compressed else manifest_frame
    if len(manifest_raw) > MAX_MANIFEST_BYTES:
        raise AtraceFormatError("Decompressed manifest exceeds 128 MiB limit")

    manifest_dict = json.loads(manifest_raw.decode("utf-8"))
    capsule = Capsule.from_dict(manifest_dict)

    blob_count = read_u32()
    if blob_count > MAX_BLOB_COUNT:
        raise AtraceFormatError(f"Blob count {blob_count} exceeds maximum")

    blobs: Dict[str, bytes] = {}
    for _ in range(blob_count):
        if offset + 32 > payload_end:
            raise AtraceFormatError("Truncated blob hash in .atrace archive")
        hash_raw = data[offset : offset + 32]
        hash_hex = hash_raw.hex()
        offset += 32

        raw_size = read_u32()
        comp_size = read_u32()
        if (
            raw_size > MAX_SINGLE_BLOB_BYTES
            or comp_size > MAX_SINGLE_BLOB_BYTES
            or offset + comp_size > payload_end
        ):
            raise AtraceFormatError(f"Blob {hash_hex} size out of bounds")

        blob_frame = data[offset : offset + comp_size]
        offset += comp_size

        raw_blob = gzip.decompress(blob_frame) if is_compressed else blob_frame
        if len(raw_blob) != raw_size:
            raise AtraceFormatError(
                f"Blob {hash_hex} declared {raw_size} bytes, decompressed {len(raw_blob)}"
            )
        if hashlib.sha256(raw_blob).digest() != hash_raw:
            raise AtraceFormatError(f"Blob {hash_hex} content SHA-256 integrity mismatch")
        blobs[hash_hex] = raw_blob

    if offset != payload_end:
        raise AtraceFormatError(f"Unconsumed trailing bytes ({offset} != {payload_end})")

    return capsule, blobs


def load_atrace(path: Union[str, Path]) -> Tuple[Capsule, Dict[str, bytes]]:
    """Read and verify an `.atrace` capsule file from disk."""
    raw = Path(path).read_bytes()
    return decode_atrace(raw)


def save_atrace(
    path: Union[str, Path],
    capsule: Capsule,
    blobs: Dict[str, bytes] | None = None,
) -> None:
    """Atomically encode and persist an `.atrace` capsule file to disk."""
    target = Path(path).resolve()
    target.parent.mkdir(parents=True, exist_ok=True)
    encoded = encode_atrace(capsule, blobs)
    fd, tmp_name = tempfile.mkstemp(prefix=".atrace-py-", dir=str(target.parent))
    try:
        with os.fdopen(fd, "wb") as handle:
            handle.write(encoded)
        os.replace(tmp_name, target)
    except Exception:
        if os.path.exists(tmp_name):
            os.unlink(tmp_name)
        raise
