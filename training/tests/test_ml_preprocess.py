from __future__ import annotations

import json
import os
import sys
import tempfile
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "training"))

import numpy as np  # noqa: E402

import ml_preprocess as mp  # noqa: E402


class PreprocessTest(unittest.TestCase):
    def test_generate_synthetic_deterministic_and_valid(self):
        x_train, y_train, x_val, y_val = mp.generate_synthetic(100, 6, 3, seed=7)
        self.assertEqual(x_train.shape, (80, 6))
        self.assertEqual(x_val.shape, (20, 6))
        self.assertEqual(y_train.shape, (80,))
        self.assertTrue(np.all(np.isfinite(x_train)))
        self.assertTrue(set(np.unique(y_train)).issubset({0, 1, 2}))
        again = mp.generate_synthetic(100, 6, 3, seed=7)
        self.assertTrue(np.array_equal(x_train, again[0]))
        with self.assertRaises(ValueError):
            mp.generate_synthetic(0, 6, 3)
        with self.assertRaises(ValueError):
            mp.generate_synthetic(1, 6, 3)

    def test_fit_transform_shared_for_batch_and_prompt(self):
        x_train, _, x_val, _ = mp.generate_synthetic(64, 5, 2, seed=1)
        state = mp.fit_preprocessor(x_train)
        self.assertEqual(state["feature_dim"], 5)
        self.assertTrue(all(v > 0 for v in state["std"]))
        transformed = mp.transform_features(x_val[:2], state)
        self.assertEqual(transformed.dtype, np.float32)
        self.assertEqual(transformed.shape, (2, 5))
        # 推理入口的数值 prompt 与训练侧 transform 必须逐元素一致
        prompt = ", ".join(str(float(v)) for v in x_val[0])
        from_prompt = mp.preprocess_inputs(prompt, state)
        self.assertTrue(np.allclose(from_prompt[0], transformed[0], atol=1e-6))
        from_json = mp.preprocess_inputs(json.dumps([float(v) for v in x_val[0]]), state)
        self.assertTrue(np.allclose(from_json[0], transformed[0], atol=1e-6))
        # 标准化后应被裁剪到 [-clip, clip]
        extreme = mp.transform_features([[1e9] * 5], state)
        self.assertTrue(np.all(extreme <= state["clip"] + 1e-6))

    def test_transform_rejects_bad_inputs(self):
        state = mp.fit_preprocessor(np.ones((4, 3), dtype=np.float32))
        with self.assertRaises(ValueError):
            mp.transform_features([[1.0, 2.0]], state)
        with self.assertRaises(ValueError):
            mp.transform_features([[1.0, float("nan"), 2.0]], state)
        with self.assertRaises(ValueError):
            mp.preprocess_inputs("1,2", state)
        with self.assertRaises(ValueError):
            mp.preprocess_inputs("a,b,c", state)
        with self.assertRaises(ValueError):
            mp.preprocess_inputs("", state)
        with self.assertRaises(ValueError):
            mp.preprocess_inputs({"x": 1}, state)

    def test_signature_is_mlflow_tensor_schema(self):
        sig = mp.make_signature(8, 3)
        self.assertEqual(sig["inputs"][0]["name"], "features")
        self.assertEqual(sig["inputs"][0]["tensor-spec"]["shape"], [-1, 8])
        self.assertEqual(sig["outputs"][0]["tensor-spec"]["shape"], [-1, 3])
        self.assertEqual(sig["inputs"][0]["type"], "tensor")

    def test_dataset_fingerprint_stable_and_sensitive(self):
        x_train, y_train, x_val, y_val = mp.generate_synthetic(32, 4, 2, seed=3)
        fp1 = mp.dataset_fingerprint(x_train, y_train, x_val, y_val)
        fp2 = mp.dataset_fingerprint(x_train.copy(), y_train.copy(), x_val.copy(), y_val.copy())
        self.assertEqual(fp1["sha256"], fp2["sha256"])
        self.assertEqual(fp1["features"], 4)
        self.assertEqual(fp1["train_samples"], 25)
        changed = x_train.copy()
        changed[0, 0] += 0.001
        fp3 = mp.dataset_fingerprint(changed, y_train, x_val, y_val)
        self.assertNotEqual(fp1["sha256"], fp3["sha256"])

    def test_preprocessor_and_model_bundle_roundtrip(self):
        import torch
        from ml_model import MLP

        x_train, _, _, _ = mp.generate_synthetic(20, 3, 2, seed=4)
        state = mp.fit_preprocessor(x_train)
        with tempfile.TemporaryDirectory() as tmp:
            pre_path = os.path.join(tmp, "preprocessor.json")
            mp.save_preprocessor(pre_path, state)
            loaded = mp.load_preprocessor(pre_path)
            self.assertEqual(loaded, state)
            model = MLP(3, 2, 8)
            bundle = {
                "state_dict": model.state_dict(),
                "model_config": {"input_dim": 3, "hidden": 8, "num_classes": 2},
                "preprocessor": state,
                "signature": mp.make_signature(3, 2),
                "metadata": {"dataset": {"sha256": "deadbeef"}, "code_version": "abc", "run_id": "run-1"},
            }
            bundle_path = os.path.join(tmp, "model_bundle.pt")
            mp.save_model_bundle(bundle_path, bundle)
            loaded_bundle = mp.load_model_bundle(bundle_path)
            self.assertEqual(loaded_bundle["model_config"]["input_dim"], 3)
            self.assertEqual(loaded_bundle["metadata"]["dataset"]["sha256"], "deadbeef")
            for key, value in model.state_dict().items():
                self.assertTrue(torch.equal(loaded_bundle["state_dict"][key], value))
            with self.assertRaises(FileNotFoundError):
                mp.load_model_bundle(os.path.join(tmp, "missing.pt"))

    def test_snapshots_and_softmax(self):
        env = mp.environment_snapshot()
        self.assertTrue(env["python"])
        self.assertIsInstance(env["dependencies"], dict)
        self.assertTrue(mp.code_version())
        logits = np.array([[1.0, 2.0], [1000.0, 1000.0]], dtype=np.float32)
        probs = mp.softmax(logits)
        self.assertTrue(np.allclose(probs.sum(axis=1), 1.0, atol=1e-5))
        self.assertTrue(np.all(np.isfinite(probs)))


if __name__ == "__main__":
    unittest.main()