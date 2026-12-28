from __future__ import annotations

import json
import os
import sys
import tempfile
import threading
import time
import unittest
import urllib.error
import urllib.request
from pathlib import Path
from unittest import mock

import numpy as np
import torch

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "training"))
sys.path.insert(0, str(ROOT / "inference"))

import model_server  # noqa: E402
from ml_model import MLP  # noqa: E402
from ml_preprocess import (  # noqa: E402
    fit_preprocessor,
    load_model_bundle,
    make_signature,
    save_model_bundle,
    softmax,
    transform_features,
)


def make_bundle(tmp: str) -> tuple[str, str, np.ndarray, np.ndarray]:
    x_train = np.array([[0.0, 1.0, 2.0], [3.0, 2.0, 1.0], [1.0, 1.0, 1.0], [0.5, 0.5, 0.5]], dtype=np.float32)
    state = fit_preprocessor(x_train)
    torch.manual_seed(0)
    model = MLP(3, 2, 8)
    model.eval()
    bundle = {
        "state_dict": model.state_dict(),
        "model_config": {"input_dim": 3, "hidden": 8, "num_classes": 2},
        "preprocessor": state,
        "signature": make_signature(3, 2),
        "metadata": {"model_name": "unit-mlp", "run_id": "run-unit"},
    }
    path = os.path.join(tmp, "model_bundle.pt")
    save_model_bundle(path, bundle)
    return path, "unit-mlp", model, x_train


class ModelServerTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.tmp = tempfile.TemporaryDirectory()
        bundle_path, name, model, x_train = make_bundle(cls.tmp.name)
        cls.bundle_path = bundle_path
        cls.model_name = name
        cls.model = model
        cls.bundle = load_model_bundle(bundle_path)
        cls.preprocessor = cls.bundle["preprocessor"]
        cls.runtime = model_server.ModelRuntime(bundle_path, name, "v-test")
        cls.metrics = model_server.Metrics()
        cls.metrics.set_loaded(True)
        cls.metrics.set_ready(True)
        model_server.Handler.runtime = cls.runtime
        model_server.Handler.metrics = cls.metrics
        cls.server = model_server.ThreadingHTTPServer(("127.0.0.1", 0), model_server.Handler)
        cls.port = cls.server.server_address[1]
        cls.base = f"http://127.0.0.1:{cls.port}"
        cls.thread = threading.Thread(target=cls.server.serve_forever, kwargs={"poll_interval": 0.05}, daemon=True)
        cls.thread.start()
        cls.sample = np.array([1.0, 2.0, 3.0], dtype=np.float32)

    @classmethod
    def tearDownClass(cls):
        cls.server.shutdown()
        cls.server.server_close()
        cls.thread.join(timeout=2)
        cls.tmp.cleanup()

    def request(self, method: str, path: str, body: dict | None = None) -> tuple[int, dict | str, dict]:
        data = json.dumps(body).encode("utf-8") if body is not None else None
        req = urllib.request.Request(self.base + path, data=data, method=method)
        if data is not None:
            req.add_header("Content-Type", "application/json")
        try:
            with urllib.request.urlopen(req, timeout=5) as resp:
                raw = resp.read().decode("utf-8")
                return resp.status, raw, dict(resp.headers)
        except urllib.error.HTTPError as exc:
            raw = exc.read().decode("utf-8")
            return exc.code, raw, dict(exc.headers)

    def test_health_ready_models_and_metrics(self):
        for path in ("/healthz", "/health", "/readyz", "/v2/health/live", "/v2/health/ready"):
            status, body, _ = self.request("GET", path)
            self.assertEqual(status, 200, f"{path}: {body}")
        status, raw, _ = self.request("GET", "/v1/models")
        self.assertEqual(status, 200)
        self.assertEqual(json.loads(raw)["data"][0]["id"], self.model_name)
        status, raw, _ = self.request("GET", "/v2/models")
        models = json.loads(raw)["models"]
        self.assertEqual(models[0]["name"], self.model_name)
        self.assertEqual(models[0]["versions"], ["v-test"])
        status, raw, _ = self.request("GET", f"/v2/models/{self.model_name}/config")
        self.assertEqual(status, 200)
        self.assertEqual(json.loads(raw)["max_batch_size"], 0)
        status, raw, headers = self.request("GET", "/metrics")
        self.assertEqual(status, 200)
        self.assertIn("text/plain", headers.get("Content-Type", ""))
        self.assertIn("inference_model_loaded 1", raw)
        self.assertIn("inference_requests_total", raw)

    def test_triton_infer_matches_training_preprocess(self):
        expected_features = transform_features(self.sample.reshape(1, -1), self.preprocessor)
        with torch.no_grad():
            expected_logits = self.model(torch.from_numpy(expected_features)).numpy()
        expected_probs = softmax(expected_logits)[0]
        body = {"inputs": [{"name": "input__0", "shape": [1, 3], "datatype": "FP32", "data": [1.0, 2.0, 3.0]}]}
        status, raw, _ = self.request("POST", f"/v2/models/{self.model_name}/versions/v-test/infer", body)
        self.assertEqual(status, 200, raw)
        parsed = json.loads(raw)
        outputs = {o["name"]: o for o in parsed["outputs"]}
        self.assertEqual(outputs["output__0"]["shape"], [1, 2])
        self.assertTrue(np.allclose(outputs["output__0"]["data"], expected_probs.tolist(), atol=1e-6))
        self.assertEqual(outputs["class_ids"]["data"][0], int(np.argmax(expected_probs)))
        self.assertEqual(parsed["model_name"], self.model_name)
        self.assertEqual(parsed["model_version"], "v-test")

    def test_openai_completions_chat_and_stream(self):
        status, raw, _ = self.request("POST", "/v1/completions", {
            "model": self.model_name, "prompt": "1.0, 2.0, 3.0", "max_tokens": 1,
        })
        self.assertEqual(status, 200, raw)
        parsed = json.loads(raw)
        self.assertEqual(parsed["object"], "text_completion")
        self.assertEqual(parsed["model"], self.model_name)
        self.assertEqual(parsed["usage"]["prompt_tokens"], 3)
        with torch.no_grad():
            expected = int(torch.argmax(self.model(torch.from_numpy(transform_features(self.sample.reshape(1, -1), self.preprocessor)))).item())
        self.assertEqual(parsed["choices"][0]["text"], str(expected))

        status, raw, _ = self.request("POST", "/v1/chat/completions", {
            "model": self.model_name, "messages": [{"role": "user", "content": "[1.0,2.0,3.0]"}],
        })
        self.assertEqual(status, 200, raw)
        self.assertEqual(json.loads(raw)["object"], "chat.completion")

        # 非流式与流式输出必须给出同一类别
        req = urllib.request.Request(
            self.base + "/v1/completions",
            data=json.dumps({"model": self.model_name, "prompt": "1 2 3", "stream": True}).encode("utf-8"),
            headers={"Content-Type": "application/json"}, method="POST",
        )
        with urllib.request.urlopen(req, timeout=5) as resp:
            text = resp.read().decode("utf-8")
        self.assertIn("data: [DONE]", text)
        self.assertIn(f'"text": "{expected}"', text)

    def test_error_paths(self):
        status, raw, _ = self.request("POST", f"/v2/models/{self.model_name}/infer", {
            "inputs": [{"name": "input__0", "shape": [1, 2], "datatype": "FP32", "data": [1.0, 2.0]}],
        })
        self.assertEqual(status, 400, raw)
        self.assertIn("INVALID_ARGUMENT", raw)
        status, raw, _ = self.request("POST", f"/v2/models/other/infer", {
            "inputs": [{"name": "input__0", "shape": [1, 3], "datatype": "FP32", "data": [1, 2, 3]}],
        })
        self.assertEqual(status, 404, raw)
        self.assertIn("NOT_FOUND", raw)
        status, raw, _ = self.request("POST", "/v1/completions", {"model": "other", "prompt": "1,2,3"})
        self.assertEqual(status, 404, raw)
        self.assertIn("model_not_found", raw)
        status, raw, _ = self.request("POST", "/v1/completions", {"model": self.model_name, "prompt": "abc"})
        self.assertEqual(status, 400, raw)
        self.assertIn("invalid_prompt", raw)

    def test_resolve_bundle_path_requires_config(self):
        with mock.patch.dict(os.environ, {"MODEL_BUNDLE": "", "MODEL_DIR": ""}, clear=False):
            with self.assertRaises(ValueError):
                model_server.resolve_bundle_path()
        with mock.patch.dict(os.environ, {"MODEL_BUNDLE": "", "MODEL_DIR": self.tmp.name}, clear=False):
            self.assertEqual(model_server.resolve_bundle_path(), self.bundle_path)


if __name__ == "__main__":
    unittest.main()