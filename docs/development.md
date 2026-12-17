# 开发环境指南

本仓库的测试与本地运行的环境要求。改动测试或 CI 前先读这里。

## 本地依赖自启动

```bash
go -C back run ./cmd/envcheck  # 环境自检：CLI/compose provider/归档镜像/服务健康，任一失败退出码 1
docker compose -f deploy/docker-compose.yml up -d   # MongoDB(27017) + MinIO(9000/9001)，自动创建 toresa 桶
```

自检失败时按各项提示修复（Windows/podman 的完整注意事项见下方专节）；`.vscode` 的 `deps: up` 任务已把自检挂为首环。

连接参数与 `back/cmd/manager/config.yaml` 默认值一致。

## 跑集成测试

MVP 集成测试（`back/pkg/manager/services/material` 等）基于 testcontainers，需要 Docker。**统一入口是 `make test`**——自动探测 Colima 环境并带上所需变量与 `-p 1`（并用目录锁串行化本机并发测试，见 Makefile 注释）；**定向跑单个包用 `make test-one`**（与全量共用同一把锁：多 agent 会话里定向测试与全量并发同样会 OOM 互杀，裸 `go test` 绕过锁是踩过坑的）：

```bash
make test-one PKG=./pkg/manager/services/material/
```

**完整门禁是 `make check`** = `fmt`（gofmt 检查）+ `test` + `test-web`（前端构建）一条命令跑完，推送/合入 main 前用它，勿只跑 `test`。**纯 `web/` 改动**的逐票/合并前门禁用 `make check-web`（= `fmt` + `test-web`），避免白等全量 Go 测试；改过后端或并网时仍跑完整 `make check`。

手动等价命令（Windows/Podman 等无 make 环境用这个）：

```bash
# Docker 走 Colima 的机器（如作者本机）需要显式指定 socket：
DOCKER_HOST=unix:///Users/<user>/.colima/default/docker.sock \
TESTCONTAINERS_DOCKER_SOCKET_OVERRIDE=/var/run/docker.sock \
go test -p 1 ./pkg/manager/services/material/

# 标准环境（CI、Docker Desktop）直接：
go test -p 1 ./...
```

**`-p 1` 必须带**：并行起多个测试容器会被资源受限的 Docker（如 Colima）OOM kill。

**已知抖动**：Colima 资源压力下个别测试偶发超时失败（单跑与复跑均过即环境性 flake，不是回归）——先 `-run` 单独复跑该用例再下结论，勿直接改代码。

**MinIO 测试镜像**：MinIO 社区版镜像已归档（dl.min.io 返回 410），拉取 `minio/minio:RELEASE.2024-01-16T16-07-38Z` 或更早的 RELEASE 版本；拉不到时可从 Go module proxy 交叉编译对应版本静态二进制自建镜像（`FROM scratch`）。

### Windows + Podman

不用 Docker Desktop，容器环境用 Podman（`podman machine` 跑着 hyperv 虚机）：

- **compose provider**：`podman compose` 需要外部 provider，把 `docker-compose`（v2 独立二进制）放进 PATH（如 `C:\Users\<user>\bin\docker-compose.exe`）即可，`podman compose up -d` 会自动带上 Podman 的 Docker 兼容端点
- **Docker 兼容端点与 testcontainers**：named pipe `\\.\pipe\podman-machine-default`，即 `DOCKER_HOST=npipe:////./pipe/podman-machine-default`。testcontainers 另需三个变量（`.vscode/` 的 windows 分支已配置）：
  - `TESTCONTAINERS_DOCKER_SOCKET_OVERRIDE=/var/run/docker.sock`：podman VM 内的真实 socket 路径，否则 ryuk 把 npipe 路径当容器内挂载点而报 mkdir 错
  - `TESTCONTAINERS_PROVIDER=podman`：让 testcontainers 走 podman 分支（默认网络映射到 `podman`），否则 ryuk 请求 `bridge` 网络报 not found（podman CLI 也无法创建名为 bridge 的网络）
  - `TESTCONTAINERS_RYUK_CONTAINER_PRIVILEGED=true`：rootless podman 机器的 SELinux 会拦 ryuk 对挂载 socket 的访问（`connect: permission denied`），需特权容器绕过
