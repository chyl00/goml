// Package cron 实现标准 5 字段 cron 表达式匹配（分 时 日 月 周）。
// 轻量自实现，避免引入外部依赖（对标 robfig/cron 的核心匹配逻辑）。
// 支持：*，具体值，逗号列表（1,5,10），范围（1-5），步进（*/5, 1-10/2）。
package cron

import (
	"fmt"     // 错误信息
	"strconv" // 字符串转整数
	"strings" // Split / Trim
	"time"    // 时间匹配
)

// Match 解析并匹配 cron 表达式（标准 5 字段：分 时 日 月 周）。
// 返回 true 表示该时刻应触发。
func Match(expr string, t time.Time) (bool, error) {
	fields := strings.Fields(strings.TrimSpace(expr))
	if len(fields) != 5 {
		return false, fmt.Errorf("cron: expected 5 fields, got %d: %q", len(fields), expr)
	}
	// 依次匹配：分 时 日 月 周
	// 注意：周字段在 Go time 中 0=Sunday, 1=Monday, ..., 6=Saturday
	// 标准 cron 中 0=Sunday, 1=Monday, ..., 6=Saturday（Sunday 也可用 7）
	weekday := int(t.Weekday()) // Sunday=0
	weekMatch := matchField(fields[4], weekday, 0, 6)
	if !weekMatch && weekday == 0 {
		// 标准 cron 周日既可写 0 也可写 7：内部统一按 7 匹配，0 写法单独兜底
		weekMatch = matchField(fields[4], 7, 0, 7) || matchField(fields[4], 0, 0, 0)
	}
	matches := []bool{
		matchField(fields[0], t.Minute(), 0, 59),     // 分
		matchField(fields[1], t.Hour(), 0, 23),       // 时
		matchField(fields[2], t.Day(), 1, 31),        // 日
		matchField(fields[3], int(t.Month()), 1, 12), // 月
		weekMatch, // 周（0 或 7 = Sunday）
	}
	for _, m := range matches {
		if !m {
			return false, nil
		}
	}
	return true, nil
}

// matchField 匹配单个 cron 字段（支持 *，具体值，逗号列表，范围，步进）
func matchField(field string, value int, min, max int) bool {
	// * 或 ? 表示任意值
	if field == "*" || field == "?" {
		return true
	}
	for _, part := range strings.Split(field, ",") {
		if matchPart(part, value, min, max) {
			return true
		}
	}
	return false
}

// matchPart 匹配单个子字段（具体值 / 范围 / 步进）
func matchPart(part string, value int, min, max int) bool {
	// 步进：*/5 或 1-10/2
	if slashIdx := strings.Index(part, "/"); slashIdx >= 0 {
		base := part[:slashIdx]
		stepStr := part[slashIdx+1:]
		step, err := strconv.Atoi(stepStr)
		if err != nil || step <= 0 {
			return false
		}
		var rangeMin, rangeMax int
		if base == "*" || base == "?" {
			rangeMin, rangeMax = min, max
		} else if dashIdx := strings.Index(base, "-"); dashIdx >= 0 {
			rangeMin, _ = strconv.Atoi(base[:dashIdx])
			rangeMax, _ = strconv.Atoi(base[dashIdx+1:])
		} else {
			rangeMin, _ = strconv.Atoi(base)
			rangeMax = rangeMin
		}
		if value < rangeMin || value > rangeMax {
			return false
		}
		return (value-rangeMin)%step == 0 && value >= rangeMin
	}
	// 范围：1-5
	if dashIdx := strings.Index(part, "-"); dashIdx >= 0 {
		lo, _ := strconv.Atoi(part[:dashIdx])
		hi, _ := strconv.Atoi(part[dashIdx+1:])
		return value >= lo && value <= hi
	}
	// 具体值
	v, err := strconv.Atoi(part)
	if err != nil {
		return false
	}
	return value == v
}
