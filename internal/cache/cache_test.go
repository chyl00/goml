package cache

import (
	"strings"
	"testing"
)

// TestKeyForNamespaced 验证终态缓存 key 含资源类型段，防跨资源 id 碰撞。
// 回归背景：旧 key 仅 `compute:done:<id>`，训练任务 id "t-1" 与任务 id "t-1"
// 共用同一 key，MarkDone 互相污染。补全 kind 段后 key 形如 compute:done:task:<id>。
func TestKeyForNamespaced(t *testing.T) {
	cases := []struct{ kind, id, want string }{
		{"task", "abc", "compute:done:task:abc"},
		{"training", "t-1", "compute:done:training:t-1"},
		{"inference", "svc-9", "compute:done:inference:svc-9"},
	}
	for _, c := range cases {
		got := keyFor(c.kind, c.id)
		if got != c.want {
			t.Errorf("keyFor(%q,%q) = %q, want %q", c.kind, c.id, got, c.want)
		}
		// 不同 kind 相同 id 必须产生不同 key（防碰撞）
		if c.kind == "task" {
			other := keyFor("training", c.id)
			if got == other {
				t.Errorf("kind 段未生效：task 与 training 的 key 相同 (%s)", got)
			}
		}
	}

	// kind 段必须出现在 key 中（补全校验）
	if !strings.Contains(keyFor("task", "x"), ":task:") {
		t.Error("key 缺少资源类型段")
	}
}
