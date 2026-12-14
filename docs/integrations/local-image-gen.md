# 本地生图模型与框架选型（8GB VRAM Windows 机器）

> 调研背景：issue #59，2026-12，来源均为官方文档/GitHub/模型卡。
> 本文档回答：在 Windows 原生 + 32GB RAM + 8GB VRAM（RTX 3060Ti/4060 级）机器上，为 toresa 的「caption 再生成改造」（ADR 0003）选择本地生图模型与推理框架，硬约束为**单图 ≤60s**。

## TL;DR 推荐组合

| 顺位 | 组合 | 单图耗时 @8GB（估算） | 依据 |
|---|---|---|---|
| **首选** | **ComfyUI（Windows 便携包）+ FLUX.2-Klein 4B Distilled（4 步，Apache-2.0）** | **6–20s**（估算） | 官方教程：5090 上 1.2s、占用 8.4GB；按 5090→4060 折算 6~10 倍（见「置信度说明」） |
| 并列首选 | ComfyUI + Z-Image Turbo（8 步，Apache-2.0，阿里通义） | 10–30s（估算） | 官方教程：16GB 级显卡可跑；int8/nvfp4 版 4.5–6.2GB 可近乎全进显存 |
| 保底 | ComfyUI + SDXL-Lightning 4 步（或 SDXL base 25~30 步，OpenRAIL++） | 2–8s / 18–30s（估算） | ByteDance 官方卡：1024px、CFG 0；SDXL 为最成熟生态，后续可换社区微调底模 |

排除项：Flux.1-dev / SDXL-Turbo / DMD2 均为**非商业许可**，电商用途直接排除；Qwen-Image（20B）在 8GB 上无法满足 60s；A1111 与 Forge 已近乎停更，不建议新接入。

所有 8GB 卡上的秒数均为**估算**（官方 benchmark 只有 5090/4090D/H800 锚点），上线前必须实测，见文末「置信度说明」。

## 一、约束与判据

- 机器：Windows 原生（非 WSL）、32GB RAM、8GB VRAM、NVIDIA GPU（3060Ti/4060 级别）。与 toresa（Go + MongoDB）同机，推理服务原生 Windows 运行，toresa 经 Provider Profile HTTP 调用（ADR 0002）。
- 业务量：单批最多 160 张（4~8 变体 × ≤20 源素材），吞吐可慢跑，但**单图 ≤60s** 为硬约束（160 张 × 60s ≈ 2.7h/批的上限，慢跑可接受；× 20s ≈ 53min 更理想）。
- 用途：caption 驱动的**文生图变体**（非 img2img，ADR 0003），面向电商素材，要求 prompt 跟随度可接受、构图干净；素材常含中文文字场景，中文字渲染能力是加分项。
- 许可判据：商业电商用途，**必须排除非商业许可模型**（sai-nc-community、FLUX.1-dev non-commercial、CC BY-NC）。

## 二、模型层对比（8GB VRAM 可行性）

