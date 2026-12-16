/**
 * @Time: 2026/12/16 10:00
 * @Author: jzechen
 * @File: adkturn.go
 * @Software: GoLand toresa
 */

package agent

// agent 对话主链路的 ADK runner 适配（spec #99 / 票 #106）：
// 一条用户消息的 tool-call 循环交给 google/adk-go v2 runner 承担——
// 流式 delta、流式 tool-call 聚合、模型↔工具协议配对由框架维护，
// 本层只保留领域装配与对外契约映射：
//   - 模型层：adk.Failover 包装两个 adk 内置 OpenAI 兼容模型（主备端点，
//     仅未产出任何响应前切换，语义照搬原 loop.go）；
//   - 上下文组装：ADK 原生会话构建只覆盖「本轮 session 事件」，而对外契约
//     锁定会话历史取自 agent_chats 旧存储（滚动窗口切片、系统提示词、勾选块，
//     契约测试逐字断言请求消息序列），故经 BeforeModelCallback 把窗口前缀
//     注入每次模型请求（原生构建未被覆盖，切片不退役——#108 contract 票再议）；
//   - 工具：领域工具面（ToolDefs + turnState 护栏计数）原样保留，包装为 ADK
//     tool；读工具直执行回灌；写工具经 ADK 原生 toolconfirmation 挂起（不进
//     确认流程的执行路径，确认卡续跑仍走领域层 ResolveConfirm——#107 接手
//     迁移续跑侧），挂起失败时回灌明确错误，不静默执行也不静默丢弃；
//   - 轮数护栏：RunConfig.MaxLLMCalls = maxRounds（原 loop 语义：自然收尾
//     与强制收尾的模型调用总数都 ≤ maxRounds），超限错误映射为固定文案强制收尾。
// 单轮的 ADK 事件流经 adk.MongoSessionService 落库（本轮临时会话，跑完即清），
// 对话历史仍由 agent_chats 承载（契约锁定），对外 SSE 帧/端点/DTO 不变。

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"

	"github.com/jzechen/toresa/pkg/manager/agent"
	"github.com/jzechen/toresa/pkg/manager/agent/adk"
	"github.com/jzechen/toresa/pkg/manager/config"
	"github.com/jzechen/toresa/pkg/manager/dto"

	adkagent "google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/agent/llmagent"
	"google.golang.org/adk/v2/model"
	"google.golang.org/adk/v2/platform"
	"google.golang.org/adk/v2/runner"
	"google.golang.org/adk/v2/session"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/adk/v2/tool/toolconfirmation"
	"google.golang.org/adk/v2/tool/toolutils"
	"google.golang.org/genai"
	"k8s.io/klog/v2"
)

// adkAppName ADK runner 的 app 名（会话文档作用域，单应用固定值）。
const adkAppName = "toresa-agent"

// adkTurnResult 一次 ADK 回合的终态（对外语义与原 agent.RunResult 对齐）。
type adkTurnResult struct {
	// Paused 写工具待确认（pending_confirm 交给上层走确认卡流程）
	Paused bool
	// Pause 挂起的写工具调用与确认卡摘要
	Pause *agent.PendingWrite
	// ForcedFinish 超轮数强制收尾（模型调用预算耗尽）
	ForcedFinish bool
	// Text 自然收尾时最后一次模型轮的文本
	Text string
	// Rounds 实际执行的 tool-call 轮数（含触发挂起的那轮）
	Rounds int
	// procMsgs 过程消息（assistant tool_calls / tool 结果），供入库与确认卡快照
	procMsgs []agent.Message
}

// snapshot 确认卡快照：完整窗口 + 本轮过程消息（ResolveConfirm 续跑用，
// 与原 loop 的 res.Messages 同构）。
func (r *adkTurnResult) snapshot(window []agent.Message) []agent.Message {
	out := make([]agent.Message, 0, len(window)+len(r.procMsgs))
	out = append(out, window...)
	out = append(out, r.procMsgs...)
	return out
}

// adkTurn 一条用户消息的 ADK 执行回合：聚合事件流消费状态。
type adkTurn struct {
	window []agent.Message // contextWindow 产物（[0]=系统提示词，勾选块紧随其后，末位为本条用户消息）
	state  *turnState
	emit   func(*dto.AgentEvent)

	rounds    int              // 已执行的 tool-call 轮数
	procMsgs  []agent.Message  // 过程消息（assistant tool_calls / tool 结果），供入库与确认卡快照
	lastText  string           // 最近一次模型轮文本（自然收尾即最终回复）
	lastCalls []agent.ToolCall // 最近一次工具调用轮的调用序列（挂起批次过滤用）
	pending   *agent.PendingWrite
}

