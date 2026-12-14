# 本地音频生成模型选型调研（票 #60）

日期：2026-12-14 ｜ 关联 ADR：0002（Provider Profile / Adapter）、0003（caption 再生成路线）、0007（百炼为主力）

## TL;DR

- **音乐/音效主选：ACE-Step v1-3.5B**。唯一官方写明「Max VRAM 8GB」的音乐生成模型（官方 README，2025-05 优化后），Apache-2.0 商用无虞，且是候选中 **audio-to-audio 能力最完整**的（Remix / Retake 变体 / Repainting / 基于 Gradio demo 的 Audio2Audio），text-to-audio 同步覆盖，Gradio 服务化 + Windows 官方支持（需 `triton-windows`）。备选 **Stable Audio Open**（音效/短音效质量好、diffusers 接入最简单，但模型卡只标注 text-to-audio，License 为 Stability AI Community License——年收入 <1M USD 免费商用）；MusicGen Melody 的旋律条件生成最贴合「源音频驱动」语义但权重 CC-BY-NC，且 audiocraft 官方未提 Windows（建议走 transformers 推理）。
- **TTS 克隆主选：GPT-SoVITS（v2Pro/v5）**。MIT 协议、官方 Windows 一键整合包 + `install.ps1`、5 秒参考音频零样本克隆、自带 `api_v2` HTTP API（支持流式），社区实测推理约 2–4GB 显存（官方未列数字）。备选 **F5-TTS**（`pip install f5-tts` 最干净，权重 CC-BY-NC）。
- **音频 caption：走 DashScope OpenAI 兼容端点，模型用 `qwen3.8-omni-flash`**。票面提到的 `qwen2-audio-instruct` / `qwen-omni-turbo` 已从百炼模型列表消失；现行全模态模型为 qwen3.8-omni-flash（音频输入→文本输出，Chat Completions 直连，`input_audio` 传 base64，编码后 <10MB）。`qwen-audio-3.1-understanding` 仅 DashScope 原生协议，需 Adapter。本地跑 Qwen2-Audio 可行但不建议（占 8GB 显存且能力弱于云端 omni 系）。
- **8GB 显存共存：不做常驻共存，做按模态交替加载**。ACE-Step（官方峰值 8GB）与本地生图（ComfyUI/SDXL 类）互斥；TTS（2–4GB）体积小可与轻量任务并存但同样建议纳入统一调度。具体策略见 §5。

---

## 1. 背景与约束

toresa 的「AI 改造」链路（ADR-0003）：**源素材 → 云端 audio caption → caption 驱动本地生成模型批量产出 4~8 个变体**。本次为音频素材（音乐/音效 + 语音）补齐本地生成侧：

- 目标机器：Windows，32GB RAM / 8GB VRAM（NVIDIA），GPU 推理必须原生 Windows 运行（不能依赖 Linux 容器）。
- 与 toresa 同机部署，toresa 经 Provider Profile（OpenAI 兼容协议或自定义 Adapter，ADR-0002）HTTP 调用。
- 本地同时规划了生图模型（同 8GB 显存），需评估共存/交替策略。
- 两条线都要：音乐/音效生成（audio-to-audio 变换强优先）+ 语音克隆 TTS。

## 2. 音乐/音效生成候选

### 2.1 逐候选要点

**ACE-Step v1（3.5B）** — 音乐生成基座（扩散 + DCAE + 线性 transformer），官方定位「19 种语言、支持歌词的结构化生成」。
- 显存：**官方 README 明确「Reduced Max VRAM to 8GB」**（2025-05-10 优化），推荐启动参数 `--cpu_offload true --overlapped_decode true`。
- audio-to-audio：**强**。Gradio demo 自 2025-05-09 支持 Audio2Audio；Edit Tab 提供 remix（改旋律）、retake（变体）、repainting（局部重绘）、extend（首尾扩展）、lyric editing（保留旋律改歌词）。这正是「源音频驱动变体」最需要的能力组合。
- text-to-audio：核心功能（标签/描述 + 结构标记歌词）。
- Windows：官方支持，NVIDIA 需 cu126 PyTorch + `pip install triton-windows`。
- 服务化：Gradio GUI（默认 7865 端口，可 `gradio_client` 调用）+ 可 pip 装为 Python 库（自包 FastAPI）。
- License：**Apache-2.0**（代码+模型）。

