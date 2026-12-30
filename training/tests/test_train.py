from __future__ import annotations

import json
import os
import signal
import sys
import tempfile
import time
import unittest
from pathlib import Path
from unittest import mock

import yaml

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "training"))

import train  # noqa: E402
from ml_preprocess import load_model_bundle  # noqa: E402


def base_config(tmp: str, epochs: int = 1) -> dict:
    return {
        "seed": 42,
        "epochs": epochs,
        "batch_size": 8,
        "lr": 0.01,
        "hidden": 8,
        "device": "cpu",
        "paths": {
            "model_dir": os.path.join(tmp, "model"),
            "checkpoint_dir": os.path.join(tmp, "checkpoints"),
            "output_dir": os.path.join(tmp, "output"),
        },
        "dataset": {
            "name": "unit-test",
            "source": "synthetic",
            "samples": 48,
            "features": 4,
            "classes": 2,
        },
        "checkpoint": {"bucket": "checkpoints", "interval": 1, "resume": False},
        "mlflow": {"experiment": "unit-test", "log_checkpoints": False},
        "model": {"bucket": "models", "name": "unit-mlp", "register": False},
    }


def write_config(tmp: str, cfg: dict, name: str = "train.yaml") -> str:
    path = os.path.join(tmp, name)
    with open(path, "w", encoding="utf-8") as f:
        yaml.safe_dump(cfg, f)
    return path


def clean_env(**extra: str) -> dict:
    env = {
        "PATH": os.environ.get("PATH", ""),
        "HOME": os.environ.get("HOME") or tempfile.gettempdir(),
        "CODE_VERSION": "test-code-v1",
    }
    env.update(extra)
    return env


