// Package rpcutil 提供服务目录侧 gRPC Server 共用的错误映射与 proto 转换辅助。
package rpcutil

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	"base/internal/domainerr"
	"base/internal/logic"
)

// StatusError 将领域错误映射为 gRPC status error，避免把内部错误泄露为 Unknown。
func StatusError(err error) error {
	if err == nil {
		return nil
	}
	if _, ok := status.FromError(err); ok {
		return err
	}
	switch {
	case errors.Is(err, context.Canceled):
		return status.Error(codes.Canceled, "request canceled")
	case errors.Is(err, context.DeadlineExceeded):
		return status.Error(codes.DeadlineExceeded, "request deadline exceeded")
	case errors.Is(err, logic.ErrUnauthorized):
		return status.Error(codes.Unauthenticated, "authentication required")
	case errors.Is(err, logic.ErrInvalidArgument):
		return status.Error(codes.InvalidArgument, err.Error())
	case errors.Is(err, logic.ErrForbidden):
		return status.Error(codes.PermissionDenied, err.Error())
	case errors.Is(err, domainerr.ErrNotFound), errors.Is(err, domainerr.ErrUserNotFound):
		return status.Error(codes.NotFound, err.Error())
	case errors.Is(err, logic.ErrConflict):
		return status.Error(codes.AlreadyExists, err.Error())
	case errors.Is(err, domainerr.ErrIllegalTransition):
		return status.Error(codes.FailedPrecondition, err.Error())
	default:
		// 内部错误（SQL/约束/驱动细节）只写服务端日志，不通过 gRPC status 暴露给调用方。
		log.Printf("rpcutil: internal error mapped to codes.Internal: %v", err)
		return status.Error(codes.Internal, "internal server error")
	}
}

// Struct 将任意可 JSON 序列化值转为 protobuf Struct；失败或空值返回 nil。
func Struct(v any) *structpb.Struct {
	if v == nil {
		return nil
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil
	}
	out, err := structpb.NewStruct(m)
	if err != nil {
		return nil
	}
	return out
}

// Timestamp 将 Go 时间转为 protobuf Timestamp；零值返回 nil。
func Timestamp(t time.Time) *timestamppb.Timestamp {
	if t.IsZero() {
		return nil
	}
	return timestamppb.New(t)
}

// TimestampString 解析 RFC3339 时间字符串为 protobuf Timestamp；空或非法返回 nil。
func TimestampString(raw string) *timestamppb.Timestamp {
	if raw == "" {
		return nil
	}
	t, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return nil
	}
	return timestamppb.New(t)
}
