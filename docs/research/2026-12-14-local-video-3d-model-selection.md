# 本地视频与图生 3D 模型选型调研（票 #69）

日期：2026-12-14 ｜ 关联：issue #69（视频 + 图生 3D 本地生成），地图 #68 ｜ 方法：WebSearch/WebFetch + HuggingFace API + GitHub API 一手来源核验

## TL;DR

- **视频主选：Wan2.2 TI2V-5B（ComfyUI 原生，Apache-2.0）**。ComfyUI 官方文档唯一写明「8GB 显存可跑」的视频模型（"The Wan2.2 5B version should fit well on 8GB vram with the ComfyUI native offloading"，[docs.comfy.org](https://docs.comfy.org/tutorials/video/wan/wan2_2)），官方称单张消费级显卡 5s 720P 视频不到 9 分钟（[Wan2.2 GitHub](https://github.com/Wan-Video/Wan2.2)）；显存吃紧时换 QuantStack GGUF 量化（Q4/Q5）+ umt5 fp8 文本编码器。备选 **Wan2.1 T2V-1.3B**（官方明示 8.19GB VRAM、5s@480P 在 4090 上约 4 分钟，Apache-2.0，但 1.3B 只有 T2V 无 I2V）。外部材料中的「MiniMax-H3 + GGUF Q2_K 6.7G」确实存在（unsloth 量化实测 6.72GB），但该方案最重（33B 主干 + Qwen3-VL-32B 文本编码器必须卸载到系统内存 + 5.2GB 视频 VAE），8GB Windows 下是最脆弱的路线，只作观察项。
- **图生 3D 主选：Hunyuan3D-2mini / Hunyuan3D-2（shape）**，显存最省且有官方数字（mini 5GB、2.0 shape 6GB，[ComfyUI 官方教程](https://docs.comfy.org/tutorials/3d/hunyuan3D-2)），ComfyUI 原生 shape 节点 + 输出 `.glb`，官方支持 Windows。纹理阶段官方要 12–16GB，8GB 上首期只做 shape-only（glb 几何），纹理用 Kijai wrapper（社区）低分辨率试探或留到后续。备选 **TRELLIS.2-4B**（微软，MIT，ComfyUI 官方原生工作流 + int8 量化，质量上限最高，但官方最低显存 24GB、社区实测 1024 级管线峰值 ~11GB 起，8GB 需实测后才敢用）。快速兜底 **TripoSR**（官方 README 明示默认 6GB VRAM，MIT，秒级出网格）。
- **3D 外部断言核验**：「TRELLIS 2」真实存在（微软官方 `microsoft/TRELLIS.2-4B`，4B 参数，MIT）✅；但「ComfyUI 开 Low VRAM Mode 即可在 8GB（RTX 3060）跑」**未找到任何官方或社区一手来源佐证**，且官方 README 写明最低 24GB、GitHub issue 社区实测 1024 级管线在 23GB 卡上都 OOM（修复后 ~11GB）——判定为**失真/夸大**。「TripoSR 基础运行仅需 6GB+ 显存」**属实**（官方 README 原话）。
- **视频外部断言核验**：「MiniMax-H3 GGUF Q2_K 6.7G」**属实**（unsloth/MiniMax-H3-GGUF 文件实测 6.72/6.68GB），但「480P 5s 是 8GB 硬门槛」无一手来源、官方默认输出短边 768P——部分属实。「Wan2.2-ReMixV3.0」**存在**（Civitai 社区合并模型 v3.0，基于 Wan2.2 I2V-A14B），但它是一个 NSFW 社区微调 checkpoint，与「AI 漫剧优化」无关；「VBVR 显存分片模块」**张冠李戴**——VBVR 实为「Very Big Video Reasoning」视频推理数据集/LoRA 套件，与显存分片毫无关系。两条核心描述均失真。
- **8GB 显存共存：任务级串行交替，ComfyUI 单实例**。视频（5B 峰值 ~7–9GB）与 3D（5–6GB shape）都不可与其他模态常驻共存；建议统一进 ComfyUI 单实例队列，按「生图 → 视频 → 3D」分批调度，每类任务连续批处理以摊薄模型加载成本（DiT 权重 10GB 级，NVMe 冷加载秒级到十秒级）。详见 §5。

---

## 1. 背景与约束

- 目标机器：Windows，32GB RAM / 8GB VRAM（NVIDIA），GPU 推理必须原生 Windows（不能依赖 Linux 容器）。ComfyUI 桌面版原生支持 Windows，是本调研所有候选的公共宿主。
- 首期范围：视频 ≤5s 短片段（480P 级即可，图生视频优先）；3D 仅图生 3D（单图 → 网格，glb/obj 输出）。
- 同机已有：生图（ComfyUI + FLUX 小模型）、音频（ACE-Step + GPT-SoVITS），已定任务级串行交替。视频/3D 加入后继续串行，**不做双模型常驻**。
- 服务化：toresa 经 HTTP API 调用（OpenAI 兼容或自定义 Adapter）。ComfyUI 是主控工具，优先「ComfyUI 原生支持」或「独立 HTTP API」的方案。
- 依据级别标注：**官方** = 官方 README/模型卡/文档原话；**社区实测** = GitHub issue / Reddit / 社区整合包等二手实测，附链接；**估算推算** = 本调研按参数量/带宽推算，未实测。

---

## 2. 视频生成候选

### 2.1 逐候选要点

**Wan2.2 TI2V-5B（阿里，Apache-2.0）** — 首期首选。
- 显存：ComfyUI 官方教程唯一明示的 8GB 数字："The Wan2.2 5B version should fit well on 8GB vram with the ComfyUI native offloading"（[docs.comfy.org](https://docs.comfy.org/tutorials/video/wan/wan2_2)，**官方**）。注意 Wan2.2 官方仓库 README 写的是 TI2V-5B「至少 24GB」（指官方 bf16 推理脚本，无 offload），两者不矛盾——ComfyUI 原生 offloading 是关键。
- 规格：720P（1280×704）24FPS、5s 官方耗时「单张消费级显卡 <9 分钟」（4090）（[Wan2.2 GitHub](https://github.com/Wan-Video/Wan2.2)，**官方**）；480P 级可由输出分辨率下调获得（ComfyUI 侧自由设定，无官方 480P 基准 → 8GB 下 5s@480P 耗时 **估算推算 5–15 分钟**，加 lightx2v 蒸馏 LoRA 可显著缩短）。
- 量化：官方 fp16（Comfy-Org/Wan-2.2 repack）；社区 GGUF 齐全（QuantStack/Wan2.2-TI2V-5B-GGUF、unsloth/Wan2.2-TI2V-5B-FP8）；文本编码器 umt5_xxl fp8_e4m3fn（官方教程下载项）。
- ComfyUI：**原生**（官方教程 + 官方 workflow template）；也有 Kijai/ComfyUI-WanVideoWrapper（Apache-2.0，社区）。
- Windows：ComfyUI 原生路径，无障碍。

**Wan2.1 T2V-1.3B（Apache-2.0）** — 最稳的 480P 低显存兜底。
- 显存：官方 README 原话 "The T2V-1.3B model requires only 8.19 GB VRAM"，"5-second 480P video on an RTX 4090 in about 4 minutes"（[Wan2.1 GitHub](https://github.com/Wan-Video/Wan2.1)，**官方**）。
- 局限：1.3B **只有 T2V**（I2V 只有 14B 版，8GB 不可行）；480P 画质一般但官方推荐 480P（720P 训练不足）。带 `--offload_model True --t5_cpu` 官方降显存参数。社区 LightX2V 框架称可在 RTX 4060 (8GB) 跑 Wan 系（**社区**，见 Wan2.1 README 引用）。
- 3–4B 参数量级 + 8.19GB 官方数字，是「8GB 恰好能跑」的唯一官方背书选项；作为视频备选。

**MiniMax-H3（MiniMaxAI，2026-08 开源，自定义 Community License）** — 能力最强、8GB 最脆弱。
- 真身：`MiniMaxAI/MiniMax-H3`，全模态视频+原生立体声生成，输出 4–15s、24FPS、短边默认 768px、2K 需额外模块（未开源）（[HF 模型卡](https://huggingface.co/MiniMaxAI/MiniMax-H3)，**官方**）。架构：**33B dense transformer**（其中 ~13B AdaLN 分支推理时可预计算不加载）+ **Qwen3-VL-32B 文本编码器** + 双 VAE（[GitHub](https://github.com/MiniMax-AI/MiniMax-H3)，**官方**）。
- 量化/ComfyUI：unsloth 出全套 GGUF（**Q2_K 实测 6.72GB**、ref2va 6.68GB，[unsloth/MiniMax-H3-GGUF](https://huggingface.co/unsloth/MiniMax-H3-GGUF)）；Comfy-Org 官方 repack（int8_convrot / fp8_scaled / w6a8 + nvfp4 文本编码器 + 4/8-step Turbo LoRA，[Comfy-Org/MiniMax-H3](https://huggingface.co/Comfy-Org/MiniMax-H3)）；社区 INT8 后端（LiconStudio）。ComfyUI 官方 workflow 模板存在（GitHub README 官方链接）。
- 8GB 可行性：主模型 Q2_K 6.72GB 已占掉大部分显存，**Qwen3-VL-32B 编码器（GGUF Q2_K_M 也有 13.1GB）必须留在系统内存**（32GB RAM 够放），视频 VAE fp16 还有 5.21GB——必须分块/流式解码。外部材料「依赖系统内存卸载文本编码器」与该架构吻合，但**未找到逐字一手来源**；480P（短边 768 默认，可更低但无官方背书）+ 5s（在 4–15s 范围内）技术上有据，**8GB 实跑属估算推算，风险最高**。unsloth 示例输出为 960×544（**官方量化库示例**）。
- 许可证：MiniMax H3 Community License——**商用免费门槛为年收入 >2000 万美元需授权**；**排他领土：EU/UK/韩国/美国被排除**（LICENSE 原文 "Excluded Territories means the European Union, the United Kingdom, the Republic of Korea and the United States of America"）。中国大陆使用在许可领土内，但若 toresa 服务美国用户需注意（已核 LICENSE 原文）。

**HunyuanVideo-1.5（腾讯，8.3B）** — 质量强但 8GB 不够。
- 官方 README："Minimum GPU Memory: 14 GB (with model offloading enabled)"（[HF](https://github.com/Tencent-Hunyuan/HunyuanVideo-1.5)，**官方**）；480P I2V step-distilled 模型 RTX 4090 端到端 75 秒（**官方**）。社区 Wan2GP 整合称「低至 6GB VRAM 可跑 Hunyuan Video 1.5」（README 引用，**社区**）——有 480P I2V GGUF（jayn7/HunyuanVideo-1.5_I2V_480p-GGUF），但在 8GB + 原生 ComfyUI 路径上无官方背书。许可证 tencent-hunyuan-community（自定义）。
- 结论：**不作首期**，留作后续换卡/低步数蒸馏观察对象。

**LTX-Video（Lightricks）** — 极速轻量备选。
- 规格：0.9.8 有 13B 与 **2B distilled** 两档（[GitHub](https://github.com/Lightricks/LTX-Video)，**官方**）；2B distilled 可实时级推理（官方叙事），GGUF 由 city96 维护（city96/LTX-Video-0.9.6-distilled-gguf）。社区另有 LTX 2.3 相关 LoRA（VBVR-LTX2.3，见 §2.2）。
- 显存：官方未给 8GB 数字；2B distilled fp8/GGUF **估算推算 4–6GB**，是候选中最轻。
- 许可证：代码 Apache-2.0；权重 **LTX-Video Open Weights License**——年收入 ≥1000 万美元的实体需购买商用授权，以下免费含商用（LICENSE 原文已核）。
- ComfyUI：原生 + Lightricks 官方 ComfyUI-LTXVideo 工作流库。

**CogVideoX（智谱）** — 不推荐。
- 2B 权重 Apache-2.0，5B 权重为 CogVideoX License（免费商用但需登记 + 月访问量 ≤100 万人次，已核 LICENSE 原文）；5B-I2V 无官方 8GB 数字，社区跑 5B 需 ~10GB+（**社区经验**）；质量/生态已被 Wan 系压制。

**VACE（Wan2.1-VACE，阿里，Apache-2.0）** — 能力扩展项而非首期主力。
- 1.3B 版支持 480P（官方 README），官方 8.19GB 级别与 Wan2.1-1.3B 同量级（**官方**）；强项是视频编辑/参考控制（V2V、参考图扩展），首期「单图→5s 片段」用不上其全部能力；GGUF 有社区版（QuantStack/Wan2.1_14B_VACE-GGUF、samuelchristlie/Wan2.1-VACE-1.3B-GGUF）。留作二期「素材改造型」能力储备。

### 2.2 /tmp/1 视频断言核验

**断言 1：「MiniMax-H3 需 GGUF Q2_K (6.7G) 主模型 + 系统内存卸载文本编码器，才能 8GB 跑 480P/5s」**
- 「MiniMax-H3」**真实存在且已开源**：HuggingFace `MiniMaxAI/MiniMax-H3`（image-text-to-video），GitHub `MiniMax-AI/MiniMax-H3`（33B dense transformer + Qwen3-VL-32B 编码器）。
- GGUF Q2_K：**属实**。unsloth/MiniMax-H3-GGUF 文件列表实测 `minimax_h3_fl2va_pruned-Q2_K.gguf = 6.72 GB`、ref2va 6.68GB，另有 UD-Q2_K_XL 8.06GB。
- 「卸载文本编码器到系统内存」：架构上必然（编码器是 Qwen3-VL-32B，GGUF Q2_K_M 仍 13.10GB），但**官方 README/模型卡未写这一具体操作**（官方部署示例是 4 卡 SGLang）——判**架构属实、操作表述为社区做法**。
- 「8GB 跑 480P 5s」：**无法核实为一手结论**。官方默认短边 768px；8GB 精确可行性未见官方或可引用社区实测。搜证范围：HF 模型卡与文件列表、MiniMax GitHub README、unsloth README、Comfy-Org repack README、必应搜索。
- **总判定：部分属实（模型/量化数字属实，「480P 5s @8GB」为社区级说法无一手来源）**。

**断言 2：「Wan2.2-ReMixV3.0 专为 AI 漫剧优化，VBVR 显存分片模块是 8G 显卡运行核心，必须配 --lowvram」**
- 「Wan2.2-Remix」**存在**：Civitai 模型 2003153「Wan2.2-Remix (T2V&I2V)」，版本线 v2.0/v2.1/**v3.0**（I2V High/Low v3.0，fp8_e4m3fn），HF 有 GGUF 转档（BigDannyPt/Wan-2.2-Remix-GGUF）。但它是一个 **NSFW 社区合并 checkpoint**（文件名自带 NSFW、基模 Wan2.2 I2V-A14B），不是「AI 漫剧」专项优化，也不是官方产物。
- 「VBVR 显存分片」**张冠李戴**：VBVR 实为 **"Very Big Video Reasoning"**（Video-Reason 组织，arXiv 2602.20159，200 类推理任务/百万级视频片段的数据集 + Bench + 基于 Wan2.1/2.2/LTX2.3 的推理 LoRA），与显存管理/分片无关。LiconStudio 的 VBVR LoRA（对 H3/Wan2.2）用途是「物体一致性、动作逻辑」，同样不是显存技术。ComfyUI 现实中的显存技术是原生 offloading / block swap / ComfyUI-MultiGPU disperse 等，均不叫 VBVR。
- 「8G 显卡核心 + --lowvram」：Wan2.2 8GB 的官方答案是 **TI2V-5B + ComfyUI 原生 offloading**（docs.comfy.org），与 ReMixV3.0（14B 基模的社区合并）无关；`--lowvram` 确是 ComfyUI 真实启动参数。
- **总判定：失真（模型名存在但性质、用途、显存机制描述均不成立）**。

### 2.3 视频对比表

| 模型 | 参数量 | 量化途径 | 8GB 显存可行性（依据） | 5s@480P 耗时估算 | ComfyUI 集成 | HTTP API | License | Windows | 依据级别 |
|---|---|---|---|---|---|---|---|---|---|
| **Wan2.2 TI2V-5B** | 5B | 官方 fp16；社区 GGUF（QuantStack）、fp8（unsloth） | **可行**：官方文档明示 8GB + native offloading | 720P 5s <9min@4090（官方）；480P@8GB 估 5–15min | **原生**（官方教程+模板） | ComfyUI API | **Apache-2.0** | ✅ | 官方 |
| Wan2.1 T2V-1.3B | 1.3B | 官方 bf16；DiffSynth FP8 | **可行**：官方 8.19GB | **官方**：4min@4090；8GB 估 6–12min | 原生 + Kijai wrapper | ComfyUI API | **Apache-2.0** | ✅ | 官方 |
| MiniMax-H3 (pruned Q2_K) | 33B（13B AdaLN 可不载）+ 32B 编码器 | unsloth GGUF Q2_K–Q8；Comfy-Org int8_convrot/fp8/nvfp4；4-step Turbo LoRA | **勉强/高危**：Q2_K 6.72GB + VAE 5.2GB，编码器必须驻留 RAM；无 8GB 官方/社区实测 | 估 10–30min（**估算推算**） | 原生（官方模板） | ComfyUI API / SGLang | MiniMax H3 Community（**<$20M 免商用；EU/UK/KR/US 排除**） | ComfyUI 路径可用 | 官方（模型/量化）+ 估算（显存） |
| HunyuanVideo-1.5 (480P I2V) | 8.3B | 官方 step-distill；GGUF（jayn7） | **不可行（官方 14GB 起）**；Wan2GP 声称 6GB（社区） | 75s@4090（官方 step-distilled） | 原生（Comfy-Org repack） | ComfyUI API | tencent-hunyuan-community（自定义） | ComfyUI 路径可用 | 官方（14GB）+ 社区（6GB） |
| LTX-Video 2B distilled (0.9.8) | 2B | 官方 fp8；city96 GGUF | **可行（估算）**：估 4–6GB，官方无数字 | 接近实时级（官方叙事）；8GB 估 <5min | 原生 + 官方工作流库 | ComfyUI API | 代码 Apache-2.0；权重 **LTX Open Weights（≥$10M 收入需付费）** | ✅ | 官方（规格）+ 估算（显存） |
| CogVideoX-5b(-I2V) | 5B | diffusers fp16 | 不推荐：估 >10GB（社区） | 估 10min+ | 原生（diffusers/Comfy） | ComfyUI API | CogVideoX License（需登记，≤100万 MAU 免费） | ✅ | 社区（显存） |
| Wan2.1-VACE-1.3B | 1.3B | 社区 GGUF | 可行（同 1.3B 量级） | 同 Wan2.1-1.3B | 原生 + wrapper | ComfyUI API | **Apache-2.0** | ✅ | 官方（规格） |

---

## 3. 图生 3D 候选

### 3.1 逐候选要点

**Hunyuan3D-2 / 2mini（腾讯，2025-01/03）** — 首期主选。
- 显存：ComfyUI 官方教程原话："the standard version needs 6GB VRAM for shape generation, and the complete process (shape + texture) requires only 12GB VRAM"、"The Hunyuan3D-2mini model requires only 5GB VRAM"（[docs.comfy.org](https://docs.comfy.org/tutorials/3d/hunyuan3D-2)，**官方**）。官方 GitHub：shape 6GB / shape+texture 16GB（**官方**）。
- ComfyUI：**原生 shape 节点**（`Hunyuan3Dv2Conditioning` 等，支持 2.0/2mv/2.1）；纹理/材质需社区 wrapper（Kijai Hunyuan3DWrapper）。输出 **`.glb`** 到 `output/mesh`；官方 GitHub 确认 glb/obj 均可。
- Windows：官方 README 明示 "Hunyuan3D 2.0 supports Macos, Windows, Linux"，且有多个社区 Windows 整合包（**官方**）。
- 许可证：**Tencent Hunyuan 3D 2.0 Community License**（已核 LICENSE 原文）：领土排除 EU/UK/KR；**月活 >100 万才需向腾讯申请授权**，以下免费商用。toresa 量级完全够。
- 首期建议：**shape-only（glb）**，单图→网格 5–6GB；纹理留待显存余量实测（12GB 官方数字超出 8GB）。

**TRELLIS.2-4B（微软，2025-12 论文/开源，MIT）** — 质量上限最高，8GB 待实测。
- 真身：`microsoft/TRELLIS.2-4B`（HF，**license: mit**，arXiv 2512.14692），GitHub `microsoft/TRELLIS.2`："a state-of-the-art large 3D generative model (4B parameters)"。O-Voxel 稀疏体素结构，支持开放曲面/非流形/内部结构，PBR 材质（BaseColor/Roughness/Metallic/Opacity），导出 `sample.glb`（**官方**）。
- 显存：官方 README "An NVIDIA GPU with at least 24GB of memory is necessary"（**官方**）。GitHub issue #188 社区实测：23GB A10G 上 1024 级管线解码后峰值 ~21GB，释放采样张量后降到 **~11GB**；16GB 卡 + 分块解码可跑 1536 级；另有社区流式加载方案称峰值 <3GB（ROCm fork，**社区实测/实验性**）。**没有任何「8GB RTX 3060 + Low VRAM Mode」的一手来源**。
- ComfyUI：**官方原生**——Comfy-Org/TRELLIS.2 repack（bf16 + int8_convrot）+ 官方工作流模板 `3d_pixal3d_trellis2_image_to_model.json`，官方教程 [docs.comfy.org/tutorials/3d/trellis2](https://docs.comfy.org/tutorials/3d/trellis2)（BiRefNet 抠图 → 结构 → shape 细化至 1536 → PBR 纹理 → DC remesh/QEM 减面/UV 展开/烘焙）。教程未给任何 VRAM 数字。
- 首期建议：**备选**，先在目标机实测 int8_convrot + 低分辨率（512³）；若 OOM 则等 ComfyUI 侧分块/卸载优化成熟。

**TripoSR（Stability AI + Tripo AI，2023-11，MIT）** — 轻量兜底。
- 显存：官方 README 原话 "The default options takes about **6GB VRAM** for a single image input"（[GitHub](https://github.com/VAST-AI-Research/TripoSR)，**官方**）——外部断言属实。
- 速度：官方 "<0.5 seconds on an NVIDIA A100"；消费级卡秒级（**官方基准/推算**）。
- 输出：网格 + 顶点色，`--bake-texture` 出烘焙纹理（glb 可再转）；无 ComfyUI 原生节点（社区节点散见，未核验）。Windows：纯 PyTorch，无障碍。
- 局限：2023-11 的 LRM 路线，质量明显弱于 Hunyuan3D-2/TRELLIS.2；适合「快速预览网格」场景。

**TripoSG（VAST-AI，2025，MIT）** — 值得留意的轻量新秀。
- 显存：官方 README 原话 "CUDA-enabled GPU with at least **8GB VRAM**"（[GitHub](https://github.com/VAST-AI-Research/TripoSG)，**官方**）。
- 许可证：**MIT**（已核 LICENSE 文件，"Copyright (c) 2025 VAST-AI-Research"）。单图→shape（+scribble 输入变体），有 GGUF 社区转档（oxide-lab/TripoSG-GGUF）。
- ComfyUI：无原生节点（社区 3D-Pack 路线，未核验成色）；需 Gradio/CLI 自包服务。输出网格（glb/obj 经后处理）。
- 首期定位：与 Hunyuan3D-2mini 互为备胎；若追求全 MIT 干净许可链，它是 8GB 官方背书最干净的一个。

**Hunyuan3D-2.1（腾讯，2025-06）** — 不选。
- 3.0B DiT + PBR 纹理，官方 README："10 GB VRAM for shape generation, 21GB for texture, 29GB total"（**官方**）——8GB 不可行。许可证同样是 Tencent Hunyuan 2.1 Community License（**不是 Apache**，已核 LICENSE 原文）。Comfy-Org/Hunyuan-3D-2.1 repack 存在（原生 shape，模型文件约 7.4GB，官方教程）。

**Hunyuan3D-Omni（腾讯，2025-09）** — 观望。
- 多输入（图/点云/骨架/体素）统一 3D 生成，许可证 tencent-hunyuan-community（HF 卡，已核）；未给 8GB 显存数字；定位超出自前需求。

**「Hunyuan3D-2.5」「Stable3DGen」**：**未找到**。HF 搜索 `Hunyuan3D-2.5` 无任何结果；`Stable3DGen` 未检索到可信一手来源——判**无法核实**（疑似外部材料编造或转述失真）。HoloPart（VAST-AI，部件分解）为辅助工具非图生 3D 主力，不单列。

### 3.2 图生 3D 对比表

| 模型 | 参数量 | 一手来源 | 显存（依据） | ComfyUI 集成 | 输出 | License（商用） | Windows | 依据级别 |
|---|---|---|---|---|---|---|---|---|
| **Hunyuan3D-2 / 2mini** | 1.1B / 0.6B | [GitHub](https://github.com/Tencent-Hunyuan/Hunyuan3D-2)、[HF](https://huggingface.co/tencent/Hunyuan3D-2) | **shape 6GB / mini 5GB（官方）**；shape+texture 12–16GB | **原生 shape**；纹理走 Kijai wrapper（社区） | **glb**（原生输出）、obj 可转 | Tencent Hunyuan 2.0 Community（**MAU≤100万免费商用**；EU/UK/KR 排除） | ✅ 官方明示 | 官方 |
| **TRELLIS.2-4B** | 4B | [GitHub](https://github.com/microsoft/TRELLIS.2)、[HF](https://huggingface.co/microsoft/TRELLIS.2-4B) | **官方 24GB 起**；社区 1024 级 ~11GB（issue #188）、实验性流式 <3GB | **原生**（官方 repack+模板+教程，int8） | glb（PBR 材质） | **MIT** | 官方仅测 Linux；ComfyUI 路径可 Windows | 官方 + 社区实测 |
| **TripoSG** | ~1.5B 级（未核） | [GitHub](https://github.com/VAST-AI-Research/TripoSG) | **官方 ≥8GB** | 无原生（社区） | 网格（glb/obj 经后处理） | **MIT** | 纯 PyTorch ✅ | 官方（显存） |
| **TripoSR** | ~0.5B 级 | [GitHub](https://github.com/VAST-AI-Research/TripoSR) | **官方 6GB（默认选项）** | 无原生（社区节点散见） | 网格+顶点色/烘焙纹理 | **MIT**（代码+权重，官方原话） | 纯 PyTorch ✅ | 官方 |
| Hunyuan3D-2.1 | 3.0B + 1.3B | [GitHub](https://github.com/Tencent-Hunyuan/Hunyuan3D-2.1) | shape 10GB / 纹理 21GB（**官方**）→ 8GB 不可行 | 原生 shape（Comfy-Org repack，文件 ~7.4GB） | glb | Tencent Hunyuan 2.1 Community（**非 Apache**） | ComfyUI 路径可用 | 官方 |
| Hunyuan3D-Omni | 未核 | [HF](https://huggingface.co/tencent/Hunyuan3D-Omni) | 无官方数字 | 无原生 | 网格 | tencent-hunyuan-community | 未核 | 官方（许可） |

---

## 4. /tmp/1 断言核验结论汇总

| # | 原断言 | 核验结果 | 一句话结论 | 一手来源 |
|---|---|---|---|---|
| 1 | MiniMax-H3 需 GGUF Q2_K (6.7G) 主模型 + 系统内存卸载文本编码器，才能 8GB 生成 480P/5s | **部分属实（关键数字属实，8GB/480P 结论无法核实）** | 模型开源属实、Q2_K 实测 6.72/6.68GB、编码器（Qwen3-VL-32B）必须卸载与架构吻合；但「8GB 下 480P/5s」无任何一手实测，官方默认短边 768 | [HF 模型卡](https://huggingface.co/MiniMaxAI/MiniMax-H3)、[unsloth GGUF](https://huggingface.co/unsloth/MiniMax-H3-GGUF)、[GitHub](https://github.com/MiniMax-AI/MiniMax-H3) |
| 2 | Wan2.2-ReMixV3.0 专为 AI 漫剧优化，VBVR 显存分片是 8G 显卡核心，必须配 --lowvram | **失真** | Wan2.2-Remix v3.0 是 Civitai NSFW 社区合并模型（非漫剧、非官方）；VBVR 是「Very Big Video Reasoning」数据集/LoRA 套件，与显存分片无关；Wan2.2 的 8GB 正解是 TI2V-5B + ComfyUI 原生 offloading | [Civitai 2003153](https://civitai.com/models/2003153)、[BigDannyPt GGUF](https://huggingface.co/BigDannyPt/Wan-2.2-Remix-GGUF)、[Video-Reason/VBVR-Wan2.2](https://huggingface.co/Video-Reason/VBVR-Wan2.2)、[docs.comfy.org](https://docs.comfy.org/tutorials/video/wan/wan2_2) |
| 3a | TRELLIS 2：微软开源 4B，ComfyUI Low VRAM Mode 可在 8GB（RTX 3060）单图生 3D | **模型属实、8GB 说法未获证实（倾向夸大）** | TRELLIS.2-4B 真实存在（MIT）；官方最低 24GB，社区实测 1024 级 ~11GB；「Low VRAM Mode + 8GB」搜遍官方 README/教程/issue 无出处 | [GitHub](https://github.com/microsoft/TRELLIS.2)、[HF](https://huggingface.co/microsoft/TRELLIS.2-4B)、[issue #188](https://github.com/microsoft/TRELLIS.2/issues/188)、[ComfyUI 教程](https://docs.comfy.org/tutorials/3d/trellis2) |
| 3b | TRELLIS 首版（2024-12）为对照 | 属实 | TRELLIS-image-large 1.2B，官方最低 16GB，MIT，仅测 Linux | [GitHub](https://github.com/microsoft/TRELLIS) |
| 4 | TripoSR 基础运行仅需 6GB+ 显存 | **属实** | 官方 README 原话 "The default options takes about 6GB VRAM"；MIT（含权重）；单图、秒级、`--bake-texture` 出纹理 | [GitHub](https://github.com/VAST-AI-Research/TripoSR) |
| 5 | Hunyuan3D-2.1 是 Apache 许可（背景知识纠偏） | **失真** | 2.1 仍是 Tencent Hunyuan 2.1 Community License（已核 LICENSE 原文）；整族（2.0/2mini/Omni/1.5 视频）都是腾讯自定义协议 | [2.1 LICENSE](https://github.com/Tencent-Hunyuan/Hunyuan3D-2.1/blob/main/LICENSE) |

---

## 5. 推荐组合与 8GB 串行交替可行性

### 5.1 推荐组合

| 模态 | 主选 | 备选 | 观望 |
|---|---|---|---|
| 视频（≤5s，480P 级，图生视频优先） | **Wan2.2 TI2V-5B**（fp16 + GGUF 降档，ComfyUI 原生 offloading） | **Wan2.1 T2V-1.3B**（纯文生视频兜底，官方 8.19GB） | MiniMax-H3 Q2_K（音视频一体，需实测）；HunyuanVideo-1.5（14GB 起）；LTX-Video 2B（速度兜底） |
| 图生 3D（单图→glb） | **Hunyuan3D-2（shape-only）**，2mini 显存不够时顶上 | **TripoSG**（MIT，官方 8GB）/**TripoSR**（秒级预览） | TRELLIS.2（质量上限，需 8GB 实测 int8 + 512³） |

选型理由一句话版：**两条主选都是「官方直接背书 8GB / 6GB / 5GB 显存数字 + ComfyUI 原生集成 + 输出 glb」的唯一组合**；其余候选要么显存官方数字超标（HunyuanVideo-1.5、Hunyuan3D-2.1、TRELLIS.2），要么集成/许可有折损。

### 5.2 与生图/音频任务级串行交替可行性

**结论：可行，且必须继续串行；所有候选收敛到 ComfyUI 单实例 + 任务级队列。**

显存时间线估算（单类任务独占 8GB 时刻表，均为估算推算，首票落地时实测校准）：

| 时段 | 任务 | 显存峰值 | 常驻者 |
|---|---|---|---|
| T0 | 生图（FLUX 小模型，既有） | ~6–8GB | 无（独占） |
| T1 | 视频：Wan2.2 5B（fp16 + umt5 fp8 + VAE，native offload） | ~7–9GB（官方"fit well on 8GB"） | 无 |
| T2 | 3D：Hunyuan3D-2 shape（1.1B fp16） | ~6GB（官方） | 可与轻量任务并存（3D shape 是全场最轻） |
| T3 | 音频：ACE-Step（既有，峰值 8GB）/ GPT-SoVITS（2–4GB） | 同既有结论 | GPT-SoVITS 可常驻 |

关键工程判断：

1. **ComfyUI 单实例，禁双实例**。视频与 3D 都有 ComfyUI 原生支持，主控无需引入第二套推理服务；3D 的 TripoSR/TripoSG 若启用，再按 ADR-0002 加独立 Adapter（Gradio/CLI 自包 FastAPI）。
2. **模型加载/卸载成本**：换模态即换 DiT——Wan2.2 5B fp16 权重 10GB 级、Hunyuan3D-2 1.1B 约 2–3GB、文本编码器（umt5 fp8 ~6GB 级）。NVMe 顺序读按 3GB/s 计，单次冷切换 **秒级到十余秒**，相对分钟级的生成耗时占比小；因此**按模态分批（batch）比按任务逐条切换**更省——调度层把同类任务凑批下发。
3. **显存归还**：沿用音频调研结论——Windows 上进程退出是唯一可靠归还方式；ComfyUI 内先靠 `--lowvram`/权重卸载 + 模型卸载策略，必要时空闲超时杀进程冷重启。
4. **3D 纹理与视频高分辨率是同一种「8GB 边界外」能力**：Hunyuan3D-2 shape+texture（官方 12GB）与 Wan2.2 720P 满血都在边界外，首期统一收窄（shape-only / 480P 级），待 TRELLIS.2 int8 或 Hunyuan3D 纹理低显存路径实测通过再放开。
5. **许可链检查（商用）**：主选组合 Wan2.2（Apache-2.0）+ Hunyuan3D-2（MAU≤100 万免费商用，toresa 当前量级安全）均无年收门槛问题；备选 TripoSG/TripoSR（MIT）最干净；TRELLIS.2（MIT）若实测通过可升级为主选。MiniMax-H3 注意其许可排除 EU/UK/KR/**美国**领土，服务面向需评估。

---

## 附：本次核验方法与局限

- 搜索通道：WebSearch 工具当日故障，改用 Bing/DuckDuckGo + HuggingFace REST API（模型元数据、文件尺寸）+ GitHub API（issues/LICENSE）+ 官方 README 抓取，所有许可证均核到 LICENSE 原文。
- 局限：未在任何 GPU 上实测；所有 8GB 耗时/显存峰值中标注「估算推算」者需在目标机（Windows 8GB 卡）以 ComfyUI 实测校准；TRELLIS.2 与 MiniMax-H3 的 8GB 可行性是目前最大的两个实测风险点。