**Stable Audio Open 1.0（1B）/ Stable Audio Open Small（0.5B）** — 音效与声音设计导向（模型卡自述 "better at generating sound effects and field recordings than music"）。
- 显存：模型卡未给数字；1B fp16 权重约 2GB，社区实测整管线约 3–5GB（**社区实测，未官方确认**）。
- audio-to-audio：**模型卡未提及**，仅标注 text-to-audio 任务；stable-audio-tools 框架支持音频条件/重绘，但非该模型官方主打 → 评级弱。Small 版最长 11s，Open 1.0 最长 47s，44.1kHz 立体声。
- Windows/服务化：stable-audio-tools（pip）或 diffusers `StableAudioPipeline`（fp16，一行加载）；无现成 HTTP 服务，需自包 FastAPI。
- License：**Stability AI Community License**——官方 FAQ 明确「年收入 <1M USD 的个人/企业免费商用」，禁用于训练竞争性基础模型（gated model，需 HF 同意条款）。

**MusicGen（facebook/musicgen-small 300M / medium 1.5B / melody）**
- melody 变体是候选中**语义上最贴「源音频驱动」**的：官方 README「textual and melodic conditioning」，用 HT-Demucs 分离源音频提取旋律 chroma 作为条件；transformers 有独立 `MusicgenMelodyForConditionalGeneration`。
- 显存：官方未列。按权重估算 fp16：small ~0.6GB、medium/melody ~3GB；整管线含 T5 与解码器，small 约 2–4GB、medium/melody 约 5–8GB（**社区实测区间，未官方确认**；8GB 上限需 fp16 + 短时长）。
- audio-to-audio：melody 条件生成为「旋律驱动」而非整段音频变换，风格/编曲不保留 → 评级**中**。
- Windows：**audiocraft 官方未提 Windows**（依赖 xformers，社区报告安装困难）；走 transformers `pipeline("text-to-audio", ...)` 则纯 pip 可用（**社区经验**）。
- License：代码 MIT，**权重 CC-BY-NC 4.0（非商用）**。
- 局限：不生成真实人声；主要面向音乐（音效覆盖弱）。

**AudioLDM2（cvssp，1.1B）**
- 能力：T2A（含音乐）、TTS、超分辨修补（sr_inpainting 可传入原音频做「引导性生成」）——**无真正的 audio-to-audio 变换**，评级弱。
- 16kHz 输出、diffusers `AudioLDM2Pipeline` fp16 可跑 8GB 内（社区，未官方确认）；Apple MPS 需 ~20GB **内存**的提示侧面说明非优化路径。
- 维护状态差：Change Log 止于 2023-08，TODO 未清（>10s 音频、训练代码）。
- License：**CC-BY-NC-SA 4.0**（HF 模型卡标注）。
- 结论：能力与维护均被 ACE-Step / Stable Audio Open 压制，**不推荐**。

**AudioX（HKUSTAudio）**
- 「Anything-to-Audio」：T2A / T2M / 视频→音频等（任务表无纯 audio-to-audio，推理代码有 `audio_prompt` 入参但未列为正式任务）→ a2a 评级弱~中。
- License：**CC-BY-NC，模型加水印**，官方原文 "strictly for non-commercial use only"。
- Windows 未提、依赖 ffmpeg/libsndfile + synchformer 权重，工程链路偏重。**不推荐**。

### 2.2 音乐/音效对比表

