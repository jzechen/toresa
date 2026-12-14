/**
 * @Time: 2026/12/14 16:30
 * @Author: jzechen
 * @File: tools.go
 * @Software: GoLand toresa
 */

package agent

// agent 工具集（spec §8，票 #13/#38）：5 个业务端工具，管理端能力
// （终审/settings/review-queue/单文件下载）不进工具集（ADR-0001 边界）。
// 读工具直接执行；写工具一律先出示确认卡（pending_confirm），确认后才执行，
// 结果回灌 loop 续跑。护栏：单条用户消息 ≤1 采集任务 + ≤1 批改造，
// 改造批 sourceIDs ≤ maxRefineSources；轮数上限由 loop 层强制。

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/jzechen/toresa/pkg/manager/agent"
	"github.com/jzechen/toresa/pkg/manager/contants"
	"github.com/jzechen/toresa/pkg/manager/dto"
	"github.com/jzechen/toresa/pkg/manager/mdb"
	"github.com/jzechen/toresa/pkg/manager/utils/errcode"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
	"k8s.io/klog/v2"
)

// 工具名（与 spec §8 工具表一一对应）
const (
	ToolCreateCollect  = "create_collect_task"
	ToolTriggerRefine  = "trigger_refinement"
	ToolListSources    = "list_sources"
	ToolBrowseAssets   = "browse_assets"
	ToolMaterialDetail = "get_material_detail"
)

// 读工具结果里列表的默认/上限条数（控制回灌 token 量）
const (
	toolListDefaultLimit = 20
	toolListMaxLimit     = 50
)

// ToolDefs 工具声明（随请求发给模型）。
func ToolDefs() []agent.ToolDef {
	return []agent.ToolDef{
		{
			Type: "function",
			Function: agent.ToolDefFunc{
				Name: ToolCreateCollect,
				Description: "创建源素材采集任务：按关键词与许可范围从 Openverse 检索并入库。" +
					"这是写操作，需要用户在确认卡上确认后才会真正执行。",
				Parameters: json.RawMessage(`{
					"type": "object",
					"required": ["keyword"],
					"properties": {
						"keyword": {"type": "string", "description": "检索关键词", "maxLength": 200},
						"pages": {"type": "integer", "description": "采集页数 1~12，缺省 1"},
						"licenses": {"type": "array", "items": {"type": "string"},
							"description": "许可代码列表（by/by-sa/by-nc/cc0/pdm 等），缺省为商用安全集合"}
					}
				}`),
			},
		},
		{
			Type: "function",
			Function: agent.ToolDefFunc{
				Name: ToolTriggerRefine,
				Description: "对一批已采集的源素材触发改造（Caption → 再生成，变体进入待审）。" +
					"这是写操作，需要用户在确认卡上确认后才会真正执行。sourceIDs 可从 list_sources 结果获取。",
				Parameters: json.RawMessage(`{
					"type": "object",
					"required": ["sourceIDs"],
					"properties": {
						"sourceIDs": {"type": "array", "items": {"type": "string"},
							"description": "源素材 ID 列表"},
						"captionProfile": {"type": "string", "description": "Caption 配置 Profile 名，缺省 vlm-caption"},
						"generateProfile": {"type": "string", "description": "生图配置 Profile 名，缺省 image-gen"},
						"variantCount": {"type": "integer", "description": "每条源素材的变体数 4~8，缺省 4"}
					}
				}`),
			},
		},
		{
			Type: "function",
			Function: agent.ToolDefFunc{
				Name:        ToolListSources,
				Description: "分页列出源素材（可按关键词/状态/采集任务/媒体类型筛选），用于查询采集结果与素材状态。",
				Parameters: json.RawMessage(`{
					"type": "object",
					"properties": {
						"keyword": {"type": "string", "description": "标题/关键词模糊匹配"},
						"status": {"type": "string", "enum": ["collected", "refining", "pending_review"]},
						"taskID": {"type": "string", "description": "按采集任务筛选"},
						"mediaType": {"type": "string"},
						"offset": {"type": "integer"},
						"limit": {"type": "integer", "description": "缺省 20，最大 50"}
					}
				}`),
			},
		},
		{
			Type: "function",
			Function: agent.ToolDefFunc{
				Name:        ToolBrowseAssets,
				Description: "分页浏览已上架素材（可按关键词/媒体类型/许可筛选，按时间/评分排序）。",
				Parameters: json.RawMessage(`{
					"type": "object",
					"properties": {
						"keyword": {"type": "string", "description": "prompt/标题模糊匹配"},
						"mediaType": {"type": "string"},
						"license": {"type": "string", "description": "许可代码，多值逗号分隔"},
						"sortBy": {"type": "string", "enum": ["createdAt", "score"]},
						"order": {"type": "string", "enum": ["asc", "desc"]},
						"offset": {"type": "integer"},
						"limit": {"type": "integer", "description": "缺省 20，最大 50"}
					}
				}`),
			},
		},
		{
			Type: "function",
			Function: agent.ToolDefFunc{
				Name:        ToolMaterialDetail,
				Description: "查询单条源素材的全过程详情：源素材属性、采集任务、改造任务与全部变体（含状态与生成参数）。",
				Parameters: json.RawMessage(`{
					"type": "object",
					"required": ["sourceID"],
					"properties": {
						"sourceID": {"type": "string", "description": "源素材 ID"}
					}
				}`),
			},
		},
	}
}

