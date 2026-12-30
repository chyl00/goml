#!/usr/bin/env python3
"""ML 平台宿主机 GPU 采集器。

每 5 秒通过 nvidia-smi 读取本机全部 GPU 的显存/利用率/温度/功耗/占用进程，
POST 到 compute-task 服务的 /internal/gpu-report（Bearer INTERNAL_RPC_TOKEN）。
只依赖 Python 3 标准库，适合以 systemd 用户/系统服务常驻运行。
"""

from __future__ import annotations

import argparse
import csv
import json
import os
import re
import socket
import subprocess
import sys
import time
import urllib.error
import urllib.request
from typing import Any

GPU_QUERY_FIELDS = (
    "index,uuid,name,memory.total,memory.used,memory.free,"
    "utilization.gpu,utilization.memory,temperature.gpu,power.draw,power.limit,driver_version"
)
APP_QUERY_FIELDS = "gpu_uuid,pid,process_name,used_memory"


def log(msg: str) -> None:
    print(f"[gpu-agent] {time.strftime('%Y-%m-%d %H:%M:%S')} {msg}", flush=True)


def read_env_file(path: str) -> dict[str, str]:
    values: dict[str, str] = {}
    if not path or not os.path.exists(path):
        return values
    with open(path, "r", encoding="utf-8") as fh:
        for raw in fh:
            line = raw.strip()
            if not line or line.startswith("#") or "=" not in line:
                continue
            if line.startswith("export "):
                line = line[len("export "):].strip()
            key, val = line.split("=", 1)
            key = key.strip()
            val = val.strip()
            if len(val) >= 2 and val[0] == val[-1] and val[0] in ('"', "'"):
                val = val[1:-1]
            values[key] = val
    return values


def to_int(value: str, default: int = 0) -> int:
    text = (value or "").strip()
    if not text or text.startswith("[") or text.upper() == "N/A":
        return default
    try:
        return int(float(text))
    except ValueError:
        return default


def to_float(value: str, default: float = 0.0) -> float:
    text = (value or "").strip()
    if not text or text.startswith("[") or text.upper() == "N/A":
        return default
    try:
        return float(text)
    except ValueError:
        return default


def run_command(cmd: list[str], timeout: float = 4.0) -> str:
    proc = subprocess.run(
        cmd,
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        text=True,
        timeout=timeout,
        check=False,
    )
    if proc.returncode != 0:
        raise RuntimeError(
            f"{' '.join(cmd)} exit={proc.returncode}: {(proc.stderr or proc.stdout).strip()[:400]}"
        )
    return proc.stdout


def parse_csv_line(line: str) -> list[str]:
    return [cell.strip() for cell in next(csv.reader([line], skipinitialspace=True))]


def detect_cuda_version() -> str:
    try:
        out = run_command(["nvidia-smi"], timeout=4.0)
    except Exception:
        return ""
    match = re.search(r"CUDA Version:\s*([0-9.]+)", out)
    return match.group(1) if match else ""


def detect_address() -> str:
    try:
        out = run_command(["hostname", "-I"], timeout=2.0)
    except Exception:
        return ""
    ips = [ip for ip in out.split() if ip and not ip.startswith("127.")]
    preferred = [ip for ip in ips if not ip.startswith("100.")]
    pool = preferred or ips
    return pool[0] if pool else ""


def query_gpus() -> list[dict[str, Any]]:
    out = run_command(
        ["nvidia-smi", f"--query-gpu={GPU_QUERY_FIELDS}", "--format=csv,noheader,nounits"]
    )
    gpus: list[dict[str, Any]] = []
    for raw in out.splitlines():
        line = raw.strip()
        if not line:
            continue
        cells = parse_csv_line(line)
        if len(cells) < 12:
            continue
        gpus.append(
            {
                "index": to_int(cells[0], len(gpus)),
                "uuid": cells[1],
                "model": cells[2],
                "memoryTotalMb": to_int(cells[3]),
                "memoryUsedMb": to_int(cells[4]),
                "memoryFreeMb": to_int(cells[5]),
                "gpuUtilPercent": to_int(cells[6]),
                "memoryUtilPercent": to_int(cells[7]),
                "temperatureC": to_int(cells[8]),
                "powerDrawW": round(to_float(cells[9]), 2),
                "powerLimitW": round(to_float(cells[10]), 2),
                "driverVersion": cells[11],
            }
        )
    return gpus


