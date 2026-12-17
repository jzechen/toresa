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
# 另外用目录锁把本机所有 make test 串行化：多 agent 会话并发跑 Go 测试时容器互相
# 打挂（Colima 实测抖动）。锁内记录持锁 pid，进程死亡自动清锁。CI 直跑 go test，
# 不经此处，不受影响。
TORESA_TEST_LOCK := /tmp/toresa-go-test.lock

.PHONY: test test-one test-web fmt check check-web smoke-web openapi dev

# 完整门禁 = fmt + test + test-web，一条命令（推送/合并前用这个，勿只跑 test）
check: fmt test test-web

# 纯 web 改动的逐票/合并前门禁：gofmt + 前端全套（locales/lint/tsc/build）。
# 全量 Go 测试（make test / make check）留给并网或后端改动，避免纯前端改动白等 2-10 分钟。
# 完整并网门禁仍以 make check 为准。
check-web: fmt test-web

# 前端本地冒烟（Playwright Python，headless）：需先起 manager（make dev）与
# web dev（cd web && bun run dev）。只读检查，不保存设置、不发消息、不导出。
# 本机 Playwright 装在特定 Python 下时可覆盖：PYTHON=/path/to/python3 make smoke-web
PYTHON ?= python3
smoke-web:
	cd web && $(PYTHON) scripts/smoke.py

# 定向单包测试：与 make test 共用同一把目录锁与 -p 1（多 agent 会话并发跑
# 定向测试同样会 OOM 互杀，与全量并发时亦然；裸 go test 绕过锁是踩过坑的）。
# Go 模块根在 back/（go -C back），PKG 用相对 back/ 的包路径。
# -count=1 禁用测试缓存：定向跑常为验证非 Go 改动（config.yaml 等），
# cached "ok" 会把改动假绿（#76 merger 实抓）；定向跑量小，值得每次真跑。
# 全量 make test 保留缓存。
# 用法：make test-one PKG=./pkg/manager/services/material/
test-one:
	@test -n "$(PKG)" || { echo "用法: make test-one PKG=./pkg/xxx/"; exit 2; }
	@sh -c 'lock="$(TORESA_TEST_LOCK)"; \
	  while ! mkdir "$$lock" 2>/dev/null; do \
	    pid="$$(cat "$$lock/pid" 2>/dev/null || true)"; \
	    if [ -n "$$pid" ] && ! kill -0 "$$pid" 2>/dev/null; then rm -rf "$$lock"; continue; fi; \
	    echo "make test-one: 等待另一个 Go 测试运行（pid $${pid:-?}）释放锁..."; \
	    sleep 2; \
	  done; \
	  echo "$$$$" > "$$lock/pid"; \
	  trap "rm -rf \"$${lock}\"" EXIT INT TERM; \
	  go -C back test -count=1 -p 1 -timeout 20m $(PKG)'

# 重新生成 OpenAPI spec（swag 注解 → docsapi/swagger.json → docs/openapi.json）；
# Go 模块根在 back/，swag 在 back/ 内运行、产物落到仓库根 docs/。CI 有同款新鲜度校验
# （重新生成后 diff），改了 handler 注解忘跑这个会红
openapi:
	cd back && swag init -g cmd/manager/main.go --output pkg/manager/server/engine/gin/docsapi \
	  --outputTypes go,json --parseDependency --parseInternal
	cp back/pkg/manager/server/engine/gin/docsapi/swagger.json docs/openapi.json

test:
	@sh -c 'lock="$(TORESA_TEST_LOCK)"; \
	  while ! mkdir "$$lock" 2>/dev/null; do \
	    pid="$$(cat "$$lock/pid" 2>/dev/null || true)"; \
	    if [ -n "$$pid" ] && ! kill -0 "$$pid" 2>/dev/null; then rm -rf "$$lock"; continue; fi; \
	    echo "make test: 等待另一个 Go 测试运行（pid $${pid:-?}）释放锁..."; \
	    sleep 2; \
	  done; \
	  echo "$$$$" > "$$lock/pid"; \
	  trap "rm -rf \"$${lock}\"" EXIT INT TERM; \
	  go -C back test -p 1 -timeout 20m ./...'

# CI web-build 同款（含 eslint）：本地漏跑 lint 而只在 CI 红（如渲染期写 ref，
# react-hooks/refs）会拖一轮修复，故 lint 并入本地门禁
test-web:
	cd web && bun install --frozen-lockfile && bun run check:locales && bun run lint && bun run build

# CI 同款检查：任何未格式化文件即失败（Go 模块根在 back/）
fmt:
	@out=$$(gofmt -l back/pkg back/cmd); if [ -n "$$out" ]; then echo "gofmt 未格式化："; echo "$$out"; exit 1; fi

# 本地起 manager 并把日志落到 /tmp/toresa-manager.log（tee 同步进终端）：
# agent（以及任何不在这个终端前的人）由此可读运行日志；分析问题勿从空白重造。
# 前端另起：cd web && bun run dev（见 docs/development.md）。
dev:
	go -C back run ./cmd/manager -c ./cmd/manager/config.yaml --v 4 2>&1 | tee /tmp/toresa-manager.log
