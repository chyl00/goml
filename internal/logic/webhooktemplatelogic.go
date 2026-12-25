package logic

import (
	"fmt"
	"strings"
	"time"

	"base/internal/model"
	"base/internal/types"
)

// presetWebhookTemplates 预置 Webhook 模板（与 store 中已保存的模板合并返回）
var presetWebhookTemplates = []model.WebhookTemplate{
	{
		ID: "preset-task-failed", Name: "任务失败通知", EventType: "task.failed",
		URLTemplate: "https://hooks.example.com/task-failed",
		PayloadTemplate: map[string]any{
			"event":   "task.failed",
			"taskId":  "{{taskId}}",
			"phase":   "{{phase}}",
			"message": "{{message}}",
		},
		CreatedAt: time.Now(),
	},
	{
		ID: "preset-inference-error", Name: "推理错误告警", EventType: "inference.error",
		URLTemplate: "https://hooks.example.com/inference-error",
		PayloadTemplate: map[string]any{
			"event":    "inference.error",
			"model":    "{{model}}",
			"provider": "{{provider}}",
			"status":   "{{status}}",
		},
		CreatedAt: time.Now(),
	},
	{
		ID: "preset-training-complete", Name: "训练完成通知", EventType: "training.completed",
		URLTemplate: "https://hooks.example.com/training-complete",
		PayloadTemplate: map[string]any{
			"event":        "training.completed",
			"jobId":        "{{jobId}}",
			"modelName":    "{{modelName}}",
			"modelVersion": "{{modelVersion}}",
		},
		CreatedAt: time.Now(),
	},
}

// ListWebhookTemplates 返回预置模板 + 已保存的自定义模板
func (l *InferenceLogic) ListWebhookTemplates() ([]*types.WebhookTemplateResp, error) {
	items := make([]*types.WebhookTemplateResp, 0, len(presetWebhookTemplates))
	for i := range presetWebhookTemplates {
		items = append(items, webhookTemplateToResp(&presetWebhookTemplates[i]))
	}
	if l.svcCtx.Store != nil {
		saved, err := l.svcCtx.Store.ListWebhookTemplates(l.ctx)
		if err == nil {
			for _, t := range saved {
				items = append(items, webhookTemplateToResp(t))
			}
		}
	}
	return items, nil
}

// CreateWebhookTemplate 保存自定义 Webhook 模板
func (l *InferenceLogic) CreateWebhookTemplate(req types.WebhookTemplateReq) (*types.WebhookTemplateResp, error) {
	if strings.TrimSpace(req.Name) == "" {
		return nil, fmt.Errorf("%w: name is required", ErrInvalidArgument)
	}
	if strings.TrimSpace(req.EventType) == "" {
		return nil, fmt.Errorf("%w: eventType is required", ErrInvalidArgument)
	}
	if strings.TrimSpace(req.URLTemplate) == "" {
		return nil, fmt.Errorf("%w: urlTemplate is required", ErrInvalidArgument)
	}
	t := &model.WebhookTemplate{
		ID: "wh-" + newGovernanceID("tpl"), Name: req.Name, EventType: req.EventType,
		URLTemplate: req.URLTemplate, PayloadTemplate: req.PayloadTemplate,
	}
	if err := l.svcCtx.Store.SaveWebhookTemplate(l.ctx, t); err != nil {
		return nil, err
	}
	return webhookTemplateToResp(t), nil
}

func webhookTemplateToResp(t *model.WebhookTemplate) *types.WebhookTemplateResp {
	return &types.WebhookTemplateResp{
		ID: t.ID, Name: t.Name, EventType: t.EventType, URLTemplate: t.URLTemplate,
		PayloadTemplate: t.PayloadTemplate, CreatedAt: t.CreatedAt,
	}
}
