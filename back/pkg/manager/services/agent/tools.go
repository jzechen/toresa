/**
 * @Time: 2026/12/14 16:30
 * @Author: jzechen
 * @File: tools.go
 * @Software: GoLand toresa
 */

package agent

// agent 工具集（spec §8，票 #13/#38/#87）：6 个业务端工具，管理端能力
// （终审/settings/review-queue/单文件下载）不进工具集（ADR-0001 边界）。
// 读工具直接执行；写工具一律先出示确认卡（pending_confirm），确认后才执行，
// 确认续跑经 ADK 原生 toolconfirmation（票 #107，见 adkturn.go）。护栏：
// 单条用户消息 ≤1 采集任务 + ≤1 批改造
//（图像与音频改造共用 refines 计数，#87），改造批 sourceIDs ≤ maxRefineSources；
// 轮数上限由 loop 层强制。

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/jzechen/toresa/pkg/manager/agent"
	"github.com/jzechen/toresa/pkg/manager/config"
	"github.com/jzechen/toresa/pkg/manager/contants"
	"github.com/jzechen/toresa/pkg/manager/dto"
	"github.com/jzechen/toresa/pkg/manager/generation"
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
	ToolCreateCollect      = "create_collect_task"
	ToolTriggerRefine      = "trigger_refinement"
	ToolTriggerAudioRefine = "trigger_audio_refinement"
	ToolTriggerVideoRefine = "trigger_video_refinement"
	ToolTriggerModelRefine = "trigger_model_refinement"
	ToolListSources        = "list_sources"
	ToolBrowseAssets       = "browse_assets"
	ToolMaterialDetail     = "get_material_detail"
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
				Description: "创建源素材采集任务：按素材类型（image/audio 走 Openverse，video 走 NASA/Internet Archive/Wikimedia Commons，model 走 Poly Haven）、关键词与许可范围检索并入库。" +
					"用户要采集音频（音乐/音效）、视频或 3D 模型时必须传入对应的 mediaType，不能省略（省略将按 image 采集）。" +
					"这是写操作，需要用户在确认卡上确认后才会真正执行。",
				Parameters: json.RawMessage(`{
					"type": "object",
					"required": ["keyword"],
					"properties": {
						"keyword": {"type": "string", "description": "检索关键词", "maxLength": 200},
						"mediaType": {"type": "string", "enum": ["image", "audio", "video", "model"],
							"description": "素材类型：image=图片（缺省）/ audio=音频（音乐/音效）/ video=视频 / model=3D 模型"},
						"source": {"type": "string", "enum": ["openverse", "nasa", "archive", "commons", "polyhaven"],
							"description": "专用来源（可选）：image/audio 仅 openverse；video 缺省 nasa，可选 nasa/archive/commons；model 仅 polyhaven"},
						"pages": {"type": "integer", "description": "采集页数 1~12，缺省 1"},
						"licenses": {"type": "array", "items": {"type": "string"},
							"description": "许可代码列表（by/by-sa/by-nc/cc0/pdm 等），缺省为商用安全集合；仅 image/audio 生效"}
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
				Name: ToolTriggerAudioRefine,
				Description: "对一批音频源素材（音乐/音效）触发音频改造（音频 Caption → 再生成/变换，变体进入待审）。" +
					"这是写操作，需要用户在确认卡上确认后才会真正执行。sourceIDs 可从 list_sources（mediaType=audio）结果获取；" +
					"改造所用的 caption/生成配置由系统按服务端设置解析，无需也无法在参数中指定。" +
					"TTS 语音克隆（文字转语音）暂不支持：用户需要配音/语音时，请如实说明该能力建设中，" +
					"并引导其通过业务端上传自有语音素材（上传后可用 list_sources 检索）。",
				Parameters: json.RawMessage(`{
					"type": "object",
					"required": ["sourceIDs"],
					"properties": {
						"sourceIDs": {"type": "array", "items": {"type": "string"},
							"description": "音频源素材 ID 列表"},
						"mode": {"type": "string", "enum": ["transform", "regeneration"],
							"description": "改造方式：transform=以源素材为底变换（缺省）/ regeneration=再生成"},
						"variantCount": {"type": "integer", "description": "每条源素材的变体数 4~8，缺省 4"}
					}
				}`),
			},
		},
		{
			Type: "function",
			Function: agent.ToolDefFunc{
				Name: ToolTriggerVideoRefine,
				Description: "对一批视频源素材触发视频改造（视频 Caption → 图生视频/文生视频，变体进入待审）。" +
					"这是写操作，需要用户在确认卡上确认后才会真正执行。sourceIDs 可从 list_sources（mediaType=video）结果获取；" +
					"改造所用的 caption/生成配置由系统按服务端设置解析，无需也无法在参数中指定。",
				Parameters: json.RawMessage(`{
					"type": "object",
					"required": ["sourceIDs"],
					"properties": {
						"sourceIDs": {"type": "array", "items": {"type": "string"},
							"description": "视频源素材 ID 列表"},
						"mode": {"type": "string", "enum": ["transform", "regeneration"],
							"description": "改造方式：transform=以源视频为底变换（缺省，保留源主体）/ regeneration=按 Caption 描述重新生成"},
						"variantCount": {"type": "integer", "description": "每条源素材的变体数 4~8，缺省 4"}
					}
				}`),
			},
		},
		{
			Type: "function",
			Function: agent.ToolDefFunc{
				Name: ToolTriggerModelRefine,
				Description: "对一批图片源素材触发 3D 改造（图生 3D：源图直接驱动生成网格模型，变体进入待审）。" +
					"这是写操作，需要用户在确认卡上确认后才会真正执行。sourceIDs 可从 list_sources（mediaType=image）结果获取；" +
					"改造所用的生成配置由系统按服务端设置解析，无需也无法在参数中指定。",
				Parameters: json.RawMessage(`{
					"type": "object",
					"required": ["sourceIDs"],
					"properties": {
						"sourceIDs": {"type": "array", "items": {"type": "string"},
							"description": "图片源素材 ID 列表（图生 3D 以图片为源）"},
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
			Call:    call,
			Summary: collectSummary(args),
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

	case ToolTriggerAudioRefine:
		// 护栏复用 refines 单轮计数（#77/#87：同为一次有成本改造任务，
		// 与图像改造合计 ≤1 批/轮）
		if s.refines >= 1 {
			return toolRefusal("单条消息最多发起 1 批改造任务，本轮已经发起过一次，不能再触发。请向用户说明并建议新起一条消息。")
		}
		args, reject := parseAudioRefineArgs(call.Function.Arguments, s.maxRefine)
		if reject != "" {
			return toolRefusal(reject)
		}
		// 音频 caption/生成 profile 由服务端按配置解析（不向模型暴露，#77）；
		// 链路未就绪时即时拒绝，不出确认卡（#62/#64 失败语义：不静默）
		if _, _, reject := s.h.resolveAudioProfiles(); reject != "" {
			return toolRefusal(reject)
		}
		s.refines++
		return agent.ToolOutcome{Pause: &agent.PendingWrite{
			Call:    call,
			Summary: audioRefineSummary(args),
		}}

	case ToolTriggerVideoRefine:
		// 护栏复用 refines 单轮计数（#74：同为一次有成本改造任务，与图像/
		// 音频改造合计 ≤1 批/轮）
		if s.refines >= 1 {
			return toolRefusal("单条消息最多发起 1 批改造任务，本轮已经发起过一次，不能再触发。请向用户说明并建议新起一条消息。")
		}
		args, reject := parseVideoRefineArgs(call.Function.Arguments, s.maxRefine)
		if reject != "" {
			return toolRefusal(reject)
		}
		// 视频 caption/生成 profile 由服务端按配置解析（不向模型暴露，#71）；
		// 链路未就绪时即时拒绝，不出确认卡（#62/#64 失败语义：不静默）
		if _, _, reject := s.h.resolveVideoProfiles(); reject != "" {
			return toolRefusal(reject)
		}
		s.refines++
		return agent.ToolOutcome{Pause: &agent.PendingWrite{
			Call:    call,
			Summary: videoRefineSummary(args),
		}}

	case ToolTriggerModelRefine:
		// 护栏复用 refines 单轮计数（#77/#87：同为一次有成本改造任务，
		// 与图像/音频改造合计 ≤1 批/轮）
		if s.refines >= 1 {
			return toolRefusal("单条消息最多发起 1 批改造任务，本轮已经发起过一次，不能再触发。请向用户说明并建议新起一条消息。")
		}
		args, reject := parseModelRefineArgs(call.Function.Arguments, s.maxRefine)
		if reject != "" {
			return toolRefusal(reject)
		}
		// 3D 生成 profile 由服务端按配置解析（不向模型暴露，#77）；
		// 链路未就绪时即时拒绝，不出确认卡（#62/#64 失败语义：不静默）
		if _, _, reject := s.h.resolveModelProfiles(); reject != "" {
			return toolRefusal(reject)
		}
		s.refines++
		return agent.ToolOutcome{Pause: &agent.PendingWrite{
			Call:    call,
			Summary: modelRefineSummary(args),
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

// executeConfirmed 执行已确认的写工具（确认卡流程：用户确认后，ADK 续跑
// 重派原调用时经 adkTool.Run 转调，见 adkturn.go）。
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
			MediaType: argsv.MediaType, Source: argsv.Source,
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

	case ToolTriggerAudioRefine:
		argsv, reject := parseAudioRefineArgs(args, s.maxRefine)
		if reject != "" {
			return "执行失败：" + reject
		}
		// 确认期间配置可能热更新（ADR-0006），执行时按当次快照解析 profile；
		// 解析失败以明确错误回灌，不静默（#62/#64）
		captionProfile, generateProfile, reject := s.h.resolveAudioProfiles()
		if reject != "" {
			return "执行失败：" + reject
		}
		rsp, err := s.h.material.TriggerRefinement(ctx, &dto.TriggerRefinementReq{
			SourceIDs:       argsv.SourceIDs,
			MediaType:       mdb.MediaTypeAudio,
			Mode:            argsv.Mode,
			CaptionProfile:  captionProfile,
			GenerateProfile: generateProfile,
			VariantCount:    argsv.VariantCount,
		})
		if err != nil {
			return writeFailure(err)
		}
		return marshalToolResult(rsp)

	case ToolTriggerVideoRefine:
		argsv, reject := parseVideoRefineArgs(args, s.maxRefine)
		if reject != "" {
			return "执行失败：" + reject
		}
		// 确认期间配置可能热更新（ADR-0006），执行时按当次快照解析 profile；
		// 解析失败以明确错误回灌，不静默（#62/#64）
		captionProfile, generateProfile, reject := s.h.resolveVideoProfiles()
		if reject != "" {
			return "执行失败：" + reject
		}
		rsp, err := s.h.material.TriggerRefinement(ctx, &dto.TriggerRefinementReq{
			SourceIDs:       argsv.SourceIDs,
			MediaType:       mdb.MediaTypeVideo,
			Mode:            argsv.Mode,
			CaptionProfile:  captionProfile,
			GenerateProfile: generateProfile,
			VariantCount:    argsv.VariantCount,
		})
		if err != nil {
			return writeFailure(err)
		}
		return marshalToolResult(rsp)

	case ToolTriggerModelRefine:
		argsv, reject := parseModelRefineArgs(args, s.maxRefine)
		if reject != "" {
			return "执行失败：" + reject
		}
		// 确认期间配置可能热更新（ADR-0006），执行时按当次快照解析 profile；
		// 解析失败以明确错误回灌，不静默（#62/#64）。3D 无 caption 腿（#75），
		// CaptionProfile 不下发
		_, generateProfile, reject := s.h.resolveModelProfiles()
		if reject != "" {
			return "执行失败：" + reject
		}
		rsp, err := s.h.material.TriggerRefinement(ctx, &dto.TriggerRefinementReq{
			SourceIDs:       argsv.SourceIDs,
			MediaType:       mdb.MediaTypeModel,
			Mode:            mdb.ModeTransform, // 图生 3D 只有变换一态（#71）
			GenerateProfile: generateProfile,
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
	Keyword   string   `json:"keyword"`
	MediaType string   `json:"mediaType"`
	Source    string   `json:"source"`
	Pages     int      `json:"pages"`
	Licenses  []string `json:"licenses"`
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
	if a.MediaType == "" {
		a.MediaType = mdb.MediaTypeImage // 历史行为：缺省图像
	}
	switch a.MediaType {
	case mdb.MediaTypeImage, mdb.MediaTypeAudio:
		if a.Source != "" && a.Source != mdb.CollectTaskTypeOpenverse {
			return a, fmt.Sprintf("mediaType=%s 仅支持 source=openverse（当前 %q）", a.MediaType, a.Source)
		}
		a.Source = "" // 由素材域缺省为 openverse，与 HTTP 接口一致
	case mdb.MediaTypeVideo:
		if a.Source == "" {
			a.Source = mdb.CollectTaskTypeNASA
		}
		switch a.Source {
		case mdb.CollectTaskTypeNASA, mdb.CollectTaskTypeArchive, mdb.CollectTaskTypeCommons:
		default:
			return a, fmt.Sprintf("video 仅支持 source=nasa/archive/commons（当前 %q）", a.Source)
		}
	case mdb.MediaTypeModel:
		if a.Source != "" && a.Source != mdb.CollectTaskTypePolyHaven {
			return a, fmt.Sprintf("model 仅支持 source=polyhaven（当前 %q）", a.Source)
		}
		a.Source = mdb.CollectTaskTypePolyHaven
	default:
		return a, fmt.Sprintf("mediaType 仅支持 image/audio/video/model（当前 %q）", a.MediaType)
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

// collectSummary 采集确认卡摘要：媒体类型/来源/关键词/页数必显，
// 许可范围仅 image/audio（Openverse）展示，避免专用源任务误标许可范围。
func collectSummary(args collectArgs) string {
	label := args.MediaType
	switch args.MediaType {
	case mdb.MediaTypeImage:
		label = "图片"
	case mdb.MediaTypeAudio:
		label = "音频"
	case mdb.MediaTypeVideo:
		label = "视频"
	case mdb.MediaTypeModel:
		label = "3D 模型"
	}
	if args.MediaType == mdb.MediaTypeImage || args.MediaType == mdb.MediaTypeAudio {
		return fmt.Sprintf("创建采集任务：媒体类型：%s，关键词「%s」，%d 页，许可范围 %s",
			label, args.Keyword, args.Pages, strings.Join(args.Licenses, "、"))
	}
	return fmt.Sprintf("创建采集任务：媒体类型：%s，来源：%s，关键词「%s」，%d 页",
		label, args.Source, args.Keyword, args.Pages)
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

// audioRefineArgs 音频改造工具参数（#87）：不暴露 profile，服务端解析。
type audioRefineArgs struct {
	SourceIDs    []string
	Mode         string
	VariantCount int
}

func parseAudioRefineArgs(raw string, maxSources int) (audioRefineArgs, string) {
	var rawArgs struct {
		SourceIDs    []string `json:"sourceIDs"`
		Mode         string   `json:"mode"`
		VariantCount int      `json:"variantCount"`
	}
	if err := strictUnmarshal(raw, &rawArgs); err != nil {
		return audioRefineArgs{}, "参数不是合法 JSON 对象：" + err.Error()
	}
	if len(rawArgs.SourceIDs) == 0 {
		return audioRefineArgs{}, "缺少 sourceIDs（源素材 ID 列表）参数"
	}
	if maxSources > 0 && len(rawArgs.SourceIDs) > maxSources {
		return audioRefineArgs{}, fmt.Sprintf("单批改造最多 %d 条源素材（当前 %d 条），请拆分批次", maxSources, len(rawArgs.SourceIDs))
	}
	out := audioRefineArgs{
		SourceIDs:    rawArgs.SourceIDs,
		Mode:         firstNonEmpty(rawArgs.Mode, mdb.ModeTransform),
		VariantCount: rawArgs.VariantCount,
	}
	if out.Mode != mdb.ModeTransform && out.Mode != mdb.ModeRegeneration {
		return out, fmt.Sprintf("mode 仅支持 transform/regeneration（当前 %q）", out.Mode)
	}
	if out.VariantCount == 0 {
		out.VariantCount = 4
	}
	if out.VariantCount < 4 || out.VariantCount > 8 {
		return out, fmt.Sprintf("variantCount 超出范围 4~8（当前 %d）", out.VariantCount)
	}
	return out, ""
}

// modelRefineArgs 3D 改造工具参数（#75）：不暴露 profile，服务端解析；
// 图生 3D 只有 transform 一态（#71），工具面不设 mode 参数。
type modelRefineArgs struct {
	SourceIDs    []string
	VariantCount int
}

func parseModelRefineArgs(raw string, maxSources int) (modelRefineArgs, string) {
	var rawArgs struct {
		SourceIDs    []string `json:"sourceIDs"`
		VariantCount int      `json:"variantCount"`
	}
	if err := strictUnmarshal(raw, &rawArgs); err != nil {
		return modelRefineArgs{}, "参数不是合法 JSON 对象：" + err.Error()
	}
	if len(rawArgs.SourceIDs) == 0 {
		return modelRefineArgs{}, "缺少 sourceIDs（源素材 ID 列表）参数"
	}
	if maxSources > 0 && len(rawArgs.SourceIDs) > maxSources {
		return modelRefineArgs{}, fmt.Sprintf("单批改造最多 %d 条源素材（当前 %d 条），请拆分批次", maxSources, len(rawArgs.SourceIDs))
	}
	out := modelRefineArgs{
		SourceIDs:    rawArgs.SourceIDs,
		VariantCount: rawArgs.VariantCount,
	}
	if out.VariantCount == 0 {
		out.VariantCount = 4
	}
	if out.VariantCount < 4 || out.VariantCount > 8 {
		return out, fmt.Sprintf("variantCount 超出范围 4~8（当前 %d）", out.VariantCount)
	}
	return out, ""
}

// modelRefineSummary 3D 改造确认卡 Summary（与 audioRefineSummary 同一契约：
// 媒体类型/改造方式/变体数/源素材数，不含 profile 信息）。
func modelRefineSummary(args modelRefineArgs) string {
	return fmt.Sprintf("对 %d 条图片源素材触发 3D 改造（图生 3D，每条 %d 个变体）",
		len(args.SourceIDs), args.VariantCount)
}

// audioModeText 改造方式的确认卡展示文本（#61：变换优先为缺省）。
func audioModeText(mode string) string {
	if mode == mdb.ModeRegeneration {
		return "再生成(regeneration)"
	}
	return "变换(transform)"
}

// videoRefineArgs 视频改造工具参数（#74）：不暴露 profile，服务端解析。
type videoRefineArgs struct {
	SourceIDs    []string
	Mode         string
	VariantCount int
}

func parseVideoRefineArgs(raw string, maxSources int) (videoRefineArgs, string) {
	var rawArgs struct {
		SourceIDs    []string `json:"sourceIDs"`
		Mode         string   `json:"mode"`
		VariantCount int      `json:"variantCount"`
	}
	if err := strictUnmarshal(raw, &rawArgs); err != nil {
		return videoRefineArgs{}, "参数不是合法 JSON 对象：" + err.Error()
	}
	if len(rawArgs.SourceIDs) == 0 {
		return videoRefineArgs{}, "缺少 sourceIDs（源素材 ID 列表）参数"
	}
	if maxSources > 0 && len(rawArgs.SourceIDs) > maxSources {
		return videoRefineArgs{}, fmt.Sprintf("单批改造最多 %d 条源素材（当前 %d 条），请拆分批次", maxSources, len(rawArgs.SourceIDs))
	}
	out := videoRefineArgs{
		SourceIDs:    rawArgs.SourceIDs,
		Mode:         firstNonEmpty(rawArgs.Mode, mdb.ModeTransform),
		VariantCount: rawArgs.VariantCount,
	}
	if out.Mode != mdb.ModeTransform && out.Mode != mdb.ModeRegeneration {
		return out, fmt.Sprintf("mode 仅支持 transform/regeneration（当前 %q）", out.Mode)
	}
	if out.VariantCount == 0 {
		out.VariantCount = 4
	}
	if out.VariantCount < 4 || out.VariantCount > 8 {
		return out, fmt.Sprintf("variantCount 超出范围 4~8（当前 %d）", out.VariantCount)
	}
	return out, ""
}

// videoRefineSummary 视频改造确认卡 Summary（#74 契约：含媒体类型/改造方式/
// 变体数/源素材数四要素；不含 profile 信息，profile 不向用户参数面暴露）。
func videoRefineSummary(args videoRefineArgs) string {
	return fmt.Sprintf("对 %d 条源素材触发视频改造（媒体类型：视频，改造方式：%s，每条 %d 个变体）",
		len(args.SourceIDs), audioModeText(args.Mode), args.VariantCount)
}

// audioRefineSummary 音频改造确认卡 Summary（#87 契约：含媒体类型/改造方式/
// 变体数/源素材数四要素；不含 profile 信息，profile 不向用户参数面暴露）。
func audioRefineSummary(args audioRefineArgs) string {
	return fmt.Sprintf("对 %d 条源素材触发音频改造（媒体类型：音频，改造方式：%s，每条 %d 个变体）",
		len(args.SourceIDs), audioModeText(args.Mode), args.VariantCount)
}

// resolveAudioProfiles 按配置解析音频改造使用的 caption/generate profile
// （#77 设计定稿：不向 LLM 暴露 profile，服务端解析）。第三个返回值非空
// 表示链路未就绪/配置缺失，调用方以明确错误即时拒绝，不静默（#62/#64）。
//
// 解析规则（#80/#82）：caption 取第一个 audio-caption 型 profile（云端 omni）；
// generate 取第一个 ace-step 型 generate profile——当前唯一具备音频生成能力
// 的 Adapter，t2a 再生成与 a2a 变换（transform）都由它承担，两模式同选；
// 未来出现仅 t2a 的音频 Adapter 时再按 mode 区分（transform 场景下生成端
// 必须支持 a2a，TriggerRefinement 触发时还有能力断言兜底，#82）。
// 生成端能力缺失（配了生图型 profile 等）不在本层重复校验：触发侧
// TriggerRefinement 按同一缝隙校验并拒绝，本层只负责选名。
func (h *Handler) resolveAudioProfiles() (captionProfile, generateProfile, reject string) {
	snap := h.conf.GenerationSnapshot()
	caption := audioProfileOf(snap.Profiles, config.ProviderTypeAudioCaption)
	if caption == "" {
		return "", "", "音频改造链路未就绪：未配置 audio-caption 型 profile（请先在服务端设置中配置），暂时无法触发音频改造"
	}
	generate := ""
	for i := range snap.Profiles {
		p := &snap.Profiles[i]
		if p.Type == config.ProviderTypeGenerate && p.Adapter == generation.AdapterNameACEStep {
			generate = p.Name
			break
		}
	}
	if generate == "" {
		return "", "", "音频改造链路未就绪：未配置 ace-step 型生成 profile（请先在服务端设置中配置），暂时无法触发音频改造"
	}
	return caption, generate, ""
}

// resolveModelProfiles 按配置解析 3D 改造使用的 generate profile（#75，
// #77 同一纪律：不向 LLM 暴露 profile，服务端解析）。返回值元组与
// resolveAudioProfiles/resolveVideoProfiles 同序（captionProfile,
// generateProfile, reject）：caption 位预留（3D 无 caption 腿，恒为空）。
// 第三个返回值非空表示链路未就绪/配置缺失，调用方以明确错误
// 即时拒绝，不静默（#62/#64）。
//
// 解析规则：generate 取第一个 comfyui 型 generate profile——当前唯一具备
// 图生 3D 能力（ModelGenerator）的 Adapter；能力缺失（配了生图型 OpenAI
// 兼容 profile 等）不在本层重复校验：触发侧 TriggerRefinement 按同一缝隙
// 校验并拒绝（触发即拒，#75），本层只负责选名。
func (h *Handler) resolveModelProfiles() (captionProfile, generateProfile, reject string) {
	snap := h.conf.GenerationSnapshot()
	for i := range snap.Profiles {
		p := &snap.Profiles[i]
		if p.Type == config.ProviderTypeGenerate && p.Adapter == generation.AdapterNameComfyUI {
			return "", p.Name, ""
		}
	}
	return "", "", "3D 改造链路未就绪：未配置 comfyui 型生成 profile（请先在服务端设置中配置），暂时无法触发 3D 改造"
}

// resolveVideoProfiles 按配置解析视频改造使用的 caption/generate profile
// （#74：不向 LLM 暴露 profile，服务端解析）。第三个返回值非空表示链路
// 未就绪/配置缺失，调用方以明确错误即时拒绝，不静默（#62/#64）。
//
// 解析规则（#71）：caption 取第一个 video-caption 型 profile（云端 vl）；
// generate 取第一个 comfyui 型 generate profile——当前唯一具备视频生成能力
// 的 Adapter（t2v 再生成与 i2v 变换都由它承担，两模式同选）。注意 comfyui
// Adapter 同时服务生图/视频/3D（ADR-0010 同实例），profile 级无法静态区分
// 图文 workflow 与视频 workflow——多 comfyui profile 共存时按配置顺序取第
// 一个，视频 profile 应配置在先生（服务端设置注释同步说明）。
// 生成端能力缺失不在本层重复校验：触发侧 TriggerRefinement 按同一缝隙校验
// 并拒绝，本层只负责选名。
func (h *Handler) resolveVideoProfiles() (captionProfile, generateProfile, reject string) {
	snap := h.conf.GenerationSnapshot()
	caption := audioProfileOf(snap.Profiles, config.ProviderTypeVideoCaption)
	if caption == "" {
		return "", "", "视频改造链路未就绪：未配置 video-caption 型 profile（请先在服务端设置中配置），暂时无法触发视频改造"
	}
	generate := ""
	for i := range snap.Profiles {
		p := &snap.Profiles[i]
		if p.Type == config.ProviderTypeGenerate && p.Adapter == generation.AdapterNameComfyUI {
			generate = p.Name
			break
		}
	}
	if generate == "" {
		return "", "", "视频改造链路未就绪：未配置 comfyui 型生成 profile（请先在服务端设置中配置），暂时无法触发视频改造"
	}
	return caption, generate, ""
}

// audioProfileOf 取第一个指定类型的 profile 名。
func audioProfileOf(profiles []config.ProviderProfile, typ string) string {
	for i := range profiles {
		if profiles[i].Type == typ {
			return profiles[i].Name
		}
	}
	return ""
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

// confirmAdkAnchor 确认卡的 ADK 续跑锚点：挂起轮 ADK 会话、确认应答回灌
// 锚点与快照窗口长度，随确认卡落库（确认续跑以原生确认应答回灌挂起轮的
// ADK 会话，见 ResolveConfirm / adkturn.go 的 resumeAnchor）。
type confirmAdkAnchor struct {
	// sessionID 挂起轮 ADK 会话（确认续跑复用）
	sessionID string
	// confirmCallID 挂起时 adk_request_confirmation 调用的 ID（应答锚点）
	confirmCallID string
	// windowLen 快照中对话窗口的长度（续跑还原窗口切片用）
	windowLen int
}

// saveConfirm 落库待确认写工具调用，返回 confirmID（ADK 续跑锚点 anchor
// 随卡保存）。
func (h *Handler) saveConfirm(ctx context.Context, chatID string, pause *agent.PendingWrite, msgs []agent.Message, state *turnState, roundsUsed int, anchor confirmAdkAnchor) (string, error) {
	now := time.Now()
	doc := mdb.AgentConfirm{
		Id_:              primitive.NewObjectID().Hex(),
		ChatID:           chatID,
		Tool:             pause.Call.Function.Name,
		Args:             pause.Call.Function.Arguments,
		Summary:          pause.Summary,
		CallID:           pause.Call.ID,
		Messages:         agentMsgsToMdb(msgs, now),
		ToolNames:        toolNames(),
		AdkSessionID:     anchor.sessionID,
		AdkConfirmCallID: anchor.confirmCallID,
		WindowLen:        anchor.windowLen,
		CollectsUsed:     state.collects,
		RefinesUsed:      state.refines,
		RoundsUsed:       roundsUsed,
		Status:           mdb.AgentConfirmPending,
		CreatedAt:        now,
		ExpiresAt:        now.Add(contants.AgentConfirmTTL),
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
