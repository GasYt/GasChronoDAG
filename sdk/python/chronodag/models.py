"""Typed data models mirroring ChronoDAG's canonical Go schema (`core/pkg/schema/types.go`).

All dataclasses serialize and deserialize with exact camelCase JSON field names
so Python SDK payloads interoperate seamlessly with the Go CLI and WebAssembly Studio.
"""

from __future__ import annotations

from dataclasses import dataclass, field
from datetime import datetime, timezone
from typing import Any, Dict, List, Optional


CAPSULE_VERSION_V1 = "1.0"

BRANCH_STATUS_PASSED = "passed"
BRANCH_STATUS_FAILED = "failed"
BRANCH_STATUS_RUNNING = "running"

NODE_KIND_LLM_REQUEST = "llm_request"
NODE_KIND_LLM_RESPONSE = "llm_response"
NODE_KIND_TOOL_CALL = "tool_call"
NODE_KIND_TOOL_RESULT = "tool_result"
NODE_KIND_FS_CHECKPOINT = "fs_checkpoint"
NODE_KIND_ASSERTION = "assertion"

PROVIDER_ANTHROPIC = "anthropic"
PROVIDER_OPENAI = "openai"
PROVIDER_GEMINI = "gemini"
PROVIDER_DEEPSEEK = "deepseek"
PROVIDER_VLLM = "vllm"

MUTATION_PROMPT_EDIT = "prompt_edit"
MUTATION_TOOL_OVERRIDE = "tool_override"
MUTATION_MODEL_SWITCH = "model_switch"
MUTATION_CONTEXT_COMPILE = "context_compile"


def utc_now_iso() -> str:
    """Return an RFC 3339 UTC timestamp compatible with Go's `time.Time` JSON marshaling."""
    return datetime.now(timezone.utc).isoformat().replace("+00:00", "Z")


@dataclass
class ToolDef:
    name: str
    description: str = ""
    schema: Dict[str, Any] = field(default_factory=dict)

    def to_dict(self) -> Dict[str, Any]:
        out: Dict[str, Any] = {"name": self.name}
        if self.description:
            out["description"] = self.description
        if self.schema:
            out["schema"] = self.schema
        return out

    @classmethod
    def from_dict(cls, data: Dict[str, Any]) -> "ToolDef":
        return cls(
            name=str(data.get("name", "")),
            description=str(data.get("description", "")),
            schema=dict(data.get("schema") or {}),
        )


@dataclass
class Message:
    role: str
    content: str
    tool_call_id: str = ""
    tool_name: str = ""
    meta: Dict[str, str] = field(default_factory=dict)

    def to_dict(self) -> Dict[str, Any]:
        out: Dict[str, Any] = {"role": self.role, "content": self.content}
        if self.tool_call_id:
            out["toolCallID"] = self.tool_call_id
        if self.tool_name:
            out["toolName"] = self.tool_name
        if self.meta:
            out["meta"] = dict(self.meta)
        return out

    @classmethod
    def from_dict(cls, data: Dict[str, Any]) -> "Message":
        return cls(
            role=str(data.get("role", "")),
            content=str(data.get("content", "")),
            tool_call_id=str(data.get("toolCallID", "")),
            tool_name=str(data.get("toolName", "")),
            meta={str(k): str(v) for k, v in (data.get("meta") or {}).items()},
        )


@dataclass
class ToolCall:
    id: str
    name: str
    arguments: str

    def to_dict(self) -> Dict[str, Any]:
        return {"id": self.id, "name": self.name, "arguments": self.arguments}

    @classmethod
    def from_dict(cls, data: Dict[str, Any]) -> "ToolCall":
        return cls(
            id=str(data.get("id", "")),
            name=str(data.get("name", "")),
            arguments=str(data.get("arguments", "")),
        )


