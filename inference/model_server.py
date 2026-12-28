#!/usr/bin/env python3
"""Mini ML Platform 模型推理服务（共享预处理 + OpenAI 兼容 + Triton v2 协议 + Prometheus 探针）。

启动配置全部来自环境变量（由 InferenceService/平台注入，代码中不保存路径/密钥默认值）：
  MODEL_BUNDLE      训练导出的 model_bundle.pt 路径（优先）
  MODEL_DIR         模型目录（未设置 MODEL_BUNDLE 时读取其中的 model_bundle.pt）
  MODEL_NAME        对外模型名（默认读取 bundle.metadata.model_name）
  MODEL_VERSION     对外模型版本（默认读取 bundle.metadata.run_id 或 v1）
  PORT              监听端口（默认 8000，配置化）
  HOST              监听地址（默认 0.0.0.0）
  MAX_BODY_BYTES    请求体上限（默认 4 MiB）
"""

from __future__ import annotations

import json
import math
import os
import re
import signal
import sys
import threading
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from typing import Any
from urllib.parse import urlparse

import numpy as np
import torch

from ml_model import MLP
from ml_preprocess import (
    PREPROCESSOR_VERSION,
    load_model_bundle,
    parse_prompt_features,
    preprocess_inputs,
    softmax,
)

PORT = int(os.environ.get("PORT", "8000"))
HOST = os.environ.get("HOST", "0.0.0.0")
MAX_BODY_BYTES = int(os.environ.get("MAX_BODY_BYTES", str(4 * 1024 * 1024)))
VERSION = os.environ.get("MODEL_VERSION", "")
MODEL_NAME_ENV = os.environ.get("MODEL_NAME", "")


class Metrics:
    """线程安全的轻量 Prometheus 指标器（标准库，无额外依赖）。"""

    def __init__(self) -> None:
        self._lock = threading.Lock()
        self.requests_total: dict[tuple[str, str, str], int] = {}
        self.inference_total: dict[str, int] = {}
        self.errors_total: dict[str, int] = {}
        self.duration_sum: float = 0.0
        self.duration_count: int = 0
        self.inflight: int = 0
        self.started_at = time.time()
        self.ready = 0
        self.model_loaded = 0

    def observe(self, method: str, endpoint: str, status: int, duration: float, inference: bool = False) -> None:
        key = (method, endpoint, str(status))
        with self._lock:
            self.requests_total[key] = self.requests_total.get(key, 0) + 1
            if inference and status == 200:
                self.inference_total[endpoint] = self.inference_total.get(endpoint, 0) + 1
            if status >= 400:
                self.errors_total[endpoint] = self.errors_total.get(endpoint, 0) + 1
            self.duration_sum += duration
            self.duration_count += 1

    def inc_inflight(self, delta: int) -> int:
        with self._lock:
            self.inflight = max(0, self.inflight + delta)
            return self.inflight

    def set_ready(self, ready: bool) -> None:
        with self._lock:
            self.ready = 1 if ready else 0

    def set_loaded(self, loaded: bool) -> None:
        with self._lock:
            self.model_loaded = 1 if loaded else 0

    def render(self, model_name: str, model_version: str) -> bytes:
        with self._lock:
            requests = dict(self.requests_total)
            inferences = dict(self.inference_total)
            errors = dict(self.errors_total)
            duration_sum = self.duration_sum
            duration_count = self.duration_count
            inflight = self.inflight
            ready = self.ready
            loaded = self.model_loaded
            started = self.started_at
        lines = [
            "# HELP inference_model_loaded Whether the model bundle is loaded (1) or not (0).",
            "# TYPE inference_model_loaded gauge",
            f"inference_model_loaded {loaded}",
            "# HELP inference_model_ready Whether the service is ready to serve (1) or not (0).",
            "# TYPE inference_model_ready gauge",
            f"inference_model_ready {ready}",
            "# HELP inference_requests_inflight Number of in-flight inference requests.",
            "# TYPE inference_requests_inflight gauge",
            f"inference_requests_inflight {inflight}",
            "# HELP inference_requests_total Total HTTP requests by method, endpoint and status.",
            "# TYPE inference_requests_total counter",
        ]
        for (method, endpoint, status), value in sorted(requests.items()):
            lines.append(
                f'inference_requests_total{{method="{_escape(method)}",endpoint="{_escape(endpoint)}",status="{_escape(status)}"}} {value}'
            )
        lines += [
            "# HELP inference_inference_total Successful inference requests by endpoint.",
            "# TYPE inference_inference_total counter",
        ]
        for endpoint, value in sorted(inferences.items()):
            lines.append(f'inference_inference_total{{endpoint="{_escape(endpoint)}"}} {value}')
        lines += [
            "# HELP inference_errors_total Failed requests by endpoint.",
            "# TYPE inference_errors_total counter",
        ]
        for endpoint, value in sorted(errors.items()):
            lines.append(f'inference_errors_total{{endpoint="{_escape(endpoint)}"}} {value}')
        lines += [
            "# HELP inference_request_duration_seconds_sum Total request duration in seconds.",
            "# TYPE inference_request_duration_seconds_sum counter",
            f"inference_request_duration_seconds_sum {duration_sum:.6f}",
            "# HELP inference_request_duration_seconds_count Total observed requests.",
            "# TYPE inference_request_duration_seconds_count counter",
            f"inference_request_duration_seconds_count {duration_count}",
            "# HELP inference_model_info Model identity labels.",
            "# TYPE inference_model_info gauge",
            f'inference_model_info{{model="{_escape(model_name)}",version="{_escape(model_version)}",preprocessor_version="{PREPROCESSOR_VERSION}"}} 1',
            "# HELP inference_uptime_seconds Process uptime in seconds.",
            "# TYPE inference_uptime_seconds gauge",
            f"inference_uptime_seconds {time.time() - started:.3f}",
        ]
        return ("\n".join(lines) + "\n").encode("utf-8")