// runADKTurn 用 ADK runner 执行一轮对话（读工具直执行、写工具挂起待确认）。
// delta/done/error 帧经 emit 吐出；过程消息与最终文本的持久化由调用方
// （AppendAgentMessage）按原语义完成。
func (h *Handler) runADKTurn(
	ctx context.Context,
	window []agent.Message,
	state *turnState,
	maxRounds int,
	emit func(*dto.AgentEvent),
) (*adkTurnResult, error) {
	snap := h.conf.AgentSnapshot()
	primary, err := adk.NewOpenAIModel(toADKEndpoint(snap.Primary))
	if err != nil {
		return nil, err
	}
	fallback, err := adk.NewOpenAIModel(toADKEndpoint(snap.Fallback))
	if err != nil {
		return nil, err
	}

	turn := &adkTurn{window: window, state: state, emit: emit}
	a, err := llmagent.New(llmagent.Config{
		Name:                 "toresa-assistant",
		Model:                adk.NewFailover(primary, fallback),
		Instruction:          systemPrompt,
		Tools:                turn.adkTools(),
		BeforeModelCallbacks: []llmagent.BeforeModelCallback{turn.injectContextPrefix},
	})
	if err != nil {
		return nil, err
	}

	r, err := runner.New(runner.Config{
		AppName:           adkAppName,
		Agent:             a,
		SessionService:    h.adkSessionService(),
		AutoCreateSession: true,
	})
	if err != nil {
		return nil, err
	}

	// 写工具挂起语义照搬原 loop：同一 assistant 消息内的调用按声明序执行，
	// 首个写工具挂起即停——并行扇出走顺序执行器。
	ctx = platform.WithTaskRunner(ctx, func(taskCtx context.Context, tasks []func(context.Context)) {
		for _, t := range tasks {
			t(taskCtx)
		}
	})

	cfg := &adkagent.RunConfig{
		StreamingMode: adkagent.StreamingModeSSE,
		MaxLLMCalls:   maxRounds,
		HTTPOptions:   &genai.HTTPOptions{Timeout: durPtr(agent.DefaultTimeout)},
	}
	sessionID := uuid.NewString()
	defer h.cleanupSession(sessionID)
	for ev, err := range r.Run(ctx, adkAppName, sessionID, genai.NewContentFromText(turn.userText(), genai.RoleUser), *cfg) {
		if err != nil {
			if errors.Is(err, adkagent.ErrLLMCallsLimitExceeded) {
				// 轮数预算耗尽：模型调用数已等于 maxRounds（全部为工具轮），
				// 不再调用模型，固定文案强制收尾（与原 loop 语义一致）
				return &adkTurnResult{ForcedFinish: true, Rounds: turn.rounds, procMsgs: turn.procMsgs}, nil
			}
			return nil, err
		}
		if done := turn.consume(ev); done {
			break
		}
	}

	if turn.pending != nil {
		return &adkTurnResult{Paused: true, Pause: turn.pending, Rounds: turn.rounds, procMsgs: turn.procMsgs}, nil
	}
	return &adkTurnResult{Text: turn.lastText, Rounds: turn.rounds, procMsgs: turn.procMsgs}, nil
}

// adkSessionService ADK 会话服务（agent_adk_sessions 集合格式由
// agent/adk 包定义，构造即用，无状态）。
func (h *Handler) adkSessionService() *adk.MongoSessionService {
	return adk.NewMongoSessionService(h.adkSess)
}

// cleanupSession 单轮临时会话用完即清（对话历史由 agent_chats 承载；
// 存储切换到持久 ADK 会话在 #107/#108 落地）。失败只记日志。
func (h *Handler) cleanupSession(sessionID string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := h.adkSessionService().Delete(ctx, &session.DeleteRequest{
		AppName: adkAppName, UserID: adkAppName, SessionID: sessionID,
	}); err != nil && !errors.Is(err, session.ErrNotFound) {
		klog.Warningf("cleanup adk session failed: %v", err)
	}
}

// userText 本条用户消息文本（窗口末位）。
func (t *adkTurn) userText() string {
	if n := len(t.window); n > 0 {
		return t.window[n-1].Content
	}
	return ""
}

