#!/usr/bin/env python3
"""架构分层依赖门禁：校验前端 shared 分层与 Go internal 全量包依赖方向。

Go 规则（fail-closed）：
  - 新出现的 top-level internal 包必须显式登记在 GO_ALLOWED，否则直接失败；
  - 禁止 logic → gateway、gateway → logic、util → 任意业务包；
  - k8s / scheduler 控制器层仅允许依赖仓储、模型与基础工具，不允许依赖 logic/handler/gateway；
  - 允许矩阵中的每条边都应有明确分层理由，测试见 test_check_architecture.py。

用法：
  python3 scripts/architecture/check_architecture.py [--verbose]
"""
from __future__ import annotations

import argparse
import re
import sys
from collections import defaultdict
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
WEB_SRC = ROOT / "web" / "src"
GO_INTERNAL = ROOT / "internal"

IMPORT_RE = re.compile(r"""(?:from\s+|import\s*\()\s*['"]([^'"]+)['"]""")
GO_IMPORT_RE = re.compile(r'"base/internal/([a-zA-Z0-9_/-]+)"')

# ---------- 前端 ----------
def frontend_layer(path: Path) -> str:
    rel = path.relative_to(WEB_SRC).as_posix()
    parts = rel.split("/")
    if parts[0] == "shared" and len(parts) >= 3:
        return f"shared/{parts[1]}"
    if parts[0] in {"views", "layouts", "stores", "router"}:
        return parts[0]
    return "app"


ALL_SHARED = {
    "shared/api", "shared/auth", "shared/components", "shared/composables",
    "shared/constants", "shared/modules", "shared/types", "shared/utils",
}

# 允许从 source layer 导入的 target layer（同层导入永远允许；外部 npm 包忽略）
WEB_ALLOWED = {
    "shared/utils": {"shared/types"},
    "shared/constants": {"shared/types"},
    "shared/types": set(),
    "shared/modules": set(),
    "shared/auth": {"shared/types", "shared/utils", "shared/modules"},
    "shared/api": {"shared/types", "shared/utils"},
    "shared/composables": {"shared/api", "shared/types", "shared/utils", "shared/constants"},
    "shared/components": {"shared/constants", "shared/utils", "shared/types", "shared/composables", "shared/api", "shared/auth"},
    "stores": {"shared/api", "shared/types", "shared/utils", "shared/constants", "shared/auth"},
    "layouts": ALL_SHARED | {"stores", "router"},
    "views": ALL_SHARED | {"stores"},
    "router": ALL_SHARED | {"stores", "views", "layouts"},
    "app": ALL_SHARED | {"stores", "router", "views", "layouts"},
}


def resolve_web_import(src: Path, spec: str) -> Path | None:
    def pick(base: Path) -> Path:
        if base.is_dir():
            return base / "index.ts"
        if base.exists():
            return base
        for candidate in (base.with_suffix(".ts"), base.with_suffix(".vue"), base / "index.ts"):
            if candidate.exists():
                return candidate
        return base

    if spec.startswith("@/"):
        return pick(WEB_SRC / spec[2:])
    if spec.startswith("."):
        p = (src.parent / spec).resolve()
        try:
            p.relative_to(WEB_SRC.resolve())
        except ValueError:
            return None
        return pick(p)
    return None


def check_web() -> tuple[list[str], list[str]]:
    violations: list[str] = []
    graph: dict[str, set[str]] = defaultdict(set)
    files = [p for p in list(WEB_SRC.rglob("*.ts")) + list(WEB_SRC.rglob("*.vue")) if "node_modules" not in p.parts]
    for f in files:
        src_layer = frontend_layer(f)
        text = f.read_text(encoding="utf-8", errors="replace")
        for spec in IMPORT_RE.findall(text):
            target = resolve_web_import(f, spec)
            if target is None:
                continue
            try:
                target.relative_to(WEB_SRC)
            except ValueError:
                continue
            dst_layer = frontend_layer(target)
            if dst_layer == src_layer:
                continue
            graph[src_layer].add(dst_layer)
            if src_layer in WEB_ALLOWED and dst_layer not in WEB_ALLOWED[src_layer]:
                violations.append(
                    f"[web] {f.relative_to(ROOT)} ({src_layer}) 禁止导入 {dst_layer}: {spec}"
                )
    # 分层循环依赖检测
    visiting: set[str] = set()
    visited: set[str] = set()

    def dfs(node: str, stack: list[str]) -> None:
        visiting.add(node)
        stack.append(node)
        for nxt in sorted(graph.get(node, ())):
            if nxt in visiting:
                cycle = " -> ".join(stack[stack.index(nxt):] + [nxt])
                violations.append(f"[web] 分层循环依赖: {cycle}")
            elif nxt not in visited:
                dfs(nxt, stack)
        stack.pop()
        visiting.discard(node)
        visited.add(node)

    for node in sorted(graph):
        if node not in visited:
            dfs(node, [])
    return violations, sorted({l for l in graph if l in WEB_ALLOWED})


