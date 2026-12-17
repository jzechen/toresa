# Toresa

[简体中文](README.zh-CN.md) | English

[![License](https://img.shields.io/badge/License-Apache_2.0-blue.svg)](LICENSE)

An AI-powered asset re-creation platform: it collects openly licensed media from open sources, refines it with AI, and turns it into brand-new assets for non-commercial / open-source use — keeping the full lineage from raw source to published work.

## Highlights

- **Open collection** — keyword + license-scoped collection tasks against Openverse, NASA Image and Video Library, Internet Archive, Wikimedia Commons and Poly Haven; own uploads are a first-class source too.
- **AI refinement** — caption-driven regeneration and transforms across modalities: image & audio remix, image-to-3D, voice cloning; every attempt keeps its own captions and variants.
- **Quality gates** — automatic screening by a scoring model, then human final review; perceptual & audio fingerprints catch near-duplicate content.
- **Lineage & export** — every published asset carries its full derivation graph (source → caption → refinement attempts → review); batch export packages stage artifacts with manifests and process logs.
- **AI assistant** — conversational agent that drives collection and refinement from natural language, showing a confirmation card before any costly action.

## Tech stack

- **Backend** (`back/`): Go 1.27 + Gin HTTP API (OpenAPI spec in [`docs/openapi.json`](docs/openapi.json)), MongoDB, MinIO object storage.
- **Frontend** (`web/`, "toresa-shop"): React 18 + Vite + Tailwind CSS 4 (Radix UI) — one SPA serving both the shop and the admin console, Chinese/English i18n.
- **Repo layout**: `back/` Go module · `web/` frontend · `deploy/` compose files · `docs/` specs, ADRs and integrations.

## Quick start

Prerequisites: Go 1.27+, Bun 1.4+, Docker (or Colima / Podman).

```bash
# 1. Check the toolchain, then start MongoDB (27017) + MinIO (9000/9001)
go -C back run ./cmd/envcheck
docker compose -f deploy/docker-compose.yml up -d

# 2. Run the manager (default config expects MongoDB on 127.0.0.1:27017)
make dev    # or: cd back && go run ./cmd/manager -c ./cmd/manager/config.yaml --v 4

# 3. Run the frontend dev server
cd web && bun install && bun run dev
```

For production, point `server.webRoot` in the manager config at `web/dist` and the manager serves the built frontend from the same process — see [docs/deployment.md](docs/deployment.md).

## Development

| Command | Purpose |
| --- | --- |
| `make check` | Full pre-push gate: gofmt + Go tests + web lint/build |
| `make test-one PKG=./pkg/...` | Targeted Go package test (shares the serialized test lock) |
| `make dev` | Run manager, logs tee'd to `/tmp/toresa-manager.log` |
| `make openapi` | Regenerate the OpenAPI spec from handler annotations (CI checks freshness) |

Go tests run against real containers via testcontainers (`-p 1` required on resource-limited Docker); see [docs/development.md](docs/development.md) for Colima/Windows+Podman details.

## Documentation

- [GLOSSARY.md](GLOSSARY.md) — domain glossary (collection, refinement, lineage, …)
- [docs/development.md](docs/development.md) — dev environment, containers, test conventions
- [docs/deployment.md](docs/deployment.md) — deployment guide
- [docs/adr/](docs/adr/) — architecture decision records
- [docs/openapi.json](docs/openapi.json) — full HTTP API surface

## License

[Apache-2.0](LICENSE)
