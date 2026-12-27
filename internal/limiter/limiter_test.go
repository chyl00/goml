package limiter

import (
	"testing"
)

// TestKeyFor 验证并发分组 key 前缀隔离（各分组互不干扰）。
func TestKeyFor(t *testing.T) {
	if got, want := keyFor("gpu"), "compute:concurrency:gpu"; got != want {
		t.Errorf("keyFor(gpu) = %q, want %q", got, want)
	}
	if got, want := keyFor("cpu"), "compute:concurrency:cpu"; got != want {
		t.Errorf("keyFor(cpu) = %q, want %q", got, want)
	}
	// 不同分组必须产生不同 key
	if keyFor("gpu") == keyFor("cpu") {
		t.Error("不同分组 key 相同，并发隔离失效")
	}
}
