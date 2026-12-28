from __future__ import annotations

import json
import os
import sys
import tempfile
import unittest
from pathlib import Path
from unittest import mock

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "training"))

import prepare_dataset  # noqa: E402


class PrepareDatasetTest(unittest.TestCase):
    def test_generates_local_dataset_and_metadata_without_upload(self):
        with tempfile.TemporaryDirectory() as tmp:
            local_path = os.path.join(tmp, "synthetic.npz")
            meta_path = os.path.join(tmp, "synthetic.metadata.json")
            env = {"MINIO_ENDPOINT": "", "DATASET_BUCKET": "", "DATASET_KEY": ""}
            with mock.patch.dict(os.environ, env, clear=False):
                code = prepare_dataset.main([
                    "--samples", "32", "--features", "4", "--classes", "2", "--seed", "9",
                    "--local-path", local_path, "--metadata-path", meta_path,
                ])
            self.assertEqual(code, 0)
            self.assertTrue(os.path.isfile(local_path))
            with open(meta_path, encoding="utf-8") as f:
                meta = json.load(f)
            self.assertEqual(meta["features"], 4)
            self.assertEqual(meta["classes"], 2)
            self.assertEqual(len(meta["sha256"]), 64)
            import numpy as np
            with np.load(local_path) as data:
                self.assertEqual(data["x_train"].shape, (25, 4))
                self.assertEqual(data["x_val"].shape, (7, 4))
            self.assertTrue(hasattr(prepare_dataset, "generate_synthetic"))
            self.assertIs(prepare_dataset.generate_synthetic.__module__, "ml_preprocess")

    def test_require_upload_without_endpoint_fails(self):
        env = {"MINIO_ENDPOINT": "", "DATASET_BUCKET": "", "DATASET_KEY": ""}
        with mock.patch.dict(os.environ, env, clear=False):
            code = prepare_dataset.main([
                "--samples", "16", "--features", "3", "--classes", "2", "--require-upload",
            ])
        self.assertEqual(code, 1)


if __name__ == "__main__":
    unittest.main()