// consume 消费一个 ADK 事件：返回 true 表示回合已到终态（挂起），消费方停止。
func (t *adkTurn) consume(ev *session.Event) bool {
	if ev == nil {
		return false
	}
	if isConfirmationRequestEvent(ev) {
		// 写工具挂起：工具侧已记录 pending，事件流到此为终态
		if t.pending == nil {
			klog.Warningf("agent confirmation event without pending write tool")
		}
		return true
	}
	if ev.Partial {
		// 流式增量：文本部分逐帧转发（与原 loop 的 onDelta 同语义）
		if ev.Content != nil {
			for _, p := range ev.Content.Parts {
				if p != nil && p.Text != "" {
					t.emit(&dto.AgentEvent{Type: dto.AgentEventDelta, Text: p.Text})
				}
			}
		}
		return false
	}
	if ev.ErrorCode != "" {
		// 模型轮失败（含双端点失败）：按模型服务不可用收口（error 帧）；
		// 清空 lastText，避免把中段工具轮的复述文本当最终回复落库
		t.lastText = ""
		return false
	}
	if frs := functionResponsesOf(ev); len(frs) > 0 {
		// 工具结果事件：入库保全过程。挂起后，挂起调用本身与其后同批次的
		// 调用结果不入库——确认续跑由快照重建对话，缺失结果由上层
		// skippedToolResults 补「未执行」（与原 loop 语义一致）。
		pendingIdx := -1
		if t.pending != nil {
			pendingIdx = t.lastFCOrder(t.pending.Call.ID)
		}
		for _, fr := range frs {
			if pendingIdx >= 0 {
				idx := t.lastFCOrder(fr.ID)
				if idx < 0 || idx >= pendingIdx {
					continue
				}
			}
			t.procMsgs = append(t.procMsgs, agent.Message{
				Role:       agent.RoleTool,
				Content:    functionResponseText(fr),
				ToolCallID: fr.ID,
			})
		}
		return false
	}
	if fcs := functionCallsOf(ev); len(fcs) > 0 {
		// 工具调用轮：计 1 轮，assistant 消息（复述文本 + 调用）入库
		t.rounds++
		t.lastText = contentText(ev.Content)
		t.lastCalls = toolCallsFromGenai(fcs)
		t.procMsgs = append(t.procMsgs, agent.Message{
			Role:      "assistant",
			Content:   contentText(ev.Content),
			ToolCalls: t.lastCalls,
		})
		return false
	}
	// 终轮：纯文本模型回复
	t.lastText = contentText(ev.Content)
	return false
}

// lastFCOrder 最近一次工具调用轮里调用 ID 的位置（不在则 -1）。
func (t *adkTurn) lastFCOrder(callID string) int {
	for i, tc := range t.lastCalls {
		if tc.ID == callID {
			return i
		}
	}
	return -1
}

// injectContextPrefix 每次模型调用前把会话窗口前缀注入请求（ADK 原生
// buildContents 只覆盖本轮 session 事件；历史来自 agent_chats 旧存储）。
// 前缀 = [勾选素材临时 system（可省）, 窗口历史]；系统提示词走 agent
// instruction（线上仍为首条 system 消息），本条用户消息由本轮 session
// 事件提供（窗口末位不再重复注入）。
func (t *adkTurn) injectContextPrefix(ctx adkagent.Context, req *model.LLMRequest) (*model.LLMResponse, error) {
	req.Contents = append(t.contextPrefix(), req.Contents...)
	return nil, nil
}

// contextPrefix 注入前缀（见 injectContextPrefix）。
// window: [系统提示词, 勾选块（可省）, ...历史, 本条用户消息]——
// 前缀 = [勾选块 system（可省）, 历史]；系统提示词走 instruction，
// 本条用户消息由 session 事件提供。
func (t *adkTurn) contextPrefix() []*genai.Content {
	start := 1
	var prefix []*genai.Content
	if len(t.window) > 1 && t.window[1].Role == "system" {
		prefix = append(prefix, genai.NewContentFromText(t.window[1].Content, "system"))
		start = 2
	}
	end := len(t.window)
	if end > 0 {
		end-- // 本条用户消息由 session 事件提供
	}
	history := t.window[start:end]
	callNames := toolCallNames(history)
	for _, m := range history {
		if c := agentMsgToGenai(m, callNames); c != nil {
			prefix = append(prefix, c)
		}
	}
	return prefix
}

// toolCallNames 窗口内调用 ID → 工具名（tool 结果事件回填 FunctionResponse.Name 用）。
func toolCallNames(msgs []agent.Message) map[string]string {
	out := map[string]string{}
	for _, m := range msgs {
		for _, tc := range m.ToolCalls {
			out[tc.ID] = tc.Function.Name
		}
	}
	return out
}

