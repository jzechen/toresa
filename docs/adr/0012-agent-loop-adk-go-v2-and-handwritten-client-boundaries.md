# agent loop 迁移 Google ADK Go v2，与手写客户端的收敛边界

日期：2026-12-16。背景：spec #99——收敛重复基础设施 + agent loop 迁移 Google ADK Go（票 #100–#108，本文为收尾票 #109）。AI 助手的 agent loop 此前为手写维护（流式聚合、tool-call 协议配对、确认卡暂停均自研），后端另有多处手抄的基础设施复制件。本文记录两件事：库选型边界（哪些"明显轮子"收敛、哪些保留手写及理由）与 ADK 框架的四个子决策（框架、failover、确认卡、存储）。相承 ADR-0002（生成 provider 适配器）、ADR-0007（主备端点选型）、ADR-0008（agent 协议层 openai-go v4）；对 ADR-0008 的框架否决结论有改判，见文末改判记录。

## 决定

### 库选型边界

**收敛（换标准库 / 已有依赖 / 共享内部包）**：

- **信号处理与优雅关停换标准库**（#100）：删除整文件复制自 k8s apiserver 的 `signal.go` 与注释自认 Copied from Go 1.7.2 的 `tcpKeepAliveListener`，入口改 `signal.NotifyContext`（SIGINT/SIGTERM，二次信号直接终止），`http.Server.Serve` + 超时 `Shutdown`。**spec 源头事实修正**：票面拟换 `k8s.io/component-base/signals`，实查（v0.28–v0.39）component-base 并无 signals 包（signals 实现在 apiserver 主模块内，component-base 未导出），"换已是直接依赖的 k8s 包"这一前提不成立；改按同等语义落标准库，删复制件的初衷不变。
- **SSE 帧写出换 gin-contrib/sse**（#101，已有依赖）：帧协议正确性（event/data 编码）交给库，载荷仍本层 `json.Marshal`，对外帧序列逐字节不变。
- **来源客户端共享 fetcher 而非引 backoff 库**（#102）：ccsources 与 openverse 各持一份 429 退避 fetcher，收敛为内部包 `pkg/manager/internal/srcfetch`——只共享重试内核（429 退避、Retry-After 优先、指数兜底、MaxRetries429 上限、RateLimitError 语义），各客户端保留自有限速器、http.Client 与请求构造。**不引第三方 backoff 库**：现有语义的核心是 Retry-After 的优先级（源站明确指示 > 指数兜底）与"错误值携带解析后 Retry-After"的数据流，这是逐行等价保留的验收口径；通用 backoff 库的调度抽象表达不了错误值携带重试指示这一语义，引库等于重写而非替换，还平添行为漂移面。
- **限界读取与轮询循环收敛**（#104）：readLimitedSize 三份变体 → `pkg/common/limitread`；ComfyUI 三处轮询循环 → 泛型 `pollComfyOutput` 骨架。
- **生成侧 OpenAI 兼容客户端统一到 openai-go v4**（#103，承接 ADR-0008）。

**保留手写**：

- **ComfyUI 适配器**（HTTP 轮询，不改 WebSocket）：生态核查（2026-12）无兼容 API 格式（`/prompt` JSON）workflow 的 Go 客户端；最佳候选围绕前端图模型设计（graph workflow 格式，与本仓手写的 API 格式不同面），80★ 量级、维护面窄——引入后仍需自写 API 格式与轮询，等于加一层不产生收益的适配负担。HTTP 轮询为既有有意决策（ADR-0002 语境），不换 WebSocket。
- **ace_step Gradio SSE 解析**：解析本身不足 20 行（`event:` 行 + 单行 JSON data 载荷），且真正不可替换的是其上的分派逻辑——complete/error 事件语义、端点派生规则（Gradio 5.x `/gradio_api/call/__call__`）、载荷到输出数组的解析。通用 SSE 库只接管行切分，替不掉分派；为不到 20 行可替换代码引入新依赖与回归面不划算。
- **厂商专有适配器**（bailian 等）：无 SDK 存在，维持手写（ADR-0002 既定）。

### ADK 四个子决策

