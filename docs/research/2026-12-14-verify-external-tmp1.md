# 外部材料（/tmp/1）生图与音频断言逐条核验

> 日期：2026-12-14 ｜ 核验范围：/tmp/1 中「生图」4 条（A1–A4）+「音频」4 条（B1–B4）；视频/3D 部分按任务要求跳过。
> 方法：全部结论追溯一手来源（HuggingFace 官方模型卡 / HF API 元数据 / GitHub 官方 README 与源码 / 官方文档）。WebSearch 工具本次不可用（API 报错），改用对一手来源的直接抓取；个别失败处如实标注。
> 关联已定选型：`git show origin/research/local-image-gen:docs/integrations/local-image-gen.md`（ComfyUI + FLUX.2-Klein 4B Distilled）、`git show origin/research/local-audio-gen:docs/research/2026-12-14-local-audio-gen-model-selection.md`（ACE-Step v1-3.5B + GPT-SoVITS）。

---

## A1. "FLUX 3 Image Klein（首选）：5.6B 参数，INT8 量化版专为 8GB 显存设计，支持文生图、图像编辑和多达 10 张参考图，可通过 ComfyUI 或 Diffusers 运行。"

**核验结论：大体属实（模型真实存在，关键数字与能力逐项对上；唯「专为 8GB 显存设计」的措辞系转述，官方原文是「int8 文件可在 8GB GPU 上运行」；另许可证需注意——是 Kommunity License，非完全无限制）。**

一手来源与关键引文：

- 模型真实存在，为黑森林实验室官方仓库，发布于 2026-10-13：https://huggingface.co/black-forest-labs/flux-3-image-klein （同系还有 `flux-3-image-klein-base` / `-comfy` / `-pup`，2026-10-14）。版本演进确认为 FLUX.1 → FLUX.2 → FLUX.3：black-forest-labs org 下同时存在 `FLUX.2-klein-4B/9B`（及 fp8/nvfp4 量化版）与 `flux-3-image-klein` 系。**FLUX.3 Image Klein 是新一代，不是 FLUX.2-Klein 的改名**；已定选型的 FLUX.2-Klein 4B Distilled 仓库仍在。
- 参数量：模型卡自述 "a 5.6B open weights model"，并注明该数字 "refers to the image transformer; the text encoder is separate"（safetensors 元数据列 6B）。✅ 5.6B 属实（不含文本编码器）。
- INT8 量化：官方 Comfy 单文件打包仓库 https://huggingface.co/black-forest-labs/flux-3-image-klein-comfy 明确提供 `flux3-image-klein-int8-convrot.safetensors`（5.8 GB，蒸馏版；base 版同尺寸），文本编码器 `qwen3vl_4b_int8_convrot.safetensors`（4.9 GB），原文 **"The int8 files run on 8 GB GPUs such as the RTX 3070, and on GPUs without FP8 support (RTX 30 series and older)."** —— 这是官方一手对「int8 + 8GB 卡」的直接背书；「专为 8GB 设计」是合理转述但非原文措辞。另有 NVFP4 5.3 GB（"NVFP4 needs a Blackwell GPU"）。
- 参考图：模型卡原文 "combine up to 10 references"、"multi-reference composition with up to 10 images in one model"；Comfy 仓库也写明编辑工作流 "you can pass up to 10 reference images with the prompt"。✅
- 能力：模型卡 "Image editing, text-to-image generation and multi-reference composition ... Bounding boxes in the prompt ... Text rendering within generated images"。✅ 文生图 + 图像编辑。
- 框架支持：模型卡含 "Using with Diffusers" 完整章节（ModularPipeline）；ComfyUI 由官方 `-comfy` 单文件包 + workflow 直接支持（蒸馏版默认 16 步无 guidance，base 版 50 步 CFG 3.5）。✅
- 许可证：**FLUX Kommunity License v.1.0**（模型卡原文）——非商业使用自由，商业使用限 "Qualifying Users with less than US$5M in gross annualized revenue"；文本编码器 Qwen3-VL-4B-Instruct 为 Apache-2.0。⚠️ 不是非商业许可，但也不是 Apache-2.0，属于「收入门槛型社区许可」（与 Stability Community License 同类）。toresa 电商用途在年收入 <$5M 前提下可用。

