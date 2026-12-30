"""Mini ML Platform 训练入口：配置化 + PyTorch 单卡/DDP + MinIO + MLflow + Checkpoint 续训 + Spot 优雅退出。

配置优先级：环境变量 > YAML > 平台配置默认值（由 ConfigMap/环境变量注入，代码内不保存路径/密钥）。
平台兼容环境变量：
  TRAIN_CONFIG / TRAINING_JOB_ID / MLFLOW_TRACKING_URI / MLFLOW_EXPERIMENT_ID / MLFLOW_RUN_ID
  MINIO_ENDPOINT / MINIO_ACCESS_KEY / MINIO_SECRET_KEY / RESUME / CHECKPOINT_S3_URI / SPOT
  MODEL_NAME / REGISTER_MODEL / MODEL_BUCKET
  SageMaker: SM_MODEL_DIR / SM_CHANNEL_TRAIN / SM_CHANNEL_VALIDATION / SM_OUTPUT_DATA_DIR / SM_HYPERPARAMETERS
  Vertex AI: AIP_MODEL_DIR / AIP_DATASET_TRAIN / AIP_DATASET_VALIDATION / AIP_CHECKPOINT_DIR / AIP_OUTPUT_DIR
"""

from __future__ import annotations

import argparse
import csv
import json
import os
import signal
import sys
import tempfile
import threading
import time
from datetime import timedelta
from typing import Any, Callable

import numpy as np
import torch
import torch.distributed as dist
import torch.nn as nn
from torch.nn.parallel import DistributedDataParallel as DDP
from torch.utils.data import DataLoader, TensorDataset, DistributedSampler
import yaml

from ml_model import MLP
from ml_preprocess import (
    atomic_write_bytes,
    atomic_write_json,
    code_version,
    dataset_fingerprint,
    environment_snapshot,
    file_sha256,
    fit_preprocessor,
    generate_synthetic,
    make_signature,
    save_model_bundle,
    transform_features,
)

try:
    import boto3
except ImportError:  # pragma: no cover - 可选依赖
    boto3 = None

try:
    import mlflow
    import mlflow.pytorch
    from mlflow.models import ModelSignature
except ImportError:  # pragma: no cover - 可选依赖
    mlflow = None
    ModelSignature = None

REQUIRED_TOP_KEYS = ("seed", "epochs", "batch_size", "lr", "hidden", "device", "dataset", "checkpoint", "mlflow", "model", "paths")
DEFAULT_CONFIG_FILE = os.path.join(os.path.dirname(os.path.abspath(__file__)), "config.example.yaml")
DATASET_LABEL_COLUMNS = ("label", "target", "y", "class")
RESUME_EXIT_CODE = 143


class GracefulStop(Exception):
    """收到 SIGTERM/SIGINT 后用于跳出训练循环的内部控制异常。"""


_STOP_EVENT = threading.Event()
_TRACKER = None


def install_signal_handlers() -> None:
    def _handler(signum, _frame):
        _STOP_EVENT.set()
        print(f"[train] received signal {signum}, will save checkpoint and exit gracefully", flush=True)

    for sig in (signal.SIGTERM, signal.SIGINT):
        try:
            signal.signal(sig, _handler)
        except (ValueError, OSError) as exc:
            print(f"[train] cannot register signal {sig}: {exc}", flush=True)


def stop_requested() -> bool:
    return _STOP_EVENT.is_set()


def reset_stop_event() -> None:
    _STOP_EVENT.clear()


def deep_merge(base: dict, override: dict) -> dict:
    out = dict(base)
    for k, v in (override or {}).items():
        if isinstance(v, dict) and isinstance(out.get(k), dict):
            out[k] = deep_merge(out[k], v)
        else:
            out[k] = v
    return out


def _is_remote_uri(value: str) -> bool:
    return value.startswith("gs://") or value.startswith("s3://") or value.startswith("http://") or value.startswith("https://")


def _resolve_local_dir(value: str, fallback: str, cfg: dict, key: str) -> str:
    """兼容 SageMaker/Vertex 注入：本地路径直接生效，远端 URI 记录到 lineage 后回退本地可写目录。"""
    text = (value or "").strip()
    if not text:
        return fallback
    if _is_remote_uri(text):
        cfg["_platform_remote_paths"] = dict(cfg.get("_platform_remote_paths") or {})
        cfg["_platform_remote_paths"][key] = text
        return fallback
    return text


def _resolve_channel(value: str, fallback: str) -> str:
    text = (value or "").strip()
    if not text or _is_remote_uri(text):
        return fallback
    if os.path.isdir(text):
        candidates = sorted(
            os.path.join(text, n) for n in os.listdir(text)
            if n.endswith((".npz", ".npy"))
        )
        if candidates:
            return candidates[0]
    return text


def _load_hyperparameters(path: str) -> dict[str, Any]:
    with open(path, "r", encoding="utf-8") as f:
        text = f.read()
    if path.endswith(".json"):
        parsed = json.loads(text)
    else:
        parsed = yaml.safe_load(text)
    if parsed is None:
        return {}
    if not isinstance(parsed, dict):
        raise ValueError(f"hyperparameters file {path} must contain a mapping")
    return parsed


def _validate_config(cfg: dict[str, Any]) -> dict[str, Any]:
    missing = [k for k in REQUIRED_TOP_KEYS if k not in cfg]
    if missing:
        raise ValueError(f"training config missing required top-level keys: {missing}")
    for key in ("epochs", "batch_size", "hidden"):
        val = cfg[key]
        if isinstance(val, bool) or not isinstance(val, int) or val <= 0:
            raise ValueError(f"{key} must be a positive integer, got {val!r}")
    lr = cfg["lr"]
    if isinstance(lr, bool) or not isinstance(lr, (int, float)) or not (0 < float(lr) <= 1):
        raise ValueError(f"lr must be in (0, 1], got {lr!r}")
    if cfg["device"] not in ("auto", "cpu", "cuda"):
        raise ValueError("device must be auto, cpu, or cuda")
    for section in ("dataset", "checkpoint", "mlflow", "model", "paths"):
        if not isinstance(cfg[section], dict):
            raise ValueError(f"config section {section} must be a mapping")
    paths = cfg["paths"]
    for key in ("model_dir", "checkpoint_dir", "output_dir"):
        if not isinstance(paths.get(key), str) or not paths[key].strip():
            raise ValueError(f"paths.{key} must be configured (YAML/env; no hardcoded default)")
    ds = cfg["dataset"]
    if not isinstance(ds.get("name"), str) or not ds["name"].strip():
        raise ValueError("dataset.name must be configured")
    if ds.get("source", "auto") not in ("auto", "minio", "local", "synthetic"):
        raise ValueError("dataset.source must be one of auto/minio/local/synthetic")
    if not isinstance(cfg["checkpoint"].get("interval"), int) or cfg["checkpoint"]["interval"] < 1:
        raise ValueError("checkpoint.interval must be a positive integer")
    if not isinstance(cfg["checkpoint"].get("bucket"), str) or not cfg["checkpoint"]["bucket"].strip():
        raise ValueError("checkpoint.bucket must be configured")
    if not isinstance(cfg["model"].get("name"), str):
        raise ValueError("model.name must be a string")
    if not isinstance(cfg["model"].get("bucket"), str) or not cfg["model"]["bucket"].strip():
        raise ValueError("model.bucket must be configured")
    return cfg


