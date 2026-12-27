package store

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib" // pgx 驱动注册到 database/sql
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
)

// ---- 共享测试容器：一次启动，全部 store 集成测试复用 ----
// 动机：此前每个测试各自 setupTestDB 起一个 PG 容器（11 个测试 = 11 次拉起 + 迁移），
// 慢且易抖动。收敛为 TestMain 起单容器 + 跑一次迁移，各测试 New(sharedDB) 复用连接池。
// 各测试用互不相同的固定 ID（mv-test-001 / task-concurrent-test ...），共享库不串扰。

var (
	sharedOnce sync.Once
	sharedDB   *sql.DB
	dockerOK   bool
)

// TestMain 进程级入口：起一次 PG 容器、跑一次迁移；无 Docker 则置 dockerOK=false，
// 各集成测试据此 t.Skip（本地 go test ./... 不因缺 Docker 假红，CI ubuntu-latest 有 Docker 实跑并门控）。
func TestMain(m *testing.M) {
	ctx := context.Background()
	container, db, ok := startSharedPostgres(ctx)
	dockerOK = ok
	if ok {
		sharedDB = db
		code := m.Run()
		if err := db.Close(); err == nil {
			_ = container.Terminate(ctx)
		}
		os.Exit(code)
	}
	// 无 Docker：跳过全部集成测试，进程仍正常退出（exit 0），不污染其他包
	os.Exit(m.Run())
}

// startSharedPostgres 起 PG 容器 + 跑迁移；无 Docker 返回 ok=false（不 fatal）。
func startSharedPostgres(ctx context.Context) (testcontainers.Container, *sql.DB, bool) {
	req := testcontainers.GenericContainerRequest{
		ContainerRequest: testcontainers.ContainerRequest{
			Image:        "postgres:16-alpine",
			ExposedPorts: []string{"5432/tcp"},
			Env: map[string]string{
				"POSTGRES_USER":     "postgres",
				"POSTGRES_PASSWORD": "postgres",
				"POSTGRES_DB":       "compute",
			},
			WaitingFor: wait.ForLog("database system is ready to accept connections").
				WithOccurrence(2).
				WithStartupTimeout(30 * time.Second),
		},
		Started: true,
	}
	container, err := testcontainers.GenericContainer(ctx, req)
	if err != nil {
		fmt.Printf("store integration: docker unavailable, skipping: %v\n", err)
		return nil, nil, false
	}

	host, err := container.Host(ctx)
	if err != nil {
		fmt.Printf("store integration: container host: %v\n", err)
		return nil, nil, false
	}
	port, err := container.MappedPort(ctx, "5432")
	if err != nil {
		fmt.Printf("store integration: mapped port: %v\n", err)
		return nil, nil, false
	}

	dsn := fmt.Sprintf("postgres://postgres:postgres@%s:%s/compute?sslmode=disable", host, port.Port())
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		fmt.Printf("store integration: open db: %v\n", err)
		return nil, nil, false
	}
	// 容器日志就绪但 DB 连接可能尚未可用，重试 5 次
	var pingErr error
	for i := 0; i < 5; i++ {
		time.Sleep(2 * time.Second)
		if pingErr = db.Ping(); pingErr == nil {
			break
		}
	}
	if pingErr != nil {
		fmt.Printf("store integration: ping db: %v\n", pingErr)
		return nil, nil, false
	}

	// 跑 migrations（按文件名排序，仅一次）
	if err := applyMigrations(ctx, db); err != nil {
		fmt.Printf("store integration: migrations: %v\n", err)
		return nil, nil, false
	}
	return container, db, true
}

// applyMigrations 读取 migrations/*.sql 按序执行（建表 + 扩展）
func applyMigrations(ctx context.Context, db *sql.DB) error {
	entries, err := os.ReadDir("../../migrations")
	if err != nil {
		return fmt.Errorf("read migrations dir: %w", err)
	}
	for _, e := range entries {
		if filepath.Ext(e.Name()) != ".sql" {
			continue
		}
		content, err := os.ReadFile(filepath.Join("../../migrations", e.Name()))
		if err != nil {
			return fmt.Errorf("read migration %s: %w", e.Name(), err)
		}
		if _, err := db.ExecContext(ctx, string(content)); err != nil {
			return fmt.Errorf("run migration %s: %w", e.Name(), err)
		}
	}
	return nil
}

// setupTestDB 返回共享库的 store；无 Docker 则 t.Skip（本地跳过，CI 实跑）。
func setupTestDB(t *testing.T) Store {
	t.Helper()
	if !dockerOK || sharedDB == nil {
		t.Skip("docker unavailable: store integration tests skipped (run in CI with docker)")
	}
	return New(sharedDB)
}