@dataclass
class LLMSnapshot:
    provider: str
    model: str
    messages: List[Message] = field(default_factory=list)
    system_prompt: str = ""
    tools: List[ToolDef] = field(default_factory=list)
    response_text: str = ""
    tool_calls: List[ToolCall] = field(default_factory=list)
    input_tokens: int = 0
    output_tokens: int = 0
    cached_tokens: int = 0
    latency_ms: int = 0
    ttft_ms: int = 0
    cost_usd: float = 0.0

    def to_dict(self) -> Dict[str, Any]:
        out: Dict[str, Any] = {
            "provider": self.provider,
            "model": self.model,
            "messages": [m.to_dict() for m in self.messages],
            "inputTokens": self.input_tokens,
            "outputTokens": self.output_tokens,
            "cachedTokens": self.cached_tokens,
            "latencyMs": self.latency_ms,
            "ttftMs": self.ttft_ms,
            "costUSD": self.cost_usd,
        }
        if self.system_prompt:
            out["systemPrompt"] = self.system_prompt
        if self.tools:
            out["tools"] = [t.to_dict() for t in self.tools]
        if self.response_text:
            out["responseText"] = self.response_text
        if self.tool_calls:
            out["toolCalls"] = [tc.to_dict() for tc in self.tool_calls]
        return out

    @classmethod
    def from_dict(cls, data: Dict[str, Any]) -> "LLMSnapshot":
        return cls(
            provider=str(data.get("provider", "")),
            model=str(data.get("model", "")),
            system_prompt=str(data.get("systemPrompt", "")),
            tools=[ToolDef.from_dict(t) for t in (data.get("tools") or [])],
            messages=[Message.from_dict(m) for m in (data.get("messages") or [])],
            response_text=str(data.get("responseText", "")),
            tool_calls=[ToolCall.from_dict(tc) for tc in (data.get("toolCalls") or [])],
            input_tokens=int(data.get("inputTokens", 0)),
            output_tokens=int(data.get("outputTokens", 0)),
            cached_tokens=int(data.get("cachedTokens", 0)),
            latency_ms=int(data.get("latencyMs", 0)),
            ttft_ms=int(data.get("ttftMs", 0)),
            cost_usd=float(data.get("costUSD", 0.0)),
        )


@dataclass
class MCPPayload:
    method: str
    tool_name: str = ""
    params: Dict[str, Any] = field(default_factory=dict)
    result: str = ""
    error: str = ""
    duration_ms: int = 0

    def to_dict(self) -> Dict[str, Any]:
        out: Dict[str, Any] = {"method": self.method, "durationMs": self.duration_ms}
        if self.tool_name:
            out["toolName"] = self.tool_name
        if self.params:
            out["params"] = self.params
        if self.result:
            out["result"] = self.result
        if self.error:
            out["error"] = self.error
        return out

    @classmethod
    def from_dict(cls, data: Dict[str, Any]) -> "MCPPayload":
        return cls(
            method=str(data.get("method", "")),
            tool_name=str(data.get("toolName", "")),
            params=dict(data.get("params") or {}),
            result=str(data.get("result", "")),
            error=str(data.get("error", "")),
            duration_ms=int(data.get("durationMs", 0)),
        )


@dataclass
class MutationSpec:
    kind: str
    target: str
    after: str
    before: str = ""
    note: str = ""

    def to_dict(self) -> Dict[str, Any]:
        out: Dict[str, Any] = {
            "kind": self.kind,
            "target": self.target,
            "after": self.after,
        }
        if self.before:
            out["before"] = self.before
        if self.note:
            out["note"] = self.note
        return out

    @classmethod
    def from_dict(cls, data: Dict[str, Any]) -> "MutationSpec":
        return cls(
            kind=str(data.get("kind", "")),
            target=str(data.get("target", "")),
            before=str(data.get("before", "")),
            after=str(data.get("after", "")),
            note=str(data.get("note", "")),
        )


@dataclass
class AssertionResult:
    command: str
    exit_code: int
    passed: bool
    output: str = ""

    def to_dict(self) -> Dict[str, Any]:
        return {
            "command": self.command,
            "exitCode": self.exit_code,
            "passed": self.passed,
            "output": self.output,
        }

    @classmethod
    def from_dict(cls, data: Dict[str, Any]) -> "AssertionResult":
        return cls(
            command=str(data.get("command", "")),
            exit_code=int(data.get("exitCode", 0)),
            passed=bool(data.get("passed", False)),
            output=str(data.get("output", "")),
        )


@dataclass
class FSDiffEntry:
    path: str
    status: str
    old_hash: str = ""
    new_hash: str = ""
    unified_diff: str = ""
    lines_added: int = 0
    lines_removed: int = 0

    def to_dict(self) -> Dict[str, Any]:
        out: Dict[str, Any] = {
            "path": self.path,
            "status": self.status,
            "linesAdded": self.lines_added,
            "linesRemoved": self.lines_removed,
        }
        if self.old_hash:
            out["oldHash"] = self.old_hash
        if self.new_hash:
            out["newHash"] = self.new_hash
        if self.unified_diff:
            out["unifiedDiff"] = self.unified_diff
        return out

    @classmethod
    def from_dict(cls, data: Dict[str, Any]) -> "FSDiffEntry":
        return cls(
            path=str(data.get("path", "")),
            status=str(data.get("status", "")),
            old_hash=str(data.get("oldHash", "")),
            new_hash=str(data.get("newHash", "")),
            unified_diff=str(data.get("unifiedDiff", "")),
            lines_added=int(data.get("linesAdded", 0)),
            lines_removed=int(data.get("linesRemoved", 0)),
        )


