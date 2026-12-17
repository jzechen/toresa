# Toresa

[English](README.md) | 简体中文

[![License](https://img.shields.io/badge/License-Apache_2.0-blue.svg)](LICENSE)

Toresa 是一个 AI 素材再造平台：从开放许可的来源采集素材，经 AI 改造后产出全新的、可供非商用/开源场景使用的素材，全程保留从源素材到上架作品的完整谱系。

## 核心能力

- **开放采集** — 按关键词与许可范围向 Openverse、NASA Image and Video Library、Internet Archive、Wikimedia Commons、Poly Haven 发起采集任务；自有素材直接上传同样是合法来源。
- **AI 改造** — 特征描述驱动的再生成与跨模态变换：图像/音频 remix、图生 3D、语音克隆；每次改造尝试独立留存特征描述与变体。
- **质检门禁** — 评分模型自动初筛 + 人工终审；感知指纹与音频指纹识别内容雷同。
- **谱系与导出** — 每件上架素材都带着完整派生关系（源素材 → 特征描述 → 改造尝试 → 审核裁决）；批量导出按谱系打包阶段产物、清单与流程日志。
- **AI 助手** — 对话式驱动采集与改造，有成本的动作先出确认卡再执行。

## 技术栈

- **后端**（`back/`）：Go 1.27 + Gin HTTP API（OpenAPI 见 [`docs/openapi.json`](docs/openapi.json)），MongoDB + MinIO 对象存储。
- **前端**（`web/`，"toresa-shop"）：React 18 + Vite + Tailwind CSS 4（Radix UI），单应用同时承载业务端与管理端，中英双语。
- **仓库结构**：`back/` Go 模块 · `web/` 前端 · `deploy/` compose 编排 · `docs/` 规格、ADR 与集成文档。

## 快速开始

依赖：Go 1.27+、Bun 1.4+、Docker（或 Colima / Podman）。

```bash
# 1. 环境自检，然后启动 MongoDB (27017) + MinIO (9000/9001)
go -C back run ./cmd/envcheck
docker compose -f deploy/docker-compose.yml up -d

# 2. 启动 manager（默认配置连接 127.0.0.1:27017 的 MongoDB）
make dev    # 或：cd back && go run ./cmd/manager -c ./cmd/manager/config.yaml --v 4

# 3. 启动前端 dev server
cd web && bun install && bun run dev
```

生产部署把 manager 配置里的 `server.webRoot` 指向 `web/dist`，由 manager 同进程托管前端构建产物——见 [docs/deployment.md](docs/deployment.md)。

## 开发

| 命令 | 用途 |
| --- | --- |
| `make check` | 推送/合并前完整门禁：gofmt + Go 测试 + 前端 lint/build |
| `make test-one PKG=./pkg/...` | 定向跑单个 Go 包测试（与全量共用串行测试锁） |
| `make dev` | 启动 manager，日志 tee 到 `/tmp/toresa-manager.log` |
| `make openapi` | 从 handler 注解重新生成 OpenAPI spec（CI 校验新鲜度） |

Go 测试经 testcontainers 跑真实容器（资源受限的 Docker 上必须 `-p 1`）；Colima / Windows+Podman 细节见 [docs/development.md](docs/development.md)。

## 文档

- [GLOSSARY.md](GLOSSARY.md) — 领域词汇表（采集、改造、谱系……）
- [docs/development.md](docs/development.md) — 开发环境、容器依赖、测试约定
- [docs/deployment.md](docs/deployment.md) — 部署指南
- [docs/adr/](docs/adr/) — 架构决策记录
- [docs/openapi.json](docs/openapi.json) — 后端全部 HTTP 端点

## 许可证

[Apache-2.0](LICENSE)
