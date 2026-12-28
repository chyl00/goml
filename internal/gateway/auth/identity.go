// Package auth 推理网关的调用方身份与 API Key 基础操作。
// 契约实现已下沉到叶子包 internal/ports，本包保留类型别名与兼容函数，避免既有调用方改动。
package auth

import (
	"net/http"

	"base/internal/ports"
)

// Identity 推理调用方身份（类型别名：定义位于 internal/ports）。
type Identity = ports.Identity

// HashAPIKey 计算 API Key 哈希。
func HashAPIKey(key string) string { return ports.HashAPIKey(key) }

// GenerateAPIKey 生成平台推理 API Key：sk-mi-<48位hex>，返回明文/前缀/哈希。
func GenerateAPIKey() (plaintext, prefix, hash string, err error) {
	return ports.GenerateAPIKey()
}

// ExtractAPIKey 从请求头提取 API Key（X-API-Key 优先，其次 Authorization: Bearer）。
func ExtractAPIKey(r *http.Request) string { return ports.ExtractAPIKey(r) }