依据级别：官方一手（BFL 官方模型卡 + 官方 Comfy 打包仓库）。
与已定选型的关系：**建议评估修订（升级候选）**。已定首选 FLUX.2-Klein 4B Distilled（Apache-2.0，4 步）；FLUX.3 Image Klein 为 2026-10 新一代，官方 int8-convrot 5.8GB 明确支持 8GB 卡、蒸馏版 16 步、支持 10 参考图与文字渲染，但蒸馏步数更多（16 vs 4）、许可是 Kommunity（收入门槛）而非 Apache-2.0。不推翻已定选型，但值得作为并列候选补测（单图耗时需实测）。

---

## A2. "Qwen-Image-2.1（备选）：7B 参数，GGUF Q4_K_M 量化后可在 6-8GB 显存下运行，速度稍慢但可用。"

**核验结论：参数量属实（7B）；GGUF Q4_K_M 权重真实存在；「6-8GB 显存可跑」查无一手来源；但最关键问题是许可——Qwen-Image-2.1 为 Qwen Research License（研究用、非商用），对 toresa 电商用途应整体排除。另发现：已定生图调研把 2.1 记为 20B 是错的。**

一手来源与关键引文：

- 参数量：官方模型卡 https://huggingface.co/Qwen/Qwen-Image-2.1 原文 "With just **7B parameters in its visual generation component** (32 Single-Stream DiT layers)"，文件元数据 "7B params" (BF16)。✅ **7B 属实**。注意这是 DiT 主干；文本编码器是 Qwen3-VL-8B（ComfyUI 教程文件名 `qwen3vl_8b_int8_convrot.safetensors`），整管线远大于 7B。
  - ⚠️ **反向发现**：已定生图调研（local-image-gen.md）对比表中「Qwen-Image-2.1 | 20B」记录有误——20B 是 Qwen-Image / 2512 那一代；ComfyUI 官方教程页（https://docs.comfy.org/tutorials/image/qwen/qwen-image-2-1 ）全文未给参数数字，仅给 5090 上 ~1MP≈0.3 s/it 的速度锚点。建议修订该行。
- GGUF Q4_K_M：https://huggingface.co/unsloth/Qwen-Image-2.1-GGUF （2026-09-21，~1.31M 下载）文件表含 **Q4_K_M = 4.2 GB**（另有 Q2_K 2.47GB ~ Q8_0 7.64GB / F16 14.2GB），并注明 "A GGUF is the denoiser only, so it needs the VAE and the Qwen3-VL text encoder alongside it"（推荐 TE 为 Qwen3-VL-8B-Instruct UD-Q4_K_XL）。✅ 权重存在；但注意 GGUF 只是去噪器，TE+VAE 另算，8GB 下需offload，"可用"是勉强档。
- 「6-8GB 显存可跑」：unsloth 卡与官方 Qwen 卡均无此数字（unsloth 卡仅有 diffusers `enable_model_cpu_offload()` 的 Memory Optimization 提示）。依据级别：**查无一手来源**（社区推测性质的合理估计）。
- 许可证：官方卡原文 "License: qwen-research" / "This model is licensed under the Qwen Research License Agreement"（unsloth GGUF 亦沿用）。⚠️ **研究许可 ≈ 非商用**，按 toresa「排除非商业许可」判据应直接排除，无论速度。

依据级别：参数量/GGUF 权重 = 官方一手；显存说法 = 查无；许可 = 官方一手。
与已定选型的关系：**支持维持排除**（且理由应从「8GB 跑不动 20B」改为「研究许可非商用 + 8GB 需重度 offload」）；同时建议修正已定调研中 2.1=20B 的参数记录。

---

## A3. "SD 1.5 在 8GB 下毫无压力；SDXL 需配合 --medvram 等优化参数或使用 fp16 精度才能运行。"

**核验结论：前半句属实；后半句是 A1111 语境的说法，对 ComfyUI 不成立（ComfyUI 根本没有 --medvram 这个参数，且默认 DynamicVRAM 下 SDXL 无需任何 flag）。**

一手来源与关键引文：

