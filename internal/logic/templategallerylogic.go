package logic

import (
	"strings"

	"base/internal/types"
)

// TemplateGallery 返回预置模板画廊（echo/MNIST/DDP/qwen/批量推理/数据预处理）
func (l *InferenceLogic) TemplateGallery(category string) (*types.TemplateGalleryResp, error) {
	all := []types.TemplateGalleryItem{
		{
			Name: "echo", Category: "llm",
			Description: "最小可运行推理示例：回显输入文本，验证网关路由与计费链路。",
			ExampleSpec: map[string]any{
				"id": "echo-001", "modelName": "echo", "engine": "mock", "replicas": 1,
			},
		},
		{
			Name: "MNIST", Category: "vision",
			Description: "手写数字识别训练示例：数据加载 → 训练 → 评估 → 注册模型。",
			ExampleSpec: map[string]any{
				"id": "mnist-001", "image": "mini-ml-trainer:latest", "workers": 1,
				"gpuPerWorker": 0, "experimentName": "vision", "modelName": "mnist",
			},
		},
		{
			Name: "DDP", Category: "training",
			Description: "分布式数据并行训练：多 worker 协同训练大模型。",
			ExampleSpec: map[string]any{
				"id": "ddp-001", "image": "mini-ml-trainer:latest", "workers": 4,
				"gpuPerWorker": 2, "experimentName": "llm", "modelName": "llm-ddp",
			},
		},
		{
			Name: "qwen", Category: "llm",
			Description: "Qwen 系列大模型推理部署：vLLM 引擎 + OpenAI 兼容网关。",
			ExampleSpec: map[string]any{
				"id": "qwen-001", "modelName": "qwen", "modelVersion": "v1",
				"engine": "vllm", "replicas": 2, "gpuPerReplica": 1,
			},
		},
		{
			Name: "批量推理", Category: "batch",
			Description: "批量推理示例：POST /v1/chat/completions/batch 提交批量任务。",
			ExampleSpec: map[string]any{
				"batch": true, "items": []types.PlaygroundReq{{Model: "qwen", Messages: []any{map[string]any{"role": "user", "content": "hello"}}}},
			},
		},
		{
			Name: "数据预处理", Category: "data",
			Description: "数据预处理流水线：清洗 → 特征工程 → 训练数据落盘。",
			ExampleSpec: map[string]any{
				"id": "preprocess-001", "image": "data-prep:latest", "command": []string{"python", "prep.py"},
			},
		},
	}
	if strings.TrimSpace(category) == "" {
		return &types.TemplateGalleryResp{Items: all}, nil
	}
	out := make([]types.TemplateGalleryItem, 0, len(all))
	for _, it := range all {
		if strings.EqualFold(it.Category, strings.TrimSpace(category)) {
			out = append(out, it)
		}
	}
	return &types.TemplateGalleryResp{Items: out}, nil
}
