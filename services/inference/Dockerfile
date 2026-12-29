# Mini Compute Platform — inference 角色独立镜像（推理控制面与网关数据面领域服务）
# 仅编译并打包本角色二进制；构建上下文为仓库根目录。
# 说明：非前端角色不内嵌 Web UI（不启用 embed_web），无需 Node 构建阶段或 web/dist。
FROM golang:1.26 AS builder
WORKDIR /src
COPY go.mod go.sum ./
ARG GOPROXY=https://goproxy.cn,direct
RUN GOPROXY=${GOPROXY} go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/inference ./services/inference

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=builder /out/inference /app/inference
COPY --from=builder /src/configs/config.yml /configs/config.yml
EXPOSE 8080 9090
WORKDIR /app
USER nonroot:nonroot
ENTRYPOINT ["/app/inference"]
