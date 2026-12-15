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

Dev/CI environment & container deps (macOS Colima, **Windows+Podman**, testcontainers env vars, archived MinIO image), env doctor (`go run ./cmd/envcheck`), trap list (BSON tags, errcode mapping): `docs/development.md`.

### External integrations

Openverse API verified facts (auth, rate limits, ToS): `docs/integrations/openverse.md`.
