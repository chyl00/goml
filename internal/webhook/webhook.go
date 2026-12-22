// Package webhook 实现终态回调：任务到达终态时异步 POST 到用户 callbackUrl。
// 对标 Airflow Callbacks / Prefect state handlers：替代客户端轮询查询。
package webhook

import (
	"bytes"         // HTTP 请求体
	"encoding/json" // JSON 序列化
	"net/http"      // HTTP 客户端
	"time"          // 超时控制
)

// Send 异步发送终态回调：POST JSON 到 callbackUrl，best-effort（不阻塞主流程）
func Send(callbackURL string, taskID string, toPhase string, msg string) {
	go func() {
		payload := map[string]any{
			"taskId":    taskID,
			"phase":     toPhase,
			"message":   msg,
			"timestamp": time.Now().UTC().Format(time.RFC3339),
		}
		body, _ := json.Marshal(payload)
		client := &http.Client{Timeout: 10 * time.Second} // 10s 超时
		req, err := http.NewRequest(http.MethodPost, callbackURL, bytes.NewReader(body))
		if err != nil {
			return
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			return // best-effort：失败不重试（客户端应配合轮询兜底）
		}
		resp.Body.Close()
	}()
}
