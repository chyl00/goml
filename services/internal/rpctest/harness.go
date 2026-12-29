// Package rpctest 为 services/*/grpcserver 契约/冒烟测试提供本地 gRPC 测试连接。
package rpctest

import (
	"net"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
)

// Serve 在本地随机端口启动注册了 register 的 gRPC 服务端，返回客户端连接与服务信息查询函数。
func Serve(t *testing.T, register func(*grpc.Server)) (*grpc.ClientConn, func() map[string]grpc.ServiceInfo) {
	t.Helper()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen grpc test server: %v", err)
	}
	srv := grpc.NewServer()
	register(srv)
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(func() {
		srv.Stop()
		_ = lis.Close()
	})
	conn, err := grpc.NewClient(lis.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatalf("dial grpc test server: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn, srv.GetServiceInfo
}

// HasService 断言服务信息中已注册指定服务及其方法。
func HasService(t *testing.T, info map[string]grpc.ServiceInfo, service string, methods ...string) {
	t.Helper()
	si, ok := info[service]
	if !ok {
		t.Fatalf("grpc service %q not registered; got %v", service, info)
	}
	registered := make(map[string]bool, len(si.Methods))
	for _, m := range si.Methods {
		registered[m.Name] = true
	}
	for _, m := range methods {
		if !registered[m] {
			t.Errorf("grpc service %q missing method %q", service, m)
		}
	}
}
