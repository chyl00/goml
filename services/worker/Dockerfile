# Mini Compute Platform — worker 角色独立镜像（后台循环与 K8s Controller（通过 gRPC 调用 modelasset））
# 仅编译并打包本角色二进制；构建上下文为仓库根目录。
# 说明：非前端角色不内嵌 Web UI（不启用 embed_web），无需 Node 构建阶段或 web/dist。
FROM golang:1.26 AS builder
WORKDIR /src
COPY go.mod go.sum ./
ARG GOPROXY=https://goproxy.cn,direct
RUN GOPROXY=${GOPROXY} go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/worker ./services/worker

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=builder /out/worker /app/worker
COPY --from=builder /src/configs/config.yml /configs/config.yml
EXPOSE 8080
WORKDIR /app
USER nonroot:nonroot
ENTRYPOINT ["/app/worker"]
