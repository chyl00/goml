# Mini Compute Platform — governance 角色独立镜像（项目/审计/看板/推理治理领域服务）
# 仅编译并打包本角色二进制；构建上下文为仓库根目录。
# 说明：internal/bootstrap 引用 base/web 的 go:embed，因此各角色镜像都需要先构建 web/dist。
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
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/governance ./services/governance

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=builder /out/governance /app/governance
COPY --from=builder /src/configs/config.yml /configs/config.yml
EXPOSE 8080 9090
WORKDIR /app
USER nonroot:nonroot
ENTRYPOINT ["/app/governance"]
