# manager 容器镜像（#85）：多阶段构建，CGO_ENABLED=0 静态二进制 + alpine 运行层。
# 构建与运行（Windows + Podman / 本地 Docker 均同款，见 docs/deployment.md）：
#   docker compose up -d --build manager
# 配置：镜像内置 cmd/manager/config.yaml 缺省值，容器侧覆盖经 bind mount
# config.local.yaml（深合并语义不变，见 pkg/manager/config/config.go）。
FROM golang:1.27-alpine AS builder

WORKDIR /src
# 先拷依赖清单做层缓存：go.mod/sum 不变时 go mod download 走缓存
COPY go.mod go.sum ./
RUN go mod download
COPY . .
# -p 1 + GOGC：低内存宿主机（如 Colima 2GiB）编译 openai-go 会 OOM kill（实测
# -p 1 仍不够，单包编译峰值即超 2GiB）；GOGC 压低堆峰值、-p 1 压并行度，
# 代价只是构建变慢，产物不变
RUN GOGC=30 CGO_ENABLED=0 go build -p 1 -trimpath -ldflags="-s -w" -o /out/manager ./cmd/manager

FROM alpine:3.21

# ca-certificates：调用云端 HTTPS 端点（百炼 caption/score 等）必需；
# wget（busybox 内建）供 compose healthcheck 探活 /healthz
RUN apk add --no-cache ca-certificates tzdata
COPY --from=builder /out/manager /usr/local/bin/manager
# 缺省配置进镜像（config.local.yaml 被 .gitignore 隔离，运行时 bind mount 覆盖）
COPY cmd/manager/config.yaml /app/config.yaml

WORKDIR /app
EXPOSE 9302
ENTRYPOINT ["manager"]
