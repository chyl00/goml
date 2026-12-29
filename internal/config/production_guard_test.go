package config

import (
	"strings"
	"testing"
)

func setValidBaseEnv(t *testing.T) {
	t.Helper()
	t.Setenv("AUTH_SECRET", "test-production-guard-secret-0123456789")
	t.Setenv("INTERNAL_RPC_TOKEN", "test-internal-rpc-token-0123456789abcdef")
	t.Setenv("DB_NAME", "compute")
	t.Setenv("DB_PASSWORD", "strong-db-password")
	t.Setenv("GATEWAY_API_KEYS", "sk-test-production-guard")
	t.Setenv("ADDR", ":8080")
	t.Setenv("APP_ENV", "")
	t.Setenv("SCHEDULER_SIMULATE", "false")
	t.Setenv("GATEWAY_ALLOW_ANONYMOUS", "false")
	t.Setenv("SCHEDULER_ELASTIC_SCALING_ENABLED", "false")
	t.Setenv("DB_SCHEMA", "public")
	t.Setenv("GRPC_TLS_ENABLED", "true")
	t.Setenv("GRPC_TLS_CERT_FILE", "/etc/grpc-tls/server.crt")
	t.Setenv("GRPC_TLS_KEY_FILE", "/etc/grpc-tls/server.key")
	t.Setenv("GRPC_TLS_CLIENT_CERT_FILE", "/etc/grpc-tls/client.crt")
	t.Setenv("GRPC_TLS_CLIENT_KEY_FILE", "/etc/grpc-tls/client.key")
	t.Setenv("GRPC_TLS_CA_FILE", "/etc/grpc-tls/ca.crt")
}

func TestProductionEnvironmentValidation(t *testing.T) {
	cases := []struct {
		name    string
		env     string
		mutate  func(t *testing.T)
		wantErr string
	}{
		{
			name: "valid production",
			env:  "production",
			mutate: func(t *testing.T) {
				t.Setenv("DB_PASSWORD", "prod-strong-password")
			},
		},
		{
			name: "prod alias accepted",
			env:  "PROD",
			mutate: func(t *testing.T) {
				t.Setenv("DB_PASSWORD", "prod-strong-password")
			},
		},
		{
			name: "standard dev test settings allowed in development",
			env:  "development",
			mutate: func(t *testing.T) {
				t.Setenv("DB_PASSWORD", "postgres")
				t.Setenv("SCHEDULER_SIMULATE", "true")
			},
		},
		{
			name: "production rejects scheduler simulate",
			env:  "production",
			mutate: func(t *testing.T) {
				t.Setenv("DB_PASSWORD", "prod-strong-password")
				t.Setenv("SCHEDULER_SIMULATE", "true")
			},
			wantErr: "scheduler.simulate",
		},
		{
			name: "production rejects anonymous gateway",
			env:  "production",
			mutate: func(t *testing.T) {
				t.Setenv("DB_PASSWORD", "prod-strong-password")
				t.Setenv("GATEWAY_API_KEYS", "")
				t.Setenv("GATEWAY_ALLOW_ANONYMOUS", "true")
			},
			wantErr: "gateway.allowAnonymous",
		},
		{
			name: "production rejects missing internal rpc token",
			env:  "production",
			mutate: func(t *testing.T) {
				t.Setenv("DB_PASSWORD", "prod-strong-password")
				t.Setenv("INTERNAL_RPC_TOKEN", "")
			},
			wantErr: "internalRpcToken",
		},
		{
			name: "rejects internal rpc token reusing auth secret",
			env:  "development",
			mutate: func(t *testing.T) {
				t.Setenv("INTERNAL_RPC_TOKEN", "test-production-guard-secret-0123456789")
			},
			wantErr: "internalRpcToken must not reuse auth.secret",
		},
		{
			name: "production rejects missing grpc tls",
			env:  "production",
			mutate: func(t *testing.T) {
				t.Setenv("DB_PASSWORD", "prod-strong-password")
				t.Setenv("GRPC_TLS_ENABLED", "false")
			},
			wantErr: "grpcTls.enabled",
		},
		{
			name: "production rejects incomplete grpc client tls",
			env:  "production",
			mutate: func(t *testing.T) {
				t.Setenv("DB_PASSWORD", "prod-strong-password")
				t.Setenv("GRPC_TLS_CLIENT_CERT_FILE", "")
			},
			wantErr: "grpcTls certFile/keyFile/clientCertFile/clientKeyFile/caFile",
		},
		{
			name: "production rejects default db password",
			env:  "production",
			mutate: func(t *testing.T) {
				t.Setenv("DB_PASSWORD", "postgres")
			},
			wantErr: "database.password",
		},
		{
			name: "production rejects empty db password",
			env:  "production",
			mutate: func(t *testing.T) {
				t.Setenv("DB_PASSWORD", "")
			},
			wantErr: "database.password",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setValidBaseEnv(t)
			t.Setenv("APP_ENV", tc.env)
			tc.mutate(t)
			cfg, err := Load()
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("expected success, got error: %v", err)
				}
				if cfg == nil || cfg.Environment == "" {
					t.Fatalf("expected normalized environment, got %#v", cfg)
				}
				return
			}
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("expected error containing %q, got %v", tc.wantErr, err)
			}
		})
	}
}

func TestProductionGuardRejectsDevResetToken(t *testing.T) {
	for _, env := range []string{"production", "prod", "Production"} {
		c := &Config{Environment: env, Auth: AuthConfig{DevResetToken: true}}
		err := validateProductionGuards(c)
		if err == nil || !strings.Contains(err.Error(), "auth.devResetToken") {
			t.Fatalf("env=%q: expected auth.devResetToken guard error, got %v", env, err)
		}
	}
	c := &Config{Environment: "development", Auth: AuthConfig{DevResetToken: true}}
	if err := validateProductionGuards(c); err != nil {
		t.Fatalf("development should allow devResetToken: %v", err)
	}
}
