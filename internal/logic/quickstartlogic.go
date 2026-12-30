package logic

import (
	"fmt"

	"base/internal/types"
)

// QuickStart Quick Start 向导：5 步跑通北极星主路径
// 上传数据 → 发起训练 → 对比实验 → 一键部署推理 → API 调用。
func (l *InferenceLogic) QuickStart(action string) (*types.QuickStartResp, error) {
	all := []types.QuickStartStep{
		{
			Action:  "upload-dataset",
			Title:   "第 1 步：上传数据集",
			Message: "在「数据集」上传 JSONL/CSV 文件生成不可变版本（自动解析 Schema、坏行并计算 SHA-256），后续训练直接选择「数据集 + 版本」。",
			Route:   "/datasets",
			ExampleSpec: map[string]any{
				"name":        "demo-dataset",
				"format":      "jsonl",
				"description": "带 label 列的数值特征样例数据",
			},
		},
		{
			Action:  "training",
			Title:   "第 2 步：发起训练",
			Message: "在「训练作业」选择数据集与版本并提交训练，平台自动解析对象路径注入容器环境变量；默认镜像 mini-ml-trainer:cpu 为 CPU 版，GPU 训练请选择 mini-ml-trainer:gpu。",
			Route:   "/training",
			ExampleSpec: map[string]any{
				"id":             "train-001",
				"image":          "mini-ml-trainer:cpu",
				"workers":        1,
				"gpuPerWorker":   0,
				"experimentName": "ml-platform",
				"modelName":      "demo-clf",
				"datasetId":      "ds-demo",
				"datasetVersion": "v1",
				"config":         "finetune_type: lora\nlr: 0.001\nepochs: 3\nbatch_size: 64",
			},
		},
		{
			Action:  "compare-experiment",
			Title:   "第 3 步：对比实验",
			Message: "在「模型版本」查看消融实验组对比与指标差异；指标曲线来自 MLflow，平台 DB 只保存权限、版本索引与血缘关系。",
			Route:   "/model-versions",
			ExampleSpec: map[string]any{
				"ablationGroup": "demo-group",
				"metric":        "val_accuracy",
			},
		},
		{
			Action:  "deploy-inference",
			Title:   "第 4 步：一键部署推理",
			Message: "在「模型版本」或「推理服务」选择已注册版本一键部署，平台生成可调用的推理端点并同步就绪状态。",
			Route:   "/inference",
			ExampleSpec: map[string]any{
				"id":            "infer-001",
				"modelName":     "demo-clf",
				"modelVersion":  "v1",
				"engine":        "vllm",
				"replicas":      1,
				"gpuPerReplica": 0,
			},
		},
		{
			Action:  "api-call",
			Title:   "第 5 步：API 调用",
			Message: "创建 API Key 后通过 OpenAI 兼容网关调用推理服务，并在「调用与用量」查看请求数、Token 与调用者统计。",
			Route:   "/gateway",
			ExampleSpec: map[string]any{
				"method": "POST",
				"url":    "/v1/chat/completions",
				"headers": map[string]any{
					"Authorization": "Bearer sk-xxx",
					"Content-Type":  "application/json",
				},
				"body": map[string]any{
					"model":    "demo-clf",
					"messages": []map[string]string{{"role": "user", "content": "hello"}},
				},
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