| 模型 | 类型 | 8GB VRAM 可行性（依据） | audio-to-audio 评级 | text-to-audio | Windows 原生安装 | 服务化 API 形态 | License（商用注意） |
|---|---|---|---|---|---|---|---|
| **ACE-Step v1-3.5B** | 音乐/歌曲全曲生成 | **可行**：官方 Max VRAM 8GB（官方 README，2025-05 优化，`--cpu_offload`） | **强**（官方 remix/retake/repaint/extend/lyric-edit + Audio2Audio demo） | ✅（歌词+描述，19 语言） | 中（官方支持；需 cu126 PyTorch + triton-windows） | Gradio（7865 端口，gradio_client）或 pip 作库自包 FastAPI | **Apache-2.0** ✅ |
| Stable Audio Open 1.0 | 音效/声音设计 | 可行：1B fp16，约 3–5GB（社区实测，未官方确认） | 弱（模型卡未列，仅 T2A） | ✅（最长 47s，44.1k 立体声；不擅真实人声） | 中（stable-audio-tools 或 diffusers，纯 pip） | 无现成服务，diffusers 自包 FastAPI | Stability Community License（**年收入<1M USD 免费商用**，禁训竞争基模） |
| Stable Audio Open Small | 音效（低配） | 可行：0.5B，更小（社区） | 弱（仅 T2A） | ✅（最长 11s） | 中（同上） | 同上 | 同上 |
| MusicGen medium/melody | 音乐 | 勉强：fp16 约 5–8GB（社区区间，官方未列） | 中（melody 仅旋律驱动，不改风格/编曲） | ✅（约 30s 级，无真实人声） | 中偏难（audiocraft 坑多；transformers 路线纯 pip） | transformers/audiocraft 自包 | 代码 MIT；**权重 CC-BY-NC（非商用）** ⚠️ |
| AudioLDM2 | 音效+音乐 | 可行：1.1B fp16 约 4–6GB（社区） | 弱（仅 sr_inpainting 引导） | ✅（16kHz，质量已过时） | 中（pip，espeak 需另装） | Gradio app / diffusers | **CC-BY-NC-SA** ⚠️，维护停滞（2023-08） |
| AudioX | anything-to-audio | 未确认（官方无数字，社区估 6–10GB） | 弱~中（代码有 audio_prompt，任务表未列） | ✅ | 难（无 Windows 说明，依赖重） | Gradio | **CC-BY-NC + 模型加水印** ⚠️ |

## 3. 语音克隆 TTS 候选

### 3.1 逐候选要点

**GPT-SoVITS（v2 / v4 / v2Pro / v5）**
- 克隆：**5 秒参考音频零样本**（官方原文 "Input a 5-second vocal sample and experience instant text-to-speech conversion"）；1 分钟数据微调可提升相似度；v5 显著提升零样本音色相似度。
- 显存：官方未列数字；社区实测推理约 2–4GB（fp16，**社区区间**），消费级显卡即可（官方 RTF 基准用 4060Ti）。
- Windows：**官方一键整合包（7z，双击 go-webui.bat）+ `install.ps1` 安装脚本（--device CU126/CU128）**，全部候选中 Windows 体验最好。
- 服务化：Gradio WebUI + 仓库自带 `api.py` / `api_v2.py`（**api_v2 支持 HTTP + 流式**，可直接做 Provider Adapter 的目标）。
- License：**MIT**。
- 语言：中/英/日/韩/粤。

**F5-TTS（Emilia-ZH-EN base）**
- 克隆：参考音频 + ref_text（可空但转写会额外占显存）的零样本克隆，流匹配架构。
- 显存：官方未列；模型约 336M 级，社区实测 2–4GB（**社区区间**）。
- 安装：**`pip install f5-tts`**（PyPI 直装，Windows 纯 Python 可行），Gradio UI `f5-tts_infer-gradio`。
- License：代码 MIT；**权重 CC-BY-NC（因 Emilia 训练数据，官方原文明确）** ⚠️。
- 语言：中英为主。

**CosyVoice 2 / Fun-CosyVoice 3（0.5B）**
- 克隆："multi-lingual/cross-lingual zero-shot voice cloning"（官方）；Fun-CosyVoice3-0.5B（2025-12）评测优于 CosyVoice2 与 F5-TTS（test-zh CER 0.81%）。
- 显存：官方未列；0.5B LLM+flow+vocoder，社区估 4–6GB（**社区区间**）。
- Windows：**Linux-first**——sox 修复只给 Ubuntu/CentOS，ttsfrd 增强包只有 linux_x86_64 wheel，README 部署示例全为 Docker/Linux。Windows 原生安装为**难**。
- 服务化：Gradio webui、runtime/python 的 gRPC/FastAPI Docker 部署、vLLM。
- License：代码 Apache-2.0；模型权重以 ModelScope iic 页标注为准（本调研未能二次核验，HF 镜像 gated 401）。

**XTTS-v2（Coqui）**
- 克隆：**6 秒参考音频**，17 语言，跨语言克隆（官方 model card）。
- 显存：未列；社区约 3–4GB（**社区区间**）。
- 安装：coqui-tts Python 包（注意 PyPI 原 coqui 包停更，社区多推荐维护中的 fork）。
- License：**Coqui Public Model License（CPML），非标准开源、商用受限**；Coqui 公司已关停，维护靠社区。⚠️

