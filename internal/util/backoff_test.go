package util

import (
	"testing"
	"time"
)

// Backoff 表驱动：2^attempt 秒（attempt 从 1 起）。统一 scheduler/main 的退避计算。
func TestBackoff(t *testing.T) {
	cases := []struct {
		attempt int
		want    time.Duration
	}{
		{1, 2 * time.Second},
		{2, 4 * time.Second},
		{3, 8 * time.Second},
		{4, 16 * time.Second},
		{0, time.Second}, // 边界：attempt=0 → 2^0 = 1s（非正数语义由调用方保证）
	}
	for _, c := range cases {
		if got := Backoff(c.attempt); got != c.want {
			t.Errorf("Backoff(%d) = %v, want %v", c.attempt, got, c.want)
		}
	}
}