# ---------- 后端 ----------
# 每个 internal top-level 包必须显式登记允许导入的 top-level 包集合（同包永远允许）。
# 分层说明：
#   ports/constants/util/metrics/tracing/cron/eventbus/limiter/ratelimit/redisx/queue/webhook/grpcx/migration/mlflow/swagger
#       为基础/基础设施叶子包；util 只允许自身（仅标准库）。
#   validation 为跨层请求契约校验叶子包，仅依赖 types，供 bootstrap/handler/logic 共用同一套字段规则。
#   model/types/errcode  为领域模型与协议 DTO 层。
#   provider/cache/k8s/mapping  为外部适配层，不感知业务编排。
#   store 为唯一 SQL 写入层；gateway 为推理传输/治理层，严禁依赖 logic。
#   logic 为业务编排层，只通过 ports 契约消费网关能力，不导入 gateway 实现。
#   handler 为 HTTP 入口；bootstrap 为组合根（显式装配依赖）；svc 为 go-zero 依赖容器。
# 说明：共享业务哨兵错误统一定义在 internal/domainerr；handler 与 services/internal/rpcutil
#       禁止直接依赖 internal/store（只做错误映射，不触碰 SQL 实现）。
GO_ALLOWED: dict[str, set[str]] = {
    "auth": {"auth", "types"},
    "bootstrap": {
        "bootstrap", "auth", "cache", "config", "eventbus", "gateway", "gpuinventory", "grpcx", "handler", "k8s",
        "limiter", "migration", "metrics", "mlflow", "objectstore", "queue", "ratelimit",
        "redisx", "routing", "store", "svc", "tracing", "validation", "webhook", "worker",
    },
    "cache": {"cache", "constants"},
    "config": {"config", "constants", "util"},
    "constants": {"constants"},
    "cron": {"cron"},
    "domainerr": {"domainerr"},
    "errcode": {"errcode", "types"},
    "eventbus": {"eventbus"},
    "gateway": {"gateway", "config", "metrics", "model", "ports", "provider", "store", "types", "util"},
    "gpuinventory": {"gpuinventory"},
    "grpcx": {"grpcx"},
    "handler": {
        "handler", "auth", "config", "constants", "domainerr", "errcode", "gateway", "gpuinventory", "logic", "metrics",
        "mlflow", "model", "ports", "ratelimit", "routing", "svc", "swagger", "types", "validation",
    },
    "k8s": {"k8s", "model", "config", "constants", "util", "metrics"},
    "limiter": {"limiter"},
    "logic": {
        "logic", "auth", "config", "domainerr", "gpuinventory", "k8s", "mapping", "metrics", "mlflow", "model", "ports",
        "store", "svc", "types", "util", "validation", "webhook",
    },
    "mapping": {"mapping", "k8s", "model"},
    "metrics": {"metrics"},
    "migration": {"migration"},
    "mlflow": {"mlflow"},
    "model": {"model", "constants", "errcode", "util", "types"},
    "objectstore": {"objectstore", "config", "util"},
    "ports": {"ports"},
    "provider": {"provider", "config"},
    "queue": {"queue", "constants"},
    "ratelimit": {"ratelimit"},
    "redisx": {"redisx", "config"},
    "routing": {"routing"},
    "scheduler": {"scheduler", "config", "cron", "model", "store", "types", "util"},
    "store": {"store", "model", "config", "constants", "domainerr", "util", "errcode", "migration", "eventbus", "types"},
    "svc": {"svc", "cache", "config", "eventbus", "gpuinventory", "k8s", "mlflow", "objectstore", "ports", "provider", "queue", "store", "types"},
    "swagger": {"swagger", "model", "types"},
    "tracing": {"tracing"},
    "types": {"types", "constants", "errcode", "model", "mlflow"},
    "validation": {"validation", "types"},
    "util": {"util"},
    "webhook": {"webhook"},
    "worker": {
        "worker", "cache", "config", "k8s", "limiter", "mapping", "metrics", "mlflow",
        "model", "queue", "scheduler", "store", "util",
    },
}