def query_processes() -> dict[str, list[dict[str, Any]]]:
    try:
        out = run_command(
            ["nvidia-smi", f"--query-compute-apps={APP_QUERY_FIELDS}", "--format=csv,noheader,nounits"]
        )
    except Exception:
        return {}
    by_uuid: dict[str, list[dict[str, Any]]] = {}
    for raw in out.splitlines():
        line = raw.strip()
        if not line:
            continue
        cells = parse_csv_line(line)
        if len(cells) < 4:
            continue
        uuid, pid, name, used = cells[0], to_int(cells[1]), cells[2], to_int(cells[3])
        if not uuid or pid <= 0:
            continue
        by_uuid.setdefault(uuid, []).append(
            {"pid": pid, "name": name, "memoryMb": used}
        )
    for procs in by_uuid.values():
        procs.sort(key=lambda p: p["memoryMb"], reverse=True)
    return by_uuid


def build_report(args: argparse.Namespace, cuda_version: str) -> dict[str, Any]:
    gpus = query_gpus()
    processes = query_processes()
    driver = ""
    for gpu in gpus:
        driver = gpu.pop("driverVersion", "") or driver
        uuid = gpu.get("uuid", "")
        procs = processes.get(uuid)
        if procs:
            gpu["processes"] = procs
    return {
        "nodeId": args.node_id,
        "nodeName": args.node_name or socket.gethostname(),
        "address": args.address,
        "driverVersion": driver,
        "cudaVersion": cuda_version,
        "gpus": gpus,
    }


def post_report(url: str, token: str, report: dict[str, Any], timeout: float) -> None:
    payload = json.dumps(report, ensure_ascii=False).encode("utf-8")
    req = urllib.request.Request(
        url,
        data=payload,
        method="POST",
        headers={
            "Content-Type": "application/json",
            "Authorization": f"Bearer {token}",
        },
    )
    with urllib.request.urlopen(req, timeout=timeout) as resp:
        body = resp.read().decode("utf-8", errors="replace")
        if resp.status < 200 or resp.status >= 300:
            raise RuntimeError(f"HTTP {resp.status}: {body[:300]}")


def parse_args() -> argparse.Namespace:
    parser = argparse.ArgumentParser(description="ML platform host GPU agent")
    parser.add_argument("--api-url", default="http://127.0.0.1:8082/internal/gpu-report")
    parser.add_argument("--env-file", default="/home/cyl/goproject/deployments/.env")
    parser.add_argument("--token", default="")
    parser.add_argument("--node-id", default=socket.gethostname().lower())
    parser.add_argument("--node-name", default="")
    parser.add_argument("--address", default="")
    parser.add_argument("--interval", type=float, default=5.0)
    parser.add_argument("--timeout", type=float, default=3.0)
    parser.add_argument("--once", action="store_true", help="只采集并上报一次后退出")
    return parser.parse_args()


def main() -> int:
    args = parse_args()
    env_values = read_env_file(args.env_file)
    token = (args.token or os.environ.get("INTERNAL_RPC_TOKEN", "") or env_values.get("INTERNAL_RPC_TOKEN", "")).strip()
    if not token:
        log(f"INTERNAL_RPC_TOKEN is empty (env file: {args.env_file})")
        return 2
    if not args.node_id.strip():
        log("node-id is empty")
        return 2
    args.node_id = args.node_id.strip()
    args.node_name = (args.node_name or socket.gethostname()).strip()
    args.address = (args.address or detect_address()).strip()
    args.interval = max(1.0, float(args.interval))

    cuda_version = detect_cuda_version()
    log(
        f"starting node={args.node_id} name={args.node_name} address={args.address or '-'} "
        f"cuda={cuda_version or '-'} api={args.api_url} interval={args.interval}s"
    )
    last_success_log = 0.0
    while True:
        try:
            report = build_report(args, cuda_version)
            post_report(args.api_url, token, report, args.timeout)
            now = time.time()
            if args.once or now - last_success_log >= 60.0:
                occupied = sum(
                    1
                    for gpu in report["gpus"]
                    if gpu["memoryUsedMb"] >= 512 or gpu["gpuUtilPercent"] >= 5
                )
                log(
                    f"reported node={args.node_id} gpus={len(report['gpus'])} "
                    f"occupied={occupied} free={len(report['gpus']) - occupied}"
                )
                last_success_log = now
            if args.once:
                return 0
        except urllib.error.HTTPError as exc:
            body = ""
            try:
                body = exc.read().decode("utf-8", errors="replace")[:300]
            except Exception:
                pass
            log(f"report HTTP {exc.code} failed: {body or exc.reason}")
            if args.once:
                return 1
        except Exception as exc:  # noqa: BLE001 - 采集失败不应让常驻进程退出
            log(f"report failed: {exc}")
            if args.once:
                return 1
        time.sleep(args.interval)


if __name__ == "__main__":
    sys.exit(main())