| 模型 | 参数/显存需求 | 推荐设置 | 质量 | 许可（商用） | 结论 |
|---|---|---|---|---|---|
| SD 1.5 | ~1B，fp16 约 2GB，8GB 富余 | 512px，20~30 步，CFG 7 | 文本渲染差、真实感弱（官方卡明示局限），依赖社区微调底模 | OpenRAIL-M | 可行但质量下限，仅作兜底 |
| SDXL base 1.0 | 3B 管线（UNet 2.6B），fp16 约 6.5GB+文本编码器，8GB 需少量 offload | 1024px，25~30 步 | 电商素材够用，生态最全（微调底模/LoRA/ControlNet） | OpenRAIL++ | **可行（保底）**，耗时是主要风险 |
| SDXL-Turbo | 同 SDXL | 1~4 步，CFG 0，**512px 为官方推荐** | 单步质量可、人像/文字有缺陷 | **sai-nc-community，商用需付费会员** | ❌ 许可排除 |
| SDXL-Lightning | 同 SDXL | 2/4/8 步，CFG 0，1024px；euler + sgm_uniform | 官方称"few steps 高质量"，社区反馈略软（估算） | OpenRAIL++ | **可行（保底）** |
| DMD2 (SDXL) | 同 SDXL | 1/4 步，CFG 0 | 学术蒸馏，质量好 | **CC BY-NC 4.0** | ❌ 许可排除 |
| Flux.1-schnell | 12B；fp8 单文件版 + T5 fp8 可跑，GGUF Q4_0 6.8GB | 1~4 步，CFG 0 | prompt 跟随强、文字一般 | Apache 2.0 | 可行但 12B 在 8GB 需重度 offload，耗时风险（见下） |
| Flux.1-dev | 12B，GGUF Q4_K_S 6.8GB / fp8 12GB+ | 20~28 步，guidance 3.5 | 同上更强 | **non-commercial**（city96 卡明示量化版沿用） | ❌ 许可排除 |
| **FLUX.2-Klein 4B Distilled** | 7.75GB 权重 + Qwen3-4B 文本编码器（fp4 版 3.85GB）；官方实测**占用 8.4GB**（5090） | 4 步蒸馏 | Flux 血统，官方称端到端约 1 秒级（5090），编辑/T2I 一体 | **Apache 2.0** | **首选** |
| Z-Image Turbo | 6B S3-DiT；bf16 12.3GB / **int8 6.2GB / nvfp4 4.5GB**；文本编码器 Qwen3-4B fp8 5.6GB / fp4 3.5GB | 8 步（蒸馏内置），res_multistep + simple | 官方称照片级真实感、**中英双语文字渲染强** | Apache 2.0 | **并列首选** |
| Qwen-Image / 2512 | **20B**；fp8 20.4GB，GGUF 最小 Q2_K 也要 7GB | 50 步；Lightning 8 步 LoRA 可加速 | 顶级（文字渲染极强） | Apache 2.0 | ❌ 8GB 不现实（官方 4090D fp8 都要 71~94s/张） |
| Qwen-Image-2.1 | 20B；int8_convrot + Turbo 8 步蒸馏 | 8 步，CFG 1 | 官方教程称 5090 @1MP 约 0.3s/it | open-weight（未在教程页写明） | 高风险备选：8GB 上权重流式 offload 占主导，耗时区间宽（置信度低） |
| SD 3.5 Medium | 2B MMDiT-X，NF4+offload 可塞进极小显存 | 40 步，CFG 4.5 | 中规中矩，生态一般 | Stability Community License（年收入 <$1M 商用免费） | 可行但 40 步偏慢，无优势 |

来源：
- SD1.5：https://huggingface.co/stable-diffusion-v1-5/stable-diffusion-v1-5
- SDXL：https://huggingface.co/stabilityai/stable-diffusion-xl-base-1.0
- SDXL-Turbo：https://huggingface.co/stabilityai/sdxl-turbo
- SDXL-Lightning：https://huggingface.co/ByteDance/SDXL-Lightning
- DMD2：https://huggingface.co/tianweiy/DMD2
- Flux.1-schnell：https://huggingface.co/black-forest-labs/FLUX.1-schnell
- Flux GGUF 尺寸与许可：https://huggingface.co/city96/FLUX.1-dev-gguf
- FLUX.2-Klein 官方教程（1.2s@5090、8.4GB）：https://docs.comfy.org/tutorials/flux/flux-2-klein
- FLUX.2-Klein 权重（Apache-2.0，7.75GB）：https://huggingface.co/black-forest-labs/FLUX.2-klein-4B 、https://huggingface.co/Comfy-Org/flux2-klein
- Z-Image Turbo 官方教程：https://docs.comfy.org/tutorials/image/z-image/z-image-turbo ；权重尺寸：https://huggingface.co/Comfy-Org/Z-Image-Turbo ；许可：https://huggingface.co/Tongyi-MAI/Z-Image-Turbo 与 https://github.com/Tongyi-MAI/Z-Image （Apache-2.0）
- Qwen-Image 教程含 4090D 官方 benchmark 表：https://docs.comfy.org/tutorials/image/qwen/qwen-image
- Qwen-Image GGUF 尺寸：https://huggingface.co/QuantStack/Qwen-Image-GGUF ；模型卡：https://huggingface.co/Qwen/Qwen-Image
- Qwen-Image-2.1（int8_convrot、Turbo 8 步、5090 s/it 数据）：https://docs.comfy.org/tutorials/image/qwen/qwen-image-2-1
- Qwen-Image-Lightning LoRA：https://huggingface.co/lightx2v/Qwen-Image-Lightning
- SD 3.5 Medium：https://huggingface.co/stabilityai/stable-diffusion-3.5-medium

