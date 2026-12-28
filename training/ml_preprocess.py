"""训练与推理共享的数据预处理、签名与血缘工具（唯一真源）。

本模块是防训练-推理偏差的核心边界：
- 训练脚本 `train.py` 通过 `fit_preprocessor` / `transform_features` 拟合并应用标准化；
- 数据准备脚本 `prepare_dataset.py` 复用 `generate_synthetic` 与 `dataset_fingerprint`；
- 推理服务 `inference/model_server.py` 导入同一份 `preprocessor` 状态并调用 `preprocess_inputs`。

所有函数只依赖 numpy 标准能力；torch 仅在读写模型制品时延迟导入。
"""

from __future__ import annotations

import hashlib
import importlib.metadata
import json
import os
import platform
import subprocess
import sys
import tempfile
from datetime import datetime, timezone
from typing import Any

import numpy as np

PREPROCESSOR_VERSION = 1
PREPROCESSOR_TYPE = "standard_scaler"
FEATURE_CLIP = 6.0
SIGNATURE_INPUT_NAME = "features"
SIGNATURE_OUTPUT_NAME = "logits"
MLFLOW_INPUT_NAME = "features"
MLFLOW_OUTPUT_NAME = "logits"


def _require_positive_int(name: str, value: Any) -> int:
    if isinstance(value, bool) or not isinstance(value, int) or value <= 0:
        raise ValueError(f"{name} must be a positive integer, got {value!r}")
    return value


def generate_synthetic(samples: int, features: int, classes: int, seed: int = 42) -> tuple[np.ndarray, np.ndarray, np.ndarray, np.ndarray]:
    """生成确定性的高斯聚类分类数据集（训练与数据准备共享实现）。"""
    samples = _require_positive_int("samples", samples)
    features = _require_positive_int("features", features)
    classes = _require_positive_int("classes", classes)
    if samples < 2:
        raise ValueError("samples must be >= 2 to build train/validation splits")
    rng = np.random.default_rng(seed)
    prototypes = rng.normal(0, 2.0, size=(classes, features)).astype(np.float32)
    labels = rng.integers(0, classes, size=samples)
    x = prototypes[labels] + rng.normal(0, 0.8, size=(samples, features)).astype(np.float32)
    y = labels.astype(np.int64)
    split = max(1, min(samples - 1, int(samples * 0.8)))
    return x[:split], y[:split], x[split:], y[split:]


def _as_2d_finite(x: Any, name: str) -> np.ndarray:
    arr = np.asarray(x, dtype=np.float32)
    if arr.ndim == 1:
        arr = arr.reshape(1, -1)
    if arr.ndim != 2 or arr.shape[0] == 0 or arr.shape[1] == 0:
        raise ValueError(f"{name} must be a non-empty 2D array, got shape {arr.shape}")
    if not np.all(np.isfinite(arr)):
        raise ValueError(f"{name} contains NaN or Inf")
    return arr


def fit_preprocessor(x_train: np.ndarray) -> dict[str, Any]:
    """仅基于训练集拟合标准化参数；推理侧严格复用该状态。"""
    arr = _as_2d_finite(x_train, "x_train")
    mean = arr.mean(axis=0, dtype=np.float64)
    std = arr.std(axis=0, dtype=np.float64)
    std = np.where(std < 1e-6, 1.0, std)
    state = {
        "version": PREPROCESSOR_VERSION,
        "type": PREPROCESSOR_TYPE,
        "feature_dim": int(arr.shape[1]),
        "mean": [float(v) for v in mean.tolist()],
        "std": [float(v) for v in std.tolist()],
        "clip": FEATURE_CLIP,
    }
    validate_preprocessor(state)
    return state


def validate_preprocessor(state: dict[str, Any]) -> dict[str, Any]:
    if not isinstance(state, dict):
        raise ValueError("preprocessor state must be a mapping")
    if state.get("version") != PREPROCESSOR_VERSION:
        raise ValueError(f"unsupported preprocessor version: {state.get('version')!r}")
    if state.get("type") != PREPROCESSOR_TYPE:
        raise ValueError(f"unsupported preprocessor type: {state.get('type')!r}")
    dim = _require_positive_int("feature_dim", state.get("feature_dim"))
    mean = state.get("mean")
    std = state.get("std")
    if not isinstance(mean, list) or not isinstance(std, list) or len(mean) != dim or len(std) != dim:
        raise ValueError("preprocessor mean/std length must equal feature_dim")
    mean_arr = np.asarray(mean, dtype=np.float64)
    std_arr = np.asarray(std, dtype=np.float64)
    if not np.all(np.isfinite(mean_arr)) or not np.all(np.isfinite(std_arr)) or np.any(std_arr <= 0):
        raise ValueError("preprocessor mean/std must be finite and std must be positive")
    clip = state.get("clip", FEATURE_CLIP)
    if not isinstance(clip, (int, float)) or isinstance(clip, bool) or float(clip) <= 0:
        raise ValueError("preprocessor clip must be a positive number")
    return state


