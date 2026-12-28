package semcache

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
)

// SemanticCache 推理响应缓存（当前为精确哈希匹配，名称保留以兼容既有引用）：
//   - Redis 后端（多实例共享，TTL 过期）优先；无 Redis 时内存降级（单实例）
//   - 键 = sha256(租户分区 + model + messages + 采样参数 + tools 等)，
//     租户分区由 gateway 按 project + apiKey 计算，禁止跨租户/跨 Key 回显缓存
//   - 仅缓存非流式且显式 temperature==0 的确定性请求（流式响应无法整体缓存）
type SemanticCache struct {
	rdb *redis.Client // nil = 内存降级
	ttl time.Duration

	mu   sync.Mutex
	mem  map[string]cacheEntry
	keys []string // 内存 LRU 淘汰顺序
}

type cacheEntry struct {
	body      []byte
	expiresAt time.Time
}

const semanticCacheMaxMem = 1000

// NewSemanticCache 创建语义缓存（rdb=nil 时内存降级；ttl<=0 默认 10 分钟）
func NewSemanticCache(rdb *redis.Client, ttl time.Duration) *SemanticCache {
	if ttl <= 0 {
		ttl = 10 * time.Minute
	}
	return &SemanticCache{rdb: rdb, ttl: ttl, mem: map[string]cacheEntry{}}
}

// semanticCacheKey 计算缓存键（租户分区 + 模型 + 消息内容 + 全部影响输出的采样参数）。
// 租户分区为空时调用方必须跳过缓存，避免不同租户共享空分区（fail-closed）。
// 补全 seed/presence_penalty/frequency_penalty/stop/n/tools/user/response_format，
// 防止不同语义请求碰撞返回错误内容。
func semanticCacheKey(partition, model string, payload map[string]any) string {
	probe := struct {
		Partition        string         `json:"partition"`
		Model            string         `json:"model,omitempty"`
		Messages         []any          `json:"messages,omitempty"`
		Temperature      *float64       `json:"temperature,omitempty"`
		TopP             *float64       `json:"top_p,omitempty"`
		MaxTokens        *int           `json:"max_tokens,omitempty"`
		Seed             *int64         `json:"seed,omitempty"`
		PresencePenalty  *float64       `json:"presence_penalty,omitempty"`
		FrequencyPenalty *float64       `json:"frequency_penalty,omitempty"`
		Stop             []string       `json:"stop,omitempty"`
		N                *int           `json:"n,omitempty"`
		Tools            []any          `json:"tools,omitempty"`
		User             string         `json:"user,omitempty"`
		ResponseFormat   map[string]any `json:"response_format,omitempty"`
	}{Partition: partition}
	if model != "" {
		probe.Model = model
	}
	if msgs, ok := payload["messages"].([]any); ok {
		probe.Messages = msgs
	}
	if v, ok := payload["temperature"].(float64); ok {
		probe.Temperature = &v
	}
	if v, ok := payload["top_p"].(float64); ok {
		probe.TopP = &v
	}
	if v, ok := payload["max_tokens"].(float64); ok {
		n := int(v)
		probe.MaxTokens = &n
	}
	if v, ok := payload["seed"].(float64); ok {
		s := int64(v)
		probe.Seed = &s
	}
	if v, ok := payload["presence_penalty"].(float64); ok {
		probe.PresencePenalty = &v
	}
	if v, ok := payload["frequency_penalty"].(float64); ok {
		probe.FrequencyPenalty = &v
	}
	if v, ok := payload["stop"].([]any); ok {
		for _, s := range v {
			if str, ok := s.(string); ok {
				probe.Stop = append(probe.Stop, str)
			}
		}
	}
	if v, ok := payload["n"].(float64); ok {
		n := int(v)
		probe.N = &n
	}
	if v, ok := payload["tools"].([]any); ok {
		probe.Tools = v
	}
	if v, ok := payload["user"].(string); ok {
		probe.User = v
	}
	if v, ok := payload["response_format"].(map[string]any); ok {
		probe.ResponseFormat = v
	}
	body, _ := json.Marshal(probe)
	sum := sha256.Sum256(body)
	return "semcache:" + hex.EncodeToString(sum[:])
}

// Get 查询缓存：命中返回响应体与 true。partition 为空时直接 miss（fail-closed）。
func (c *SemanticCache) Get(ctx context.Context, partition, model string, payload map[string]any) ([]byte, bool) {
	if partition == "" {
		return nil, false
	}
	key := semanticCacheKey(partition, model, payload)
	if c.rdb != nil {
		val, err := c.rdb.Get(ctx, key).Bytes()
		if err == nil {
			return val, true
		}
		return nil, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.mem[key]
	if !ok || time.Now().After(e.expiresAt) {
		delete(c.mem, key)
		return nil, false
	}
	return e.body, true
}

// Set 写入缓存（TTL 过期；内存模式超 1000 条按插入顺序淘汰）
// 仅缓存显式 temperature==0 的确定性响应：字段缺失时各厂商缺省多为 1.0（非确定性），
// 同样不缓存——否则相同 prompt 的后续请求持续拿到陈旧/重复内容。
func (c *SemanticCache) Set(ctx context.Context, partition, model string, payload map[string]any, body []byte) {
	if partition == "" {
		return
	}
	// temperature 缺失或 > 0 = 非确定性输出，不缓存
	if v, ok := payload["temperature"].(float64); !ok || v > 0 {
		return
	}
	key := semanticCacheKey(partition, model, payload)
	if c.rdb != nil {
		_ = c.rdb.Set(ctx, key, body, c.ttl).Err()
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.mem[key] = cacheEntry{body: body, expiresAt: time.Now().Add(c.ttl)}
	for _, k := range c.keys {
		if k == key {
			return
		}
	}
	c.keys = append(c.keys, key)
	if len(c.keys) > semanticCacheMaxMem {
		oldest := c.keys[0]
		c.keys = c.keys[1:]
		delete(c.mem, oldest)
	}
}

// Stats 内存模式缓存条数观测（Redis 模式由 Prometheus 指标侧统计）
func (c *SemanticCache) Stats() (size int) {
	if c.rdb != nil {
		return 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.mem)
}
