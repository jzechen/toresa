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
//     锁定会话历史取自 agent_chats 权威历史（滚动窗口切片、系统提示词、勾选块，
//     契约测试逐字断言请求消息序列），故经 BeforeModelCallback 把窗口前缀
//     注入每次模型请求（裁决见票 #108：原生构建未覆盖窗口切片，切片保留不退役）；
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
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/jzechen/toresa/pkg/manager/agent"
	"github.com/jzechen/toresa/pkg/manager/agent/adk"
	"github.com/jzechen/toresa/pkg/manager/config"
	"github.com/jzechen/toresa/pkg/manager/dto"
	"github.com/jzechen/toresa/pkg/manager/mdb"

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
	// SessionID 本回合的 ADK 会话（挂起时保留，确认续跑复用）
	SessionID string
	// ConfirmCallID 挂起时 adk_request_confirmation 调用的 ID
	// （确认续跑以此回灌应答，见 resumeAnchor）
	ConfirmCallID string
	// outcomeResult 续跑回合：确认调用重派的执行/取消结果（落链式确认卡快照）
	outcomeResult string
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
	resume *resumeAnchor // 非 nil：确认续跑回合（票 #107）

	rounds        int              // 已执行的 tool-call 轮数
	procMsgs      []agent.Message  // 过程消息（assistant tool_calls / tool 结果），供入库与确认卡快照
	lastText      string           // 最近一次模型轮文本（自然收尾即最终回复）
	lastCalls     []agent.ToolCall // 最近一次工具调用轮的调用序列（挂起批次过滤用）
	pending       *agent.PendingWrite
	confirmCallID string // 挂起时 adk_request_confirmation 调用 ID（续跑应答锚点）
	outcomeResult string // 续跑回合：确认调用重派的执行/取消结果（落确认卡快照，不落 agent_chats）
}

// resumeAnchor 确认续跑锚点（票 #107）：以 ADK 原生确认应答（对挂起轮
// adk_request_confirmation 调用的 FunctionResponse）作为新回合输入回灌，
// 框架据会话中的确认请求事件重派原调用——确认执行发生在框架内。
type resumeAnchor struct {
	// callID 挂起处原写工具调用的协议 ID（重派结果识别用）
	callID string
	// confirmCallID 挂起时 adk_request_confirmation 调用的 ID（应答回灌用）
	confirmCallID string
	// confirmed 用户决定：confirm=true / cancel=false
	confirmed bool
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
	return h.runADK(ctx, &adkTurnReq{window: window, state: state, maxRounds: maxRounds, emit: emit})
}

// resumeADKTurn 确认续跑回合（票 #107）：复用挂起轮的 ADK 会话，以确认应答
// 回灌触发框架重派原写工具调用（confirm 执行 / cancel 回灌取消文本），
// 后续模型轮经同一 runner 继续（链式确认卡在此自然产生）。
// doc 为已领取的确认卡；remaining 为续跑模型调用预算（总预算 - 暂停前已用）。
func (h *Handler) resumeADKTurn(
	ctx context.Context,
	doc *mdb.AgentConfirm,
	state *turnState,
	remaining int,
	confirmed bool,
	emit func(*dto.AgentEvent),
) (*adkTurnResult, error) {
	// 防御：窗口长度越界（历史遗留卡/损坏数据）直接失败，走 error 帧
	if doc.WindowLen < 0 || doc.WindowLen > len(doc.Messages) {
		return nil, fmt.Errorf("agent confirm %s window length %d out of bounds (%d messages)",
			doc.Id_, doc.WindowLen, len(doc.Messages))
	}
	return h.runADK(ctx, &adkTurnReq{
		// 窗口 = 快照中的对话窗口部分（前缀注入切片用；本条用户消息与
		// 挂起轮过程消息由会话事件承载，不重复注入）
		window:    mdbMsgsToAgent(doc.Messages[:doc.WindowLen]),
		state:     state,
		maxRounds: remaining,
		emit:      emit,
		sessionID: doc.AdkSessionID,
		resume: &resumeAnchor{
			callID:        doc.CallID,
			confirmCallID: doc.AdkConfirmCallID,
			confirmed:     confirmed,
		},
	})
}