def transform_features(x: Any, preprocessor: dict[str, Any]) -> np.ndarray:
    """将原始特征按已拟合的标准化状态转换为模型输入（float32）。"""
    state = validate_preprocessor(preprocessor)
    arr = _as_2d_finite(x, "features")
    dim = int(state["feature_dim"])
    if arr.shape[1] != dim:
        raise ValueError(f"feature dimension mismatch: expected {dim}, got {arr.shape[1]}")
    mean = np.asarray(state["mean"], dtype=np.float64)
    std = np.asarray(state["std"], dtype=np.float64)
    clip = float(state.get("clip", FEATURE_CLIP))
    out = np.clip((arr.astype(np.float64) - mean) / std, -clip, clip).astype(np.float32)
    return out


def preprocess_inputs(raw: Any, preprocessor: dict[str, Any]) -> np.ndarray:
    """推理入口统一预处理：接受单个样本或批量样本，输出 2D float32。"""
    if isinstance(raw, str):
        parsed = parse_prompt_features(raw, int(validate_preprocessor(preprocessor)["feature_dim"]))
    elif isinstance(raw, (list, tuple, np.ndarray)):
        if len(raw) == 0:
            raise ValueError("input features must not be empty")
        if isinstance(raw, np.ndarray):
            parsed = _as_2d_finite(raw, "input")
        elif all(isinstance(v, (int, float)) and not isinstance(v, bool) for v in raw):
            parsed = _as_2d_finite([raw], "input")
        else:
            parsed = _as_2d_finite(raw, "input")
    else:
        raise ValueError("input must be a feature vector, a batch of vectors, or a numeric text prompt")
    return transform_features(parsed, preprocessor)


def parse_prompt_features(prompt: Any, feature_dim: int) -> list[float]:
    """解析文本 prompt 为数值特征向量；支持 JSON 数组或逗号/空白分隔数字。"""
    if not isinstance(prompt, str) or not prompt.strip():
        raise ValueError("prompt must be a non-empty numeric string")
    text = prompt.strip()
    if text.startswith("["):
        try:
            parsed = json.loads(text)
        except json.JSONDecodeError as exc:
            raise ValueError(f"invalid JSON feature prompt: {exc}") from exc
        if not isinstance(parsed, list):
            raise ValueError("JSON prompt must be an array of numbers")
        values = parsed
    else:
        normalized = text.replace(",", " ").replace(";", " ").replace("\n", " ")
        values = normalized.split()
    if len(values) != feature_dim:
        raise ValueError(f"prompt must contain exactly {feature_dim} numeric features, got {len(values)}")
    out: list[float] = []
    for item in values:
        if isinstance(item, bool) or not isinstance(item, (int, float, str)):
            raise ValueError("prompt features must be numeric")
        try:
            number = float(item)
        except (TypeError, ValueError) as exc:
            raise ValueError(f"invalid numeric feature value: {item!r}") from exc
        if not np.isfinite(number):
            raise ValueError("prompt features must be finite")
        out.append(number)
    return out


def make_signature(input_dim: int, num_classes: int) -> dict[str, Any]:
    """构造 MLflow 2.17 可解析的 tensor Model Signature 字典。"""
    input_dim = _require_positive_int("input_dim", input_dim)
    num_classes = _require_positive_int("num_classes", num_classes)
    return {
        "inputs": [{
            "name": MLFLOW_INPUT_NAME,
            "type": "tensor",
            "tensor-spec": {"dtype": "float32", "shape": [-1, input_dim]},
        }],
        "outputs": [{
            "name": MLFLOW_OUTPUT_NAME,
            "type": "tensor",
            "tensor-spec": {"dtype": "float32", "shape": [-1, num_classes]},
        }],
    }


def dataset_fingerprint(x_train: np.ndarray, y_train: np.ndarray, x_val: np.ndarray, y_val: np.ndarray) -> dict[str, Any]:
    """对训练/验证数组做稳定 SHA-256 指纹，用于 MLflow dataset lineage。"""
    digest = hashlib.sha256()

    def feed(name: str, arr: Any) -> None:
        a = np.ascontiguousarray(np.asarray(arr))
        digest.update(name.encode("utf-8"))
        digest.update(str(a.dtype).encode("utf-8"))
        digest.update(str(a.shape).encode("utf-8"))
        digest.update(a.tobytes())

    feed("x_train", x_train)
    feed("y_train", y_train)
    feed("x_val", x_val)
    feed("y_val", y_val)
    x_arr = np.asarray(x_train)
    y_arr = np.asarray(y_train)
    return {
        "sha256": digest.hexdigest(),
        "features": int(x_arr.shape[1]),
        "classes": int(max(int(np.max(y_arr)) + 1, int(np.max(y_val)) + 1)) if y_arr.size or np.asarray(y_val).size else 0,
        "train_samples": int(x_arr.shape[0]),
        "val_samples": int(np.asarray(x_val).shape[0]),
    }


def file_sha256(path: str) -> str:
    h = hashlib.sha256()
    with open(path, "rb") as f:
        for chunk in iter(lambda: f.read(1024 * 1024), b""):
            h.update(chunk)
    return h.hexdigest()


