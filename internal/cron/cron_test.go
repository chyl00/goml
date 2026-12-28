package cron

import (
	"testing"
	"time"
)

// TestMatchWildcard 回归：* * * * * 每分钟触发；非法表达式报错。
func TestMatchWildcard(t *testing.T) {
	t1 := time.Date(2026, 12, 28, 12, 30, 0, 0, time.UTC) // 周一
	if ok, err := Match("* * * * *", t1); err != nil || !ok {
		t.Fatalf("wildcard should match: ok=%v err=%v", ok, err)
	}
	if _, err := Match("* * * *", t1); err == nil {
		t.Fatal("4-field expression should error")
	}
	if _, err := Match("* * * * * *", t1); err == nil {
		t.Fatal("6-field expression should error")
	}
}

// TestMatchSpecificAndList 回归：具体值、逗号列表与范围匹配。
func TestMatchSpecificAndList(t *testing.T) {
	t1 := time.Date(2026, 12, 28, 12, 30, 0, 0, time.UTC) // Monday
	cases := []struct {
		expr string
		want bool
	}{
		{"30 12 * * *", true},    // 具体分/时
		{"31 12 * * *", false},   // 分钟不匹配
		{"30,45 12 * * *", true}, // 逗号列表
		{"0-59 12 * * *", true},  // 范围
		{"30 12 28 12 *", true},  // 日/月精确
		{"30 12 29 12 *", false}, // 日不匹配
		{"30 12 * * 1", true},    // 周=周一
		{"30 12 * * 0", false},   // 周=周日不匹配（当天是周一）
		{"30 12 * * 7", false},   // 周日写 7 也不匹配周一
	}
	for _, c := range cases {
		if ok, err := Match(c.expr, t1); err != nil {
			t.Fatalf("Match(%q): %v", c.expr, err)
		} else if ok != c.want {
			t.Fatalf("Match(%q) = %v, want %v", c.expr, ok, c.want)
		}
	}
}

// TestMatchStep 回归：步进表达式 */5 与 1-10/2。
func TestMatchStep(t *testing.T) {
	at := func(min int) time.Time {
		return time.Date(2026, 12, 28, 12, min, 0, 0, time.UTC)
	}
	if ok, _ := Match("*/5 * * * *", at(5)); !ok {
		t.Fatal("*/5 should match minute 5")
	}
	if ok, _ := Match("*/5 * * * *", at(6)); ok {
		t.Fatal("*/5 should not match minute 6")
	}
	if ok, _ := Match("1-10/2 * * * *", at(3)); !ok {
		t.Fatal("1-10/2 should match minute 3")
	}
	if ok, _ := Match("1-10/2 * * * *", at(4)); ok {
		t.Fatal("1-10/2 should not match minute 4")
	}
	if ok, _ := Match("*/0 * * * *", at(0)); ok {
		t.Fatal("step 0 should never match")
	}
}

// TestMatchSundayAlias 回归：周日既可写 0 也可写 7。
func TestMatchSundayAlias(t *testing.T) {
	sun := time.Date(2026, 12, 27, 9, 0, 0, 0, time.UTC) // Sunday
	for _, expr := range []string{"0 9 * * 0", "0 9 * * 7"} {
		if ok, err := Match(expr, sun); err != nil || !ok {
			t.Fatalf("Sunday expr %q should match: ok=%v err=%v", expr, ok, err)
		}
	}
	if ok, _ := Match("0 9 * * 1", sun); ok {
		t.Fatal("Monday expr should not match Sunday")
	}
}
