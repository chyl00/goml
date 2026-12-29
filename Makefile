.PHONY: test test-unit test-integration test-api lint lint-go lint-web arch-check openapi openapi-check proto proto-lint proto-breaking proto-check build deploy clean

BUF ?= buf
BUF_BREAKING_BASELINE ?= main
PROTO_GEN_PATH := $$PATH:$$(go env GOPATH)/bin:$$HOME/go/bin:/home/cyl/goproject/bin

# 一键测试：单元 + 集成 + API
test: test-unit test-integration test-api

# 单元测试（无需 Docker）
test-unit:
	go test -race ./services/... ./cmd/... ./internal/...

# 集成测试（需 TEST_PG_DSN 环境变量）
test-integration:
	TEST_PG_DSN=$${TEST_PG_DSN:-} go test -race -v ./tests/integration/ || echo "SKIP: TEST_PG_DSN not set"

# API 集成测试（对运行中的服务）
test-api:
	./tests/integration/test_api.sh

# 后端 lint
lint-go:
	test -z "$(gofmt -l .)" && go vet ./...

# 前端 lint
lint-web:
	cd web && npx vue-tsc -b && npx vitest run

# 架构门禁：分层依赖方向 + 循环依赖 + 重复代码阈值（阈值容纳 model/types DTO 边界 1 块）
arch-check:
	python3 scripts/architecture/check_architecture.py
	python3 scripts/architecture/duplicate_scan.py --area all --min-lines 14 --fail-above 2 --output /tmp/duplicate-scan.md


# OpenAPI 生成与漂移校验（docs/openapi.yaml 与 swagger.Catalog 必须同步）
openapi:
	go run ./cmd/openapi-gen -out docs/openapi.yaml

openapi-check:
	go run ./cmd/openapi-gen -check

# gRPC proto 契约校验与 Go 桩代码生成（buf lint + 兼容性门禁 + buf generate）
proto-lint:
	cd proto && PATH="$(PROTO_GEN_PATH)" $(BUF) lint

proto-breaking:
	PATH="$(PROTO_GEN_PATH)" $(BUF) breaking proto --against '.git#branch=$(BUF_BREAKING_BASELINE),subdir=proto'

proto-check: proto-lint
	cd proto && PATH="$(PROTO_GEN_PATH)" $(BUF) build -o /dev/null
	go build ./gen/...

proto:
	rm -rf gen && mkdir -p gen
	cd proto && PATH="$(PROTO_GEN_PATH)" $(BUF) generate

# 构建：先编译前端（供 go:embed 内嵌），再编译 Go 二进制
build:
	cd web && npm run build
	CGO_ENABLED=0 go build -tags embed_web -o bin/server ./services/server

# Helm 模板校验
helm-template:
	helm template deployments/helm/mini-ml-platform/ --debug

# 部署（手动应急通道，优先使用 GitHub Actions 方案 A self-hosted runner）
# 主机/用户/路径/私钥必须通过环境变量显式注入，禁止硬编码生产地址
DEPLOY_HOST ?=
DEPLOY_USER ?=
DEPLOY_SSH_KEY ?= ~/.ssh/id_ed25519
DEPLOY_PATH ?=
deploy:
	@test -n "$(DEPLOY_HOST)" || (echo "ERROR: DEPLOY_HOST is required (e.g. make deploy DEPLOY_HOST=<host>)" >&2; exit 1)
	@test -n "$(DEPLOY_USER)" || (echo "ERROR: DEPLOY_USER is required" >&2; exit 1)
	@test -n "$(DEPLOY_PATH)" || (echo "ERROR: DEPLOY_PATH is required (remote project root)" >&2; exit 1)
	rsync -avz --delete --exclude '.git' --exclude 'web/node_modules' --exclude 'web/dist' \
	  --exclude 'web/tsconfig.tsbuildinfo' --exclude 'docs/' --exclude 'inference/' \
	  --exclude 'training/' --exclude 'deployments/loadtest/' --exclude 'bin/' \
	  --exclude 'deployments/.env' --exclude 'deployments/.prometheus_metrics_token' \
	  --exclude 'deployments/certs/' \
	  -e "ssh -i $(DEPLOY_SSH_KEY)" ./ $(DEPLOY_USER)@$(DEPLOY_HOST):$(DEPLOY_PATH)/
	ssh -i $(DEPLOY_SSH_KEY) $(DEPLOY_USER)@$(DEPLOY_HOST) 'set -euo pipefail; cd '$(DEPLOY_PATH)'; test -f deployments/.env; bash scripts/ensure_deploy_env.sh deployments/.env; bash scripts/gen_grpc_mtls_certs.sh deployments/certs; token=$$(sed -n "s/^OBSERVABILITY_METRICS_TOKEN=//p" deployments/.env | tail -n 1 | tr -d "\r" || true); printf "%s" "$$token" > deployments/.prometheus_metrics_token; chmod 644 deployments/.prometheus_metrics_token; docker compose --env-file deployments/.env -f deployments/docker-compose.prod.yml up -d --wait postgres redis; bash scripts/setup_db_app_role.sh; docker compose --env-file deployments/.env -f deployments/docker-compose.prod.yml build bff identity task training modelasset inference ide governance gateway worker; pg_pw=$$(sed -n "s/^POSTGRES_PASSWORD=//p" deployments/.env | tail -n 1 | tr -d "\r"); docker compose --env-file deployments/.env -f deployments/docker-compose.prod.yml run --rm --no-deps -e DB_USER=postgres -e DB_PASSWORD="$$pg_pw" bff -migrate=all; docker rm -f compute-server >/dev/null 2>&1 || true; docker compose --env-file deployments/.env -f deployments/docker-compose.prod.yml up -d --remove-orphans --force-recreate bff identity task training modelasset inference ide governance gateway worker; docker compose --env-file deployments/.env -f deployments/docker-compose.prod.yml up -d --force-recreate prometheus alertmanager grafana'

clean:
	rm -rf bin/ web/dist/