def load_config(path: str) -> dict[str, Any]:
    """从 YAML 加载配置并应用 SageMaker/Vertex/平台环境变量覆盖。"""
    config_path = (path or "").strip()
    if not config_path:
        raise ValueError("TRAIN_CONFIG/--config is required; no hardcoded default config path")
    if not os.path.isfile(config_path):
        raise FileNotFoundError(f"training config not found: {config_path}")
    with open(config_path, "r", encoding="utf-8") as f:
        raw = yaml.safe_load(f) or {}
    if not isinstance(raw, dict):
        raise ValueError("training config root must be a mapping")
    # 平台训练表单只提交微调相关字段；缺失的结构化段落用镜像内置示例默认值补齐。
    defaults: dict[str, Any] = {}
    if os.path.isfile(DEFAULT_CONFIG_FILE):
        with open(DEFAULT_CONFIG_FILE, "r", encoding="utf-8") as f:
            loaded_defaults = yaml.safe_load(f) or {}
        if isinstance(loaded_defaults, dict):
            defaults = loaded_defaults
    cfg = deep_merge(defaults, raw)

    # SageMaker 超参：支持标准 SM_HP_<NAME> 环境变量与平台生成的 SM_HYPERPARAMETERS 文件
    sm_hp_env: dict[str, Any] = {}
    for env_key, env_val in os.environ.items():
        if env_key.startswith("SM_HP_") and len(env_key) > len("SM_HP_"):
            try:
                parsed_val = yaml.safe_load(env_val)
            except yaml.YAMLError as exc:
                raise ValueError(f"invalid SageMaker hyperparameter {env_key}: {exc}") from exc
            if isinstance(parsed_val, (dict, list)) or parsed_val is None:
                raise ValueError(f"SageMaker hyperparameter {env_key} must be a scalar")
            sm_hp_env[env_key[len("SM_HP_"):].lower()] = parsed_val
    if sm_hp_env:
        cfg = deep_merge(cfg, sm_hp_env)
    sm_hps = os.environ.get("SM_HYPERPARAMETERS", "").strip()
    if sm_hps:
        if not os.path.isfile(sm_hps):
            raise FileNotFoundError(f"SM_HYPERPARAMETERS file not found: {sm_hps}")
        cfg = deep_merge(cfg, _load_hyperparameters(sm_hps))

    # 环境变量覆盖：平台注入设置
    resume_env = os.environ.get("RESUME", "").lower()
    if resume_env in ("1", "true", "yes"):
        cfg["checkpoint"]["resume"] = True
    elif resume_env in ("0", "false", "no"):
        cfg["checkpoint"]["resume"] = False
    if os.environ.get("MODEL_NAME"):
        cfg["model"]["name"] = os.environ["MODEL_NAME"]
    if os.environ.get("CHECKPOINT_INTERVAL"):
        cfg["checkpoint"]["interval"] = int(os.environ["CHECKPOINT_INTERVAL"])
    if os.environ.get("REGISTER_MODEL", "").lower() in ("1", "true", "yes"):
        cfg["model"]["register"] = True
    elif os.environ.get("REGISTER_MODEL", "").lower() in ("0", "false", "no"):
        cfg["model"]["register"] = False

    # 路径/数据通道：SM_* 优先，其次 AIP_*，最后保留 YAML 配置（YAML 中的路径属于配置而非代码硬编码）
    cfg["_platform_remote_paths"] = {}
    model_dir = _resolve_local_dir(
        os.environ.get("SM_MODEL_DIR") or os.environ.get("AIP_MODEL_DIR", ""),
        cfg["paths"]["model_dir"], cfg, "model_dir")
    checkpoint_dir = _resolve_local_dir(
        os.environ.get("SM_CHECKPOINT_DIR") or os.environ.get("AIP_CHECKPOINT_DIR", ""),
        cfg["paths"]["checkpoint_dir"], cfg, "checkpoint_dir")
    output_dir = _resolve_local_dir(
        os.environ.get("SM_OUTPUT_DATA_DIR") or os.environ.get("AIP_OUTPUT_DIR", ""),
        cfg["paths"]["output_dir"], cfg, "output_dir")
    cfg["paths"]["model_dir"] = model_dir
    cfg["paths"]["checkpoint_dir"] = checkpoint_dir
    cfg["paths"]["output_dir"] = output_dir

    train_channel = os.environ.get("SM_CHANNEL_TRAIN") or os.environ.get("AIP_DATASET_TRAIN", "")
    val_channel = os.environ.get("SM_CHANNEL_VALIDATION") or os.environ.get("AIP_DATASET_VALIDATION", "")
    if train_channel:
        resolved_train = _resolve_channel(train_channel, "")
        if resolved_train:
            # SageMaker/Vertex 数据通道注入优先级高于 YAML 数据源配置。
            cfg["dataset"]["local_path"] = resolved_train
            cfg["dataset"]["source"] = "local"
    if val_channel:
        resolved_val = _resolve_channel(val_channel, "")
        if resolved_val:
            cfg["dataset"]["val_local_path"] = resolved_val

    if os.environ.get("AIP_STORAGE_URI"):
        cfg["_platform_remote_paths"]["storage_uri"] = os.environ["AIP_STORAGE_URI"]

    _validate_config(cfg)
    return cfg


# ---- MinIO / S3 对象存储 ----

