# `.atrace` Binary Capsule Format Specification (Version 1.0)

- **Specification ID**: `CDAG-RFC-0001`
- **Format Version**: `1.0` (`Magic: "CDAG\x01"`)
- **Status**: Stable / Normative
- **MIME Type**: `application/vnd.chronodag.atrace`
- **File Extension**: `.atrace`
- **Reference Implementation**: `core/internal/atrace/atrace.go`, `core/pkg/schema/types.go`

---

## Abstract

This document specifies the `.atrace` (**A**gent **Trace** Time-Capsule) binary container format used by ChronoDAG to package multi-branch autonomous agent execution graphs, LLM inference snapshots, Model Context Protocol (JSON-RPC 2.0) payloads, deterministic assertions, and Copy-on-Write (CoW) Merkle workspace trees into a single self-verifying, portable, offline-replayable artifact.

The key words **MUST**, **MUST NOT**, **REQUIRED**, **SHALL**, **SHOULD**, and **MAY** in this document are to be interpreted as described in [RFC 2119](https://datatracker.ietf.org/doc/html/rfc2119).

---

## 1. Design Goals & Determinism Model

1. **Bit-Exact Reproducibility Across Hosts**: Encoding an identical `Capsule` object on Windows (`amd64`), Linux (`arm64`), macOS, or Browser WebAssembly (`GOOS=js GOARCH=wasm`) **MUST** yield bit-identical `.atrace` byte streams (modulo explicit creation timestamps).
2. **Zero-Backend Browser Portability**: An `.atrace` file **MUST** be decodable entirely in client-side memory within a browser WebAssembly sandbox without external databases, filesystem mounts, or network access.
3. **Global Cross-Step & Cross-Branch Deduplication**: Workspace files and Hierarchical Merkle directory nodes shared across $N$ execution steps or $B$ counterfactual branches **MUST** be stored at most once in the Content-Addressable Storage (CAS) Blob Pool.
4. **Two-Tier Cryptographic Integrity**: Decoders **MUST** verify both the outer whole-file SHA-256 trailer checksum (detecting truncation or transport corruption) and every individual CAS blob's uncompressed SHA-256 content digest (preventing hash-key spoofing or decompression tampering).
5. **Decompression Bomb Hardening**: Decoders **MUST** enforce bounded streaming decompression limits before allocating heap buffers.

---

## 2. Physical Binary Wire Layout

All multi-byte integer fields in `.atrace` v1 are encoded in **Network Byte Order (Big-Endian)**.

```text
 0                   1                   2                   3
 0 1 2 3 4 5 6 7 8 9 0 1 2 3 4 5 6 7 8 9 0 1 2 3 4 5 6 7 8 9 0 1
+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
|      'C'      |      'D'      |      'A'      |      'G'      |  [0..4)   Magic ASCII
+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
|     0x01      |     Flags     |        Reserved (0x0000)      |  [4..8)   Ver + Flags + Pad
+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
|                      ManifestLen (uint32)                     |  [8..12)  Manifest Frame Size
+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
|                                                               |
~                  ManifestPayload (ManifestLen bytes)          ~  [12..M)  Gzip or Raw UTF-8 JSON
|                                                               |
+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
|                       BlobCount (uint32)                      |  [M..M+4) Number of Unique Blobs
+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
|                                                               |
~               Repeated BlobEntry x BlobCount                  ~  Sorted by SHA-256 Hex Ascending
|                                                               |
+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
|                                                               |
+                   ArchiveChecksum (32 bytes)                  +  [L-32..L) Whole-Frame SHA-256
|               SHA-256 over bytes [0 .. L - 32)                |
+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
```

### 2.1 Fixed 8-Byte File Header (`[0..8)`)

| Byte Offset | Size | Type | Field | Normative Value / Semantics |
| :--- | :--- | :--- | :--- | :--- |
| `0..5` | 5 B | `[5]byte` | `Magic` | Exact bytes `0x43 0x44 0x41 0x47 0x01` (`"CDAG\x01"`). Decoders **MUST** reject any stream with a non-matching magic signature (`ErrInvalidMagic`). |
| `5` | 1 B | `uint8` | `Flags` | Bitfield. `bit 0` (`0x01`, `flagCompressed`): when `1`, both `ManifestPayload` and every `BlobEntry.Payload` are compressed with deterministic RFC 1952 `gzip`. Bits `1..7` **MUST** be `0` in v1. |
| `6..8` | 2 B | `uint16` | `Reserved` | Alignment padding (`0x0000`) aligning `ManifestLen` to an 8-byte boundary. Encoders **MUST** write `0x0000`. |

### 2.2 Canonical Manifest Frame (`[8 .. 12 + ManifestLen)`)

- **`ManifestLen`** (`uint32`, 4 bytes): Byte length of `ManifestPayload`. Decoders **MUST** reject frames where `ManifestLen > 134,217,728` (`128 MiB`) or `12 + ManifestLen > FileSize - 32`.
- **`ManifestPayload`** (`[ManifestLen]byte`): UTF-8 encoded JSON serialization of the `Capsule` object **with the `blobs` field omitted** (`nil`), optionally compressed via deterministic `gzip` (`Flags & 0x01 != 0`).
- **Canonical Map Key Ordering**: Encoders **MUST** serialize JSON object keys in deterministic lexicographical order (guaranteed natively by Go's `encoding/json.Marshal`).
- **Deterministic Gzip Header**: When `Flags & 0x01 != 0`, the RFC 1952 `gzip` header **MUST** set `MTIME = 0` (`1970-01-01T00:00:00Z`), `OS = 255` (unknown/platform-neutral), and `BestCompression` (`level = 9`) so compression output does not leak host clock or OS metadata.

### 2.3 Deduplicated Content-Addressable Blob Pool

Immediately following `ManifestPayload`:

- **`BlobCount`** (`uint32`, 4 bytes): Total count of unique content-addressed objects in the archive. Decoders **MUST** reject `BlobCount > 1,000,000`.
- **`BlobEntry[0 .. BlobCount)`**: Entries **MUST** be sorted in strictly ascending ASCII lexicographical order of their 64-character lowercase hexadecimal SHA-256 digest. Each `BlobEntry` has the following layout:

```text
 0                   1                   2                   3
 0 1 2 3 4 5 6 7 8 9 0 1 2 3 4 5 6 7 8 9 0 1 2 3 4 5 6 7 8 9 0 1
+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
|                                                               |
+                      HashRaw (32 bytes)                       +  Raw binary SHA-256 of uncompressed data
|                                                               |
+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
|                        RawSize (uint32)                       |  Uncompressed length in bytes
+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
|                       CompSize (uint32)                       |  Stored payload length in bytes
+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
|                                                               |
~                   Payload (CompSize bytes)                    ~  Deterministic Gzip or Raw bytes
|                                                               |
+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
```

| Field | Size | Type | Constraints & Verification Rules |
| :--- | :--- | :--- | :--- |
| `HashRaw` | 32 B | `[32]byte` | Binary 256-bit SHA-256 digest of the uncompressed blob bytes. |
| `RawSize` | 4 B | `uint32` | Expected uncompressed byte length. **MUST** be $\le 268,435,456$ (`256 MiB`). |
| `CompSize` | 4 B | `uint32` | Stored byte length of `Payload`. **MUST** be $\le 268,435,456$ (`256 MiB`). |
| `Payload` | `CompSize` B | `[]byte` | Decompressed with `io.LimitReader(zr, RawSize + 1)` when `Flags & 0x01 != 0`. Decoders **MUST** verify `len(raw) == RawSize` and `SHA256(raw) == HashRaw` (`ErrBlobIntegrity`). |

### 2.4 Whole-Archive Integrity Trailer (`[FileSize - 32 .. FileSize)`)

- **`ArchiveChecksum`** (`[32]byte`): Raw 32-byte SHA-256 digest computed over all preceding bytes `[0 .. FileSize - 32)`.
- Minimum physically valid `.atrace` archive size is `48` bytes (`8` header + `4` `ManifestLen` + `4` `BlobCount` + `32` `ArchiveChecksum`).
- Decoders **MUST** verify `ArchiveChecksum` **before** attempting JSON unmarshaling or `gzip` decompression (`ErrChecksumMismatch`), and **MUST** reject archives with unconsumed trailing bytes between the last `BlobEntry` and `FileSize - 32`.

---

## 3. Canonical JSON Manifest Schema

All field names in the Manifest JSON use `lowerCamelCase` with acronyms `ID`, `FS`, `LLM`, `MCP`, `TTFT`, and `USD` capitalized (`rootNodeID`, `fsTreeHash`, `ttftMs`, `costUSD`). Timestamps conform to RFC 3339 (`YYYY-MM-DDTHH:MM:SS.sssZ`).

### 3.1 Top-Level `Capsule`

```json
{
  "version": "1.0",
  "id": "auth-jwt-regression",
  "name": "JWT Clock-Skew Regression & Counterfactual Fix",
  "description": "32-step autonomous debugging trace with 2 counterfactual forks",
  "createdAt": "2026-12-08T01:00:00Z",
  "rootNodeID": "main-n01",
  "defaultBranch": "main",
  "branches": {
    "main": { "...": "Branch" }
  },
  "nodes": {
    "main-n01": { "...": "ExecutionNode" }
  }
}
```

### 3.2 `Branch` Object

| Field | JSON Type | Required | Description |
| :--- | :--- | :--- | :--- |
| `name` | `string` | Yes | Unique branch identifier (e.g., `"main"`, `"fix/jwt-clock-skew"`). |
| `headNodeID` | `string` | Yes | ID of the terminal `ExecutionNode` on this branch timeline. |
| `parentBranch` | `string` | No | Source branch name if created via counterfactual `Fork`. |
| `forkedFromNodeID` | `string` | No | LCA `ExecutionNode.id` from which this branch diverged. |
| `mutation` | `MutationSpec` | No | Counterfactual intervention applied at the fork point. |
| `status` | `string` | Yes | Enum: `"passed"` \| `"failed"` \| `"running"`. |
| `summary` | `string` | No | Human-readable outcome summary of this timeline. |

### 3.3 `ExecutionNode` Object

| Field | JSON Type | Required | Description |
| :--- | :--- | :--- | :--- |
| `id` | `string` | Yes | Globally unique node ID within the capsule. |
| `parentID` | `string` | No | Parent `ExecutionNode.id` (`""` only for the root node). Execution graph **MUST** be acyclic. |
| `branch` | `string` | Yes | Owning branch name at node creation time. |
| `step` | `int` | Yes | 1-based monotonic causal step index along the root-to-node path. |
| `timestamp` | `string` | Yes | RFC 3339 UTC timestamp. |
| `kind` | `string` | Yes | Enum: `"llm_request"` \| `"llm_response"` \| `"tool_call"` \| `"tool_result"` \| `"fs_checkpoint"` \| `"assertion"`. |
| `label` | `string` | Yes | Concise semantic summary of the operation. |
| `fsTreeHash` | `string` | No | 64-char hex SHA-256 root hash of the workspace Merkle tree in the Blob Pool (inherited via CoW if unchanged). |
| `llm` | `LLMSnapshot` | No | Populated for LLM inference nodes. |
| `mcp` | `MCPPayload` | No | Populated for MCP JSON-RPC 2.0 tool/resource invocations. |
| `assertion` | `AssertionResult` | No | Populated for test/verification gate nodes. |
| `mutation` | `MutationSpec` | No | Populated on the first node following a counterfactual fork. |

### 3.4 `LLMSnapshot`, `MCPPayload`, `MutationSpec` & `AssertionResult`

- **`LLMSnapshot`**:
  - `provider`: `"anthropic"` \| `"openai"` \| `"gemini"` \| `"vllm"`
  - `model`: Model identifier string
  - `systemPrompt`: Optional system instruction text
  - `tools`: Array of `ToolDef` (`{ "name": string, "description"?: string, "schema"?: object }`)
  - `messages`: Ordered conversation window (`{ "role": string, "content": string, "toolCallID"?: string, "toolName"?: string, "meta"?: Record<string,string> }`)
  - `responseText`: Assistant completion text
  - `toolCalls`: Array of `ToolCall` (`{ "id": string, "name": string, "arguments": string }`)
  - `inputTokens`, `outputTokens`, `cachedTokens`: Integer token counters
  - `latencyMs`, `ttftMs`: End-to-end latency and Time-To-First-Token in milliseconds (`int64`)
  - `costUSD`: Floating-point USD cost (`float64`)
- **`MCPPayload`**:
  - `method` (e.g., `"tools/call"`), `toolName`, `params` (`object`), `result` (`string`), `error` (`string`), `durationMs` (`int64`).
- **`MutationSpec`**:
  - `kind`: `"prompt_edit"` \| `"tool_override"` \| `"model_switch"` \| `"context_compile"`
  - `target`, `before` (optional), `after`, `note` (optional).
- **`AssertionResult`**:
  - `command` (`string`), `exitCode` (`int`), `passed` (`bool`), `output` (`string`).

---

## 4. Hierarchical Merkle Tree Objects in the Blob Pool

Every `ExecutionNode.fsTreeHash` references a domain-separated JSON `TreeNode` stored inside the Blob Pool under its own uncompressed SHA-256 hash:

```json
{
  "format": "chronodag.merkle.tree.v1",
  "entries": [
    {
      "name": "internal",
      "kind": "tree",
      "hash": "7c4e9b..."
    },
    {
      "name": "jwt.go",
      "kind": "file",
      "hash": "a91f02...",
      "mode": 420,
      "size": 2480
    }
  ]
}
```

### Normative Merkle Rules
1. **Domain Separation**: `format` **MUST** equal `"chronodag.merkle.tree.v1"` to prevent second-preimage confusion between a directory tree node and a user workspace JSON file.
2. **POSIX Path & Entry Normalization**: `entries` **MUST** be sorted strictly in ascending UTF-8 byte order of `name`. Entry `name` **MUST** be a single path segment containing no `/`, `\`, `.`, or `..` characters.
3. **Permission Normalization**: Regular files normalize `mode` to `0644` (`420` decimal) or `0755` (`493` decimal) when any executable bit is set, eliminating NTFS vs. POSIX umask drift across operating systems.
4. **Excluded Directories & Symlinks**: `.git`, `node_modules`, `.chronodag`, and symbolic links **MUST** be excluded during workspace snapshotting and preserved untouched during `Materialize` rollback.

---

## 5. Atomic Persistence & Security Considerations

- **Crash-Safe Atomic Writes**: Writers persisting `.atrace` files or materializing Merkle trees to disk **MUST** write to a sibling temporary file in the target directory and commit via atomic `rename(2)` / `MoveFileEx`.
- **Path Traversal Defense**: Decoders and `Materialize` implementations **MUST** validate every tree entry and reject absolute paths, Windows drive prefixes (`C:`), or parent directory segments (`..`) with `ErrPathTraversal`.
- **Credential Hygiene**: ChronoDAG's HTTP/SSE proxy records LLM payloads while stripping `Authorization`, `x-api-key`, and `x-goog-api-key` transport headers before persisting `LLMSnapshot` records into `.atrace` archives.
