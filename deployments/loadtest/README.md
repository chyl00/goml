# 负载测试

## k6 压测脚本

```bash
# 安装 k6
brew install k6  # macOS
# 或 Docker
docker run --rm -i grafana/k6 run - < deployments/loadtest/loadtest.js

# 运行（默认 localhost:8080；生产统一入口为 BFF :8088）
k6 run deployments/loadtest/loadtest.js

# 自定义目标（本地 all-in-one / 生产 BFF）
BASE_URL=http://127.0.0.1:8080 k6 run deployments/loadtest/loadtest.js
BASE_URL=http://100.74.90.37:8088 k6 run deployments/loadtest/loadtest.js
```

## 压测场景

- 50% 推理网关请求（OpenAI 兼容，语义缓存命中/未命中统计）
- 50% 任务提交 + 查询（幂等提交验证）
- 阶梯式负载：30s 升至 20 VU → 维持 1 分钟 → 30s 降回
- 阈值：P99 < 500ms，错误率 < 1%

## 输出指标

- `http_req_duration`：请求延迟分布
- `http_req_failed`：错误率
- `cache_hits` / `cache_misses`：语义缓存命中率
- `gateway_latency_ms`：网关延迟趋势

## 基线参考

| 指标 | 基线（mock provider） | 目标 |
|------|---------------------|------|
| P99 延迟 | < 100ms | < 500ms |
| 错误率 | 0% | < 1% |
| 缓存命中率 | > 60%（相同 messages） | > 40% |
| 吞吐 | ~500 req/s（20 VU） | > 200 req/s |