class ObjectStore:
    """封装 S3 协议访问 MinIO：凭证仅来自环境/配置，代码不保存默认密钥。"""

    def __init__(self, endpoint: str = "", access_key: str = "", secret_key: str = ""):
        self.endpoint = (endpoint or os.environ.get("MINIO_ENDPOINT", "")).strip()
        self.access_key = (access_key or os.environ.get("MINIO_ACCESS_KEY", "")).strip()
        self.secret_key = (secret_key or os.environ.get("MINIO_SECRET_KEY", "")).strip()
        self.client = None
        if self.endpoint and boto3 is not None:
            kwargs = {
                "endpoint_url": self.endpoint,
                "region_name": os.environ.get("MINIO_REGION", "us-east-1"),
            }
            if self.access_key:
                kwargs["aws_access_key_id"] = self.access_key
            if self.secret_key:
                kwargs["aws_secret_access_key"] = self.secret_key
            self.client = boto3.client("s3", **kwargs)

    @property
    def enabled(self) -> bool:
        return self.client is not None

    def download(self, bucket: str, key: str, dest: str) -> bool:
        if not self.enabled:
            print(f"[objectstore] disabled, cannot download s3://{bucket}/{key}", flush=True)
            return False
        try:
            os.makedirs(os.path.dirname(dest) or ".", exist_ok=True)
            self.client.download_file(bucket, key, dest)
            return True
        except Exception as exc:  # noqa: BLE001
            print(f"[objectstore] download s3://{bucket}/{key} failed: {exc}", flush=True)
            return False

    def upload(self, bucket: str, key: str, src: str) -> bool:
        if not self.enabled:
            print(f"[objectstore] disabled, skip upload s3://{bucket}/{key}", flush=True)
            return False
        try:
            self.client.upload_file(src, bucket, key)
            print(f"[objectstore] uploaded s3://{bucket}/{key}", flush=True)
            return True
        except Exception as exc:  # noqa: BLE001
            print(f"[objectstore] upload s3://{bucket}/{key} failed: {exc}", flush=True)
            return False


def parse_s3_uri(uri: str):
    """s3://bucket/key → (bucket, key)；非法返回 (None, None)。"""
    if not uri or not uri.startswith("s3://"):
        return None, None
    rest = uri[len("s3://"):]
    if "/" not in rest:
        return rest, ""
    bucket, key = rest.split("/", 1)
    return bucket, key


# ---- 数据集 ----

def _load_npz_dataset(path: str) -> tuple[np.ndarray, np.ndarray, np.ndarray, np.ndarray]:
    data = np.load(path)
    required = ("x_train", "y_train", "x_val", "y_val")
    missing = [k for k in required if k not in data.files]
    if missing:
        raise ValueError(f"dataset {path} missing arrays: {missing}")
    return data["x_train"], data["y_train"], data["x_val"], data["y_val"]


def _iter_tabular_rows(path: str):
    """读取平台上传的 JSONL / CSV 行（返回 (dict 行, 行号)）。"""
    ext = os.path.splitext(path)[1].lower()
    if ext == ".jsonl":
        with open(path, "r", encoding="utf-8") as f:
            for lineno, line in enumerate(f, start=1):
                line = line.strip()
                if not line:
                    continue
                row = json.loads(line)
                if not isinstance(row, dict):
                    raise ValueError(f"dataset row {lineno} must be a JSON object")
                yield row, lineno
        return
    if ext == ".csv":
        with open(path, "r", encoding="utf-8", newline="") as f:
            reader = csv.DictReader(f)
            if not reader.fieldnames:
                raise ValueError(f"dataset {path} has no header")
            for lineno, row in enumerate(reader, start=2):
                yield dict(row), lineno
        return
    raise ValueError(f"unsupported dataset format {ext or '<none>'} (support .npz/.jsonl/.csv)")


def _parse_label(value: Any, label_map: dict[str, int]) -> int:
    if isinstance(value, bool):
        return int(value)
    if isinstance(value, (int, np.integer)):
        return int(value)
    if isinstance(value, (float, np.floating)):
        if float(value).is_integer():
            return int(value)
        raise ValueError(f"label value {value!r} is not an integer")
    text = str(value).strip()
    try:
        return int(text)
    except ValueError:
        if text not in label_map:
            label_map[text] = len(label_map)
        return label_map[text]


def _load_tabular_dataset(path: str, seed: int = 42) -> tuple[np.ndarray, np.ndarray, np.ndarray, np.ndarray]:
    """把带标签的 JSONL/CSV 转为数值特征矩阵；自动跳过非数值列，标签列支持 label/target/y/class。"""
    rows = list(_iter_tabular_rows(path))
    if len(rows) < 2:
        raise ValueError(f"tabular dataset {path} must contain at least 2 rows")
    first = rows[0][0]
    label_col = next((c for c in DATASET_LABEL_COLUMNS if c in first), "")
    if not label_col:
        raise ValueError(f"tabular dataset {path} must include a label column (label/target/y/class)")

    def is_number(raw: Any) -> bool:
        if isinstance(raw, bool) or raw is None:
            return False
        try:
            float(raw)
            return True
        except (TypeError, ValueError):
            return False

    feature_cols = [c for c in first.keys() if c != label_col and all(is_number(row.get(c)) for row in rows)]
    if not feature_cols:
        raise ValueError(f"tabular dataset {path} has no numeric feature columns besides {label_col!r}")
    features = np.asarray([[float(row.get(c)) for c in feature_cols] for row in rows], dtype=np.float32)
    label_map: dict[str, int] = {}
    labels = np.asarray([_parse_label(row.get(label_col), label_map) for row in rows], dtype=np.int64)
    rng = np.random.default_rng(seed)
    order = rng.permutation(len(labels))
    val_count = max(1, int(round(len(labels) * 0.2)))
    if len(labels) - val_count < 1:
        val_count = 1
    val_idx, train_idx = order[:val_count], order[val_count:]
    return features[train_idx], labels[train_idx], features[val_idx], labels[val_idx]


def _load_dataset_file(path: str, seed: int = 42) -> tuple[np.ndarray, np.ndarray, np.ndarray, np.ndarray]:
    ext = os.path.splitext(path)[1].lower()
    if ext == ".npz":
        return _load_npz_dataset(path)
    if ext in (".jsonl", ".csv"):
        return _load_tabular_dataset(path, seed=seed)
    raise ValueError(f"unsupported dataset file format: {path} (support .npz/.jsonl/.csv)")