- **从 Git Bash 手动跑测试注意**：MSYS 会把形如 `/var/run/docker.sock` 的环境变量值改写成 Windows 路径，命令前须加 `MSYS_NO_PATHCONV=1`（VSCode 任务/PowerShell 不受影响）
- **PowerShell 下 `=` 风格 flag 注意**：PowerShell（5.1 与 7.x 实测一致）会把裸参数 `-c=./config.yaml` 在 `=` 处拆开，程序收到空 flag 值 + 一个裸位置参数（报 "does not take any arguments"）。且 VSCode 任务经 `pwsh -Command` 传输时会把命令里的引号剥掉，**引号包裹的修复方式无效**。故 tasks.json 的 `run: manager` 用空格形式 `-c ./cmd/manager/config.yaml --v 4`（pflag 原生支持，无 `=` 即无拆分点，全部 shell 免疫）。手动在 PowerShell 里跑时同样建议用空格形式；若用 `=` 形式必须加引号。仓库 `.vscode/settings.json` 已把 Windows 终端/任务默认 shell 钉到 PowerShell 7（`pwsh`，winget MSIX 安装）
- **MinIO 镜像**：Docker Hub/quay 的 `minio/minio:RELEASE.2024-01-16T16-07-38Z` 已下架且穿透镜像源拉不到；从 GitHub release 下载官方静态二进制 `minio.linux-amd64.RELEASE.2024-01-16T16-07-38Z`（带 sha256sum 校验），`FROM scratch` 自建并 tag 成 `minio/minio:RELEASE.2024-01-16T16-07-38Z`，compose 与 testcontainers 即按原名复用、无需 override。注意 `COPY --chmod=0755`：podman 远端构建在 Windows 上会丢可执行位，漏了会报 `crun: ... not executable`
- **mongo 镜像**：`mongo:7.0.0`（compose 用）与 `mongo:6`（material 集成测试用）Docker Hub 仍可正常拉取
- **2C/2G 机器注意**：`-p 1` 必须带，理由同上节

## 环境依赖型测试的约定

- `back/pkg/manager/mdb`：需要真实 MongoDB，环境变量 `TORESA_TEST_MONGO` 提供地址（如 `mongodb://root:root@127.0.0.1:27017`），未设置自动跳过
- `back/pkg/manager/services/sina`：需要本机浏览器驱动目录，`TORESA_TEST_DRIVE` 指向有效路径，未设置自动跳过
- 其余包（config/generation/screening/storage/openverse/material）用 testcontainers + httptest 假服务，任何环境可跑

**新增测试不得硬编码机器特定路径或主机地址**（docs/CODING_STANDARDS.md 规则），用 testcontainers 或上述环境变量开关。

## 前端本地冒烟

前端行为回归目前没有单测框架，真机验证用仓库内冒烟脚本 `web/scripts/smoke.py`（Playwright Python headless；本机未装时按开发机 Playwright 路径通过 `PYTHON=...` 覆盖）：

```bash
make dev                    # manager（9302），日志 tee 到 /tmp/toresa-manager.log
cd web && bun run dev       # vite dev（5173，直连 9302，无 proxy）
# 另一个终端，仓库根：
make smoke-web              # 等价于 cd web && $(PYTHON) scripts/smoke.py
```

- 覆盖：素材库（勾选/翻页清选/重查）、采集（空关键词校验）、已上架、全局流程日志、溯源详情与各页签、Agent 抽屉会话列表（只读）、登录→终审、设置与 API 目录（只读）。
- 管理区检查的账号密码缺省从 `back/cmd/manager/config.local.yaml` 的 `admin` 段读取，也可用 `TORESA_ADMIN_USER` / `TORESA_ADMIN_PASSWORD` 覆盖；缺省无凭据时跳过管理区。
- **只读约束**：脚本不保存任何设置（严禁 PUT agent settings，否则会覆盖已配置密钥）、不发送 agent 消息、不发起导出。需要看非法空态/错误态的场景另行手动验证。
- 冒烟不是 CI 门禁（CI 无浏览器依赖）；改 `web/src` 的自动检查仍是 `make test-web`，涉及交互/查询/轮询行为时补跑 `make smoke-web`。

