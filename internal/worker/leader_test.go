package worker

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"base/internal/config"
	"base/internal/store"
)

type fakeLeaderStore struct {
	store.Store
	mu         sync.Mutex
	acquires   int
	releases   int
	pings      int
	failPingCh chan error
}

func (f *fakeLeaderStore) AcquireLeader(_ context.Context, _ string) (*store.LeaderLease, bool, error) {
	f.mu.Lock()
	f.acquires++
	f.mu.Unlock()
	return &store.LeaderLease{
		Ping: func(ctx context.Context) error {
			f.mu.Lock()
			f.pings++
			f.mu.Unlock()
			select {
			case <-ctx.Done():
				return ctx.Err()
			case err := <-f.failPingCh:
				return err
			default:
				return nil
			}
		},
		Release: func() {
			f.mu.Lock()
			f.releases++
			f.mu.Unlock()
		},
	}, true, nil
}

func (f *fakeLeaderStore) snapshot() (acquires, releases, pings int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.acquires, f.releases, f.pings
}

func waitFor(t *testing.T, timeout time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("condition not met before timeout")
}

func TestWorkerLeaderLeaseLossTriggersReelection(t *testing.T) {
	oldInterval, oldTimeout, oldReacquire := leaderLeasePingInterval, leaderLeasePingTimeout, leaderReacquireDelay
	leaderLeasePingInterval = 15 * time.Millisecond
	leaderLeasePingTimeout = 50 * time.Millisecond
	leaderReacquireDelay = 10 * time.Millisecond
	t.Cleanup(func() {
		leaderLeasePingInterval = oldInterval
		leaderLeasePingTimeout = oldTimeout
		leaderReacquireDelay = oldReacquire
	})

	fs := &fakeLeaderStore{failPingCh: make(chan error, 1)}
	cfg := &config.Config{}
	cfg.Scheduler.TickInterval = 600000 // 测试期间不触发调度 tick
	ctx, cancel := context.WithCancel(context.Background())
	g := Start(ctx, Deps{Config: cfg, Store: fs})
	waitFor(t, time.Second, func() bool {
		a, _, _ := fs.snapshot()
		return a >= 1
	})
	waitFor(t, time.Second, func() bool {
		_, _, p := fs.snapshot()
		return p >= 1
	})

	fs.failPingCh <- errors.New("connection lost")
	waitFor(t, time.Second, func() bool {
		a, r, _ := fs.snapshot()
		return a >= 2 && r >= 1
	})
	cancel()
	if !g.WaitTimeout(2 * time.Second) {
		t.Fatal("worker group did not stop in time")
	}
}