def _platform_dataset_destination(local_path: str, key: str, cfg: dict) -> str:
    """把平台数据集对象落到本地文件：通道目录/空路径自动拼接对象文件名。"""
    filename = os.path.basename(key) or "dataset"
    text = (local_path or "").strip()
    if not text:
        base = (cfg.get("paths") or {}).get("output_dir") or tempfile.gettempdir()
        text = os.path.join(base, "dataset")
    if os.path.isdir(text) or text.endswith(os.sep) or not os.path.splitext(text)[1]:
        return os.path.join(text, filename)
    return text


def load_dataset(cfg: dict, store: ObjectStore):
    """按配置加载数据集：平台数据集环境变量 / MinIO / 本地缓存 / 合成数据兜底，并生成数据集指纹。"""
    ds = cfg["dataset"]
    source = ds.get("source", "auto")
    local_path = ds.get("local_path") or ""
    x_train = y_train = x_val = y_val = None
    source_desc = "synthetic"
    dataset_file_sha = ""
    dataset_version = os.environ.get("DATASET_VERSION", "").strip()
    dataset_id = os.environ.get("DATASET_ID", "").strip()
    dataset_object_key = os.environ.get("DATASET_KEY", "").strip()

    platform_bucket = os.environ.get("DATASET_BUCKET", "").strip()
    platform_key = os.environ.get("DATASET_KEY", "").strip()
    platform_sha = os.environ.get("DATASET_SHA256", "").strip()
    if platform_bucket and platform_key:
        dest = _platform_dataset_destination(local_path, platform_key, cfg)
        ok = os.path.isfile(dest)
        if not ok and store.enabled:
            ok = store.download(platform_bucket, platform_key, dest)
        if not ok:
            raise RuntimeError(f"failed to download platform dataset s3://{platform_bucket}/{platform_key}")
        actual_sha = file_sha256(dest)
        if platform_sha and actual_sha != platform_sha:
            raise RuntimeError(f"dataset checksum mismatch: expected {platform_sha}, got {actual_sha}")
        x_train, y_train, x_val, y_val = _load_dataset_file(dest, seed=int(cfg.get("seed", 42)))
        dataset_file_sha = actual_sha
        source_desc = f"platform:s3://{platform_bucket}/{platform_key}"
        print(f"[train] dataset loaded from {dest}: train={len(y_train)} val={len(y_val)}", flush=True)
    elif source in ("auto", "minio", "local") and local_path:
        ok = os.path.isfile(local_path)
        if not ok and source in ("auto", "minio") and store.enabled and ds.get("bucket") and ds.get("key"):
            ok = store.download(ds["bucket"], ds["key"], local_path)
        if ok:
            x_train, y_train, x_val, y_val = _load_dataset_file(local_path, seed=int(cfg.get("seed", 42)))
            dataset_file_sha = file_sha256(local_path)
            source_desc = f"local:{local_path}"
            print(f"[train] dataset loaded from {local_path}: train={len(y_train)} val={len(y_val)}", flush=True)
        elif source in ("minio", "local"):
            raise RuntimeError(f"failed to load dataset from {local_path or 's3://' + ds.get('bucket', '') + '/' + ds.get('key', '')}")

    if x_train is None:
        if source == "minio":
            raise RuntimeError("MinIO dataset source requested but object storage/download is not available")
        if source == "local":
            raise RuntimeError("local dataset source requested but dataset.local_path is missing or unreadable")
        x_train, y_train, x_val, y_val = generate_synthetic(
            int(ds.get("samples", 2048)), int(ds.get("features", 64)),
            int(ds.get("classes", 10)), int(cfg.get("seed", 42)))
        print(f"[train] synthetic dataset: train={len(y_train)} val={len(y_val)}", flush=True)

    val_path = ds.get("val_local_path") or ""
    if val_path and os.path.isfile(val_path) and os.path.splitext(val_path)[1].lower() == ".npz":
        data = np.load(val_path)
        if "x_val" in data.files and "y_val" in data.files:
            x_val, y_val = data["x_val"], data["y_val"]
            dataset_file_sha = f"{dataset_file_sha}:{file_sha256(val_path)}".strip(":")

    x_train = np.asarray(x_train, dtype=np.float32)
    x_val = np.asarray(x_val, dtype=np.float32)
    if x_train.ndim != 2 or x_val.ndim != 2 or x_train.shape[1] != x_val.shape[1]:
        raise ValueError(f"invalid dataset shapes: train={x_train.shape}, val={x_val.shape}")
    y_train = np.asarray(y_train, dtype=np.int64)
    y_val = np.asarray(y_val, dtype=np.int64)
    if not np.all(np.isfinite(x_train)) or not np.all(np.isfinite(x_val)):
        raise ValueError("dataset contains NaN or Inf features")
    fingerprint = dataset_fingerprint(x_train, y_train, x_val, y_val)
    fingerprint.update({
        "name": ds.get("name", "dataset"),
        "source": source_desc,
        "file_sha256": dataset_file_sha,
        "format": os.path.splitext(dataset_object_key or "")[1].lstrip(".") or ds.get("format", ""),
        "dataset_id": dataset_id,
        "dataset_version": dataset_version,
        "object_key": dataset_object_key,
    })
    return {
        "x_train": x_train, "y_train": y_train,
        "x_val": x_val, "y_val": y_val,
        "fingerprint": fingerprint,
    }


# ---- 分布式初始化 ----

def init_distributed(cfg: dict):
    """读取平台注入的 DDP 环境变量；world_size=1 时为单卡/单进程模式。"""
    world_size = int(os.environ.get("WORLD_SIZE", "1"))
    rank = int(os.environ.get("RANK", "0"))
    local_rank = int(os.environ.get("LOCAL_RANK", "0"))
    device_cfg = cfg.get("device", "auto")
    use_cuda = torch.cuda.is_available() and device_cfg != "cpu"

    if world_size > 1:
        os.environ.setdefault("MASTER_ADDR", os.environ.get("MASTER_ADDR", "127.0.0.1"))
        os.environ.setdefault("MASTER_PORT", os.environ.get("MASTER_PORT", "29500"))
        backend = "nccl" if use_cuda else "gloo"
        dist.init_process_group(backend=backend, rank=rank, world_size=world_size,
                                timeout=timedelta(minutes=10))
        if use_cuda:
            torch.cuda.set_device(local_rank)
        print(f"[train] DDP initialized: rank={rank}/{world_size} backend={backend} "
              f"master={os.environ['MASTER_ADDR']}:{os.environ['MASTER_PORT']}", flush=True)

    if use_cuda:
        device = torch.device(f"cuda:{local_rank}")
    else:
        device = torch.device("cpu")
    return rank, world_size, device