### 单图耗时推算方式（估算，置信度标注见文末）

官方一手 benchmark 锚点只有三处：
1. FLUX.2-Klein 4B 蒸馏版：**~1.2s（5090，8.4GB 显存占用）**、base 版 ~17s（5090，9.2GB）——ComfyUI 官方教程页。
2. Qwen-Image fp8：**94s 首张 / 71s 复张；+Lightning 8 步 55s/34s（4090D 24GB）**——ComfyUI 官方教程页。
3. Qwen-Image-2.1：**~1MP ≈ 0.3 s/it、~12MP ≈ 6 s/it（5090）**——ComfyUI 官方教程页。
4. Z-Image Turbo：H800 "sub-second"（无消费级卡数据）——官方教程页。

4060/3060Ti 与 5090 的扩散模型算力/带宽差约 **6~10 倍**（估算：5090 显存带宽 ~1.8TB/s vs 4060 ~272GB/s，另叠加 fp16/fp8 计算差），据此折算并加上 8GB 下 offload/文本编码器回 CPU 的开销。**无任何官方一手 8GB 卡数字**；SDXL ~1.0–1.5 it/s @1024、SD1.5 ~6–10 it/s @512 的区间为社区经验值（估算，置信度中）。

## 三、框架层对比

| 维度 | ComfyUI | SD-WebUI (A1111) | Forge | SD.Next |
|---|---|---|---|---|
| 维护活跃度（截至 2026-12-14，gh API） | **极活跃**：v0.48.0（2026-12-09），push 至当日 | 近乎冻结：最后 release v1.10.1（2025-02 重发布），最后 push 2026-03 | **停更风险高**：最后 push 2025-07（约 17 个月前） | 活跃：push 至 2026-12-13 |
| Windows 原生安装 | ①官方 Desktop 安装器（exe，Win10+，自动装 Python/torch）②**便携包 7z**（`ComfyUI_windows_portable_nvidia.7z`，v0.48.0 约 2.0GB，解压即用）③comfy-cli ④手动（Python 3.12–3.14 + PyTorch ≥2.7 + cu130） | `sd.webui.zip` + `update.bat`/`run.bat`；或手动，**要求 Python 3.10.6**（新版不支持 torch） | 一键包 `.7z`（自带 git/python，CUDA 12.1 + torch 2.3.1） | `webui.bat`/`webui.ps1`；另有 launcher exe 全家桶 |
| 新模型支持（Flux.2/Z-Image/Qwen-Image-2.1） | **首发即支持**（官方教程模板直接可用） | 无（停在 SDXL 时代） | Flux NF4/GGUF 支持，之后停更 | 覆盖广（diffusers 底座），但新模型跟进速度不及 ComfyUI |
| 低显存优化 | DynamicVRAM 默认开启、`--async-offload` NVIDIA 默认开、`--lowvram`（文本编码器回 CPU）、`--vram-headroom`；支持量化模型与权重流式 | `--medvram`/`--medvram-sdxl`/`--lowvram`/`--lowram` | 低显存管理优于 A1111（GPU Weight 滑条/异步换出） | SDNQ 量化 + CPU/GPU offloading |
| API 形态 | **POST /prompt（提交 workflow API JSON）+ WS /ws（进度/结果，client_id 路由）+ GET /history/{prompt_id} + GET /view**；异步队列，天然适合批量 | `--api` 后 `/sdapi/v1/txt2img` 等，**同步**返回 base64；Swagger 见 `/docs`；`/progress`、`/interrupt` 轮询 | 兼容 A1111 API（官方状态表："Normal, but pending improved Flux support"） | `/sdapi/v1/*`（A1111 同名但 sampler 命名不互通），多数端点同步；`/progress` 轮询 + `/history/id=`；无 WebSocket |
| 程序化生成 workflow JSON | **支持**：节点图即 JSON（API 格式导出），Go 侧可程序化拼装/改参数 | 固定 REST 参数，无需 JSON | 同 A1111 | 同 A1111 风格 |
| 主要坑 | 自定义节点更新可能破坏 workflow 兼容（Desktop 有 build 快照缓解）；官方 README 明确建议**别加命令行 flags**（有损性能）、**别用 GGUF 节点**（原生量化快 2 倍+）；版本迭代快 | 停更、不支持新模型、Python 版本锁死 | 停更、Flux API 支持不完整 | 文档分散、复杂度最高、社区规模最小 |

