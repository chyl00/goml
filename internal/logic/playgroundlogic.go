package logic

import (
	"context"
	"fmt"

	"base/internal/svc"
	"base/internal/types"
)

// Playground 在线试模型：不部署推理服务，直接经 gateway 路由到 provider
func (l *InferenceLogic) Playground(req types.PlaygroundReq) (*types.PlaygroundResp, error) {
	if l.svcCtx.Gateway == nil {
		return nil, fmt.Errorf("gateway not initialized")
	}
	if req.Model == "" {
		return nil, fmt.Errorf("model is required")
	}
	if len(req.Messages) == 0 {
		return nil, fmt.Errorf("messages is required")
	}

	resp, err := l.svcCtx.Gateway.PlaygroundCall(l.ctx, req)
	if err != nil {
		return nil, err
	}
	return resp, nil
}

var _ = context.Background
var _ = svc.ServiceContext{}