// turnState 单条用户消息回合内的写护栏计数（spec §8：≤1 采集 + ≤1 批改造）。
// 同一回合内经确认续跑后仍然生效（计数随确认卡持久化）。
type turnState struct {
	h         *Handler
	maxRefine int
	collects  int
	refines   int
}

// dispatch loop 的工具执行器：读工具直接执行；写工具做护栏与参数校验后
// 上报 Pause（等待确认卡），不执行。
func (s *turnState) dispatch(ctx context.Context, call agent.ToolCall) agent.ToolOutcome {
	switch call.Function.Name {
	case ToolCreateCollect:
		if s.collects >= 1 {
			return toolRefusal("单条消息最多创建 1 个采集任务，本轮已经发起过一次，不能再创建。请向用户说明并建议新起一条消息。")
		}
		args, reject := parseCollectArgs(call.Function.Arguments)
		if reject != "" {
			return toolRefusal(reject)
		}
		s.collects++
		return agent.ToolOutcome{Pause: &agent.PendingWrite{
			Call: call,
			Summary: fmt.Sprintf("创建采集任务：关键词「%s」，%d 页，许可范围 %s",
				args.Keyword, args.Pages, strings.Join(args.Licenses, "、")),
		}}

	case ToolTriggerRefine:
		if s.refines >= 1 {
			return toolRefusal("单条消息最多发起 1 批改造任务，本轮已经发起过一次，不能再触发。请向用户说明并建议新起一条消息。")
		}
		args, reject := parseRefineArgs(call.Function.Arguments, s.maxRefine)
		if reject != "" {
			return toolRefusal(reject)
		}
		s.refines++
		return agent.ToolOutcome{Pause: &agent.PendingWrite{
			Call: call,
			Summary: fmt.Sprintf("对 %d 条源素材触发改造（Caption: %s，生成: %s，每条 %d 个变体）",
				len(args.SourceIDs), args.CaptionProfile, args.GenerateProfile, args.VariantCount),
		}}

	case ToolListSources:
		var args struct {
			Keyword   string `json:"keyword"`
			Status    string `json:"status"`
			TaskID    string `json:"taskID"`
			MediaType string `json:"mediaType"`
			Offset    int64  `json:"offset"`
			Limit     int    `json:"limit"`
		}
		if err := strictUnmarshal(call.Function.Arguments, &args); err != nil {
			return toolRefusal("参数不是合法 JSON 对象：" + err.Error())
		}
		rsp, err := s.h.material.ListSourceMaterials(ctx, &dto.ListSourceMaterialsReq{
			Keyword: args.Keyword, Status: args.Status, TaskID: args.TaskID,
			MediaType: args.MediaType, Offset: args.Offset,
			Limit: clampListLimit(args.Limit),
		})
		return toolResult(rsp, err)

	case ToolBrowseAssets:
		var args struct {
			Keyword   string `json:"keyword"`
			MediaType string `json:"mediaType"`
			License   string `json:"license"`
			SortBy    string `json:"sortBy"`
			Order     string `json:"order"`
			Offset    int64  `json:"offset"`
			Limit     int    `json:"limit"`
		}
		if err := strictUnmarshal(call.Function.Arguments, &args); err != nil {
			return toolRefusal("参数不是合法 JSON 对象：" + err.Error())
		}
		rsp, err := s.h.material.BrowseAssets(ctx, &dto.BrowseAssetsReq{
			Keyword: args.Keyword, MediaType: args.MediaType, Licenses: args.License,
			SortBy: args.SortBy, Order: args.Order, Offset: args.Offset,
			Limit: clampListLimit(args.Limit),
		})
		return toolResult(rsp, err)

	case ToolMaterialDetail:
		var args struct {
			SourceID string `json:"sourceID"`
		}
		if err := strictUnmarshal(call.Function.Arguments, &args); err != nil {
			return toolRefusal("参数不是合法 JSON 对象：" + err.Error())
		}
		if args.SourceID == "" {
			return toolRefusal("缺少 sourceID 参数")
		}
		rsp, err := s.h.material.GetMaterialTrace(ctx, &dto.GetMaterialTraceReq{SourceID: args.SourceID})
		return toolResult(rsp, err)

	default:
		return toolRefusal(fmt.Sprintf("未知工具 %q", call.Function.Name))
	}
}

