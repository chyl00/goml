"""Airflow DAG 示例（阶段 B4 学习用）：数据准备 → 训练 → 评估 → 注册。

说明：
- 平台默认提供内置轻量 Pipeline（POST /api/v1/pipelines），无需外部 Airflow 即可跑通全链路；
- 本 DAG 展示如何用 Airflow 编排同一套平台能力：
  1) KubernetesPodOperator 在 K8s 上运行数据准备容器；
  2) PythonOperator 调用平台 REST API 提交训练任务并轮询；
  3) 评估指标（val_accuracy）门槛校验；
  4) 调用平台 API 注册 MLflow 模型版本。
- 依赖：apache-airflow>=2.7、apache-airflow-providers-cncf-kubernetes；平台 API 地址通过
  环境变量 PLATFORM_URL 注入（例如 http://host.docker.internal:8080）。
- 仅作概念对照，不纳入默认 docker-compose（避免额外内存开销）。
"""

from __future__ import annotations

import json
import os
import time
import urllib.request
from datetime import datetime, timedelta

from airflow import DAG
from airflow.operators.python import PythonOperator
from airflow.providers.cncf.kubernetes.operators.pod import KubernetesPodOperator

PLATFORM_URL = os.environ.get("PLATFORM_URL", "http://host.docker.internal:8080")
MINIO_POD_ENDPOINT = os.environ.get("MINIO_POD_ENDPOINT", "http://172.19.0.100:9000")
TRAIN_IMAGE = os.environ.get("TRAIN_IMAGE", "mini-ml-trainer:latest")
TRAIN_JOB_ID = os.environ.get("TRAIN_JOB_ID", "airflow-train-001")
MODEL_NAME = os.environ.get("MODEL_NAME", "synthetic-digits-clf")
EXPERIMENT_NAME = os.environ.get("EXPERIMENT_NAME", "ml-platform")
MIN_ACCURACY = float(os.environ.get("MIN_ACCURACY", "0.8"))

TRAIN_CONFIG = (
    "seed: 42\n"
    "epochs: 2\n"
    "batch_size: 64\n"
    "lr: 0.01\n"
    "hidden: 64\n"
    "dataset:\n"
    "  name: synthetic-digits\n"
    "  source: minio\n"
    "  bucket: datasets\n"
    "  key: synthetic-digits.npz\n"
    "checkpoint:\n"
    "  interval: 1\n"
    "mlflow:\n"
    f"  experiment: {EXPERIMENT_NAME}\n"
)


def _request(method: str, path: str, body: dict | None = None) -> dict:
    data = json.dumps(body).encode() if body is not None else None
    req = urllib.request.Request(
        PLATFORM_URL + path,
        data=data,
        method=method,
        headers={"Content-Type": "application/json"},
    )
    with urllib.request.urlopen(req, timeout=30) as resp:
        payload = json.loads(resp.read().decode())
    if payload.get("code", 0) != 0:
        raise RuntimeError(f"platform error: {payload}")
    return payload["data"]


def submit_training(**_):
    """幂等提交训练任务（平台会创建 MLflow Run 并注入训练 Pod）。"""
    job = _request("POST", "/api/v1/training-jobs", {
        "id": TRAIN_JOB_ID,
        "name": "airflow-training",
        "workers": 1,
        "experimentName": EXPERIMENT_NAME,
        "modelName": "",  # 注册交给本 DAG 最后一步（评估通过后再注册）
        "submitter": "airflow",
        "config": TRAIN_CONFIG,
    })
    return {"id": job["id"], "runId": job.get("mlflowRunId", "")}


def wait_training(ti, **_):
    """轮询训练任务直到终态，失败抛错触发 Airflow 重试。"""
    deadline = time.time() + 1800
    while time.time() < deadline:
        job = _request("GET", f"/api/v1/training-jobs/{TRAIN_JOB_ID}")
        phase = job.get("phase")
        if phase == "Succeeded":
            return {"runId": job.get("mlflowRunId", ""), "checkpoint": job.get("checkpointS3Uri", "")}
        if phase in ("Failed", "TimedOut", "Cancelled"):
            raise RuntimeError(f"training job {TRAIN_JOB_ID} ended with {phase}: {job.get('message')}")
        time.sleep(5)
    raise TimeoutError(f"training job {TRAIN_JOB_ID} did not finish in time")


def evaluate_run(ti, **_):
    """读取 MLflow Run 的 val_accuracy 做评估门槛校验。"""
    run_id = ti.xcom_pull(task_ids="submit_training")["runId"]
    run = _request("GET", f"/api/v1/runs/{run_id}")
    score = float(run["run"].get("metrics", {}).get("val_accuracy", 0.0))
    if score < MIN_ACCURACY:
        raise RuntimeError(f"eval gate failed: val_accuracy={score:.4f} < {MIN_ACCURACY}")
    return {"runId": run_id, "val_accuracy": score}


def register_model(ti, **_):
    """评估通过后从 Run 产物注册模型版本。"""
    info = ti.xcom_pull(task_ids="evaluate_run")
    version = _request("POST", "/api/v1/models/register", {
        "name": MODEL_NAME,
        "runId": info["runId"],
        "source": f"runs:/{info['runId']}/model",
        "description": f"airflow pipeline val_accuracy={info['val_accuracy']:.4f}",
    })
    return {"model": MODEL_NAME, "version": version.get("version")}


with DAG(
    dag_id="mini_ml_platform_training_pipeline",
    description="数据准备 → 训练 → 评估 → 注册（调用 Mini ML Platform）",
    start_date=datetime(2025, 1, 1),
    schedule=None,
    catchup=False,
    default_args={"retries": 2, "retry_delay": timedelta(minutes=1)},
    tags=["ml-platform", "stage-b"],
) as dag:
    data_prepare = KubernetesPodOperator(
        task_id="data_prepare",
        name="data-prepare",
        namespace="default",
        image=TRAIN_IMAGE,
        image_pull_policy="IfNotPresent",
        cmds=["python", "/app/prepare_dataset.py"],
        arguments=["--endpoint", MINIO_POD_ENDPOINT, "--require-upload"],
        get_logs=True,
        is_delete_operator_pod=True,
    )

    submit_training_task = PythonOperator(
        task_id="submit_training",
        python_callable=submit_training,
    )

    wait_training_task = PythonOperator(
        task_id="wait_training",
        python_callable=wait_training,
    )

    evaluate_task = PythonOperator(
        task_id="evaluate_run",
        python_callable=evaluate_run,
    )

    register_task = PythonOperator(
        task_id="register_model",
        python_callable=register_model,
    )

    data_prepare >> submit_training_task >> wait_training_task >> evaluate_task >> register_task