## 长命令与测试锁（agent 会话经验）

- **前台命令约 180s 会被会话层强转后台**（显式设大 timeout 也不能完全避免）；后台任务的完成通知对子代理不触发，等待它必然停摆。标准恢复：停掉后台任务，**前台重跑**同一命令——`make test` / `make test-one` 的目录锁会让重跑排队等旧运行释放，幂等安全，不会双跑。
- **裸 `go test` 绕过目录锁**：与并发测试互杀（`-p 1` 与 Colima 资源见上文）；一律走 `make test` / `make test-one PKG=...`。
- **碰 `web/src` 的门禁含 eslint**：`cd web && bun run lint`（已并入 `make test-web`）。本地漏跑 lint 而只在 CI 红（如渲染期写 ref，`react-hooks/refs`）会白拖一轮——本地门禁与 CI web-build 保持同款。
- **收工前清场**：agent 会话结束前停掉自己布的监视器/后台任务（残留会反复吐空通知，干扰主会话）。
- **已知偶发 flake**（容器/资源竞争类，`-p 1` 下偶发 60s 级超时；单跑绿 = 环境抖动，重跑确认即可、不修；清单 2026-12-16）：`TestRefinementFailureAndRetry`、`TestRefinementValidation`、`TestDecisionPublishAndBrowse`、`TestRefinementAudioRegenerationWithACEStep`、`TestTriggerRefinementMediaTypeDefaults`、`TestCollectAudioPartialDownloadFailure`、`services/admin` 包偶发。429 类根因（测试装配共享限流桶）已由 #118 解耦根治，不再复发。

## AI 助手真实端点冒烟

自动化测试用 httptest 假服务驱动 agent 循环（行为平价验收，见 ADR-0008）；真实模型端点的手动冒烟按此清单执行（合并 agent 协议层改动后做一次）：

1. 起依赖与管理进程：`docker compose -f deploy/docker-compose.yml up -d`，然后 `go -C back run ./cmd/manager`（`back/cmd/manager/config.yaml` 默认参数即可）
2. 起前端：开发期 `cd web && bun run dev`（vite dev + CORS 放行）；或 `bun run build` 后把 `config.yaml` 的 `server.webRoot` 指向 `web/dist`，用 manager 同进程托管
3. 管理端登录 → 设置页：配置 agent 端点与密钥（保存即热生效；端点须 HTTPS，openai-go 仅 loopback 允许明文，见 ADR-0008）
4. 任意页面唤起右下角 AI 助手抽屉，逐项过：
   - **读工具直答**：问"查一下来源/浏览素材"类指令——不经确认卡直接执行并流式回复
   - **写工具确认卡**：让它建采集任务或触发改造批——必须先出确认卡，二次确认后才执行
   - **流式回复**：回复逐字出现，含工具调用期间的状态提示
   - **轮数护栏**：复杂多轮指令跑到上限时收到固定收尾文案，而非静默中断
5. 异常路径（可选）：把主端点地址改错触发失败——未开始流式输出时自动切备用端点；已输出后不再重跑

### AI 助手真机冒烟（假 LLM）

没有真实模型端点时，用 `back/cmd/devllm` 假服务器走通对话 + 确认卡全流程——覆盖对话 happy path 与确认卡（pending_confirm → 确认 → 收尾）的真机验证，补上 agent 协议层「仅有契约测试」的盲区（PR #110 Merge Danger 提到项）：

