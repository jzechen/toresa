# 文生像素图 ComfyUI 兼容开源模型选型调研（票 #137）

日期：2026-12-17 ｜ 关联：issue [#137](https://github.com/jzechen/toresa/issues/137)，地图 [#136](https://github.com/jzechen/toresa/issues/136) ｜ 方法：一手来源核验（Hugging Face 模型卡/API/文件清单、GitHub 源码、ComfyUI 官方文档/官方 workflow 模板/ComfyUI 源码）+ 对官方样例图的逐像素实测分析

> 依据级别标注：**官方** = 模型卡/README/官方文档原话；**源码/实测** = 直接核验仓库源码，或本调研下载官方样例图后的像素分析（非目标机模型推理）；**估算** = 按公开规格推算，未在目标机（Windows / 8GB 显存）实测。

## TL;DR

- **首选（真像素 + 透明 + 8GB 最稳，但需引入新轻量底座与自定义节点）：Solstice 62M（d62-1211，Turbo 20-step） + ComfyUI 自定义节点包 `comfyui-pixel-art-nodes`（Pixel Art Nodes） + Prism 60M 文本编码器**。
  - 官方定位即「text in, 32×32 pixel-art sprite out」：原生 32×32 RGBA 二值透明、真实 1× 像素格，无需降采样抠图（[模型卡](https://huggingface.co/ThalisAI/solstice-62m-pixel-art)，**官方**）。本调研对官方示例 PNG（256×256 RGBA，8× 最近邻放大）实测：4×4 与 8×8 块完全一致率均 1.000、alpha 仅 {0, 255} 两个值（**实测**）。
  - 显存：ComfyUI 示例工作流实测峰值 **2 GB VRAM**（Prism 60M 编码器；T5Gemma-2b 版为 6 GB），模型卡称整套 1.0–1.4 GB（PyTorch 分配，CUDA context 另加 ~0.5GB）（[节点仓库 README](https://github.com/thalismind/comfyui-pixel-art-nodes)、[模型卡](https://huggingface.co/ThalisAI/solstice-62m-pixel-art)，**官方**）。8GB 目标机无压力。
  - 速度：Turbo 20-step 单张 1.28s（PyTorch）/ 0.48s（ONNX）于 RTX PRO 5000 Blackwell；开启 CUDA graph 后 PyTorch 0.18s（**官方**，见模型卡 Speed 表）。8GB 卡属**估算** 1–4s/张。
  - API-format：节点仓库直接提供 **API 格式** 示例工作流（[`solstice.api.json`](https://github.com/thalismind/comfyui-pixel-art-nodes/blob/main/example_workflows/api/solstice.api.json)、[`prism.api.json`](https://github.com/thalismind/comfyui-pixel-art-nodes/blob/main/example_workflows/api/prism.api.json)），核心节点 `PixelArtModelPicker` / `PixelArtTextEncoderLoader` / `PixelArtClipEncode` / `PixelArtSampler` / 原生 `SaveImage`；只需把 prompt/seed 换成 `${prompt}`/`${seed}`，不使用 `${width}`/`${height}`（toresa 适配器允许模板不含宽高占位符，见 [comfyui.go](https://github.com/jzechen/toresa/blob/main/back/pkg/manager/generation/comfyui.go#L421-L480)）。
  - 许可证：Solstice 图像模型与节点代码均为 **Apache-2.0**（[LICENSE](https://huggingface.co/ThalisAI/solstice-62m-pixel-art/blob/main/LICENSE)、[节点 LICENSE](https://github.com/thalismind/comfyui-pixel-art-nodes/blob/main/LICENSE)，**官方**）；**注意文本编码器 Prism 60M / T5Gemma-2b 是 Gemma Model Derivative，适用 Gemma Terms of Use**（Google 不主张 Outputs 权利，但有 Prohibited Use Policy 与分发/Hosted Service 条款，见 §5）。
  - 主要代价：不是已部署底座；需安装自定义节点包（Comfy Registry 可装，要求 `transformers>=4.57,<6` 等，见 [requirements.txt](https://github.com/thalismind/comfyui-pixel-art-nodes/blob/main/requirements.txt)）；输出固定 32×32（64px 有实验 head）；训练数据含少量成人艺术裸露且输出未过滤，需配合 toresa 初筛；prompt 有固定语序偏好（subject → colors/materials → parts → pose → view → facing，约 8–25 词）。
- **若硬性要求复用已部署底座 FLUX.2-klein-4B：首推 `Limbicnation/pixel-art-lora`（Apache-2.0，4-step distilled，LoRA ~310 MiB）**，备选 `adirik/pixel-art-lora-flux.2-klein-4B`（Apache-2.0，base-4B，~352 MiB）。
  - **但必须降预期**：两者官方样例均为 512×512 **RGB 伪像素风**（本调研实测 Limbicnation 样例 PNG：57,876 / 20,498 种颜色、4×4 精确块一致率仅 1.7% / 10.2%，且 PNG color type=2 **无 alpha 通道**；模型卡宣称「512x512 RGBA with transparent backgrounds」与样例不符）。要得到真 1× 与透明需自己加降采样/量化/抠图后处理，且 8GB 显存需 offload/量化（ComfyUI 官方标称 4B distilled 8.4GB、base 9.2GB，已略超 8GB，见 [ComfyUI 教程](https://docs.comfy.org/tutorials/flux/flux-2-klein)，**官方**）。
- **SDXL 系备选：`nerijs/pixel-art-xl`**（170 MiB，45.9k 下载/673 likes，CreativeML OpenRAIL-M；README 明示 **8× 最近邻降采样**才像素完美；可叠加 LCM LoRA 8 步 1.5 CFG）。同样 512/1024 伪像素、无 alpha、需后处理；SDXL fp16 单文件 6.94GB，8GB 需 offload（**估算**可行）。
- **其他：**`tarn59/pixel_art_style_lora_z_image_turbo`（Apache-2.0，170 MiB，24.7k 下载）可配 Z-Image Turbo（Apache-2.0，6B），但 Z-Image 官方只写 16GB VRAM，8GB 需 int8 6.2GB / nvfp4 4.5GB + offload 实测；样例 1024×1024 RGB 伪像素。`svntax-dev/pixel_spritesheet_4walk_small_lora_v1` 仅做 4×4 spritesheet/32×32 角色，作者明确写 **distilled 模型会毁像素、须用 base-4B**，不作通用 t2p。**`rhinoc/xpixel-flux2` 不支持纯文生像素图**（仅 img2img；30 条离散 prompt 是 5 尺寸×3 描边×2 RGB/SBS 的固定转换模板缓存），留给 #138 图生像素票，见 §2。

---

## 1. 背景、约束与核验方法

- 目标链路（地图 #136）：文生像素图 = 「源素材 → Caption → 文本驱动生成像素图 → 初筛/入库 → 终审」，走 Windows 同机 ComfyUI 单实例（32GB RAM / 8GB VRAM），经 toresa ComfyUI Adapter 轮询 `/prompt` → `/history` → `/view`（[docs/integrations/comfyui-adapter.md](../integrations/comfyui-adapter.md)、ADR-0002/0003/0010）。
- 本票只选型 + 核验事实：许可证、8GB 可行性、ComfyUI 原生/自定义节点兼容与 API-format workflow、像素纯度/native 1×、透明、分辨率、耗时、权重体量与下载源；**优先复用已部署底座**（FLUX.2-klein-4B、SDXL 系）。
- 核验途径：
  1. Hugging Face 模型 API / 文件清单（大小、许可证 tag、base_model、gated 状态）与模型卡原始 README；
  2. GitHub 仓库源码与文件（xpixel 的 `prompts.py` / `preencode_prompts.py` / `pipeline_torch.py`；Solstice 节点包 `example_workflows/api/*.json`、`docs/nodes.md`、`requirements.txt`）；ComfyUI 源码（`comfy/lora.py`、`comfy/model_base.py`、`comfy/supported_models.py`、`comfy/utils.py`、`nodes.py`）与 ComfyUI 官方文档/官方 workflow 模板；
  3. 下载官方样例图做像素级分析（颜色数、块一致率、alpha/color type），仅用于证伪/证实「native 1× / 透明」宣传，不等同于目标机推理。

---

## 2. 必核事实：`rhinoc/xpixel-flux2` 是否支持纯文生像素图？30 条 prompt 缓存是什么？

**结论：不支持纯文生像素图（无 text-to-image 入口），它是图生像素（img2img）模型；30 条离散 prompt 是固定的「把输入图转成像素画」控制模板缓存，不是可描述主体的自由文本提示词。**

- 定位与接口（**官方**）：模型卡标题「True 1x native pixel-art & transparent RGBA sprite LoRA for FLUX.2-klein-4B」，`pipeline_tag: image-to-image`；CLI 为 `xpixel input.png -o sprite_1x.png --size 64`，Python API 为 `pipe.pixelate(Image.open("input.png"), target_long=64, outline_mode=2)`，仓库无文生图入口（[HF 模型卡](https://huggingface.co/rhinoc/xpixel-flux2)、[GitHub README](https://github.com/rhinoc/xpixel-flux2)，**官方**）。
- 源码核验（**源码**）：`XPixelTorchPipeline.pixelate(image, ...)` 强制接收 PIL image，先把输入图 VAE 编码成 `cond` 再与噪声拼接采样（[pipeline_torch.py](https://github.com/rhinoc/xpixel-flux2/blob/main/src/xpixel/pipeline_torch.py)）。
- 30 条 prompt 的生成逻辑（**源码**）：[`src/xpixel/prompts.py`](https://github.com/rhinoc/xpixel-flux2/blob/main/src/xpixel/prompts.py) 的 `all_discrete_prompts()` 遍历 **5 种尺寸**（16/24/32/48/64，对应 scale 16/16/8/8/8）× **3 种描边模式**（1 lineless / 2 natural thin / 3 1px dark）× **2 种输出**（RGB / SBS RGBA）= **30 条**（可选 `include_monochrome=True` 变 60 条）。每条模板都是固定转换语：「Convert this exact image into authentic hand-drawn `<尺寸>` pixel art ... Strictly preserve the exact original colors, brightness, contrast, lighting, and background ...」；SBS 模板追加「Side-by-side native RGBA sprite sheet: left half ... right half ... alpha silhouette mask」。**模板没有主体描述槽位**，按输出尺寸/描边/是否透明从缓存查表；`pipeline_torch.py` 若 `prompt not in self.prompt_cache` 直接 `KeyError`。
- 缓存机制（**官方/源码**）：[`train/preencode_prompts.py`](https://github.com/rhinoc/xpixel-flux2/blob/main/train/preencode_prompts.py) 用 `Flux2KleinPipeline` 的 Qwen3-4B 文本编码器把 30 条 prompt 预编码、截断到 **128 token**，存成 `prompt_cache_128.pt`（HF 上 59,138,561 字节 ≈ 56 MB）。推理端只加载 LoRA + 该缓存，**不加载 ~8GB 文本编码器**；配合 `KV@s1` 静态 KV 缓存实现 4-step 提速（GitHub README、HF 文件清单，**官方**）。注意：这是 xpixel 自带 Python pipeline 的优化；在 stock ComfyUI 里用 `Load LoRA` 仍需正常加载 Qwen3-4B 文本编码器，缓存与 KV 缓存优化不自动生效。
- ComfyUI 兼容性与「纯文生」可行性：HF 模型卡称 `flux2_pixel_lora_v8_5_1.safetensors`（96,365,576 字节 ≈ 92 MiB，`transformer.*`、rank=32、100 layers）「natively compatible with Diffusers, ComfyUI Load LoRA」；ComfyUI 源码中 `Flux2` 继承 `Flux`（[model_base.py](https://github.com/comfyanonymous/ComfyUI/blob/master/comfy/model_base.py#L1129)），LoRA key 映射支持 `transformer.*`（[lora.py](https://github.com/comfyanonymous/ComfyUI/blob/master/comfy/lora.py#L276-L289)），故 LoRA 文件可被 stock `LoraLoader`/`LoraLoaderModelOnly` 尝试加载（**源码**；具体需真机核 `lora key not loaded` 警告）。但其 LoRA + 模板均围绕「图生像素」训练；在空 latent 上做 txt2img 属分布外用法、无文档/无质量背书；且官方强调的 1× Exact Lattice Medoid 读回、SBS 透明融合、去白边都在 Python 后处理里，stock ComfyUI 只有 LoRA 本体。
- 结论：**#137（文生像素图）不选 xpixel 作为候选实现**；它在 #138（图生像素图接入形态与 8GB 可行性）继续评估（其 Python pipeline：RTX 3090 bf16 峰值 ~10.1GB；MLX 4-bit（仅 Apple Silicon）2.18GB 权重 / ~3.8GB 峰值；代码 Apache-2.0、权重 CC BY-SA 4.0）。

---

## 3. 候选逐项核验

### 3.1 Solstice 62M（ThalisAI）— 专用原生 32×32 真像素模型（首选，需自定义节点）

- 来源：模型 [ThalisAI/solstice-62m-pixel-art](https://huggingface.co/ThalisAI/solstice-62m-pixel-art)（当前 d62-1211；曾名 solstice-80m-pixel-art）；ComfyUI 节点包 [thalismind/comfyui-pixel-art-nodes](https://github.com/thalismind/comfyui-pixel-art-nodes)（Comfy Registry `comfyui-pixel-art-nodes`，Apache-2.0）；文本编码器 [Solstice Prism 60M](https://huggingface.co/ThalisAI/solstice-prism-60m-t5gemma2b) / [Prism 140M](https://huggingface.co/ThalisAI/solstice-prism-140m-t5gemma2b) / 原始 [google/t5gemma-2b-2b-ul2](https://huggingface.co/google/t5gemma-2b-2b-ul2)（gated）。
- 能力与像素纯度（**官方**）：文本直接生成 **32×32 RGBA** 像素 sprites，在 32×32 像素空间直接采样，宣称「draws RGBA sprites at their real size, with clean binary transparency: no downscaling and no background removal」；rectified-flow hourglass DiT，61.6M 参数；训练数据约 424,000 张 32×32 精灵（多数由 Krea 2 + Pixel Art LoRAs 生成、人工审阅与配文）；prompt 模板自动包 `pixel art, 32px, <prompt>`。
- 透明与 1× 实测（**实测**）：官方示例 `example_workflows/solstice.png` 为 256×256 RGBA（8× 最近邻放大），实测 4×4、8×8 块完全一致率均为 **1.000**，alpha 仅 **{0, 255}**（二值透明），32×32 网格共 457 种颜色；PNG 内嵌 API prompt 与 `prism.api.json` 一致。
- 分辨率：原生固定 32×32；64px 有实验 head [ThalisAI/solstice-62m-head64-experimental](https://huggingface.co/ThalisAI/solstice-62m-head64-experimental)（Apache-2.0，由节点包 `Pixel Art Head Loader`/`Head Sampler` 接入，README 称「a modest step over a 2× enlargement」）；节点包另有 Region Grid（如 32×64、64×64 拼接）、Outpaint、Tileset（32×32 16-tile Wang set）、Turnaround/Walk Cycle 等（**官方**）。
- 模型变体与体量（**官方**，HF 文件清单）：
  - d62-1211 Turbo 20-step（推荐起点）：PyTorch fp32 247,264,248 B（~236 MB）/ bf16 127,228,680 B（~121 MB）；ONNX fp32 252,681,919 B / bf16 128,688,906 B / int8 73,741,768 B。
  - Regular（30 Heun steps, CFG 4）：PyTorch fp32 246,277,464 B / bf16 126,734,944 B。
  - 另有 Turbo 10/5/2-step、Guidance 40-step（变体规格见模型卡 Pick a model 表）。
  - 文本编码器：Prism 60M fp32 232,170,616 B / bf16 117,114,952 B / fp8 60 MB；Prism 140M 552 MB（fp8 140MB）；[T5Gemma-2b encoder fp8](https://huggingface.co/ThalisAI/solstice-t5gemma-2b-encoder-fp8) 2.62GB（ungated，2.4GB 显存）；完整 T5Gemma-2b 11.2GB（gated，bf16 4.9GB 显存）。Prism 需从 0 下载（无 gate），质量略逊于 T5Gemma-2b（README：主体/布局通常一致，细节/配色可能不同）。
- 速度（**官方**，RTX PRO 5000 Blackwell，batch 1，PyTorch bf16 eager，括号为 `--cuda-graph`）：Turbo 20-step 1.28s（0.18s）；Turbo 10-step 0.65s（0.092s）；Turbo 5-step 0.33s（0.046s）；Regular 6.60s（0.94s）；ONNX fp32 Turbo 20-step 0.48s。Prism 60M 全链（l62-1204 实测）20-step batch 1 1.32s、峰值 GPU 内存 0.5GB（PyTorch 分配；T5Gemma-2b bf16 为 4.9GB 分配）。**目标机 8GB 卡耗时属估算**：按此量级 + 常见 8GB 卡（如 RTX 3070/4060）约为 1–4s/张（Turbo 20-step，含文本编码），需真机确认。
- 8GB 显存（**官方**）：ComfyUI 示例工作流实测峰值：Solstice native + Prism 60M **2 GB**，Solstice native + T5Gemma-2b **6 GB**，ONNX 版 **6 GB**，Nyx native **1 GB**（[节点仓库 README](https://github.com/thalismind/comfyui-pixel-art-nodes)）。模型卡称 Prism 下 1.0–1.4GB、T5Gemma-2b 约 6GB；Prism 60M 显存 1.0–1.4GB 含 CUDA context 约 +0.5GB。**8GB 可行且余量充足**。
- ComfyUI 集成（**官方/源码**）：
  - 自定义节点包安装：ComfyUI Manager 搜 **Pixel Art Nodes**（publisher `thalisai`）/ `comfy node install comfyui-pixel-art-nodes` / 手动 clone 到 `ComfyUI/custom_nodes/comfyui-pixel-art-nodes` 并在 ComfyUI 的 Python 环境 `pip install -r requirements.txt`（`transformers>=4.57,<6`、`sentencepiece`、`safetensors`、`huggingface_hub`、`pillow`、`numpy`、`scipy`；ONNX 另装 `onnxruntime` 或 `onnxruntime-gpu` >=1.18）。**仓库测试在 pinned ComfyUI checkout 上跑**，但未声明支持的最老 ComfyUI 版本 → 真机核对项。
  - 节点 API workflow：示例 [`solstice.api.json`](https://github.com/thalismind/comfyui-pixel-art-nodes/blob/main/example_workflows/api/solstice.api.json) / [`prism.api.json`](https://github.com/thalismind/comfyui-pixel-art-nodes/blob/main/example_workflows/api/prism.api.json)（**API 格式**，非 UI 格式，可直接作 toresa 模板基础）；class_type：`PixelArtModelPicker`、`PixelArtTextEncoderLoader`、`PixelArtClipEncode`、`PixelArtSampler`、`SaveImage`。toresa 占位符：`PixelArtClipEncode.inputs.prompt` 填 `${prompt}`，`PixelArtSampler.inputs.seed` 独占整值填 `${seed}`；输出用原生 `SaveImage`（`outputs.<node>.images`），toresa `firstComfyOutput` 兼容（[comfyui.go](https://github.com/jzechen/toresa/blob/main/back/pkg/manager/generation/comfyui.go#L237-L247)）。无 `${source}`、无需 `${width}`/`${height}`（32×32 固定；toresa 占位符为可选，见 `renderComfyWorkflow`）。
  - 模型下载：节点通过 `huggingface_hub` 从 pinned revision 自动下载到 `ComfyUI/models/pixel_art/`（校验 size 与 SHA-256；支持 `HF_TOKEN`/`HF_ENDPOINT`/`HF_HOME`/`HF_HUB_OFFLINE`，可手动预置文件离线运行）；Prism 的 `allow_download=true` 自动下载到 `models/text_encoders/<repo name>/`；T5Gemma-2b 需接受 Gemma 条款并登录 HF，或用 ungated 的 fp8 编码器（2.62GB）或 Prism（232MB）。真机核对首次下载/离线预置。
  - 输出：`IMAGE` 为 BHWC RGBA，`MASK` 1 表示透明；`SaveImage` 用 `Image.fromarray` 直接保存 PNG，RGBA 应保留 alpha（ComfyUI [nodes.py](https://github.com/comfyanonymous/ComfyUI/blob/master/nodes.py#L1669-L1728)，**源码**；需真机核 `/view` 下载与入库后 alpha 不丢）。
- 质量/局限（**官方**，模型卡 Known limitations）：张开手掌常出现掌纹/符号；数量 ≥4 的小物件计数不稳（骰子五点约 38/64 正确，红桃五约 12/64）；训练数据含成年人艺术裸露、输出未过滤；无艺术家/角色名与风格词训练（可用 LoRA/微调补）；不擅长 `pixel art`/`sprite` 词（模板自动加前缀，prompt 应写主体/颜色/部件/姿态/视角/朝向，小写逗号分隔 8–25 词）；短词（"red potion"）可用。对比评测：短词 60+/64 可读；绑定属性 16 对 ×8 seed 命中 0.789（Turbo 20-step）。
- 备选同系：`Bhoidy/nyx-image-36m`（Apache-2.0，35.99M，原生 32×32 RGBA，节点包支持，VRAM 示例 1GB；未深挖质量）；节点包自带多视觉增强（调色板锁定 `pico8`/`gb`/`nes`/`endesga32`、转面、走路循环等），对像素图产品化有加分。
- 许可证：模型 Apache-2.0（[LICENSE](https://huggingface.co/ThalisAI/solstice-62m-pixel-art/blob/main/LICENSE)）；节点代码 Apache-2.0；**文本编码器 Prism 60M/140M 与 T5Gemma-2b 是 Gemma Model Derivative，适用 Gemma Terms of Use**（详见 §5）。训练数据由 Krea 2 + Pixel Art LoRAs 生成后人工筛选，模型卡声明模型 Apache-2.0；数据集本身不重分发。

### 3.2 FLUX.2-klein-4B 像素 LoRA 候选（复用已部署底座）

**共同底座事实**：`black-forest-labs/FLUX.2-klein-4B`（distilled 4-step）与 `FLUX.2-klein-base-4B`（undistilled）均为 Apache-2.0，4B rectified-flow transformer，支持 text-to-image 与多参考编辑（[模型卡](https://huggingface.co/black-forest-labs/FLUX.2-klein-4B)，**官方**）。BFL 模型卡写「fits in ~13GB VRAM and is accessible on NVIDIA RTX 3090/4070 and above」；ComfyUI 官方教程写 distilled「~1.2s (5090) · 8.4GB VRAM」、base「~17s (5090) · 9.2GB VRAM」（[ComfyUI FLUX.2 Klein 教程](https://docs.comfy.org/tutorials/flux/flux-2-klein)，**官方**）。

**官方 ComfyUI 打包与体量**（**官方**，HF 文件清单）：
- Comfy-Org 打包（[Comfy-Org/Flux-2-Klein-4B](https://huggingface.co/Comfy-Org/Flux-2-Klein-4B)）：`split_files/diffusion_models/flux-2-klein-4b.safetensors` 7,751,105,712 B（distilled bf16）、`flux-2-klein-base-4b.safetensors` 7,751,105,712 B；`text_encoders/qwen_3_4b.safetensors` 8,044,982,048 B、`qwen_3_4b_fp4_flux2.safetensors` 3,848,213,998 B；`vae/flux2-vae.safetensors` 336,211,292 B。
- BFL fp8 单文件：[FLUX.2-klein-4b-fp8](https://huggingface.co/black-forest-labs/FLUX.2-klein-4b-fp8) `flux-2-klein-4b-fp8.safetensors` 4,070,624,520 B；[base-fp8](https://huggingface.co/black-forest-labs/FLUX.2-klein-base-4b-fp8) 4,089,498,488 B。
- 社区 GGUF（第三方，含 ComfyUI-GGUF 自定义节点）：[unsloth/FLUX.2-klein-4B-GGUF](https://huggingface.co/unsloth/FLUX.2-klein-4B-GGUF) Q4_K_M 2,604,311,104 B / Q8_0 4,300,644,928 B / Q2_K 1,827,807,808 B。
- 官方 ComfyUI 模板 `image_flux2_klein_text_to_image.json`（[Comfy-Org/workflow_templates](https://github.com/Comfy-Org/workflow_templates/blob/main/templates/image_flux2_klein_text_to_image.json)，**官方**）为 **UI 格式 + subgraph**，核心节点（subgraph 内）：`UNETLoader`、`CLIPLoader`（type `flux2`）、`VAELoader`、`CLIPTextEncode`、`EmptyFlux2LatentImage`（1024×1024）、`Flux2Scheduler`（distilled 4 步 / base 20 步）、`CFGGuider`（distilled CFG 1 + `ConditioningZeroOut` / base CFG 5）、`KSamplerSelect`（euler）、`SamplerCustomAdvanced`、`RandomNoise`、`VAEDecode`、`SaveImage`。LoRA 用原生 `LoraLoaderModelOnly` / `LoraLoader`：ComfyUI 源码 `Flux2` 继承 `Flux`，`comfy/lora.py` 对 Flux 系支持 `transformer.*` 等 diffusers/PEFT key 映射（[lora.py](https://github.com/comfyanonymous/ComfyUI/blob/master/comfy/lora.py#L276-L289)、[model_base.py](https://github.com/comfyanonymous/ComfyUI/blob/master/comfy/model_base.py#L1129)，**源码**）；`LoraLoader`/`LoraLoaderModelOnly` 为内置节点（[LoraLoader 文档](https://github.com/Comfy-Org/docs/blob/main/built-in-nodes/LoraLoader.mdx)、[LoraLoaderModelOnly 文档](https://github.com/Comfy-Org/docs/blob/main/built-in-nodes/LoraLoaderModelOnly.mdx)）。把官方模板导出为 API 格式后，需在 `EmptyFlux2LatentImage` 与 `Flux2Scheduler` 填 `${width}`/`${height}`、`RandomNoise.noise_seed` 填 `${seed}`、`CLIPTextEncode.text` 填 `${prompt}`（真机核对 API 导出与 subgraph 展平）。

#### 3.2.1 `Limbicnation/pixel-art-lora`（FLUX.2-klein-4B distilled LoRA）— 已部署底座首推

- 来源与体量（**官方**，[HF 模型卡](https://huggingface.co/Limbicnation/pixel-art-lora)/文件清单）：Apache-2.0；`pytorch_lora_weights.safetensors` 325,280,664 B、`pytorch_lora_weights.comfyui.safetensors` 325,276,656 B（~310 MiB）、`comfyui_workflow.json` 6,774 B、14 张样例 PNG；rank 64 / alpha 128 / rsLoRA；训练 1000 步、512×512、base `black-forest-labs/FLUX.2-klein-4B`（config 写 distilled 4-step）；15,739 下载 / 68 likes（HF API 快照）。
- 官方用法：触发词 `pixel art sprite, ..., game asset, transparent background`；4 steps、CFG 1.0、512×512、euler；LoRA strength 0.85–1.4（测试范围）；ComfyUI 文档给 Load LoRA 步骤并附 workflow。
- ComfyUI workflow 核验（**源码**）：`comfyui_workflow.json` 是 UI 格式，节点为内置 `CheckpointLoaderSimple`（`flux2-klein/FLUX.2-klein-4B.safetensors`）、`LoraLoader`（1.0/1.0）、`CLIPTextEncode`、`EmptyLatentImage`（512×512）、`KSampler`（4 步、CFG 1.0、euler、normal）、`VAEDecode`、`SaveImage`。**问题**：官方 FLUX.2 klein 打包是 split 文件（UNETLoader+CLIPLoader+VAELoader），仓库未见名为 `flux2-klein/FLUX.2-klein-4B.safetensors` 的 all-in-one checkpoint；且 `KSampler + scheduler normal` 与官方 `Flux2Scheduler`（euler）不同。接入时须改用官方模板节点结构 + `LoraLoaderModelOnly`，不可直接套用该 UI workflow（真机核对项）。
- 像素纯度 / 透明实测（**实测**，官方样例）：样例 `01_...knight...png` 与 `07_...slime...png` 均为 **512×512 RGB PNG（color type=2，无 alpha 通道）**；颜色数 57,876 / 20,498；4×4 块完全一致率 1.7% / 10.2%，8×8 0.0% / 1.8%（容差 12 时 8×8 为 35.4% / 36.3%）。判定：**伪像素风格（平滑抗锯齿、非 1× 硬边格、非限定调色板），且官方样例不支持模型卡宣称的「RGBA transparent backgrounds」**。要落地真像素需后处理（降采样/居中值/量化，如 512→64 或 128，再 nearest 预览）与背景移除（rembg 等）；「transparent background」目前只是 prompt 语义，不能当原生 alpha。
- 训练数据/许可证一致性风险（**官方**）：README 称数据集 CC0、1,010 张、synthetic 合规；但 [Limbicnation/pixel-art-character](https://huggingface.co/datasets/Limbicnation/pixel-art-character) 数据集卡写 **Apache-2.0、500 条、synthetic-data、base 模型为 Z-Image-Turbo / Qwen-Image-Edit-2511 / fal Qwen-Multiple-Angles-LoRA（均 Apache-2.0）、约 10–15% partially NSFW**。两处自相矛盾；模型权重声明 Apache-2.0，但训练数据来源表述不可靠，商用 provenance 风险须产品/法务留意；且样例无透明通道与「1 失败 due to content filter」提示内容过滤行为需真机观察。
- 8GB 可行性（**官方/估算**）：底座官方 8.4GB VRAM（distilled）已超 8GB；可用 fp8 单文件（4.07GB）+ qwen fp4（3.85GB）或 GGUF Q4_K_M（2.6GB，需 GGUF 自定义节点）+ ComfyUI offload，但 LoRA 与量化/offload 组合、峰值与耗时**未实测**（估算 8GB 卡 512×512 4-step 约 10–40s，含冷加载更高）。LoRA 仅 ~310MiB，加载快。

#### 3.2.2 `adirik/pixel-art-lora-flux.2-klein-4B`（FLUX.2-klein-base-4B LoRA）

- 来源/体量（**官方**，[HF 模型卡](https://huggingface.co/adirik/pixel-art-lora-flux.2-klein-4B)）：Apache-2.0；`pixelart_lora.safetensors` 369,644,416 B（~352 MiB）；rank 128 / alpha 64 / rsLoRA；触发词 `PXART4`；base 为 **FLUX.2-klein-base-4B（undistilled）**；训练集 [bghira/free-to-use-pixelart](https://huggingface.co/datasets/bghira/free-to-use-pixelart) 的 463 张 64×64 原图，上采样到 512×512 训练（数据集卡 MIT，来源 PixilArt，2024-05 快照称允许商用）；2,811 下载 / 0 likes。模型卡只给 diffusers `AutoPipelineForText2Image` 示例，无推理超参/ComfyUI workflow。
- 像素纯度/透明（**实测**，官方样例 jpg 512×512 RGB）：46,034 色；4×4 容差 12 块一致率 76.7%、8×8 63.6%（JPEG 压缩使判断偏保守）；**无 alpha（JPEG）**；结合 64×64 上采样训练，预期需降采样回 1×（512→64/128）且非严格调色板/透明。
- 8GB 可行性（**官方/估算**）：训练底座是 **base-4B**，ComfyUI 官方 base VRAM 9.2GB（5090）高于 distilled 的 8.4GB；若用 distilled 4B 挂载可能有效（xpixel 展示过 base-trained LoRA 零样本挂 distilled 的可行案例，但 svntax 又提示 distilled 会毁其像素 LoRA 质量，说明依 LoRA 而异）→ 需真机对比 base/distilled 质量与显存；8GB 需量化/offload。base 模型默认 20 步/CFG 5，耗时显著高于 distilled（官方 5090 约 17s vs 1.2s；8GB 估算 30–90s，且下载体积更大）。

#### 3.2.3 `svntax-dev/pixel_spritesheet_4walk_small_lora_v1`（4×4 精灵表 LoRA，仅特定用途）

- 来源/体量（**官方**，[HF 模型卡](https://huggingface.co/svntax-dev/pixel_spritesheet_4walk_small_lora_v1)）：Apache-2.0；base **FLUX.2-klein-base-4B**；`pixel_4walk_small_flux2_klein_base_4b_v1.safetensors` 92,426,736 B（~88 MiB），另有 2750 步版同大小；附 UI 格式 workflow（含 `subgraph`，核心节点 + 可选 `CLIPLoaderGGUF`/ComfyUI-GGUF，可换回 `CLIPLoader`）；2,601 下载 / 49 likes；训练数据/提示词覆盖 4×4 行走帧表（32×32 角色），512×512 训练、建议 4× 降采样（512→128）、k-centroid 改善像素完美。
- 关键声明（**官方**）：「Does this LoRA work with FLUX.2 Klein 4B distilled? No. It's technically compatible, but the distilled model ruins the quality of the pixels and the consistency. Use the base model.」
- 结论：不是通用单图 t2p 模型，适合「角色 spritesheet/多帧」专项；若 #137 只需单帧像素图不首选；同时其蒸馏不兼容声明提醒我们 FLUX.2 klein 的各 LoRA 必须逐一对齐 distilled/base 真机验证。API 可行性：其 workflow 为 UI 格式 + subgraph，需导出 API + 替换 GGUF 节点；输出固定 512×512 需后处理降采样到 128×128（4×）。

#### 3.2.4 其他 FLUX 系排除项

- FLUX.1-dev 像素 LoRA（如 [UmeAiRT/FLUX.1-dev-LoRA-Modern_Pixel_art](https://huggingface.co/UmeAiRT/FLUX.1-dev-LoRA-Modern_Pixel_art)）：LoRA 自身 MIT，但底座 FLUX.1-dev 为非商用许可且未部署，排除。
- `artificialguybr/PIXELART-REDMOND-FLUXKLEIN9B`：base 是 FLUX.2-klein-9B（9B），8GB 与已部署 4B 均不匹配，排除。

### 3.3 SDXL 系像素 LoRA（复用已部署 SDXL 底座的成熟备选）

**共同底座**：[stabilityai/stable-diffusion-xl-base-1.0](https://huggingface.co/stabilityai/stable-diffusion-xl-base-1.0)（CreativeML OpenRAIL++-M，[LICENSE](https://huggingface.co/stabilityai/stable-diffusion-xl-base-1.0/blob/main/LICENSE.md)，**官方**）。文件体量（HF 文件清单）：单文件 fp16 `sd_xl_base_1.0.safetensors` 6,938,078,334 B（~6.46 GiB）；diffusers 分件 fp16 UNet 5,135,149,760 B、text_encoder fp16 246,144,152 B、text_encoder_2 fp16 1,389,382,176 B、VAE fp16 167,335,342 B。官方模型卡未给 8GB VRAM 承诺；单文件 fp16 ~6.9GB 加激活/LoRA 在 8GB 上需 ComfyUI offload（**估算**可跑，真机核对）。

#### 3.3.1 `nerijs/pixel-art-xl`（SDXL LoRA）— SDXL 系首推

- 来源/体量（**官方**，[HF 模型卡](https://huggingface.co/nerijs/pixel-art-xl)）：`pixel-art-xl.safetensors` 170,543,052 B（~163 MiB）；license `creativeml-openrail-m`；base `stabilityai/stable-diffusion-xl-base-1.0`；45,932 下载 / 673 likes（生态最成熟）；无需触发词（实例 prompt 为 `pixel art`，示例 `pixel art, a cute corgi, simple, flat colors`）。
- 用法（**官方**）：README 明确「**Downscale 8 times to get pixel perfect images (use Nearest Neighbors)**」；「Use a fixed VAE to avoid artifacts (0.9 or fp16 fix)」；「Don't use refiner」；「Works great with only 1 text encoder」「No trigger keyword required」「Works with isometric and non-isometric」；性能建议叠加 [LCM LoRA SDXL](https://huggingface.co/latent-consistency/lcm-lora-sdxl)（OpenRAIL++，`pytorch_lora_weights.safetensors` 393,855,224 B，2–8 步），**8 steps、guidance 1.5、LoRA 权重 1.2**（diffusers `set_adapters(["lora","pixel"], adapter_weights=[1.0,1.2])`）。LCM LoRA 模型卡确认 SDXL 用 `LCMScheduler` 2–8 步、guidance 1–2（**官方**）。
- 分辨率/纯度/透明（**实测** + 官方）：官方样例为 1024×1024 JPEG；样例 1：22,383 色，8×8 容差 12 块一致率 89.2%（明显 8× 块状伪像素）；样例 2：216,946 色，8×8 容差 12 仅 42.2%（更接近插画抗锯齿）。README 要求用户自己 8× nearest 降采样（1024→128 或 512→64）得到像素完美；**无透明背景**（JPEG，无 alpha），需抠图后处理。
- ComfyUI/API（**官方/源码**）：stock ComfyUI 流程 `CheckpointLoaderSimple`（SDXL）→ `LoraLoader`（pixel-art-xl，可链第二个 `LoraLoader` 装 LCM LoRA）→ `CLIPTextEncode` ×2 → `EmptyLatentImage` → `KSampler`（LCM 8 步 / 常规更多步）→ `VAEDecode` → `ImageScale`（内置节点，`upscale_method: nearest-exact`，见 [nodes.py](https://github.com/comfyanonymous/ComfyUI/blob/master/nodes.py#L1892-L1902)）→ `SaveImage`；占位符 `${prompt}`/${seed}/${width}/${height} 均可注入，API 格式由 UI「Export (API)」或手写 JSON 均可（核心节点全内置，无自定义节点依赖）。真机核对 `ImageScale` 512→64/1024→128 的像素质量与 `SaveImage` 输出。
- 8GB/速度（**估算**）：SDXL fp16 + LoRA + LCM 8 步在 8GB 卡（offload）预计 3–10s/512×512（3090/4090 上通常 1–3s，但非官方数字）；显存紧张时比 FLUX.2 klein 更成熟可控；缺点是 2023 年模型，像素风格与构图控制弱于新模型，仍需后处理 + 抠图。

#### 3.3.2 `artificialguybr/PixelArtRedmond`（SDXL LoRA）

- 来源/体量（**官方**，[HF 模型卡](https://huggingface.co/artificialguybr/PixelArtRedmond)）：license `creativeml-openrail-m`；base SDXL 1.0；`PixelArtRedmond-Lite64.safetensors` 170,540,052 B（~163 MiB）；触发词 `Pixel Art, PixArFK`；1,597 下载 / 90 likes；模型卡仅一句「基于 SDXL 1.0 在大型数据集微调」，无分辨率/降采样/透明/ComfyUI 说明，样例仅 1 张 PNG。作为 pixel-art-xl 同级备选，信息透明度较低；像素纯度/透明未验证，按 SDXL 系预期需降采样 + 抠图。

### 3.4 Z-Image Turbo 系（Apache-2.0 备选，底座未部署）

- 底座（**官方**）：[Tongyi-MAI/Z-Image-Turbo](https://huggingface.co/Tongyi-MAI/Z-Image-Turbo)（Apache-2.0，6B，8 NFE 蒸馏；官方称「fits comfortably within 16G VRAM consumer devices」，sub-second 于 H800；未给 8GB 数字）；ComfyUI 官方教程标题即 16GB VRAM（[docs.comfy.org](https://docs.comfy.org/tutorials/image/z-image/z-image-turbo)）。Comfy-Org 重打包（[Comfy-Org/z_image_turbo](https://huggingface.co/Comfy-Org/z_image_turbo)）：`z_image_turbo_bf16.safetensors` 12,309,866,400 B、`z_image_turbo_int8_convrot.safetensors` 6,201,001,296 B、`z_image_turbo_nvfp4.safetensors` 4,509,509,600 B；`qwen_3_4b.safetensors` 8,044,982,048 B / `qwen_3_4b_fp8_mixed.safetensors` 5,631,994,051 B / `qwen_3_4b_fp4_mixed.safetensors` 3,479,416,193 B；`ae.safetensors` 335,304,388 B。8GB 可行性：需 int8/nvfp4/GGUF + offload，官方无 8GB 背书，**估算**可行但未证。
- ComfyUI 官方模板 `image_z_image_turbo.json`（[workflow_templates](https://github.com/Comfy-Org/workflow_templates/blob/main/templates/image_z_image_turbo.json)，**官方**）为 UI 格式 + subgraph；核心节点（subgraph 内）：`UNETLoader`、`CLIPLoader`（type `lumina2`，qwen_3_4b）、`VAELoader`（ae）、`CLIPTextEncode`、`ConditioningZeroOut`、`EmptySD3LatentImage`（1024）、`ModelSamplingAuraFlow`（3）、`KSampler`（8 步、CFG 1、res_multistep、simple）、`VAEDecode`、`SaveImage`。LoRA 支持：ComfyUI `Lumina2` 分支有 `z_image_to_diffusers` 映射（[lora.py](https://github.com/comfyanonymous/ComfyUI/blob/master/comfy/lora.py#L384)），可用 `LoraLoaderModelOnly`。
- `tarn59/pixel_art_style_lora_z_image_turbo`（**官方**，[HF 模型卡](https://huggingface.co/tarn59/pixel_art_style_lora_z_image_turbo)）：Apache-2.0；base Z-Image-Turbo；触发词 `Pixel art style.`；`pixel_art_style_z_image_turbo.safetensors` 170,128,328 B（~162 MiB）；24,700 下载 / 62 likes；模型卡无训练细节/超参/ComfyUI 说明，7 张 sample。
- 实测样例（**实测**）：两张官方样例 `ComfyUI_00268_.png` / `ComfyUI_00273_.png` 均为 **1024×1024 RGB PNG（无 alpha）**；颜色数 257,066 / 74,740；4×4 精确块一致率仅 1.3% / 0.5%（容差 12 时 65.4% / 85.7% @4×4），属伪像素风（需降采样 + 量化/抠图）。速度/8GB 耗时未测，**估算**量化后 8GB 约 5–20s/张（Z-Image 8 步，需真机）。
- 结论：不改变现有部署的次级备选；除非产品决定引入 Z-Image Turbo（Apache-2.0 且 ComfyUI 官方支持），否则优先级低于 Solstice 与已部署底座方案。

### 3.5 其他已看但未入选的文本生像素候选

- `CheezOne/pixel-art-sprite-generator-16x16`：36M ONNX，原生 16×16 + 透明，但 license 为 `krea-2-community-license` 自定义许可，且仅 transformers.js/ONNX（无 ComfyUI 节点/workflow），排除。
- `Onodofthenorth/SD_PixelArt_SpriteSheet_Generator`：Apache-2.0 SD1.5 4,265,327,726 B，2023 年旧模型，四视角精灵表、需手工 PS 抠图/缩放，非已部署底座，无 native 1× 保证，排除。
- `nerijs/pixel-art-medium-128-v0.1`（SD3 Medium，cc-by-nc-4.0 非商用）、`nerijs/pixel-art-3.5L`（SD3.5 Large，未部署且模型大）、`kohbanye/pixel-art-style`（未标 license 的 SD1.5 fine-tune）：均排除。
- `nncyberpunk/SDXL1.0_PixelArtDiffusionXL_SpriteShaper`：SDXL 全量 6.94GB checkpoint，无 license/README（HF 卡缺失），信息不足，排除。

---

## 4. 候选对比表

| 候选 | 底座/类型 | 权重体量/下载源 | License（模型/权重） | ComfyUI 接入（stock/自定义） | API 格式 workflow | 输出分辨率 | 1× 像素纯度（证据） | 透明 | 8GB 可行性（证据） | 速度（证据/估算） |
|---|---|---|---|---|---|---|---|---|---|---|
| **Solstice 62M d62-1211 + Prism 60M**（首选） | 独立 62M rectified-flow DiT（非已部署底座） | 模型 bf16 ~121MB / fp32 ~236MB；Prism 60M 232MB(fp32) / 60MB(fp8)；[HF](https://huggingface.co/ThalisAI/solstice-62m-pixel-art) | 模型/节点 Apache-2.0；编码器 Gemma Terms | 自定义节点包 `comfyui-pixel-art-nodes`（Registry/Manager；内置 `SaveImage`） | ✅ 官方 API JSON 示例（`solstice.api.json`/`prism.api.json`） | 原生 32×32（64px 实验 head；可 Region Grid） | **原生 1×**：示例 PNG 8×8 块一致率 1.000（实测） | **原生二值 RGBA**（alpha {0,255}，实测） | **2GB** 实测峰值（Prism；T5Gemma 6GB） | 官方 1.28s/0.48s（Turbo20，Blackwell）；8GB 估算 1–4s |
| **Limbicnation/pixel-art-lora**（复用 FLUX.2-klein-4B 首推） | FLUX.2-klein-4B（distilled）LoRA | ~310MiB；[HF](https://huggingface.co/Limbicnation/pixel-art-lora) | Apache-2.0（数据卡与 README 矛盾，见 §3.2.1） | stock（Flux2 节点 + LoraLoaderModelOnly；自带 UI workflow 需改写） | ✅（改官方 split loader + Flux2Scheduler；导出 API 待核） | 512×512 | 伪像素：样例 57,876 色、4×4 精确一致 1.7%（实测） | ❌ 样例 RGB 无 alpha（实测，与卡不符） | 官方 8.4GB(5090) 略超 8GB；fp8+offload 估算可行未实测 | 官方 5090 ~1.2s(4步)；8GB 估算 10–40s |
| **adirik/pixel-art-lora-flux.2-klein-4B** | FLUX.2-klein-**base**-4B LoRA | ~352MiB；[HF](https://huggingface.co/adirik/pixel-art-lora-flux.2-klein-4B) | Apache-2.0；数据集 MIT/PixilArt | stock（需 base 模型 + LoraLoaderModelOnly；无 workflow） | ✅（自建模板） | 512×512（64×64 上采样训练） | 伪像素（样例 46,034 色，需降采样；实测） | ❌ JPEG 无 alpha | 官方 base 9.2GB(5090)；8GB 需量化/offload，未实测 | 官方 5090 ~17s(base)；8GB 估算 30–90s |
| **svntax-dev spritesheet LoRA** | FLUX.2-klein-base-4B LoRA | ~88MiB；[HF](https://huggingface.co/svntax-dev/pixel_spritesheet_4walk_small_lora_v1) | Apache-2.0；数据 provenance 未详 | stock + 可选 GGUF 节点；附 UI workflow（含 subgraph） | ⚠️ 需导出/展平 subgraph 并换 GGUF 节点 | 512×512 → 建议 4× 降采样 128×128（4×4 帧表） | 作者称需 k-centroid 降采样才像素完美；distilled 会毁像素 | ❌ 无原生 alpha 说明 | 同 base-4B，8GB 需量化/offload | 未提供 |
| **nerijs/pixel-art-xl**（SDXL 首推备选） | SDXL 1.0 LoRA | ~163MiB；[HF](https://huggingface.co/nerijs/pixel-art-xl) | CreativeML OpenRAIL-M（底座 OpenRAIL++-M） | stock（CheckpointLoaderSimple + LoraLoader；可叠 LCM LoRA） | ✅ 纯内置节点；需加 `ImageScale` nearest-exact 降采样 | 512/1024 → README 要求 8× nearest 降采样（64/128） | 伪像素风，8× 块状（样例 8×8 一致 89%/42%；实测） | ❌ 无 alpha，需抠图 | SDXL fp16 ~6.9GB，8GB 需 offload（估算可行） | 无官方；LCM 8步估算 3–10s(8GB) |
| **PixelArtRedmond** | SDXL 1.0 LoRA | ~163MiB；[HF](https://huggingface.co/artificialguybr/PixelArtRedmond) | CreativeML OpenRAIL-M | stock（同上） | ✅ 同上 | 未明示（SDXL 典型 512/1024） | 未验证（信息不足） | ❌ 未说明 | 同上（估算） | 未提供 |
| **tarn59 Z-Image Turbo LoRA** | Z-Image-Turbo（6B）LoRA | ~162MiB；[HF](https://huggingface.co/tarn59/pixel_art_style_lora_z_image_turbo) | Apache-2.0（底座 Apache-2.0） | stock Z-Image 节点 + LoraLoaderModelOnly（底座未部署） | ⚠️ 官方模板 UI+subgraph 需导出 API | 样例 1024×1024 | 伪像素（样例 257k/74k 色，4×4 精确 1.3%/0.5%；实测） | ❌ RGB 无 alpha | 官方仅 16GB；int8 6.2GB/nvfp4 4.5GB，8GB 估算可行未证 | 官方 H800 亚秒；8GB 估算 5–20s |
| **rhinoc/xpixel-flux2**（仅图生像素） | FLUX.2-klein-4B LoRA（img2img） | LoRA ~92MiB；prompt cache ~56MB；[GitHub](https://github.com/rhinoc/xpixel-flux2) / [HF](https://huggingface.co/rhinoc/xpixel-flux2) | 代码 Apache-2.0；权重 **CC BY-SA 4.0** | LoRA 可被 stock Load LoRA 加载；但 1×/透明/缓存靠自带 Python pipeline | ❌ 无 t2p API workflow；图生像素需 input image | 16–96 网格（主打 32–64） | 官方 99–100% 块内纯度（3090），仅 img2img | ✅ 原生 SBS RGBA（自有 pipeline） | 官方 RTX3090 ~10.1GB；MLX 4bit 仅 Apple；**纯文生不支持** | 官方 3090 0.30s(32px)/1.00s(64px) |

---

## 5. 许可证与生成素材（License Policy）影响

> 以下为按模型卡/许可证原文整理的合规事实，非法律意见；产品侧若涉及对外分发权重或提供 Hosted Service，需法务复核。

| 许可 | 适用候选 | 对**生成素材**的影响 | 对**权重分发/服务**的影响 |
|---|---|---|---|
| **Apache-2.0** | FLUX.2-klein-4B/base、Solstice 图像模型与节点、Limbicnation/adirik/svntax/tarn59 LoRA、Z-Image Turbo | 许可不限制 Outputs；可商用；模型卡安全/局限条款不构成 Apache 附加限制（FLUX.2 klein 卡明确「Nothing contained in this Model Card should be interpreted as or deemed a restriction or modification to the license」） | 保留版权/许可/NOTICE，修改文件加说明；无 share-alike |
| **CC BY-SA 4.0** | xpixel-flux2 权重（`flux2_pixel_lora_v8_5_1.safetensors`、prompt cache 等；代码 Apache-2.0） | 模型卡 `MODEL_LICENSE.md` 明确「Generated pixel-art images produced by running inference are yours to use freely」 | 需署名 `rhinoc/xpixel-flux2` + 许可链接 + 变更说明；**再分发微调/合并的衍生权重须同 CC BY-SA 4.0** |
| **CreativeML OpenRAIL++-M / OpenRAIL-M** | SDXL 底座（++）、pixel-art-xl / PixelArtRedmond（OpenRAIL-M）、LCM LoRA SDXL（++） | 可商用；Outputs 条款：「Licensor claims no rights in the Output You generate using the Model. You are accountable for the Output you generate and its subsequent uses.」；使用须遵守 Attachment A use-based restrictions（禁止违法/伤害未成年人等） | 分发模型/衍生模型须附许可、保留声明、修改标注，并把 use-based restrictions 作为可执行条款传达给下游（含 SaaS/Hosted Service） |
| **Gemma Terms of Use**（Gemma Model Derivative） | Solstice 的文本编码器 Prism 60M/140M、T5Gemma-2b（含 fp8） | §3.3：「Google claims no rights in Outputs you generate using Gemma. You and your users are solely responsible for Outputs and their subsequent uses.」输出可商用但用户自负合规责任 | §3.1 分发（含作为 Hosted Service 通过 API/Web 提供）须：将 §3.2 使用限制纳入可执行协议并通知下游、提供协议副本、修改文件标注、非 Hosted Service 分发附 NOTICE 文本；§3.2 必须遵守 Gemma Prohibited Use Policy |
| 其他 | CheezOne `krea-2-community-license`、SD3 Medium `cc-by-nc-4.0` 等 | 非标准/限制性，未入选 | — |

**结论要点**：

1. 若选 **Solstice + Prism 60M**：生成像素素材本身无额外版权主张（Gemma 对 Outputs 不主张权利；Solstice 模型 Apache-2.0）；需要落实的是**文本编码器的 Gemma 条款合规**（如 toresa 作为服务向用户提供生成能力，注意 Hosted Service/Distribution 的通知与使用限制义务；内部自托管使用也受 Prohibited Use Policy 约束）。可优先用 ungated 的 Prism 60M（Gemma 衍生、232MB）避免 T5Gemma-2b 的 HF gated 登录，但两者都受 Gemma Terms 约束。
2. 若选 **FLUX.2-klein-4B + Limbicnation/adirik**：Apache-2.0 对输出素材最干净；但 Limbicnation 的数据集来源声明自相矛盾（CC0 vs Apache-2.0 合成数据 + 部分 NSFW），adirik 数据集来自 PixilArt 快照的 MIT 卡——建议对 LoRA 权重做 provenance 备查，初筛增加 NSFW/内容安全过滤（Limbicnation 自己也写 1 个样例被 content filter 拦下）。
3. **xpixel-flux2 的 CC BY-SA 4.0** 对**产出图片**无 share-alike（模型卡明说图片归你自由使用）；share-alike 只约束再分发的衍生权重。toresa 若仅本地加载权重推理、不对外分发合并权重，产出素材可正常商用；若未来微调/合并后打包分发，需要按 CC BY-SA 4.0 署名与同许可发布。
4. **SDXL/OpenRAIL** 输出素材同样可商用，但代理/应用需传递 use-based restrictions（toresa 素材库/导出面向用户时注意），不可用于 Attachment A 禁止用途。

---

## 6. 8GB Windows / ComfyUI 模态域 / API-format 接入分析

### 6.1 显存预算（目标机 8GB VRAM, 32GB RAM, Windows 原生 GPU）

- **Solstice + Prism 60M**：ComfyUI 示例实测峰值 **2 GB**（含 CUDA context；Prism 60M 编码器）——8GB 余量最大，可与现有模态域纪律完美兼容（换班冷加载秒级）。
- **SDXL + pixel-art-xl (+ LCM LoRA)**：fp16 单文件 6.94GB；8GB 卡直接常驻几乎占满，ComfyUI 需 offload 文本编码器/VAE 或分件加载（diffusers fp16 UNet 5.14GB + 两文本编码器 1.64GB + VAE 0.17GB）；**估算**可行但峰值贴近 8GB，需真机 `nvidia-smi` 核对。
- **FLUX.2-klein-4B + LoRA**：官方 8.4GB（distilled）/ 9.2GB（base）已超 8GB（ComfyUI 5090 实测口径）；可选 fp8 4.07GB 主干 + qwen fp4 3.85GB（或 GGUF Q4_K_M 2.60GB，需 ComfyUI-GGUF 自定义节点）+ VAE 0.34GB ≈ 8.3GB 权重仍接近/超 8GB，必须依赖 ComfyUI 自动 offload/分阶段加载；**未获任何官方/历史来源「8GB 可跑 FLUX.2-Klein 4B」背书**，属最高风险项（与 `docs/integrations/comfyui-adapter.md` 已有的「8.4GB offload 代价未一手验证」一致）。
- **Z-Image Turbo**：官方 16GB VRAM；int8_convrot 6.20GB / nvfp4 4.51GB 主干 + qwen fp8 5.63GB / fp4 3.48GB + VAE 0.34GB，同样需 offload 且 8GB 未背书（估算，真机必测）。

### 6.2 ComfyUI API-format 与 toresa 适配器契合度

- toresa `ComfyUIAdapter` 接受 API 格式 JSON 对象，支持 `${prompt}`、`${model}`、`${seed}`（独占字符串值替换为数字）、`${width}`/`${height}`（独占字符串值替换为数字；缺省 1024×1024）、`${source}`（仅 transform）；模板不要求包含全部占位符，未出现的占位符不报错，残留未知 `${...}` 才报错（[comfyui.go](https://github.com/jzechen/toresa/blob/main/back/pkg/manager/generation/comfyui.go#L421-L480)，**源码**）。
- 因此：
  - **Solstice**：直接把官方 `prism.api.json` 改两份占位符：`PixelArtClipEncode.inputs.prompt = "${prompt}"`、`PixelArtSampler.inputs.seed = "${seed}"`；`PixelArtModelPicker` 静态指定 `family: "Solstice"`, `release: "d62-1211"`, `weight: "safetensors"`, `student: "student-20-step"`；`PixelArtTextEncoderLoader` 指定 Prism 60M（`allow_download: true` 或预置离线目录）。**无需 `${width}`/`${height}`**（固定 32×32；即便 adapter 注入默认 1024 也不会被使用）。输出 `SaveImage` 的 `images` 为 RGBA PNG 路径，adapter `firstComfyOutput` 会逐节点扫描 `images/gifs/videos` 并下载（**源码**）。唯一非 stock 依赖是自定义节点包，需在 Windows ComfyUI 安装并重启，首次运行需下载模型/编码器（或预置 `models/pixel_art/` 与 `models/text_encoders/`）。
  - **FLUX.2 klein LoRA**：必须以官方 `image_flux2_klein_text_to_image.json` 为蓝本（UNETLoader/CLIPLoader/VAELoader/EmptyFlux2LatentImage/Flux2Scheduler/CFGGuider/SamplerCustomAdvanced/KSamplerSelect/RandomNoise/VAEDecode/SaveImage），在 UNET 后插 `LoraLoaderModelOnly`，替换 prompt/seed/width/height；**官方模板为 UI 格式且含 subgraph**，需 ComfyUI「Export (API)」导出后核对节点 id/类型并确认 subgraph 被展开（真机核对）。Limbicnation 自带 UI workflow 的 `CheckpointLoaderSimple`/`KSampler normal` 不可直接用（见 §3.2.1）。
  - **SDXL LoRA**：全内置节点构建 API JSON 即可（`CheckpointLoaderSimple` → `LoraLoader`（pixel-art-xl）→ `CLIPTextEncode` ±neg → `EmptyLatentImage "${width}"/"${height}"` → `KSampler`（`"${seed}"`、steps/CFG/sampler 按是否 LCM 设）→ `VAEDecode` → `ImageScale`（nearest-exact，宽高可写死或按目标 1× 网格占位）→ `SaveImage`）。如果需要 8× nearest 降采样产物直接入库，可把 `ImageScale` 放 `SaveImage` 前（例如 512→64），亦可保留高分辨率由管理端后处理（当前 adapter 不含图像后处理，见 §6.3）。
  - **Z-Image Turbo LoRA**：同官方模板（CLIPLoader `lumina2`、UNETLoader、VAELoader、 ConditioningZeroOut、ModelSamplingAuraFlow、EmptySD3LatentImage、KSampler 8 步 CFG1 res_multistep simple、VAEDecode、SaveImage）+ `LoraLoaderModelOnly`；UI+subgraph 需导出 API。
- **模态域/等待上限**：Solstice 单张 1–4s，无需调 `waitTimeout`（默认 600s 足够，同域排队也快）；FLUX.2 klein/SDXL 估算 10–90s，仍远小于 2–4 变体队列；无需视频级 1800–3600s。Solstice 显存占用极低，但 ADR-0010 的域互斥仍按 ComfyUI 单实例统一执行，无需改域模型。

### 6.3 toresa 侧产物处理缺口（提醒，供后续设计票 #141 决策）

- 现有 `GenerateImage` 只做「下载 `/view` 字节 → `GeneratedImage{Data, Seed}`」，**无降采样/量化/背景移除/透明合成/nearest 预览后处理**（[comfyui.go](https://github.com/jzechen/toresa/blob/main/back/pkg/manager/generation/comfyui.go#L249-L273)）。
- 选 Solstice 时：原生 32×32 RGBA PNG 可直接入库（颜色 457 色/张属正常像素画；初筛视觉打分/pHash 需适配低分辨率与透明底，属 #141 范围）；展示/导出需要 nearest-neighbor 放大预览（治理 #141）。
- 选 FLUX.2 klein/SDXL LoRA 时：必须补后处理链路才能得到「真 1× + 透明」（例如 ComfyUI 内 `ImageScale` nearest-exact 降采样 + 外部/节点抠图，或用 xpixel/medoid 算法；透明抠图在 stock ComfyUI 没有内置节点，需自定义节点或 manager 后处理）——显著增加工程与真机风险。

---

## 7. 推荐与决策建议（供 #140 设计定稿）

1. **推荐首选：Solstice 62M d62-1211（Turbo 20-step）+ Prism 60M + `comfyui-pixel-art-nodes`**。
   - 理由：唯一在 8GB 标的上同时给出「原生 32×32 1× 硬边像素 + 原生二值透明 RGBA + 实测 2GB 显存 + 官方 API-format workflow + 图像模型/节点 Apache-2.0 + 秒级速度」的候选；像素纯度/透明不是宣传词而是实测可证（样例 8×8 块一致 100%、alpha 仅 0/255）。
   - 代价：新增一个 62M 小模型底座（下载 ~121–236MB + 编码器 60–232MB，显存占用比 FLUX.2 klein 更低）与一个自定义节点包；文本编码器受 Gemma Terms 约束（输出 Google 不主张权利，分发/服务需遵守条款与禁止用途政策）；固定 32×32（如需 64px 用实验 head 或后续升级）；prompt 需按模型语序适配 Caption（清掉「pixel art/sprite」词，8–25 词 subject→颜色材料→部件数量→姿态→视角→朝向）；训练数据含成人艺术裸露且输出无过滤，初筛需加内容安全。
2. **若「必须复用已部署 FLUX.2-klein-4B 底座、不引入新节点」：Limbicnation/pixel-art-lora（Apache-2.0）作首选试点**，但需：
   - 用官方 split-loader 模板重写 API workflow（不要用其有缺口的 `CheckpointLoaderSimple` UI workflow）；
   - 8GB 下量化/offload 实测（fp8/qwen fp4 或 GGUF Q4_K_M；LoRA 与 GGUF 兼容性要测）；
   - 明确接受「伪像素 512×512 RGB，无 alpha」现状，补降采样/量化/抠图后处理，或把它当风格 LoRA 由下游像素化管线处理；
   - 注意训练数据来源声明矛盾（CC0 vs Apache-2.0 合成、部分 NSFW），对素材合规做留痕；备选 adirik（base-4B，需 base 模型/20 步/9.2GB 官方显存，8GB 更紧）。
3. **备选（成熟 SDXL 生态、全 stock 节点）：nerijs/pixel-art-xl（+ 可选 LCM LoRA 8 步）**；同样需 8× nearest 降采样 + 抠图；8GB 需 offload；适合作为「不新增底座、不加自定义节点、可接受后处理」的兜底。PixelArtRedmond 同级备选但信息透明度低。
4. **Z-Image Turbo + tarn59 LoRA**：等引入 Z-Image Turbo 底座（Apache-2.0）时再评估；当前 8GB 未背书、6B 偏重、样例仍为伪像素。
5. **xpixel-flux2 仅留给 #138 图生像素**：不纳入 #137 文生候选；其 1× medoid、SBS 透明、30 prompt 缓存与 3090 0.3–1.7s 速度均绑定自带 Python pipeline，而该 pipeline bf16 峰值 ~10.1GB（3090），在 8GB Windows 上同样需量化/实测（MLX 4-bit 仅 Apple Silicon，不能直接用）。
6. **不建议**：把 `svntax-dev` 4×4 spritesheet LoRA 当通用 t2p（用途窄且作者明示 distilled 毁像素）；把 Limbicnation 模型卡的「RGBA transparent」当已验证事实（官方样例实测无 alpha）；直接采纳 Limbicnation 的 UI workflow（loader 与官方打包不匹配）。

---

## 8. 真机核对项（Windows / ComfyUI / 8GB 显存，落地前必做）

> 依据 CODING_STANDARDS 规则 8：以下均为仅据文档/源码/样例核验、**未经目标机实测**的事项，逐项回填。

### A. Solstice + Pixel Art Nodes（首选路径）

- [ ] 在目标 Windows ComfyUI 安装 `comfyui-pixel-art-nodes`（Registry/Manager 或手装），确认 `requirements.txt` 的 `transformers>=4.57,<6` 与现有 ComfyUI/其他插件无版本冲突；重启后节点出现在菜单/API。
- [ ] 用官方 `example_workflows/api/prism.api.json` 为底，替换 `${prompt}`/`${seed}`，经 toresa `POST /prompt` 提交，核对无 `node_errors`、`outputs.<save_node>.images[0]` 结构。
- [ ] 首次下载：`PixelArtModelPicker` 自动拉取 d62-1211 文件与 `PixelArtTextEncoderLoader` 拉取 Prism 60M（pinned revision/SHA-256）在 Windows 网络/磁盘下成功；验证 `HF_HUB_OFFLINE` 或手动预置 `ComfyUI/models/pixel_art/`、`models/text_encoders/` 的离线运行。
- [ ] 透明链路：确认 `SaveImage` 输出 32×32 RGBA PNG（alpha 0/255）→ `/view` 下载 → manager `GeneratedImage.Data` → 对象存储/前端预览全链路保留 alpha（检查是否被转 JPEG/剥 alpha）；UI 需 nearest 放大。
- [ ] 8GB 实测：`nvidia-smi` 记录 Solstice+Prism 60M 峰值显存（官方示例标称 2GB）、单张耗时（Turbo 20-step/10-step，batch 1，冷/热加载），回填估算；确认与 ACE-Step 域切换无残留显存。
- [ ] 分辨率策略：确认产品可接受 32×32 原生（#141）；若需 64px，核验 `solstice-62m-head64-experimental` + Head Loader/Sampler 的质量/显存/API 可行性。
- [ ] Prompt 适配：用 toresa Caption 模型真实输出构造 prompt，核对 Solstice 模板（小写逗号、8–25 词、去「pixel art/sprite/风格词」、subject→colors/materials→parts→pose→view→facing）下的命中率；短词/长 Caption 两种都测；必要时加 caption→prompt 改写步骤。
- [ ] 内容安全：用边界 prompt 验证输出（训练数据含成人艺术裸露且输出未过滤），确认 toresa 初筛/终审能拦截 NSFW；记录失败样例。
- [ ] 许可证合规：若 toresa 对外提供服务或分发模型，确认 Gemma Terms 的通知/使用限制条款落实（Prism 60M 是 Gemma Model Derivative；模型卡要求随附 `GEMMA_TERMS.md`/`GEMMA_PROHIBITED_USE_POLICY.md`/NOTICE）；模型/节点 Apache-2.0 的 NOTICE 保留。
- [ ] 采样细节：`PixelArtSampler` 的 `steps: 0`（checkpoint 自带 20 步）、`guidance`、`seed` 语义与 toresa 变体种子可追溯（每变体唯一 seed）；核对 `SaveImage` 的 `filename_prefix` 与多任务并发不冲突。

### B. FLUX.2-klein-4B + LoRA 路径（若坚持已部署底座）

- [ ] ComfyUI 版本支持 `Flux2` 节点与 `Flux2Scheduler`/`EmptyFlux2LatentImage`/`SamplerCustomAdvanced`；用官方 `image_flux2_klein_text_to_image.json` 导出 API 格式，确认 subgraph 展平、节点 id 与输入字段（`RandomNoise.noise_seed`、`EmptyFlux2LatentImage.width/height`、`Flux2Scheduler.width/height/steps`、`CFGGuider.cfg`、`ConditioningZeroOut`）。
- [ ] `LoraLoaderModelOnly` 加载 Limbicnation `pytorch_lora_weights.safetensors`（或 comfyui 版）/ adirik `pixelart_lora.safetensors`，日志无大量 `lora key not loaded` 警告；确认 strength 范围（Limbicnation 0.85–1.4；xpixel 1.15；adirik 建议值需扫）。
- [ ] distilled vs base 质量对比：Limbicnation（distilled 4-step）vs adirik（base-4B，默认 20 步 CFG 5）；核对 `svntax` 的「distilled 毁像素」警告是否适用于这两个 LoRA；确定采用哪个底座与步数。
- [ ] 8GB 显存与耗时：分别测 bf16/fp8 主干 + qwen bf16/fp4（或 GGUF Q4_K_M + ComfyUI-GGUF 节点，注意 LoRA 与 GGUF 组合兼容性）在 `--lowvram`/自动 offload 下的峰值显存与单张耗时；确认不 OOM（官方 8.4/9.2GB 口径已超 8GB）。
- [ ] 像素纯度/透明：用真实 Caption prompt 生成多张，量化颜色数/4×4、8×8 块一致率（对照本调研样例 1.7%/0%）；验证是否需要后处理（`ImageScale` nearest-exact 512→64/128、调色板量化、抠图节点/服务）；确认产品能接受「非原生透明」。
- [ ] 输出尺寸：确认 `EmptyFlux2LatentImage` 512×512（或 1024）与 `Flux2Scheduler` 宽高一致；LoRA 训练分辨率 512×512，偏离可能降低质量。
- [ ] Limbicnation 自带 UI workflow 的 `CheckpointLoaderSimple` 文件不存在/不匹配官方 split 打包 → 不要直接导入；改用官方模板 + LoRA 节点。
- [ ] 数据/合规：核查 Limbicnation 训练数据矛盾声明与 NSFW 风险；确认 toresa 内容过滤覆盖。

### C. SDXL + pixel-art-xl 路径

- [ ] 8GB 下加载 SDXL fp16（单文件 6.94GB 或分件）峰值显存与耗时；`--lowvram`/offload 行为。
- [ ] `LoraLoader` 加载 pixel-art-xl（strength ~1.2 / 0.8–1.0 扫描）与 LCM LoRA（`LCMScheduler` 对应 ComfyUI 的 sampler/scheduler 组合需核对：LCM 需 `lcm` 采样器或等价调度，真机验证 8 步 CFG 1.5 效果）；negative prompt 建议 `3d render, realistic`。
- [ ] 后处理闭环：`ImageScale`（nearest-exact）降采样 8×（1024→128 / 512→64）后的像素格纯净度；背景透明用何方案（rembg/自定义节点/外部服务）；若保留 1024 不降采样是否只是伪像素风格（产品是否接受）。
- [ ] 采样质量对比 Solstice：同 Caption prompt 下的主体还原度/风格一致性/失败率，决定是否需要 SDXL 兜底 profile 并存。
- [ ] OpenRAIL 合规提示：确认用户协议/导出流程传递 use-based restrictions 的方式。

### D. Z-Image Turbo 路径（若后续引入）

- [ ] int8_convrot / nvfp4 / GGUF 量化在 8GB 卡的实际显存与耗时；CLIPLoader `lumina2` + `ModelSamplingAuraFlow` 模板 API 导出与 subgraph 展平；`LoraLoaderModelOnly` 加载 tarn59 LoRA 的 key 兼容性与最低触发词效果；1024 输出的降采样/抠图后处理。

### E. xpixel-flux2（转 #138 图生像素票核对）

- [ ] 其自带 Python pipeline 在 8GB CUDA 上的可行性（bf16 峰值 10.1GB@3090；MLX 4-bit 仅 Apple）→ 是否需改量化/分离加载或换 ComfyUI 路线；ComfyUI `LoraLoaderModelOnly` 是否完整加载 `flux2_pixel_lora_v8_5_1.safetensors`（key 警告）；SBS 透明与 Exact Lattice Medoid 在 ComfyUI 外由谁实现；明确它不是 #137 文生选项。

---

## 9. 参考来源

**Solstice / 节点**
- 模型卡与 README（含 Speed、Known limitations、License、Pick a model）：https://huggingface.co/ThalisAI/solstice-62m-pixel-art
- HF API/文件清单：https://huggingface.co/api/models/ThalisAI/solstice-62m-pixel-art
- ComfyUI 节点仓库（README、requirements、API 示例、example_workflows/README）：https://github.com/thalismind/comfyui-pixel-art-nodes
  - API 示例：https://github.com/thalismind/comfyui-pixel-art-nodes/blob/main/example_workflows/api/solstice.api.json ; https://github.com/thalismind/comfyui-pixel-art-nodes/blob/main/example_workflows/api/prism.api.json
  - 节点选项文档：https://github.com/thalismind/comfyui-pixel-art-nodes/blob/main/docs/nodes.md
- Prism 60M（Gemma 衍生许可、体量、内存）：https://huggingface.co/ThalisAI/solstice-prism-60m-t5gemma2b ；https://huggingface.co/ThalisAI/solstice-prism-60m-t5gemma2b/raw/main/GEMMA_TERMS.md
- T5Gemma-2b（gated）：https://huggingface.co/google/t5gemma-2b-2b-ul2 ；T5Gemma encoder fp8：https://huggingface.co/ThalisAI/solstice-t5gemma-2b-encoder-fp8
- 64px head：https://huggingface.co/ThalisAI/solstice-62m-head64-experimental
- Nyx Image 36M：https://huggingface.co/Bhoidy/nyx-image-36m
- Gemma Terms of Use：https://ai.google.dev/gemma/terms（重定向 https://gemma.ai/resources/terms/）

**xpixel-flux2**
- GitHub：https://github.com/rhinoc/xpixel-flux2 ；`src/xpixel/prompts.py`、`train/preencode_prompts.py`、`src/xpixel/pipeline_torch.py`、`MODEL_LICENSE.md`
- HF：https://huggingface.co/rhinoc/xpixel-flux2 （文件清单/大小、ComfyUI 兼容声明、许可证）

**FLUX.2-klein-4B 与 LoRA**
- BFL 模型卡：https://huggingface.co/black-forest-labs/FLUX.2-klein-4B ；base：https://huggingface.co/black-forest-labs/FLUX.2-klein-base-4B
- BFL fp8：https://huggingface.co/black-forest-labs/FLUX.2-klein-4b-fp8 ；base fp8：https://huggingface.co/black-forest-labs/FLUX.2-klein-base-4b-fp8
- Comfy-Org 打包/文件大小：https://huggingface.co/Comfy-Org/Flux-2-Klein-4B
- ComfyUI 官方教程：https://docs.comfy.org/tutorials/flux/flux-2-klein ；官方模板：https://github.com/Comfy-Org/workflow_templates/blob/main/templates/image_flux2_klein_text_to_image.json
- GGUF：https://huggingface.co/unsloth/FLUX.2-klein-4B-GGUF
- Limbicnation LoRA：https://huggingface.co/Limbicnation/pixel-art-lora ；数据集：https://huggingface.co/datasets/Limbicnation/pixel-art-character
- adirik LoRA：https://huggingface.co/adirik/pixel-art-lora-flux.2-klein-4B ；数据集：https://huggingface.co/datasets/bghira/free-to-use-pixelart
- svntax LoRA：https://huggingface.co/svntax-dev/pixel_spritesheet_4walk_small_lora_v1

**SDXL 系**
- SDXL 1.0 模型卡/许可：https://huggingface.co/stabilityai/stable-diffusion-xl-base-1.0 ；LICENSE.md：https://huggingface.co/stabilityai/stable-diffusion-xl-base-1.0/blob/main/LICENSE.md
- pixel-art-xl：https://huggingface.co/nerijs/pixel-art-xl
- PixelArtRedmond：https://huggingface.co/artificialguybr/PixelArtRedmond
- LCM LoRA SDXL：https://huggingface.co/latent-consistency/lcm-lora-sdxl

**Z-Image Turbo**
- 模型卡：https://huggingface.co/Tongyi-MAI/Z-Image-Turbo ；Comfy-Org 打包：https://huggingface.co/Comfy-Org/z_image_turbo
- ComfyUI 教程：https://docs.comfy.org/tutorials/image/z-image/z-image-turbo ；模板：https://github.com/Comfy-Org/workflow_templates/blob/main/templates/image_z_image_turbo.json
- tarn59 LoRA：https://huggingface.co/tarn59/pixel_art_style_lora_z_image_turbo

**ComfyUI 源码与内置节点文档**
- LoraLoader / LoraLoaderModelOnly：https://github.com/Comfy-Org/docs/blob/main/built-in-nodes/LoraLoader.mdx ；https://github.com/Comfy-Org/docs/blob/main/built-in-nodes/LoraLoaderModelOnly.mdx
- Flux2Scheduler：https://github.com/Comfy-Org/docs/blob/main/built-in-nodes/Flux2Scheduler.mdx
- LoRA key 映射 / Flux2 支持：https://github.com/comfyanonymous/ComfyUI/blob/master/comfy/lora.py ；https://github.com/comfyanonymous/ComfyUI/blob/master/comfy/model_base.py ；https://github.com/comfyanonymous/ComfyUI/blob/master/comfy/supported_models.py
- SaveImage / ImageScale：https://github.com/comfyanonymous/ComfyUI/blob/master/nodes.py

**toresa 内部**
- ComfyUI Adapter：docs/integrations/comfyui-adapter.md；渲染/产物提取源码：back/pkg/manager/generation/comfyui.go
- ADR-0002（Adapter 主干）、ADR-0003（caption 再生成）、ADR-0010（模态域互斥）
