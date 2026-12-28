package eventbus

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

// TestPublishSubscribe 回归：状态变更事件发布到 compute:events:{taskID} 频道，
// 订阅者能收到完整 payload（对标 EventBridge 的实时状态通知）。
func TestPublishSubscribe(t *testing.T) {
	mr := miniredis.RunT(t)
	cli := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	pub := New(cli)
	ctx := context.Background()

	sub := cli.Subscribe(ctx, "compute:events:task-1")
	defer sub.Close()
	if _, err := sub.ReceiveTimeout(ctx, 2000000000); err != nil { // 等待订阅就绪
		t.Fatalf("subscribe ready: %v", err)
	}

	pub.Publish(ctx, "task-1", "Pending", "Running", "dispatch")
	msg, err := sub.ReceiveTimeout(ctx, 2000000000)
	if err != nil {
		t.Fatalf("receive: %v", err)
	}
	imsg, ok := msg.(*redis.Message)
	if !ok {
		t.Fatalf("message type = %T, want *redis.Message", msg)
	}
	var evt Event
	if err := json.Unmarshal([]byte(imsg.Payload), &evt); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if evt.TaskID != "task-1" || evt.FromPhase != "Pending" || evt.ToPhase != "Running" || evt.Reason != "dispatch" {
		t.Fatalf("unexpected event: %+v", evt)
	}
}

// TestNilClientDegrade 回归：nil 客户端静默跳过（best-effort，不阻断状态转移）。
func TestNilClientDegrade(t *testing.T) {
	pub := New(nil)
	pub.Publish(context.Background(), "t", "a", "b", "r") // 不得 panic
}