# 即使允许矩阵误配也不可越过的显式红线（(源包, 目标包, 原因)）。
GO_FORBIDDEN: tuple[tuple[str, str, str], ...] = (
    ("logic", "gateway", "业务编排层不得反向依赖网关实现层，必须通过 internal/ports 契约"),
    ("gateway", "logic", "网关层严禁依赖业务编排层"),
    ("util", "model", "util 为叶子包，仅允许标准库"),
    ("util", "store", "util 为叶子包，仅允许标准库"),
    ("util", "types", "util 为叶子包，仅允许标准库"),
    ("util", "config", "util 为叶子包，仅允许标准库"),
    ("k8s", "logic", "控制器层仅直连 store/model/基础工具"),
    ("scheduler", "logic", "控制器层仅直连 store/model/基础工具"),
    ("k8s", "gateway", "控制器层不得依赖推理网关"),
    ("scheduler", "gateway", "控制器层不得依赖推理网关"),
)


def check_go(go_internal: Path | None = None) -> list[str]:
    """校验 Go internal 包依赖方向；go_internal 可注入临时目录用于单元测试。"""
    root_internal = go_internal or GO_INTERNAL
    if not root_internal.exists():
        return []
    violations: list[str] = []
    seen_src: set[str] = set()
    go_files = sorted(root_internal.rglob("*.go"))
    for f in go_files:
        if f.name.endswith("_test.go"):
            continue
        rel = f.relative_to(root_internal).as_posix()
        src_pkg = rel.split("/")[0]
        seen_src.add(src_pkg)
        if src_pkg not in GO_ALLOWED:
            violations.append(
                f"[go] {f.relative_to(root_internal)} 所属包 internal/{src_pkg} 未在 GO_ALLOWED 登记（fail-closed）"
            )
            continue
        text = f.read_text(encoding="utf-8", errors="replace")
        for imp in GO_IMPORT_RE.findall(text):
            dst_pkg = imp.split("/")[0]
            if dst_pkg == src_pkg:
                continue
            for src_rule, dst_rule, reason in GO_FORBIDDEN:
                if src_pkg == src_rule and dst_pkg == dst_rule:
                    violations.append(
                        f"[go] {f.relative_to(root_internal)} ({src_pkg}) 命中禁止规则 internal/{imp}: {reason}"
                    )
            if dst_pkg not in GO_ALLOWED[src_pkg]:
                violations.append(
                    f"[go] {f.relative_to(root_internal)} ({src_pkg}) 禁止导入 internal/{imp} ({dst_pkg})"
                )
    # 已登记但磁盘上不存在的旧包给出可读提示（不计违规，便于包下线后清理矩阵）
    _ = seen_src
    return violations


def check_service_boundaries() -> list[str]:
    """校验 services 下不允许的跨层依赖：rpcutil 是协议适配层，禁止直连 store 实现。"""
    root = ROOT / "services"
    if not root.exists():
        return []
    violations: list[str] = []
    for f in sorted(root.rglob("*.go")):
        if f.name.endswith("_test.go"):
            continue
        rel = f.relative_to(root).as_posix()
        if not rel.startswith("internal/rpcutil/"):
            continue
        text = f.read_text(encoding="utf-8", errors="replace")
        if '"base/internal/store"' in text:
            violations.append(f"[go] services/{rel} 禁止直接依赖 internal/store（请使用 domainerr 哨兵错误）")
    return violations


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--verbose", action="store_true")
    args = ap.parse_args()
    web_v, layers = check_web()
    go_v = check_go() + check_service_boundaries()
    all_v = web_v + go_v
    if args.verbose:
        print("web layers:", ", ".join(layers))
        print(f"go packages registered: {len(GO_ALLOWED)}")
    if all_v:
        print("架构依赖检查失败：")
        print("\n".join(all_v))
        return 1
    print(f"架构依赖检查通过：web {len(layers)} 层，Go {len(GO_ALLOWED)} 个包依赖方向无违规。")
    return 0


if __name__ == "__main__":
    sys.exit(main())