class ConfigAndSignalTest(unittest.TestCase):
    def test_load_config_requires_explicit_path(self):
        with mock.patch.dict(os.environ, clean_env(), clear=True):
            with self.assertRaises(ValueError):
                train.load_config("")
            with self.assertRaises(FileNotFoundError):
                train.load_config("/nonexistent/train.yaml")

    def test_platform_env_overrides_yaml(self):
        with tempfile.TemporaryDirectory() as tmp:
            cfg = base_config(tmp)
            cfg_path = write_config(tmp, cfg)
            hps_path = os.path.join(tmp, "hyperparameters.json")
            with open(hps_path, "w", encoding="utf-8") as f:
                json.dump({"epochs": 5, "lr": 0.02}, f)
            data_file = os.path.join(tmp, "train-chunk.npz")
            with open(data_file, "wb") as f:
                f.write(b"placeholder")
            env = clean_env(
                SM_HYPERPARAMETERS=hps_path,
                SM_MODEL_DIR=os.path.join(tmp, "sm-model"),
                SM_CHANNEL_TRAIN=os.path.join(tmp, "train-channel"),
                SM_SAMPLE=tmp,
                AIP_CHECKPOINT_DIR=os.path.join(tmp, "aip-checkpoints"),
                AIP_OUTPUT_DIR=os.path.join(tmp, "aip-output"),
                AIP_STORAGE_URI="gs://bucket/models",
            )
            # SM_CHANNEL_TRAIN 目录内放一个 npz 时需要真实文件；空目录回退原 local_path 不存在，
            # 因此直接传文件路径验证 channel 解析。
            env["SM_CHANNEL_TRAIN"] = data_file
            with mock.patch.dict(os.environ, env, clear=True):
                loaded = train.load_config(cfg_path)
            self.assertEqual(loaded["epochs"], 5)
            self.assertAlmostEqual(loaded["lr"], 0.02)
            self.assertEqual(loaded["paths"]["model_dir"], os.path.join(tmp, "sm-model"))
            self.assertEqual(loaded["dataset"]["local_path"], data_file)
            self.assertEqual(loaded["dataset"]["source"], "local")
            # SM_* 优先于 AIP_*；未设置 SM_CHECKPOINT_DIR 时使用 AIP_CHECKPOINT_DIR
            self.assertEqual(loaded["paths"]["checkpoint_dir"], os.path.join(tmp, "aip-checkpoints"))
            self.assertEqual(loaded["paths"]["output_dir"], os.path.join(tmp, "aip-output"))
            self.assertEqual(loaded["_platform_remote_paths"]["storage_uri"], "gs://bucket/models")

    def test_sagemaker_sm_hp_env_overrides_yaml(self):
        with tempfile.TemporaryDirectory() as tmp:
            cfg_path = write_config(tmp, base_config(tmp))
            env = clean_env(SM_HP_LR="0.03", SM_HP_HIDDEN="16")
            with mock.patch.dict(os.environ, env, clear=True):
                loaded = train.load_config(cfg_path)
            self.assertAlmostEqual(loaded["lr"], 0.03)
            self.assertEqual(loaded["hidden"], 16)
            for bad_env in ({"SM_HP_LR": "0.03", "SM_HP_HIDDEN": "[1,2]"}, {"SM_HP_LR": "0.03", "SM_HP_BAD": ": :"}):
                with mock.patch.dict(os.environ, clean_env(**bad_env), clear=True):
                    with self.assertRaises(ValueError):
                        train.load_config(cfg_path)

    def test_remote_model_dir_recorded_and_local_fallback(self):
        with tempfile.TemporaryDirectory() as tmp:
            cfg = base_config(tmp)
            cfg_path = write_config(tmp, cfg)
            env = clean_env(AIP_MODEL_DIR="gs://my-bucket/models/run-1")
            with mock.patch.dict(os.environ, env, clear=True):
                loaded = train.load_config(cfg_path)
            self.assertEqual(loaded["paths"]["model_dir"], cfg["paths"]["model_dir"])
            self.assertEqual(loaded["_platform_remote_paths"]["model_dir"], "gs://my-bucket/models/run-1")

    def test_sigterm_sets_stop_event(self):
        train.reset_stop_event()
        old_term = signal.getsignal(signal.SIGTERM)
        old_int = signal.getsignal(signal.SIGINT)
        try:
            train.install_signal_handlers()
            os.kill(os.getpid(), signal.SIGTERM)
            deadline = time.time() + 1.0
            while not train.stop_requested() and time.time() < deadline:
                time.sleep(0.01)
            self.assertTrue(train.stop_requested(), "SIGTERM handler did not set stop event")
            train.reset_stop_event()
            self.assertFalse(train.stop_requested())
        finally:
            signal.signal(signal.SIGTERM, old_term)
            signal.signal(signal.SIGINT, old_int)