@dataclass
class ExecutionNode:
    id: str
    branch: str
    step: int
    kind: str
    label: str
    parent_id: str = ""
    timestamp: str = field(default_factory=utc_now_iso)
    fs_tree_hash: str = ""
    llm: Optional[LLMSnapshot] = None
    mcp: Optional[MCPPayload] = None
    assertion: Optional[AssertionResult] = None
    mutation: Optional[MutationSpec] = None

    def to_dict(self) -> Dict[str, Any]:
        out: Dict[str, Any] = {
            "id": self.id,
            "branch": self.branch,
            "step": self.step,
            "timestamp": self.timestamp,
            "kind": self.kind,
            "label": self.label,
        }
        if self.parent_id:
            out["parentID"] = self.parent_id
        if self.fs_tree_hash:
            out["fsTreeHash"] = self.fs_tree_hash
        if self.llm is not None:
            out["llm"] = self.llm.to_dict()
        if self.mcp is not None:
            out["mcp"] = self.mcp.to_dict()
        if self.assertion is not None:
            out["assertion"] = self.assertion.to_dict()
        if self.mutation is not None:
            out["mutation"] = self.mutation.to_dict()
        return out

    @classmethod
    def from_dict(cls, data: Dict[str, Any]) -> "ExecutionNode":
        return cls(
            id=str(data.get("id", "")),
            parent_id=str(data.get("parentID", "")),
            branch=str(data.get("branch", "main")),
            step=int(data.get("step", 0)),
            timestamp=str(data.get("timestamp", "")),
            kind=str(data.get("kind", "")),
            label=str(data.get("label", "")),
            fs_tree_hash=str(data.get("fsTreeHash", "")),
            llm=LLMSnapshot.from_dict(data["llm"]) if data.get("llm") else None,
            mcp=MCPPayload.from_dict(data["mcp"]) if data.get("mcp") else None,
            assertion=AssertionResult.from_dict(data["assertion"]) if data.get("assertion") else None,
            mutation=MutationSpec.from_dict(data["mutation"]) if data.get("mutation") else None,
        )


@dataclass
class Branch:
    name: str
    head_node_id: str
    status: str = BRANCH_STATUS_RUNNING
    parent_branch: str = ""
    forked_from_node_id: str = ""
    mutation: Optional[MutationSpec] = None
    summary: str = ""

    def to_dict(self) -> Dict[str, Any]:
        out: Dict[str, Any] = {
            "name": self.name,
            "headNodeID": self.head_node_id,
            "status": self.status,
        }
        if self.parent_branch:
            out["parentBranch"] = self.parent_branch
        if self.forked_from_node_id:
            out["forkedFromNodeID"] = self.forked_from_node_id
        if self.mutation is not None:
            out["mutation"] = self.mutation.to_dict()
        if self.summary:
            out["summary"] = self.summary
        return out

    @classmethod
    def from_dict(cls, data: Dict[str, Any]) -> "Branch":
        return cls(
            name=str(data.get("name", "")),
            head_node_id=str(data.get("headNodeID", "")),
            parent_branch=str(data.get("parentBranch", "")),
            forked_from_node_id=str(data.get("forkedFromNodeID", "")),
            mutation=MutationSpec.from_dict(data["mutation"]) if data.get("mutation") else None,
            status=str(data.get("status", BRANCH_STATUS_RUNNING)),
            summary=str(data.get("summary", "")),
        )


@dataclass
class Capsule:
    id: str
    name: str
    description: str = ""
    version: str = CAPSULE_VERSION_V1
    created_at: str = field(default_factory=utc_now_iso)
    root_node_id: str = ""
    default_branch: str = "main"
    branches: Dict[str, Branch] = field(default_factory=dict)
    nodes: Dict[str, ExecutionNode] = field(default_factory=dict)

    @property
    def total_cost_usd(self) -> float:
        return sum(
            n.llm.cost_usd for n in self.nodes.values() if n.llm is not None
        )

    def to_dict(self) -> Dict[str, Any]:
        return {
            "version": self.version,
            "id": self.id,
            "name": self.name,
            "description": self.description,
            "createdAt": self.created_at,
            "rootNodeID": self.root_node_id,
            "defaultBranch": self.default_branch,
            "branches": {k: v.to_dict() for k, v in self.branches.items()},
            "nodes": {k: v.to_dict() for k, v in self.nodes.items()},
        }

    @classmethod
    def from_dict(cls, data: Dict[str, Any]) -> "Capsule":
        branches = {
            str(k): Branch.from_dict(v)
            for k, v in (data.get("branches") or {}).items()
        }
        nodes = {
            str(k): ExecutionNode.from_dict(v)
            for k, v in (data.get("nodes") or {}).items()
        }
        return cls(
            version=str(data.get("version", CAPSULE_VERSION_V1)),
            id=str(data.get("id", "")),
            name=str(data.get("name", "")),
            description=str(data.get("description", "")),
            created_at=str(data.get("createdAt", "")),
            root_node_id=str(data.get("rootNodeID", "")),
            default_branch=str(data.get("defaultBranch", "main")),
            branches=branches,
            nodes=nodes,
        )
