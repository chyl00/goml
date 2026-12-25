package logic

import (
	"fmt"

	"base/internal/types"
)

// QuickStart Quick Start 向导：3 步上手（create-task → training → inference）
func (l *InferenceLogic) QuickStart(action string) (*types.QuickStartResp, error) {
	all := []types.QuickStartStep{
		{
			Action:  "create-task",
			Title:   "第 1 步：提交任务",
			Message: "POST /api/v1/tasks 提交一个计算任务，id 由客户端生成（幂等键）。",
			ExampleSpec: map[string]any{
				"id":               "demo-task-001",
				"image":            "python:3.11-slim",
				"command":          []string{"python", "train.py"},
				"timeoutSeconds":   3600,
				"backoffLimit":     2,
				"concurrencyGroup": "gpu",
			},
		},
		{
			Action:  "training",
			Title:   "第 2 步：提交训练",
			Message: "POST /api/v1/training-jobs 提交训练任务，自动关联 MLflow 实验与模型注册。",
			ExampleSpec: map[string]any{
				"id":             "train-001",
				"image":          "mini-ml-trainer:latest",
				"workers":        2,
				"gpuPerWorker":   1,
				"experimentName": "ml-platform",
				"modelName":      "qwen-demo",
				"timeoutSeconds": 7200,
			},
		},
		{
			Action:  "inference",
			Title:   "第 3 步：部署推理服务",
			Message: "POST /api/v1/inference-services 部署推理服务，再经 /v1/chat/completions 在线调用。",
			ExampleSpec: map[string]any{
				"id":            "infer-001",
				"modelName":     "qwen-demo",
				"modelVersion":  "v1",
				"engine":        "vllm",
				"replicas":      2,
				"gpuPerReplica": 1,
			},
		},
	}
	if action == "" {
		return &types.QuickStartResp{Steps: all}, nil
	}
	for _, s := range all {
		if s.Action == action {
			return &types.QuickStartResp{Steps: []types.QuickStartStep{s}}, nil
		}
	}
	return nil, fmt.Errorf("unknown quick start action: %s", action)
}