// ---- ADK 工具包装：领域工具面（ToolDefs + turnState 护栏）原样保留 ----

// adkTool 领域工具的 ADK 适配：声明沿用 ToolDefs 的 JSON Schema 原文，
// 执行转调 turnState.dispatch（读工具直执行、写工具护栏后挂起）。
type adkTool struct {
	def  agent.ToolDef
	turn *adkTurn
}

func (t *adkTool) Name() string        { return t.def.Function.Name }
func (t *adkTool) Description() string { return t.def.Function.Description }
func (t *adkTool) IsLongRunning() bool { return false }

// Declaration 工具声明：参数 JSON Schema 原文透传（对象形态）。
func (t *adkTool) Declaration() *genai.FunctionDeclaration {
	decl := &genai.FunctionDeclaration{Name: t.Name(), Description: t.Description()}
	var schema map[string]any
	if err := json.Unmarshal(t.def.Function.Parameters, &schema); err == nil {
		// 非 object 的声明降级为不带参数（与原 loop 的降级语义一致）
		decl.ParametersJsonSchema = schema
	}
	return decl
}

// ProcessRequest 把工具声明打包进模型请求（ADK 工具契约，随请求下发）。
func (t *adkTool) ProcessRequest(ctx adkagent.Context, req *model.LLMRequest) error {
	return toolutils.PackTool(req, t)
}

// Run 执行工具：读工具直执行回灌；写工具护栏通过后经 ADK 原生
// toolconfirmation 挂起（PendingWrite 由回合记录，确认卡由上层落库出帧）。
// 挂起建立失败时回灌明确错误文本，绝不静默执行或静默丢弃。
func (t *adkTool) Run(ctx adkagent.Context, args any) (map[string]any, error) {
	raw, err := json.Marshal(args)
	if err != nil {
		return map[string]any{"error": "参数序列化失败：" + err.Error()}, nil
	}
	call := agent.ToolCall{
		ID:   ctx.FunctionCallID(),
		Type: "function",
		Function: agent.ToolFunc{
			Name:      t.Name(),
			Arguments: string(raw),
		},
	}

	// 挂起后同批次剩余调用（顺序执行器下排在本写工具之后）：不再执行、
	// 不再出卡，以「未执行」结果回灌；确认续跑时由上层 skippedToolResults
	// 补齐同样的文本（协议配对完整，与原 loop 语义一致）。
	if t.turn.pending != nil {
		return map[string]any{"result": skippedWriteText}, nil
	}

	out := t.turn.state.dispatch(ctx, call)
	if out.Pause == nil {
		return toolResultToMap(out.Result), nil
	}

	// 写工具：请求用户确认，挂起本回合。Hint 即确认卡摘要。
	if err := ctx.RequestConfirmation(out.Pause.Summary, nil); err != nil {
		klog.Warningf("agent write tool confirmation failed: %v", err)
		return map[string]any{"error": "写操作确认流程建立失败，本次未执行：" + err.Error() +
			"。请如实向用户说明失败原因。"}, nil
	}
	t.turn.pending = out.Pause
	// SkipSummarization：挂起事件即终态，模型不应再看到「确认请求已受理」
	// 这类内部应答（与 functiontool 内建确认行为一致）
	ctx.Actions().SkipSummarization = true
	return nil, tool.ErrConfirmationRequired
}

// skippedWriteText 挂起后同批次剩余写工具调用的回灌文本（与 ResolveConfirm
// 的 skippedToolResults 文案一致，见 tools.go）。
const skippedWriteText = "（未执行）该调用随前一个写操作进入用户确认流程被中断，未执行；如需执行请重新发起。"

// adkTools 领域工具面 → ADK 工具列表（声明顺序 = 请求工具顺序，契约锁定）。
func (t *adkTurn) adkTools() []tool.Tool {
	defs := ToolDefs()
	tools := make([]tool.Tool, 0, len(defs))
	for _, def := range defs {
		tools = append(tools, &adkTool{def: def, turn: t})
	}
	return tools
}

// ---- 领域消息 ↔ genai.Content 互转 ----

