# 开发环境指南

本仓库的测试与本地运行的环境要求。改动测试或 CI 前先读这里。

## 本地依赖自启动

```bash
docker compose up -d   # MongoDB(27017) + MinIO(9000/9001)，自动创建 toresa 桶
```

连接参数与 `cmd/manager/config.yaml` 默认值一致。

## 跑集成测试

MVP 集成测试（`pkg/manager/services/material` 等）基于 testcontainers，需要 Docker：

```bash
# Docker 走 Colima 的机器（如作者本机）需要显式指定 socket：
DOCKER_HOST=unix:///Users/<user>/.colima/default/docker.sock \
TESTCONTAINERS_DOCKER_SOCKET_OVERRIDE=/var/run/docker.sock \
go test -p 1 ./pkg/manager/services/material/

# 标准环境（CI、Docker Desktop）直接：
go test -p 1 ./...
```

**`-p 1` 必须带**：并行起多个测试容器会被资源受限的 Docker（如 Colima）OOM kill。

**MinIO 测试镜像**：MinIO 社区版镜像已归档（dl.min.io 返回 410），拉取 `minio/minio:RELEASE.2024-01-16T16-07-38Z` 或更早的 RELEASE 版本；拉不到时可从 Go module proxy 交叉编译对应版本静态二进制自建镜像（`FROM scratch`）。

## 环境依赖型测试的约定

- `pkg/manager/mdb`：需要真实 MongoDB，环境变量 `TORESA_TEST_MONGO` 提供地址（如 `mongodb://root:root@127.0.0.1:27017`），未设置自动跳过
- `pkg/manager/services/sina`：需要本机浏览器驱动目录，`TORESA_TEST_DRIVE` 指向有效路径，未设置自动跳过
- 其余包（config/generation/screening/storage/openverse/material）用 testcontainers + httptest 假服务，任何环境可跑

**新增测试不得硬编码机器特定路径或主机地址**（CODING_STANDARDS.md 规则），用 testcontainers 或上述环境变量开关。

## 代码陷阱备忘

- **mongo-driver 全局设置了 `BSONOptions{UseJSONStructTags: true}`**：缺 bson tag 时回退 json tag；但 `mdb/items.go` 的模型一律显式写 bson tag，新模型照做（`_id` 字段命名 `Id_`）
- **内联（inline）bson 结构体中不得出现与被内联结构体重复的 key**：驱动静默取外层字段，另一方永远是零值（见 CODING_STANDARDS.md）
- **errcode**：新增错误码后运行 `go generate ./...` 重新生成 stringer；service 返回的错误必须是 `errcode.ErrCode` 才能被 gin 中间件映射为对应 HTTP 状态码
- **mdb `GetCollection` 每次调用会 Ping**：在服务构造期缓存 collection（见 sina/material service），不要在请求路径反复调用
- Openverse 采集器注意：匿名 `page_size≤20`、单 query 总可见结果 ≤240 条，需要多关键词/多许可分桶而非深翻页（详见 `docs/integrations/openverse.md`）

## VSCode

`.vscode/` 已配置一键 run/debug（launch.json）与常用任务（tasks.json，含带环境变量的测试任务），装 Go 扩展（gopls + dlv）即用。

## CI

`.github/workflows/ci.yml`：`go build ./...` + `go vet ./...` + `go test -p 1 ./...`（testcontainers 用 runner 自带 Docker）。推送与 PR 均触发。
