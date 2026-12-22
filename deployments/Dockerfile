# Mini Compute Platform — 多阶段构建
# 阶段 1：编译 Go 二进制
FROM golang:1.25 AS builder

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 go build -o /server ./cmd/server

# 阶段 2：运行时镜像（最小体积）
FROM gcr.io/distroless/static-debian12:nonroot

COPY --from=builder /server /server
COPY --from=builder /src/configs/config.yml /configs/config.yml

EXPOSE 8080
USER nonroot:nonroot

ENTRYPOINT ["/server"]
