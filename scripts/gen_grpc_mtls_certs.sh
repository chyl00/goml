#!/usr/bin/env bash
# 生成/复用服务间 gRPC mTLS 证书（CA + 服务端证书 + 客户端证书）。
# 用法：scripts/gen_grpc_mtls_certs.sh [cert_dir]（默认 deployments/certs）
# 说明：证书目录必须持久化在部署机上且不入库；私钥权限对容器 nonroot 用户可读。
set -euo pipefail

CERT_DIR="${1:-deployments/certs}"
mkdir -p "$CERT_DIR"
chmod 755 "$CERT_DIR"

if [ "${FORCE:-0}" != "1" ] && [ -s "$CERT_DIR/ca.crt" ] && [ -s "$CERT_DIR/server.crt" ] && [ -s "$CERT_DIR/server.key" ] && [ -s "$CERT_DIR/client.crt" ] && [ -s "$CERT_DIR/client.key" ]; then
  echo "grpc mTLS certificates already present in $CERT_DIR (set FORCE=1 to rotate)"
  chmod 644 "$CERT_DIR"/*.crt "$CERT_DIR"/*.key
  exit 0
fi

cd "$CERT_DIR"
TMP_EXT="$(mktemp)"
trap 'rm -f "$TMP_EXT" server.csr client.csr ca.srl' EXIT

openssl genrsa -out ca.key 4096 >/dev/null 2>&1
openssl req -x509 -new -nodes -key ca.key -sha256 -days 3650 \
  -subj "/CN=mini-ml-platform-grpc-ca" -out ca.crt >/dev/null 2>&1

cat > "$TMP_EXT" <<EXT
basicConstraints=CA:FALSE
keyUsage=digitalSignature,keyEncipherment
extendedKeyUsage=serverAuth
subjectAltName=DNS:identity,DNS:task,DNS:training,DNS:modelasset,DNS:inference,DNS:ide,DNS:governance,DNS:gateway,DNS:worker,DNS:bff,DNS:localhost,IP:127.0.0.1
EXT
openssl genrsa -out server.key 2048 >/dev/null 2>&1
openssl req -new -key server.key -subj "/CN=mini-ml-platform-grpc-server" -out server.csr >/dev/null 2>&1
openssl x509 -req -in server.csr -CA ca.crt -CAkey ca.key -CAcreateserial -out server.crt -days 825 -sha256 -extfile "$TMP_EXT" >/dev/null 2>&1

cat > "$TMP_EXT" <<EXT
basicConstraints=CA:FALSE
keyUsage=digitalSignature,keyEncipherment
extendedKeyUsage=clientAuth
EXT
openssl genrsa -out client.key 2048 >/dev/null 2>&1
openssl req -new -key client.key -subj "/CN=mini-ml-platform-grpc-client" -out client.csr >/dev/null 2>&1
openssl x509 -req -in client.csr -CA ca.crt -CAkey ca.key -CAcreateserial -out client.crt -days 825 -sha256 -extfile "$TMP_EXT" >/dev/null 2>&1

chmod 644 ./*.crt ./*.key
echo "generated grpc mTLS certificates in $CERT_DIR"