**IndexTTS（1.5 / 2 / 2.5，bilibili）**
- 克隆："zero-shot ... clones a voice from a single reference audio clip"（官方）；IndexTTS-2 主打音色-情感解耦（emo_audio/emo_vector/emo_text），2.5（2026-08）支持中英日西阿 + 语速控制。
- 显存：官方未列数字，仅说 FP16/BF16 降显存、DeepSpeed 可选；社区估 6–8GB 级（**社区区间，未官方确认**，比 GPT-SoVITS 重）。
- 安装：`uv sync`，Windows 可行但 DeepSpeed 在 Windows "may be difficult to install"（官方原文，可跳过）。
- 服务化：Gradio WebUI（7860）+ Python API + vLLM 生产方案。
- License：**bilibili 模型使用协议（自定义），商用需联系官方** ⚠️。

**Fish Speech / OpenAudio（S2-Pro、Drama 3）**
- 克隆："Rapid voice cloning: 10–30 seconds of reference audio"（官方）；S2-Pro 约 100 语言。
- 显存：官方仅说 "small enough to deploy on a consumer GPU"（无数字）；推荐 vLLM-Omni/SGLang-Omni 服务化，Docker 为主 → Windows 原生为**难**。
- License：**Fish Audio Community License**（官方警告对违反许可追责，商用条款需读原文，倾向受限）⚠️。

### 3.2 TTS 对比表

| 模型 | 8GB VRAM 可行性（依据） | 零样本克隆能力评级 | Windows 原生安装 | 服务化 API 形态 | License（商用注意） |
|---|---|---|---|---|---|
| **GPT-SoVITS v2Pro/v5** | 可行：约 2–4GB（社区实测区间，官方未列） | **强**（官方 5s 零样本 + 1min 微调；v5 零样本相似度显著提升） | **易**（官方一键整合包 + install.ps1） | Gradio + 自带 `api_v2` HTTP（流式）✅ | **MIT** ✅ |
| F5-TTS | 可行：约 2–4GB（社区区间，官方未列） | 强（ref_audio+ref_text 流匹配克隆） | 易~中（`pip install f5-tts`） | Gradio（gradio_client） | 代码 MIT；**权重 CC-BY-NC** ⚠️ |
| CosyVoice2/3-0.5B | 可行：约 4–6GB（社区区间，官方未列） | 强（跨语言零样本；3.0 CER 优于 F5） | **难**（Linux-first，ttsfrd 仅 linux wheel） | Gradio / gRPC / FastAPI（Docker）/ vLLM | 代码 Apache-2.0；权重以 ModelScope 为准（未核验） |
| XTTS-v2 | 可行：约 3–4GB（社区区间） | 中~强（官方 6s，17 语言） | 中（coqui-tts pip；原包停更靠社区 fork） | TTS Python API 自包服务 | **CPML 非标准许可，商用受限**；公司已关停 ⚠️ |
| IndexTTS-2/2.5 | 勉强~可行：估 6–8GB（社区区间，未官方确认） | 强（单参考音频零样本 + 情感解耦） | 中（uv sync；DeepSpeed 难装可跳过） | Gradio（7860）+ Python API + vLLM | **bilibili 自定义协议，商用需联系** ⚠️ |
| Fish Speech/OpenAudio | 可行：官方仅说消费级 GPU（无数字） | 强（10–30s 克隆） | 难（Docker-first，推荐 vLLM） | 内置 HTTP API server | Fish Audio Community License（商用需核原文）⚠️ |

## 4. 音频 caption：DashScope OpenAI 兼容可得性

**结论：可得，OpenAI 兼容端点直连即可，但模型名已换代。**

- **模型现状**（2026-12 核验，百炼模型列表页）：票面提到的 `qwen2-audio-instruct`、`qwen-omni-turbo`、`qwen3-omni-flash` 均已不在当前模型列表中。现行可选：
  - `qwen3.8-omni-flash` —— 全模态理解（"For audio-video analysis and text generation"），音频输入 → 文本输出，**官方标注可经 Chat Completions / Responses 调用**，上下文 1M tokens，音频输入覆盖 113 种语言/方言。**caption 首选**。
  - `qwen-audio-3.1-understanding` —— 专精音频理解（ASR/说话人分离/翻译/**音乐理解**/**环境音理解**），但官方文档只给 DashScope 原生 `multimodal-generation` HTTP 协议（未展示 OpenAI 兼容示例）——若需要「音乐段落/情绪变化」「按时间轴列声音事件」这类音乐/音效 caption，它更对口，但需走 ADR-0002 的 Adapter。
  - `qwen3.5-omni-plus/flash` —— 支持音频**输出**（含声音克隆）但对音频输出**仅流式**；做 caption 用不上其语音输出，不选。
