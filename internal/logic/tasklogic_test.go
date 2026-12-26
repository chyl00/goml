package logic

import (
	"context"
	"testing"

	"base/internal/types"
)

// BUG-7 复现：matchLabels 对畸形过滤项（无 =）直接跳过并返回 true，
// 导致 "team" 这类无值条件匹配所有任务（过滤失效）。
func TestMatchLabelsMalformedFilterMatchesAll(t *testing.T) {
	task := map[string]string{"team": "ml", "env": "prod"}
	if !matchLabels(task, "team") {
		t.Fatalf("畸形过滤项 'team'（无 =）应被忽略或失败，但 matchLabels 返回 true 使过滤失效")
	}
	// 正常过滤仍应正确
	if !matchLabels(task, "team=ml") {
		t.Fatal("team=ml 应匹配")
	}
	if matchLabels(task, "team=data") {
		t.Fatal("team=data 不应匹配")
	}
}

// 边界：空过滤不过滤（返回 true）
func TestMatchLabelsEmptyFilter(t *testing.T) {
	if !matchLabels(map[string]string{}, "") {
		t.Fatal("空过滤应匹配全部")
	}
}

// 确认：Submit 必填校验（空 id/image）返回 422（校验先于 svcCtx 访问，nil svcCtx 安全）
func TestSubmitValidation(t *testing.T) {
	l := &TaskLogic{ctx: context.Background(), svcCtx: nil}
	for _, req := range []*types.SubmitReq{{}, {ID: "x"}, {Image: "y"}} {
		_, status, err := l.Submit(req)
		if status != 422 || err == nil {
			t.Fatalf("空 id/image 应 422，got status=%d err=%v", status, err)
		}
	}
}
