# Windows 同机部署（manager + MongoDB + MinIO 容器 / 推理服务原生 GPU）

> 目标机器：Windows，32GB RAM / 8GB VRAM（NVIDIA）。
> 拓扑：**manager、MongoDB、MinIO 跑 Podman 容器**（开机自启）；**ComfyUI（生图）、ACE-Step（音乐/音效）、GPT-SoVITS（TTS）原生 Windows 跑 GPU**（手动拉起）。
> 方案依据：地图 [本地模型替代 toresa 生成链路](https://github.com/jzechen/toresa/issues/58) 与设计票 #62；选型依据 #59/#60。

## 1. 端口总表

| 服务 | 地址 | 形态 | 探活 |
|---|---|---|---|
| manager | `0.0.0.0:9302` | 容器（Containerfile + compose 服务 + `/healthz`，运维基线已落地） | `curl -s http://127.0.0.1:9302/healthz`（compose healthcheck 同源） |
| MongoDB | `127.0.0.1:27017` | 容器，compose 自带 healthcheck | `docker compose ps` |
| MinIO | `127.0.0.1:9000`（API）/ `9001`（控制台） | 容器，scratch 自建镜像**无 healthcheck** | `curl -s -o /dev/null -w "%{http_code}" http://127.0.0.1:9000/minio/health/live` |
| ComfyUI | `127.0.0.1:8188` | 原生，便携包 v0.48.x | `curl -s http://127.0.0.1:8188/system_stats` |
| ACE-Step | `127.0.0.1:7865` | 原生，官方 Gradio | `curl -s http://127.0.0.1:7865/` |
| GPT-SoVITS | `127.0.0.1:9880` | 原生，官方 api_v2 | `curl -s http://127.0.0.1:9880/` |

三个推理服务**只听 127.0.0.1 回环**（ComfyUI 无内建鉴权，禁止 `--listen 0.0.0.0` 裸奔）。容器内的 manager 经 `host.containers.internal` 访问宿主机服务。

## 2. 启动顺序与自启策略

1. **开机自启（容器侧）**：登录后 `podman machine start` → `docker compose up -d`（mongo → MinIO → manager）。随登录启动项脚本化，见 `scripts/windows/README.md`。
2. **手动拉起（推理服务）**：`scripts/windows/` 下每服务一个 `.bat`。默认**不自启**；如需自启，按 `scripts/windows/README.md` 的计划任务说明自行注册。
3. manager 启动不依赖推理服务（任务触发时才调用），顺序无强约束；但**触发任务前请确认目标服务已拉起**。

## 3. 显存预算（8GB）

| 场景 | 常驻 | 说明 |
|---|---|---|
| 长期 | **GPT-SoVITS 唯一常驻** | 2–4GB，TTS 体积小，可承受常驻 |
| 换班 | ComfyUI ↔ ACE-Step **互斥** | 两者峰值均可吃满 8GB，**同时只跑一个**；Windows 无 per-process OOM killer，并行会拖死整机 |
| 过渡期 | 本地生图未上线前 ACE-Step 可常驻 | 生图仍走云端（ADR-0007）时显存压力小 |

GPU 互斥的执行层：manager 触发任务时检查「本地 GPU 池」是否已有 running 任务，占用则拒绝/排队（轻量实现落 #64/#65）；部署层面遵守「换班」纪律即可。

## 4. 本地服务不可用时的行为与恢复

- 触发任务**不做**连通性预检：服务未拉起时连接**立即**失败，每条源素材置 `refine_error`，不会空等超时；服务 hang 死由单请求 5 分钟超时兜底。
- 恢复操作：拉起对应服务（探活通过）→ 对同批 sourceIDs **重新触发改造任务**。幂等由变体 `(source_id, variant_no)` upsert + 残留变体清理保证，重跑安全。
- 无自动重试：任务终态只有 succeeded/failed，失败是显式信号。

## 5. Podman 容器侧步骤（Windows）

前置阅读 `docs/development.md` 的 Windows + Podman 节（hyperv machine、`DOCKER_HOST=npipe:////./pipe/podman-machine-default`、compose provider 等）。

日常启停用 `scripts/windows/container-up.bat` / `container-down.bat`（podman machine start → compose up/down，up 末尾自动探活 `/healthz`）；手动等价命令：

```powershell
podman machine start
docker compose up -d --build   # mongo + MinIO + manager（manager 首次启动 --build 构建镜像）
```

- **MinIO 镜像坑**：官方 scratch 镜像在 podman 远端构建会丢可执行位，Windows 侧本地 `FROM scratch` 自建归档镜像，步骤见 `docs/development.md`。
- **manager 配置**：容器内置 `config.yaml` 缺省值（工作目录 `/app`），容器侧覆盖经 bind mount `cmd/manager/config.local.yaml`（只读，深合并语义不变），不用环境变量（viper 未显式 BindEnv）。**首次部署必须先创建该文件（可为空文件）**——bind mount 对缺文件会建成目录导致 manager 起不来。容器内连 compose 服务名，最小覆盖样例：

  ```yaml
  mongo:
    addr: "mongodb://root:root@mongo:27017"
  storage:
    endpoint: "minio:9000"
  # 云端/本地 profile 的 apiKey、admin 引导密码等凭据也写在本文件（不进 git）；
  # baseURL 指宿主机推理服务时用 host.containers.internal，见 §7
  ```

- **manager 镜像**：仓库根 `Containerfile`（golang:1.27-alpine 构建 → alpine 运行，`CGO_ENABLED=0` 静态二进制）；仓库根 `.dockerignore` 已把 `*.local.yaml` 排除在构建上下文外，凭据不会进镜像。
- **healthcheck**：compose 引用 `GET /healthz`（无 JWT、不探测依赖，进程存活即 ok）；管理页可看健康状态 `docker compose ps`。

## 6. 推理服务安装要点

- **ComfyUI**：便携包 `ComfyUI_windows_portable_nvidia.7z`（固定 v0.48.x），解压即用；**不加任何 CLI flags**（默认 DynamicVRAM + async-offload 即最优），只在显存仍爆时加 `--lowvram` / `--vram-headroom 1.5`；安装目录避免中文与空格。详细坑清单见研究文档 `docs/integrations/local-image-gen.md`（research/local-image-gen 分支）。
- **ACE-Step**：官方 Gradio 服务，启动带 `--cpu_offload true --overlapped_decode true`；Windows 需 cu126 PyTorch + `triton-windows`。
- **GPT-SoVITS**：官方 Windows 一键整合包，跑 `api_v2.py`（HTTP + 流式）。

## 7. Provider Profile 配置样例

profile 存 MongoDB `settings` 集合，管理端 `GET/PUT /v1/collector/manager/admin/settings/generation` 保存即热生效；**按名字**被任务引用。容器内 baseURL 用 `host.containers.internal`：

| 名字 | type | adapter | baseURL | model |
|---|---|---|---|---|
| `qwen-omni-audio-caption` | caption | （空=OpenAI 兼容主干） | `https://dashscope.aliyuncs.com/compatible-mode/v1` | `qwen3.8-omni-flash` |
| `comfyui-local` | generate | `comfyui` | `http://host.containers.internal:8188` | FLUX.2-Klein 4B Distilled（workflow 内固定） |
| `ace-step-local` | generate | `ace-step` | `http://host.containers.internal:7865` | ACE-Step v1-3.5B |
| `gpt-sovits-local` | generate | `gpt-sovits` | `http://host.containers.internal:9880` | v2Pro/v5（api_v2 参数内指定） |

adapter 取值对应 manager 侧待实现的三个 Adapter（#64/#65/#82/#83）；配了 adapter 名但服务未实现时任务触发即报「未知 adapter」。

## 8. 与验收的关系

本文档为初版（#62）；端到端验收与部署文档定稿在 [#66](https://github.com/jzechen/toresa/issues/66) 收尾。

运维基线（#85）已在 macOS Colima（Docker 环境）实测通过：manager 容器内完整构建拉起（低内存宿主需 `-p 1` + `GOGC=30`，见 Containerfile 注释）、`/healthz` 返回 200、compose healthcheck 置 healthy、容器内经服务名连通 mongo/MinIO、经 `host.docker.internal`（Podman 即 `host.containers.internal`，文档与 profile 样例统一用后者）访问宿主机服务。**Windows + Podman 真机复验与开机自启实测归 #66 定稿。**