def all_reduce_mean(value: float, world_size: int) -> float:
    if world_size <= 1:
        return value
    t = torch.tensor([value], dtype=torch.float64)
    dist.all_reduce(t, op=dist.ReduceOp.SUM)
    return float(t.item() / world_size)


# ---- MLflow 封装 ----

class Tracker:
    """MLflow 追踪封装：仅在 rank 0 生效；连接失败时降级为本地日志，禁止静默吞错。"""

    def __init__(self, enabled: bool, cfg: dict, job_id: str):
        self.enabled = enabled and mlflow is not None
        self.cfg = cfg
        self.run_id = ""
        self.experiment_id = ""
        self.model_uri = ""
        if not self.enabled:
            print("[mlflow] disabled (rank!=0 or mlflow not installed)", flush=True)
            return
        uri = os.environ.get("MLFLOW_TRACKING_URI", "")
        if not uri:
            self.enabled = False
            print("[mlflow] MLFLOW_TRACKING_URI not set, tracking disabled", flush=True)
            return
        mlflow.set_tracking_uri(uri)
        pre_run = os.environ.get("MLFLOW_RUN_ID", "")
        pre_exp = os.environ.get("MLFLOW_EXPERIMENT_ID", "")
        try:
            if pre_run:
                self.run_id = pre_run
                self.experiment_id = pre_exp
                mlflow.start_run(run_id=pre_run)
            else:
                exp_name = os.environ.get("MLFLOW_EXPERIMENT_NAME") or cfg["mlflow"].get("experiment", "ml-platform")
                experiment = mlflow.set_experiment(exp_name)
                self.experiment_id = experiment.experiment_id
                run = mlflow.start_run(run_name=job_id or f"run-{int(time.time())}")
                self.run_id = run.info.run_id
            if job_id:
                self._safe_tag("training_job_id", job_id)
            print(f"[mlflow] tracking run_id={self.run_id} experiment_id={self.experiment_id}", flush=True)
        except Exception as exc:  # noqa: BLE001
            self.enabled = False
            print(f"[mlflow] init failed (degraded): {exc}", flush=True)

    def _safe_tag(self, key: str, value: str):
        if not self.enabled:
            return
        try:
            mlflow.set_tag(key, value)
        except Exception as exc:  # noqa: BLE001
            print(f"[mlflow] set_tag {key} failed: {exc}", flush=True)

    def _safe_param(self, key: str, value: Any):
        if not self.enabled:
            return
        text = str(value)
        try:
            mlflow.log_param(key, text)
        except Exception as exc:  # noqa: BLE001
            # 续训/重试复用同一 Run 时参数不可覆盖：降级为 tag 写入并输出告警
            print(f"[mlflow] log_param {key} failed ({exc}); fallback to tag param.{key}", flush=True)
            self._safe_tag(f"param.{key}", text)

    def log_params(self, params: dict):
        if not self.enabled:
            return
        for k, v in params.items():
            self._safe_param(k, v)

    def log_metrics(self, metrics: dict, step: int | None = None):
        if not self.enabled:
            return
        try:
            mlflow.log_metrics({k: float(v) for k, v in metrics.items()}, step=step)
        except Exception as exc:  # noqa: BLE001
            print(f"[mlflow] log_metrics failed: {exc}", flush=True)

    def log_artifact(self, path: str, artifact_path: str | None = None):
        if not self.enabled:
            return
        try:
            mlflow.log_artifact(path, artifact_path=artifact_path)
        except Exception as exc:  # noqa: BLE001
            print(f"[mlflow] log_artifact failed: {exc}", flush=True)

    def log_dict(self, payload: Any, artifact_file: str):
        if not self.enabled:
            return
        try:
            mlflow.log_dict(payload, artifact_file)
        except Exception as exc:  # noqa: BLE001
            print(f"[mlflow] log_dict {artifact_file} failed: {exc}", flush=True)

    def log_dataset(self, fingerprint: dict, x_train: np.ndarray, y_train: np.ndarray):
        if not self.enabled:
            return
        digest = fingerprint.get("sha256", "")
        self._safe_tag("dataset_hash", digest)
        self._safe_tag("dataset_file_sha256", fingerprint.get("file_sha256", ""))
        self._safe_tag("dataset_source", fingerprint.get("source", ""))
        if fingerprint.get("dataset_id"):
            self._safe_tag("dataset_id", fingerprint.get("dataset_id", ""))
        if fingerprint.get("dataset_version"):
            self._safe_tag("dataset_version", fingerprint.get("dataset_version", ""))
        if fingerprint.get("object_key"):
            self._safe_tag("dataset_object_key", fingerprint.get("object_key", ""))
        try:
            dataset = mlflow.data.from_numpy(
                x_train, targets=y_train,
                name=fingerprint.get("name", "dataset"),
                digest=digest,
                source=fingerprint.get("source", "synthetic"),
            )
            mlflow.log_input(dataset, context="training")
        except Exception as exc:  # noqa: BLE001
            print(f"[mlflow] log_input dataset failed (metadata tags already recorded): {exc}", flush=True)

    def log_lineage(self, code_ver: str, env_snapshot: dict, fingerprint: dict):
        if not self.enabled:
            return
        self._safe_tag("code_version", code_ver)
        self.log_dict(env_snapshot, "lineage/environment.json")
        self.log_dict(fingerprint, "lineage/dataset.json")

    def log_eval_metrics(self, stage: str, metrics: dict, step: int | None = None):
        if not self.enabled:
            return
        payload = {k: float(v) for k, v in metrics.items() if isinstance(v, (int, float)) and not isinstance(v, bool)}
        if step is not None:
            self.log_metrics(payload, step=step)
        else:
            self.log_metrics(payload)
        self.log_metrics({f"stage_{stage}_{k}": v for k, v in payload.items()}, step=step)
        self._safe_tag("evaluation_stage", stage)

    def log_model(self, model: nn.Module, input_dim: int, hidden: int, num_classes: int,
                  input_example: np.ndarray, bundle_metadata: dict):
        """记录带 Model Signature/input_example 的模型；配置 name+register 时注册到 Registry。"""
        if not self.enabled:
            return None
        model_name = self.cfg["model"].get("name", "")
        register = bool(self.cfg["model"].get("register")) and bool(model_name)
        base_dir = os.path.dirname(os.path.abspath(__file__))
        code_paths = [
            os.path.join(base_dir, "ml_model.py"),
            os.path.join(base_dir, "ml_preprocess.py"),
        ]
        signature_dict = make_signature(input_dim, num_classes)
        try:
            signature = ModelSignature.from_dict(signature_dict)
        except Exception as exc:  # noqa: BLE001
            raise RuntimeError(f"failed to build MLflow ModelSignature from {signature_dict}: {exc}") from exc
        self.log_dict(signature_dict, "model/signature.json")
        self.log_dict(bundle_metadata, "model/metadata.json")
        self._safe_tag("model_signature", json.dumps(signature_dict, ensure_ascii=False, sort_keys=True))
        try:
            model_info = mlflow.pytorch.log_model(
                model,
                artifact_path="model",
                signature=signature,
                input_example=input_example,
                code_paths=code_paths,
                registered_model_name=model_name if register else None,
                pip_requirements=["torch", "numpy"],
            )
            self.model_uri = getattr(model_info, "model_uri", "")
            if register:
                self._safe_tag("registered_model_name", model_name)
                print(f"[mlflow] model registered: {model_name} uri={self.model_uri}", flush=True)
            else:
                print(f"[mlflow] model logged uri={self.model_uri}", flush=True)
        except Exception as exc:  # noqa: BLE001
            raise RuntimeError(f"mlflow.pytorch.log_model failed: {exc}") from exc
        return self.run_id

    def finish(self, status: str = "FINISHED"):
        if not self.enabled:
            return
        try:
            self._safe_tag("train_status", status)
            valid = status if status in ("FINISHED", "FAILED", "KILLED") else "FINISHED"
            mlflow.end_run(status=valid)
        except Exception as exc:  # noqa: BLE001
            print(f"[mlflow] end_run failed: {exc}", flush=True)


