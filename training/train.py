"""Mini ML Platform 训练入口：配置化 + PyTorch 单卡/DDP + MinIO + MLflow + Checkpoint 续训。

环境变量（由平台 Training Controller 注入，也可本地手动指定）：
  TRAIN_CONFIG           YAML 配置路径（默认 /app/config.example.yaml）
  MLFLOW_TRACKING_URI    MLflow Tracking Server 地址（空则不追踪）
  MLFLOW_EXPERIMENT_ID   平台预创建实验 ID（可选）
  MLFLOW_RUN_ID          平台预创建 Run ID（可选；同一次训练重试/续训复用）
  TRAINING_JOB_ID        平台训练任务 ID（用于 MLflow tag 与对象存储路径）
  MODEL_NAME / REGISTER_MODEL  模型注册名 / 是否自动注册
  RESUME                 是否从 MinIO checkpoint 续训（true/false）
  CHECKPOINT_S3_URI      指定续训 checkpoint（s3://checkpoints/.../latest.pt）
  MINIO_ENDPOINT / MINIO_ACCESS_KEY / MINIO_SECRET_KEY  对象存储连接
  WORLD_SIZE / RANK / MASTER_ADDR / MASTER_PORT          DDP 拓扑（单卡默认 1/0）
"""

import argparse
import json
import os
import sys
import tempfile
import time
from datetime import timedelta

import numpy as np
import torch
import torch.distributed as dist
import torch.nn as nn
from torch.nn.parallel import DistributedDataParallel as DDP
from torch.utils.data import DataLoader, TensorDataset, DistributedSampler
import yaml

from ml_model import MLP

# ---- 可选依赖：boto3 / mlflow（未安装时降级为本地训练）----
try:
    import boto3
except ImportError:  # pragma: no cover
    boto3 = None

try:
    import mlflow
    import mlflow.pytorch
except ImportError:  # pragma: no cover
    mlflow = None


# ---- 配置加载 ----

DEFAULT_CONFIG = {
    "seed": 42,
    "epochs": 3,
    "batch_size": 64,
    "lr": 0.001,
    "hidden": 128,
    "device": "auto",
    "dataset": {
        "name": "synthetic-digits",
        "source": "auto",
        "bucket": "datasets",
        "key": "synthetic-digits.npz",
        "local_path": "/tmp/synthetic-digits.npz",
        "samples": 2048,
        "features": 64,
        "classes": 10,
    },
    "checkpoint": {
        "bucket": "checkpoints",
        "interval": 1,
        "resume": False,
    },
    "mlflow": {"experiment": "ml-platform", "log_checkpoints": True},
    "model": {"name": "", "register": False},
}


def deep_merge(base: dict, override: dict) -> dict:
    out = dict(base)
    for k, v in (override or {}).items():
        if isinstance(v, dict) and isinstance(out.get(k), dict):
            out[k] = deep_merge(out[k], v)
        else:
            out[k] = v
    return out


def load_config(path: str) -> dict:
    with open(path, "r", encoding="utf-8") as f:
        raw = yaml.safe_load(f) or {}
    cfg = deep_merge(DEFAULT_CONFIG, raw)
    # 环境变量优先级最高（平台注入的 resume / model 注册设置）
    resume_env = os.environ.get("RESUME", "").lower()
    if resume_env in ("1", "true", "yes"):
        cfg["checkpoint"]["resume"] = True
    elif resume_env in ("0", "false", "no"):
        cfg["checkpoint"]["resume"] = False
    if os.environ.get("MODEL_NAME"):
        cfg["model"]["name"] = os.environ["MODEL_NAME"]
    if os.environ.get("REGISTER_MODEL", "").lower() in ("1", "true", "yes"):
        cfg["model"]["register"] = True
    elif os.environ.get("REGISTER_MODEL", "").lower() in ("0", "false", "no"):
        cfg["model"]["register"] = False
    return cfg


# ---- MinIO / S3 对象存储 ----

