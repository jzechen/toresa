# toresa

Go 后端在 `back/`（`back/cmd/manager`，可选的 `back/cmd/spider`），与前端 `web/` 平级。

## Agent skills

### Issue tracker

Issues are tracked in GitHub Issues (jzechen/toresa) via the `gh` CLI. See `docs/agents/issue-tracker.md`.

### Pull requests

PR 正文格式（Summary / Evidence / Merge Danger / Closes）与规则: `docs/agents/pr.md`.

### Triage labels

Default five-role vocabulary (`needs-triage`, `needs-info`, `ready-for-agent`, `ready-for-human`, `wontfix`). See `docs/agents/triage-labels.md`.

### Domain docs

Single-context layout: root `GLOSSARY.md` + `docs/adr/`. See `docs/agents/domain.md`.

### Development environment

Dev/CI environment & container deps (macOS Colima, **Windows+Podman**, testcontainers env vars, archived MinIO image), env doctor (`go run ./cmd/envcheck`), trap list (BSON tags, errcode mapping): `docs/development.md`. Dev server: `make dev`（日志 tee 到 `/tmp/toresa-manager.log`，agent 可读）.

### Backend API surface

后端全部 HTTP 端点与请求/响应 DTO：`docs/openapi.json`（实时也经 manager `/openapi.json`；CI 校验新鲜度）。盘点前后端接入缺口、核对前端 `web/src/api/` 调用面时先看这里，勿从路由源码重扫。

### Frontend

前端约定（状态分层、i18n、本地门禁与冒烟）见 `web/README.md`；功能 spec 见 `docs/specs/`；状态分层决策 ADR-0014。纯 `web/` 改动合并前门禁用 `make check-web`（`make dev` 起 manager，`cd web && bun run dev` 起前端，`make smoke-web` 跑只读冒烟）。

### External integrations

Openverse API verified facts (auth, rate limits, ToS): `docs/integrations/openverse.md`.
