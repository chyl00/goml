# Mini Compute Platform — 多阶段构建（前端资源随二进制 go:embed，构建顺序不可颠倒）
# 阶段 1：构建前端 dist
FROM node:24-alpine AS web-builder
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

# 阶段 2：编译 Go 二进制（嵌入前端 dist）
FROM golang:1.26 AS builder

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download

COPY . .
COPY --from=web-builder /src/web/dist ./web/dist
RUN CGO_ENABLED=0 go build -o /server ./services/server

# 阶段 2：运行时镜像（最小体积）
FROM gcr.io/distroless/static-debian12:nonroot

COPY --from=builder /server /server
COPY --from=builder /src/configs/config.yml /configs/config.yml

EXPOSE 8080
USER nonroot:nonroot

ENTRYPOINT ["/server"]
