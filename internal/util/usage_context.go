package util

import "context"

type usageOwnerCtxKey struct{}

// WithUsageOwner 将调用者归属人写入上下文，供网关/用量台账在无项目归属调用中记录 owner。
// owner 为空时原样返回 ctx。
func WithUsageOwner(ctx context.Context, owner string) context.Context {
	if owner == "" {
		return ctx
	}
	return context.WithValue(ctx, usageOwnerCtxKey{}, owner)
}

// UsageOwnerFromContext 读取由 WithUsageOwner 写入的归属人；未设置返回空字符串。
func UsageOwnerFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	if v, ok := ctx.Value(usageOwnerCtxKey{}).(string); ok {
		return v
	}
	return ""
}