# ---- Checkpoint ----

def _checkpoint_local_path(cfg: dict, name: str) -> str:
    checkpoint_dir = cfg["paths"]["checkpoint_dir"]
    os.makedirs(checkpoint_dir, exist_ok=True)
    return os.path.join(checkpoint_dir, name)


def find_resume_checkpoint(cfg: dict, store: ObjectStore, rank: int, store_prefix: str):
    """解析续训 checkpoint：CHECKPOINT_S3_URI → S3 latest.pt → 本地 checkpoint_dir/latest.pt。"""
    if not cfg["checkpoint"].get("resume"):
        return None
    uri = os.environ.get("CHECKPOINT_S3_URI", "")
    bucket, key = parse_s3_uri(uri)
    if not bucket:
        bucket = cfg["checkpoint"]["bucket"]
        key = f"{store_prefix}/latest.pt"
    local = _checkpoint_local_path(cfg, "latest.pt")
    ok = os.path.exists(local)
    if not ok and store.enabled:
        ok = store.download(bucket, key, local)
    if not ok or not os.path.exists(local):
        if rank == 0:
            print(f"[checkpoint] resume requested but s3://{bucket}/{key} not found, start fresh", flush=True)
        return None
    try:
        ckpt = torch.load(local, map_location="cpu", weights_only=True)
        if not isinstance(ckpt, dict) or "model" not in ckpt:
            raise ValueError("checkpoint format invalid: missing model state")
        if rank == 0:
            print(f"[checkpoint] resumed from s3://{bucket}/{key} (epoch={ckpt.get('epoch')})", flush=True)
        return ckpt
    except Exception as exc:  # noqa: BLE001
        raise RuntimeError(f"load resume checkpoint failed: {exc}") from exc


def save_checkpoint(model, optimizer, epoch, metrics, cfg, store: ObjectStore, store_prefix: str,
                    rank: int, log_mlflow: bool, partial: bool = False):
    if rank != 0:
        return ""
    ckpt = {
        "epoch": int(epoch),
        "partial": bool(partial),
        "model": model.state_dict(),
        "optimizer": optimizer.state_dict(),
        "metrics": dict(metrics),
        "config": {k: v for k, v in cfg.items() if not k.startswith("_")},
    }
    local_path = _checkpoint_local_path(cfg, f"checkpoint-epoch-{epoch}.pt")
    tmp_path = local_path + ".tmp"
    torch.save(ckpt, tmp_path)
    with open(tmp_path, "rb") as f:
        os.fsync(f.fileno())
    os.replace(tmp_path, local_path)
    latest_path = _checkpoint_local_path(cfg, "latest.pt")
    with open(local_path, "rb") as f:
        atomic_write_bytes(latest_path, f.read())

    bucket = cfg["checkpoint"]["bucket"]
    epoch_key = f"{store_prefix}/checkpoint-epoch-{epoch}.pt"
    latest_key = f"{store_prefix}/latest.pt"
    store.upload(bucket, epoch_key, local_path)
    store.upload(bucket, latest_key, latest_path)
    if log_mlflow and cfg["mlflow"].get("log_checkpoints", True):
        tracker_artifact(local_path, f"checkpoints/epoch-{epoch}.pt")
    return f"s3://{bucket}/{latest_key}"


def tracker_artifact(local_path: str, artifact_path: str):
    if _TRACKER is not None:
        _TRACKER.log_artifact(local_path, artifact_path=os.path.dirname(artifact_path))


# ---- 训练与验证 ----

def train_epoch(model, loader, optimizer, criterion, device, should_stop: Callable[[], bool] | None = None):
    model.train()
    total_loss, total = 0.0, 0
    for xb, yb in loader:
        if should_stop is not None and should_stop():
            raise GracefulStop()
        xb, yb = xb.to(device), yb.to(device)
        optimizer.zero_grad()
        out = model(xb)
        loss = criterion(out, yb)
        loss.backward()
        optimizer.step()
        total_loss += loss.item() * xb.size(0)
        total += xb.size(0)
    if should_stop is not None and should_stop():
        raise GracefulStop()
    return total_loss / max(total, 1)