- **框架：Google ADK Go v2**（`google.golang.org/adk/v2` v2.10.0）。ADR-0008 曾否决 agent 框架（eino/langchaingo/genkit），理由是循环推进、护栏、确认卡、failover 都必须留在薄循环里。该否决在 spec #99 澄清轮（Q3）中被维护者对 agent 的特别授权**推翻**：授权动机是手写循环的正确性（流式聚合、tool-call 协议配对、human-in-the-loop）长期自担、修复只落单点，希望交由框架上游维护。ADK 之所以能承接而 eino/langchaingo 不能：上述"业务语义"在 ADK 中均有原生挂点——护栏 = `RunConfig.MaxLLMCalls`、会话上下文前缀 = `BeforeModelCallback`、确认卡 = 原生 toolconfirmation、failover = `model.LLM` 包装层——框架不需要被绕开，语义可平移进挂点；eino/langchaingo 只提供 ChatModel 抽象与编排原语，无 human-in-the-loop 原语，引入后挂点仍需自建，与 ADR-0008 的否决理由一致，**维持否决**。工具护栏的**策略**（轮数上限值、单回合采集/改造批次上限）仍留在领域服务层，框架只承担计数执行。
- **Failover：保留，实现在 model.LLM 包装层**（`agent/adk.Failover`）。语义照搬原 loop：主端点失败（连接拒绝/超时/5xx/429）且尚未产出任何响应 → 切后备重试一次；已产出增量（流中段失败）→ 直接上报不切换，避免输出重复；双端点失败返回合并错误。放包装层而非 agent flow 层的理由：ADK runner 对模型失败的重试策略不可按"一轮"语义定制，`model.LLM` 是框架唯一不改内部即可拦截整轮的位置。配套关闭 openai-go 内建重试（`WithMaxRetries(0)`）：单端点内不重试，恢复语义全部由切换承担（重试会放大 429/超时恢复等待并改变切换语义）。
- **确认卡：ADK 原生 toolconfirmation，会话复用而非重建**。写工具经 ADK 原生 toolconfirmation 挂起，确认/取消后应答回灌**同一会话**、由框架重派原调用——不在框架外养影子状态机，不重建会话。对外 SSE 的 pending_confirm 帧与确认/取消端点不变，链式确认卡能力保留；确认结果快照只落确认卡、不落 agent_chats（与原续跑语义一致）。挂起失败回灌明确错误，不静默执行也不静默丢弃。
- **存储：agent_chats 权威历史 + ADK 事件流运行时层的混合形态**。spec 原决策是"存储结构整体切到 ADK 事件流"；#108 实施裁决修正为混合形态：**agent_chats 继续承载权威对话历史**（滚动窗口切片、系统提示词、勾选块——契约测试逐字断言请求消息序列，全切等于改对外契约），**ADK 会话只承载单轮事件流运行时层**（`agent_adk_sessions` 集合，Mongo session.Service 适配，过 ADK 官方 sessiontestsuite），跑完即清、TTL 索引兜底——**对外契约锁定优先于存储形态**。存量会话数据按澄清轮 Q18=C 决策**废弃**：不写迁移脚本、不做只读保留，既有确认卡一并失效，回看/续聊只对新会话成立——内部工具场景不值得一次性转换脚本。

### 依赖面事实

- ADK v2.10.0 依赖 **openai-go v3**（v3.99.0，indirect）；生成侧直接依赖仍为 v4.7.0，v3/v4 并存是预期状态。openai-go v3 自 v3.69.0 起**已回退**"带凭证请求强制 HTTPS"守卫（`WithUnsafeAllowHTTP` 成为注释明示的 no-op，上游测试断言非环回明文 HTTP + APIKey 直通）——因此 agent 链路无需 ADR-0008 改判记录中的 bearerDoer（已随 #108 退役），直接 `APIKey + BaseURL`。**v3/v4 分叉注意点**：v4 守卫仍在，生成侧（v4）仍保留 bearerDoer；后续若直接依赖升级或 ADK 换依赖版本，需重评明文端点路径。

## Consequences

- **契约锁定验收**：services/agent 既有契约测试零修改全绿；openapi.json 零 diff（本 spec 对外契约锁定）。
- **手写退役面**：agent 手写 loop 与 LLM 请求层整体删除（#108），agent 包仅剩类型定义与 ADK 适配组件；loop 层测试随层退役，用例语义上移至 HTTP/SSE 契约缝与 adk 包测试。
- **存储面**：新增 `agent_adk_sessions` 集合与 TTL 兜底索引；确认挂起期间会话保留至卡被处理（resolve 终态即删）。
- **ADK 语义差异吸收两处**：空流（上游仅回 `data: [DONE]`）吸收为零内容完成回合（`emptyStreamTolerant`，与原 loop 行为平价）；MaxLLMCalls 超限映射为固定文案强制收尾。
- eino/langchaingo/genkit 维持否决（ADR-0008），不在候选。

## 改判记录

**2026-12-16：agent loop 从手写薄循环改判为 ADK Go v2 承载（对 ADR-0008）。** ADR-0008 否决框架的前提——业务语义必须留在薄循环——在 ADK 下不成立：护栏、上下文前缀、确认卡、failover 均有原生挂点（见"ADK 四个子决策"）。对 eino/langchaingo/genkit 的否决维持。ADR-0008 改判记录引入的 bearerDoer 在 agent 链路退役（openai-go v3 守卫回退，无需绕行）；生成侧 v4 链路的 bearerDoer 保留。