- SD1.5：官方模型卡 https://huggingface.co/stable-diffusion-v1-5/stable-diffusion-v1-5 （~0.86B UNet + CLIP，fp16 权重约 2GB）。8GB 富余属常识性正确；A1111 README 也只声称 "4GB video card support"。✅
- `--medvram` 归属：**A1111 WebUI 专属**。A1111 wiki（https://github.com/AUTOMATIC1111/stable-diffusion-webui/wiki/Command-Line-Arguments-and-Settings ）PERFORMANCE 区原文：`--medvram`: "Enable Stable Diffusion model optimizations for sacrificing a some performance for low VRAM usage."；`--lowvram`: "sacrificing a lot of speed for very low VRAM usage"；另有 `--medvram-sdxl`。
- ComfyUI 无此参数：源码 https://github.com/comfyanonymous/ComfyUI/blob/master/comfy/cli_args.py 的 VRAM 互斥组只有 `--gpu-only / --lowvram / --novram / --cpu`；`--lowvram` 原文帮助："Doesn't do anything if dynamic vram is enabled. If dynamic vram isn't being used this option makes the text encoders run on the CPU." **grep 确认无 `--medvram`**。ComfyUI 默认 DynamicVRAM + `--async-offload`（NVIDIA 默认开），SDXL（fp16，约 6.5GB 管线）在 8GB 上不需要额外参数。
- 「fp16 才能运行」：ComfyUI/Diffusers 默认即半精度加载，此说法无意义；SDXL fp16 在 8GB 常规可跑（已定调研同结论）。

依据级别：官方一手（两框架各自的文档/源码）。
与已定选型的关系：**支持维持**（ComfyUI 路线下该断言的参数部分不适用；已定调研的框架对比表与此一致）。

---

## A4. 总体建议："启动时务必加上 --lowvram 或 --medvram 参数"、"关键优化策略是量化（优先 INT8、GGUF Q4 或 W4GPTQ）与内存卸载"。

**核验结论：不实（对 ComfyUI 而言与官方 README 直接相反）。--medvram 在 ComfyUI 不存在；ComfyUI 官方明确建议移除所有 flags、删除所有 GGUF。**

一手来源与关键引文（ComfyUI 官方 README，https://github.com/comfyanonymous/ComfyUI ，master 分支 2026-12 抓取）：

- 反 flags："Remove all command line flags from ComfyUI. **All of the command line flags that people claim improve performance do the opposite.**"
- 反 GGUF："Remove all GGUF related nodes and models and delete them completely from your system. Use ComfyUI native formats like **convrot int8 or w6a8** instead, **they will be more than 2x faster.**"
- `--medvram` 不存在于 ComfyUI（cli_args.py 全文无此参数，见 A3）；`--lowvram` 存在但 DynamicVRAM 默认开启时它"doesn't do anything"。
- README 显存口径："Can run even the biggest open source models on as low as 4GB vram + 8GB ram"（异步权重流式）。

注意区分：材料说「优先 GGUF Q4」在 A1111/Forge/通用 LLM 生态是有意义的做法，但对已定框架 ComfyUI 恰好是官方点名反对的路径（原生 convrot int8 快 2 倍+）。材料混淆了框架语境。

依据级别：官方一手。
与已定选型的关系：**支持维持**已定调研的两条坑标注（别加 flags、别用 GGUF 节点），并否决 /tmp/1 的部署建议。例外情形：只有当使用 A1111（已判定停更、不支持新模型，不在选型内）时，--medvram 才是正确参数名。

---

## B1. "Qwen3-TTS：阿里开源，Apache 2.0 协议可商用，延迟极低。"

**核验结论：属实（全部三个要点都有一手出处）。且这是已定音频调研（同日成文）未收录的重要新候选。**

一手来源与关键引文（Qwen 官方 org，2026-01-21 发布）：

- 权重仓库（均公开可下载、Apache-2.0、safetensors）：https://huggingface.co/Qwen/Qwen3-TTS-12Hz-1.7B-Base 、`-1.7B-CustomVoice`、`-1.7B-VoiceDesign`、`Qwen3-TTS-12Hz-0.6B-Base`、`-0.6B-CustomVoice`、`Qwen3-TTS-Tokenizer-12Hz`。**区别于 DashScope 闭源 API 版 qwen-tts——这是 Qwen 官方 org 的开放权重仓库**，下载量百万级。
- 许可：模型卡标注 "License: apache-2.0"。✅ 可商用。
- 延迟：1.7B-Base 模型卡原文 **"Extreme Low-Latency Streaming Generation"**，"Dual-Track hybrid streaming generation architecture"，"It can output the first audio packet immediately after a single character is input, with **end-to-end synthesis latency as low as 97ms**"。✅「延迟极低」有官方原文。
- 克隆能力（与 toresa 需求直接相关）：Base 模型 "capable of **3-second rapid voice clone** from user audio input"；支持 ref_audio + ref_text，或 `x_vector_only_mode=True` 仅音色嵌入（质量略降）；10 语言（中/英/日/韩/德/法/俄/葡/西/意）。
- 显存：官方未列数字（约 2B BF16 ≈ 4GB 权重级别，社区区间，未官方确认）；推荐 FlashAttention 2 降显存。

