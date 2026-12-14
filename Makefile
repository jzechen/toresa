# 本地测试与检查的统一入口（环境细节见 docs/development.md）。
# Colima 环境自动探测：未设 DOCKER_HOST 且存在 Colima 默认 socket 时自动带上
# testcontainers 所需变量；标准 Docker 环境（CI/Docker Desktop/Podman）不设任何变量。
ifeq ($(origin DOCKER_HOST),undefined)
ifneq ($(wildcard $(HOME)/.colima/default/docker.sock),)
export DOCKER_HOST = unix://$(HOME)/.colima/default/docker.sock
export TESTCONTAINERS_DOCKER_SOCKET_OVERRIDE = /var/run/docker.sock
endif
endif

# -p 1 必带：并行起多个 testcontainer 会被资源受限的 Docker（如 Colima）OOM kill。
.PHONY: test test-web fmt

test:
	go test -p 1 -timeout 20m ./...

test-web:
	cd web && npm ci && npm run build

# CI 同款检查：任何未格式化文件即失败
fmt:
	@out=$$(gofmt -l pkg cmd); if [ -n "$$out" ]; then echo "gofmt 未格式化："; echo "$$out"; exit 1; fi