@torch.no_grad()
def evaluate(model, loader, criterion, device):
    """返回 loss、accuracy、macro_f1、per-class recall，供分阶段评估与血缘记录。"""
    model.eval()
    total_loss, total, correct = 0.0, 0, 0
    tp: dict[int, int] = {}
    fp: dict[int, int] = {}
    fn: dict[int, int] = {}
    for xb, yb in loader:
        xb, yb = xb.to(device), yb.to(device)
        out = model(xb)
        loss = criterion(out, yb)
        total_loss += loss.item() * xb.size(0)
        preds = out.argmax(dim=1)
        correct += (preds == yb).sum().item()
        total += xb.size(0)
        for label, pred in zip(yb.detach().cpu().tolist(), preds.detach().cpu().tolist()):
            if pred == label:
                tp[label] = tp.get(label, 0) + 1
            else:
                fp[pred] = fp.get(pred, 0) + 1
                fn[label] = fn.get(label, 0) + 1
    labels = sorted(set(tp) | set(fp) | set(fn))
    recalls: dict[int, float] = {}
    f1s: list[float] = []
    for label in labels:
        tpa = tp.get(label, 0)
        fna = fn.get(label, 0)
        fpa = fp.get(label, 0)
        recall = tpa / max(tpa + fna, 1)
        precision = tpa / max(tpa + fpa, 1)
        f1 = 2 * precision * recall / max(precision + recall, 1e-12) if (precision + recall) > 0 else 0.0
        recalls[label] = recall
        f1s.append(f1)
    metrics = {
        "val_loss": total_loss / max(total, 1),
        "val_accuracy": correct / max(total, 1),
        "val_macro_f1": float(sum(f1s) / len(f1s)) if f1s else 0.0,
    }
    for label, recall in recalls.items():
        metrics[f"val_recall_class_{label}"] = recall
    return metrics


def _save_raw_bundle(path: str, payload: dict[str, Any]) -> None:
    """保存不含模型的中间元数据文件（原子写入）。"""
    atomic_write_json(path, payload)


def _export_model_bundle(cfg: dict, model: nn.Module, input_dim: int, num_classes: int,
                         preprocessor: dict, signature: dict, metadata: dict,
                         output_dir: str) -> str:
    os.makedirs(output_dir, exist_ok=True)
    bundle_path = os.path.join(output_dir, "model_bundle.pt")
    bundle = {
        "state_dict": model.state_dict(),
        "model_config": {
            "input_dim": int(input_dim),
            "hidden": int(cfg.get("hidden", 128)),
            "num_classes": int(num_classes),
            "class_name": "MLP",
        },
        "preprocessor": preprocessor,
        "signature": signature,
        "metadata": metadata,
    }
    save_model_bundle(bundle_path, bundle)
    return bundle_path