class ObjectStore:
    """封装 S3 协议访问 MinIO：数据集下载、Checkpoint/模型上传。"""

    def __init__(self):
        self.endpoint = os.environ.get("MINIO_ENDPOINT", "")
        self.access_key = os.environ.get("MINIO_ACCESS_KEY", "minioadmin")
        self.secret_key = os.environ.get("MINIO_SECRET_KEY", "minioadmin")
        self.client = None
        if self.endpoint and boto3 is not None:
            self.client = boto3.client(
                "s3",
                endpoint_url=self.endpoint,
                aws_access_key_id=self.access_key,
                aws_secret_access_key=self.secret_key,
                region_name="us-east-1",
            )

    @property
    def enabled(self) -> bool:
        return self.client is not None

    def download(self, bucket: str, key: str, dest: str) -> bool:
        if not self.enabled:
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

def generate_synthetic(samples: int, features: int, classes: int, seed: int):
    rng = np.random.default_rng(seed)
    prototypes = rng.normal(0, 2.0, size=(classes, features)).astype(np.float32)
    labels = rng.integers(0, classes, size=samples)
    x = prototypes[labels] + rng.normal(0, 0.8, size=(samples, features)).astype(np.float32)
    y = labels.astype(np.int64)
    split = int(samples * 0.8)
    return x[:split], y[:split], x[split:], y[split:]


def load_dataset(cfg: dict, store: ObjectStore):
    """按配置加载数据集：MinIO → 本地缓存 → 合成数据兜底。"""
    ds = cfg["dataset"]
    source = ds.get("source", "auto")
    x_train = y_train = x_val = y_val = None

    if source in ("auto", "minio") and store.enabled:
        local_path = ds.get("local_path") or os.path.join(
            tempfile.gettempdir(), f"{ds.get('name', 'dataset')}.npz")
        ok = os.path.exists(local_path) or store.download(ds["bucket"], ds["key"], local_path)
        if ok:
            data = np.load(local_path)
            x_train, y_train = data["x_train"], data["y_train"]
            x_val, y_val = data["x_val"], data["y_val"]
            print(f"[train] dataset loaded from {local_path}: train={len(y_train)} val={len(y_val)}", flush=True)
        elif source == "minio":
            raise RuntimeError(f"failed to load dataset s3://{ds['bucket']}/{ds['key']}")

    if x_train is None:
        x_train, y_train, x_val, y_val = generate_synthetic(
            ds.get("samples", 2048), ds.get("features", 64),
            ds.get("classes", 10), cfg.get("seed", 42))
        print(f"[train] synthetic dataset: train={len(y_train)} val={len(y_val)}", flush=True)

    x_train = torch.tensor(x_train, dtype=torch.float32)
    y_train = torch.tensor(y_train, dtype=torch.long)
    x_val = torch.tensor(x_val, dtype=torch.float32)
    y_val = torch.tensor(y_val, dtype=torch.long)
    return x_train, y_train, x_val, y_val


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
    """MLflow 追踪封装：仅在 rank 0 生效；连接失败时降级为本地日志。"""

    def __init__(self, enabled: bool, cfg: dict, job_id: str):
        self.enabled = enabled and mlflow is not None
        self.cfg = cfg
        self.run_id = ""
        self.experiment_id = ""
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
        try:
            mlflow.set_tag(key, value)
        except Exception as exc:  # noqa: BLE001
            print(f"[mlflow] set_tag {key} failed: {exc}", flush=True)

    def log_params(self, params: dict):
        if not self.enabled:
            return
        # 续训/重试复用同一 Run 时重复写参数可能冲突：逐项容错
        for k, v in params.items():
            try:
                mlflow.log_param(k, str(v))
            except Exception:  # noqa: BLE001
                pass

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

    def log_model(self, model: nn.Module, input_dim: int, hidden: int, num_classes: int):
        """记录 PyTorch 模型产物；配置了 model.name + register 时注册到 Model Registry。"""
        if not self.enabled:
            return None
        model_name = self.cfg["model"].get("name", "")
        register = bool(self.cfg["model"].get("register")) and bool(model_name)
        code_paths = [os.path.join(os.path.dirname(os.path.abspath(__file__)), "ml_model.py")]
        try:
            mlflow.pytorch.log_model(
                model,
                artifact_path="model",
                code_paths=code_paths,
                registered_model_name=model_name if register else None,
                pip_requirements=["torch", "numpy"],
            )
            if register:
                self._safe_tag("registered_model_name", model_name)
                print(f"[mlflow] model registered: {model_name}", flush=True)
            else:
                print("[mlflow] model logged to artifact path 'model'", flush=True)
        except Exception as exc:  # noqa: BLE001
            print(f"[mlflow] log_model failed: {exc}", flush=True)
            return None
        try:
            # 记录 model card（输入维度/结构超参/最终指标）
            with tempfile.NamedTemporaryFile("w", suffix=".json", delete=False) as f:
                json.dump({
                    "input_dim": input_dim, "hidden": hidden, "num_classes": num_classes,
                    "model_name": model_name, "registered": register, "run_id": self.run_id,
                }, f, ensure_ascii=False, indent=2)
                card_path = f.name
            mlflow.log_artifact(card_path, artifact_path="model")
            os.unlink(card_path)
        except Exception:  # noqa: BLE001
            pass
        return self.run_id

    def finish(self, status: str = "FINISHED"):
        if not self.enabled:
            return
        try:
            self._safe_tag("train_status", status)
            mlflow.end_run(status=status if status in ("FINISHED", "FAILED", "KILLED") else "FINISHED")
        except Exception:  # noqa: BLE001
            pass


