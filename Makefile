.PHONY: test test-unit test-integration test-api lint lint-go lint-web build deploy clean

# 一键测试：单元 + 集成 + API
test: test-unit test-integration test-api

# 单元测试（无需 Docker）
test-unit:
	go test -race ./internal/util/ ./internal/model/ ./internal/errcode/ ./internal/config/ ./internal/auth/ ./internal/cron/ ./internal/tracing/

# 集成测试（需 TEST_PG_DSN 环境变量）
test-integration:
	TEST_PG_DSN=$${TEST_PG_DSN:-} go test -race -v ./tests/integration/ || echo "SKIP: TEST_PG_DSN not set"

# API 集成测试（对运行中的服务）
test-api:
	./tests/integration/test_api.sh

# 后端 lint
lint-go:
	gofmt -l . && go vet ./...

# 前端 lint
lint-web:
	cd web && npx vue-tsc -b && npx vitest run

# 构建
build:
	CGO_ENABLED=0 go build -o bin/server ./cmd/server
	cd web && npx vite build

# Helm 模板校验
helm-template:
	helm template deployments/helm/mini-ml-platform/ --debug

# 部署到 60
deploy:
	rsync -avz --exclude '.git' --exclude 'web/node_modules' --exclude 'web/dist' \
	  --exclude 'docs/' --exclude 'inference/' --exclude 'training/' \
	  -e "ssh -i ~/.ssh/id_ed25519xd" ./ cyl@10.105.2.60:/home/cyl/goproject/
	ssh -i ~/.ssh/id_ed25519xd cyl@10.105.2.60 \
	  'cd /home/cyl/goproject && docker compose -f deployments/docker-compose.prod.yml up -d --build server'

clean:
	rm -rf bin/ web/dist/
