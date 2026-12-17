# xpixel-flux2 接入形态（ComfyUI / 独立服务）与 8GB 显存可行性调研

> 关联：地图 [#136](https://github.com/jzechen/toresa/issues/136)（像素图素材链路）· 调研票 [#138](https://github.com/jzechen/toresa/issues/138)
> 日期：2026-12-17
> 一手来源：`rhinoc/xpixel-flux2` 仓库克隆（commit `2f388de1460b0732506f4d4764691008ec3b8a20`，2026-12-07）、[HF 权重仓 `rhinoc/xpixel-flux2`](https://huggingface.co/rhinoc/xpixel-flux2)（API 元数据 + model card）、[FLUX.2-klein-4B model card](https://huggingface.co/black-forest-labs/FLUX.2-klein-4B) 与 `scheduler_config.json`、[ComfyUI FLUX.2 Klein 官方教程](https://docs.comfy.org/tutorials/flux/flux-2-klein)、[ComfyUI `master` 源码](https://github.com/comfyanonymous/ComfyUI)（`model_detection.py` / `supported_models.py` / `lora.py` / `utils.py` / `weight_adapter/lora.py` / `comfy_extras/nodes_flux.py`）、[`Comfy-Org/workflow_templates`](https://github.com/Comfy-Org/workflow_templates) 的 Klein 官方模板。
> 标记约定：**【已核验】**＝一手源码/文档/元数据直接可见；**【估算/推算】**＝由已验证数字换算或工程判断；**【待真机】**＝仅代码/文档推导，须按 CODING_STANDARDS 规则 8 在目标机器验证。

## 0. 结论摘要

1. **仓库定位**：【已核验】xpixel-flux2 是「FLUX.2-klein-4B 上的像素化图生图能力」，**仓库不含任何 ComfyUI 自定义节点、workflow JSON 或可导出 API 格式模板**（文件清单仅 `server/app.py`、`src/xpixel/*.py`、`train/*`、`tests/test_core.py`；HF 仓仅权重/缓存/展示图）。它同时提供两种接入形态：
   - **独立 Python HTTP 服务** `server/app.py`（stdlib `ThreadingHTTPServer`，`POST /pixelate` 同步 base64 JSON）——保真度最高、改动集中在 toresa 侧 Adapter，但 **8GB Windows 显存不可行（按现状代码）** 且需另备 diffusers 格式底座权重；
   - **复用已部署 ComfyUI + 标准 `Load LoRA`**——官方 model card 与训练脚本明确声称 LoRA 原生兼容 ComfyUI，ComfyUI 源码的 Flux/Flux2 LoRA 键映射也支持这批键；**但 stock ComfyUI 只覆盖「LoRA + 4 步图生图生成」这一段**，透明的 SBS RGBA 输入/输出构造、Exact Lattice Medoid 1× 还原、半透明白边去除/前景溢出（Halo Defringe/RGB bleed）、像素完美描边清理、128-token 提示词缓存与固定离散 prompt 选择都是仓库自定义代码，需要 **Go 侧前后处理或自定义节点** 补齐。ComfyUI 路线的显存上限更友好（fp8 底座 3.79GB + 现有 fp4 文本编码器，官方标 8.4GB，略超 8GB，需真机验证 offload 代价）。
2. **推荐接入路线**：**【建议/推算】** 以 **ComfyUI（stock 节点 + xpixel LoRA）为主路线**，在 toresa 现有 `comfyui` Adapter 基础上补「图像 transform + 像素图预处理/后处理」（或复用同一 workflow 机制 + Go 侧像素格还原），保持 ADR-0010 的 ComfyUI 单实例/模态域模型与 #58/#64 权重复用；**独立 xpixel HTTP server 作为第二路线/对照**（仅当换 Apple Silicon 机跑 MLX 4-bit，或验证 8GB 下 ComfyUI 路线效果不达标时采用），按 ADR-0002 新增 Adapter（同步请求形态最接近 `gpt-sovits` 先例）。
3. **8GB VRAM 判定**：【已核验】xpixel PyTorch 管线只有 bf16 CUDA / fp32 CPU / Apple Silicon MLX 4-bit&8-bit，**没有 CUDA 量化或 CPU offload 开关**；CUDA bf16 模型体积 7.8GB、RTX 3090 峰值 ~10.1GB，在 8GB 卡上按现状 **不可行**（权重本身已近乎吃满 8GB，余量不足以放激活与 KV）。【推算】可行替代：① 已部署 ComfyUI 换/配 fp8 底座 + xpixel LoRA（92MB，近乎零增量）压到 ~8.4GB 官方线附近，依赖 ComfyUI 动态 offload，真机必测；② 换 16GB Apple Silicon Mac mini 跑 MLX 4-bit（峰值 3.3–3.8GB，64px 透明 SBS DiT 26.7s）；③ 自改量化/offload 属定制开发，成本与质量风险最高，v1 不建议。
4. **许可**：【已核验】代码 Apache-2.0、训练权重 CC BY-SA 4.0、底座 FLUX.2-klein-4B/Base-4B Apache-2.0。权重**自托管推理**无额外分发义务；**再分发权重或微调/量化派生物**须署名 `rhinoc/xpixel-flux2` + 链接许可 + 标明修改，且派生物沿用 CC BY-SA 4.0。作者在 `MODEL_LICENSE.md` 写明「运行推理生成的像素图归使用者自由使用」，但这是作者单方声明，非法律意见；toresa 侧建议把模型/LoRA 版本与生成参数写入溯源元数据并在导出元数据中附模型署名，若未来随镜像/安装包分发权重则须走 CC BY-SA 合规评审。
5. **与现有部署复用**：【已核验】ComfyUI 路线只需新增 1 个文件 `models/loras/flux2_pixel_lora_v8_5_1.safetensors`（91.9 MiB）。独立服务路线额外需要：diffusers 格式的 `black-forest-labs/FLUX.2-klein-4B` 快照（`transformer/diffusion_pytorch_model.safetensors` 7392 MiB + `vae/diffusion_pytorch_model.safetensors` 160.3 MiB）与 `prompt_cache_128.pt`（56.4 MiB）；**不能直接复用 ComfyUI 单文件权重**（目录结构与加载器不同，除非转换/另存 diffusers 布局）。`pixel_decoder_v1_1.pt`（17.3 MiB）只用于训练监督，推理不需要；MLX 4-bit 权重（2.0 GiB）仅 Apple Silicon 用。

---

## 1. 仓库一手事实总览

仓库文件与体量（克隆 `2f388de` + [HF tree API](https://huggingface.co/api/models/rhinoc/xpixel-flux2/tree/main)）：

| 项 | 事实 | 来源 |
|---|---|---|
| 代码结构 | `src/xpixel/{pipeline_torch,pipeline_mlx,mlx_flux2_klein,kv_cache,lattice,prompts,preprocess,pixel_decoder,cli}.py`、`server/app.py`、`train/{train_lora,preencode_prompts,export_mlx_q4}.py`、`tests/test_core.py` | 仓库文件树 |
| ComfyUI 节点/工作流 | **无**：无 `__init__.py` 节点注册、无 workflow JSON、无 `nodes*.py`；HF 仓也没有 | 仓库文件树；`grep -rn "load_lora\|Load LoRA\|comfy"` 仅命中 README/model card 文案 |
| 代码许可 | Apache-2.0（完整 `LICENSE` 文本） | [LICENSE](https://github.com/rhinoc/xpixel-flux2/blob/2f388de/LICENSE)、[pyproject.toml](https://github.com/rhinoc/xpixel-flux2/blob/2f388de/pyproject.toml#L10-L22) |
| 权重许可 | CC BY-SA 4.0；HF `cardData.license = cc-by-sa-4.0` | [MODEL_LICENSE.md](https://github.com/rhinoc/xpixel-flux2/blob/2f388de/MODEL_LICENSE.md#L1-L17)、HF API |
| 底座 | `black-forest-labs/FLUX.2-klein-4B`（4 步蒸馏）与 `FLUX.2-klein-base-4B`，均 Apache-2.0 | [README.md](https://github.com/rhinoc/xpixel-flux2/blob/2f388de/README.md#L105-L109)、BFL card |
| HF 文件 | `flux2_pixel_lora_v8_5_1.safetensors` 96,365,576 B（91.90 MiB）；`prompt_cache_128.pt` 59,138,561 B（56.40 MiB）；`pixel_decoder_v1_1.pt` 18,117,149 B（17.28 MiB）；`mlx_4bit_v8_5_1.safetensors` 2,180,043,173 B（2.03 GiB） | HF tree API |
| 版本/发布 | 6 个 commit，全部 2026-12-07；无 tag/release；无 Windows 提及；离线单测仅覆盖纯 CPU 几何/预处理形状（`tests/test_core.py`） | `git log` / `git tag`；[tests/test_core.py](https://github.com/rhinoc/xpixel-flux2/blob/2f388de/tests/test_core.py) |
| 依赖 | `accelerate>=1.0.0 diffusers>=0.36.0 huggingface-hub>=0.26.0 numpy>=1.26.0 pillow>=10.0.0 safetensors>=0.4.5 torch>=2.4.0`；MLX extra `mlx>=0.24.0`；Python >=3.10 | [requirements.txt](https://github.com/rhinoc/xpixel-flux2/blob/2f388de/requirements.txt)、[pyproject.toml](https://github.com/rhinoc/xpixel-flux2/blob/2f388de/pyproject.toml#L14-L26) |

推理核心（`pipeline_torch.py`）实际步骤【已核验】：
1. 解码器/底座：从 HF `black-forest-labs/FLUX.2-klein-4B` 的 `vae/`、`transformer/` 子目录加载 `AutoencoderKLFlux2` 与 `Flux2Transformer2DModel`（默认 `bfloat16`，CPU 强制 `float32`），LoRA 在内存中**静态合并进 `nn.Linear` 权重**（`lora_scale=1.15`，`pipeline_torch.py:110-143`）；不加载文本编码器，改用 56MB 预编码缓存（`prompt_cache_128.pt`，30 条离散 prompt，128 token；`prompts.py:62-77`、`train/preencode_prompts.py`）。
2. 输入预处理：`plan_lattice_grid` 按原图宽高与 `target_long` 选双尺度晶格（≤24px 用 16×，25–96px 用 8×，输出分辨率 = `grid*scale`），透明图走 `clean_x_rgba_for_matte`（去白边 + 前景 RGB 外溢 + 中性灰底）并把 `[RGB | Alpha]` 水平拼接成 SBS 条件图，VAE 编码后与噪声 latent 做双时间坐标拼接（`t_coord=0` / `t_coord=10`，与 diffusers `_prepare_image_ids(scale=10)` 一致）（`pipeline_torch.py:157-195`、`lattice.py:10-49`、`preprocess.py:36-105`）。
3. 采样：默认 4 步蒸馏，自定义 sigma 表 `compute_klein_4step_sigmas`（`lattice.py:209-220`，与 `FLUX.2-klein-4B` 的 `scheduler_config.json` 中 `base_image_seq_len=256/base_shift=0.5/max_image_seq_len=4096/max_shift=1.15/time_shift_type=exponential` 完全同构）；`KV@s1` 静态 KV 缓存为可选加速（`use_kv_cache=True` 默认，可关；`kv_cache.py` 手写 25 层前向）。
4. 输出还原：官方 VAE 解码后走 **Exact Lattice Medoid**（按 `scale×scale` 块裁外 1/4 边框、块内中位数/双峰 L1 medoid）得到严格 1× native 像素图；SBS 时左右半幅分别还原、Alpha 按 ≥128 二值化；可选 `pixel_perfect` 清理 L 型双像素描边（`pipeline_torch.py:270-286`、`lattice.py:52-206`）。
5. **关键澄清**：`Flux2PixelDecoder`（`pixel_decoder.py`，~4.5M 参数）**只用于训练监督**（`train/train_lora.py:228-229, 323-324`），**推理管线不加载它**；它也不是 ComfyUI 依赖。

---

## 2. ComfyUI 接入路线

### 2.1 stock ComfyUI 能跑什么、不能跑什么

**能跑（有依据）**：
- **LoRA 加载**：HF model card 明确写 `flux2_pixel_lora_v8_5_1.safetensors` 为「Standard `transformer.*` LoRA (rank=32, 100 layers) — natively compatible with Diffusers, ComfyUI `Load LoRA`」，并给出 ComfyUI 用法：放 `models/loras/`、`Load LoRA` 强度 `1.15`、4 步、CFG 1.0、8× 分辨率（[HF model card](https://huggingface.co/rhinoc/xpixel-flux2/blob/main/README.md)、[README.md](https://github.com/rhinoc/xpixel-flux2/blob/2f388de/README.md#L42-L49)）。
- **键名兼容性（源码推导）**：训练保存键为 `transformer.<module>.lora_A.weight` / `.lora_B.weight`（`train/train_lora.py:84-90`，commit `841949d` 专门统一 `transformer.` 前缀以兼容 Diffusers/ComfyUI）。ComfyUI `Flux2` 继承 `Flux`（`supported_models.py` `class Flux2(Flux)`；`model_base.py` `class Flux2(Flux)`），`model_lora_keys_unet` 对 `isinstance(model, comfy.model_base.Flux)` 注册 `key_map["transformer.{}".format(k)]` 映射（`comfy/lora.py:276-286`），`flux_to_diffusers` 已包含 Flux2 的 `attn.to_qkv_mlp_proj.weight → linear1.weight`、`attn.to_out.weight → linear2.weight`、`ff.linear_in/out` 等项（`comfy/utils.py:710-800`）；`LoRAAdapter` 支持 `{x}.lora_B.weight`/`{x}.lora_A.weight`（`comfy/weight_adapter/lora.py:148-200`），无 `.alpha` 键时 alpha 回退 1.0（`:241-244`），与 xpixel 合并时 `lora_scale=1.15`（alpha=rank=32，系数 1.0×1.15）一致。
- **Klein 图生图基底**：ComfyUI 官方已有 FLUX.2 Klein 4B 蒸馏 image-edit 模板（`image_flux2_klein_image_edit_4b_distilled.json`），节点为 `UNETLoader`（`flux-2-klein-4b-fp8.safetensors`）→ `Load LoRA`（需自行插入）→ `CLIPLoader`（`qwen_3_4b.safetensors`, type `flux2`）/`CLIPTextEncode` + `ConditioningZeroOut` → `CFGGuider(1)` → `Flux2Scheduler(4)` + `KSamplerSelect(euler)` + `RandomNoise` → `EmptyFlux2LatentImage` → `LoadImage`→`ImageScaleToTotalPixels`→`VAEEncode`→`ReferenceLatent` → `SamplerCustomAdvanced` → `VAEDecode` → `SaveImage`。
- **KV cache 已有等价能力**：ComfyUI `FluxKVCache` 节点（experimental）对 reference image token 做 KV 缓存（`comfy_extras/nodes_flux.py` `FluxKVCache`），与 xpixel `KV@s1` 目标一致，仅加速、不影响正确性；且 xpixel 可 `--no-kv-cache`。

**不能直接由 stock ComfyUI 提供（必须外部/自定义代码）**：
1. **SBS 透明 RGBA 输入/输出**：xpixel 将 `[RGB | Alpha]` 水平拼成 2 倍宽画布（`out_w*2 × out_h`），提示词含「Side-by-side native RGBA sprite sheet: left half … right half …」；VAE 解码后左右拆开、Alpha ≥128 二值化（`pipeline_torch.py:171-176, 271-278`；`prompts.py:53-58`）。Stock Klein edit 模板只支持常规 reference image，**没有** SBS 拼接/拆分/二值化节点。（可用 ComfyUI 基础图像节点 + Go 侧预处理拼图或后处理拆图复刻，但属于新增编排。）
2. **1× 原生像素格还原（Exact Lattice Medoid）**：需按 `grid_w×grid_h×scale` 做块内中位数/双峰 medoid、`pixel_perfect` L 型描边清理（`lattice.py:52-206`）——stock 节点无此算法；**可移植到 Go 后处理**（逻辑纯 numpy/PIL，不依赖 GPU）或写 ComfyUI 自定义节点。
3. **透明输入预处理**：Halo Defringe、前景 RGB 外溢、中性灰底合成（`preprocess.py`）同样需 Go 预处理器或自定义节点。
4. **128-token 离散 prompt 缓存**：xpixel 不加载文本编码器，只接受 `build_pixel_prompt` 生成的 30 条固定 prompt（按格数、描边、SBS 决定），不在缓存里直接 `KeyError`（`pipeline_torch.py:163-166`）。Stock ComfyUI 会加载 `qwen_3_4b` 文本编码器（现有部署为 fp4 版 3.67GiB；官方模板用 `qwen_3_4b.safetensors` 7.49GB），按文本现场编码，且 `model_base.Flux2.extra_conds` 会把文本条件补齐到 512 token；**与 xpixel 128-token 截断编码不等价，效果需真机对比**（【待真机】）。
5. **4 步 sigma 表差异（重要）**：xpixel 的 `compute_klein_4step_sigmas`（`lattice.py:209-220`）用 Klein 4B `scheduler_config.json` 的线性 shift（mu 0.5→1.15 按 seq_len 256→4096 插值）；而 ComfyUI `Flux2Scheduler` 与 diffusers `Flux2KleinPipeline` 主分支均调用 `compute_empirical_mu` 经验公式（`comfy_extras/nodes_flux.py` `get_schedule`/`compute_empirical_mu`；`diffusers/pipelines/flux2/pipeline_flux2_klein.py:62-79, 814-823`）。以 1024 token 为例【已核验计算】：xpixel sigmas ≈ `[1, 0.849, 0.653, 0.385]`，Comfy `Flux2Scheduler(4)` ≈ `[1, 0.958, 0.884, 0.718]`。**stock `Flux2Scheduler(steps=4)` 与 xpixel 训练/serving 的噪声日程不等价**，可能影响晶格纯度/画质；需真机对比，必要时在 ComfyUI 用自定义 sigmas 节点/自定义节点传入 xpixel 表。
6. **参考条件语义**：xpixel 手写循环把 `cond` latent 与噪声 latent 按 `t_coord=0/10` 拼接，guidance=None（`pipeline_torch.py:186-193, 259-267`）；ComfyUI 官方模板走 `ReferenceLatent` + `CFGGuider(1)` + `ConditioningZeroOut`，模型检测默认 `default_ref_method=index, ref_index_scale=10.0`（`model_detection.py`）。数值上同源，但**是否逐位等价（尤其参考 latent 位置/时间步）待真机对照**。
7. **`pixel_perfect` / `outline_mode` / `target_long` 规则**：`target_long` 与 `outline_mode` 决定 prompt 文案与网格规划，stock ComfyUI 需在 workflow 模板/前置 Go 代码中计算并填入。

### 2.2 两条路线对比

| 维度 | 路线 A：stock ComfyUI + xpixel LoRA（推荐主选） | 路线 B：独立 `server/app.py` Adapter |
|---|---|---|
| 是否需自定义 ComfyUI 节点 | 不必需：LoRA/采样/参考图用内置节点；SBS 预处理与 Medoid 还原放 **Go 侧**（或自写轻量节点） | 否（服务自带完整管线） |
| toresa 改动面 | 扩展现有 `comfyui` Adapter：图像 transform 能力 + `${source}` 图像上传（复用 `/upload/image`）+ xpixel prompt/宽高/预处理与后处理（Go 实现 `lattice/preprocess` 移植） | 新增 Adapter（如 `adapter: xpixel`，近 `gpt-sovits` 同步单请求模式）+ profile 字段（targetLong/outlineMode/transparent/像素完美/seed）+ 图像 transform 能力 |
| 复用 #58/#64 权重 | **高**：复用已部署 FLUX.2-klein-4B + VAE + qwen 文本编码器，仅加 91.9 MiB LoRA 到 `models/loras/` | **低**：需另下载 diffusers 布局底座（~7.55 GiB）或转换 Comfy 单文件；文本编码器因 prompt cache 免加载 |
| 显存（8GB Windows） | 最接近可行：官方标 8.4GB（distilled），换 fp8 底座 3.79GB + 现有 fp4 文本编码器；依赖 ComfyUI 动态 offload，**待真机**；LoRA 增量 ~0.09GB | 按现状不可行：bf16 7.4GB transformer + VAE，3090 峰值 10.1GB；无 CUDA 量化/offload；CPU 走 fp32 ~14.8GB RAM 且极慢 |
| 保真度/风险 | 需核对 sigma 表、128 vs 512 token 文本编码、ReferenceLatent、SBS/Medoid 移植（多一个可验证环节，但每步可单测） | 最高：与作者参考实现逐行一致（含 prompt cache、KV cache、像素完美清理）；需关注依赖版本与 Windows 未测试 |
| GPU 互斥/架构契合 | 直接纳入 ADR-0010 `comfyui` 域，零域槽改造 | 新增独立服务 → ADR-0010 需新增域（与 `comfyui`/`ace-step` 互斥），且 Windows 单卡不能与 ComfyUI 共存 |
| 透明 RGBA | 需 Go 侧拼 SBS 输入 + 拆输出/二值 Alpha；逻辑确定、可离线单测 | 服务内置，`transparent: auto/rgba/rgb` |
| 吞吐 | 与现有生图同实例排队；4 步 @8GB 估算与 #59 同量级（6–30s 估算，待真机） | 3090 0.3–1.7s（作者实测）；M4 MLX 3.4–26.7s |

**Agent 结论**：
- 若坚持「现有 8GB Windows 机 + ComfyUI 单实例」边界，**走路线 A**；把 xpixel 的 Go 侧预处理/后处理做成独立纯函数包，配合 ComfyUI workflow 完成生成。风险点集中在 sigma 表与文本编码差异，需真机做 A/B（与本地有 24GB 卡/Apple Silicon 跑出的参考 xpixel 输出对比网格纯度/视觉）。
- 路线 B 的优势是「零管线移植」，但代价是额外权重 + 8GB 不可行 + 新 GPU 域；**只有在改用 Apple Silicon Mac（MLX 4-bit）或上 16GB+ 显卡时**才建议选路线 B（此时它是最省 toresa 侧开发量的方案）。

---

## 3. 独立 HTTP server API 形状（`server/app.py`）

【已核验】源码仅 106 行，stdlib `ThreadingHTTPServer` + `BaseHTTPRequestHandler`，无框架、无鉴权、无 TLS：

| 端点 | 方法 | 请求 | 响应 |
|---|---|---|---|
| `/healthz` | GET | 无 | `200 {"ok": true, "backend": "torch"\|"mlx"}`（`app.py:61-65`） |
| `/pixelate` | POST | `Content-Type: application/json`：`image_b64`（必填，支持 data URI 前缀，取 `split(",",1)[-1]` 后 base64 解码，PIL 转 RGBA）；可选 `target_long`（int，默认 64，内部 clamp 12..96）、`outline_mode`（int，默认 2；1=lineless/2=natural thin/3=1px dark）、`transparent`（str，默认 `"auto"`；`"rgba"` 强制 SBS、`"rgb"` 强制不透明、其余按输入 alpha <245 自动检测）、`pixel_perfect`（bool，默认 false）、`seed`（int，默认 42）（`app.py:67-83`；`pipeline_torch.py:157-163`） | `200 {"ok": true, "image_b64": "data:image/png;base64,...", "grid_w", "grid_h", "scale", "is_sbs", "purity_rgb", "purity_alpha", "elapsed_sec"}`；失败 `500 {"ok": false, "error": "<str>"}`（`app.py:84-98`） |
| 其他 | 任意 | — | `404 {"error":"not found"}` |

关键事实【已核验】：
- **同步阻塞**：请求内直接跑完 `pipe.pixelate(...)` 再返回 PNG base64；进程级 `threading.Lock` 把所有请求串行化（`app.py:50, 75-83`），`ThreadingHTTPServer` 多连接但实际单推理并发。没有任务 id、异步轮询、队列、超时或取消。
- **prompt**：接口**没有 prompt/caption 入参**；prompt 完全由 `target_long`/输入宽高、`outline_mode`、SBS 开关在 `build_pixel_prompt` 中确定（`prompts.py:8-59`），只能是 30 条离散模板之一，并在 `prompt_cache_128.pt` 中查找。**这意味着 xpixel 无法消费 toresa 的 Caption 驱动变换方向**——与地图 #136「Caption 照跑驱动变换方向」存在语义缺口，要么接受「caption 仅记录/不驱动」，要么改服务/模型（非上游支持）。
- **启动参数**：`--host`（默认 127.0.0.1）、`--port`（默认 7870）、`--backend auto|torch|mlx`、`--hf-repo`（默认 `rhinoc/xpixel-flux2`）、`--lora`、`--prompt-cache`、`--mlx-weights`、`--local-files-only`（`app.py:15-25`）。无身份认证；部署须只绑 127.0.0.1（与 ComfyUI/GPT-SoVITS 同纪律）。
- **输入限制**：没有请求体大小上限（`Content-Length` 直接读）、没有超时；无输出放大（native 1× PNG，需要放大用 CLI `--upscale`，服务不支持）。响应 base64 比 PNG 原字节约大 1/3，toresa Adapter 读取须按 CODING_STANDARDS 规则 7 限界（建议沿用生图 20MiB 上限，实际 64×64 PNG 很小）。
- **Windows/CUDA 支持**：【已核验】`_pick_backend` 仅在 `Darwin+arm64` 且装了 MLX 时选 `mlx`，其余一律 `torch`（`cli.py:12-22`）；`XPixelTorchPipeline` 自动选 `cuda` → `mps` → `cpu`（`pipeline_torch.py:76-84`），CUDA 上用 bf16 + TF32；代码本身无 POSIX 专属调用，服务与 CLI 是纯 Python 标准库/PyTorch，**理论可在 Windows CUDA 运行**，但仓库 README/测试**从未提及或验证 Windows**；`requirements.txt` 未约束 torch CUDA 版本，需在 Windows 装 CUDA 版 PyTorch。
- **依赖风险**：【待真机】`kv_cache.py:8-10` 从 diffusers 内部路径导入 `Flux2Modulation`（`diffusers.models.transformers.transformer_flux2`），而 `requirements.txt` 写 `diffusers>=0.36.0` 无上限；模型 `model_index.json` 标 `_diffusers_version: 0.37.0.dev0`。建议锁定精确版本（如 diffusers 与 torch 的 Windows CUDA 兼容组合）并做离线导入冒烟。

**作为 Provider Adapter 的适配性（ADR-0002、`gpt-sovits` 先例）**：
- 非 OpenAI 兼容协议 → 按 ADR-0002 写专用 Adapter 是正解；形态上与 `gpt-sovits`（`api_v2` 单次 POST 返回二进制，5 分钟超时兜底）高度相似，比 ComfyUI 的 `/prompt`+轮询 `/history` 更简单：**一次 POST 同步拿 JSON+base64 PNG**，无需服务端共享目录（图像随请求 base64 上行，省掉 `refAudioDir/refAudioRemote` 类挂载）。
- 需要新增图像 **Transform/Mode=transform** 能力接口（现有 ComfyUI Adapter 只做图像 generate 与 3D transform；图像 transform 本身就是地图 #136 要补的能力），并在 profile 里承载像素化参数（`targetLong`、`outlineMode`、`transparent`、`pixelPerfect`，或收进 workflow/请求字段）。`seed` 由变体种子注入。
- 按 ADR-0010，独立服务会新增一个推理服务实例/模态域：Windows 单卡上不能与 ComfyUI 同时占用，需扩展域映射或强制换班；且 `gpt-sovits` 式常驻 2–4GB 的例外不适用（xpixel bf16 太重）。

---

## 4. 8GB 显存 Windows 可行性

### 4.1 已核验数字 vs 代码事实

| 项 | 数字 | 来源 |
|---|---|---|
| README CUDA 实测（RTX 3090 24GB，bf16） | 模型体积 7.8 GB，峰值显存 **~10.1 GB**；32px RGB 0.30s / 64px RGB 1.00s / 64px 透明 SBS 1.73s | [README.md:83-87](https://github.com/rhinoc/xpixel-flux2/blob/2f388de/README.md#L83-L87) |
| README MLX 4-bit（Mac mini M4 16GB） | 模型 2.18 GB，峰值 **3.27–3.8 GB**；32px 3.43s / 32px SBS 7.88s / 64px 19.1s（DiT 15.2s）/ 64px SBS DiT 26.7s | 同上 |
| 底座文件（HF） | `black-forest-labs/FLUX.2-klein-4B`：`transformer/diffusion_pytorch_model.safetensors` 7392.0 MiB、`vae/` 160.3 MiB、`text_encoder/` 两片合计 7672.3 MiB；单文件 `flux-2-klein-4b.safetensors` 7392.0 MiB | [HF tree API](https://huggingface.co/api/models/black-forest-labs/FLUX.2-klein-4B/tree/main?recursive=true) |
| 官方 FP8 / Comfy 重打包 | BFL `flux-2-klein-4b-fp8.safetensors` 3882.1 MiB；`Comfy-Org/Flux-2-Klein-4B`：`flux-2-klein-4b.safetensors` 7392.0 MiB、`qwen_3_4b_fp4_flux2.safetensors` 3669.9 MiB、`flux2-vae.safetensors` 320.6 MiB | HF tree API |
| BFL model card | 4B 模型「fits in ~13GB VRAM」（通用说辞）；ComfyUI 官方教程称 distilled ~1.2s@5090、**8.4GB VRAM**，base 9.2GB | [BFL model card](https://huggingface.co/black-forest-labs/FLUX.2-klein-4B)；[docs.comfy.org](https://docs.comfy.org/tutorials/flux/flux-2-klein) |
| toresa 现有 8GB 结论 | #59：Klein 官方 8.4GB 略超 8GB，offload 代价未一手验证；#64 已接入 ComfyUI；`docs/deployment.md` §6.2 目前列的是 `flux-2-klein-4b.safetensors`（7.75GB）+ `qwen_3_4b_fp4_flux2`（3.85GB），`--lowvram` 仅兜底 | [local-image-gen 分支研究](https://github.com/jzechen/toresa/blob/research/local-image-gen/docs/integrations/local-image-gen.md)、`docs/deployment.md:89-98` |

**代码检查结论（量化/offload/Windows）**【已核验】：
- `pipeline_torch.py`：构造器仅暴露 `device`、`dtype`（默认 `torch.bfloat16`，CPU 强制 `float32`）、`backbone_mode`、`lora_scale`；**没有** `load_in_4bit/8bit`、fp8、`device_map`、`enable_model_cpu_offload`、`accelerate` hook、梯度检查点/分块 VAE 等显存优化；直接 `from_pretrained(... torch_dtype=self.dtype)` 后整模型 `.to(self.device)`。`accelerate` 虽在依赖里但源码未使用。
- 量化只在 **Apple Silicon MLX** 后端实现：`mlx_flux2_klein.py` 用 `mx.quantize`/`mx.quantized_matmul` 支持 4/8-bit（group_size=64，仅对 `out*in >= 262144` 的线性层量化）；CLI `--bits 4|8` 与 `--mlx-weights` 均为 MLX 分支；服务 `--backend mlx` 同样仅在无 MLX 的 Windows 不可用（`pipeline_mlx.py:38-90`、`cli.py:39, 56-67`、`mlx_flux2_klein.py`）。
- 无 Windows 特有代码或已知限制，也**无 Windows 实机记录**；`torch.cuda.is_available()` 自动选 CUDA，cuDNN/TF32 开关无害。
- CPU 兜底：`self.dtype = torch.float32`（`pipeline_torch.py:90`）→ transformer 约 14.8GB 权重 + 激活，32GB 内存可能勉强装下，但每步 CPU 4B 前向极慢，**大概率远超生图 ≤60s 硬约束**（【估算】需数分钟级，未实测）。

### 4.2 现实评估

1. **路线 B 独立 xpixel PyTorch @8GB Windows：按现状不可行**【推算，由已核验数字】：bf16 权重 7.4GB transformer + 0.16GB VAE 已 ≈7.6GB，8GB 卡扣除 Windows 桌面/驱动可用显存后余量不足 0.4–0.6GB；而作者在 24GB 3090 上实测峰值 ~10.1GB（含激活/KV/CUDA 上下文），8GB 必然 OOM 或无法完成 4 步采样。改 fp16 同样 7.4GB，无济于事；服务也不暴露 dtype/量化参数。
2. **路线 A ComfyUI + fp8 底座 + xpixel LoRA @8GB：最有希望，但未证**【待真机】：
   - 底座换 BFL fp8 单文件 3.79GB（现有部署若按 `docs/deployment.md` 用 7.75GB 全量文件，则需新增/替换下载 fp8 文件）或继续用现有文件依赖 ComfyUI 自动 offload；
   - 文本编码器用现有 `qwen_3_4b_fp4_flux2.safetensors`（3.67GB，部署文档称「8GB 卡第一优先手段」）；ComfyUI 按阶段加载/卸载文本编码器与扩散模型（官方默认 DynamicVRAM + async-offload）；
   - LoRA 仅 91.9 MiB，scale 1.15 合并/适配对显存影响 ~0.1–0.2GB 量级（【估算】）；
   - 但 ComfyUI 官方标 distilled 8.4GB 仍略超 8GB，且 LoRA 路径会加载文本编码器现场编码（xpixel 原实现用 prompt cache 省掉 ~8GB 文本编码器，`README.md:22`），需真机确认 8GB 上是否触发大量卸载导致单图超过 60s、或直接 OOM；`--lowvram`/`--vram-headroom 1.5` 按 deployment.md 为兜底；#66 就是为此类真机实测开的票。
3. **替代方案排序（建议写回 #136 决策）**：
   - **首选（同机零换硬件）**：路线 A + fp8 底座（若实测 8GB 通过且单图 ≤60s）。这是唯一同时满足「现有 8GB Windows 机 + ComfyUI 模态域 + 复用现有权重」的方案。
   - **次选（换机/加机）**：Apple Silicon Mac mini M4 16GB + 路线 B MLX 4-bit。作者实测峰值 3.3–3.8GB、无 swap；32px 3.4s（SBS 7.9s）、64px 19.1s（SBS DiT 26.7s，端到端按基线表估算约 35–45s，【估算】仍 ≤60s）。需新增设备与独立推理域，脱离现有 Windows 单机边界，但对「图生像素图」这一条链路可完全不动 8GB Windows 的显存预算（可常驻或与其它服务错峰）。
   - **不推荐 v1**：① 自改 xpixel 加 CUDA 4/8-bit 量化或 CPU offload（上游未提供、LoRA 合并与自定义 KV 前向需改造，质量/速度/显存全未知，开发成本高）；② 8GB 上跑 xpixel CPU fp32（32GB 内存可能但远超 60s）；③ 自写/移植 fp8 diffusers 加载（无一手支持，且需转换权重）。若 8GB ComfyUI fp8 实测失败，优先记录并走次选换机，而不是临时做量化 hack。
4. **8GB 耗时预估**【估算】：沿用 #59 方法论（5090 1.2s → 8GB 卡 6–10×，加 offload 3–10s 级），4 步 8× 分辨率（512×512 或 64px SBS 1024×512）单图预计 6–30s；xpixel 的 SBS 画布宽 2×，序列长度翻倍（例如 64px SBS 50×64 网格 → 1024×512 对应 latent token 数约 2× 普通 512×512），耗时可能落在区间上沿，是否满足 ≤60s 必须真机实测。

---

## 5. 与现有部署复用 / 权重下载与目录布置

现有部署（`docs/deployment.md` §6.2 / `docs/integrations/comfyui-adapter.md`）：
- 实际部署文档列的是 Comfy-Org 重打包 `diffusion_models/flux-2-klein-4b.safetensors`（7.75GB，全量 bf16）、`text_encoders/qwen_3_4b_fp4_flux2.safetensors`（3.85GB）、`vae/flux2-vae.safetensors`（320.6MB）；`comfyui-adapter.md` 模板样例与官方 ComfyUI Klein 模板使用 `flux2_klein_4b_fp8.safetensors` / `flux-2-klein-4b-fp8.safetensors`（BFL fp8 单文件 3.79GB）。【已核验】两处文件名不一致，落地前以 #66 真机为准；8GB 路线 A 强烈建议实际用 fp8 文件或 `--lowvram` 验证。

| 路线 | 需新增下载 | 放置位置 | 能否复用现有文件 |
|---|---|---|---|
| A：ComfyUI + LoRA | `flux2_pixel_lora_v8_5_1.safetensors`（**91.90 MiB**） | `ComfyUI/models/loras/` | 底座 transformer / qwen 文本编码器 / VAE 复用；如需更稳显存，追加 BFL `flux-2-klein-4b-fp8.safetensors`（3882.1 MiB）放 `models/diffusion_models/` |
| B：独立 xpixel server | LoRA 91.9 MiB + `prompt_cache_128.pt` 56.4 MiB + diffusers 格式底座（`transformer/diffusion_pytorch_model.safetensors` 7392 MiB + `vae/diffusion_pytorch_model.safetensors` 160.3 MiB，**共 ~7.55 GiB**；文本编码器不用，prompt cache 替代） | 任意本地目录，启动 `python server/app.py --host 127.0.0.1 --port 7870 --lora D:\...\flux2_pixel_lora_v8_5_1.safetensors --prompt-cache D:\...\prompt_cache_128.pt --local-files-only`；底座按 HF cache 结构（或 HF_HOME 指向预置缓存）提供 `black-forest-labs/FLUX.2-klein-4B` 快照 | **不能直接复用** Comfy 单文件权重：`XPixelTorchPipeline` 走 `Flux2Transformer2DModel.from_pretrained(repo, subfolder="transformer")` 与 `AutoencoderKLFlux2.from_pretrained(repo, subfolder="vae")`（`pipeline_torch.py:110-122`），需要 diffusers 目录布局（需另下或做格式转换，转换脚本上游未提供）；`--local-files-only` 可离线但仍需 HF 缓存布局或显存目录映射 |
| MLX 4-bit（次选换机） | `mlx_4bit_v8_5_1.safetensors`（2.03 GiB）+ LoRA/cache（自动下载或 `--mlx-weights`/`--lora`/`--prompt-cache` 指定） | Apple Silicon 本地 | 不涉及 Windows；`pipeline_mlx.py` 预量化权重路径优先，无预量化时流式合并 LoRA 再量化（`train/export_mlx_q4.py` 支持 4/8-bit） |
| 无关文件 | `pixel_decoder_v1_1.pt`（17.3 MiB） | — | 仅训练监督用（`train_lora.py:228-229,323-324`），推理**不需要**，不必部署 |

---

## 6. 许可合规（License）

【已核验】
- **代码**：Apache-2.0（仓库 `LICENSE`；`pyproject.toml` `license = { text = "Apache-2.0" }`）。若把 `lattice.py`/`preprocess.py`/`prompts.py` 等移植进 Go 或写 ComfyUI 自定义节点，属 Apache-2.0 允许的衍生/复用：需保留版权与许可声明（移植代码在源文件/THIRD_PARTY 注明来源与 Apache-2.0），无传染性/共享相同义务。
- **底座**：`FLUX.2-klein-4B`（Apache-2.0，BFL model card）；本次额外训练的 base 为 `FLUX.2-klein-base-4B`（Apache-2.0）。
- **训练权重**（`flux2_pixel_lora_v8_5_1.safetensors`、`pixel_decoder_v1_1.pt`、`mlx_4bit_v8_5_1.safetensors`、`prompt_cache_128.pt`）：**CC BY-SA 4.0**（`MODEL_LICENSE.md`、HF `cardData` license `cc-by-sa-4.0`）。
  - 允许商业使用、复制、再分发、修改（微调/合并/量化）权重；
  - **署名**：给出 `rhinoc/xpixel-flux2`、许可链接并注明是否修改；
  - **相同方式共享**：若再分发基于这些权重的微调/合并/量化派生物，须以同一 CC BY-SA 4.0 发布（作者原文：`MODEL_LICENSE.md:17`「ShareAlike — if you redistribute fine-tuned or derivative model weights based on these weights, distribute your derivative weights under the same CC BY-SA 4.0 license.」）；
  - **输出**：作者声明「Generated pixel-art images produced by running inference are yours to use freely」（`MODEL_LICENSE.md:17`；HF model card 同述「generated images are yours to use freely」）。
- **对 toresa 的影响（建议）**：
  1. **自托管推理不触发权重再分发**：Windows 同机手工下载权重仅本地使用，不构成对外分发；平台产出像素图素材据作者声明可自由使用。但这不是法律意见，且 toresa 产物仍受源素材自身许可证约束（ADR-0001：仅面向非商用/开源场景，保留源素材署名义务；GLOSSARY「许可策略」按来源站点约采集/改造/使用范围）。建议在 Asset 溯源元数据中增加模型/LoRA 标识（如 `xpixel-flux2 v8.5.1`、LoRA scale、target/outline/seed），并在对外导出 metadata（ADR-0013 zip `manifest.json` / metadata.json）中附「模型署名：rhinoc/xpixel-flux2 (CC BY-SA 4.0)」作为合规稳妥做法，待产品/法务确认是否纳入 License Policy。
  2. **若未来随容器镜像/安装包/模型包分发权重**（包括量化/转换后的 format）：触发 CC BY-SA 4.0 的署名 + ShareAlike；需要随附许可文本、来源链接、修改说明，且派生物权重必须 CC BY-SA 4.0。不要把权重打进 toresa 主仓库或公开镜像（当前部署是宿主机手工下载，天然规避）。
  3. **底座 Apache-2.0 与权重 CC BY-SA 4.0 的叠加**：作者将「底座 Apache-2.0 + LoRA 派生物 CC BY-SA 4.0」并行声明；CC BY-SA 4.0 与 Apache-2.0 的兼容/叠加（Apache NOTICE、专利终止条款 vs ShareAlike）属于法律判断，若将来要再分发权重，**须法务/合规评审**，当前研究不下结论。仓库内部使用/自托管推理风险低。
  4. **数据集**：训练数据集未再分发（README:91），无需考虑数据集许可。

---

## 7. 真机核对项清单（CODING_STANDARDS 规则 8）

以下均为「仅源码/文档推导，未在目标 Windows 8GB 机器真机验证」的请求/响应/行为形状，落地时必须逐项核对并回填研究/接入文档：

### 7.1 路线 A（ComfyUI + LoRA）
1. **ComfyUI 版本是否含 Flux2 + Flux2 LoRA 键映射**：依据 = ComfyUI `master` 源码（`supported_models.py Flux2(Flux)`、`lora.py:276-286`、`utils.py flux_to_diffusers`）；假设 = 便携包 v0.48.x 与当前稳定版已包含这些分支和 `ReferenceLatent`/`Flux2Scheduler`/`EmptyFlux2LatentImage`/`UNETLoader` FP8 支持。核对：启动日志版本、加载 workflow 无 missing node、LoRA 加载无 `lora key not loaded` 警告（100 层全部命中）。
2. **LoRA 强度/合并语义**：依据 = model card 与训练脚本（scale=1.15，无 alpha 键；ComfyUI alpha 回退 1.0）；核对 `Load LoRA strength_model=1.15` 输出与 xpixel CLI 参考图（网格纯度 `purity_rgb`、视觉）对比，确认没有多乘/少乘 rank/alpha。
3. **sigma 日程差异**：依据 = xpixel `lattice.py:209-220`（Klein scheduler_config 线性 shift）vs ComfyUI `Flux2Scheduler` 的 `compute_empirical_mu`（已算数值不同）。核对：用官方 `Flux2Scheduler(4)` 与自定义 sigmas（xpixel 表）分别生成，比较晶格纯度/观感；若差异显著，改用自定义 sigmas 实现。
4. **参考图条件等价**：依据 = xpixel `t_coord=0/10` 手写拼接、guidance=None vs ComfyUI `ReferenceLatent` + `CFGGuider(1)` + `ConditioningZeroOut`、模型检测 `index/ref_index_scale=10`。核对同一源图/seed 的输出对照。
5. **文本编码差异**：依据 = xpixel 128-token cache（`prompt_cache_128.pt`）vs ComfyUI `CLIPLoader(qwen_3_4b_fp4_flux2)` 现场编码 + `Flux2.extra_conds` 512-token padding。核对：同一 prompt 经 ComfyUI 编码后的 token/embedding 长度与输出效果；确认 fp4 文本编码器对像素 prompt 的质量影响。
6. **SBS 透明链路复刻**：假设 = 可用 Go 预处理器生成 `2*out_w×out_h` 的 `[RGB|Alpha]` 拼图并经 `/upload/image` 上传、ComfyUI 用同尺寸 `EmptyFlux2LatentImage` + 参考图生成、Go 后处理拆半/Medoid/阈值。核对：ComfyUI LoadImage/ImageScale 是否保持精确像素尺寸（不要误缩放）、输出尺寸/宽高比、alpha 阈值 128、`purity_alpha` 与参考管线一致性、`pixel_perfect` 清理是否由 Go 正确完成。
7. **8GB fp8 显存与耗时**：依据 = 官方教程 8.4GB + deployment 中 `flux-2-klein-4b.safetensors`/`flux-2-klein-4b-fp8.safetensors` 文件名不一致；核对实际使用 fp8 还是全量、DynamicVRAM/async-offload 是否 OOM、是否需 `--lowvram`/`--vram-headroom 1.5`、单图端到端耗时（32/64px、透明/不透明）是否 ≤60s、是否与 #58/#64 其它 workflow 冲突。
8. **ComfyUI `/upload/image` 与 `${source}` 复合名**：继承 `docs/integrations/comfyui-adapter.md` 既有真机待办（图像 transform 将首次使用该上传腿），核对 multipart 字段、覆盖语义、LoadImage 接受 `name [subfolder]`。
9. **分辨率/输出**：`plan_lattice_grid` 对 25–96px 使用 8× 步长 2 且最大面积 96×64（`lattice.py:35-49`）；核对 Go 移植与 Python 输出 grid 完全一致（可用 `tests/test_core.py` 的用例做 Go 表驱动对照）。

### 7.2 路线 B（独立 HTTP server）
10. **HTTP 形状**：仅从 `server/app.py` 源码推导，未真机调用。核对：`POST /pixelate` JSON 字段名（`image_b64` 是否带 data URI 均可）、`target_long/outline_mode/transparent/pixel_perfect/seed` 默认值与非法值行为、响应字段（`ok/image_b64/grid_w/grid_h/scale/is_sbs/purity_rgb/purity_alpha/elapsed_sec`）、错误 500 `{ok:false,error}`、`GET /healthz` JSON。核对 Adapter 响应读取限界（规则 7）。
11. **Windows + CUDA 安装**：假设 = PyTorch CUDA Windows 可运行 `XPixelTorchPipeline`；核对 Python>=3.10、CUDA 版 torch、diffusers 精确版本（`AutoencoderKLFlux2`/`Flux2Transformer2DModel`/`Flux2Modulation` 导入）、模型下载/缓存路径、`--local-files-only` 离线加载。
12. **8GB 行为**：预期按现状 10.1GB 峰值会 OOM（对照 #59 的 8GB 估算）；若真机尝试，记录实际 OOM 点与显存峰值，确认没有隐藏 offload；不要把它当作默认方案。
13. **与 toresa Adapter 集成**：假设 = 同步单请求可类比 gpt-sovits（ADR-0002）；核对超时设置（按 #62 单请求 5 分钟/或按变体并发），锁串行下的批量耗时；确认 `transparent: auto` 对带 alpha 源图（<245）的判定是否符合预期；确认服务不消费 Caption（prompt 无入参），在任务/溯源语义上如何处理。
14. **依赖版本漂移**：`requirements.txt` 无上限，`kv_cache.py` 导入 diffusers 内部模块；锁定版本后重跑离线 `tests/test_core.py` 与一次真实推理冒烟。

---

## 8. 给地图 #136 的未决项输入

- **接入形态**：建议定 **路线 A（ComfyUI + LoRA + toresa 侧像素预处理/后处理）** 为默认实现；路线 B 作为「Apple Silicon 换机 / >8GB 显存」备选，按 ADR-0002 新 Adapter 设计，需在 #136 决策是否纳入本图范围。
- **8GB 可行性**：按现状独立 xpixel 不可行；ComfyUI fp8 路线有希望但官方 8.4GB 略超 8GB，**必须在实现前/首个实现票真机实测**（建议把「8GB ComfyUI + LoRA + fp8 单图耗时/峰值」列为独立核验项，结果决定是否要换 M4 16GB Mac）。若 8GB 失败，#136 雾区「量化/换机/替代模型」应优先考虑换 Apple Silicon 机跑 MLX 4-bit，而非临时量化 hack。
- **Caption 语义缺口**：xpixel 服务/管线不接受自由 prompt，只有 30 条离散模板；与 #136「Caption 照跑驱动变换方向」不一致。需明确：图生像素图把 Caption 仅作为溯源记录（不驱动样式），还是修改/训练模型引入 caption 条件（成本高）。建议 v1 在文档/UI 语义上明确像素化的「方向」由 outline_mode/transparent/target 尺寸控制，Caption 记录源图特征用于溯源与素材描述。
- **许可策略**：作者声明输出自由使用 + 权重 CC BY-SA 4.0；建议 v1 在 Asset 生成参数与导出 metadata 记录模型/LoRA 署名，不将权重纳入 toresa 仓库/镜像分发；若未来分发权重再做合规评审。