// executeConfirmed 执行已确认的写工具（确认卡流程：用户点确认后调用）。
// 参数与护栏在暂停前已校验过，这里只做真正执行；失败以文本结果回灌，
// 由模型向用户转述。
func (s *turnState) executeConfirmed(ctx context.Context, tool, args string) string {
	switch tool {
	case ToolCreateCollect:
		argsv, reject := parseCollectArgs(args)
		if reject != "" {
			return "执行失败：" + reject
		}
		rsp, err := s.h.material.CreateCollectTask(ctx, &dto.CreateCollectTaskReq{
			Keyword: argsv.Keyword, Pages: argsv.Pages, Licenses: argsv.Licenses,
		})
		if err != nil {
			return writeFailure(err)
		}
		return marshalToolResult(rsp)

	case ToolTriggerRefine:
		argsv, reject := parseRefineArgs(args, s.maxRefine)
		if reject != "" {
			return "执行失败：" + reject
		}
		rsp, err := s.h.material.TriggerRefinement(ctx, &dto.TriggerRefinementReq{
			SourceIDs:       argsv.SourceIDs,
			CaptionProfile:  argsv.CaptionProfile,
			GenerateProfile: argsv.GenerateProfile,
			VariantCount:    argsv.VariantCount,
		})
		if err != nil {
			return writeFailure(err)
		}
		return marshalToolResult(rsp)

	default:
		return "执行失败：未知写工具 " + tool
	}
}

// ---- 参数解析与校验 ----

type collectArgs struct {
	Keyword  string   `json:"keyword"`
	Pages    int      `json:"pages"`
	Licenses []string `json:"licenses"`
}

func parseCollectArgs(raw string) (collectArgs, string) {
	var a collectArgs
	if err := strictUnmarshal(raw, &a); err != nil {
		return a, "参数不是合法 JSON 对象：" + err.Error()
	}
	if strings.TrimSpace(a.Keyword) == "" {
		return a, "缺少 keyword（检索关键词）参数"
	}
	if len([]rune(a.Keyword)) > 200 {
		return a, "keyword 过长（上限 200 字符）"
	}
	if a.Pages == 0 {
		a.Pages = 1
	}
	if a.Pages < 1 || a.Pages > 12 {
		return a, fmt.Sprintf("pages 超出范围 1~12（当前 %d）", a.Pages)
	}
	if len(a.Licenses) == 0 {
		a.Licenses = contants.DefaultOpenverseLicenses
	}
	return a, ""
}

type refineArgs struct {
	SourceIDs       []string
	CaptionProfile  string
	GenerateProfile string
	VariantCount    int
}

func parseRefineArgs(raw string, maxSources int) (refineArgs, string) {
	var rawArgs struct {
		SourceIDs       []string `json:"sourceIDs"`
		CaptionProfile  string   `json:"captionProfile"`
		GenerateProfile string   `json:"generateProfile"`
		VariantCount    int      `json:"variantCount"`
	}
	if err := strictUnmarshal(raw, &rawArgs); err != nil {
		return refineArgs{}, "参数不是合法 JSON 对象：" + err.Error()
	}
	if len(rawArgs.SourceIDs) == 0 {
		return refineArgs{}, "缺少 sourceIDs（源素材 ID 列表）参数"
	}
	if maxSources > 0 && len(rawArgs.SourceIDs) > maxSources {
		return refineArgs{}, fmt.Sprintf("单批改造最多 %d 条源素材（当前 %d 条），请拆分批次", maxSources, len(rawArgs.SourceIDs))
	}
	out := refineArgs{
		SourceIDs:       rawArgs.SourceIDs,
		CaptionProfile:  firstNonEmpty(rawArgs.CaptionProfile, "vlm-caption"),
		GenerateProfile: firstNonEmpty(rawArgs.GenerateProfile, "image-gen"),
		VariantCount:    rawArgs.VariantCount,
	}
	if out.VariantCount == 0 {
		out.VariantCount = 4
	}
	if out.VariantCount < 4 || out.VariantCount > 8 {
		return out, fmt.Sprintf("variantCount 超出范围 4~8（当前 %d）", out.VariantCount)
	}
	return out, ""
}