# ---- Checkpoint ----

def find_resume_checkpoint(cfg: dict, store: ObjectStore, rank: int, store_prefix: str):
    """解析续训 checkpoint 来源：环境变量 CHECKPOINT_S3_URI → S3 latest.pt → 无。"""
    if not cfg["checkpoint"].get("resume"):
        return None
    uri = os.environ.get("CHECKPOINT_S3_URI", "")
    bucket, key = parse_s3_uri(uri)
    if not bucket:
        bucket = cfg["checkpoint"]["bucket"]
        key = f"{store_prefix}/latest.pt"
    local = os.path.join(tempfile.gettempdir(), "resume-checkpoint.pt")
    ok = False
    if rank == 0:
        ok = store.download(bucket, key, local)
        # rank0 下载完成后通过共享 tmp 目录（同节点）提供服务；跨节点场景可改为每个 rank 各自下载
    if not store.enabled:
        ok = os.path.exists(local)
    # 简化：每个 rank 直接尝试从本地文件 / MinIO 读取（对象存储可重复下载）
    if rank != 0 and store.enabled and not os.path.exists(local):
        ok = store.download(bucket, key, local)
    if not ok or not os.path.exists(local):
        if rank == 0:
            print(f"[checkpoint] resume requested but s3://{bucket}/{key} not found, start fresh", flush=True)
        return None
    try:
        ckpt = torch.load(local, map_location="cpu", weights_only=False)
        if rank == 0:
            print(f"[checkpoint] resumed from s3://{bucket}/{key} (epoch={ckpt.get('epoch')})", flush=True)
        return ckpt
    except Exception as exc:  # noqa: BLE001
        if rank == 0:
            print(f"[checkpoint] load resume checkpoint failed: {exc}", flush=True)
        return None


def save_checkpoint(model, optimizer, epoch, metrics, cfg, store: ObjectStore, store_prefix: str,
                    rank: int, log_mlflow: bool):
    if rank != 0:
        return ""
    ckpt = {
        "epoch": epoch,
        "model": model.state_dict(),
        "optimizer": optimizer.state_dict(),
        "metrics": metrics,
        "config": cfg,
    }
    local_path = os.path.join(tempfile.gettempdir(), f"checkpoint-epoch-{epoch}.pt")
    torch.save(ckpt, local_path)
    bucket = cfg["checkpoint"]["bucket"]
    epoch_key = f"{store_prefix}/checkpoint-epoch-{epoch}.pt"
    latest_key = f"{store_prefix}/latest.pt"
    store.upload(bucket, epoch_key, local_path)
    store.upload(bucket, latest_key, local_path)
    if log_mlflow and cfg["mlflow"].get("log_checkpoints", True):
        tracker_artifact(local_path, f"checkpoints/epoch-{epoch}.pt")
    return f"s3://{bucket}/{latest_key}"