// adkTurnReq 一轮 ADK 执行的输入（新回合 / 确认续跑共用装配）。
type adkTurnReq struct {
	window    []agent.Message
	state     *turnState
	maxRounds int
	emit      func(*dto.AgentEvent)
	// sessionID 非空表示确认续跑，复用挂起轮会话；空则新建单轮临时会话
	sessionID string
	resume    *resumeAnchor
}

// runADK 装配 ADK runner 并消费事件流（新回合与确认续跑的公共实现）。
func (h *Handler) runADK(ctx context.Context, req *adkTurnReq) (*adkTurnResult, error) {
	snap := h.conf.AgentSnapshot()
	primary, err := adk.NewOpenAIModel(toADKEndpoint(snap.Primary))
	if err != nil {
		return nil, err
	}
	fallback, err := adk.NewOpenAIModel(toADKEndpoint(snap.Fallback))
	if err != nil {
		return nil, err
	}

	turn := &adkTurn{window: req.window, state: req.state, emit: req.emit, resume: req.resume}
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

	// 续跑必须复用挂起轮会话（确认请求事件在其中），缺失即失败；
	// 新回合建单轮临时会话。
	r, err := runner.New(runner.Config{
		AppName:           adkAppName,
		Agent:             a,
		SessionService:    h.adkSessionService(),
		AutoCreateSession: req.resume == nil,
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
		MaxLLMCalls:   req.maxRounds,
		HTTPOptions:   &genai.HTTPOptions{Timeout: durPtr(agent.DefaultTimeout)},
	}
	sessionID := req.sessionID
	if sessionID == "" {
		sessionID = uuid.NewString()
	}
	res, err := h.consumeADKRun(ctx, r, sessionID, turn, cfg)
	if err != nil {
		// 回合失败（含续跑会话缺失）：会话状态已不可靠，清理
		h.cleanupSession(sessionID)
		return nil, err
	}
	if res.Paused {
		// 挂起（含链式确认卡）：会话保留，确认续跑复用（锚点随确认卡落库）
		return res, nil
	}
	// 终态：单轮临时会话用完即清（对话历史由 agent_chats 承载）
	h.cleanupSession(sessionID)
	return res, nil
}

// consumeADKRun 消费一次 invocation 的 ADK 事件流并聚合回合终态。
func (h *Handler) consumeADKRun(
	ctx context.Context,
	r *runner.Runner,
	sessionID string,
	turn *adkTurn,
	cfg *adkagent.RunConfig,
) (*adkTurnResult, error) {
	for ev, err := range r.Run(ctx, adkAppName, sessionID, turn.inputContent(), *cfg) {
		if err != nil {
			if errors.Is(err, adkagent.ErrLLMCallsLimitExceeded) {
				// 轮数预算耗尽：模型调用数已等于 maxRounds（全部为工具轮），
				// 不再调用模型，固定文案强制收尾（与原 loop 语义一致）
				res := turn.result(sessionID)
				res.ForcedFinish = true
				return res, nil
			}
			return nil, err
		}
		if done := turn.consume(ev); done {
			break
		}
	}

	res := turn.result(sessionID)
	if res.Paused {
		return res, nil
	}
	res.Text = turn.lastText
	return res, nil
}

// result 把回合聚合状态收敛为终态（consumeADKRun 各返回点的公共字段唯一
// 拷贝点：轮数/过程消息/会话锚点；pending 非空即挂起终态，Text 由调用方
// 在自然收尾时另行补充）。
func (t *adkTurn) result(sessionID string) *adkTurnResult {
	res := &adkTurnResult{
		Rounds:        t.rounds,
		procMsgs:      t.procMsgs,
		SessionID:     sessionID,
		ConfirmCallID: t.confirmCallID,
		outcomeResult: t.outcomeResult,
	}
	if t.pending != nil {
		res.Paused = true
		res.Pause = t.pending
	}
	return res
}

// adkSessionService ADK 会话服务（agent_adk_sessions 集合格式由
// agent/adk 包定义，构造即用，无状态）。
func (h *Handler) adkSessionService() *adk.MongoSessionService {
	return adk.NewMongoSessionService(h.adkSess)
}

// cleanupSession 单轮临时会话用完即清（裁决见票 #108：对话权威历史长期由
// agent_chats 承载，agent_adk_sessions 只是单轮事件流运行时层，不做全量
// 存储切换——对外契约锁定优先于存储形态）。失败只记日志。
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

// inputContent 本回合的 runner 输入：新回合为本条用户消息；确认续跑为
// ADK 原生确认应答（对挂起轮 adk_request_confirmation 调用的 FunctionResponse，
// 框架据此重派原调用，见 resumeAnchor）。
func (t *adkTurn) inputContent() *genai.Content {
	if t.resume == nil {
		return genai.NewContentFromText(t.userText(), genai.RoleUser)
	}
	return &genai.Content{Role: genai.RoleUser, Parts: []*genai.Part{{
		FunctionResponse: &genai.FunctionResponse{
			ID:       t.resume.confirmCallID,
			Name:     toolconfirmation.FunctionCallName,
			Response: map[string]any{"confirmed": t.resume.confirmed},
		},
	}}}
}

// consume 消费一个 ADK 事件：返回 true 表示回合已到终态（挂起），消费方停止。
func (t *adkTurn) consume(ev *session.Event) bool {
	if ev == nil {
		return false
	}
	if isConfirmationRequestEvent(ev) {
		// 写工具挂起：记录确认请求调用 ID（确认续跑的应答锚点，随确认卡
		// 落库），事件流到此为终态
		for _, fc := range functionCallsOf(ev) {
			if fc.Name == toolconfirmation.FunctionCallName {
				t.confirmCallID = fc.ID
			}
		}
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
		if t.resume != nil {
			// 确认续跑回合（票 #107）：确认调用重派的执行/取消结果单独捕获
			// ——只落确认卡快照、不落 agent_chats（与原续跑语义一致，快照
			// 之外的对话重建由 ADK 会话承载）；确认应答本身的回显防御性跳过。
			var rest []*genai.FunctionResponse
			for _, fr := range frs {
				switch {
				case fr.Name == toolconfirmation.FunctionCallName:
				case fr.ID == t.resume.callID:
					t.outcomeResult = functionResponseText(fr)
				default:
					rest = append(rest, fr)
				}
			}
			frs = rest
			if len(frs) == 0 {
				return false
			}
		}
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
		// 工具调用轮：计 1 轮，assistant 消息（复述文本 + 调用）入库。
		// （确认续跑的框架重派不产独立调用事件，重派结果走上方 outcome 捕获。）
		t.rounds++
		t.lastText = contentText(ev.Content)
		t.lastCalls = toolCallsFromGenai(fcs)
		t.procMsgs = append(t.procMsgs, agent.Message{
			Role:      agent.RoleAssistant,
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
	if len(t.window) > 1 && t.window[1].Role == agent.RoleSystem {
		prefix = append(prefix, genai.NewContentFromText(t.window[1].Content, genai.Role(agent.RoleSystem)))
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
// 确认续跑（票 #107）：确认应答回灌后框架重派原调用，按用户决定执行
// （executeConfirmed，护栏与参数在挂起前已校验）或回灌取消文本。
func (t *adkTool) Run(ctx adkagent.Context, args any) (map[string]any, error) {
	raw, err := json.Marshal(args)
	if err != nil {
		return map[string]any{"error": "参数序列化失败：" + err.Error()}, nil
	}

	// 确认续跑的框架重派：ToolConfirmation 非空即本次调用带用户决定。
	if conf := ctx.ToolConfirmation(); conf != nil {
		if !conf.Confirmed {
			return map[string]any{"result": userCancelledWriteText}, nil
		}
		return toolResultToMap(t.turn.state.executeConfirmed(ctx, t.Name(), string(raw))), nil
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
	// 不再出卡，以「未执行」结果回灌；确认续跑时结果已随挂起轮会话保留
	// （协议配对完整，与原 loop 语义一致）。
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

// userCancelledWriteText 用户取消写操作的回灌文本（ADK 确认续跑的重派分支）。
const userCancelledWriteText = "用户取消了该操作，未执行。请自然收尾：简要说明已取消、数据未变更，不要再次发起同样的写操作。"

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
	case agent.RoleSystem, agent.RoleUser:
		return genai.NewContentFromText(m.Content, genai.Role(m.Role))
	case agent.RoleAssistant:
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
