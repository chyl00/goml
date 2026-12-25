// 负载测试基线：模拟多租户推理网关 + 任务提交的典型负载模式
// 用法：k6 run deployments/loadtest/loadtest.js
// 前置：平台已启动，configs/config.yml 中 providers[].type=mock（或真实 provider）
import http from 'k6/http';
import { check, sleep } from 'k6';
import { Counter, Trend } from 'k6/metrics';

// 自定义指标
const cacheHits = new Counter('cache_hits');
const cacheMisses = new Counter('cache_misses');
const latency = new Trend('gateway_latency_ms');

export const options = {
  stages: [
    { duration: '30s', target: 20 },   // 30s 内升到 20 VU
    { duration: '1m', target: 20 },    // 维持 20 VU 1 分钟
    { duration: '30s', target: 0 },    // 30s 内降到 0
  ],
  thresholds: {
    http_req_duration: ['p(99)<500'],  // P99 延迟 < 500ms
    http_req_failed: ['rate<0.01'],    // 错误率 < 1%
  },
};

const BASE = __ENV.BASE_URL || 'http://localhost:8080';

// 登录获取 JWT（dev 模式可跳过）
function login() {
  const res = http.post(`${BASE}/api/v1/auth/login`, JSON.stringify({
    username: 'admin', password: 'admin',
  }), { headers: { 'Content-Type': 'application/json' } });
  if (res.status === 200) {
    return JSON.parse(res.body).data.token;
  }
  return '';
}

// 推理网关压测（OpenAI 兼容）
export default function (data) {
  const token = data.token || login();

  // 50% 推理请求（语义缓存命中场景：相同 messages）
  if (Math.random() < 0.5) {
    const model = Math.random() < 0.5 ? 'qwen-plus' : 'qwen-turbo';
    const res = http.post(`${BASE}/v1/chat/completions`, JSON.stringify({
      model,
      messages: [{ role: 'user', content: 'hello' }],
      stream: false,
    }), {
      headers: { 'Content-Type': 'application/json', Authorization: `Bearer ${token}` },
    });
    latency.add(res.timings.duration);
    if (res.headers['X-Cache'] === 'HIT') cacheHits.add(1);
    else cacheMisses.add(1);
    check(res, {
      'status 200': (r) => r.status === 200,
      'has request id': (r) => r.headers['X-Request-Id'] !== undefined,
    });
  } else {
    // 50% 任务提交（幂等提交 + 查询）
    const taskId = `loadtest-${__VU}-${__ITER}`;
    const res = http.post(`${BASE}/api/v1/tasks`, JSON.stringify({
      id: taskId, image: 'busybox', command: ['echo', 'loadtest'],
    }), {
      headers: { 'Content-Type': 'application/json', Authorization: `Bearer ${token}` },
    });
    check(res, {
      'task submitted': (r) => r.status === 201 || r.status === 200,
    });
    // 查询任务状态
    http.get(`${BASE}/api/v1/tasks/${taskId}`, {
      headers: { Authorization: `Bearer ${token}` },
    });
  }
  sleep(0.1);
}
