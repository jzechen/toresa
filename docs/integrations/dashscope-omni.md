# DashScope compatible-mode（云端 omni）

> 关联：地图 [#58](https://github.com/jzechen/toresa/issues/58)、音频 caption 票 [#80](https://github.com/jzechen/toresa/issues/80)、音频初筛票 [#84](https://github.com/jzechen/toresa/issues/84)、真机联调票 [#66](https://github.com/jzechen/toresa/issues/66)。

音频型多模态请求（audio caption、音频初筛评分）走 OpenAI 兼容 Chat Completions，`audio-caption` / score 类 profile 指向 DashScope compatible-mode（如 `qwen3.8-omni-flash`）。音频内容块当前按 OpenAI 规范形态下发：

```json
{
  "type": "input_audio",
  "input_audio": {
    "data": "<裸 base64，无 data: 前缀>",
    "format": "wav"
  }
}
```

载荷上限：base64 编码串 < 10MB（本地文件形态），原始字节约 7.5MiB（`generation.MaxCaptionAudioRaw`）。初筛规则层（#84）与上传链路（#79 的 warning 提示）均按此守卫。

## 待核对（真机联调 #66）

- **input_audio 接受形态**：以上为 OpenAI 规范的裸 base64 + 独立 `format` 字段；DashScope compatible-mode 的实际接受形态（是否要求 data URI 前缀、`format` 取值枚举、模型名与路由）须在真机联调时核对，不匹配时按实测调整 `generation.audioContentBlock`。
- **评分回复解析**：`parseScore` 对"6.5""评分：6.5 分"等形态宽容，核对 omni 实际回复是否总能提出数字。