_TRACKER = None


def tracker_artifact(local_path: str, artifact_path: str):
    """checkpoint 单独记录到 MLflow artifacts（避免把整个 Tracker 传进保存函数）。"""
    if _TRACKER is not None:
        _TRACKER.log_artifact(local_path, artifact_path=os.path.dirname(artifact_path))


# ---- 训练与验证 ----

def train_epoch(model, loader, optimizer, criterion, device):
    model.train()
    total_loss, total = 0.0, 0
    for xb, yb in loader:
        xb, yb = xb.to(device), yb.to(device)
        optimizer.zero_grad()
        out = model(xb)
        loss = criterion(out, yb)
        loss.backward()
        optimizer.step()
        total_loss += loss.item() * xb.size(0)
        total += xb.size(0)
    return total_loss / max(total, 1)


@torch.no_grad()
def evaluate(model, loader, criterion, device):
    model.eval()
    total_loss, total, correct = 0.0, 0, 0
    for xb, yb in loader:
        xb, yb = xb.to(device), yb.to(device)
        out = model(xb)
        loss = criterion(out, yb)
        total_loss += loss.item() * xb.size(0)
        correct += (out.argmax(dim=1) == yb).sum().item()
        total += xb.size(0)
    return total_loss / max(total, 1), correct / max(total, 1)


