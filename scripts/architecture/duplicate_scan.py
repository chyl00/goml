#!/usr/bin/env python3
"""架构复用审计：扫描重复代码块与高频重复模式。

用法：
  python3 scripts/architecture/duplicate_scan.py --area all --min-lines 6
  python3 scripts/architecture/duplicate_scan.py --area web --json
"""
from __future__ import annotations

import argparse
import difflib
import json
import re
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
SKIP_DIRS = {"node_modules", ".git", "dist", "vendor", "bin", "build"}
TRIVIAL_LINES = {"{", "}", "},", ");", "})", "else {", "return", "break", "continue"}

PATTERNS = {
    "web": [
        ("状态色映射定义 (phaseColor/statusColor)", r"(?:const|let)\s+(?:phaseColor|statusColor)\b"),
        ("独立 modalOpen 状态", r"const\s+modalOpen\s*=\s*ref\(false\)"),
        ("重复 openModal/重置表单", r"function\s+openModal\s*\("),
        ("Object.assign 表单重置", r"Object\.assign\(form\s*,"),
        ("模板刷新按钮 @click=\"reload\"", r'@click="reload"'),
        ("scoped .toolbar 样式", r"\.toolbar\s*\{[^}]*margin-bottom"),
        ("重复错误消息 fallback", r"instanceof ApiError\s*\?\s*e\.message"),
        ("a-modal 弹窗", r"<a-modal\b"),
        ("a-table row-key=\"id\"", r'row-key="id"'),
    ],
    "go": [
        ("错误码写出 errcode.WriteError", r"errcode\.WriteError\("),
        ("WriteLogicError 调用", r"WriteLogicError\("),
        ("decodeJSONBody 调用", r"decodeJSONBody\("),
        ("NormalizeListLimit 调用", r"NormalizeListLimit\("),
        ("inference CRD spec 转换", r"(?:inferenceCRDSpec|\.crdSpec)\("),
    ],
}

EXTENSIONS = {
    "web": {".ts", ".vue"},
    "go": {".go"},
}


def iter_files(area: str) -> list[Path]:
    if area == "web":
        base = ROOT / "web" / "src"
    elif area == "go":
        base = ROOT / "internal"
    else:
        raise ValueError(area)
    files: list[Path] = []
    for ext in EXTENSIONS[area]:
        for p in base.rglob(f"*{ext}"):
            if any(part in SKIP_DIRS for part in p.parts):
                continue
            if p.name.endswith((".test.ts", ".spec.ts", "_test.go")):
                continue
            files.append(p)
    return sorted(files)


def normalize_lines(path: Path) -> list[tuple[int, str]]:
    out: list[tuple[int, str]] = []
    for no, raw in enumerate(path.read_text(encoding="utf-8", errors="replace").splitlines(), 1):
        s = raw.strip()
        if not s or s.startswith(("//", "/*", "*", "<!--")):
            continue
        s = re.sub(r"\s+", " ", s)
        if s in TRIVIAL_LINES:
            continue
        out.append((no, s))
    return out


def find_duplicates(area: str, min_lines: int, max_results: int = 30) -> list[dict]:
    files = iter_files(area)
    data = {f: normalize_lines(f) for f in files}
    results: list[dict] = []
    for i, f1 in enumerate(files):
        l1 = [x[1] for x in data[f1]]
        if len(l1) < min_lines:
            continue
        for f2 in files[i + 1:]:
            l2 = [x[1] for x in data[f2]]
            if len(l2) < min_lines:
                continue
            # 快速预筛：至少存在一组 len>=min_lines 的公共行
            sm = difflib.SequenceMatcher(None, l1, l2, autojunk=False)
            for block in sm.get_matching_blocks():
                size = block.size
                if size < min_lines:
                    continue
                start1, start2 = block.a, block.b
                # 过滤只有重复帧/括号等低信息块
                uniq = len(set(l1[start1:start1 + size]))
                if uniq < min(4, min_lines):
                    continue
                results.append({
                    "area": area,
                    "size": size,
                    "fileA": str(f1.relative_to(ROOT)),
                    "lineA": data[f1][start1][0],
                    "fileB": str(f2.relative_to(ROOT)),
                    "lineB": data[f2][start2][0],
                    "preview": l1[start1:start1 + min(size, 3)],
                })
    results.sort(key=lambda r: (-r["size"], r["fileA"], r["lineA"]))
    # 同一文件对合并相邻结果
    merged: list[dict] = []
    for r in results:
        if merged and r["fileA"] == merged[-1]["fileA"] and r["fileB"] == merged[-1]["fileB"]:
            prev = merged[-1]
            if r["lineA"] <= prev["lineA"] + prev["size"] + 1:
                if r["size"] > prev["size"]:
                    merged[-1] = r
                continue
        merged.append(r)
    return merged[:max_results]


def pattern_counts(area: str) -> list[dict]:
    files = iter_files(area)
    out: list[dict] = []
    for name, pattern in PATTERNS[area]:
        rx = re.compile(pattern)
        total = 0
        by_file: dict[str, int] = {}
        for f in files:
            text = f.read_text(encoding="utf-8", errors="replace")
            n = len(rx.findall(text))
            if n:
                total += n
                by_file[str(f.relative_to(ROOT))] = n
        out.append({"name": name, "total": total, "files": by_file})
    return out


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--area", choices=["web", "go", "all"], default="all")
    ap.add_argument("--min-lines", type=int, default=6)
    ap.add_argument("--max-results", type=int, default=25)
    ap.add_argument("--json", action="store_true")
    ap.add_argument("--output")
    ap.add_argument("--fail-above", type=int, default=None, help="重复块总数超过该阈值时返回非零退出码（CI 门禁）")
    args = ap.parse_args()

    areas = ["web", "go"] if args.area == "all" else [args.area]
    report = {
        "areas": {
            a: {
                "files": len(iter_files(a)),
                "duplicates": find_duplicates(a, args.min_lines, args.max_results),
                "patterns": pattern_counts(a),
            }
            for a in areas
        }
    }
    if args.json:
        text = json.dumps(report, ensure_ascii=False, indent=2)
    else:
        lines = ["# 重复代码扫描报告", ""]
        for a, r in report["areas"].items():
            lines.append(f"## {a}（{r['files']} 个源文件）")
            lines.append("")
            lines.append("### 重复代码块")
            if not r["duplicates"]:
                lines.append("- 未发现 >= 阈值的重复块")
            for d in r["duplicates"]:
                lines.append(
                    f"- {d['size']} 行: `{d['fileA']}:{d['lineA']}` ↔ `{d['fileB']}:{d['lineB']}`"
                )
            lines.append("")
            lines.append("### 高频模式计数")
            for p in r["patterns"]:
                top = ", ".join(f"{k.split('/')[-1]}={v}" for k, v in sorted(p["files"].items(), key=lambda kv: -kv[1])[:10])
                lines.append(f"- {p['name']}: **{p['total']}** 处（{top}）")
            lines.append("")
        text = "\n".join(lines)
    if args.output:
        Path(args.output).write_text(text, encoding="utf-8")
    else:
        print(text)
    if args.fail_above is not None:
        blocks = sum(len(r["duplicates"]) for r in report["areas"].values())
        if blocks > args.fail_above:
            print(f"重复代码门禁失败：min-lines={args.min_lines} 命中 {blocks} 个块，阈值 {args.fail_above}", file=sys.stderr)
            return 1
    return 0


if __name__ == "__main__":
    raise SystemExit(main())