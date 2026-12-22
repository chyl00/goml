"""生成合成数据集并上传到 MinIO（datasets bucket），供训练任务统一下载。

用法：
  python prepare_dataset.py --samples 2048 --features 64 --classes 10 \
      --endpoint http://localhost:9000 --access-key minioadmin --secret-key minioadmin
"""

import argparse
import io
import os
import sys

import numpy as np

from ml_model import MLP  # noqa: F401  # 保证模块可被训练脚本导入


def generate_synthetic(samples: int, features: int, classes: int, seed: int = 42):
    """生成线性可分的高斯聚类数据：每个类别一个原型向量 + 噪声。"""
    rng = np.random.default_rng(seed)
    prototypes = rng.normal(0, 2.0, size=(classes, features)).astype(np.float32)
    labels = rng.integers(0, classes, size=samples)
    x = prototypes[labels] + rng.normal(0, 0.8, size=(samples, features)).astype(np.float32)
    y = labels.astype(np.int64)
    split = int(samples * 0.8)
    return x[:split], y[:split], x[split:], y[split:]


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--samples", type=int, default=2048)
    parser.add_argument("--features", type=int, default=64)
    parser.add_argument("--classes", type=int, default=10)
    parser.add_argument("--seed", type=int, default=42)
    parser.add_argument("--bucket", default="datasets")
    parser.add_argument("--key", default="synthetic-digits.npz")
    parser.add_argument("--endpoint", default=os.environ.get("MINIO_ENDPOINT", "http://localhost:9000"))
    parser.add_argument("--access-key", default=os.environ.get("MINIO_ACCESS_KEY", "minioadmin"))
    parser.add_argument("--secret-key", default=os.environ.get("MINIO_SECRET_KEY", "minioadmin"))
    parser.add_argument("--local-path", default="")
    parser.add_argument("--require-upload", action="store_true",
                        help="上传失败时非零退出（流水线数据准备步骤使用）")
    args = parser.parse_args()

    x_train, y_train, x_val, y_val = generate_synthetic(
        args.samples, args.features, args.classes, args.seed)
    buf = io.BytesIO()
    np.savez(buf, x_train=x_train, y_train=y_train, x_val=x_val, y_val=y_val)
    payload = buf.getvalue()

    if args.local_path:
        with open(args.local_path, "wb") as f:
            f.write(payload)
        print(f"saved local dataset: {args.local_path} ({len(payload)} bytes)")

    try:
        import boto3
        s3 = boto3.client(
            "s3",
            endpoint_url=args.endpoint,
            aws_access_key_id=args.access_key,
            aws_secret_access_key=args.secret_key,
            region_name="us-east-1",
        )
        s3.put_object(Bucket=args.bucket, Key=args.key, Body=payload)
        print(f"uploaded s3://{args.bucket}/{args.key} ({len(payload)} bytes)")
    except Exception as exc:  # noqa: BLE001
        print(f"upload skipped/failed: {exc}")
        if args.require_upload:
            sys.exit(1)


if __name__ == "__main__":
    main()
