package store

import (
	"context"
	"sync"
	"time"
)

// LeaderLease 表示一次成功的选主租约：
//   - Release 主动释放会话级 advisory lock 并关闭专用连接（幂等）；
//   - Ping 探测持有锁的专用连接是否仍存活，供 worker 周期自检、发现断线后主动停止本副本循环并重新选主。
type LeaderLease struct {
	Release func()
	Ping    func(ctx context.Context) error
}

// LeaderElector 是后台 worker 多副本选主的可选能力契约。
// PG 实现使用会话级 advisory lock：持锁进程退出/连接断开由 PostgreSQL 自动释放，
// 副本无需外部 etcd/ZooKeeper 即可实现 active-standby。
type LeaderElector interface {
	// AcquireLeader 尝试获取名为 key 的会话级领导锁。
	// 返回 acquired=false 表示其他副本持锁；acquired=true 时 lease 非 nil。
	AcquireLeader(ctx context.Context, key string) (lease *LeaderLease, acquired bool, err error)
}

var _ LeaderElector = (*pgStore)(nil)

// AcquireLeader 通过独立数据库连接持有 pg_try_advisory_lock(hashtextextended(key, 0))。
// 注意：必须复用一个专用连接直到释放；不能走连接池每次换连接，否则会话锁会提前释放/误判。
func (s *pgStore) AcquireLeader(ctx context.Context, key string) (*LeaderLease, bool, error) {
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
	var releaseOnce sync.Once
	lease := &LeaderLease{
		Ping: func(pingCtx context.Context) error {
			if pingCtx == nil {
				pingCtx = context.Background()
			}
			return conn.PingContext(pingCtx)
		},
		Release: func() {
			releaseOnce.Do(func() {
				releaseCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
				defer cancel()
				_, _ = conn.ExecContext(releaseCtx, `SELECT pg_advisory_unlock(hashtextextended($1, 0))`, key)
				_ = conn.Close()
			})
		},
	}
	return lease, true, nil
}
