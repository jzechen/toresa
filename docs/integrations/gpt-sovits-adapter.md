# GPT-SoVITS 本地语音克隆 Adapter（`gpt-sovits`）

> 关联：地图 [#58](https://github.com/jzechen/toresa/issues/58) 票 [#83](https://github.com/jzechen/toresa/issues/83)；选型依据 [#60](https://github.com/jzechen/toresa/issues/60)（研究文档 `research/local-audio-gen` 分支 `docs/research/2026-12-14-local-audio-gen-model-selection.md`，GPT-SoVITS v2Pro/v5，MIT）。部署拓扑（Windows 同机：GPT-SoVITS 一键包 api_v2 跑 GPU 只听 127.0.0.1:9880，**唯一常驻本地推理服务**，2–4GB 显存；manager 走 Podman 容器经 `host.containers.internal` 访问宿主机）由设计票 [#62](https://github.com/jzechen/toresa/issues/62) 定稿。协议依据 ADR-0002（非标协议走 Adapter）。

## 接入形态

GPT-SoVITS 官方服务形态是 api_v2 FastAPI（`python api_v2.py -a 127.0.0.1 -p 9880`），`/tts` 同时提供 GET（query 参数）与 POST（JSON 体）两种调用形态，Adapter 走 POST：

```
POST {baseURL}/tts
{"text": <转写文本>, "text_lang": "auto",
 "ref_audio_path": <服务端参考音频路径>, "prompt_text": <转写文本>,
 "prompt_lang": "auto", "media_type": "wav", "seed": <seed>,
 "streaming_mode": false}
```

- 成功：直接返回音频字节流（HTTP 200，`Content-Type: audio/{media_type}`），非流式一次拿全（单请求 5 分钟超时兜底，#62）；
- 失败：HTTP 400 + JSON `{"message": ..., "Exception": ...}`，Adapter 把两段带回错误信息；
- `media_type` 合法集：`wav` / `raw` / `ogg` / `aac`（`raw` 为无容器 PCM，Adapter 不下发；请求 Format 支持 wav/ogg/aac，缺省 wav）；
- 其余采样参数（top_k/top_p/temperature/text_split_method 等）用服务端默认；
- 调用形状按 api_v2.py 源码（RVC-Boss/GPT-SoVITS main 分支）推导，**真机联调待回填**（见文末实测待办）。

## 语音克隆编排（#61 第 3/4 条）

TTS 任务 = `mediaType=audio` + `mode=regeneration` + generate profile `adapter: gpt-sovits`（不新增 ProviderType：与 ACE-Step 同属 generate 型 + adapter 细分，任务模型/状态机/变体 upsert 与图像完全同构）：

1. **上传语音源素材**（自有素材，#79：来源=上传人、许可证=`own`、音频落 MinIO）；
2. **转写**：caption 腿复用 `audio-caption` 型 profile（云端 omni ASR，#80），prompt 换逐字转写指令（同 profile 类型不同 prompt，#61 第 4 条）；转写文本存源素材 Caption，业务端 `GET /material/sources/{id}` 可见（验收二）；
3. **克隆**：同源语音 × 同转写文本 × VariantCount 次克隆推理——`text` 与 `prompt_text` 都下发转写文本（`prompt_text` 是参考音频的准确转写，克隆音色的条件输入；`text` 是合成内容，转写文本即克隆输出内容与查重参照）；每变体独立 seed 随请求下发（可复现，ADR-0003）；不为 TTS 单开校验，变体走同一任务/素材库模型落库。

## 参考音频目录映射（profile 专有字段）

api_v2 的 `ref_audio_path` **只接受 GPT-SoVITS 服务端可读的本地文件路径**（官方无音频上传端点，`/set_refer_audio` 同样按路径加载），而源音频在 MinIO（manager 侧）。为此 profile 提供两个字段构成共享目录映射：

| 字段 | 含义 |
|---|---|
| `refAudioDir` | manager 容器内可写目录，TTS 任务把源音频字节导出到此（文件名 `{source_id}.{ext}`，确定性，重试覆盖同一文件） |
| `refAudioRemote` | 同一宿主目录在 GPT-SoVITS 服务端可见的路径前缀（Windows 一键包通常 `D:/...`），`ref_audio_path` = 前缀 + `/` + 文件名 |

部署前提：把宿主上同一目录 bind mount 进 manager 容器（Podman `-v D:/toresa/ref-audio:/ref-audio`）。两字段任一缺失，任务触发即拒（400，与 comfyui workflow 缺失同语义）。

## Provider Profile 配置

```yaml
generation:
  profiles:
    - name: "gpt-sovits-local"
      type: "generate"
      baseURL: "http://host.containers.internal:9880"   # manager 跑容器时；宿主机直跑用 127.0.0.1:9880
      model: "GPT-SoVITS-v2Pro"                          # 仅入库存档（Asset.model）
      adapter: "gpt-sovits"
      refAudioDir: "/ref-audio"                          # manager 容器内导出目录
      refAudioRemote: "D:/toresa/ref-audio"              # GPT-SoVITS 侧路径前缀
```

caption 腿另配 `audio-caption` 型 profile（云端 omni，#80）；配生图型 generate profile 触发即拒（400）。

## 编排语义（与图像/t2a 链路同构）

- 变体音频落 MinIO，key `assets/{source_id}/v{n}.{format}`（重试覆盖同一对象，ADR-0004），变体记录按 `(source_id, variant_no)` 幂等 upsert；`text_lang`/`prompt_lang` 下发 `auto`（服务端自动判别语种）；
- 音频变体不走图像初筛（同 ACE-Step，#81），直接进入待审；终审 file 端点对 wav 返回 `audio/wav` 可试听；
- 转写文本落源素材 Caption；变体记录 `prompt` = 转写文本（可追溯）。

## GPU 互斥与失败语义（#62）

- `gpt-sovits` 属本地 Adapter（`generation.IsLocalAdapter`）：触发时本地 GPU 信号量被占用即拒绝（HTTP 409 `Conflict`），任务终态释放；
- 失败语义：api_v2 连接拒绝/非 2xx 即时失败（不空等超时），单条源素材置 `refine_error` 停留「改造中」（可重试），任务置 failed；恢复 = 拉起服务 → 对同批 sourceIDs 重新触发（参考音频导出按 source_id 覆写 + 变体 upsert + 待审残留清理保证幂等）。

## 实测待办（真机联调时回填）

- api_v2 调用形状按官方源码（api_v2.py main）推导，未真机验证：一键包自带版本若字段行为不同（如 `seed` 对 v2Pro 的实际复现粒度、`text_lang: auto` 的判别边界），以 `/tts` 实测为准；
- 参考音频最佳实践是 3~10s 干净片段，v1 直接整段源音频作参考；超长源音频（转写文本长）的合成耗时与克隆质量留实测评估，必要时加「参考片段截取」；
- `prompt_text` 与 `text` 同文的克隆效果（同句复刻 vs 泛化）留人工抽听（验收三），视结果决定是否把两段文本解耦；
- 转写腿沿用 omni 兼容模式非流式假设（#80 遗留），>10MB 音频源超 provider 限制的转码方案同 #80。
