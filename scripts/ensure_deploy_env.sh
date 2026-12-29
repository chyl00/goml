#!/usr/bin/env bash
# 幂等补齐生产部署所需的运行时数据库应用账号口令（应用容器用 ml_app，迁移/dba 仍用 postgres）。
set -euo pipefail
ENV_FILE="${1:-deployments/.env}"
[ -f "$ENV_FILE" ] || { echo "missing env file: $ENV_FILE" >&2; exit 1; }
if grep -qE '^DB_APP_PASSWORD=.{16,}' "$ENV_FILE"; then
  exit 0
fi
pw="$(openssl rand -hex 24)"
if grep -qE '^DB_APP_PASSWORD=' "$ENV_FILE"; then
  sed -i "s|^DB_APP_PASSWORD=.*|DB_APP_PASSWORD=${pw}|" "$ENV_FILE"
else
  printf 'DB_APP_PASSWORD=%s\n' "$pw" >> "$ENV_FILE"
fi
echo "generated DB_APP_PASSWORD in $ENV_FILE"
