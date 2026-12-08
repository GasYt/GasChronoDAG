"""Offline localhost Mock LLM HTTP/SSE server for deterministic E2E proxy tests & benchmarks.

Zero external dependencies (Python stdlib `http.server.ThreadingHTTPServer`).
Supports:
  - OpenAI `/v1/chat/completions` (JSON + chunked `text/event-stream` SSE)
  - Anthropic `/v1/messages` (JSON + `text/event-stream` SSE)
  - Atomic upstream request counter (`hit_count`) to verify 0-token offline replay.
"""

from __future__ import annotations

import json
import threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from typing import Any, Dict, List


class MockLLMServer:
    """Thread-safe localhost mock LLM server with request auditing."""

    def __init__(self, host: str = "127.0.0.1", port: int = 0) -> None:
        self.host = host
        self._lock = threading.Lock()
        self.hit_count: int = 0
        self.received_requests: List[Dict[str, Any]] = []
        self._server = ThreadingHTTPServer((host, port), self._make_handler())
        self.port: int = int(self._server.server_address[1])
        self._thread = threading.Thread(target=self._server.serve_forever, daemon=True)

    @property
    def base_url(self) -> str:
        return f"http://{self.host}:{self.port}"

    def start(self) -> "MockLLMServer":
        self._thread.start()
        return self

    def stop(self) -> None:
        self._server.shutdown()
        self._server.server_close()

    def reset_counters(self) -> None:
        with self._lock:
            self.hit_count = 0
            self.received_requests.clear()

    def __enter__(self) -> "MockLLMServer":
        return self.start()

    def __exit__(self, exc_type: Any, exc_val: Any, exc_tb: Any) -> None:
        self.stop()

    def _record_hit(self, path: str, payload: Dict[str, Any]) -> int:
        with self._lock:
            self.hit_count += 1
            seq = self.hit_count
            self.received_requests.append({"seq": seq, "path": path, "payload": payload})
            return seq

    def _make_handler(self) -> type[BaseHTTPRequestHandler]:
        outer = self

        class Handler(BaseHTTPRequestHandler):
            protocol_version = "HTTP/1.1"

            def log_message(self, fmt: str, *args: Any) -> None:
                return

            def do_POST(self) -> None:
                content_len = int(self.headers.get("Content-Length", "0"))
                raw_body = self.rfile.read(content_len) if content_len > 0 else b"{}"
                try:
                    payload = json.loads(raw_body.decode("utf-8"))
                except json.JSONDecodeError:
                    payload = {}

                seq = outer._record_hit(self.path, payload)
                model = str(payload.get("model") or "gpt-4o-mini")
                messages = payload.get("messages") or []
                last_text = ""
                if messages and isinstance(messages[-1], dict):
                    content = messages[-1].get("content", "")
                    last_text = content if isinstance(content, str) else json.dumps(content)

                reply_text = f"mock-turn-{seq}: analyzed({last_text[:48]})"
                is_stream = bool(payload.get("stream"))
                is_anthropic = "/messages" in self.path

                if is_stream:
                    if is_anthropic:
                        frames = [
                            f"event: content_block_delta\ndata: {json.dumps({'type': 'content_block_delta', 'delta': {'type': 'text_delta', 'text': f'mock-turn-{seq}: '}})}\n\n",
                            f"event: content_block_delta\ndata: {json.dumps({'type': 'content_block_delta', 'delta': {'type': 'text_delta', 'text': f'analyzed({last_text[:48]})'}})}\n\n",
                            f"event: message_stop\ndata: {json.dumps({'type': 'message_stop'})}\n\n",
                        ]
                    else:
                        frames = [
                            f"data: {json.dumps({'id': f'chatcmpl-{seq}', 'object': 'chat.completion.chunk', 'model': model, 'choices': [{'index': 0, 'delta': {'role': 'assistant', 'content': f'mock-turn-{seq}: '}}]})}\n\n",
                            f"data: {json.dumps({'id': f'chatcmpl-{seq}', 'object': 'chat.completion.chunk', 'model': model, 'choices': [{'index': 0, 'delta': {'content': f'analyzed({last_text[:48]})'}}]})}\n\n",
                            "data: [DONE]\n\n",
                        ]
                    encoded_stream = "".join(frames).encode("utf-8")
                    self.send_response(200)
                    self.send_header("Content-Type", "text/event-stream")
                    self.send_header("Cache-Control", "no-cache")
                    self.send_header("Content-Length", str(len(encoded_stream)))
                    self.end_headers()
                    self.wfile.write(encoded_stream)
                    self.wfile.flush()
                    return

                prompt_tokens = max(64, len(raw_body) // 4)
                completion_tokens = max(16, len(reply_text) // 4)

                if is_anthropic:
                    resp_obj: Dict[str, Any] = {
                        "id": f"msg_mock_{seq}",
                        "type": "message",
                        "role": "assistant",
                        "model": model,
                        "content": [{"type": "text", "text": reply_text}],
                        "stop_reason": "end_turn",
                        "usage": {
                            "input_tokens": prompt_tokens,
                            "output_tokens": completion_tokens,
                        },
                    }
                else:
                    resp_obj = {
                        "id": f"chatcmpl_mock_{seq}",
                        "object": "chat.completion",
                        "model": model,
                        "choices": [
                            {
                                "index": 0,
                                "message": {"role": "assistant", "content": reply_text},
                                "finish_reason": "stop",
                            }
                        ],
                        "usage": {
                            "prompt_tokens": prompt_tokens,
                            "completion_tokens": completion_tokens,
                            "total_tokens": prompt_tokens + completion_tokens,
                        },
                    }

                encoded = json.dumps(resp_obj, ensure_ascii=False).encode("utf-8")
                self.send_response(200)
                self.send_header("Content-Type", "application/json")
                self.send_header("Content-Length", str(len(encoded)))
                self.end_headers()
                self.wfile.write(encoded)
                self.wfile.flush()

        return Handler
