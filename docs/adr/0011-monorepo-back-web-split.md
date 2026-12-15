# 仓库布局：前后端平级的 monorepo（`back/` + `web/`），部署物收进 `deploy/`

日期：2026-12-15。背景：仓库根目录长期混放 Go 后端（`cmd/`、`pkg/`、`go.mod`）、前端（`web/`）、部署物（`Containerfile`、`docker-compose.yml`、Windows 启停脚本）、散落的运行期数据目录（`account/`、`browser/`）与文档。根目录既是"源码入口"又是"部署入口"又是"数据落脚点"，读者无法一眼分清前后端边界。此布局事后调整成本高（涉及 Go 模块根、全部构建/CI/容器路径），故立此 ADR。

## 决定

- **前后端平级**：Go 后端整体收进 `back/`，与前端 `web/` 平级；`back/` 内保留 `cmd/`、`pkg/` 原结构。
- **模块根下沉、模块名不变**：`go.mod`/`go.sum` 移入 `back/`，但仍声明 `module github.com/jzechen/toresa`。物理模块根变为 `back/`，于是 `back/pkg/x` 恰好对应 `github.com/jzechen/toresa/pkg/x`——**85 个内部 import 全部零改动**。所有 `go`/`swag`/`gofmt` 调用改为在 `back/` 内执行（`go -C back ...`、`cd back && swag ...`、`gofmt -l back/pkg back/cmd`），CI 的 Go 步骤加 `working-directory: back`。
- **部署物收进 `deploy/`**：`Containerfile`、`docker-compose.yml`、Windows 启停脚本（原 `scripts/windows/` → `deploy/windows/`）统一放 `deploy/`。构建上下文仍取**仓库根**（compose 中 `context: ..`、`dockerfile: deploy/Containerfile`），因此 `.dockerignore` **必须留在仓库根**（它是"上下文根"的约定文件，BuildKit 的 `Containerfile.dockerignore` 在 Windows+Podman 上不保险）。
- **运行期数据目录留根**：`ref-audio/`、`data/`、`browser/` 等运行期目录留在仓库根并 gitignore；compose 从 `deploy/` 用 `../ref-audio` 回指根，避免生成数据混入部署源码目录、也避免换位置后本地数据"凭空丢失"。
- **根目录只留入口/约定文件**：`README.md`、`LICENSE`、`CLAUDE.md`（Claude Code 只认根）、`GLOSSARY.md`（单上下文词表约定根级）、`Makefile`（`make test/check` 约定入口）、`.gitignore`/`.dockerignore`（工具链根文件）。评审规则从根 `CODING_STANDARDS.md` 下沉到 `docs/CODING_STANDARDS.md`。
- **清掉散落数据**：`account/`（假 `email----password` 组合 + 微博 ID 草稿）、`browser/`（空壳）删除；`_legacy/`（`_` 前缀、被 `go build ./...` 忽略的旧爬虫）原地保留——它现已完全位于 `back/` 模块之外。

## 备选与否决理由

- **`go.mod` 留仓库根、源码放 `back/`**：会让每个 import 变成 `github.com/jzechen/toresa/back/...`，需重写全部 85 个 import，且 `go build ./...` 把 `_legacy` 一并纳入，风险大、收益无。
- **`web/` 改名 `front/`**：对仗好看，但 CI 的 `web-build` job、多篇 ADR/docs、GLOSSARY 已引用 `web/`，纯改名的噪声大于收益。前端名保持 `web/`。
- **构建上下文取 `back/`**：`.dockerignore` 可进 `back/`，但 Dockerfile 在 `deploy/` 属"上下文之外"，Windows+Podman 支持不稳（已踩平台差异坑），否决。
- **`.dockerignore` 搬进 `deploy/`**：同上，几乎全靠 BuildKit 专有命名，跨引擎不保险，否决。
- **部署物与构建物（Makefile）全部塞进 `deploy/`**：`Makefile` 是 `make test/check` 的约定入口，藏进 `deploy/` 反直觉，留根。

## Consequences

- **构建/调试入口带前缀**：开发者需在 `back/` 内跑 `go run`/`go test`/`go generate`，或从根用 `go -C back ...`；README、`docs/development.md`、`.vscode` tasks/launch 已同步。
- **容器命令带 `-f`**：`docker compose` / `podman compose` 需 `-f deploy/docker-compose.yml`；`.vscode` 的 `deps: up/down` 已改。
- **运行时工作目录**：`go -C back` 会把 cwd 切到 `back/`，manager 的相对 drive 路径（`browser`）随之落在 `back/browser/`（已 gitignore，开发期无碍）；如未来在意可改绝对路径或配置化。
- **文档路径刷新**：README、`docs/development.md`、`docs/deployment.md`、ADR-0008/0009、`docs/integrations/*`、`web` 源码注释、`_legacy/README.md` 中的 `cmd/`、`pkg/`、`scripts/windows/`、`CODING_STANDARDS.md` 引用已全量改到新路径。
- **`_legacy` 恢复路径**：若复活爬虫，目标是 `back/cmd/spider/` 与 `back/pkg/manager/scrapy_rules/`。