def _escape(value: str) -> str:
    return str(value).replace("\\", "\\\\").replace('"', '\\"').replace("\n", " ")


class ModelRuntime:
    """加载模型制品并在共享预处理上执行推理。"""

    def __init__(self, bundle_path: str, model_name_override: str, version_override: str) -> None:
        self.bundle_path = bundle_path
        self.bundle = load_model_bundle(bundle_path)
        cfg = self.bundle["model_config"]
        self.signature = self.bundle["signature"]
        self.metadata = self.bundle["metadata"]
        self.preprocessor = self.bundle["preprocessor"]
        self.model = MLP(
            int(cfg["input_dim"]), int(cfg["num_classes"]), int(cfg["hidden"]),
        )
        self.model.load_state_dict(self.bundle["state_dict"], strict=True)
        self.model.eval()
        self.input_dim = int(cfg["input_dim"])
        self.num_classes = int(cfg["num_classes"])
        self.input_name = "input__0"
        self.output_name = "output__0"
        inferred_name = self.metadata.get("model_name") if isinstance(self.metadata, dict) else ""
        self.model_name = model_name_override or str(inferred_name or "mlp-model")
        self.model_version = version_override or str(
            (self.metadata.get("run_id") if isinstance(self.metadata, dict) else "") or "v1"
        )
        self._lock = threading.Lock()

    def predict(self, raw_features: Any) -> tuple[np.ndarray, np.ndarray, np.ndarray]:
        features = preprocess_inputs(raw_features, self.preprocessor)
        tensor = torch.from_numpy(features)
        with self._lock, torch.no_grad():
            logits = self.model(tensor).detach().cpu().numpy().astype(np.float32)
        if logits.shape[1] != self.num_classes:
            raise RuntimeError(f"model returned {logits.shape[1]} classes, expected {self.num_classes}")
        probs = softmax(logits)
        class_ids = np.argmax(probs, axis=1).astype(np.int64)
        return probs, class_ids, logits

    def triton_metadata(self) -> dict[str, Any]:
        return {
            "name": self.model_name,
            "versions": [self.model_version],
            "platform": "pytorch_mlp",
            "inputs": [{
                "name": self.input_name,
                "datatype": "FP32",
                "shape": [-1, self.input_dim],
            }],
            "outputs": [{
                "name": self.output_name,
                "datatype": "FP32",
                "shape": [-1, self.num_classes],
            }, {
                "name": "class_ids",
                "datatype": "INT64",
                "shape": [-1],
            }],
            "default_model_filename": os.path.basename(self.bundle_path),
            "backend": "python",
        }

    def triton_config(self) -> dict[str, Any]:
        return {
            "name": self.model_name,
            "platform": "pytorch_mlp",
            "backend": "pytorch",
            "version_policy": {"latest": {"num_versions": 1}},
            "max_batch_size": 0,
            "input": [{
                "name": self.input_name,
                "data_type": "TYPE_FP32",
                "dims": [self.input_dim],
                "reshape": {"shape": ["-1", str(self.input_dim)]},
                "allow_ragged_batch": False,
            }],
            "output": [{
                "name": self.output_name,
                "data_type": "TYPE_FP32",
                "dims": [self.num_classes],
            }, {
                "name": "class_ids",
                "data_type": "TYPE_INT64",
                "dims": [1],
            }],
            "instance_group": [{"count": 1, "kind": "KIND_CPU"}],
        }