依据级别：官方一手。
与已定选型的关系：**建议修订（补充候选）**。已定 TTS 主选 GPT-SoVITS（MIT）仍成立（Windows 一键包 + api_v2 流式），但 Qwen3-TTS 开放权重是 Apache-2.0、97ms 级流式延迟、3 秒克隆，能力面与 GPT-SoVITS 高度重叠且延迟/许可证占优；唯一短板是官方未给 Windows 原生部署说明（`qwen-tts` pip 包，需实测）。建议列入 TTS 候选对比表并实测 Windows 可用性。

---

## B2. "moss-tts-lite：W4GPTQ 量化版仅 7.2GB，8GB 卡可跑质量档。"

**核验结论：部分属实——MOSS-TTS 家族真实存在且 Apache-2.0，W4GPTQ 量化与 ~7.2GiB 数字有据可查；但「moss-tts-lite」这个型号名查无此物，7.2GB 数字与 W4GPTQ 量化均来自社区仓库而非官方。**

一手来源与关键引文：

- 官方模型：OpenMOSS-Team/MOSS-TTS（https://huggingface.co/OpenMOSS-Team/MOSS-TTS ，2026-02-06）——**8B 参数（BF16），License: apache-2.0**，开源可下载；同族有 MossTTSLocal-1.7B、MOSS-TTS-Nano-100M、MOSS-TTS-Realtime、MOSS-TTSD 系。官方卡未给 VRAM 数字。
- 「moss-tts-lite」：HF 全站搜索 `moss-tts-lite` **无任何结果**；OpenMOSS-Team/MOSS-TTS 卡也无此名。最接近的小型号是 1.7B 的 MossTTSLocal-1.7B（官方标注 "Recommended for evaluation and research"）和 Nano-100M。**型号名不实/查无。**
- W4GPTQ：存在社区量化仓库 https://huggingface.co/baicai1145/MOSS-TTS-v1.5-W4GPTQ-w1 与 `-w2`（2026-09-12，Apache-2.0，base_model: OpenMOSS-Team/MOSS-TTS-v1.5），单文件 `quantized.safetensors`，仓库 usedStorage ≈ 7.65×10⁹ 字节 ≈ **7.12 GiB**——与「仅 7.2GB」数字吻合（GiB 口径）。但这是**社区第三方量化**，非 OpenMOSS 官方发布；「8GB 卡可跑质量档」无任何官方来源（8B 模型 W4 权重 ~7GiB，8GB 卡上极紧，且未计文本前端/codec 开销）。

依据级别：模型本体 = 官方一手；W4GPTQ/7.2GB = 社区二手（数字可复算，出处非官方）；「lite」型号名与「8GB 可跑质量档」= 查无。
与已定选型的关系：**支持维持**（GPT-SoVITS 主选不动）。MOSS-TTS 8B 对 8GB 卡偏重（BF16 不可行，仅社区 W4 量化勉强），不构成对已定选型的挑战；若需备选，官方 Apache-2.0 的 1.7B/Nano 型号比「lite」这个不存在的名字更值得记录。

---

## B3. "Stable Audio 3 的 4-bit 量化版可在 8GB 设备运行。"

**核验结论：部分属实——Stable Audio 3 真实存在（stabilityai 官方，2026-05），但无官方 4-bit 量化版；现有 int4 均为社区 MLX（Apple 芯片）/ONNX 路线，对 toresa 的 NVIDIA Windows 目标机不适用；「可在 8GB 设备运行」查无一手来源。**

一手来源与关键引文：