来源：
- ComfyUI README（安装方式、4GB VRAM 声明、去 flags/去 GGUF 建议、Python 3.12–3.14）：https://github.com/comfyanonymous/ComfyUI
- ComfyUI 便携包资产（gh API，v0.48.0 assets 列表）：https://github.com/Comfy-Org/ComfyUI/releases/tag/v0.48.0
- ComfyUI Desktop 安装与数据目录（%LOCALAPPDATA%\Comfy-Desktop\…）：https://docs.comfy.org/installation/desktop/install
- ComfyUI API 官方文档（/prompt、/ws、/history、/view、client_id/prompt_id 语义）：https://docs.comfy.org/development/comfyui-server/api-examples
- ComfyUI VRAM 参数（cli_args.py 源码，--lowvram/--novram/--vram-headroom/--async-offload/DynamicVRAM）：https://github.com/comfyanonymous/ComfyUI/blob/master/comfy/cli_args.py
- A1111 README（安装、Python 3.10.6、4GB 显卡）：https://github.com/AUTOMATIC1111/stable-diffusion-webui ；API wiki（--api、/sdapi/v1/txt2img）：https://github.com/AUTOMATIC1111/stable-diffusion-webui/wiki/API ；VRAM 参数 wiki：https://github.com/AUTOMATIC1111/stable-diffusion-webui/wiki/Command-Line-Arguments-and-Settings
- Forge README（一键包、NF4/GGUF 原生支持、API 状态表）：https://github.com/lllyasviel/stable-diffusion-webui-forge
- SD.Next README（Windows 安装）：https://github.com/vladmandic/sdnext ；API 文档（/sdapi/v1、同步语义、无 WS）：https://vladmandic.github.io/sdnext-docs/API/
- 各仓库活跃度：`gh api repos/{owner}/{repo}` 与 releases（2026-12-14 查询）

## 四、模型 × 框架矩阵

| 模型 | ComfyUI | A1111 | Forge | SD.Next |
|---|---|---|---|---|
| SD 1.5 | ✅ 官方教程模板 | ✅ | ✅ | ✅ |
| SDXL / SDXL-Lightning | ✅ 原生 | ✅（--medvram-sdxl） | ✅ | ✅ |
| SDXL-Turbo / DMD2 | ✅（许可排除，仅列支持度） | ✅ | ✅ | ✅ |
| Flux.1-schnell fp8/GGUF | ✅ 官方 fp8 单文件模板 | ❌ | ✅ NF4/GGUF | ✅ |
| FLUX.2-Klein 4B | ✅ 官方教程 + 权重包 | ❌ | ❌ | 未证实 |
| Z-Image Turbo | ✅ 官方教程 + Comfy-Org 权重包 | ❌ | ❌ | 未证实 |
| Qwen-Image 系 | ✅（但 8GB 不可行） | ❌ | ❌ | 部分（diffusers） |
| SD 3.5 Medium | ✅ | ❌ | ❌（未列） | ✅（SDNQ 量化） |

结论：**只有 ComfyUI 同时覆盖全部候选新模型且有官方 workflow 模板**；A1111/Forge 无法跑 FLUX.2-Klein 与 Z-Image。

## 五、API 接入形态（toresa → 推理服务）

### 5.1 ComfyUI API（推荐）

最小可用的 text-to-image workflow API JSON（结构来自官方 api-examples 文档；提交到 `POST http://127.0.0.1:8188/prompt`）：

