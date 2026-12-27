package integration

import (
	"context"
	"database/sql"
	"log"
	"os"
	"testing"
	"time"

	"base/internal/migration"
	"base/internal/store"
)

// TestMain 集成测试入口：连接 PG（env 驱动），运行迁移，执行全部测试后清理。
// 环境变量：
//
//	TEST_PG_DSN — PostgreSQL DSN（必需，如 postgres://user:pass@host:5432/db?sslmode=disable）
//
// 未设置时跳过全部集成测试（CI 非 Docker 环境不阻塞）。
func TestMain(m *testing.M) {
	dsn := os.Getenv("TEST_PG_DSN")
	if dsn == "" {
		log.Println("integration: TEST_PG_DSN not set, skipping integration tests")
		os.Exit(m.Run())
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	db, err := sql.Open("pgx", dsn)
	if err != nil {
		log.Fatalf("integration: open db: %v", err)
	}
	defer db.Close()

	if err := db.PingContext(ctx); err != nil {
		log.Fatalf("integration: ping db: %v", err)
	}

	// 运行迁移（幂等）
	if err := migration.Apply(db); err != nil {
		log.Fatalf("integration: migration: %v", err)
	}

	st := store.New(db)

	integrationStore = st
	integrationCtx = ctx

	os.Exit(m.Run())
}

var (
	integrationStore store.Store
	integrationCtx   context.Context
)
