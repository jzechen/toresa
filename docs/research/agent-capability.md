# 阿里云 DashScope（百炼）Qwen 系列 Tool Calling / Agent 能力调研

- 调研日期：2026-12-11
- 时效提醒：模型列表、功能支持矩阵与价格均随时间频繁变动，**一切以官方文档为准**（[模型列表](https://help.aliyun.com/zh/model-studio/text-generation-model)、[计费文档](https://help.aliyun.com/zh/model-studio/billing-for-model-studio)）。本文价格均为 2026-12-11 查询值。
- 调研范围：只回答事实问题，不做 toresa 实施设计。toresa 场景：Go/gin 后端，agent 调用 4 个 REST 工具（创建采集任务、触发改造、查 assets、查素材详情/变体），已用 qwen-vl-max 做 caption/评分。

---

## 结论速览

**模型选型**
1. 首选 agent 主模型是 **qwen-plus 或 qwen-flash**（均 1M 上下文、支持 FC/思考模式/结构化输出，价格远低于 max）；qwen-max 当前仅 32k 上下文且不支持思考模式，qwen4-max 能力最强但输入 10 元/百万 token，agent 多轮场景偏贵。
2. 注意阿里云已推进到 qwen3.7/3.8/qwen4 代际，文档推荐"效果优先 qwen4-max、均衡 qwen3.7-plus、成本优先 qwen3.8-flash"；qwen-turbo 已从当前模型列表中消失（历史模型需去模型广场查）。
3. **qwen-vl 系列（qwen-vl-max/plus）是否支持 tools 在官方文档中未确认**；视觉理解页推荐的视觉模型（qwen4-max、qwen3-vl-plus）所在代际支持 FC，建议 caption/评分与 agent 主控分开选模型。

**协议要点**
1. OpenAI 兼容端点为 `https://dashscope.aliyuncs.com/compatible-mode/v1`（旧域名仍可用，新域名迁移为按业务空间的 `https://{WorkspaceId}.cn-beijing.maas.aliyuncs.com/compatible-mode/v1`，API Key 与地域绑定）。
2. 兼容模式文档明确：发起 tool call 的轮次和回传结果的轮次**都必须带完整 tools 定义**，工具结果以 `role=tool` 消息 append 进 messages 后循环调用；但 `tool_choice`、`parallel_tool_calls` 参数在当前兼容模式文档中**未出现（未确认）**。
3. 兼容模式文档有一句关键限制原文：**"tools暂时无法与stream=True同时使用"**（与流式 delta 中出现 `tool_calls` 字段的示例相互矛盾，疑似文档残留旧版限制，实施前必须实测验证）。
4. `enable_thinking` 非 OpenAI 标准参数，须走 `extra_body`；部分开源版模型仅支持流式传该参数，报错原文 `parameter.enable_thinking only support stream call`。

**成本量级**
1. 多轮 agent loop 每轮重发全部历史（含 tools 定义）按输入 token 计费，成本随轮次线性增长；**工具定义本身也是请求内容，计入输入 token（官方无单独条款，属常规理解，未确认）**。
2. Context Cache 可显著降本：隐式缓存命中部分按输入单价的 **20%** 计费（自动开启、最小 1024 token、不保证命中）；显式缓存创建按 125%、命中按 10%。
3. 量级示例（qwen-plus 非思考，0–128K 档）：输入 0.8 元/百万、输出 2 元/百万；一个 10 轮、每轮累计 5k 输入 + 300 输出的 agent 会话约 0.04 元——agent 单次会话成本极低，可忽略不计。

---

## 1. 模型支持矩阵

### 1.1 官方功能矩阵（文本生成模型总览）

来源：[文本生成模型总览](https://help.aliyun.com/zh/model-studio/text-generation-model)（2026-12-11 查询）

推荐模型行摘录（上下文均为 1M，功能列 = 思考模式 / Function Calling / 内置工具 / 结构化输出）：

| 模型 ID | 思考模式 | Function Calling | 内置工具 | 结构化输出 |
|---|---|---|---|---|
| qwen4-max | 支持 | 支持 | 支持 | 支持 |
| qwen4-35b-a3b | 支持 | 支持 | 支持 | 支持 |
| qwen3.8-flash | 支持 | 支持 | 支持 | 支持 |
| qwen3.7-plus | 支持 | 支持 | 支持 | 支持 |

旧版/其他系列摘录（同页）：

- `qwen-plus`（及其快照版本）：上下文 1M，思考模式支持，FC/内置工具/结构化输出**均支持**。
- `qwen-max`：上下文 **32k**，**思考模式不支持**，FC/内置工具/结构化输出支持。
- `qwen-flash`（及其快照版本）：上下文 1M，思考模式支持，FC/内置工具/结构化输出均支持。
- `qwen-turbo`：该页**未出现**（当前主列表已无此模型；[模型概览页](https://help.aliyun.com/zh/model-studio/models)称历史版本模型在模型广场 `bailian.console.aliyun.com/cn-beijing/model/market` 查看）。
- Qwen3 各代（3.5/3.6/3.7/3.8 的 plus/flash/max）：均标注 FC 支持；Qwen-MT（翻译）、Qwen-Long、Qwen-Character **不支持 FC**。
- Qwen3-Coder-Flash：FC 支持、内置工具不支持。
- Qwen3-VL：该页仅列出 `qwen3-vl-plus`，无功能参数表。

页面选择建议原文："效果优先：qwen4-max"、"均衡之选：qwen3.7-plus，兼顾能力与成本"、"成本优先：qwen3.8-flash"。

### 1.2 OpenAI 兼容模式下 tools 的官方支持模型声明

来源：[OpenAI 兼容-DashScope](https://help.aliyun.com/zh/model-studio/compatibility-of-openai-with-dashscope)。原文：

> "在function call流程中，无论是发起function call的轮次，还是向模型提交工具函数的执行结果，均需设置tools参数。当前支持的模型包括qwen-plus和qwen-max。"

即兼容模式 tools 的官方声明只点名 qwen-plus / qwen-max，未给出完整矩阵；结合 1.1 的功能矩阵，qwen-flash、qwen3.x 各代、qwen4 系列均支持 FC，但**该页未逐一列举，按代际推论，未在 tools 专节确认**。

### 1.2.1 流式 + tools 的关键限制（原文）

同页 tools 参数说明栏：

> "tools暂时无法与stream=True同时使用。"

注意矛盾点：同页流式输出的 chunk 示例中 `delta` 明确含 `tool_calls` 字段（见第 3 节），且 [eino-ext qwen 组件](https://github.com/cloudwego/eino-ext/tree/main/components/model/qwen)同时宣称支持 tool calling 与 streaming。该句疑似旧版文档残留。**实施前必须用真实 API 实测 tools + stream 组合，此处标注：文档自相矛盾，未确认。**

### 1.3 qwen-vl 系列

- [视觉理解文档](https://help.aliyun.com/zh/model-studio/vision)全文**未提及** function calling / tools；示例视觉模型为 qwen4-max、qwen3.7-plus、qwen3-vl-plus。
- 1.1 矩阵中 qwen4-max（支持 FC）本身可作为视觉理解模型（"视觉理解类：qwen4-max、qwen3.7-plus…"，见[模型概览](https://help.aliyun.com/zh/model-studio/models)）。
- **qwen-vl-max / qwen-vl-plus 是否支持 tools：未确认**（官方文档未见明确声明）。对 toresa 的含义：agent 主控不要依赖 VL 模型做 tool calling，caption/评分继续用 VL、agent loop 用文本模型，两个模型各司其职。

### 1.4 qwen3 系列与 enable_thinking / tool call 的关系

来源：[深度思考模型文档](https://help.aliyun.com/zh/model-studio/deep-thinking)：

- 混合思考模型通过 `enable_thinking`（true 先思考、false 直接回复）控制，`thinking_budget` 限制推理 token 上限（原文："通过 thinking_budget 参数可设置推理过程的最大 Token 数，超过限制后模型立即输出回复"）。
- 混合思考模式包含：qwen4-max、qwen4-35b-a3b、qwen3.8-max/flash、qwen3.7-max/plus/flash、qwen3.6/3.5 plus/flash、qwen-plus、qwen-flash 等；默认值"多数新 Qwen 系列默认开启思考，qwen-plus/qwen-flash 和部分 DeepSeek/Kimi 默认关闭"。
- 非流式限制原文："部分模型（如 qwen3.5-122b-a10b、qwen3.5-27b 等开源版）仅支持流式输出，非流式调用会报错"，报错为 `parameter.enable_thinking only support stream call`——限制针对特定开源模型，**并非 enable_thinking 普遍只能流式**（商业版模型支持非流式）。
- 思考模式与 tools 同时使用的兼容性：文档"其他功能"章节有"工具调用"链接，但**未说明两者的兼容性限制，也未给出同时开启的示例**（未确认）。
- 部分 Qwen3 开源版支持提示词控制 `/no_think`、`/think`。

---

## 2. 协议要点（OpenAI 兼容模式）

### 2.1 端点与鉴权

来源：[OpenAI 兼容-DashScope](https://help.aliyun.com/zh/model-studio/compatibility-of-openai-with-dashscope)：

- 旧域名（现有域名仍可正常使用）：`https://dashscope.aliyuncs.com/compatible-mode/v1`，chat 端点追加 `/chat/completions`。
- 新域名（文档建议迁移方向）：北京 `https://{WorkspaceId}.cn-beijing.maas.aliyuncs.com/compatible-mode/v1`，另有弗吉尼亚/新加坡/东京地域。原文提示："华北2（北京）地域：从 https://dashscope.aliyuncs.com 迁移至 https://{WorkspaceId}.cn-beijing.maas.aliyuncs.com"。
- **API Key 与地域绑定**："调用某个地域的 base_url 时，必须使用在同一地域创建的 API Key"，否则 401 `invalid_api_key`。

### 2.2 tools 结构

同上来源：

- `type` 当前仅支持 `function`；`function` 含 `name`（字母数字下划线短划线，最长 64）、`description`、`parameters`（"需要是一个合法的 JSON Schema……如果 parameters 参数为空，表示 function 没有入参"）。
- `parameters` 属性 type 支持 "string、number、integer、boolean、array 和 object 等"，array 需用 `items` 指定元素类型。
- `n` 参数："当前仅支持 qwen-plus 模型，且在传入 tools 参数时固定为 1"。

### 2.3 多轮回传 tool 结果（role=tool）

同上来源，官方示例的循环模式：

- 模型返回 `tool_calls`（`function.name` + `function.arguments` 为 **JSON 字符串**，需 `json.loads` 解析），本地执行函数后构造：

```python
tool_info = {"name": "get_current_weather", "role": "tool"}
location = json.loads(assistant_output['tool_calls'][0]['function']['arguments'])['location']
tool_info['content'] = get_current_weather(location)
```

- 将该 tool 消息 append 进 messages 再次调用；示例用 while 循环："每轮判断 tool_calls 是否为 None，为 None 则输出最终答案"，**每轮都重发 tools 参数**。
- 流式场景监听 `thread.run.requires_action`、通过 `Runs.submit_tool_outputs` 提交结果属 Assistant API（已[下线中](https://help.aliyun.com/zh/model-studio/function-calling)，"建议迁移至 Responses API：内置多种工具，并支持多轮上下文管理，可作为替代方案"），toresa 不适用，仅作背景。

### 2.4 tool_choice 与 parallel tool calls

- **tool_choice：未确认**。[兼容模式文档](https://help.aliyun.com/zh/model-studio/compatibility-of-openai-with-dashscope)全文未提及 `tool_choice` 参数及 auto/none/required/具体函数取值（首次对话内不传即默认 auto 行为，示例均未传）。
- **parallel_tool_calls：未确认**。兼容模式文档无任何说明；[Assistant API 函数调用文档](https://help.aliyun.com/zh/model-studio/function-calling)示例中"用 for tool_call in ...tool_calls 循环遍历多个 tool call，暗示可能存在多个调用，但没有明确说明 parallel tool calls 的支持情况"。Go 侧应按"一次响应可能返回多个 tool_calls"实现（遍历数组逐个执行），但不假设可关闭/强制并行。

---

## 3. 流式输出（SSE）

来源：[OpenAI 兼容-DashScope](https://help.aliyun.com/zh/model-studio/compatibility-of-openai-with-dashscope)：

- HTTP/cURL 下为标准 SSE：每 chunk 前缀 `data: {...}`，末尾 `data: [DONE]`；chunk 为 `chat.completion.chunk` 对象，`choices[0].delta` 含 `content`、`role`、`function_call`、`tool_calls` 字段（示例：`"delta":{"content":"我是","function_call":null,"role":null,"tool_calls":null}`）。
- 结束 chunk `finish_reason:"stop"`；设置 `stream_options={"include_usage": true}` 后最后一个 chunk 的 `choices` 为空数组且携带 `usage`。
- **delta.tool_calls 的增量拼接（index 语义、arguments 分片合并）：官方兼容模式文档未给出拼接示例代码，未确认**；字段存在意味着遵循 OpenAI 惯例（按 `index` 分片、`function.arguments` 为增量子串需累积拼接），Go 侧需自行实现合并逻辑。
- 思考模式流式：`reasoning_content` 与 `tool_calls` 的混合流式处理在[深度思考文档](https://help.aliyun.com/zh/model-studio/deep-thinking)中**未给出**混合流式的具体处理说明（未确认）。
- 增量拼接参考代码：官方 DashScope 文档无 Go 示例；[eino-ext qwen tool 示例](https://raw.githubusercontent.com/cloudwego/eino-ext/main/components/model/qwen/examples/tool/tool.go)演示了流式消息收集与拼接：`msg, err := sr.Recv()` 循环收集后 `schema.ConcatMessages(msgs)` 合并，注释中可见模型返回 `tool_calls: [...]`、`finish_reason: tool_calls`。

---

## 4. 计费与 token 特点

### 4.1 价格（2026-12-11 查询，单位：元/百万 token，北京地域，来源：[计费文档](https://help.aliyun.com/zh/model-studio/billing-for-model-studio)）

| 模型 | 输入 | 输出 | 备注 |
|---|---|---|---|
| qwen-max | 2.4 | 9.6 | 仅非思考模式，无阶梯 |
| qwen4-max | 10 | 30 | |
| qwen3.8-max / qwen3.7-max | 12 | 36 | |
| qwen3.7-plus | 2 | 8 | 0–256K 档原价（限时 8 折）；256K–1M 为 6/24 |
| qwen-plus | 0.8 | 2（非思考）/ 8（思考） | 0–128K 档；128K–256K 2.4/20(思考24)；256K–1M 4.8/48(思考64) |
| qwen3.8-flash | 0.8 | 2.7 | 无阶梯 |
| qwen-flash | 0.15 | 1.5 | 0–128K 档；128K–256K 0.6/6；256K–1M 1.2/12 |
| qwen3-vl-plus | 1 | 10 | 0–32K 档；32K–128K 1.5/15；128K–256K 3/30 |
| qwen-long | 0.5 | 2 | 10M 上下文 |

其他计费规则（同上来源）：Batch 调用输入输出均按实时价格 **50%**；免费额度多数仅华北2(北京)有、90 天有效；海外地域价差明显（如 qwen3.7-max 新加坡 18.736/56.207 元）。

### 4.2 多轮 agent loop 的成本曲线

- 协议要求每轮重发全部上下文："无论是发起function call的轮次，还是向模型提交工具函数的执行结果，均需设置tools参数"（[兼容模式文档](https://help.aliyun.com/zh/model-studio/compatibility-of-openai-with-dashscope)）。因此第 k 轮的输入 token ≈ system + tools 定义 + 前 k-1 轮全部 messages，输入成本随轮次**近似平方增长**（无缓存时）；这正是 context cache 的用武之地。
- **tools schema 本身是否计入输入 token：官方计费文档未单列条款，未确认**；按常规理解，请求体中的全部内容（含 tools 定义）计入 prompt tokens（OpenAI 协议惯例），建议实测 `usage.prompt_tokens` 验证（带/不带 tools 各一次对比）。
- 量级估算（qwen-plus 非思考 0–128K 档）：10 轮会话、平均累计 5k 输入 + 300 输出/轮 → 输入 50k×0.8 元/M ≈ 0.04 元，输出 3k×2 元/M ≈ 0.006 元。**单会话成本可忽略；成本压力只在高并发 + 长上下文时出现。**

### 4.3 Context Cache

来源：[上下文缓存文档](https://help.aliyun.com/zh/model-studio/context-cache)：

- **隐式缓存**：自动开启、无法关闭，"系统自动识别公共前缀，但缓存命中率不确定"；通用规则原文："`cached_token` 单价为 input_token 单价的 **20%**"；最小 1024 token，"仅代表具备命中条件，不保证实际命中"。
- **显式缓存**：需主动用 `cache_control` 标记，"创建缓存通常为输入 Token 单价的 125%，命中缓存通常为输入 Token 单价的 10%"（例外：qwen4-max、qwen3.8-flash 等不适用通用比例，需查该文档分模型表），有效期默认 5 分钟（命中后重置）。
- 两者互斥、单请求只能一种；缓存命中数据在 `usage.prompt_tokens_details['cached_tokens']` 可查。
- 多轮 agent loop 场景：tools 定义 + system + 历史前缀天然是稳定公共前缀，隐式缓存即可自动受益；注意例外原文："OpenAI兼容-Batch（文件输入）方式调用无法享受缓存折扣"。

---

## 5. Go 侧 agent loop 成熟做法

### 5.1 官方 Go SDK：不存在

- [OpenAI 兼容文档](https://help.aliyun.com/zh/model-studio/compatibility-of-openai-with-dashscope)与[视觉理解文档](https://help.aliyun.com/zh/model-studio/vision)中，官方 SDK 只提 Python/Java/Node.js（后者提到"仅 DashScope Python 和 Java SDK 支持本地文件路径"），**无官方 Go SDK**。
- 社区 Go SDK（GitHub 搜索 `dashscope go`，2026-12-11 查询）：最高星仅 [hanzoai/dashscope-go-sdk](https://github.com/hanzoai/dashscope-go-sdk)（4 星），其余（[ceoifung/go-dashscope](https://github.com/ceoifung/go-dashscope) 等）1 星，均不可作为生产依赖。**结论：用 OpenAI 兼容协议 + 通用 Go OpenAI 客户端或裸 net/http，不要用社区 dashscope SDK。**

### 5.2 可复用的开源 Go 库

- **[sashabaranov/go-openai](https://github.com/sashabaranov/go-openai)**（10,812 stars，2026-11 仍在活跃维护，零依赖）：标准 OpenAI Go 客户端，支持自定义 BaseURL 指向 DashScope 兼容端点，`tools`/`tool_calls`/流式 delta 结构齐全，是"裸 agent loop"的最省事底座。
- **[cloudwego/eino-ext](https://github.com/cloudwego/eino-ext) 的 [qwen 组件](https://github.com/cloudwego/eino-ext/tree/main/components/model/qwen)**：专门对接 DashScope 的 Go 组件，`BaseURL: "https://dashscope.aliyuncs.com/compatible-mode/v1"`，实现 Eino 的 `ToolCallingChatModel` 接口（README 原文 "implements the ToolCallingChatModel interface"），示例含 generate / generate_with_image / **stream** / **tool**；配置含 `EnableThinking *bool` 字段。[tool 示例](https://raw.githubusercontent.com/cloudwego/eino-ext/main/components/model/qwen/examples/tool/tool.go)演示了 `BindTools` + 流式 `schema.ConcatMessages` 拼接，但**未实现完整的"执行工具→回传 tool 消息→循环"闭环**；另有 `components/model/agenticqwen` 目录。适合愿意引入 Eino 框架的团队。
- **[tmc/langchaingo](https://github.com/tmc/langchaingo)**：`llms` 目录下**无 qwen/dashscope 专用组件**（2026-12-11 查询 `llms` 子目录：anthropic/bedrock/openai/…，无 qwen），需用其 `llms/openai` + 自定义 BaseURL 曲线接入。

### 5.3 裸 net/http agent loop 的可行结构

官方无 Go agent loop 示例，按 OpenAI 兼容协议惯例 + 上述库的结构，可行骨架：

1. 请求 struct：`messages []Message`（role: system/user/assistant/tool）、`tools []Tool`（type=function + JSON Schema parameters）、`tool_choice`（如确认支持）、`stream: true`、`extra_body` 层级的 `enable_thinking`。
2. 非流式路径最简单：循环 `resp.Choices[0].FinishReason == "tool_calls"` 时，遍历 `resp.Choices[0].Message.ToolCalls`，解析 `Function.Arguments`（JSON 字符串）→ 调 toresa REST 工具 → append `role=tool` 消息（带 `tool_call_id`）→ 重发（**必须重发完整 tools 定义**）。
3. 流式路径：`bufio.Scanner` 逐行读 SSE，剥 `data: ` 前缀、遇 `data: [DONE]` 结束；`json.Unmarshal` 到 chunk struct 后按 `delta.tool_calls[i].index` 分桶累积：`id` 首次出现时新建、`function.name` 直接赋值、`function.arguments` 字符串追加；流结束后若聚合 `finish_reason == "tool_calls"` 则进入工具执行循环。
4. 每轮结束读 `usage`（`stream_options={"include_usage":true}` 时的末尾空 choices chunk）记录累计 token 成本，并观察 `prompt_tokens_details.cached_tokens` 验证缓存命中。

---

## 附：主要来源清单

| 主题 | 来源 |
|---|---|
| OpenAI 兼容模式（端点/tools/role=tool/流式） | https://help.aliyun.com/zh/model-studio/compatibility-of-openai-with-dashscope |
| 模型功能矩阵（FC/思考/上下文） | https://help.aliyun.com/zh/model-studio/text-generation-model |
| 深度思考 / enable_thinking | https://help.aliyun.com/zh/model-studio/deep-thinking |
| 视觉理解（VL 调用方式） | https://help.aliyun.com/zh/model-studio/vision |
| 计费与价格 | https://help.aliyun.com/zh/model-studio/billing-for-model-studio |
| 上下文缓存 | https://help.aliyun.com/zh/model-studio/context-cache |
| Assistant API 函数调用（下线中） | https://help.aliyun.com/zh/model-studio/function-calling |
| eino-ext qwen 组件及 tool 示例 | https://github.com/cloudwego/eino-ext/tree/main/components/model/qwen |
| go-openai | https://github.com/sashabaranov/go-openai |
| langchaingo llms 目录 | https://github.com/tmc/langchaingo |