- **OpenAI 兼容调用方式**（官方 Qwen-Omni 文档）：
  - base_url：`https://{WorkspaceId}.ap-southeast-1.maas.aliyuncs.com/compatible-mode/v1`（北京区对应域名，与现有 caption profile 同构，换 base_url+model 即可，符合 ADR-0002 的「换 base_url/key/model 即切换」）。
  - 消息格式：`{"type": "input_audio", "input_audio": {"data": "<URL 或 data URI>", "format": "wav"}}`；本地文件 base64 写法 `data:;base64,{b64}`。
  - **限制：base64 编码后字符串 < 10MB**（音频走 URL 则 qwen3.8-omni-flash 上限 2GB）；需 OpenAI Python SDK ≥1.52.0 / Node ≥4.68.0。toresa 后端是 Go，直连 HTTP JSON 即可，无 SDK 版本问题。
  - 纯文本输出可用 `stream=False`；音频输入+文本输出是否强制流式，文档以 qwen3.5/3.0 的音频**输出**场景强调 `stream=True`，qwen3.8-omni-flash 的结构化输出示例为非流式——实施票落地时按实测确认。
  - 计费：音频输入 tokens 单列（`prompt_tokens_details.audio_tokens`）；3.8 系默认开思考，思考部分计入 reasoning_tokens 计费——caption 场景建议关闭思考或预算时计入。
- **替代（一句带过）**：本地跑 Qwen2-Audio（HuggingFace 开源版）技术上可行（约 8GB 级显存，社区区间），但占满整块卡、音乐/环境音理解能力弱于云端 omni 新代系，与「caption 上云、生成在本地」的分工矛盾，不建议。
- **toresa 落地**：caption profile 新增一条 → base_url 兼容模式 + `qwen3.8-omni-flash`；若后续需要时间轴级音乐/音效 caption，再加 `dashscope-audio` Adapter 接 `qwen-audio-3.1-understanding` 原生协议（与 ADR-0007 的 `dashscope-image` Adapter 同套路）。
- 注意：DashScope 原生音频接口目前 **仅单轮、单文件/请求**，音频 ≤10 分钟 / 2GB，格式支持 aac/flac/m4a/mp3/ogg/opus/wav 等（官方 audio-understanding 页）。

## 5. 与生图模型的 8GB 显存共存策略

8GB 无法让「音乐生成（ACE-Step 峰值 8GB）+ 生图（SDXL 类常驻 6–8GB）」同时驻留，**建议按模态交替加载，不做双常驻**：

1. **任务级串行调度（推荐）**：toresa 任务调度层把「本地音频生成」与「本地生图」视为同一 GPU 资源池的互斥任务，按队列串行。两个服务各占独立进程/端口，空闲时释放显存（`torch.cuda.empty_cache()` + 模型卸载；ACE-Step 自带 `--cpu_offload true`；Windows 上进程退出是唯一可靠的显存归还方式，必要时空闲超时后杀进程、下次调用冷启动）。
2. **常驻矮子 + 换班巨人**：TTS（GPT-SoVITS 约 2–4GB）可作为唯一常驻服务，与轻量生图（SD1.5/SDXL-Turbo fp16 约 3–5GB）共存尚可；ACE-Step 生图二选一换班。若生图仍走百炼 z-image-turbo（ADR-0007，云端），本地显存压力更小，本地生图上线前 ACE-Step 可常驻。
3. **不建议**：offload 到系统内存跑音频扩散模型（RAM 32GB 够但速度不可用）；也不建议在 8GB 上并行双模型（OOM 风险高，Windows 无像 Linux 的 per-process OOM killer，常驻进程会拖死整机）。
4. 云端 audio caption 不占本地显存；音频转码（ffmpeg）走 CPU。

## 6. 推荐组合