class Handler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"
    server_version = "MiniMLModelServer/1.0"
    runtime: ModelRuntime
    metrics: Metrics

    def log_message(self, fmt: str, *args: Any) -> None:
        # 使用统一访问日志格式输出到 stderr，保留可观测性且避免 BaseHTTPRequestHandler 默认标准输出
        sys.stderr.write("[model-server] %s - %s\n" % (self.address_string(), fmt % args))

    # ---- response helpers ----
    def _send_bytes(self, status: int, content_type: str, payload: bytes) -> None:
        self.send_response(status)
        self.send_header("Content-Type", content_type)
        self.send_header("Content-Length", str(len(payload)))
        self.send_header("X-Model-Name", self.runtime.model_name)
        self.send_header("X-Model-Version", self.runtime.model_version)
        self.send_header("Connection", "close")
        self.end_headers()
        if payload:
            self.wfile.write(payload)

    def _send_json(self, status: int, obj: Any) -> None:
        self._send_bytes(status, "application/json", json.dumps(obj, ensure_ascii=False).encode("utf-8"))

    def _send_openai_error(self, status: int, message: str, err_type: str, code: str) -> None:
        self._send_json(status, {"error": {"message": message, "type": err_type, "code": code}})

    def _send_triton_error(self, status: int, message: str, code: str = "INVALID_ARGUMENT") -> None:
        self._send_json(status, {"error": {"code": code, "message": message}})

    def _read_json(self) -> tuple[dict[str, Any] | None, str | None]:
        raw_len = self.headers.get("Content-Length", "0")
        try:
            length = int(raw_len)
        except ValueError:
            return None, "invalid Content-Length"
        if length < 0 or length > MAX_BODY_BYTES:
            return None, f"request body too large (max {MAX_BODY_BYTES} bytes)"
        data = self.rfile.read(length) if length else b"{}"
        try:
            payload = json.loads(data.decode("utf-8") or "{}")
        except (UnicodeDecodeError, json.JSONDecodeError) as exc:
            return None, f"invalid JSON body: {exc}"
        if not isinstance(payload, dict):
            return None, "JSON body must be an object"
        return payload, None

    def _path(self) -> str:
        return urlparse(self.path).path.rstrip("/") or "/"

    def _record(self, method: str, endpoint: str, status: int, started: float, inference: bool = False) -> None:
        self.metrics.observe(method, endpoint, status, time.time() - started, inference=inference)

    # ---- routing ----
    def do_GET(self) -> None:
        started = time.time()
        path = self._path()
        try:
            status = self._handle_get(path)
        except Exception as exc:  # noqa: BLE001
            print(f"[model-server] GET {path} failed: {exc}", flush=True)
            self._send_triton_error(500, "internal server error", "INTERNAL")
            status = 500
        self._record("GET", _endpoint_label(path), status, started)

    def do_POST(self) -> None:
        started = time.time()
        path = self._path()
        inference = path.endswith("/infer") or path in ("/v1/completions", "/v1/chat/completions")
        status = 500
        if inference:
            self.metrics.inc_inflight(1)
        try:
            status = self._handle_post(path)
        except Exception as exc:  # noqa: BLE001
            print(f"[model-server] POST {path} failed: {exc}", flush=True)
            self._send_triton_error(500, "internal server error", "INTERNAL")
            status = 500
        finally:
            if inference:
                self.metrics.inc_inflight(-1)
        self._record("POST", _endpoint_label(path), status, started, inference=inference)

    def _handle_get(self, path: str) -> int:
        if path in ("/healthz", "/health"):
            self._send_json(200, {"status": "ok", "model": self.runtime.model_name, "version": self.runtime.model_version})
            return 200
        if path == "/readyz":
            if self.metrics.ready:
                self._send_json(200, {"status": "ready", "model": self.runtime.model_name})
                return 200
            self._send_json(503, {"status": "not_ready"})
            return 503
        if path in ("/v2/health/live", "/v2/health/ready"):
            if path.endswith("ready") and not self.metrics.ready:
                self._send_bytes(503, "text/plain", b"")
                return 503
            self._send_bytes(200, "text/plain", b"")
            return 200
        if path == "/metrics":
            self._send_bytes(200, "text/plain; version=0.0.4", self.metrics.render(self.runtime.model_name, self.runtime.model_version))
            return 200
        if path == "/v1/models":
            self._send_json(200, {
                "object": "list",
                "data": [{
                    "id": self.runtime.model_name,
                    "object": "model",
                    "created": int(self.metrics.started_at),
                    "owned_by": "mini-ml-platform",
                    "version": self.runtime.model_version,
                }],
            })
            return 200
        if path == "/v2/models":
            self._send_json(200, {"models": [self.runtime.triton_metadata()]})
            return 200
        versioned = re.fullmatch(r"/v2/models/([^/]+)/versions/([^/]+)", path)
        plain = re.fullmatch(r"/v2/models/([^/]+)", path)
        if versioned:
            name, version = versioned.group(1), versioned.group(2)
            if name != self.runtime.model_name or version != self.runtime.model_version:
                self._send_triton_error(404, f"model {name} version {version} not found", "NOT_FOUND")
                return 404
            self._send_json(200, self.runtime.triton_metadata())
            return 200
        if plain:
            name = plain.group(1)
            if name != self.runtime.model_name:
                self._send_triton_error(404, f"model {name} not found", "NOT_FOUND")
                return 404
            self._send_json(200, self.runtime.triton_metadata())
            return 200
        cfg_match = re.fullmatch(r"/v2/models/([^/]+)/config", path)
        if cfg_match:
            name = cfg_match.group(1)
            if name != self.runtime.model_name:
                self._send_triton_error(404, f"model {name} not found", "NOT_FOUND")
                return 404
            self._send_json(200, self.runtime.triton_config())
            return 200
        self._send_triton_error(404, f"path {path} not found", "NOT_FOUND")
        return 404

    def _handle_post(self, path: str) -> int:
        if path == "/v1/completions":
            return self._handle_openai_completions()
        if path == "/v1/chat/completions":
            return self._handle_openai_chat()
        infer_match = re.fullmatch(r"/v2/models/([^/]+)(?:/versions/([^/]+))?/infer", path)
        if infer_match:
            name, version = infer_match.group(1), infer_match.group(2)
            if name != self.runtime.model_name:
                self._send_triton_error(404, f"model {name} not found", "NOT_FOUND")
                return 404
            if version and version != self.runtime.model_version:
                self._send_triton_error(404, f"model {name} version {version} not found", "NOT_FOUND")
                return 404
            return self._handle_triton_infer()
        self._send_triton_error(404, f"path {path} not found", "NOT_FOUND")
        return 404

    # ---- OpenAI ----
    def _check_openai_model(self, payload: dict[str, Any]) -> bool:
        requested = payload.get("model")
        if requested and str(requested) != self.runtime.model_name:
            self._send_openai_error(404, f"model {requested!r} not found", "invalid_request_error", "model_not_found")
            return False
        return True

    def _extract_prompt_features(self, prompt: Any) -> list[float]:
        if isinstance(prompt, list):
            return parse_prompt_features(json.dumps(prompt), self.runtime.input_dim)
        return parse_prompt_features(prompt, self.runtime.input_dim)

    def _completion_payload(self, prompt: Any, payload: dict[str, Any], include_usage: bool = True) -> dict[str, Any]:
        features = self._extract_prompt_features(prompt)
        probs, class_ids, _ = self.runtime.predict(features)
        prob = probs[0]
        class_id = int(class_ids[0])
        top = np.argsort(-prob)[:5]
        logprob = math.log(max(float(prob[class_id]), 1e-12))
        text = str(class_id)
        result: dict[str, Any] = {
            "id": f"cmpl-{self.runtime.model_version}-{int(time.time() * 1000)}",
            "object": "text_completion",
            "created": int(time.time()),
            "model": self.runtime.model_name,
            "choices": [{
                "text": text,
                "index": 0,
                "logprobs": {
                    "tokens": [text],
                    "token_logprobs": [logprob],
                    "top_logprobs": [{str(int(i)): float(prob[i]) for i in top}],
                },
                "finish_reason": "stop",
            }],
        }
        if include_usage:
            result["usage"] = {
                "prompt_tokens": self.runtime.input_dim,
                "completion_tokens": 1,
                "total_tokens": self.runtime.input_dim + 1,
            }
        return result

    def _handle_openai_completions(self) -> int:
        payload, err = self._read_json()
        if err or payload is None:
            self._send_openai_error(400, err or "invalid body", "invalid_request_error", "invalid_json")
            return 400
        if not self._check_openai_model(payload):
            return 404
        prompt = payload.get("prompt")
        if prompt is None:
            self._send_openai_error(400, "prompt is required", "invalid_request_error", "prompt_required")
            return 400
        stream = bool(payload.get("stream"))
        try:
            completion = self._completion_payload(prompt, payload, include_usage=True)
        except ValueError as exc:
            self._send_openai_error(400, str(exc), "invalid_request_error", "invalid_prompt")
            return 400
        if stream:
            self.send_response(200)
            self.send_header("Content-Type", "text/event-stream")
            self.send_header("Cache-Control", "no-cache")
            self.send_header("Connection", "close")
            self.send_header("X-Model-Name", self.runtime.model_name)
            self.send_header("X-Model-Version", self.runtime.model_version)
            self.end_headers()
            chunk = {
                "id": completion["id"],
                "object": "text_completion",
                "created": completion["created"],
                "model": completion["model"],
                "choices": [{
                    "text": completion["choices"][0]["text"],
                    "index": 0,
                    "logprobs": completion["choices"][0]["logprobs"],
                    "finish_reason": "stop",
                }],
            }
            try:
                self.wfile.write(("data: " + json.dumps(chunk, ensure_ascii=False) + "\n\n").encode("utf-8"))
                self.wfile.write(b"data: [DONE]\n\n")
                self.wfile.flush()
            except (BrokenPipeError, ConnectionResetError) as exc:
                print(f"[model-server] streaming client disconnected: {exc}", flush=True)
                return 499
            return 200
        self._send_json(200, completion)
        return 200

    def _handle_openai_chat(self) -> int:
        payload, err = self._read_json()
        if err or payload is None:
            self._send_openai_error(400, err or "invalid body", "invalid_request_error", "invalid_json")
            return 400
        if not self._check_openai_model(payload):
            return 404
        messages = payload.get("messages")
        if not isinstance(messages, list) or not messages:
            self._send_openai_error(400, "messages is required", "invalid_request_error", "messages_required")
            return 400
        prompt = messages[-1].get("content") if isinstance(messages[-1], dict) else None
        stream = bool(payload.get("stream"))
        try:
            completion = self._completion_payload(prompt, payload, include_usage=True)
        except ValueError as exc:
            self._send_openai_error(400, str(exc), "invalid_request_error", "invalid_prompt")
            return 400
        chat_id = completion["id"].replace("cmpl-", "chatcmpl-")
        created = completion["created"]
        if stream:
            self.send_response(200)
            self.send_header("Content-Type", "text/event-stream")
            self.send_header("Cache-Control", "no-cache")
            self.send_header("Connection", "close")
            self.send_header("X-Model-Name", self.runtime.model_name)
            self.send_header("X-Model-Version", self.runtime.model_version)
            self.end_headers()
            first = {
                "id": chat_id, "object": "chat.completion.chunk", "created": created,
                "model": self.runtime.model_name,
                "choices": [{"index": 0, "delta": {"role": "assistant", "content": completion["choices"][0]["text"]}, "finish_reason": None}],
            }
            final = {
                "id": chat_id, "object": "chat.completion.chunk", "created": created,
                "model": self.runtime.model_name,
                "choices": [{"index": 0, "delta": {}, "finish_reason": "stop"}],
                "usage": completion["usage"],
            }
            try:
                self.wfile.write(("data: " + json.dumps(first, ensure_ascii=False) + "\n\n").encode("utf-8"))
                self.wfile.write(("data: " + json.dumps(final, ensure_ascii=False) + "\n\n").encode("utf-8"))
                self.wfile.write(b"data: [DONE]\n\n")
                self.wfile.flush()
            except (BrokenPipeError, ConnectionResetError) as exc:
                print(f"[model-server] streaming client disconnected: {exc}", flush=True)
                return 499
            return 200
        self._send_json(200, {
            "id": chat_id,
            "object": "chat.completion",
            "created": created,
            "model": self.runtime.model_name,
            "choices": [{
                "index": 0,
                "message": {"role": "assistant", "content": completion["choices"][0]["text"]},
                "logprobs": completion["choices"][0]["logprobs"],
                "finish_reason": "stop",
            }],
            "usage": completion["usage"],
        })
        return 200

    # ---- Triton / KServe v2 ----
    def _handle_triton_infer(self) -> int:
        payload, err = self._read_json()
        if err or payload is None:
            self._send_triton_error(400, err or "invalid body", "INVALID_ARGUMENT")
            return 400
        inputs = payload.get("inputs")
        if not isinstance(inputs, list) or not inputs:
            self._send_triton_error(400, "inputs is required and must be a non-empty array", "INVALID_ARGUMENT")
            return 400
        input_meta = inputs[0]
        if not isinstance(input_meta, dict):
            self._send_triton_error(400, "input entry must be an object", "INVALID_ARGUMENT")
            return 400
        name = str(input_meta.get("name", ""))
        if name not in (self.runtime.input_name, "features", "input"):
            self._send_triton_error(400, f"unknown input name {name!r}; expected {self.runtime.input_name}", "INVALID_ARGUMENT")
            return 400
        datatype = str(input_meta.get("datatype", "FP32")).upper()
        if datatype not in ("FP32", "FLOAT32"):
            self._send_triton_error(400, f"unsupported datatype {datatype}; expected FP32", "INVALID_ARGUMENT")
            return 400
        shape = input_meta.get("shape")
        data = input_meta.get("data")
        if not isinstance(shape, list) or not isinstance(data, list):
            self._send_triton_error(400, "input requires shape array and data array", "INVALID_ARGUMENT")
            return 400
        flat: list[float] = []
        for item in data:
            if isinstance(item, bool) or not isinstance(item, (int, float)):
                self._send_triton_error(400, "input data must be numeric", "INVALID_ARGUMENT")
                return 400
            flat.append(float(item))
        dims = [int(s) if isinstance(s, int) else -1 for s in shape]
        if dims and dims[-1] != self.runtime.input_dim:
            self._send_triton_error(
                400, f"last input dimension must be {self.runtime.input_dim}, got {dims[-1]}", "INVALID_ARGUMENT")
            return 400
        if len(flat) == 0 or len(flat) % self.runtime.input_dim != 0:
            self._send_triton_error(
                400, f"input data length {len(flat)} is not a positive multiple of {self.runtime.input_dim}", "INVALID_ARGUMENT")
            return 400
        batch_shape = dims[:-1] if len(dims) > 1 else [1]
        fixed_product = 1
        wildcard = False
        for dim in batch_shape:
            if dim == -1:
                wildcard = True
            elif dim > 0:
                fixed_product *= dim
        expected_batch = len(flat) // self.runtime.input_dim
        if not wildcard and fixed_product != expected_batch:
            self._send_triton_error(
                400, f"shape {dims} does not match {len(flat)} values (expected batch {expected_batch})", "INVALID_ARGUMENT")
            return 400
        try:
            probs, class_ids, _ = self.runtime.predict(np.asarray(flat, dtype=np.float32).reshape(expected_batch, self.runtime.input_dim))
        except ValueError as exc:
            self._send_triton_error(400, str(exc), "INVALID_ARGUMENT")
            return 400
        requested_outputs = payload.get("outputs")
        wanted: set[str] | None = None
        if isinstance(requested_outputs, list) and requested_outputs:
            wanted = {str(o.get("name")) for o in requested_outputs if isinstance(o, dict) and o.get("name")}
        outputs: list[dict[str, Any]] = []
        if wanted is None or self.runtime.output_name in wanted:
            outputs.append({
                "name": self.runtime.output_name,
                "shape": [expected_batch, self.runtime.num_classes],
                "datatype": "FP32",
                "data": probs.reshape(-1).tolist(),
            })
        if wanted is None or "class_ids" in wanted:
            outputs.append({
                "name": "class_ids",
                "shape": [expected_batch],
                "datatype": "INT64",
                "data": class_ids.reshape(-1).tolist(),
            })
        self._send_json(200, {
            "model_name": self.runtime.model_name,
            "model_version": self.runtime.model_version,
            "id": f"infer-{int(time.time() * 1000)}",
            "outputs": outputs,
        })
        return 200