1. 起假 LLM：`go -C back run ./cmd/devllm`（默认监听 `127.0.0.1:9311`，`-addr` 可改）。剧本两轮：第 1 轮流式回一句确认前文案并发出 `create_collect_task` 工具调用（参数按 index 分片下发，最小必填集 `keyword` 取用户首条消息）；第 2 轮（检测到工具结果）流式回收尾文案「采集任务已创建…」
2. 起依赖与管理进程（同上清单第 1 步），管理端登录 → 设置页，把 agent 主端点指到假 LLM：`baseURL=http://127.0.0.1:9311/v1`、模型名任意、API key 任意（保存即热生效；loopback 明文放行，见 ADR-0008）
3. 业务端 AI 助手发消息（如「帮我采集晚霞照片」）→ 预期：先流式收到确认前文案，随后出 `pending_confirm` 确认卡
4. 确认 → 真实执行 `create_collect_task`（keyword = 首条消息文本，会真调 Openverse 检索；只想过流程可取消）→ 第 2 轮收到收尾文案「采集任务已创建…」

devllm 的 tool_call 参数分片形态已用 openai-go v3 流式探针验证：聚合出的 `create_collect_task` 调用名与参数 JSON 完整（ADK openaimodel 的流式聚合走同一路径）。devllm 是纯开发工具，不进任何生产部署路径。

## 代码陷阱备忘

- **TanStack Query 的 `placeholderData` / `keepPreviousData` 只在 `pending` 阶段生效**：新 query key 请求失败时 `data` 会变成 `undefined`，旧列表/网格会瞬间清空。需要「查询失败保留上次成功数据」时用 `web/src/queries/keepLastData.ts` 包装（错误仍由 `query.error` 呈现），不要只依赖 `keepPreviousData`。
- **轮询的「终态即停」依赖数据刷新**：`refetchInterval` 的停止条件读的是当前查询缓存；若终态来自上游查询（如溯源页日志轮询依赖 trace 里的任务状态），上游查询也必须随任务进行中刷新，否则轮询永远停不下来。
- **mongo-driver 全局设置了 `BSONOptions{UseJSONStructTags: true}`**：缺 bson tag 时回退 json tag；但 `mdb/items.go` 的模型一律显式写 bson tag，新模型照做（`_id` 字段命名 `Id_`）
- **内联（inline）bson 结构体中不得出现与被内联结构体重复的 key**：驱动静默取外层字段，另一方永远是零值（见 docs/CODING_STANDARDS.md）
- **errcode**：新增错误码后运行 `go -C back generate ./...` 重新生成 stringer；service 返回的错误必须是 `errcode.ErrCode` 才能被 gin 中间件映射为对应 HTTP 状态码。errcode 常量**不要写 linecomment 充当文案**（会改变 `String()` 输出、漂移翻译键）；新增错误码须同步补 `back/pkg/manager/utils/lang/locales/{zh,en}.json`（有单测覆盖强制），用户文案见 ADR-0009
- **Go 工具二进制装在 `~/work/go/bin`（GOBIN 非默认 `~/go/bin`）**：stringer、swag 等装到那里，不在 PATH 时用 `PATH=$PATH:$(go env GOPATH)/bin` 调用；CI 里 `go install` 后同样拼 PATH
- **mdb `GetCollection` 每次调用会 Ping**：在服务构造期缓存 collection（见 sina/material service），不要在请求路径反复调用
- Openverse 采集器注意：匿名 `page_size≤20`、单 query 总可见结果 ≤240 条，需要多关键词/多许可分桶而非深翻页（详见 `docs/integrations/openverse.md`）

## VSCode

`.vscode/` 已配置一键 run/debug（launch.json）与常用任务（tasks.json，含带环境变量的测试任务），装 Go 扩展（gopls + dlv）即用。

## CI

`.github/workflows/ci.yml`：`go build ./...` + `go vet ./...` + gofmt 检查 + `go test -p 1 ./...`（testcontainers 用 runner 自带 Docker），另有独立 `web-build` job（`bun install --frozen-lockfile && bun run check:locales && bun run build`，语言包键位校验见 ADR-0009）；build-test 还会重新生成 OpenAPI spec 并 diff（改 handler 注解后跑 `make openapi`，否则 CI 红）。本地完整等价入口：`make check`（= `fmt` + `test` + `test-web`）。推送与 PR 均触发。