def main():
    global _TRACKER
    # 兼容 Task 容器 Args 模式：python /app/train.py prepare_dataset.py --endpoint ...
    # （数据准备阶段复用训练镜像，由流水线以 Task 形式调度）
    if len(sys.argv) >= 2 and sys.argv[1].endswith("prepare_dataset.py"):
        import prepare_dataset
        sys.argv = [sys.argv[0]] + sys.argv[2:]
        prepare_dataset.main()
        return

    parser = argparse.ArgumentParser()
    parser.add_argument("--config", default=os.environ.get("TRAIN_CONFIG", "/app/config.example.yaml"))
    args = parser.parse_args()
    cfg = load_config(args.config)

    rank, world_size, device = init_distributed(cfg)
    torch.manual_seed(cfg.get("seed", 42) + rank)
    np.random.seed(cfg.get("seed", 42) + rank)

    job_id = os.environ.get("TRAINING_JOB_ID", "local")
    store = ObjectStore()

    # 追踪：只有 rank 0 上报 MLflow
    tracker = Tracker(enabled=(rank == 0), cfg=cfg, job_id=job_id)
    _TRACKER = tracker

    run_id = tracker.run_id if rank == 0 else (
        os.environ.get("MLFLOW_RUN_ID") or "no-run")
    experiment_name = os.environ.get("MLFLOW_EXPERIMENT_NAME") or cfg["mlflow"].get("experiment", "ml-platform")
    store_prefix = os.environ.get(
        "CHECKPOINT_PREFIX",
        f"{experiment_name}/{run_id or job_id}".replace(" ", "_"),
    )

    try:
        # 1. 数据
        x_train, y_train, x_val, y_val = load_dataset(cfg, store)
        input_dim = x_train.shape[1]
        num_classes = int(cfg["dataset"].get("classes", 10))

        # 2. 模型 / 优化器 / 损失
        model = MLP(input_dim, num_classes, cfg.get("hidden", 128)).to(device)
        optimizer = torch.optim.Adam(model.parameters(), lr=cfg.get("lr", 0.001))
        criterion = nn.CrossEntropyLoss()
        ddp_model = DDP(model, device_ids=[device.index] if device.type == "cuda" else None) \
            if world_size > 1 else model

        train_indices = list(range(len(y_train)))
        if world_size > 1:
            train_sampler = DistributedSampler(train_indices, num_replicas=world_size, rank=rank, shuffle=True)
        else:
            train_sampler = None
        train_loader = DataLoader(
            TensorDataset(x_train, y_train),
            batch_size=cfg.get("batch_size", 64),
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
            except Exception:  # noqa: BLE001
                pass
            start_epoch = int(ckpt.get("epoch", 0)) + 1

        # 4. 记录参数
        tracker.log_params({
            "lr": cfg.get("lr"),
            "batch_size": cfg.get("batch_size"),
            "epochs": cfg.get("epochs"),
            "hidden": cfg.get("hidden"),
            "optimizer": "Adam",
            "device": str(device),
            "world_size": world_size,
            "resume": cfg["checkpoint"].get("resume", False),
            "start_epoch": start_epoch,
            "dataset": cfg["dataset"].get("name"),
            "training_job_id": job_id,
        })

        epochs = int(cfg.get("epochs", 3))
        interval = max(int(cfg["checkpoint"].get("interval", 1)), 1)
        last_metrics = {}
        last_ckpt_uri = os.environ.get("CHECKPOINT_S3_URI", "")

        # 5. 训练循环
        for epoch in range(start_epoch, epochs):
            t0 = time.time()
            if train_sampler is not None:
                train_sampler.set_epoch(epoch)
            train_loss = train_epoch(ddp_model, train_loader, optimizer, criterion, device)
            val_loss, val_acc = evaluate(model, val_loader, criterion, device)

            train_loss = all_reduce_mean(train_loss, world_size)
            val_loss = all_reduce_mean(val_loss, world_size)
            val_acc = all_reduce_mean(val_acc, world_size)
            epoch_sec = time.time() - t0

            last_metrics = {
                "train_loss": train_loss,
                "val_loss": val_loss,
                "val_accuracy": val_acc,
                "epoch_seconds": epoch_sec,
            }
            if rank == 0:
                print(f"[train] epoch {epoch + 1}/{epochs} train_loss={train_loss:.4f} "
                      f"val_loss={val_loss:.4f} val_acc={val_acc:.4f} ({epoch_sec:.2f}s)", flush=True)
                tracker.log_metrics(last_metrics, step=epoch)

            done = (epoch + 1 == epochs) or ((epoch + 1) % interval == 0)
            if done:
                uri = save_checkpoint(model, optimizer, epoch, last_metrics, cfg, store,
                                      store_prefix, rank, log_mlflow=True)
                if uri:
                    last_ckpt_uri = uri
                    print(f"[checkpoint] saved epoch {epoch + 1} → {uri}", flush=True)
            if world_size > 1:
                dist.barrier()

        # 6. 最终模型产物：MinIO models bucket + MLflow artifact + 可选模型注册
        if rank == 0:
            model_bucket = os.environ.get("MODEL_BUCKET", "models")
            model_name = cfg["model"].get("name") or cfg["dataset"].get("name", "model")
            model_local = os.path.join(tempfile.gettempdir(), "model.pt")
            torch.save({
                "state_dict": model.state_dict(),
                "input_dim": input_dim,
                "hidden": cfg.get("hidden", 128),
                "num_classes": num_classes,
                "metrics": last_metrics,
                "run_id": tracker.run_id,
            }, model_local)
            model_key = f"{model_name}/{tracker.run_id or job_id}/model.pt"
            store.upload(model_bucket, model_key, model_local)
            tracker.log_artifact(model_local, artifact_path="model_export")
            tracker.log_model(model, input_dim, cfg.get("hidden", 128), num_classes)
            tracker.log_metrics({"final_val_accuracy": last_metrics.get("val_accuracy", 0.0)})
            # 回填 checkpoint 地址到 Run 参数，平台对账循环据此更新 training_job.checkpoint_s3_uri
            if last_ckpt_uri:
                try:
                    mlflow.log_param("checkpoint_uri", last_ckpt_uri)
                except Exception:  # noqa: BLE001
                    pass
            tracker.finish("FINISHED")
            print(f"[train] finished job={job_id} run_id={tracker.run_id} checkpoint={last_ckpt_uri}", flush=True)
        if world_size > 1:
            dist.barrier()
            dist.destroy_process_group()
    except Exception as exc:  # noqa: BLE001
        if rank == 0:
            print(f"[train] failed: {exc}", flush=True)
            tracker.finish("FAILED")
        if world_size > 1:
            try:
                dist.destroy_process_group()
            except Exception:  # noqa: BLE001
                pass
        sys.exit(1)


if __name__ == "__main__":
    main()
