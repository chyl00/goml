#!/usr/bin/env python3
"""阶段 C 本地推理后端（kind 集群内运行，OpenAI 兼容 + 流式 + vLLM 风格 /metrics）。

用途：在无 GPU 的 kind 集群里验证 InferenceService CRD/Controller 的
Deployment 管理、滚动更新、健康检查、自动扩缩容；真实 LLM 推理由宿主机 GPU 上的 vLLM 承担。
"""
import json
import os
import threading
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

VERSION = os.environ.get("MODEL_VERSION", "v1")
MODEL_NAME = os.environ.get("MODEL_NAME", "mock-qwen")
TOKEN_DELAY_MS = int(os.environ.get("TOKEN_DELAY_MS", "30"))
TTFT_MS = int(os.environ.get("TTFT_MS", "20"))
MAX_TOKENS = int(os.environ.get("MAX_TOKENS", "8"))
PORT = int(os.environ.get("PORT", "8000"))

_metrics_lock = threading.Lock()
_running = 0
_waiting = 0
_gpu_cache = 0.0


def _token_text(i: int) -> str:
    words = ["hello", " from", " mini", " inference", " platform", " mock", " model", " ok", " done", "!"]
    return words[i % len(words)]


class Handler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, fmt, *args):
        return None

    def _send_json(self, status: int, obj: dict):
        body = json.dumps(obj, ensure_ascii=False).encode()
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.send_header("X-Model-Version", VERSION)
        self.end_headers()
        self.wfile.write(body)

    def do_GET(self):
        global _gpu_cache
        if self.path in ("/health", "/healthz", "/readyz", "/v2/health/live", "/v2/health/ready"):
            self._send_json(200, {"status": "ok", "model": MODEL_NAME, "version": VERSION})
            return
        if self.path == "/v1/models":
            self._send_json(200, {
                "object": "list",
                "data": [{"id": MODEL_NAME, "object": "model", "created": int(time.time()), "owned_by": "mock"}],
            })
            return
        if self.path == "/metrics":
            with _metrics_lock:
                running, waiting, cache = _running, _waiting, _gpu_cache
            lines = [
                "# HELP vllm:num_requests_running Number of requests currently running.",
                "# TYPE vllm:num_requests_running gauge",
                f"vllm:num_requests_running {running}",
                "# HELP vllm:num_requests_waiting Number of requests waiting.",
                "# TYPE vllm:num_requests_waiting gauge",
                f"vllm:num_requests_waiting {waiting}",
                "# HELP vllm:gpu_cache_usage_perc GPU KV-cache usage (0-1).",
                "# TYPE vllm:gpu_cache_usage_perc gauge",
                f"vllm:gpu_cache_usage_perc {cache:.3f}",
                "",
            ]
            body = "\n".join(lines).encode()
            self.send_response(200)
            self.send_header("Content-Type", "text/plain; version=0.0.4")
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            self.wfile.write(body)
            return
        self._send_json(404, {"error": "not found"})

    def do_POST(self):
        global _running, _waiting, _gpu_cache
        if self.path not in ("/v1/chat/completions", "/v1/completions"):
            self._send_json(404, {"error": "not found"})
            return
        length = int(self.headers.get("Content-Length", "0"))
        try:
            payload = json.loads(self.rfile.read(length) or b"{}")
        except Exception:
            self._send_json(400, {"error": {"message": "invalid json"}})
            return
        stream = bool(payload.get("stream"))
        max_tokens = int(payload.get("max_tokens") or MAX_TOKENS)
        max_tokens = max(1, min(max_tokens, 64))
        prompt_tokens = 12
        completion_tokens = max_tokens

        with _metrics_lock:
            _running += 1
            if _running > 2:
                _waiting = _running - 2
            _gpu_cache = min(0.95, 0.15 + _running * 0.35)
        try:
            if stream:
                self.send_response(200)
                self.send_header("Content-Type", "text/event-stream")
                self.send_header("Cache-Control", "no-cache")
                self.send_header("Connection", "close")
                self.send_header("X-Model-Version", VERSION)
                self.end_headers()
                if TTFT_MS > 0:
                    time.sleep(TTFT_MS / 1000.0)
                for i in range(completion_tokens):
                    if TOKEN_DELAY_MS > 0 and i > 0:
                        time.sleep(TOKEN_DELAY_MS / 1000.0)
                    delta = {"role": "assistant", "content": _token_text(i)} if i == 0 else {"content": _token_text(i)}
                    chunk = {
                        "id": f"chatcmpl-{VERSION}-{int(time.time() * 1000)}",
                        "object": "chat.completion.chunk",
                        "created": int(time.time()),
                        "model": MODEL_NAME,
                        "choices": [{"index": 0, "delta": delta, "finish_reason": None}],
                    }
                    self.wfile.write(("data: " + json.dumps(chunk) + "\n\n").encode())
                    self.wfile.flush()
                final = {
                    "id": f"chatcmpl-{VERSION}-{int(time.time() * 1000)}",
                    "object": "chat.completion.chunk",
                    "created": int(time.time()),
                    "model": MODEL_NAME,
                    "choices": [{"index": 0, "delta": {}, "finish_reason": "stop"}],
                    "usage": {"prompt_tokens": prompt_tokens, "completion_tokens": completion_tokens,
                              "total_tokens": prompt_tokens + completion_tokens},
                }
                self.wfile.write(("data: " + json.dumps(final) + "\n\n").encode())
                self.wfile.write(b"data: [DONE]\n\n")
                self.wfile.flush()
            else:
                time.sleep((TTFT_MS + TOKEN_DELAY_MS * completion_tokens) / 1000.0)
                content = "".join(_token_text(i) for i in range(completion_tokens))
                self._send_json(200, {
                    "id": f"chatcmpl-{VERSION}-{int(time.time() * 1000)}",
                    "object": "chat.completion",
                    "created": int(time.time()),
                    "model": MODEL_NAME,
                    "choices": [{"index": 0, "message": {"role": "assistant", "content": content}, "finish_reason": "stop"}],
                    "usage": {"prompt_tokens": prompt_tokens, "completion_tokens": completion_tokens,
                              "total_tokens": prompt_tokens + completion_tokens},
                    "version": VERSION,
                })
        except (BrokenPipeError, ConnectionResetError) as exc:
            print(f"[mock-server] client disconnected: {exc}", flush=True)
        finally:
            with _metrics_lock:
                _running = max(0, _running - 1)
                _waiting = max(0, _running - 2)
                _gpu_cache = min(0.95, 0.15 + _running * 0.35)


if __name__ == "__main__":
    print(f"mock inference server listening on :{PORT} model={MODEL_NAME} version={VERSION}", flush=True)
    ThreadingHTTPServer(("0.0.0.0", PORT), Handler).serve_forever()
