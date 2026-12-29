#!/usr/bin/env bash
# 在已启动的 postgres 容器中创建/更新最小权限应用角色（仅 DML，无 DDL/超级权限），并授权目标 schema。
# 用法：在仓库根目录执行 bash scripts/setup_db_app_role.sh
set -euo pipefail
ENV_FILE="${ENV_FILE:-deployments/.env}"
COMPOSE_FILE="${COMPOSE_FILE:-deployments/docker-compose.prod.yml}"
[ -f "$ENV_FILE" ] || { echo "missing env file: $ENV_FILE" >&2; exit 1; }

env_val() {
  local key="$1" fallback="${2:-}"
  local val
  val="$(grep -E "^${key}=" "$ENV_FILE" | tail -n 1 | cut -d= -f2- | tr -d '\r' || true)"
  if [ -n "$val" ]; then printf '%s' "$val"; else printf '%s' "$fallback"; fi
}

DB_NAME="$(env_val DB_NAME compute)"
DB_SCHEMA="$(env_val DB_SCHEMA public)"
DB_APP_USER="$(env_val DB_APP_USER ml_app)"
DB_APP_PASSWORD="$(env_val DB_APP_PASSWORD)"
if [ -z "$DB_APP_PASSWORD" ]; then
  echo "DB_APP_PASSWORD is empty in $ENV_FILE" >&2
  exit 1
fi
case "$DB_SCHEMA" in
  *[!A-Za-z0-9_]*|'') echo "invalid DB_SCHEMA: $DB_SCHEMA" >&2; exit 1 ;;
esac

docker compose --env-file "$ENV_FILE" -f "$COMPOSE_FILE" exec -T postgres \
  psql -v ON_ERROR_STOP=1 -U postgres -d "$DB_NAME" \
  -v app_user="$DB_APP_USER" -v app_password="$DB_APP_PASSWORD" -v app_schema="$DB_SCHEMA" <<'SQL'
SELECT format('CREATE ROLE %I LOGIN PASSWORD %L', :'app_user', :'app_password')
WHERE NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = :'app_user') \gexec
SELECT format('ALTER ROLE %I WITH LOGIN PASSWORD %L NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION', :'app_user', :'app_password') \gexec
SELECT format('GRANT CONNECT ON DATABASE %I TO %I', current_database(), :'app_user') \gexec
SELECT format('CREATE SCHEMA IF NOT EXISTS %I', :'app_schema') \gexec
SELECT format('GRANT USAGE ON SCHEMA %I TO %I', :'app_schema', :'app_user') \gexec
SELECT format('GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA %I TO %I', :'app_schema', :'app_user') \gexec
SELECT format('GRANT USAGE, SELECT, UPDATE ON ALL SEQUENCES IN SCHEMA %I TO %I', :'app_schema', :'app_user') \gexec
SELECT format('ALTER DEFAULT PRIVILEGES FOR ROLE postgres IN SCHEMA %I GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO %I', :'app_schema', :'app_user') \gexec
SELECT format('ALTER DEFAULT PRIVILEGES FOR ROLE postgres IN SCHEMA %I GRANT USAGE, SELECT, UPDATE ON SEQUENCES TO %I', :'app_schema', :'app_user') \gexec
SQL
echo "db app role ready: user=${DB_APP_USER} schema=${DB_SCHEMA}"
