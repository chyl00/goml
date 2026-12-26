#!/usr/bin/env bash
# API 集成测试：对运行中的服务实例做端到端验证
# 用法：API_BASE=http://10.105.2.60:8088 ./tests/integration/test_api.sh
set -uo pipefail

API_BASE="${API_BASE:-http://localhost:8088}"
PASS=0; FAIL=0

check() {
  local label="$1" expected="$2" actual="$3"
  if [ "$actual" = "$expected" ]; then
    echo "  PASS  $label ($actual)"
    ((PASS++))
  else
    echo "  FAIL  $label (expected=$expected actual=$actual)"
    ((FAIL++))
  fi
}

echo "=== API Integration Tests against $API_BASE ==="

# 1. 健康检查
code=$(curl -s -o /dev/null -w "%{http_code}" "$API_BASE/healthz")
check "GET /healthz" "200" "$code"

# 2. 前端加载
code=$(curl -s -o /dev/null -w "%{http_code}" "$API_BASE/web/")
check "GET /web/" "200" "$code"

# 3. 未认证访问受保护接口
code=$(curl -s -o /dev/null -w "%{http_code}" "$API_BASE/api/v1/stats")
check "GET /api/v1/stats (no auth)" "401" "$code"

# 4. 登录
TOKEN=$(curl -s -X POST "$API_BASE/api/v1/auth/login" \
  -H "Content-Type: application/json" \
  -d '{"username":"bob","password":"bob12345"}' | python3 -c "import sys,json;print(json.load(sys.stdin)['data']['token'])" 2>/dev/null || true)
if [ -n "$TOKEN" ]; then
  echo "  PASS  POST /auth/login (token obtained)"
  ((PASS++))
else
  echo "  FAIL  POST /auth/login (no token)"
  ((FAIL++))
fi

# 5. 认证后访问
if [ -n "$TOKEN" ]; then
  code=$(curl -s -o /dev/null -w "%{http_code}" -H "Authorization: Bearer $TOKEN" "$API_BASE/api/v1/stats")
  check "GET /api/v1/stats (auth)" "200" "$code"

  code=$(curl -s -o /dev/null -w "%{http_code}" -H "Authorization: Bearer $TOKEN" "$API_BASE/api/v1/auth/me")
  check "GET /api/v1/auth/me" "200" "$code"
fi

# 6. 指标端点
code=$(curl -s -o /dev/null -w "%{http_code}" "$API_BASE/metrics")
check "GET /metrics" "200" "$code"

echo "=== Results: $PASS passed, $FAIL failed ==="
[ "$FAIL" -eq 0 ]
