"""本地开发/流水线数据准备的可选工具：生成合成 `.npz` 数据集并上传到对象存储。

注意：平台主路径不需要运行本脚本——在「数据集」页上传 JSONL/CSV 生成版本后，
在「训练作业」直接选择「数据集 + 版本」即可，后端会自动解析对象路径并注入容器环境变量。

数据生成与指纹算法统一来自 `ml_preprocess.py`，避免与 `train.py` 出现两份实现。
配置通过 CLI 或环境变量注入，代码中不保存 endpoint/access-key/secret-key 默认值。
"""

from __future__ import annotations

import argparse
import io
import json
import os
import sys
from typing import Any

import numpy as np

from ml_preprocess import atomic_write_json, dataset_fingerprint, generate_synthetic


def _build_parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser()
    parser.add_argument("--samples", type=int, default=int(os.environ.get("DATASET_SAMPLES", "2048")))
    parser.add_argument("--features", type=int, default=int(os.environ.get("DATASET_FEATURES", "64")))
    parser.add_argument("--classes", type=int, default=int(os.environ.get("DATASET_CLASSES", "10")))
    parser.add_argument("--seed", type=int, default=int(os.environ.get("DATASET_SEED", "42")))
    parser.add_argument("--bucket", default=os.environ.get("DATASET_BUCKET", ""))
    parser.add_argument("--key", default=os.environ.get("DATASET_KEY", ""))
    parser.add_argument("--endpoint", default=os.environ.get("MINIO_ENDPOINT", ""))
    parser.add_argument("--access-key", default=os.environ.get("MINIO_ACCESS_KEY", ""))
    parser.add_argument("--secret-key", default=os.environ.get("MINIO_SECRET_KEY", ""))
    parser.add_argument("--local-path", default="")
    parser.add_argument("--metadata-path", default="")
    parser.add_argument("--require-upload", action="store_true",
                        help="上传失败时非零退出（流水线数据准备步骤使用）")
    return parser


def main(argv: list[str] | None = None) -> int:
    args = _build_parser().parse_args(argv)
    x_train, y_train, x_val, y_val = generate_synthetic(
        args.samples, args.features, args.classes, args.seed)
    buf = io.BytesIO()
    np.savez(buf, x_train=x_train, y_train=y_train, x_val=x_val, y_val=y_val)
    payload = buf.getvalue()
    fingerprint: dict[str, Any] = dataset_fingerprint(x_train, y_train, x_val, y_val)
    fingerprint.update({
        "name": os.environ.get("DATASET_NAME", "synthetic"),
        "samples": args.samples,
        "classes": args.classes,
    })

    if args.local_path:
        parent = os.path.dirname(os.path.abspath(args.local_path))
        os.makedirs(parent, exist_ok=True)
        tmp_path = args.local_path + ".tmp"
        with open(tmp_path, "wb") as f:
            f.write(payload)
            f.flush()
            os.fsync(f.fileno())
        os.replace(tmp_path, args.local_path)
        print(f"saved local dataset: {args.local_path} ({len(payload)} bytes)", flush=True)
    if args.metadata_path:
        atomic_write_json(args.metadata_path, fingerprint)
        print(f"saved dataset metadata: {args.metadata_path}", flush=True)

    if not args.endpoint or not args.bucket or not args.key:
        message = "object storage upload skipped: MINIO_ENDPOINT/DATASET_BUCKET/DATASET_KEY not fully configured"
        if args.require_upload:
            print(f"upload failed: {message}", flush=True)
            return 1
        print(message, flush=True)
        return 0

    try:
        import boto3
    except ImportError as exc:
        print(f"upload failed: boto3 is not installed ({exc})", flush=True)
        return 1 if args.require_upload else 0

    client_kwargs: dict[str, Any] = {
        "endpoint_url": args.endpoint,
        "region_name": os.environ.get("MINIO_REGION", "us-east-1"),
    }
    if args.access_key:
        client_kwargs["aws_access_key_id"] = args.access_key
    if args.secret_key:
        client_kwargs["aws_secret_access_key"] = args.secret_key
    try:
        s3 = boto3.client("s3", **client_kwargs)
        s3.put_object(Bucket=args.bucket, Key=args.key, Body=payload)
        s3.put_object(
            Bucket=args.bucket,
            Key=args.key + ".metadata.json",
            Body=json.dumps(fingerprint, ensure_ascii=False, indent=2).encode("utf-8"),
            ContentType="application/json",
        )
        print(f"uploaded s3://{args.bucket}/{args.key} ({len(payload)} bytes) hash={fingerprint['sha256']}", flush=True)
        return 0
    except Exception as exc:  # noqa: BLE001
        print(f"upload failed: {exc}", flush=True)
        return 1 if args.require_upload else 0


if __name__ == "__main__":
    sys.exit(main())