def main() -> int:
    global _TRACKER
    # 兼容 Task 容器 Args 模式：python train.py prepare_dataset.py --endpoint ...
    if len(sys.argv) >= 2 and sys.argv[1].endswith("prepare_dataset.py"):
        import prepare_dataset
        sys.argv = [sys.argv[0]] + sys.argv[2:]
        return prepare_dataset.main()

    reset_stop_event()
    install_signal_handlers()

    parser = argparse.ArgumentParser()
    parser.add_argument("--config", default=os.environ.get("TRAIN_CONFIG", ""))
    args = parser.parse_args()
    cfg = load_config(args.config)

    rank, world_size, device = init_distributed(cfg)
    torch.manual_seed(int(cfg.get("seed", 42)) + rank)
    np.random.seed(int(cfg.get("seed", 42)) + rank)

    job_id = os.environ.get("TRAINING_JOB_ID", "local")
    store = ObjectStore()
    tracker = Tracker(enabled=(rank == 0), cfg=cfg, job_id=job_id)
    _TRACKER = tracker

    run_id = tracker.run_id if rank == 0 else (os.environ.get("MLFLOW_RUN_ID") or "no-run")
    experiment_name = os.environ.get("MLFLOW_EXPERIMENT_NAME") or cfg["mlflow"].get("experiment", "ml-platform")
    store_prefix = os.environ.get("CHECKPOINT_PREFIX", f"{experiment_name}/{run_id or job_id}".replace(" ", "_"))
    exit_code = 0

    try:
        # 1. 数据 + 共享预处理（推理侧复用同一 preprocessor 状态）
        dataset = load_dataset(cfg, store)
        x_train_np, y_train_np = dataset["x_train"], dataset["y_train"]
        x_val_np, y_val_np = dataset["x_val"], dataset["y_val"]
        fingerprint = dataset["fingerprint"]
        input_dim = int(x_train_np.shape[1])
        num_classes = int(max(int(np.max(y_train_np)) + 1, int(np.max(y_val_np)) + 1))

        preprocessor = fit_preprocessor(x_train_np)
        x_train = torch.tensor(transform_features(x_train_np, preprocessor), dtype=torch.float32)
        y_train = torch.tensor(y_train_np, dtype=torch.long)
        x_val = torch.tensor(transform_features(x_val_np, preprocessor), dtype=torch.float32)
        y_val = torch.tensor(y_val_np, dtype=torch.long)

        # 2. 模型 / 优化器 / 损失
        model = MLP(input_dim, num_classes, int(cfg.get("hidden", 128))).to(device)
        optimizer = torch.optim.Adam(model.parameters(), lr=float(cfg.get("lr", 0.001)))
        criterion = nn.CrossEntropyLoss()
        ddp_model = DDP(model, device_ids=[device.index] if device.type == "cuda" else None) \
            if world_size > 1 else model

        train_indices = list(range(len(y_train)))
        train_sampler = DistributedSampler(train_indices, num_replicas=world_size, rank=rank, shuffle=True) \
            if world_size > 1 else None
        train_loader = DataLoader(
            TensorDataset(x_train, y_train),
            batch_size=int(cfg["batch_size"]),
            shuffle=(train_sampler is None),
            sampler=train_sampler,
        )
        val_loader = DataLoader(TensorDataset(x_val, y_val), batch_size=256, shuffle=False)

        # 3. 续训：恢复 epoch / 模型 / 优化器
        start_epoch = 0
        ckpt = find_resume_checkpoint(cfg, store, rank, store_prefix)
        if ckpt is not None:
            model.load_state_dict(ckpt["model"])
            try:
                optimizer.load_state_dict(ckpt["optimizer"])
            except Exception as exc:  # noqa: BLE001
                print(f"[checkpoint] optimizer state not restored ({exc}); continue with fresh optimizer", flush=True)
            resumed_epoch = int(ckpt.get("epoch", 0))
            start_epoch = resumed_epoch if ckpt.get("partial") else resumed_epoch + 1

        code_ver = code_version()
        env_snapshot = environment_snapshot()
        tracker.log_params({
            "lr": cfg.get("lr"), "batch_size": cfg.get("batch_size"), "epochs": cfg.get("epochs"),
            "hidden": cfg.get("hidden"), "optimizer": "Adam", "device": str(device),
            "world_size": world_size, "resume": cfg["checkpoint"].get("resume", False),
            "start_epoch": start_epoch, "dataset": cfg["dataset"].get("name"),
            "training_job_id": job_id, "dataset_hash": fingerprint["sha256"],
            "code_version": code_ver,
        })
        tracker.log_lineage(code_ver, env_snapshot, fingerprint)
        tracker.log_dataset(fingerprint, x_train_np, y_train_np)
        if rank == 0:
            _save_raw_bundle(
                os.path.join(cfg["paths"]["output_dir"], "environment.json"),
                env_snapshot,
            )
            _save_raw_bundle(
                os.path.join(cfg["paths"]["output_dir"], "dataset.json"),
                fingerprint,
            )

        epochs = int(cfg.get("epochs", 3))
        interval = max(int(cfg["checkpoint"].get("interval", 1)), 1)
        last_metrics: dict[str, float] = {}
        best_metrics: dict[str, float] = {}
        best_accuracy = -1.0
        best_epoch = -1
        last_ckpt_uri = os.environ.get("CHECKPOINT_S3_URI", "")
        interrupted = False

        # 4. 训练循环
        for epoch in range(start_epoch, epochs):
            t0 = time.time()
            if train_sampler is not None:
                train_sampler.set_epoch(epoch)
            try:
                train_loss = train_epoch(ddp_model, train_loader, optimizer, criterion, device, should_stop=stop_requested)
            except GracefulStop:
                interrupted = True
                if rank == 0:
                    uri = save_checkpoint(model, optimizer, epoch, last_metrics, cfg, store,
                                          store_prefix, rank, log_mlflow=True, partial=True)
                    if uri:
                        last_ckpt_uri = uri
                    print(f"[train] graceful stop during epoch {epoch + 1}; checkpoint saved → {last_ckpt_uri}", flush=True)
                    tracker.log_eval_metrics("interrupted", {"last_val_accuracy": last_metrics.get("val_accuracy", 0.0)}, step=epoch)
                    tracker._safe_tag("interrupted_epoch", str(epoch))
                    tracker.finish("KILLED")
                exit_code = RESUME_EXIT_CODE
                break

            eval_metrics = evaluate(model, val_loader, criterion, device)
            eval_metrics["train_loss"] = train_loss
            eval_metrics["epoch_seconds"] = time.time() - t0
            for key in ("val_loss", "val_accuracy", "val_macro_f1"):
                eval_metrics[key] = all_reduce_mean(eval_metrics[key], world_size)
            last_metrics = eval_metrics

            if rank == 0:
                print(f"[train] epoch {epoch + 1}/{epochs} train_loss={train_loss:.4f} "
                      f"val_loss={last_metrics['val_loss']:.4f} val_acc={last_metrics['val_accuracy']:.4f} "
                      f"macro_f1={last_metrics['val_macro_f1']:.4f} ({last_metrics['epoch_seconds']:.2f}s)", flush=True)
                tracker.log_eval_metrics("epoch", last_metrics, step=epoch)
                if last_metrics["val_accuracy"] > best_accuracy:
                    best_accuracy = last_metrics["val_accuracy"]
                    best_epoch = epoch
                    best_metrics = dict(last_metrics)
                    tracker.log_metrics({"best_val_accuracy": best_accuracy}, step=epoch)
                    tracker._safe_tag("best_epoch", str(best_epoch))

            done = (epoch + 1 == epochs) or ((epoch + 1) % interval == 0)
            if done and rank == 0:
                uri = save_checkpoint(model, optimizer, epoch, last_metrics, cfg, store,
                                      store_prefix, rank, log_mlflow=True, partial=False)
                if uri:
                    last_ckpt_uri = uri
                    print(f"[checkpoint] saved epoch {epoch + 1} → {uri}", flush=True)
            if world_size > 1:
                dist.barrier()

        if interrupted:
            return RESUME_EXIT_CODE

        # 5. 最终评估与模型产物
        if rank == 0:
            tracker.log_eval_metrics("final", last_metrics)
            tracker.log_eval_metrics("best", best_metrics or last_metrics)
            tracker.log_metrics({"final_val_accuracy": last_metrics.get("val_accuracy", 0.0)})
            tracker._safe_param("checkpoint_uri", last_ckpt_uri)
            tracker._safe_tag("checkpoint_uri", last_ckpt_uri)

            model_bucket = os.environ.get("MODEL_BUCKET") or cfg["model"].get("bucket", "")
            model_name = cfg["model"].get("name") or cfg["dataset"].get("name", "model")
            signature = make_signature(input_dim, num_classes)
            bundle_metadata = {
                "run_id": tracker.run_id,
                "job_id": job_id,
                "model_name": model_name,
                "registered": bool(cfg["model"].get("register")) and bool(cfg["model"].get("name")),
                "dataset": fingerprint,
                "code_version": code_ver,
                "environment": env_snapshot,
                "metrics": {"final": last_metrics, "best": best_metrics or last_metrics, "best_epoch": best_epoch},
                "preprocessor_version": preprocessor["version"],
                "platform_remote_paths": cfg.get("_platform_remote_paths", {}),
                "signature": signature,
            }
            model_local = _export_model_bundle(
                cfg, model, input_dim, num_classes, preprocessor, signature, bundle_metadata,
                cfg["paths"]["model_dir"],
            )
            model_key = f"{model_name}/{tracker.run_id or job_id}/model_bundle.pt"
            store.upload(model_bucket, model_key, model_local)
            store.upload(model_bucket, f"{model_name}/{tracker.run_id or job_id}/model.pt", model_local)
            tracker.log_artifact(model_local, artifact_path="model_export")
            input_example = x_train[:2].detach().cpu().numpy()
            tracker.log_model(model, input_dim, int(cfg.get("hidden", 128)), num_classes, input_example, bundle_metadata)
            tracker.finish("FINISHED")
            print(f"[train] finished job={job_id} run_id={tracker.run_id} model={model_local} "
                  f"dataset_hash={fingerprint['sha256']} code_version={code_ver}", flush=True)
        if world_size > 1:
            dist.barrier()
    except Exception as exc:  # noqa: BLE001
        exit_code = 1
        if rank == 0:
            print(f"[train] failed: {exc}", flush=True)
            tracker.finish("FAILED")
        else:
            print(f"[train] rank {rank} failed: {exc}", flush=True)
    finally:
        if world_size > 1 and dist.is_initialized():
            try:
                dist.destroy_process_group()
            except Exception as exc:  # noqa: BLE001
                print(f"[train] destroy process group failed: {exc}", flush=True)
    return exit_code


if __name__ == "__main__":
    sys.exit(main())