// agentMsgToGenai 窗口历史消息 → genai 内容（role system/user 原样，
// assistant 带 tool_calls 为 model 内容 + FunctionCall part，tool 结果为
// user 内容 + FunctionResponse part——ADK 事件即此形态）。
func agentMsgToGenai(m agent.Message, callNames map[string]string) *genai.Content {
	switch m.Role {
	case "system", "user":
		return genai.NewContentFromText(m.Content, genai.Role(m.Role))
	case "assistant":
		parts := make([]*genai.Part, 0, len(m.ToolCalls)+1)
		for _, tc := range m.ToolCalls {
			var args map[string]any
			_ = json.Unmarshal([]byte(tc.Function.Arguments), &args)
			parts = append(parts, &genai.Part{FunctionCall: &genai.FunctionCall{
				ID: tc.ID, Name: tc.Function.Name, Args: args,
			}})
		}
		if m.Content != "" {
			parts = append(parts, genai.NewPartFromText(m.Content))
		}
		if len(parts) == 0 {
			return nil
		}
		return &genai.Content{Role: genai.RoleModel, Parts: parts}
	case agent.RoleTool:
		var resp map[string]any
		if err := json.Unmarshal([]byte(m.Content), &resp); err != nil {
			resp = map[string]any{"result": m.Content}
		}
		return &genai.Content{
			Role: genai.RoleUser,
			Parts: []*genai.Part{{FunctionResponse: &genai.FunctionResponse{
				ID: m.ToolCallID, Name: callNames[m.ToolCallID], Response: resp,
			}}},
		}
	}
	return nil
}

// ---- 事件小工具 ----

// isConfirmationRequestEvent 事件是否为 ADK 原生确认请求（挂起终态）。
func isConfirmationRequestEvent(ev *session.Event) bool {
	for _, fc := range functionCallsOf(ev) {
		if fc.Name == toolconfirmation.FunctionCallName {
			return true
		}
	}
	return false
}

// functionCallsOf 事件内容中的全部 FunctionCall part。
func functionCallsOf(ev *session.Event) []*genai.FunctionCall {
	if ev.Content == nil {
		return nil
	}
	var out []*genai.FunctionCall
	for _, p := range ev.Content.Parts {
		if p != nil && p.FunctionCall != nil {
			out = append(out, p.FunctionCall)
		}
	}
	return out
}

// functionResponsesOf 事件内容中的全部 FunctionResponse part。
func functionResponsesOf(ev *session.Event) []*genai.FunctionResponse {
	if ev.Content == nil {
		return nil
	}
	var out []*genai.FunctionResponse
	for _, p := range ev.Content.Parts {
		if p != nil && p.FunctionResponse != nil {
			out = append(out, p.FunctionResponse)
		}
	}
	return out
}

// contentText 内容的文本部分拼接（工具调用轮的复述文本）。
func contentText(c *genai.Content) string {
	if c == nil {
		return ""
	}
	var out string
	for _, p := range c.Parts {
		if p != nil && p.Text != "" {
			if out != "" {
				out += "\n"
			}
			out += p.Text
		}
	}
	return out
}

// toolCallsFromGenai ADK FunctionCall → 领域 ToolCall（Arguments 重序列化，
// 参数键序与模型原文可能有别，语义等价）。
func toolCallsFromGenai(fcs []*genai.FunctionCall) []agent.ToolCall {
	out := make([]agent.ToolCall, 0, len(fcs))
	for _, fc := range fcs {
		raw, err := json.Marshal(fc.Args)
		if err != nil {
			raw = []byte("{}")
		}
		out = append(out, agent.ToolCall{
			ID:       fc.ID,
			Type:     "function",
			Function: agent.ToolFunc{Name: fc.Name, Arguments: string(raw)},
		})
	}
	return out
}

// functionResponseText 工具结果 → 回灌文本（与原 loop 的 JSON 文本形态一致）。
func functionResponseText(fr *genai.FunctionResponse) string {
	raw, err := json.Marshal(fr.Response)
	if err != nil {
		return `{"error":"result marshal failed"}`
	}
	return string(raw)
}

// toolResultToMap 工具结果文本 → FunctionResponse 载荷（JSON 对象原样，
// 其余文本包一层 result——functiontool 对非 map 结果的包裹语义）。
func toolResultToMap(result string) map[string]any {
	var m map[string]any
	if err := json.Unmarshal([]byte(result), &m); err == nil {
		return m
	}
	return map[string]any{"result": result}
}

// toADKEndpoint 领域端点配置 → ADK 端点（Provider Profile 自定义地址/密钥/模型）。
func toADKEndpoint(ep config.AgentEndpoint) adk.OpenAIEndpoint {
	return adk.OpenAIEndpoint{BaseURL: ep.BaseURL, APIKey: ep.APIKey, Model: ep.Model}
}

// durPtr 时长指针（RunConfig.HTTPOptions.Timeout）。
func durPtr(d time.Duration) *time.Duration { return &d }
