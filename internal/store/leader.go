package store

import (
	"context"
	"time"
)

// LeaderElector 是后台 worker 多副本选主的可选能力契约。
// PG 实现使用会话级 advisory lock：持锁进程退出/连接断开由 PostgreSQL 自动释放，
// 副本无需外部 etcd/ZooKeeper 即可实现 active-standby。
type LeaderElector interface {
	// AcquireLeader 尝试获取名为 key 的会话级领导锁。
	// 返回 acquired=false 表示其他副本持锁；release 在 acquired=true 时非 nil，用于主动释放。
	AcquireLeader(ctx context.Context, key string) (release func(), acquired bool, err error)
}

var _ LeaderElector = (*pgStore)(nil)

// AcquireLeader 通过独立数据库连接持有 pg_try_advisory_lock(hashtextextended(key, 0))。
// 注意：必须复用一个专用连接直到释放；不能走连接池每次换连接，否则会话锁会提前释放/误判。
func (s *pgStore) AcquireLeader(ctx context.Context, key string) (func(), bool, error) {
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return nil, false, err
	}
	var acquired bool
	if err := conn.QueryRowContext(ctx, `SELECT pg_try_advisory_lock(hashtextextended($1, 0))`, key).Scan(&acquired); err != nil {
		_ = conn.Close()
		return nil, false, err
	}
	if !acquired {
		_ = conn.Close()
		return nil, false, nil
	}
	release := func() {
		releaseCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_, _ = conn.ExecContext(releaseCtx, `SELECT pg_advisory_unlock(hashtextextended($1, 0))`, key)
		_ = conn.Close()
	}
	return release, true, nil
}