// strictUnmarshal 解析工具参数（必须是 JSON 对象）。
func strictUnmarshal(raw string, v interface{}) error {
	if !json.Valid([]byte(raw)) {
		return fmt.Errorf("arguments 非法 JSON: %q", raw)
	}
	return json.Unmarshal([]byte(raw), v)
}

// toolRefusal 护栏/参数拒绝：以工具结果文本回灌，模型据此向用户说明。
func toolRefusal(msg string) agent.ToolOutcome {
	return agent.ToolOutcome{Result: "操作被拒绝：" + msg}
}

// writeFailure 写工具执行失败的回灌文本。
func writeFailure(err error) string {
	return "执行失败：" + err.Error() + "。请如实向用户说明失败原因，不要编造执行结果。"
}

// toolResult 读工具结果回灌：成功序列化响应，失败转述错误。
func toolResult(rsp interface{}, err error) agent.ToolOutcome {
	if err != nil {
		return agent.ToolOutcome{Result: "查询失败：" + err.Error() + "。请如实向用户说明。"}
	}
	return agent.ToolOutcome{Result: marshalToolResult(rsp)}
}

func marshalToolResult(v interface{}) string {
	raw, err := json.Marshal(v)
	if err != nil {
		return `{"error":"result marshal failed"}`
	}
	return string(raw)
}

func clampListLimit(limit int) int {
	if limit <= 0 {
		return toolListDefaultLimit
	}
	if limit > toolListMaxLimit {
		return toolListMaxLimit
	}
	return limit
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// ---- 确认卡持久化（agent_confirms）----

// saveConfirm 落库待确认写工具调用，返回 confirmID。
func (h *Handler) saveConfirm(ctx context.Context, chatID string, pause *agent.PendingWrite, msgs []agent.Message, state *turnState, roundsUsed int) (string, error) {
	now := time.Now()
	doc := mdb.AgentConfirm{
		Id_:          primitive.NewObjectID().Hex(),
		ChatID:       chatID,
		Tool:         pause.Call.Function.Name,
		Args:         pause.Call.Function.Arguments,
		Summary:      pause.Summary,
		CallID:       pause.Call.ID,
		Messages:     agentMsgsToMdb(msgs, now),
		ToolNames:    toolNames(),
		CollectsUsed: state.collects,
		RefinesUsed:  state.refines,
		RoundsUsed:   roundsUsed,
		Status:       mdb.AgentConfirmPending,
		CreatedAt:    now,
		ExpiresAt:    now.Add(contants.AgentConfirmTTL),
	}
	if _, err := h.confirms.InsertOne(ctx, doc); err != nil {
		return "", fmt.Errorf("save agent confirm failed with %w", err)
	}
	return doc.Id_, nil
}

// claimConfirm 原子领取待确认卡：pending → done（防并发/重复提交）。
// 不存在或已被处理返回 NotFound；已过期返回 InvalidArgument（过期拒绝，spec §8）。
func (h *Handler) claimConfirm(ctx context.Context, chatID, confirmID string) (*mdb.AgentConfirm, error) {
	var doc mdb.AgentConfirm
	err := h.confirms.FindOneAndUpdate(ctx,
		bson.D{
			{Key: "_id", Value: confirmID},
			{Key: "chat_id", Value: chatID},
			{Key: "status", Value: mdb.AgentConfirmPending},
		},
		bson.D{{Key: "$set", Value: bson.D{{Key: "status", Value: mdb.AgentConfirmDone}}}},
	).Decode(&doc)
	if err == mongo.ErrNoDocuments {
		return nil, errcode.NotFound
	}
	if err != nil {
		return nil, fmt.Errorf("claim agent confirm failed with %w", err)
	}
	if time.Now().After(doc.ExpiresAt) {
		return nil, errcode.ConfirmExpired
	}
	return &doc, nil
}

// ensureConfirmIndexes 确认卡过期 TTL 索引（到期后台清理，解析时另有显式校验）。
func (h *Handler) ensureConfirmIndexes() {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, err := h.confirms.Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys:    bson.D{{Key: "expires_at", Value: 1}},
		Options: options.Index().SetExpireAfterSeconds(0),
	})
	if err != nil {
		klog.Fatalf("create agent_confirms ttl index failed with %v", err)
	}
}

func toolNames() []string {
	defs := ToolDefs()
	names := make([]string, 0, len(defs))
	for _, d := range defs {
		names = append(names, d.Function.Name)
	}
	return names
}
