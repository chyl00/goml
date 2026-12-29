# Mini Compute Platform — bff 角色独立镜像（平台统一入口（内嵌 Web UI + 反向代理，不提供 gRPC 业务服务））
# 仅编译并打包本角色二进制；构建上下文为仓库根目录。
# 说明：仅 bff/server 内嵌 Web UI（build tag embed_web），因此保留 Node 构建阶段生成 web/dist。
FROM node:24-alpine AS web-builder
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

FROM golang:1.26 AS builder
WORKDIR /src
COPY go.mod go.sum ./
ARG GOPROXY=https://goproxy.cn,direct
RUN GOPROXY=${GOPROXY} go mod download
COPY . .
COPY --from=web-builder /src/web/dist ./web/dist
RUN CGO_ENABLED=0 go build -tags embed_web -trimpath -ldflags="-s -w" -o /out/bff ./services/bff

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=builder /out/bff /app/bff
COPY --from=builder /src/configs/config.yml /configs/config.yml
EXPOSE 8088
WORKDIR /app
USER nonroot:nonroot
ENTRYPOINT ["/app/bff"]