```json
{
  "prompt_id": "b3d2…uuid（Go 侧生成）",
  "client_id": "toresa-worker-1（WS 连接用的 uuid）",
  "prompt": {
    "4": { "class_type": "CheckpointLoaderSimple",
           "inputs": { "ckpt_name": "flux-2-klein-4b-fp8.safetensors" } },
    "6": { "class_type": "CLIPTextEncode",
           "inputs": { "text": "电商产品图：白色陶瓷咖啡杯，浅色木桌面，自然光，4k",
                       "clip": ["4", 1] } },
    "5": { "class_type": "EmptyLatentImage",
           "inputs": { "width": 1024, "height": 1024, "batch_size": 1 } },
    "3": { "class_type": "KSampler",
           "inputs": { "seed": 42, "steps": 4, "cfg": 1.0,
                       "sampler_name": "euler", "scheduler": "simple",
                       "denoise": 1,
                       "model": ["4", 0], "positive": ["6", 0],
                       "negative": ["6", 0], "latent_image": ["5", 0] } },
    "8": { "class_type": "VAEDecode",
           "inputs": { "samples": ["3", 0], "vae": ["4", 2] } },
    "9": { "class_type": "SaveImage",
           "inputs": { "filename_prefix": "toresa", "images": ["8", 0] } }
  }
}
```

Go 侧接入循环（官方文档推荐的模式 2）：

1. 启动时连 `ws://127.0.0.1:8188/ws?clientId={client_id}`，生成 UUID 作为 client_id；
2. `POST /prompt` 提交上面的 JSON（prompt_id 客户端生成）；
3. 等待 WS 文本帧 `{"type":"executing","data":{"node":null,"prompt_id":"…"}}` 表示该任务完成（WS 断线时退化为轮询 `GET /history/{prompt_id}`）；
4. 从 `/history/{prompt_id}` 的 `outputs` 里取 `images[].{filename,subfolder,type}`，再 `GET /view?filename=…&subfolder=…&type=…` 下载图片；
5. 160 张/批 = 逐张（或 batch_size>1）入队，ComfyUI 内部串行执行，Go 侧并发提交即可，注意单 GPU 上并发提交不提升吞吐。

### 5.2 OpenAI images 兼容协议是否现实？

**本地四大框架均无官方 OpenAI `/v1/images/generations` 兼容层**：ComfyUI 是 workflow-JSON 异步 API；A1111/Forge/SD.Next 是自有的 `/sdapi/v1` 同步 REST。唯一提供 OpenAI 格式 API 的 LocalAI 在 README 中标注 **Windows 支持为 experimental**，且生图后端与模型覆盖未经核实，不建议作为主干。

结论（与 ADR 0002 一致）：本地生图走 **ComfyUI 专用 Adapter**（REST 提交 + WS/轮询），从同一套 Provider Profile 读配置；OpenAI images 兼容协议留给云端（如阿里云百炼等，见 ADR 0007）作为同机之外的兜底双轨。Go 侧只需实现一个 `comfyui` adapter，约 200 行以内。

## 六、Windows 安装与坑清单（ComfyUI）

1. **两种装法**：官方 Desktop 安装器（exe，Win10+，自动装 Python/torch，数据在 `%LOCALAPPDATA%\Comfy-Desktop\ComfyUI-Installs` 与 `%LOCALAPPDATA%\Comfy-Desktop\ComfyUI-Shared`，卸载不删数据）；或**便携包** `ComfyUI_windows_portable_nvidia.7z`（约 2.0GB，需 7-Zip 解压，解压即用，模型放 `ComfyUI/models/`）。无头服务场景（toresa 只调 API）**推荐便携包**，不引入桌面端依赖。
2. **运行参数**：官方 README 明确"删掉所有命令行 flags"（默认 DynamicVRAM + async-offload 在 NVIDIA 上即最优）；只有显存仍爆时再加 `--lowvram`（文本编码器回 CPU）或 `--vram-headroom 1.5`（给同机的 toresa/浏览器留显存）。8GB 卡上文本编码器走 fp4/fp8 小文件是第一优先手段，其次才动 flags。
3. **版本更新与节点兼容**：ComfyUI 迭代快（半月一个 release）。自定义节点可能因核心更新失效；Desktop 有 per-build snapshot，便携包建议固定已知可用版本 + 更新前备份 `custom_nodes/`；workflow JSON 若引用第三方节点，升级后需回归测试。
4. **不要用 GGUF 自定义节点**（除非确有需要）：官方 README 声明原生量化格式比 GGUF 节点快 2 倍以上；优先选官方 fp8/int8/nvfp4 权重包（Comfy-Org 发布）。
5. **同机共存**：toresa（Go+MongoDB）吃的是 RAM/CPU，与 32GB RAM 不冲突；但浏览器、toresa 管理界面若占显存会挤压推理，建议推理机尽量无 GUI 浏览器常驻。
6. **路径**：安装目录避免中文/空格（社区经验，置信度中——官方文档未明确，但 PyTorch/自定节点历史上多有踩坑）；磁盘预留：权重文件单模型 4~13GB，建议单独数据盘目录并在启动参数指定。
7. **防火墙**：默认监听 127.0.0.1:8188，同机调用无需开放外网；如改 `--listen 0.0.0.0` 需自行加鉴权（ComfyUI 无内建认证）。