def _endpoint_label(path: str) -> str:
    if path.endswith("/infer"):
        return "/v2/models/:model/infer"
    if path.startswith("/v2/models") and path.endswith("/config"):
        return "/v2/models/:model/config"
    return path


def resolve_bundle_path() -> str:
    explicit = os.environ.get("MODEL_BUNDLE", "").strip()
    if explicit:
        return explicit
    model_dir = os.environ.get("MODEL_DIR", "").strip()
    if model_dir:
        candidate = os.path.join(model_dir, "model_bundle.pt")
        if os.path.isfile(candidate):
            return candidate
        legacy = os.path.join(model_dir, "model.pt")
        if os.path.isfile(legacy):
            return legacy
    raise ValueError("MODEL_BUNDLE or MODEL_DIR (containing model_bundle.pt) must be configured")


def main() -> int:
    try:
        bundle_path = resolve_bundle_path()
        runtime = ModelRuntime(bundle_path, MODEL_NAME_ENV, VERSION)
    except Exception as exc:  # noqa: BLE001
        print(f"[model-server] startup failed: {exc}", flush=True)
        return 1

    metrics = Metrics()
    metrics.set_loaded(True)
    metrics.set_ready(True)
    Handler.runtime = runtime
    Handler.metrics = metrics

    class ReusableThreadingHTTPServer(ThreadingHTTPServer):
        allow_reuse_address = True
        daemon_threads = True

    server = ReusableThreadingHTTPServer((HOST, PORT), Handler)

    def _shutdown(signum, _frame):
        print(f"[model-server] received signal {signum}, shutting down", flush=True)
        metrics.set_ready(False)
        threading.Thread(target=server.shutdown, daemon=True).start()

    signal.signal(signal.SIGTERM, _shutdown)
    signal.signal(signal.SIGINT, _shutdown)

    print(
        f"[model-server] listening on {HOST}:{PORT} model={runtime.model_name} "
        f"version={runtime.model_version} input_dim={runtime.input_dim} classes={runtime.num_classes} "
        f"bundle={bundle_path}",
        flush=True,
    )
    try:
        server.serve_forever(poll_interval=0.2)
    finally:
        metrics.set_ready(False)
        server.server_close()
        print("[model-server] stopped", flush=True)
    return 0


if __name__ == "__main__":
    sys.exit(main())