def code_version() -> str:
    """记录代码版本：优先环境变量 CODE_VERSION/GIT_COMMIT，其次 git 仓库 HEAD + dirty 标记。"""
    for key in ("CODE_VERSION", "GIT_COMMIT"):
        value = os.environ.get(key, "").strip()
        if value:
            return value
    repo_root = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
    try:
        head = subprocess.run(
            ["git", "rev-parse", "HEAD"], cwd=repo_root, capture_output=True,
            text=True, timeout=5, check=False,
        )
        if head.returncode != 0 or not head.stdout.strip():
            return "unknown"
        sha = head.stdout.strip()
        status = subprocess.run(
            ["git", "status", "--porcelain", "--untracked-files=no"], cwd=repo_root,
            capture_output=True, text=True, timeout=5, check=False,
        )
        dirty = bool(status.returncode == 0 and status.stdout.strip())
        return f"{sha}-dirty" if dirty else sha
    except (OSError, subprocess.SubprocessError):
        return "unknown"


def environment_snapshot() -> dict[str, Any]:
    """采集运行时环境与关键依赖版本，随 Run/模型制品落盘。"""
    packages = ["torch", "numpy", "mlflow", "PyYAML", "boto3", "mlflow-skinny", "scikit-learn", "prometheus-client"]
    versions: dict[str, str] = {}
    for pkg in packages:
        try:
            versions[pkg] = importlib.metadata.version(pkg)
        except importlib.metadata.PackageNotFoundError:
            continue
    return {
        "python": sys.version.split()[0],
        "platform": platform.platform(),
        "machine": platform.machine(),
        "dependencies": versions,
        "captured_at": datetime.now(timezone.utc).isoformat(),
    }


def atomic_write_bytes(path: str, payload: bytes) -> None:
    parent = os.path.dirname(os.path.abspath(path))
    os.makedirs(parent, exist_ok=True)
    fd, tmp_path = tempfile.mkstemp(prefix=".tmp-", dir=parent)
    try:
        with os.fdopen(fd, "wb") as f:
            f.write(payload)
            f.flush()
            os.fsync(f.fileno())
        os.replace(tmp_path, path)
    except Exception:
        if os.path.exists(tmp_path):
            os.unlink(tmp_path)
        raise


def atomic_write_json(path: str, payload: Any) -> None:
    data = json.dumps(payload, ensure_ascii=False, indent=2, sort_keys=True).encode("utf-8")
    atomic_write_bytes(path, data)


def save_preprocessor(path: str, preprocessor: dict[str, Any]) -> None:
    validate_preprocessor(preprocessor)
    atomic_write_json(path, preprocessor)


def load_preprocessor(path: str) -> dict[str, Any]:
    with open(path, "r", encoding="utf-8") as f:
        state = json.load(f)
    return validate_preprocessor(state)


def save_model_bundle(path: str, bundle: dict[str, Any]) -> None:
    """原子写入训练模型制品（state_dict + preprocessor + signature + lineage metadata）。"""
    required = ("state_dict", "model_config", "preprocessor", "signature", "metadata")
    missing = [k for k in required if k not in bundle]
    if missing:
        raise ValueError(f"model bundle missing required keys: {missing}")
    validate_preprocessor(bundle["preprocessor"])
    import torch  # 延迟导入：数据准备/轻量单元测试无需加载 torch

    parent = os.path.dirname(os.path.abspath(path))
    os.makedirs(parent, exist_ok=True)
    fd, tmp_path = tempfile.mkstemp(prefix=".model-", suffix=".pt", dir=parent)
    os.close(fd)
    try:
        torch.save(bundle, tmp_path)
        with open(tmp_path, "rb") as f:
            os.fsync(f.fileno())
        os.replace(tmp_path, path)
    except Exception:
        if os.path.exists(tmp_path):
            os.unlink(tmp_path)
        raise


def load_model_bundle(path: str) -> dict[str, Any]:
    """加载并校验模型制品；仅允许安全张量/基础容器类型。"""
    if not os.path.isfile(path):
        raise FileNotFoundError(f"model bundle not found: {path}")
    import torch

    try:
        bundle = torch.load(path, map_location="cpu", weights_only=True)
    except Exception as exc:  # noqa: BLE001
        raise RuntimeError(f"failed to load model bundle {path}: {exc}") from exc
    if not isinstance(bundle, dict):
        raise ValueError("model bundle must be a mapping")
    required = ("state_dict", "model_config", "preprocessor", "signature", "metadata")
    missing = [k for k in required if k not in bundle]
    if missing:
        raise ValueError(f"model bundle missing required keys: {missing}")
    validate_preprocessor(bundle["preprocessor"])
    return bundle


def softmax(logits: np.ndarray) -> np.ndarray:
    arr = np.asarray(logits, dtype=np.float64)
    if arr.ndim != 2:
        raise ValueError("logits must be 2D")
    shifted = arr - np.max(arr, axis=1, keepdims=True)
    exp = np.exp(shifted)
    denom = np.sum(exp, axis=1, keepdims=True)
    denom = np.where(denom <= 0, 1.0, denom)
    return (exp / denom).astype(np.float32)