class EndToEndTrainingTest(unittest.TestCase):
    def test_training_exports_bundle_with_lineage(self):
        with tempfile.TemporaryDirectory() as tmp:
            cfg = base_config(tmp, epochs=1)
            cfg_path = write_config(tmp, cfg)
            with mock.patch.dict(os.environ, clean_env(TRAINING_JOB_ID="job-unit"), clear=True):
                with mock.patch.object(sys, "argv", ["train.py", "--config", cfg_path]):
                    exit_code = train.main()
            self.assertEqual(exit_code, 0)
            bundle_path = os.path.join(tmp, "model", "model_bundle.pt")
            self.assertTrue(os.path.isfile(bundle_path))
            bundle = load_model_bundle(bundle_path)
            self.assertEqual(bundle["model_config"]["input_dim"], 4)
            self.assertEqual(bundle["model_config"]["num_classes"], 2)
            metadata = bundle["metadata"]
            self.assertEqual(metadata["code_version"], "test-code-v1")
            self.assertEqual(len(metadata["dataset"]["sha256"]), 64)
            self.assertIn("final", metadata["metrics"])
            self.assertEqual(bundle["signature"]["inputs"][0]["tensor-spec"]["shape"], [-1, 4])
            self.assertTrue(os.path.isfile(os.path.join(tmp, "checkpoints", "latest.pt")))
            self.assertTrue(os.path.isfile(os.path.join(tmp, "output", "environment.json")))
            self.assertTrue(os.path.isfile(os.path.join(tmp, "output", "dataset.json")))
            with open(os.path.join(tmp, "output", "environment.json"), encoding="utf-8") as f:
                env_snapshot = json.load(f)
            self.assertIn("python", env_snapshot)

    def test_graceful_stop_saves_partial_checkpoint_and_resume_finishes(self):
        with tempfile.TemporaryDirectory() as tmp:
            cfg = base_config(tmp, epochs=2)
            cfg_path = write_config(tmp, cfg)
            real_train_epoch = train.train_epoch

            def interrupted(*_args, **_kwargs):
                raise train.GracefulStop()

            with mock.patch.dict(os.environ, clean_env(TRAINING_JOB_ID="job-stop"), clear=True):
                with mock.patch.object(train, "train_epoch", side_effect=interrupted):
                    with mock.patch.object(sys, "argv", ["train.py", "--config", cfg_path]):
                        code = train.main()
            self.assertEqual(code, train.RESUME_EXIT_CODE)
            latest = os.path.join(tmp, "checkpoints", "latest.pt")
            self.assertTrue(os.path.isfile(latest))
            import torch
            ckpt = torch.load(latest, map_location="cpu", weights_only=True)
            self.assertTrue(ckpt["partial"])
            self.assertEqual(ckpt["epoch"], 0)

            # 续训：RESUME=true 从 partial epoch 0 重新训练并完成最终导出
            with mock.patch.object(train, "train_epoch", real_train_epoch):
                with mock.patch.dict(os.environ, clean_env(TRAINING_JOB_ID="job-resume", RESUME="true"), clear=True):
                    with mock.patch.object(sys, "argv", ["train.py", "--config", cfg_path]):
                        code = train.main()
            self.assertEqual(code, 0)
            self.assertTrue(os.path.isfile(os.path.join(tmp, "model", "model_bundle.pt")))


class PlatformDatasetTest(unittest.TestCase):
    def test_platform_dataset_env_downloads_jsonl_and_records_lineage(self):
        with tempfile.TemporaryDirectory() as tmp:
            cfg = base_config(tmp)
            cfg["paths"]["output_dir"] = tmp
            train_dir = os.path.join(tmp, "train-channel")
            os.makedirs(train_dir)
            cfg["dataset"]["local_path"] = train_dir
            data = "\n".join(json.dumps({"x1": i, "x2": i * 2, "label": i % 2}) for i in range(6)) + "\n"
            data_path = os.path.join(train_dir, "sample.jsonl")
            with open(data_path, "w", encoding="utf-8") as f:
                f.write(data)
            sha = train.file_sha256(data_path)
            env = clean_env(
                DATASET_ID="ds-demo", DATASET_VERSION="v2", DATASET_BUCKET="datasets",
                DATASET_KEY="projects/p/datasets/ds-demo/v2/sample.jsonl", DATASET_SHA256=sha,
            )
            with mock.patch.dict(os.environ, env, clear=True):
                loaded = train.load_dataset(cfg, train.ObjectStore())
            self.assertEqual(loaded["x_train"].shape[1], 2)
            self.assertEqual(loaded["fingerprint"]["dataset_id"], "ds-demo")
            self.assertEqual(loaded["fingerprint"]["dataset_version"], "v2")
            self.assertEqual(loaded["fingerprint"]["file_sha256"], sha)
            self.assertEqual(len(loaded["y_train"]) + len(loaded["y_val"]), 6)
            # 校验和不匹配必须拒绝，避免加载损坏/错误版本数据
            env["DATASET_SHA256"] = "0" * 64
            with mock.patch.dict(os.environ, env, clear=True):
                with self.assertRaises(RuntimeError):
                    train.load_dataset(cfg, train.ObjectStore())

    def test_tabular_dataset_requires_label_column(self):
        with tempfile.TemporaryDirectory() as tmp:
            path = os.path.join(tmp, "bad.csv")
            with open(path, "w", encoding="utf-8") as f:
                f.write("x1,x2\n1,2\n3,4\n")
            with self.assertRaises(ValueError):
                train._load_tabular_dataset(path)


if __name__ == "__main__":
    unittest.main()