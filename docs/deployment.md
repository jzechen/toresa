# Windows 同机部署（manager + MongoDB + MinIO 容器 / 推理服务原生 GPU）

> 目标机器：Windows，32GB RAM / 8GB VRAM（NVIDIA）。
> 拓扑：**manager、MongoDB、MinIO 跑 Podman 容器**（开机自启）；**ComfyUI（生图）、ACE-Step（音乐/音效）、GPT-SoVITS（TTS）原生 Windows 跑 GPU**（手动拉起）。
> 方案依据：地图 [本地模型替代 toresa 生成链路](https://github.com/jzechen/toresa/issues/58) 与设计票 #62；选型依据 #59/#60。

## 0. 从零到跑通路线图

1. **装 Podman 与环境**（§5 前置）：`docs/development.md` Windows + Podman 节。
2. **拉起容器栈**（§5）：clone 仓库 → 建 `config.local.yaml`（可先空文件）→ `deploy/windows/container-up.bat` → `/healthz` 探活通过。
3. **装推理服务**（§6）：GPT-SoVITS 整合包（常驻）→ ComfyUI 便携包 + 模型权重 → ACE-Step（与 ComfyUI 换班，可后装）。
4. **配置 Profile 与管理员**（§7）：`config.local.yaml` 补 apiKey/admin 引导 → 管理端登录 → PUT settings 配置 4 个 profile。
5. **端到端验收**（§8）：生图链路（采集→改造→初筛→待审）+ 音频链路（t2a/a2a/TTS）+ 吞吐实测记录。
6. **视频/3D 链路增量**（§3/§6.2/§7/§8.5，#68 已实现待真机验证）：ComfyUI 补视频/3D 权重 → `config.local.yaml` 覆盖 `sources:`（可缺省）→ PUT settings 补 video-caption/视频/3D profile 与 `screening.video`/`screening.model` → 按 §8.6 真机 runbook 冒烟（NASA 采集单 → t2v 一条 → 图生 3D 一条）。
7. 回填实测数字到本文档与选型研究文档（#66/#76 定稿收尾）。

## 1. 端口总表

| 服务 | 地址 | 形态 | 探活 |
|---|---|---|---|
| manager | `0.0.0.0:9302` | 容器（Containerfile + compose 服务 + `/healthz`，运维基线已落地） | `curl -s http://127.0.0.1:9302/healthz`（compose healthcheck 同源） |
| MongoDB | `127.0.0.1:27017` | 容器，compose 自带 healthcheck | `docker compose -f deploy/docker-compose.yml ps` |
| MinIO | `127.0.0.1:9000`（API）/ `9001`（控制台） | 容器，scratch 自建镜像**无 healthcheck** | `curl -s -o /dev/null -w "%{http_code}" http://127.0.0.1:9000/minio/health/live` |
| ComfyUI | `127.0.0.1:8188` | 原生，便携包 v0.48.x | `curl -s http://127.0.0.1:8188/system_stats` |
| ACE-Step | `127.0.0.1:7865` | 原生，官方 Gradio | `curl -s http://127.0.0.1:7865/` |
| GPT-SoVITS | `127.0.0.1:9880` | 原生，官方 api_v2 | `curl -s http://127.0.0.1:9880/` |

三个推理服务**只听 127.0.0.1 回环**（ComfyUI 无内建鉴权，禁止 `--listen 0.0.0.0` 裸奔）。容器内的 manager 经 `host.containers.internal` 访问宿主机服务。

## 2. 启动顺序与自启策略

1. **开机自启（容器侧）**：登录后 `podman machine start` → `docker compose -f deploy/docker-compose.yml up -d`（mongo → MinIO → manager）。随登录启动项脚本化，见 `deploy/windows/README.md`。
2. **手动拉起（推理服务）**：`deploy/windows/` 下每服务一个 `.bat`。默认**不自启**；如需自启，按 `deploy/windows/README.md` 的计划任务说明自行注册。
3. manager 启动不依赖推理服务（任务触发时才调用），顺序无强约束；但**触发任务前请确认目标服务已拉起**。

## 3. 显存预算（8GB）

| 场景 | 常驻 | 说明 |
|---|---|---|
| 长期 | **GPT-SoVITS 唯一常驻** | 2–4GB，TTS 体积小，可承受常驻 |
| 换班 | comfyui 域 ↔ ace-step 域 **互斥**（ADR-0010 域化） | 两者峰值均可吃满 8GB，**同时只跑一个**；Windows 无 per-process OOM killer，并行会拖死整机 |
| 过渡期 | 本地生图未上线前 ACE-Step 可常驻 | 生图仍走云端（ADR-0007）时显存压力小 |

GPU 互斥的执行层（ADR-0010，#89 落地）：**按模态域分槽**——生图/视频/3D 同走 ComfyUI 单实例，归 `comfyui` 域（域内**不互斥**，并发提交入 ComfyUI 自身任务队列，等待上限由各 profile 的 `waitTimeout` 覆盖排队耗时；视频/3D profile 配 1800–3600 秒）；音乐/音效归 `ace-step` 域。**域与域之间互斥**：目标域被另一域占用时任务触发即拒（HTTP 409），任务终态释放。常驻的 GPT-SoVITS 与云端 profile 不经域槽。部署层面纪律不变：ComfyUI 与 ACE-Step 同时只拉起一个。

## 4. 本地服务不可用时的行为与恢复

- 触发任务**不做**连通性预检：服务未拉起时连接**立即**失败，每条源素材置 `refine_error`，不会空等超时；服务 hang 死由单请求 5 分钟超时兜底。
- 恢复操作：拉起对应服务（探活通过）→ 对同批 sourceIDs **重新触发改造任务**。幂等由变体 `(source_id, variant_no)` upsert + 残留变体清理保证，重跑安全。
- 无自动重试：任务终态只有 succeeded/failed，失败是显式信号。

## 5. Podman 容器侧步骤（Windows）

前置阅读 `docs/development.md` 的 Windows + Podman 节（hyperv machine、`DOCKER_HOST=npipe:////./pipe/podman-machine-default`、compose provider 等）。

日常启停用 `deploy/windows/container-up.bat` / `deploy/windows/container-down.bat`（podman machine start → compose up/down，up 末尾自动探活 `/healthz`）；手动等价命令：

```powershell
podman machine start
docker compose -f deploy/docker-compose.yml up -d --build   # mongo + MinIO + manager（manager 首次启动 --build 构建镜像）
```

- **MinIO 镜像坑**：官方 scratch 镜像在 podman 远端构建会丢可执行位，Windows 侧本地 `FROM scratch` 自建归档镜像，步骤见 `docs/development.md`。
- **manager 配置**：容器内置 `config.yaml` 缺省值（工作目录 `/app`），容器侧覆盖经 bind mount `back/cmd/manager/config.local.yaml`（只读，深合并语义不变），不用环境变量（viper 未显式 BindEnv）。**首次部署必须先创建该文件（可为空文件）**——bind mount 对缺文件会建成目录导致 manager 起不来。容器内连 compose 服务名，最小覆盖样例：

  ```yaml
  mongo:
    addr: "mongodb://root:root@mongo:27017"
  storage:
    endpoint: "minio:9000"
  # 云端/本地 profile 的 apiKey、admin 引导密码等凭据也写在本文件（不进 git）；
  # baseURL 指宿主机推理服务时用 host.containers.internal，见 §7
  ```

- **manager 镜像**：`deploy/Containerfile`（golang:1.27-alpine 构建 → alpine 运行，`CGO_ENABLED=0` 静态二进制）；仓库根（构建上下文根）`.dockerignore` 已把 `*.local.yaml` 排除在构建上下文外，凭据不会进镜像。
- **healthcheck**：compose 引用 `GET /healthz`（无 JWT、不探测依赖，进程存活即 ok）；管理页可看健康状态 `docker compose -f deploy/docker-compose.yml ps`。

## 6. 推理服务安装（从零）

统一约束：安装目录**避免中文与空格**（如 `D:\ai\`）；NVIDIA 驱动装最新 Studio/GameReady 均可；三服务都只听 127.0.0.1。

### 6.1 GPT-SoVITS（TTS，唯一常驻，先装）

1. 下载官方 **Windows 一键整合包**（7z，v2Pro/v5 系列，[Releases 页](https://github.com/RVC-Boss/GPT-SoVITS/releases)），7-Zip 解压到 `D:\ai\GPT-SoVITS`。
2. 拉起：`deploy/windows/start-gpt-sovits.bat`（内部跑 `runtime\python.exe api_v2.py -a 127.0.0.1 -p 9880`，HTTP + 流式）。
3. 探活：`curl http://127.0.0.1:9880/`。首次调用会按请求参数加载 v2Pro/v5 底模，无独立下载步骤（整合包自带）。
4. **参考音频目录**：manager 容器写源音频到 bind mount 的 `仓库根\ref-audio\`（compose 已挂到容器 `/ref-audio`），GPT-SoVITS 直接读同一目录——profile 的 `refAudioRemote` 填该目录的 Windows 路径（如 `D:/toresa/ref-audio`），见 §7。

### 6.2 ComfyUI（生图）

1. 下载**便携包** `ComfyUI_windows_portable_nvidia.7z`（[v0.48.x release assets](https://github.com/Comfy-Org/ComfyUI/releases)，约 2GB），7-Zip 解压到 `D:\ai\ComfyUI_windows_portable`。无头 API 场景不用 Desktop 安装器。
2. 下载模型权重到 `ComfyUI\models\` 对应子目录（FLUX.2-Klein 4B Distilled 首选组合，均出自 Comfy-Org 官方发布）：
   - `diffusion_models/flux-2-klein-4b.safetensors`（7.75GB）
   - `text_encoders/qwen_3_4b_fp4_flux2.safetensors`（3.85GB，fp4 文本编码器——8GB 卡第一优先手段）
   - `vae/flux2-vae.safetensors`
   - 对照候选：`checkpoints/` 放 `z_image_turbo_int8_convrot.safetensors`（6.2GB，中文字渲染强时切换）
3. 拉起：`deploy/windows/start-comfyui.bat`（`python_embeded\python.exe main.py --port 8188`）。**不加任何 CLI flags**（默认 DynamicVRAM + async-offload 即最优）；只在显存仍爆时加 `--lowvram` / `--vram-headroom 1.5`；**不要装 GGUF 自定义节点**（原生量化快 2 倍+）。
4. 探活：`curl http://127.0.0.1:8188/system_stats`。
5. **视频/3D 权重增量（#68，已实现待真机验证）**：做视频/3D 链路前补装两组权重，与生图共用同一 ComfyUI 实例（换模态冷加载秒级~十余秒）：
   - 视频（#74，t2v/i2v）：主选 **Wan2.2 TI2V-5B**（ComfyUI 官方文档明示 8GB + native offloading，480P 级；样例 workflow 走 `CheckpointLoaderSimple`，权重放 `ComfyUI\models\checkpoints\`），VHS 视频节点（`VHS_LoadVideo`/`VHS_VideoCombine`）按 ComfyUI 社区 VHS 安装；
   - 3D（#75，图生 3D）：主选 **Hunyuan3D-2 shape-only / 2mini**（官方 6GB/5GB，ComfyUI 原生节点出 glb，workflow 须落 SaveGLB 类节点——adapter 只认 `.glb` 产物）；
   - 下载页与放置细节以 ComfyUI 官方教程为准，选型依据与 8GB 显存结论见研究文档（分支 `research/local-video-3d-models` 的 `docs/research/2026-12-14-local-video-3d-model-selection.md`）；workflow 模板样例直接取 `back/cmd/manager/config.yaml` 的 `comfyui-video` / `comfyui-3d` 注释段。**节点名/权重文件名均未经真机核对**（`comfyui-adapter.md` 真机核对项）。

### 6.3 ACE-Step（音乐/音效，与 ComfyUI 换班）

1. `git clone https://github.com/ACE-Step/ACE-Step` 到 `D:\ai\ACE-Step`，建 Python 3.10+ venv。
2. 装依赖：`pip install torch --index-url https://download.pytorch.org/whl/cu126`，再 `pip install -r requirements.txt`，最后 `pip install triton-windows`。
3. 首次启动自动从 HuggingFace 下载 v1-3.5B 权重（国内网络可设 `HF_ENDPOINT=https://hf-mirror.com`）。
4. 拉起：`deploy/windows/start-ace-step.bat`（`python app.py --port 7865 --cpu_offload true --overlapped_decode true`；入口文件名以所装版本官方 README 为准）。
5. 探活：`curl http://127.0.0.1:7865/`。**显存换班纪律**：与 ComfyUI 互斥，同时只跑一个（§3）。

### 6.4 各服务要点与坑的完整清单

见两份选型研究文档（分支 `research/local-image-gen` / `research/local-audio-gen`）：ComfyUI 版本策略与节点兼容、ACE-Step 显存优化、GPT-SoVITS RTF 基准等。Adapter 侧调用形状与 profile 字段的权威文档是 `docs/integrations/comfyui-adapter.md` / `ace-step-adapter.md` / `gpt-sovits-adapter.md`（均已入库）。

## 7. Provider Profile 配置样例

profile 存 MongoDB `settings` 集合，管理端 `GET/PUT /v1/collector/manager/admin/settings/generation` 保存即热生效；**按名字**被任务引用。容器内 baseURL 用 `host.containers.internal`：

| 名字 | type | adapter | baseURL | model |
|---|---|---|---|---|
| `qwen-vl-caption` | caption | （空=OpenAI 兼容主干） | `https://dashscope.aliyuncs.com/compatible-mode/v1` | `qwen3-vl-plus` |
| `qwen-omni-audio-caption` | audio-caption | （空=OpenAI 兼容主干） | 同上 | `qwen3.8-omni-flash` |
| `aesthetic` | score | （空） | 同上 | `qwen3-vl-plus` |
| `comfyui-local` | generate | `comfyui` | `http://host.containers.internal:8188` | FLUX.2-Klein 4B Distilled（workflow 内固定） |
| `ace-step-local` | generate | `ace-step` | `http://host.containers.internal:7865` | ACE-Step v1-3.5B |
| `gpt-sovits-local` | generate | `gpt-sovits` | `http://host.containers.internal:9880` | v2Pro/v5（api_v2 参数内指定） |
| `qwen-vl-video-caption` | video-caption | （空=OpenAI 兼容主干） | `https://dashscope.aliyuncs.com/compatible-mode/v1` | `qwen3-vl-plus` |
| `comfyui-video` | generate | `comfyui` | `http://host.containers.internal:8188` | Wan2.2 TI2V-5B（workflow 内固定） |
| `comfyui-3d` | generate | `comfyui` | `http://host.containers.internal:8188` | Hunyuan3D-2 shape-only / 2mini（workflow 内固定） |

各 Adapter 的专属字段与调用协议见对应 adapter 文档（均已入库）：`comfyui` 必配 `workflow` 模板（占位符注入，样例见 `docs/integrations/comfyui-adapter.md`；视频/3D profile 的完整注释态样例在 `back/cmd/manager/config.yaml`）；`gpt-sovits` 必配 `refAudioDir`（固定 `/ref-audio`，compose 已挂）+ `refAudioRemote`（宿主目录 Windows 路径，§6.1）；`ace-step` 无专属字段。配了 adapter 名但服务未拉起时任务触发即连接失败（§4 恢复语义）。

视频/3D 链路的增量配置（#68，已实现待真机验证）：

- **`sources:` 配置段（#73 采集源）**：`config.yaml` 顶级段，四源（NASA / Internet Archive / Wikimedia Commons / Poly Haven）共用；**全部字段有可用缺省**（UA `toresa-collector/0.1`、客户端自限速 1 req/s、pageSize 20、单文件下载上限 200MiB），`config.local.yaml` 不覆盖即可跑，仅 UA/限速/下载上限/源地址需改时才写。此段走配置文件而非 settings 集合，改动需重启 manager 容器。
- **视频描述腿**：`video-caption` 型 profile（上表 `qwen-vl-video-caption`），视频按 `video_url`（data URI 内嵌 base64，载荷上限原始约 30 MiB）下发 qwen-vl 系——该形态**仅 fake 验证、待真机核对**（`comfyui-adapter.md` 真机核对项 4）。
- **初筛开关**：`generation.screening.video`（容器规则 + 云端 vl 打分；抽帧指纹判重 v1 缺席）与 `generation.screening.model`（规则层 + glb 快照 vl 打分；无指纹判重）——profile 留空表示该模态初筛整体关闭，变体直接进待审；建议验收阶段先关闭（减少云端调用量），链路通了再开。样例见 `config.yaml` 注释段。

## 8. 端到端验收（#66 runbook）

验收目标：真实源素材（图片 + 音频各一）经本地模型走完 **采集→改造→初筛→待审** 全链路，记录吞吐实测。以下 base 地址 `MG=http://127.0.0.1:9302`；素材域端点匿名，管理端先登录取 JWT。

### 8.1 管理员与 Profile 配置

```bash
MG=http://127.0.0.1:9302
# 1) admin 引导：config.local.yaml 的 admin.password 首启时落库（之后以库内为准）
# 2) 登录取 JWT
curl -s -X POST $MG/v1/collector/manager/admin/auth/login \
  -H 'Content-Type: application/json' -d '{"username":"admin","password":"<密码>"}'
# 3) PUT settings/generation 配 §7 的 6 个 profile（comfyui-local 的 workflow 模板
#    从 docs/integrations/comfyui-adapter.md 样例整段粘贴；GET 可先看当前值）
```

### 8.2 生图链路（采集 → comfyui-local → 初筛 → 待审）

```bash
# 1) 采集 1 页真实图片（Openverse，keyword 按业务定）
curl -s -X POST $MG/v1/collector/manager/material/collections \
  -H 'Content-Type: application/json' \
  -d '{"keyword":"textile pattern","mediaType":"image","pages":1}'
# 2) 轮询至 succeeded，取入库 sourceID（命中入库数 > 0）
curl -s $MG/v1/collector/manager/material/collections/<taskID>
# 3) 触发本地生图改造（comfyui-local 需 ComfyUI 已拉起；variantCount 4）
curl -s -X POST $MG/v1/collector/manager/material/refinements \
  -H 'Content-Type: application/json' \
  -d '{"sourceIDs":["<sourceID>"],"mediaType":"image","mode":"regeneration","variantCount":4,"captionProfile":"qwen-vl-caption","generateProfile":"comfyui-local"}'
# 4) 轮询至终态，记录 done/succeeded/failed 与起止时间
curl -s $MG/v1/collector/manager/material/refinements/<taskID>
# 5) 待审确认（需 JWT）：变体在 review-queue 中可见
curl -s -H "Authorization: Bearer <JWT>" \
  "$MG/v1/collector/manager/material/review-queue?sourceID=<sourceID>"
```

### 8.3 音频链路

**t2a 再生成 + a2a 变换（ACE-Step）**：采集 audio 源素材（同 §8.2，`mediaType":"audio"`）→ 触发 `mediaType":"audio","mode":"regeneration","generateProfile":"ace-step-local"`（t2a）与 `"mode":"transform"`（a2a remix，caption 照跑驱动变换方向）→ 轮询 → review-queue 确认变体可试听（`GET /sources/{id}/file` 返回 audio 流）。**未拉 ACE-Step 时触发即失败**（§4），属预期行为。

**TTS 语音克隆（GPT-SoVITS）**：源语音走业务端上传（`POST /material/sources/upload`，multipart 字段 `file`，wav/mp3 ≤50MiB，license 自动记 own）→ 触发 `"mediaType":"audio","mode":"regeneration","generateProfile":"gpt-sovits-local"` → 变体 = 同源语音 × 同转写文本 × N 次克隆推理 → review-queue 试听。前提：`ref-audio/` 目录经 compose 挂载、`refAudioRemote` 指向宿主真实路径。

### 8.4 吞吐实测记录（对照「接受慢跑」预期）

| 项目 | 预期（选型估算） | 实测 | 记录 |
|---|---|---|---|
| FLUX.2-Klein 4 步单图 @8GB | 6~30s | 待实测 | #66 |
| 单批 160 图（20 源 × 8 变体） | 20~80 分钟 | 待实测 | #66 |
| ACE-Step t2a 单条（≤60s 音频） | 未估 | 待实测 | #66 |
| a2a remix 单条 | 未估 | 待实测 | #66 |
| GPT-SoVITS 克隆单条 | 未估 | 待实测 | #66 |

实测数字回填本表与两份选型研究文档的「置信度说明」节；若生图单图 >60s 硬约束超标，触发调度排队改造票（地图雾区「调度排队改造」）。

### 8.5 视频/3D 链路（#68，已实现待真机验证）

前置：§8.5 的 profile 与 `screening.video`/`screening.model` 按 §7 配好（验收期可先关初筛），ComfyUI 补视频/3D 权重（§6.2 第 5 步）后拉起。以下请求/响应形状已按代码与 fake 验证定稿，**真实端点行为以 §8.6 真机核对为准**；采集端点的 `source` 枚举 `openverse,nasa,archive,commons,polyhaven`，video 缺省 nasa（全库 PD 零许可歧义）、model 仅 polyhaven（全库 CC0）。

**视频采集 + t2v 再生成**：

```bash
# 1) 采集 1 页 NASA 视频（零鉴权，采集即下载入 MinIO，单文件 ≤ sources.maxDownloadBytes）
curl -s -X POST $MG/v1/collector/manager/material/collections \
  -H 'Content-Type: application/json' \
  -d '{"keyword":"jupiter","mediaType":"video","source":"nasa","pages":1}'
# 2) 轮询至 succeeded，取 video 型 sourceID
# 3) 触发 t2v（caption 腿走 video-caption profile；comfyui-video 需 ComfyUI 已拉起）
curl -s -X POST $MG/v1/collector/manager/material/refinements \
  -H 'Content-Type: application/json' \
  -d '{"sourceIDs":["<video sourceID>"],"mediaType":"video","mode":"regeneration","captionProfile":"qwen-vl-video-caption","generateProfile":"comfyui-video","variantCount":4}'
# 4) 轮询至终态（视频分钟级，waitTimeout 1800 起步）；review-queue 确认变体可见可播放
```

**i2v 变换**：同上但 `"mode":"transform"`——源视频首帧 + caption 驱动（首帧抽取在 workflow 内 `VHS_LoadVideo` 完成，v1 不依赖 ffmpeg CLI）。**图生 3D**：先按 §8.2 采集/上传 image 源，再触发 `"mediaType":"model","mode":"transform","generateProfile":"comfyui-3d","variantCount":4"`——**无 captionProfile**（3D 源图直驱、无 caption 腿）；产物只认 `.glb`，快照 PNG 仅作初筛打分输入；web 终审经 model-viewer 交互式加载。

时长约束（≤5s 480P 级）由 workflow 模板保证，`screening.video.maxDurationMs`（缺省建议 8000）只做事后兜底淘汰。域语义提醒：视频/3D 与生图同在 `comfyui` 域，域内排队入 ComfyUI 队列；ACE-Step 未拉起时无冲突，反之触发视频任务前确认 ComfyUI 已拉起且 ACE-Step 已停（§3 换班纪律）。

### 8.6 真机验收 runbook（#76 剩余人工步骤）

以下全部依赖用户 Windows 8GB GPU 真机，**代码侧已实现待验证**，本文档不预填任何实测数字。

**(a) 冒烟顺序（从最省事到最贵）**：

1. **NASA 视频采集单**（零鉴权零许可歧义，先验采集链路）：§8.5 第 1–2 步，确认 savedCount > 0、MinIO 桶内有视频对象、源素材三要素齐全；
2. **t2v 一条**（验 caption + 生成 + 初筛 + 待审）：§8.5 全流程，单条 variantCount 取下限 4、pages 取 1 控批量；
3. **图生 3D 一条**（验上传腿 + glb 产物 + model-viewer 终审）：§8.5 图生 3D 流程。
4. i2v（transform）与 archive/commons/polyhaven 三源在 1–3 通后再补（依赖真机核对项清账）。

**(b) 真机核对项指针**（fake 验证 ≠ 已验证，逐条清账后勾掉）：

- `docs/integrations/comfyui-adapter.md` 两节核对项：视频链路节（`/upload/image` 形状、`${source}` 引用值、VHS 产物键名、`video_url` 内嵌 base64 接受度、i2v 首帧）与图生 3D 节（Hunyuan3D 产物键名、SaveGLB 节点记录、glb 体积分布、3D 单张耗时）；
- `docs/integrations/cc-video-3d-sources.md` 末节「真机核对项」：NASA 码率清单/page_size 上限、IA `/download` 302 跟随、Commons `gsroffset` 翻页与 LicenseShortName 值域、**Poly Haven `include` 键名形态**（假设项，若不符需适配 zip 成员路径）。

**(c) 吞吐实测记录**（回填 §8.4 表格同款口径）：

| 项目 | 要记录什么 | 预期（选型估算） | 实测 |
|---|---|---|---|
| 视频 t2v 单段（≤5s 480P） | 每段墙钟耗时（分钟级）；批内多段时记录排队占比（waitTimeout 1800–3600 是否够） | 5–15 分钟/段（#69 估） | 待实测 |
| i2v 单段 | 同上 + 首帧抽取是否正确 | 未估 | 待实测 |
| 3D 图生单件 | 单件墙钟耗时 + glb 体积分布（核对 200MiB 下载限界与 `screening.model.maxFileMB`） | 未估 | 待实测 |
| 采集单 | NASA 单页 savedCount、下载耗时、四源 1 req/s 限速下单页实际时长 | 未估 | 待实测 |

**(d) 云端兜底手动切换验证（ADR-0010 v1：零代码、profile 名即开关）**：

1. 记录本地 profile 正常产出（步骤 2/3 的变体）作为对照；
2. 停掉 ComfyUI（`container` 侧不动），对同批 sourceIDs 重新触发改造、`generateProfile` 换云端同类型 profile（视频/3D 云端兜底 v1 未接入专用云源，仅验证切换机制本身可用——生图用 `wanx-generate`、音频用既有云端 profile）；
3. 确认：本地不可达时任务**触发即失败不空等**（§4 语义）；换云端 profile 后重触发成功且幂等（变体按 `(source_id, variant_no)` 覆盖）；
4. 恢复：拉起 ComfyUI → 换回本地 profile 重触发；期间 ace-step 域任务在 ComfyUI 停止窗口内可正常运行（域槽已释放）。

## 9. 与验收的关系

本文档随 [#66](https://github.com/jzechen/toresa/issues/66) 定稿：§0 路线图、§6 从零安装、§8 端到端 runbook 为本次新增；§8.4 吞吐表待 Windows 真机实测后回填。

视频/3D 链路增量（§0 第 6 步、§3 域化互斥、§6.2 第 5 步、§7 增量配置、§8.5/§8.6）随 [#68](https://github.com/jzechen/toresa/issues/68) 伞下 #73/#74/#75/#89 落地并入本文档，**口径为「已实现待真机验证」**：冒烟顺序、核对项清账、吞吐实测与云端兜底切换验证按 §8.6 runbook 在 Windows 真机执行，结果记录在 [#76](https://github.com/jzechen/toresa/issues/76)。
