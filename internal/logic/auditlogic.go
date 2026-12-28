// 审计与健康检查业务逻辑：收敛 handler/middleware 对 Store 的直接访问。
package logic

import (
	"context"
	"errors"
	"time"

	"base/internal/store"
	"base/internal/svc"
)

// AuditLogic 封装读操作审计写入（中间件通过它记录，不直接触碰 Store）。
type AuditLogic struct {
	ctx context.Context
	st  store.AuditStore
}

// NewAuditLogic 构造 AuditLogic（svcCtx.Store 为 nil 时安全降级为空操作）。
func NewAuditLogic(ctx context.Context, svcCtx *svc.ServiceContext) *AuditLogic {
	l := &AuditLogic{ctx: ctx}
	if svcCtx != nil && svcCtx.Store != nil {
		l.st = svcCtx.Store
	}
	return l
}

// RecordRead 记录一次读操作审计；Store 不可用时返回 nil（审计不阻塞业务）。
func (l *AuditLogic) RecordRead(actor, resource, ip string) error {
	if l.st == nil {
		return nil
	}
	return l.st.CreateAuditLog(l.ctx, actor, "read", resource, "", nil, ip)
}

// healthPinger 就绪探针对 Store 的最小依赖（仅需 Ping）。
type healthPinger interface {
	Ping(ctx context.Context) error
}

// HealthLogic 封装就绪探针依赖检查。
type HealthLogic struct {
	ctx    context.Context
	pinger healthPinger
}

// NewHealthLogic 构造 HealthLogic。
func NewHealthLogic(ctx context.Context, svcCtx *svc.ServiceContext) *HealthLogic {
	l := &HealthLogic{ctx: ctx}
	if svcCtx != nil && svcCtx.Store != nil {
		if p, ok := svcCtx.Store.(healthPinger); ok {
			l.pinger = p
		}
	}
	return l
}

// CheckDatabase 检查数据库可达（单次查询超时 2s）。
func (l *HealthLogic) CheckDatabase() error {
	if l.pinger == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(l.ctx, 2*time.Second)
	defer cancel()
	if err := l.pinger.Ping(ctx); err != nil {
		return errors.New("database not ready")
	}
	return nil
}
