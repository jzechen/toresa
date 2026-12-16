# agent 协议层 SDK：openai-go v4，否决 sashabaranov/go-openai 与 eino 框架

日期：2026-12-14。背景：spec #45 的 agent-loop 迁移（票 #48）。AI 助手对话循环此前为手写 OpenAI 兼容 HTTP 客户端——HTTP 调用、SSE 行解析、流式 tool-call 按 index 聚合全部自研（PR #43 刚落地，无线上包袱）。协议层自研的维护成本与正确性风险（SSE 事件边界、arguments 分片聚合）随功能增长无对冲收益，决定整体迁移到官方 SDK 之上的薄循环。候选调研基于 2026-12-14 对各候选 SDK 的实查（版本、维护活跃度、流式 tool-call 能力）。遵循 ADR-0002（OpenAI 兼容协议主干）与 ADR-0007（主备端点选型）。

## 决定

- **采用 openai/openai-go v4**（Apache-2.0）：候选中唯一自带流式 tool-call 聚合器（`ChatCompletionAccumulator`，含 `JustFinishedContent`/`JustFinishedToolCall` 等事件）的 SDK，SSE 解码、分片聚合、`[DONE]` 处理由 SDK 承担；维护最活跃（v3→v4 大版本刚发生，说明版本节奏健康）。HTTP 调用、SSE 解析与按 index 聚合的手写实现整体删除。
- **否决 sashabaranov/go-openai**：社区事实标准、依赖轻，但没有流式 tool-call 聚合器——选它则聚合逻辑仍需自研，与不迁移相比只省了请求构造，收益不足以引入第二个 OpenAI 客户端依赖。保留为**退路**（见下）。
- **否决 eino 框架**（及同类）：eino/langchaingo/genkit 提供的是 ChatModel 抽象与编排原语，而本项目的循环推进、轮数护栏、写工具确认卡暂停、主备端点切换都是必须留在薄循环里的业务语义，框架抽象属重复建设。langchaingo 流式工具支持弱、genkit Go 版依赖过重、anthropic-sdk-go 不走 OpenAI 兼容协议（违反 ADR-0002），均排除。

## Consequences

- **大版本迁移成本**：openai-go 约一年一次大版本（v3→v4 刚发生），需定期跟进。接受的理由：替换面收敛在 agent 协议层单一包（`back/pkg/manager/agent`），SDK 类型不外漏（领域消息/工具类型保留本地定义，在 SDK 边界互转），升级为机械改动。
- **端点安全前提**：openai-go 对带凭证的请求强制 HTTPS——明文 HTTP 仅允许 loopback（localhost/回环 IP）且需显式 `option.WithUnsafeAllowHTTP`（走专用直连 transport）。因此主端点（自建 GLM 兼容端点）**必须走 HTTPS（可经 TLS 反代）**；明文 loopback 端点（httptest 假服务、本地调试）按条件放行。
- **退路**：若实施或运维中发现主端点无法上 TLS（非 loopback 明文 HTTP 会被 SDK 拒绝），按 spec 退选 sashabaranov/go-openai 并平移现有聚合逻辑。届时须在本 ADR 追加改判记录（改判原因、日期）。

## 改判记录

**2026-12-16：agent loop 改判为 Google ADK Go v2 框架承载（ADR-0012）。** 本 ADR 对 agent 框架（eino/langchaingo 等）的否决中，"循环推进等业务语义必须留在薄循环"的前提被 ADK 推翻——上述语义在 ADK 中均有原生挂点（RunConfig.MaxLLMCalls、BeforeModelCallback、toolconfirmation、model.LLM 包装层）。对 eino/langchaingo/genkit 的否决维持；本 ADR 改判记录引入的 bearerDoer 在 agent 链路退役（ADK 依赖的 openai-go v3 已回退明文守卫），生成侧 v4 链路保留。详见 ADR-0012。

**2026-12-14：主端点明文 HTTP 放行，未退选 SDK。** 迁移当日实测发现主端点为非 loopback 明文 HTTP（`http://<公网IP>:8021`），被 SDK 凭证守卫拒绝（每次请求打空主端点、静默降级到后备）。按本 ADR 的既定路径应"上 TLS 反代或退选 sashabaranov"；需求方权衡后决定**不走 TLS、不换 SDK**。

实查 SDK v4.7.0 源码（`internal/requestconfig/credential_transport.go`）后确认：`option.WithUnsafeAllowHTTP` 内部就是硬编码的 loopback 白名单（打开 `allowLoopbackHTTP` 后 `validateCredentialURL` 仍只接受 localhost/回环 IP），**无公开选项可放行非回环明文 HTTP**；但守卫只拦"带凭证"的请求（`hasAuthorization`）——凭证不存在的请求整体跳过守卫。故放宽实现为：不使用 `WithAPIKey`，改由自定义 Doer（`bearerDoer`，实现 `option.HTTPClient`）在守卫下层为每个请求注入 `Authorization: Bearer <key>`，SDK 视角为无凭证请求，明文 HTTP 与 HTTPS 端点均可直连（`back/pkg/manager/agent/loop.go`）。`isLoopbackHTTP` 判定函数随之删除。

**接受的代价**：agent 凭证（API key）与对话内容在该链路上明文传输，网络路径上的中间人可截获——由需求方自担其自建端点的网络环境风险。替换面仍收敛在协议层：未来端点上 TLS 后，删去 `bearerDoer` 改回 `option.WithAPIKey` 即恢复 SDK 默认守卫。未退选 sashabaranov 的理由：守卫绕行是 15 行代码，不构成 SDK 能力缺口，退路条款的触发前提（"无法上 TLS 且 SDK 拒绝"）不再成立。
- **行为平价验收**：现有 loop/toolloop httptest 测试（非流式/流式、SSE 多段转发、分片聚合、主备切换、流中段失败哨兵语义、超轮数强制收尾）原样通过；agent 业务层 handler 测试（确认卡、SSE 转发、护栏）不受影响。
- **超时语义平移**：每端点请求超时（默认 5 分钟，含流式响应全程）从手写 `http.Client.Timeout` 平移为 `option.WithRequestTimeout`（同为请求级上下文超时，覆盖流式全程）；手写 `bufio.Scanner` 读取上限不再需要（SDK 解码器自带 buffer 策略）。