- 模型存在：stabilityai 官方仓库 2026-05-16/18 批量发布：`stable-audio-3-medium` / `-medium-base` / `stable-audio-3-small-music(-base)` / `-small-sfx(-base)` / `stable-audio-3-optimized`（https://huggingface.co/stabilityai/stable-audio-3-optimized ）。optimized 卡原文："We release the weights of small and medium, **that can run on consumer-grade hardware**"；任务含 Text-to-Audio（music、sound-effects 标签）+ "inpainting, enabling targeted audio editing and the continuation of short recordings"。
- 4-bit：官方仅提供 w8a8（TFLite codec，默认）与 fp16 TensorRT；卡上**无任何 int4/4-bit 官方发布**。4-bit 只有社区仓库：`aufklarer/Stable-Audio-3-DiT-Small-Music-MLX-4bit`、`-DiT-Small-SFX-MLX-4bit`（MLX = Apple Silicon 专用）、`MusicForge/stable-audio-3-small-4bit`（同为 MLX/int4）、以及 ONNX q4（lsb、haixin、emojiiii98）。**「4-bit 量化版可在 8GB 设备运行」没有任何一手来源**——MLX 版与 NVIDIA 8GB 机器无关，ONNX q4 亦无 8GB 显存声明。
- 许可：`stable-audio-community`（Stability AI Community License），卡原文 "For commercial use, please refer to https://stability.ai/license"——与已定调研对 Stable Audio Open 的判断一致（年收入 <$1M USD 免费商用）。

依据级别：模型存在/许可 = 官方一手；「4-bit + 8GB」= 社区二手（且平台错配）+ 查无。
与已定选型的关系：**支持维持**（ACE-Step v1-3.5B 主选不动）。Stable Audio 3 是 2026-05 新系（比已定调研只列 Open 1.0/Small 更新），small-music/small-sfx 值得补进候选表，但其 4-bit 论据不成立、许可同属收入门槛型。

---

## B4. "ACE-Step-1.5：专门适配 8G 显存进行本地音乐生成。"

**核验结论：属实（v1.5 真实发布，且官方给出的显存数字比「8GB 适配」更好——"less than 4GB of VRAM"）；但「专门适配 8G」不是官方措辞，且许可证已从 v1 的 Apache-2.0 变为 MIT，能力面也有变化。**

一手来源与关键引文：

- 真实发布：官方 GitHub https://github.com/ace-step/ACE-Step README："**2026.01.28: Released ACE-Step v1.5 - Our latest and most advanced model is now available!**"；HF 官方仓库 https://huggingface.co/ACE-Music/Ace-Step1.5 （2026-01-23，text-to-audio），XL 系（base/sft/turbo）2026-04-02 追加。区别于已定选型 ACE-Step/ACE-Step-v1-3.5B（2025-04，Apache-2.0）——**v1.5 是新一代发布，不是同一模型的更新**（现由 ACE-Music org 发布）。
- 显存：模型卡原文 **"Runs locally with less than 4GB of VRAM."**；速度 "Generates a full song in under 2 seconds on an A100 and under 10 seconds on an RTX 3090."（8GB 卡上自然可行；「专门适配 8G」是对官方数字的保守转述）。依据：官方一手。
- 许可证：**MIT**（HF 标签 license:mit，全部官方 v1.5 仓库一致）。⚠️ 注意与 v1 的 Apache-2.0 不同（MIT 更宽松，商用无虞）。
- 能力差异（vs v1-3.5B）：模型卡能力列为 **Text2Music, Cover, Repaint, Extract, Lego, Complete**，并提 "versatile editing capabilities—such as cover generation, repainting" 与 "vocal-to-BGM conversion"，50+ 语言 prompt 遵循；另有 Qwen3 底座的 LM 组件（0.6B/1.7B/4B）。⚠️ **模型卡未再出现 v1 时代的 "remix/retake/Audio2Audio" 命名**——最接近 a2a 语义的是「Cover」（基于源音频的风格翻唱类变换）与「vocal-to-BGM」；repaint（局部重绘）保留。若迁移到 1.5，「源音频驱动变体」需按 Cover/Repaint 重新验证，不能默认 v1 的 Audio2Audio demo 工作流原样可用。ComfyUI 侧有官方打包 https://huggingface.co/Comfy-Org/ACE-Step-1.5 （2026-02-03）。

