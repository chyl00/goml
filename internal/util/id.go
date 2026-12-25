package util

import (
	"fmt"
	"math/rand"
	"time"
)

// NewRequestID 生成请求/任务级唯一 ID（UnixNano 时间戳 + 4 位随机后缀）。
// 统一替换散落在 gateway/logic/test 的 fmt.Sprintf("...%d...", time.Now().UnixNano()) 片段。
func NewRequestID(prefix string) string {
	return fmt.Sprintf("%s-%d-%04d", prefix, time.Now().UnixNano(), rand.Intn(10000))
}
