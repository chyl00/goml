#!/usr/bin/env bash
# 网关压测脚本：用 hey 打 mock provider，采集 TTFT P99 / QPS / 错误率
# 前置：服务已启动（go run ./services/server），mock provider 已配置
# 用法：./tests/benchmark_gateway.sh [duration_seconds] [concurrency]
set -euo pipefail

DURATION="${1:-30}"
CONCURRENCY="${2:-50}"
BASE_URL="${BASE_URL:-http://localhost:8080}"
API_KEY="${API_KEY:-sk-mi-benchmark}"
MODEL="${MODEL:-mock-model}"

echo "=== 网关压测 ==="
echo "目标: $BASE_URL/v1/chat/completions"
echo "时长: ${DURATION}s | 并发: $CONCURRENCY | 模型: $MODEL"
echo ""

# 1. 预热（消除冷启动）
echo "--- 预热 5s ---"
hey -z 5s -c 5 -m POST \
  -H "Content-Type: application/json" \
  -H "Authorization: Bearer $API_KEY" \
  -d "{\"model\":\"$MODEL\",\"messages\":[{\"role\":\"user\",\"content\":\"hello\"}],\"max_tokens\":16}" \
  "$BASE_URL/v1/chat/completions" > /dev/null 2>&1 || true

# 2. 正式压测
echo "--- 正式压测 ${DURATION}s ---"
hey -z "${DURATION}s" -c "$CONCURRENCY" -m POST \
  -H "Content-Type: application/json" \
  -H "Authorization: Bearer $API_KEY" \
  -d "{\"model\":\"$MODEL\",\"messages\":[{\"role\":\"user\",\"content\":\"hello\"}],\"max_tokens\":16}" \
  "$BASE_URL/v1/chat/completions" 2>&1 | tee /tmp/hey_output.txt

echo ""
echo "=== 压测结果摘要 ==="
# hey 输出最后一行是汇总
tail -1 /tmp/hey_output.txt | awk '{
  printf "  QPS:        %.0f\n", $2
  printf "  总请求:     %s\n", $1
  printf "  失败数:     %s\n", $5
  printf "  P99延迟:    %sms\n", $8
}'

echo ""
echo "=== Prometheus 指标（TTFT P99）==="
curl -s "$BASE_URL/metrics" 2>/dev/null | grep -E 'llm_inference_ttft_seconds_(p99|p50|p95|count)' || echo "  (需服务运行中)"

echo ""
echo "=== 成本台账验证 ==="
# 查询 inference_usage 表（需要 PG 连接）
echo "  请手动验证: SELECT count(*), sum(input_tokens), sum(output_tokens), sum(cost) FROM inference_usage WHERE created_at > now() - interval '${DURATION} seconds';"

echo ""
echo "压测完成。截图 hey 输出 + Prometheus 指标可填入简历。"
