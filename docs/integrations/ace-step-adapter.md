# ACE-Step 本地文生音频 Adapter（`ace-step`）

> 关联：地图 [#58](https://github.com/jzechen/toresa/issues/58) 票 [#81](https://github.com/jzechen/toresa/issues/81)；选型依据 [#60](https://github.com/jzechen/toresa/issues/60)（研究文档 `research/local-audio-gen` 分支 `docs/research/2026-12-14-local-audio-gen-model-selection.md`，ACE-Step v1-3.5B，Apache-2.0）。部署拓扑（Windows 同机：ACE-Step 官方 Gradio 跑 GPU 只听 127.0.0.1:7865，`--cpu_offload true --overlapped_decode true`，manager 走 Podman 容器经 `host.containers.internal` 访问宿主机，与 ComfyUI 显存互斥换班）由设计票 [#62](https://github.com/jzechen/toresa/issues/62) 定稿。协议依据 ADR-0002（非标协议走 Adapter）。

## 接入形态

ACE-Step 没有 OpenAI 兼容端点，官方服务形态是 Gradio（`acestep --port 7865`）。Adapter 走其 Gradio simple API 异步队列协议：

1. `POST {baseURL}/gradio_api/call/__call__`，请求体 `{"data": [<24 个组件入参>]}`，响应返回 `{"event_id"}`；非 2xx 即失败（连接拒绝/服务未拉起即时失败语义，#62）；
2. `GET {baseURL}/gradio_api/call/__call__/{event_id}` 为 SSE 事件流，等 `event: complete`（`data` 为输出数组）或 `event: error`（任务执行失败）；整体等待上限 10 分钟（远大于 8GB cpu_offload 单曲生成耗时，覆盖 Gradio 内部队列）；
3. 输出数组首项是产物音频的 FileData（含 `url`/`path`），GET 该 url（缺失时按 `{baseURL}/gradio_api/file=<path>`）下载音频字节，读取上限 64MB。

端点名 `__call__` 的来历：官方 text2music 提交按钮绑定 `ACEStepPipeline.__call__`（`acestep/ui/components.py` 的 `text2music_bnt.click`），未显式指定 `api_name` 时 Gradio 以函数名 `__call__` 派生端点名（下划线保留）。Gradio 5.x 起 API 路由统一挂 `/gradio_api` 前缀。升级 Gradio 后若派生规则变化，以 `GET /gradio_api/config` 的 `named_endpoints` 键为准核对。

## data 数组（24 个组件入参）

顺序即官方 `text2music_bnt.click` 的 inputs 列表；Adapter 固定注入官方默认采样参数，任务间只有 4 个槽位变化：

| 下标 | 参数 | 注入值 |
|---|---|---|
| 0 | format | 请求容器格式（缺省 `wav`） |
| 1 | audio_duration | 请求时长；≤0 下发 -1（官方随机 30~240s） |
| 2 | prompt | Caption 驱动的生成提示词（ADR-0003） |
| 3 | lyrics | 恒空串（器乐/音效，无歌词条件；t2a 再生成不产歌词） |
| 9 | manual_seeds | 请求 seed（整型，变体可复现，ADR-0003） |
| 19~21 | audio2audio 组 | 恒关（a2a 变换归 #82，本 Adapter 只做 t2a） |
| 其余 | infer_step/guidance_scale/scheduler 等 | 官方默认（60 / 15.0 / euler / apg / …） |

## Provider Profile 配置

```yaml
generation:
  profiles:
    - name: "ace-step-local"
      type: "generate"
      baseURL: "http://host.containers.internal:7865"   # manager 跑容器时；宿主机直跑用 127.0.0.1:7865
      model: "ACE-Step-v1-3.5B"                          # 仅入库存档（Asset.model）
      adapter: "ace-step"
```

音频任务（`mediaType=audio` + `mode=regeneration`）的 caption 腿另配 `audio-caption` 型 profile（云端 omni，#80）；配生图型 generate profile 触发即拒（400）。`mediaType=audio` + `mode=transform`（a2a 变换）属 #82 范围，触发即拒「未支持」，不静默降级走 t2a。

## 编排语义（与图像链路同构）

- 变体音频落 MinIO，key `assets/{source_id}/v{n}.{format}`（与任务无关，重试覆盖同一对象，ADR-0004），变体记录按 `(source_id, variant_no)` 幂等 upsert；
- 音频变体不走图像初筛（美学评分/感知指纹只对图像有意义；音频初筛三件套见 #61 第 8 条，独立范围），直接进入待审；
- 终审队列已贯通 `mediaType`，`/material/assets/{assetID}/file` 对 wav/mp3/ogg/flac 返回 `audio/*`，界面可试听。

## GPU 互斥与失败语义（#62）

- 本地 Adapter（`comfyui` / `ace-step` / `gpt-sovits`，见 `generation.IsLocalAdapter`）的改造任务由 manager 强制任务级串行：触发时信号量被占用即拒绝（HTTP 409 `Conflict`），任务终态释放。
- 失败语义：ACE-Step 连接拒绝/提交失败即时失败，单条源素材置 `refine_error` 停留「改造中」（可重试），任务置 failed；恢复 = 拉起服务 → 对同批 sourceIDs 重新触发（变体 upsert + 待审残留清理保证幂等）。

## 实测待办（落地时回填）

- 单曲耗时 @8GB（cpu_offload，60 步，预期分钟级）实测，回填等待上限评估；
- ACE-Step 1.5（MIT，官方标 <4GB）升级评估（#67）：实测其 Cover/Repaint 能否覆盖 v1 的 Audio2Audio 语义——影响 #82 的 a2a Adapter 选型；
- caption 驱动的提示词对 ACE-Step tags 语义的适配（官方样例是逗号分隔 tags，omni 产出的是自然语言描述）留真模型联调时观察。