| 角色 | 主选 | 备选 | 理由 |
|---|---|---|---|
| 音乐/音效生成 | **ACE-Step v1-3.5B**（Gradio 服务化，`--cpu_offload --torch_compile --overlapped_decode`） | Stable Audio Open 1.0（音效/短音效补位，diffusers 自包 FastAPI）；MusicGen melody（若接受 CC-BY-NC 且只做旋律驱动变体） | 唯一官方 8GB 达标 + a2a 变体能力最全（remix/retake/repaint）+ Apache-2.0 + 官方 Windows 支持 |
| TTS 语音克隆 | **GPT-SoVITS v2Pro/v5**（`api_v2` HTTP 服务） | F5-TTS（pip 最简，注意权重 CC-BY-NC）；CosyVoice（质量好但 Windows 难） | MIT + Windows 一键包 + 2–4GB + 自带 HTTP 流式 API，四项全优 |
| 音频 caption | **百炼 `qwen3.8-omni-flash`**（OpenAI 兼容模式，`input_audio` base64 <10MB） | `qwen-audio-3.1-understanding`（需 dashscope-audio Adapter，换时间轴级音乐/环境音 caption）；本地 Qwen2-Audio（不建议） | OpenAI 兼容直连零代码；旧模型名已下架换代 |
| 显存共存 | 交替加载 + 任务级互斥（§5 方案 1） | TTS 常驻 + 重模型换班（方案 2） | 8GB 物理上限决定不做双常驻 |

**实施提醒**：

- Provider Profile 形态：ACE-Step / GPT-SoVITS / F5-TTS 均无 OpenAI 兼容端点，各写一个 Adapter（Gradio client 或直连 api_v2 JSON），同读一套 Profile——与 ADR-0002 预期一致。
- 商用红线（toresa 若涉对外产品化）：MusicGen/F5-TTS/AudioLDM2/AudioX 权重均 CC-BY-NC 系；IndexTTS、Fish Speech 为自定义协议；只有 **ACE-Step（Apache-2.0）与 GPT-SoVITS（MIT）无商用负担**，正好也是两个主选。
- 待实测项（本调研未覆盖）：ACE-Step 在 8GB 卡上的实际生成时长（官方基准仅列 4090/3090/A100/M2 Max）；GPT-SoVITS/ACE-Step 与本地生图同机的冷启动开销；qwen3.8-omni-flash 音频输入是否强制 `stream=True`。

## 参考来源

- ACE-Step GitHub（官方 8GB、Apache-2.0、a2a）：https://github.com/ace-step/ACE-Step
- Stable Audio Open 1.0 model card（1B、47s、Community License）：https://huggingface.co/stabilityai/stable-audio-open-1.0
- Stable Audio Open Small model card（0.5B、11s）：https://huggingface.co/stabilityai/stable-audio-open-small
- Stability AI Community License FAQ（<1M USD 免费商用）：https://stability.ai/license
- AudioCraft / MusicGen GitHub（melody 条件、CC-BY-NC）：https://github.com/facebookresearch/audiocraft
- MusicGen medium model card（1.5B）：https://huggingface.co/facebook/musicgen-medium
- transformers MusicGen Melody 文档（音频提示条件）：https://huggingface.co/docs/transformers/en/model_doc/musicgen_melody
- AudioLDM2 GitHub（能力、20GB 内存提示、维护停滞）：https://github.com/haoheliu/AudioLDM2 ；模型卡（CC-BY-NC-SA、1.1B）：https://huggingface.co/cvssp/audioldm2
- AudioX GitHub（CC-BY-NC + 水印）：https://github.com/ZeyueT/AudioX
- GPT-SoVITS GitHub（5s 零样本、MIT、Windows 一键包、api_v2）：https://github.com/RVC-Boss/GPT-SoVITS
- F5-TTS GitHub（pip、ref_audio、CC-BY-NC 权重）：https://github.com/SWivid/F5-TTS ；model card：https://huggingface.co/SWivid/F5-TTS
- CosyVoice GitHub（克隆能力、Linux-first、版本演进）：https://github.com/FunAudioLLM/CosyVoice
- XTTS-v2 model card（6s、17 语言、CPML）：https://huggingface.co/coqui/XTTS-v2
- IndexTTS GitHub（零样本、bilibili 协议、DeepSpeed 说明）：https://github.com/index-tts/index-tts
- Fish Speech GitHub（10–30s 克隆、Community License）：https://github.com/fishaudio/fish-speech
- 百炼模型列表（现行 omni/audio 模型）：https://www.alibabacloud.com/help/en/model-studio/models
- 百炼 Qwen-Omni 文档（OpenAI 兼容、input_audio、10MB 限制、流式）：https://www.alibabacloud.com/help/en/model-studio/qwen-omni
- 百炼音频理解文档（qwen-audio-3.1-understanding 原生协议、10min/2GB、格式）：https://www.alibabacloud.com/help/en/model-studio/audio-understanding