依据级别：官方一手。
与已定选型的关系：**建议修订（升级评估）**。已定主选 ACE-Step v1-3.5B（Apache-2.0、官方 8GB、a2a 能力命名完整）仍可用；但 v1.5 显存更低（<4GB）、速度更快（3090 全曲 <10s）、许可 MIT，若实测其 Cover/Repaint 能覆盖 toresa 的「源素材变体」语义，v1.5 应取代 v1 成为主选。Comfy-Org 官方打包降低了接入成本。

---

## 与已定选型的总对照

| 断言 | 结论 | 对已定选型 |
|---|---|---|
| A1 FLUX 3 Image Klein | 大体属实（新代际真实存在；5.6B/10 参考图/ComfyUI+Diffusers ✅；int8 5.8GB 官方支持 8GB 卡；「专为 8GB 设计」系转述；许可为 Kommunity 收入门槛型，非 Apache） | **建议补测**：与 FLUX.2-Klein 4B Distilled 并列候选（注意 16 步 vs 4 步、许可差异） |
| A2 Qwen-Image-2.1 7B + GGUF Q4_K_M | 部分属实：7B ✅（且已定调研记 20B 有误，应修）、GGUF Q4_K_M 4.2GB ✅（unsloth）；「6-8GB 可跑」查无；**许可 qwen-research 非商用 → 维持排除** | 支持维持排除；修正已定调研参数记录 |
| A3 SD1.5/SDXL + --medvram | 部分属实：SD1.5 无压力 ✅；--medvram 是 **A1111 专属**，ComfyUI 无此参数（cli_args.py 证实），ComfyUI 默认 DynamicVRAM 下 SDXL 不需要 flags | 支持维持 |
| A4 务必加 flags + 优先 GGUF | **不实（ComfyUI 语境）**：官方 README 原文要求移除所有 flags（"do the opposite"）与删除 GGUF（原生 convrot int8/w6a8 快 2 倍+） | 支持维持已定调研两条坑标注 |
| B1 Qwen3-TTS | **属实**：Qwen 官方开放权重（0.6B/1.7B，2026-01-21），Apache-2.0，官方 "as low as 97ms" 流式延迟、3 秒克隆 | **建议修订**：补入 TTS 候选（与 GPT-SoVITS 对比实测 Windows） |
| B2 moss-tts-lite | 部分属实：MOSS-TTS（8B, Apache-2.0）真实，但「moss-tts-lite」查无；W4GPTQ ~7.12GiB 是社区量化（baicai1145），「8GB 可跑质量档」无官方出处 | 支持维持 |
| B3 Stable Audio 3 4-bit | 部分属实：Stable Audio 3（stabilityai, 2026-05）真实（Community License），但 4-bit 仅社区 MLX/ONNX（Apple 系），无官方 4-bit，无 8GB 声明 | 支持维持；small/medium 可补入音效候选 |
| B4 ACE-Step-1.5 | **属实**：2026-01-28 发布，MIT，官方 "Runs locally with less than 4GB of VRAM"；但「remix/retake/Audio2Audio」命名未延续（改列 Cover/Repaint/Extract/Lego/Complete），需实测验证 | **建议修订**：v1.5 作为升级评估对象，重点实测「源音频变体」能力是否等价 v1 |

总评：/tmp/1 是「真实模型 + 混杂框架语境 + 个别虚构型号/无出处数字」的混合体。对 toresa 的 actionable 增量有三条：①生图侧 FLUX.3 Image Klein（int8-convrot 官方 8GB 支持证）值得补测；②TTS 侧 Qwen3-TTS 开放权重是已定调研漏掉的强候选；③音频侧 ACE-Step 1.5（MIT、<4GB）值得升级评估。其余断言（GGUF 优先、--medvram、moss-tts-lite、Stable Audio 3 4-bit）在 ComfyUI/NVIDIA-Windows/商用许可三个约束下均不成立或无一手依据。

### 核验中未能获取的来源（如实标注）

- ModelScope 对「moss-tts-lite」的检索（API 404，页面 JS 渲染无法抓取）——仅能确认 HF 查无。
- docs.comfy.org 未检索到 FLUX 3 Image Klein 教程页（两个 URL 猜测均 404）；ComfyUI 支持证据改用 BFL 官方 `-comfy` 打包仓库背书。
- ACE-Music/Ace-Step1.5 模型卡未给总参数量（仅 LM 组件 0.6B/1.7B/4B），v1.5 总参数量未核实。