## 七、推荐落地路线

1. **装 ComfyUI 便携包**（v0.48.x 固定版本），`main_windows.exe --port 8188` 拉起，验证 127.0.0.1:8188 可访问。
2. **下载首选模型**：`Comfy-Org/flux2-klein` 的 `flux-2-klein-4b.safetensors`（7.75GB）+ `qwen_3_4b_fp4_flux2.safetensors`（3.85GB）+ `flux2-vae.safetensors`；同时下载 `Comfy-Org/Z-Image-Turbo` 的 `z_image_turbo_int8_convrot.safetensors`（6.2GB）+ `qwen_3_4b_fp8_mixed.safetensors`（5.63GB）作对照。
3. **实测两个数字**（决定最终选择，也回填本文档的估算）：① 首选模型 4 步单图耗时（预期 6~20s）；② Z-Image 8 步单图耗时（预期 10~30s）。中文字渲染场景直接用 Z-Image 的实测图对比。
4. **Go adapter**：实现 `comfyui` Provider Adapter（/prompt 提交 + WS 监听 + /history 兜底轮询 + /view 拉图），Provider Profile 增加 `type: comfyui, base_url, workflow_template` 字段；workflow 模板从官方教程 JSON 导出，参数位（prompt/seed/尺寸）由 adapter 注入。
5. **批跑与可追溯**：按 ADR 0003 记录每次生成的 profile/模型/seed/参数；160 张/批按顺序入队，失败重试只补单张。
6. **质量验收**：每源素材 4~8 变体靠淘汰率筛（ADR 0003 语义），先跑 20 张人工评审再放量。

## 置信度说明（哪些数字不可尽信）

- **所有 @8GB 卡（4060/3060Ti）的单图秒数均为估算**：官方一手 benchmark 只有 5090/4090D/H800 锚点；本次调研中外部搜索工具不可用，未能采集 Reddit/GitHub issue 上的 8GB 卡社区实测，折算系数（6~10×）本身有 ±30% 以上误差。**上线前必须实测第 3 步的两个数字。**
- FLUX.2-Klein 官方"8.4GB VRAM 占用"略超 8GB 显存：官方数字来自 32GB 显存的 5090，8GB 卡上靠 DynamicVRAM/offload 能否塞下、代价多大，**未经一手验证**，是首选组合的最大不确定点。fp4 文本编码器 + 模型 offload 是缓解手段。
- SDXL ~1.0–1.5 it/s @1024、SD1.5 ~6–10 it/s @512 为社区经验值（估算，置信度中）。
- Flux.1-schnell fp8 在 8GB 上的 offload 耗时区间（15~40s）跨度大，置信度低；但其最大价值仅是 Z-Image/Klein 不可用时的替补。
- Qwen-Image-2.1 Turbo 在 8GB 上的表现（20B 权重流式）完全靠推算，置信度低。
- Windows 中文路径/杀毒误报等坑为社区经验（官方文档未载），置信度中低。
- Forge/A1111 "停更"判断基于 GitHub push/release 时间戳（一手），但"未来是否恢复"无法预知。
