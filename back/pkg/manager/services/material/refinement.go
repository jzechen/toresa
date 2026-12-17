/**
 * @Time: 2026/12/11 16:00
 * @Author: jzechen
 * @File: refinement.go
 * @Software: GoLand toresa
 */

package material

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/jzechen/toresa/pkg/manager/config"
	"github.com/jzechen/toresa/pkg/manager/contants"
	"github.com/jzechen/toresa/pkg/manager/dto"
	"github.com/jzechen/toresa/pkg/manager/generation"
	"github.com/jzechen/toresa/pkg/manager/mdb"
	"github.com/jzechen/toresa/pkg/manager/screening"
	"github.com/jzechen/toresa/pkg/manager/utils/errcode"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
	"k8s.io/klog/v2"
)

// captionPrompt 特征描述指令（ADR-0003：Caption 是再生成的驱动输入）。
const captionPrompt = "请描述这张图片的主体、构图、风格与色调，" +
	"输出一段可直接用于文生图模型的中文描述，不要包含图片中的人物身份信息。"

// audioCaptionPrompt 音频特征描述指令（#80，云端 omni）：描述主体/风格/情绪，
// 与 captionPrompt 同位（Caption 驱动生成 prompt），不含人物身份信息。
// t2a 再生成（ace-step）使用。
const audioCaptionPrompt = "请描述这段音频的主体、风格与情绪，" +
	"输出一段可直接用于文生音乐/音效模型的中文描述，不要包含音频中的人物身份信息。"

// transcriptionPrompt 逐字转写指令（#83 语音克隆链路的 caption 腿）：与
// audioCaptionPrompt 同一 audio-caption profile 类型、prompt 不同（#61 第 4
// 条：TTS 源的 caption 语义 = 转写）。转写文本存源素材 Caption（GLOSSARY
// 「转写」），同时是克隆输出内容与查重参照——只要求转写文本本身，不要任何
// 说明性前后缀，保证 text/prompt_text 下发内容干净。
const transcriptionPrompt = "请逐字转写这段音频中的语音内容，" +
	"只输出转写出的文本本身，不要输出任何说明、标注或额外符号。"

// videoCaptionPrompt 视频特征描述指令（#74，云端 vl）：描述主体/镜头/风格与
// 色调，与 audioCaptionPrompt 同位（Caption 驱动生成 prompt），不含人物身份
// 信息。t2v 再生成与 i2v 变换（#71 定稿：i2v 同样 caption 驱动变换方向）使用。
const videoCaptionPrompt = "请描述这段视频的主体、镜头运动、风格与色调，" +
	"输出一段可直接用于文生视频模型的中文描述，不要包含视频中的人物身份信息。"

// captionProviderType 改造任务的 caption profile 期望类型随媒体类型走
// （#80/#74）：audio → audio-caption、video → video-caption，图像缺省 caption；
// 未接入的媒体类型（model，#75）返回 ok=false，触发侧即时拒绝。
func captionProviderType(mediaType string) (string, bool) {
	switch mediaType {
	case mdb.MediaTypeAudio:
		return config.ProviderTypeAudioCaption, true
	case mdb.MediaTypeVideo:
		return config.ProviderTypeVideoCaption, true
	case mdb.MediaTypeImage:
		return config.ProviderTypeCaption, true
	default:
		return "", false
	}
}

// TriggerRefinement 对一批源素材触发改造：创建改造任务、把源素材置为"改造中"，
// 异步执行 Caption → 再生成；变体全部进入"待审"（本票不做初筛）。
func (h *Handler) TriggerRefinement(ctx context.Context, req *dto.TriggerRefinementReq) (*dto.TriggerRefinementRsp, error) {
	// 素材类型与改造方式缺省归一：缺省行为与既有图像链路完全一致（#61）。
	// 归一提前到 profile 校验之前：caption profile 的期望类型随媒体类型走
	//（audio 任务要求 audio-caption 型 profile，#80）。
	mediaType := req.MediaType
	if mediaType == "" {
		mediaType = mdb.MediaTypeImage
	}
	mode := req.Mode
	if mode == "" {
		mode = mdb.ModeRegeneration
		// 图生 3D（#75）只有变换一态：缺省即 transform（源图直驱）
		if mediaType == mdb.MediaTypeModel {
			mode = mdb.ModeTransform
		}
	}
	// 3D 仅图生 3D（#71 定稿）：regeneration（文生 3D）不是本链路语义，
	// 显式传入即拒绝，不静默改写
	if mediaType == mdb.MediaTypeModel && mode != mdb.ModeTransform {
		klog.InfoS("model refinement only supports transform mode", "mode", mode)
		return nil, errcode.InvalidArgument
	}

	// profile 在触发时校验：名字不存在或类型不匹配立即报错，不进异步流程。
	// 读快照：settings 热更新（ADR-0006）会在运行中整段替换配置。
	// model 任务（图生 3D，#75）无 caption 腿：CaptionProfile 不要求也不校验
	//（传入即忽略——契约见 dto.TriggerRefinementReq 注释）
	gen := h.conf.GenerationSnapshot()
	if mediaType != mdb.MediaTypeModel {
		captionType, ok := captionProviderType(mediaType)
		if !ok {
			klog.InfoS("refinement media type not supported yet", "mediaType", mediaType)
			return nil, errcode.InvalidArgument
		}
		// 契约（#75）：非 model 任务 captionProfile 必填（binding 放开为
		// omitempty 后由服务端兜底非空，等价旧 required 语义）
		if strings.TrimSpace(req.CaptionProfile) == "" {
			klog.InfoS("caption profile required for caption-driven refinement", "mediaType", mediaType)
			return nil, errcode.InvalidArgument
		}
		if _, err := gen.Profile(req.CaptionProfile, captionType); err != nil {
			klog.ErrorS(err, "caption profile not configured", "profile", req.CaptionProfile, "mediaType", mediaType)
			return nil, errcode.InvalidArgument
		}
	}
	generateProfile, err := gen.Profile(req.GenerateProfile, config.ProviderTypeGenerate)
	if err != nil {
		klog.ErrorS(err, "generate profile not configured", "profile", req.GenerateProfile)
		return nil, errcode.InvalidArgument
	}
	// 生成客户端按 adapter 配置构造（ADR-0002）：adapter 名未注册同样属于
	// 配置错误，触发时即拒绝，不让任务进异步流程后才失败
	generateClient, err := generation.NewGenerator(*generateProfile)
	if err != nil {
		klog.ErrorS(err, "generate client not available", "profile", req.GenerateProfile)
		return nil, errcode.InvalidArgument
	}
	// 音频任务的生成端必须支持文生音频（#81）：配了生图型 profile 会在每个
	// 变体上报错，触发时即拒绝；transform（a2a 变换，#82）还要求生成端支持
	// 以源音频为底，仅 t2a 的 profile 触发即拒，不静默降级（#81 同一纪律）
	if mediaType == mdb.MediaTypeAudio {
		if _, ok := generateClient.(generation.AudioGenerator); !ok {
			klog.InfoS("generate profile does not support audio generation", "profile", req.GenerateProfile, "adapter", generateProfile.Adapter)
			return nil, errcode.InvalidArgument
		}
		if mode == mdb.ModeTransform {
			at, ok := generateClient.(generation.AudioTransformer)
			if !ok || !at.SupportAudio2Audio() {
				klog.InfoS("generate profile does not support audio transform", "profile", req.GenerateProfile, "adapter", generateProfile.Adapter)
				return nil, errcode.InvalidArgument
			}
		}
	}
	// 3D 任务（#75）的生成端必须具备图生 3D 能力（ModelGenerator）：配生图/
	// 生音频型 profile 触发即拒，与音频能力断言同一纪律
	if mediaType == mdb.MediaTypeModel {
		if _, ok := generateClient.(generation.ModelGenerator); !ok {
			klog.InfoS("generate profile does not support model generation", "profile", req.GenerateProfile, "adapter", generateProfile.Adapter)
			return nil, errcode.InvalidArgument
		}
	}
	// 视频任务的生成端必须支持文生视频（#74）：配 OpenAI 兼容生图型 profile
	// 触发即拒；transform（i2v 变换）还要求生成端支持以源视频为底，仅 t2v 的
	// profile 触发即拒，不静默降级（#81 触发即拒的同一条纪律）
	if mediaType == mdb.MediaTypeVideo {
		if _, ok := generateClient.(generation.VideoGenerator); !ok {
			klog.InfoS("generate profile does not support video generation", "profile", req.GenerateProfile, "adapter", generateProfile.Adapter)
			return nil, errcode.InvalidArgument
		}
		if mode == mdb.ModeTransform {
			if _, ok := generateClient.(generation.VideoTransformer); !ok {
				klog.InfoS("generate profile does not support video transform", "profile", req.GenerateProfile, "adapter", generateProfile.Adapter)
				return nil, errcode.InvalidArgument
			}
		}
	}
	// comfyui Adapter 的 workflow 模板缺失同样触发即拒（否则任务进异步流程后
	// 才在每个变体上报错，白占本地 GPU 互斥）
	if generateProfile.Adapter == generation.AdapterNameComfyUI && strings.TrimSpace(generateProfile.Workflow) == "" {
		klog.InfoS("comfyui generate profile missing workflow template", "profile", req.GenerateProfile)
		return nil, errcode.InvalidArgument
	}
	// GPT-SoVITS 语音克隆的参考音频目录映射缺失同样触发即拒（api_v2 的
	// ref_audio_path 只接受服务端本地文件，目录映射不完整则导出/下发必失败）
	if generateProfile.Adapter == generation.AdapterNameGPTSoVITS &&
		(strings.TrimSpace(generateProfile.RefAudioDir) == "" || strings.TrimSpace(generateProfile.RefAudioRemote) == "") {
		klog.InfoS("gpt-sovits generate profile missing ref audio dir mapping", "profile", req.GenerateProfile)
		return nil, errcode.InvalidArgument
	}
	if h.store == nil {
		return nil, errcode.ServerErr
	}

	// 一任务一类型（#61）：sourceIDs 必须与 mediaType 同类型，混入异类型
	// 源素材整批拒绝（异类型源素材走错生成链路只会产出废变体）。
	// 不存在的源素材不在此拒绝：沿用下方逐条置状态的跳过语义。
	if err := h.validateSourceMediaTypes(ctx, req.SourceIDs, mediaType); err != nil {
		return nil, err
	}

	// 本地 GPU 模态域互斥（ADR-0010，取代 #62/#64 的单信号量）：本地推理
	// Adapter 按模态域占卡——comfyui 域（生图/视频/3D）与 ace-step 域域间互斥
	//（8GB 单卡显存换班），域内不互斥（ComfyUI 域并发提交入队，串行由其自身
	// 任务队列保证）；gpt-sovits 常驻不占域。域槽在任务落库之前获取：目标域被
	// 另一域占用时直接拒绝（HTTP 409，不产生任务记录、源素材不被置"改造中"），
	// 重新触发同批即可幂等恢复（连接拒绝即时失败的同一失败语义）；云端
	// Adapter 与常驻 Adapter 不受影响。获取后的各失败路径先释放再返回。
	releaseGPU := func() {}
	if domain, ok := generation.LocalAdapterDomain(generateProfile.Adapter); ok {
		release, acquired := h.acquireGPUDomain(domain)
		if !acquired {
			klog.InfoS("local GPU domain busy, refine task rejected", "domain", domain, "profile", req.GenerateProfile)
			return nil, errcode.Conflict
		}
		releaseGPU = release
	}

	now := time.Now()
	task := mdb.RefineTask{
		Id_:             primitive.NewObjectID().Hex(),
		MediaType:       mediaType,
		Mode:            mode,
		CaptionProfile:  req.CaptionProfile,
		GenerateProfile: req.GenerateProfile,
		VariantCount:    int32(req.VariantCount),
		SourceIDs:       req.SourceIDs,
		Status:          mdb.RefineTaskPending,
		CreatedAt:       now,
		UpdatedAt:       now,
	}

	// 任务先入库再置状态：置状态失败时任务已有记录可置为 failed，
	// 不会出现源素材停在"改造中"却查不到任务的中间态
	if _, err := h.refine.InsertOne(ctx, task); err != nil {
		releaseGPU()
		return nil, fmt.Errorf("insert refine task failed with %w", err)
	}

	// 逐条置为"改造中"：已采集可改造，改造失败的可重试，已待审的可再次改造
	//（票 #115 尝试留史：每次改造是一次新尝试，旧待审变体届时标 superseded，
	// 已上架/已淘汰保持原状态，spec §2.1）；其余状态跳过。
	// 不用事务（本地部署常为单机 mongod），跳过/缺失的源素材保持原状态。
	var missing []string
	for _, id := range req.SourceIDs {
		res, err := h.source.UpdateOne(ctx,
			bson.D{{Key: "_id", Value: id}, {Key: "status", Value: bson.D{
				{Key: "$in", Value: bson.A{mdb.SourceMaterialCollected, mdb.SourceMaterialRefining, mdb.SourceMaterialPendingReview}},
			}}},
			bson.D{{Key: "$set", Value: bson.D{
				{Key: "status", Value: mdb.SourceMaterialRefining},
				{Key: "refine_error", Value: ""},
				{Key: "updated_at", Value: now},
			}}})
		if err != nil {
			err = fmt.Errorf("mark source material refining failed with %w", err)
			h.failTaskBeforeRun(task, err)
			releaseGPU()
			return nil, err
		}
		if res.MatchedCount == 0 {
			missing = append(missing, id)
		}
	}
	if len(missing) == len(req.SourceIDs) {
		// 全部不可改造：不存在或已待审/已上架
		err := fmt.Errorf("no source materials eligible for refinement: %v", missing)
		h.failTaskBeforeRun(task, err)
		releaseGPU()
		return nil, errcode.NotFound
	}
	if len(missing) > 0 {
		klog.InfoS("some source materials skipped for refinement", "missing", missing)
	}

	// 异步执行：任务进度通过 GetRefinement 轮询
	go func() {
		defer releaseGPU()
		h.runRefinement(task)
	}()

	klog.V(2).InfoS("refine task created", "taskID", task.Id_,
		"sources", len(req.SourceIDs), "variantCount", task.VariantCount)
	return &dto.TriggerRefinementRsp{TaskID: task.Id_}, nil
}

// refineSourceMediaType 改造任务的媒体类型 → 期望的源素材媒体类型
// （#71 源类型映射：「一任务一类型」在跨模态链路下放宽为映射，混合批次照旧
// 整批拒绝）：video 任务 ← video 源素材（#74）；model 任务 ← image 源素材
// （#75 图生 3D，源图直驱）；image/audio 任务维持同类型相等。
func refineSourceMediaType(taskType string) (sourceType string, ok bool) {
	switch taskType {
	case mdb.MediaTypeImage, mdb.MediaTypeAudio, mdb.MediaTypeVideo:
		return taskType, true
	case mdb.MediaTypeModel:
		return mdb.MediaTypeImage, true
	default:
		return "", false
	}
}

// validateSourceMediaTypes 校验 sourceIDs 指向的源素材类型与任务 mediaType
// 的映射一致（#61 一任务一类型；#74/#75 起放宽为 refineSourceMediaType 的
// 源类型映射）。不匹配返回 InvalidArgument（整批拒绝）；源素材不存在不算
// 类型不匹配，由触发流程的逐条置状态跳过。
func (h *Handler) validateSourceMediaTypes(ctx context.Context, sourceIDs []string, mediaType string) error {
	expectType, ok := refineSourceMediaType(mediaType)
	if !ok {
		klog.InfoS("refinement media type has no source mapping yet", "taskType", mediaType)
		return errcode.InvalidArgument
	}
	cur, err := h.source.Find(ctx,
		bson.D{{Key: "_id", Value: bson.D{{Key: "$in", Value: sourceIDs}}}},
		options.Find().SetProjection(bson.D{{Key: "media_type", Value: 1}}))
	if err != nil {
		return fmt.Errorf("query source media types failed with %w", err)
	}
	var sources []mdb.SourceMaterial
	if err := cur.All(ctx, &sources); err != nil {
		return fmt.Errorf("decode source media types failed with %w", err)
	}
	for i := range sources {
		if sources[i].MediaType != expectType {
			klog.InfoS("source media type mismatch",
				"sourceID", sources[i].Id_, "sourceType", sources[i].MediaType, "taskType", mediaType, "wantSourceType", expectType)
			return errcode.InvalidArgument
		}
	}
	return nil
}

// GetRefinement 查询改造任务进度。
func (h *Handler) GetRefinement(ctx context.Context, req *dto.GetRefinementReq) (*dto.RefinementRsp, error) {
	var task mdb.RefineTask
	err := h.refine.FindOne(ctx, bson.D{{Key: "_id", Value: req.TaskID}}).Decode(&task)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, errcode.NotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find refine task failed with %w", err)
	}
	return refinementToRsp(&task), nil
}

// ListRefinements 近期改造任务（按创建时间倒序，缺省 20 条，无分页/筛选）：
// 素材库改造任务面板数据源——此前仅触发方持有 taskID 才能看到进度，
// agent 触发的改造任务在页面上同样无处可查。
func (h *Handler) ListRefinements(ctx context.Context, req *dto.ListRefinementsReq) (*dto.ListRefinementsRsp, error) {
	limit := int64(req.Limit)
	if limit <= 0 {
		limit = 20
	}
	opts := options.Find().SetSort(bson.D{{Key: "created_at", Value: -1}}).SetLimit(limit)
	cur, err := h.refine.Find(ctx, bson.D{}, opts)
	if err != nil {
		return nil, fmt.Errorf("list refine tasks failed with %w", err)
	}
	defer cur.Close(ctx)
	var tasks []mdb.RefineTask
	if err := cur.All(ctx, &tasks); err != nil {
		return nil, fmt.Errorf("decode refine tasks failed with %w", err)
	}
	rsp := &dto.ListRefinementsRsp{Refinements: make([]dto.RefinementRsp, 0, len(tasks))}
	for i := range tasks {
		rsp.Refinements = append(rsp.Refinements, *refinementToRsp(&tasks[i]))
	}
	return rsp, nil
}

// refinementToRsp 改造任务 → 进度响应（详情与 trace 列表共用投影）。
// 历史任务（字段落库前创建）缺省视为 image + regeneration。
func refinementToRsp(task *mdb.RefineTask) *dto.RefinementRsp {
	mediaType := task.MediaType
	if mediaType == "" {
		mediaType = mdb.MediaTypeImage
	}
	mode := task.Mode
	if mode == "" {
		mode = mdb.ModeRegeneration
	}
	return &dto.RefinementRsp{
		TaskID:          task.Id_,
		MediaType:       mediaType,
		Mode:            mode,
		Status:          task.Status,
		CaptionProfile:  task.CaptionProfile,
		GenerateProfile: task.GenerateProfile,
		VariantCount:    task.VariantCount,
		Total:           int32(len(task.SourceIDs)),
		DoneCount:       task.DoneCount,
		SucceededCount:  task.SucceededCount,
		FailedCount:     task.FailedCount,
		Error:           task.Error,
		SourceIDs:       task.SourceIDs,
	}
}

// GetSourceMaterial 查询单条源素材（含 Caption 与改造状态/错误）。
func (h *Handler) GetSourceMaterial(ctx context.Context, req *dto.GetSourceMaterialReq) (*dto.SourceMaterialRsp, error) {
	var sm mdb.SourceMaterial
	err := h.source.FindOne(ctx, bson.D{{Key: "_id", Value: req.SourceID}}).Decode(&sm)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, errcode.NotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find source material failed with %w", err)
	}
	return sourceMaterialToRsp(&sm), nil
}

// ListVariants 查询某源素材产出的全部变体（含完整生成参数，可追溯 ADR-0003）。
// 票 #115 起覆盖全部尝试（含被取代），按 (attempt, variant_no) 升序。
func (h *Handler) ListVariants(ctx context.Context, req *dto.ListVariantsReq) (*dto.ListVariantsRsp, error) {
	opts := options.Find().SetSort(bson.D{{Key: "attempt", Value: 1}, {Key: "variant_no", Value: 1}})
	cur, err := h.asset.Find(ctx, bson.D{{Key: "source_id", Value: req.SourceID}}, opts)
	if err != nil {
		return nil, fmt.Errorf("find assets failed with %w", err)
	}
	var assets []mdb.Asset
	if err := cur.All(ctx, &assets); err != nil {
		return nil, fmt.Errorf("decode assets failed with %w", err)
	}

	rsp := &dto.ListVariantsRsp{Assets: make([]dto.AssetRsp, 0, len(assets))}
	for i := range assets {
		rsp.Assets = append(rsp.Assets, assetToRsp(&assets[i]))
	}
	return rsp, nil
}

// refineLegs 改造链路的生成端与初筛策略束（runRefinement 一次装配、整批
// 下传 refineOneSource）：caption/generate 客户端、按任务媒体类型断言出的
// audio/model/video 生成能力，与对应的初筛策略总是结伴 travel——束成结构体
// 免去 12 参长清单。未断言出的能力与未配置的策略为零值/nil，refineOneSource
// 内按 nil 分流（变体直接进入待审，链路不中断）。
type refineLegs struct {
	captionClient  generation.Interface
	generateClient generation.Interface
	audioGenerator generation.AudioGenerator
	modelGenerator generation.ModelGenerator
	videoGenerator generation.VideoGenerator
	// generateProfile 生成端 profile 快照（Adapter 名、ref_audio 导出目录、
	// 入库 Model 字段消费）
	generateProfile config.ProviderProfile
	// 初筛策略按任务媒体类型分流（image policy / audio / video / model）
	policy      *screeningPolicy
	audioPolicy *audioScreeningPolicy
	videoPolicy *videoScreeningPolicy
	modelPolicy *modelScreeningPolicy
}

// runRefinement 执行改造任务：逐条源素材 生成 Caption → 批量产出变体 →
// 文件入 MinIO → 初筛（评分/判重，未配置时跳过）→ 变体入库。
// 单条源素材失败不停整批：记录错误、
// 源素材停留"改造中"（可重试），继续处理其余源素材。
func (h *Handler) runRefinement(task mdb.RefineTask) {
	ctx := context.Background() // 不随触发请求结束而取消

	if err := h.updateRefineStatus(task.Id_, mdb.RefineTaskRunning, ""); err != nil {
		klog.ErrorS(err, "mark refine task running failed", "taskID", task.Id_)
		return
	}
	// 流程事件（#117）：任务开始（成功/失败同码的 task.finished 在终态发出）
	h.emitRefineTaskStarted(ctx, task)
	if err := h.store.EnsureBucket(ctx); err != nil {
		h.failRefinement(task, fmt.Errorf("ensure bucket: %w", err))
		return
	}

	// 取一次快照贯穿整批素材：settings 热更新后新任务用新值，
	// 进行中的任务整批保持同一份配置（ADR-0006 热生效语义）
	gen := h.conf.GenerationSnapshot()
	// caption profile 期望类型随任务媒体类型走（#80/#74）；历史任务缺省
	// image；model 任务（#75）无 caption 腿，不解析 caption profile
	var captionClient generation.Interface
	if task.MediaType != mdb.MediaTypeModel {
		captionType, ok := captionProviderType(task.MediaType)
		if !ok {
			h.failRefinement(task, fmt.Errorf("refinement media type %q not supported", task.MediaType))
			return
		}
		captionProfile, err := gen.Profile(task.CaptionProfile, captionType)
		if err != nil {
			h.failRefinement(task, err)
			return
		}
		captionClient = generation.NewClient(*captionProfile)
	}
	generateProfile, err := gen.Profile(task.GenerateProfile, config.ProviderTypeGenerate)
	if err != nil {
		h.failRefinement(task, err)
		return
	}
	// 生成走 NewGenerator 分发（ADR-0002）：profile 配了 adapter（如百炼生图
	// 的 dashscope-image、本地 ace-step）走 Adapter，否则走 OpenAI 兼容主干
	generateClient, err := generation.NewGenerator(*generateProfile)
	if err != nil {
		h.failRefinement(task, err)
		return
	}
	// 音频任务需要文生音频能力（#81）：触发侧已按同一缝隙校验，但热更新
	//（ADR-0006）可能中途换 profile，快照不一致时整批兜底失败；transform
	//（a2a，#82）同样兜底校验 a2a 能力；3D 任务（#75）同款兜底 ModelGenerator
	var audioGenerator generation.AudioGenerator
	var modelGenerator generation.ModelGenerator
	var videoGenerator generation.VideoGenerator
	if task.MediaType == mdb.MediaTypeAudio {
		ag, ok := generateClient.(generation.AudioGenerator)
		if !ok {
			h.failRefinement(task, fmt.Errorf("generate profile %q does not support audio generation", task.GenerateProfile))
			return
		}
		audioGenerator = ag
		if task.Mode == mdb.ModeTransform {
			at, ok := generateClient.(generation.AudioTransformer)
			if !ok || !at.SupportAudio2Audio() {
				h.failRefinement(task, fmt.Errorf("generate profile %q does not support audio transform", task.GenerateProfile))
				return
			}
		}
	}
	// 3D 任务需要图生 3D 能力（#75）：触发侧已按同一缝隙校验，热更新
	//（ADR-0006）可能中途换 profile，快照不一致时整批兜底失败
	if task.MediaType == mdb.MediaTypeModel {
		mg, ok := generateClient.(generation.ModelGenerator)
		if !ok {
			h.failRefinement(task, fmt.Errorf("generate profile %q does not support model generation", task.GenerateProfile))
			return
		}
		modelGenerator = mg
	}
	// 视频任务需要文生视频能力（#74）：触发侧已按同一缝隙校验，热更新
	//（ADR-0006）可能中途换 profile，快照不一致时整批兜底失败；transform
	//（i2v，#74）同样兜底校验 i2v 能力
	if task.MediaType == mdb.MediaTypeVideo {
		vg, ok := generateClient.(generation.VideoGenerator)
		if !ok {
			h.failRefinement(task, fmt.Errorf("generate profile %q does not support video generation", task.GenerateProfile))
			return
		}
		videoGenerator = vg
		if task.Mode == mdb.ModeTransform {
			if _, ok := generateClient.(generation.VideoTransformer); !ok {
				h.failRefinement(task, fmt.Errorf("generate profile %q does not support video transform", task.GenerateProfile))
				return
			}
		}
	}

	// 初筛策略按任务媒体类型分流（#81/#84/#74/#75）：图像走美学评分 + pHash；
	// 音频走三件套（规则 + 云端打分 + chromaprint）；视频走容器规则 + 云端
	// vl 打分（指纹层 v1 缺席）；3D 走规则 + 快照打分（无指纹判重）。
	// 未配置对应 score 类 profile 时为 nil（变体直接进入待审，链路不中断）
	var policy *screeningPolicy
	var audioPolicy *audioScreeningPolicy
	var videoPolicy *videoScreeningPolicy
	var modelPolicy *modelScreeningPolicy
	switch task.MediaType {
	case mdb.MediaTypeAudio:
		audioPolicy, err = h.buildAudioScreeningPolicy()
	case mdb.MediaTypeVideo:
		videoPolicy, err = h.buildVideoScreeningPolicy()
	case mdb.MediaTypeModel:
		modelPolicy, err = h.buildModelScreeningPolicy()
	default:
		policy, err = h.buildScreeningPolicy()
	}
	if err != nil {
		h.failRefinement(task, err)
		return
	}

	legs := refineLegs{
		captionClient:   captionClient,
		generateClient:  generateClient,
		audioGenerator:  audioGenerator,
		modelGenerator:  modelGenerator,
		videoGenerator:  videoGenerator,
		generateProfile: *generateProfile,
		policy:          policy,
		audioPolicy:     audioPolicy,
		videoPolicy:     videoPolicy,
		modelPolicy:     modelPolicy,
	}
	done, succeeded, failed := int32(0), int32(0), int32(0)
	for _, sourceID := range task.SourceIDs {
		if err := h.refineOneSource(ctx, task, sourceID, legs); err != nil {
			klog.ErrorS(err, "refine source material failed", "taskID", task.Id_, "sourceID", sourceID)
			failed++
		} else {
			succeeded++
		}
		done++

		// 每条处理完即更新进度，查询端可见
		if err := h.updateRefineProgress(task.Id_, done, succeeded, failed); err != nil {
			klog.ErrorS(err, "update refine task progress failed", "taskID", task.Id_)
		}
	}

	// 终态：全部成功 succeeded；存在失败 failed（错误已记录在源素材上，可重试）
	status := mdb.RefineTaskSucceeded
	errMsg := ""
	if failed > 0 {
		status = mdb.RefineTaskFailed
		errMsg = fmt.Sprintf("%d/%d source materials failed to refine", failed, len(task.SourceIDs))
	}
	if err := h.updateRefineStatus(task.Id_, status, errMsg); err != nil {
		klog.ErrorS(err, "mark refine task terminal failed", "taskID", task.Id_)
	}
	// 流程事件（#117）：任务结束（failed 时 error 级并带错误消息）
	h.emitRefineTaskFinished(ctx, task.Id_, errMsg)
	klog.V(2).InfoS("refine task finished", "taskID", task.Id_,
		"succeeded", succeeded, "failed", failed)
}

// refineOneSource 改造单条源素材：分配改造尝试（spec §2.1，该源 max+1）→
// 旧尝试待审变体标 superseded（留史不删除）→ Caption（3D 任务无此腿，#75）
// → N 个变体 → MinIO → 初筛 → 变体入库。生成端按任务媒体类型与改造方式分流：
// 图像 GenerateImage；音频 GenerateAudio——regeneration 走 t2a 文生（#81）或
// 语音克隆（#83：Caption 腿为转写、生成腿带参考音频路径），transform 走 a2a
// 变换（#82：源音频为底 + Caption 驱动变换方向，时长取源音频保留结构）；视频
// （#74）TextToVideo/ImageToVideo——regeneration 走 t2v（Caption 驱动），
// transform 走 i2v（源视频为底 + Caption 驱动，源视频上传后由 workflow 服务
// 端抽帧）；3D 走 GenerateModel（#75：源图直驱，无 caption），变体 key 随
// 尝试走（attempt 1 沿用 assets/{id}/v{n}.{ext}）；初筛同样按媒体类型分流。
// 返回 error 时源素材停留"改造中"并已记录 refine_error，尝试记录 failed 留史。
func (h *Handler) refineOneSource(
	ctx context.Context,
	task mdb.RefineTask,
	sourceID string,
	legs refineLegs,
) error {
	var sm mdb.SourceMaterial
	err := h.source.FindOne(ctx, bson.D{{Key: "_id", Value: sourceID}}).Decode(&sm)
	if err != nil {
		return h.failSource(sourceID, fmt.Errorf("load source material: %w", err))
	}

	// 0. 分配改造尝试并落 source_attempt 文档（先持久化再执行，规则 5）；
	//    caption/状态随执行在本文档上推进（票 #115）
	attempt, err := h.beginAttempt(ctx, task, sourceID, legs.generateProfile.Model)
	if err != nil {
		return h.failSource(sourceID, fmt.Errorf("begin attempt: %w", err))
	}
	// 流程事件（#117）：尝试开始
	h.emitRefineAttemptStarted(ctx, task, sourceID, attempt, legs.generateProfile.Model)

	// 0.5 新尝试开始：此前尝试的待审变体统一标 superseded（留史不删除，
	//     票 #115 取代旧 purgePendingVariants 的删除语义）
	if err := h.supersedePendingVariants(ctx, sourceID, attempt); err != nil {
		cause := fmt.Errorf("supersede stale pending variants: %w", err)
		h.finishAttempt(ctx, sourceID, attempt, cause)
		h.emitRefineAttemptFailed(ctx, task.Id_, sourceID, attempt, cause)
		return h.failSource(sourceID, cause)
	}

	err = h.runAttempt(ctx, task, sourceID, attempt, legs, &sm)
	// 尝试终态先行落库（succeeded/failed 留史），再走源素材的失败收尾
	if err != nil {
		h.finishAttempt(ctx, sourceID, attempt, err)
		h.emitRefineAttemptFailed(ctx, task.Id_, sourceID, attempt, err)
		return h.failSource(sourceID, err)
	}
	h.finishAttempt(ctx, sourceID, attempt, nil)
	return nil
}

// runAttempt 执行一次改造尝试的产物腿（attempt 分配与留史在 refineOneSource）：
// Caption → N 个变体 → MinIO → 初筛 → 变体入库 → 源素材进入待审。
// 返回 error 时由调用方 finishAttempt + failSource 收口。
func (h *Handler) runAttempt(
	ctx context.Context,
	task mdb.RefineTask,
	sourceID string,
	attempt int32,
	legs refineLegs,
	sm *mdb.SourceMaterial,
) error {
	// 1. Caption：理解模型生成特征描述并持久化；请求形状随媒体类型走——
	//    图像传源站 URL（image_url），音频/视频按 storage_key 从 MinIO 取流
	//    后分别以 input_audio/video_url 下发（不依赖外部 URL 可达性，
	//    #79/#80/#74）。transform（a2a/i2v，#82/#74）下源素材同时是生成端
	//    的变换底，取一次贯穿 caption 与生成两条腿。
	//    3D 任务（#75）无 caption 腿：源图直驱即变换方向，Caption 保持为空
	var audioData []byte
	var audioFormat string
	var videoData []byte
	var videoFormat string
	var caption string
	if task.MediaType != mdb.MediaTypeModel {
		if sm.MediaType == mdb.MediaTypeAudio {
			var err error
			audioData, audioFormat, err = h.sourceAudio(ctx, sm)
			if err != nil {
				return fmt.Errorf("build caption request: %w", err)
			}
		}
		if sm.MediaType == mdb.MediaTypeVideo {
			var err error
			videoData, videoFormat, err = h.sourceVideo(ctx, sm)
			if err != nil {
				return fmt.Errorf("build caption request: %w", err)
			}
		}
		// 流程事件（#117）：特征描述开始（取流失败在 caption 之前，归尝试失败）
		h.emitCaptionStarted(ctx, task, sourceID, attempt)
		captionReq, err := h.captionRequest(ctx, sm, audioData, audioFormat, videoData, videoFormat, legs.generateProfile.Adapter)
		if err != nil {
			return fmt.Errorf("build caption request: %w", err)
		}
		var captionErr error
		caption, captionErr = legs.captionClient.Caption(ctx, captionReq)
		if captionErr != nil {
			h.emitCaptionFailed(ctx, task, sourceID, attempt, fmt.Errorf("caption: %w", captionErr))
			return fmt.Errorf("caption: %w", captionErr)
		}
		// 特征描述两处留存：source_material.caption 最新值（列表/再次改造复用）
		// 与 source_attempt.caption 本次尝试的历史值（票 #115）
		if err := h.setCaption(sourceID, caption); err != nil {
			return err
		}
		if err := h.setAttemptCaption(ctx, sourceID, attempt, caption); err != nil {
			return err
		}
		// 流程事件（#117）：特征描述完成（caption 已持久化后发出）
		h.emitCaptionSucceeded(ctx, task, sourceID, attempt)
	}

	// 语音克隆（#83 GPT-SoVITS）：把源音频字节导出到与 GPT-SoVITS 侧 bind
	// mount 的共享目录，ref_audio_path 按服务端路径前缀 + source_id 确定性
	// 文件名拼出（重试覆盖同一文件，评审规则 5）；t2a/a2a 链路无此步骤
	refAudioPath := ""
	if task.MediaType == mdb.MediaTypeAudio && legs.generateProfile.Adapter == generation.AdapterNameGPTSoVITS {
		var err error
		refAudioPath, err = h.exportRefAudio(legs.generateProfile, sm, audioData)
		if err != nil {
			return fmt.Errorf("export ref audio: %w", err)
		}
	}

	// 1.5 音频初筛的源对照基线（#84 判重"与源素材间"）：源素材可本地解码时
	//    预先取指纹，逐变体对照；mp3 等不可解码的源素材为 0（跳过源对照，
	//    变体间判重不受影响）。源音频字节已在手（#82 的取流贯穿 caption 与
	//    生成两条腿），不重复拉取对象
	var sourceFP uint64
	if legs.audioPolicy != nil && len(audioData) > 0 {
		if w, fpErr := screening.DecodeWav(audioData); fpErr != nil {
			klog.V(4).InfoS("skip source audio fingerprint", "sourceID", sourceID, "reason", fpErr)
		} else if fp, fpErr := screening.AudioFingerprint(w); fpErr != nil {
			klog.V(4).InfoS("skip source audio fingerprint", "sourceID", sourceID, "reason", fpErr)
		} else {
			sourceFP = fp
		}
	}

	// 2. 再生成/变换：按变体数批量产出，每个变体独立 seed（可追溯可复现，
	// ADR-0003）；Caption 即生成提示词，保证参数可追溯。生成端按任务媒体
	// 类型与 mode 分流（#81/#82/#83/#74）：音频 regeneration 走 t2a 或语音
	// 克隆（克隆请求随参考音频服务端路径）、transform 走 a2a（源音频为底，
	// 时长取源音频时长保留源结构）；视频 regeneration 走 t2v、transform 走
	// i2v（源视频为底，首帧由 workflow 服务端抽取），变体文件按产物容器
	// 格式落 key（确定性，重试覆盖同一对象）
	for i := int32(1); i <= task.VariantCount; i++ {
		seed := rand.Int63()

		var key, contentType string
		var imageData []byte
		var variantFormat string // 音频/视频/3D 变体容器格式（图像恒为空）
		var snapshot []byte      // 3D 变体的快照图（#75，随 glb 一并提取）
		switch task.MediaType {
		case mdb.MediaTypeAudio:
			audioReq := &generation.GenerateAudioRequest{
				Prompt:       caption,
				Seed:         seed,
				RefAudioPath: refAudioPath, // 仅语音克隆（#83）携带，t2a/a2a 忽略
			}
			if task.Mode == mdb.ModeTransform {
				audioReq.SourceAudio = audioData
				audioReq.SourceAudioFormat = audioFormat
				audioReq.Duration = float64(sm.Duration) / 1000 // 毫秒 → 秒
			}
			audio, err := legs.audioGenerator.GenerateAudio(ctx, audioReq)
			if err != nil {
				err = fmt.Errorf("generate variant %d: %w", i, err)
				h.emitRefineVariantFailed(ctx, task.Id_, sourceID, attempt, i, err)
				return err
			}
			key = variantObjectKey(sourceID, attempt, i, audio.Format)
			contentType = mediaContentType(audio.Format)
			imageData = audio.Data
			variantFormat = audio.Format
		case mdb.MediaTypeModel:
			if legs.modelGenerator == nil {
				// 触发侧/运行侧能力断言已兜底；防御分支保持语义完整
				return fmt.Errorf("generate profile %q does not support model generation", task.GenerateProfile)
			}
			// 图生 3D（#75）：源图是唯一驱动输入（无 caption）。image 源素材
			// 无 MinIO 对象（实时代理），从 SourceURL 现取后随请求上传
			sourceImage, err := h.sourceImage(ctx, sm)
			if err != nil {
				return fmt.Errorf("load source image: %w", err)
			}
			model, err := legs.modelGenerator.GenerateModel(ctx, &generation.GenerateModelRequest{
				SourceImage: sourceImage,
				Seed:        seed,
				SourceID:    sourceID, // 上传腿确定性文件名（重试覆盖，规则 5）
			})
			if err != nil {
				err = fmt.Errorf("generate variant %d: %w", i, err)
				h.emitRefineVariantFailed(ctx, task.Id_, sourceID, attempt, i, err)
				return err
			}
			variantFormat = model.Format
			if variantFormat == "" {
				variantFormat = "glb"
			}
			key = variantObjectKey(sourceID, attempt, i, variantFormat)
			contentType = fileContentType(key)
			imageData = model.Data
			snapshot = model.Snapshot
		case mdb.MediaTypeVideo:
			if legs.videoGenerator == nil {
				// 触发侧/运行侧能力断言已兜底；防御分支保持语义完整
				return fmt.Errorf("generate profile %q does not support video generation", task.GenerateProfile)
			}
			videoReq := &generation.GenerateVideoRequest{
				Prompt:   caption,
				Seed:     seed,
				SourceID: sourceID, // i2v 上传腿确定性文件名（重试覆盖，规则 5）
			}
			var video *generation.GeneratedVideo
			var videoErr error
			if task.Mode == mdb.ModeTransform {
				vt, ok := legs.videoGenerator.(generation.VideoTransformer)
				if !ok {
					return fmt.Errorf("generate profile %q does not support video transform", task.GenerateProfile)
				}
				videoReq.SourceVideo = videoData
				videoReq.SourceVideoFormat = videoFormat
				video, videoErr = vt.ImageToVideo(ctx, videoReq)
			} else {
				video, videoErr = legs.videoGenerator.TextToVideo(ctx, videoReq)
			}
			if videoErr != nil {
				err := fmt.Errorf("generate variant %d: %w", i, videoErr)
				h.emitRefineVariantFailed(ctx, task.Id_, sourceID, attempt, i, err)
				return err
			}
			key = variantObjectKey(sourceID, attempt, i, video.Format)
			contentType = mediaContentType(video.Format)
			imageData = video.Data
			variantFormat = video.Format
		default:
			img, err := legs.generateClient.GenerateImage(ctx, &generation.GenerateRequest{
				Prompt: caption,
				Seed:   seed,
			})
			if err != nil {
				err = fmt.Errorf("generate variant %d: %w", i, err)
				h.emitRefineVariantFailed(ctx, task.Id_, sourceID, attempt, i, err)
				return err
			}
			key = variantObjectKey(sourceID, attempt, i, "png")
			contentType = "image/png"
			imageData = img.Data
		}

		// 3. 变体文件入 MinIO；key 只由 (source_id, attempt, variant_no) 决定
		//    （与任务无关，ADR-0013 §2）：attempt 1 沿用历史布局，重试覆盖同一
		//    对象；attempt ≥2 另起新键，旧尝试对象保留（留史不删除）
		if err := h.store.Put(ctx, key, imageData, contentType); err != nil {
			return fmt.Errorf("store variant %d: %w", i, err)
		}

		// 3.1 3D 快照入 MinIO（#75）：仅作初筛 vl 打分输入与备查（#71：UI 不
		//     消费）；key 确定性生成，重试覆盖同一对象。工作流未产出快照时
		//     跳过（打分层按「无快照可打分」处置）
		snapshotKey := ""
		if len(snapshot) > 0 {
			snapshotKey = snapshotObjectKey(sourceID, attempt, i)
			if err := h.store.Put(ctx, snapshotKey, snapshot, "image/png"); err != nil {
				return fmt.Errorf("store variant %d snapshot: %w", i, err)
			}
		}

		// 4. 初筛：图像走美学评分 + 感知指纹判重，音频走三件套（#84：规则 +
		//    云端打分 + chromaprint 判重），视频走容器规则 + 云端 vl 打分
		//    （#74，指纹层 v1 缺席），3D 走规则 + 快照打分（#75，无指纹判重）；
		//    未配置对应初筛时直接进入待审。命中规则记入流程事件（#117）。
		status := mdb.AssetPendingReview
		var score float64
		var phash int64
		var afp int64
		var vfp int64
		var rule string
		var rejectReason string
		screened := false
		switch {
		case legs.audioPolicy != nil:
			var screenErr error
			status, score, afp, rule, rejectReason, screenErr = h.screenAudioVariant(ctx, legs.audioPolicy, imageData, variantFormat, sourceFP)
			if screenErr != nil {
				return fmt.Errorf("screen variant %d: %w", i, screenErr)
			}
			screened = true
		case legs.modelPolicy != nil:
			var screenErr error
			status, score, rule, rejectReason, screenErr = h.screenModelVariant(ctx, legs.modelPolicy, imageData, snapshot)
			if screenErr != nil {
				return fmt.Errorf("screen variant %d: %w", i, screenErr)
			}
			screened = true
		case legs.videoPolicy != nil:
			var screenErr error
			status, score, vfp, rule, rejectReason, screenErr = h.screenVideoVariant(ctx, legs.videoPolicy, imageData, variantFormat)
			if screenErr != nil {
				return fmt.Errorf("screen variant %d: %w", i, screenErr)
			}
			screened = true
		case legs.policy != nil:
			var screenErr error
			status, score, phash, rule, rejectReason, screenErr = h.screenVariant(ctx, legs.policy, imageData)
			if screenErr != nil {
				return fmt.Errorf("screen variant %d: %w", i, screenErr)
			}
			screened = true
		}

		// 5. 变体入库：按 (source_id, attempt, variant_no) 幂等（重试不产生重复
		//    记录，唯一索引兜底并发触发）；低分/雷同变体保留记录（含分数与
		//    淘汰原因）但不出现在待审队列
		asset := mdb.Asset{
			Id_:          primitive.NewObjectID().Hex(),
			MediaType:    task.MediaType, // 音频/视频任务（#61/#74 起有值）产出对应变体；历史缺省 image 由创建端归一
			SourceID:     sourceID,
			TaskID:       task.Id_,
			VariantNo:    i,
			Attempt:      attempt, // 所属改造尝试（票 #115，spec §2.1）
			Status:       status,
			StorageKey:   key,
			SnapshotKey:  snapshotKey, // 3D 变体的快照（#75，仅打分用与备查）
			Profile:      task.GenerateProfile,
			Model:        legs.generateProfile.Model,
			Prompt:       caption,
			Seed:         seed,
			Score:        score,
			Phash:        phash,
			Afp:          afp,
			Vfp:          vfp,
			RejectReason: rejectReason,
			CreatedAt:    time.Now(),
		}
		if err := h.upsertVariant(ctx, asset); err != nil {
			return fmt.Errorf("insert asset %d: %w", i, err)
		}

		// 流程事件（#117）：变体生成入库（upsert 后发，asset_id 与落库记录一致
		//——同尝试重试会复用旧 _id，事件锚点因此稳定）；配置了初筛时随后发
		// 初筛结果事件（同锚点，分数/规则命中/淘汰原因）
		h.emitRefineVariantGenerated(ctx, task, sourceID, asset.Id_, attempt, i, seed, legs.generateProfile.Model)
		if screened {
			h.emitScreenVariantResult(ctx, task.Id_, sourceID, asset.Id_, attempt, i, score, rule, rejectReason)
		}
	}

	// 6. 全部变体产出：源素材进入待审
	now := time.Now()
	if _, err := h.source.UpdateByID(ctx, sourceID, bson.D{
		{Key: "$set", Value: bson.D{
			{Key: "status", Value: mdb.SourceMaterialPendingReview},
			{Key: "refine_error", Value: ""},
			{Key: "updated_at", Value: now},
		}},
	}); err != nil {
		return err
	}
	return nil
}

// sourceImage 现取 image 源素材的原图字节（#75 图生 3D 的源图驱动输入）：
// image 源素材无 MinIO 对象（实时代理，storage_key 为空），文件在源站，
// 从 SourceURL 直取（先例：caption 的 image_url 直传；下载限界先例：
// source.go 的 maxSourceFileSize 20MiB 探超限）。URL 只取自库内记录。
func (h *Handler) sourceImage(ctx context.Context, sm *mdb.SourceMaterial) ([]byte, error) {
	if strings.TrimSpace(sm.SourceURL) == "" {
		return nil, fmt.Errorf("image source material has no source url")
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, sm.SourceURL, nil)
	if err != nil {
		return nil, fmt.Errorf("build source image request failed with %w", err)
	}
	// 同 downloadSourceFile：默认 Go UA 会被 Flickr（Fastly）502
	httpReq.Header.Set("User-Agent", contants.DefaultSourcesUserAgent)
	resp, err := sourceFileClient.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("fetch source image failed with %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fetch source image returned %d", resp.StatusCode)
	}
	// 多读 1 字节探测超限：截断图片不能当源图喂生成端
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxSourceFileSize+1))
	if err != nil {
		return nil, fmt.Errorf("read source image failed with %w", err)
	}
	if len(data) > maxSourceFileSize {
		return nil, fmt.Errorf("source image exceeds %d bytes limit", maxSourceFileSize)
	}
	return data, nil
}

// sourceAudio 按存储 key 从 MinIO 取源音频字节与格式标记（#79/#80 采集与
// 自有素材均落 MinIO；minio:// URI 不能当 URL 喂模型）。音频 caption、a2a
// 变换（#82）与语音克隆参考音频导出（#83）共用此取流链路；StorageKey 缺失
// 的音频素材（老数据/异常数据）报明确错误，停留"改造中"可重试。
func (h *Handler) sourceAudio(ctx context.Context, sm *mdb.SourceMaterial) (data []byte, format string, err error) {
	if h.store == nil {
		return nil, "", fmt.Errorf("audio source material requires object storage, storage not configured")
	}
	if sm.StorageKey == "" {
		return nil, "", fmt.Errorf("audio source material has no local object (storage_key empty)")
	}
	data, err = h.store.Get(ctx, sm.StorageKey)
	if err != nil {
		return nil, "", fmt.Errorf("load audio object %s: %w", sm.StorageKey, err)
	}
	return data, sourceContainerFormat(sm), nil
}

// sourceVideo 按存储 key 从 MinIO 取源视频字节与格式标记（#74，取流链路与
// sourceAudio 同构：视频 caption、i2v 变换（transform）与初筛共用此字节，
// 不重复拉取对象）。StorageKey 缺失的视频素材报明确错误，停留"改造中"可重试。
func (h *Handler) sourceVideo(ctx context.Context, sm *mdb.SourceMaterial) (data []byte, format string, err error) {
	if h.store == nil {
		return nil, "", fmt.Errorf("video source material requires object storage, storage not configured")
	}
	if sm.StorageKey == "" {
		return nil, "", fmt.Errorf("video source material has no local object (storage_key empty)")
	}
	data, err = h.store.Get(ctx, sm.StorageKey)
	if err != nil {
		return nil, "", fmt.Errorf("load video object %s: %w", sm.StorageKey, err)
	}
	return data, sourceContainerFormat(sm), nil
}

// captionRequest 按源素材媒体类型构造 caption 请求（#80/#74/#66）：图像型
// 以 sourceImage 取流的源图字节随 image_url data URI 内嵌下发（云端模型按
// URL 回源拉取会被 chunked 无 Content-Length 的源站 CDN 拒收，#66 真机实测；
// sourceImage 带 Flickr 友好 UA 与 20MiB 限界），音频型以已取流的源音频字节
// （sourceAudio）随 input_audio 下发，视频型以已取流的源视频字节（sourceVideo）
// 随 video_url data URI 下发。
// 音频任务的 prompt 指令随生成端走：t2a 用描述指令（#80），语音克隆
// （gpt-sovits）用逐字转写指令（#83，转写文本即克隆输出内容与查重参照）；
// 视频任务用视频描述指令（#74，t2v/i2v 同款）。
func (h *Handler) captionRequest(ctx context.Context, sm *mdb.SourceMaterial, audioData []byte, audioFormat string, videoData []byte, videoFormat string, generateAdapter string) (*generation.CaptionRequest, error) {
	switch sm.MediaType {
	case mdb.MediaTypeVideo:
		return &generation.CaptionRequest{
			VideoData:   videoData,
			VideoFormat: videoFormat,
			Prompt:      videoCaptionPrompt,
		}, nil
	case mdb.MediaTypeAudio:
		prompt := audioCaptionPrompt
		if generateAdapter == generation.AdapterNameGPTSoVITS {
			prompt = transcriptionPrompt
		}
		return &generation.CaptionRequest{
			AudioData:   audioData,
			AudioFormat: audioFormat,
			Prompt:      prompt,
		}, nil
	default:
		imageData, err := h.sourceImage(ctx, sm)
		if err != nil {
			return nil, fmt.Errorf("load source image for caption: %w", err)
		}
		return &generation.CaptionRequest{
			ImageData:   imageData,
			ImageFormat: sm.Filetype,
			Prompt:      captionPrompt,
		}, nil
	}
}

// exportRefAudio 把源音频字节导出到与 GPT-SoVITS 侧 bind mount 的共享目录
// （#83）：api_v2 的 ref_audio_path 只接受服务端本地文件（无音频上传端点），
// 文件名按 source_id + 容器扩展名确定性生成，重试覆盖同一文件不产生孤儿。
// 返回随 /tts 下发的服务端路径（refAudioRemote 前缀 + 文件名）。
func (h *Handler) exportRefAudio(profile config.ProviderProfile, sm *mdb.SourceMaterial, data []byte) (string, error) {
	if len(data) == 0 {
		return "", fmt.Errorf("audio source material has no local object (storage_key empty)")
	}
	ext := sourceContainerFormat(sm)
	if ext == "" {
		ext = "wav"
	}
	name := sm.Id_ + "." + ext
	if err := os.MkdirAll(profile.RefAudioDir, 0o755); err != nil {
		return "", fmt.Errorf("create ref audio dir %s: %w", profile.RefAudioDir, err)
	}
	if err := os.WriteFile(filepath.Join(profile.RefAudioDir, name), data, 0o644); err != nil {
		return "", fmt.Errorf("write ref audio %s: %w", name, err)
	}
	return strings.TrimRight(profile.RefAudioRemote, "/\\") + "/" + name, nil
}

// sourceContainerFormat 推导源素材的容器格式标记（扩展名，无点）：优先采集
// 端记录的容器格式（filetype），缺失或占位（bin）时取存储 key 的扩展名
// （自有素材 key 恒带 .wav/.mp3 等扩展，#79）。消费方随模态而定：音频/视频
// caption 请求的内容块格式标记（#79/#80/#74）、i2v 源视频上传扩展名（#74）、
// 语音克隆参考音频导出扩展名（#83）。
func sourceContainerFormat(sm *mdb.SourceMaterial) string {
	if ft := strings.ToLower(strings.TrimSpace(sm.Filetype)); ft != "" && ft != "bin" {
		return ft
	}
	return strings.TrimPrefix(strings.ToLower(path.Ext(sm.StorageKey)), ".")
}

// upsertVariant 按 (source_id, attempt, variant_no) 幂等写入变体记录：
// 同一尝试内已有记录原位覆盖，复用其 _id（_id 不可变更）；不存在时插入。
// (source_id, attempt, variant_no) 唯一索引兜底并发触发不产生重复（票 #115：
// 不同尝试各自一条记录，重试不再覆盖上一尝试的记录）。
func (h *Handler) upsertVariant(ctx context.Context, asset mdb.Asset) error {
	filter := bson.D{
		{Key: "source_id", Value: asset.SourceID},
		{Key: "attempt", Value: asset.Attempt},
		{Key: "variant_no", Value: asset.VariantNo},
	}
	var prev mdb.Asset
	err := h.asset.FindOne(ctx, filter, options.FindOne().SetProjection(bson.D{{Key: "_id", Value: 1}})).Decode(&prev)
	if err == nil {
		asset.Id_ = prev.Id_
	} else if !errors.Is(err, mongo.ErrNoDocuments) {
		return fmt.Errorf("find previous variant failed with %w", err)
	}
	if _, err := h.asset.ReplaceOne(ctx, filter, asset, options.Replace().SetUpsert(true)); err != nil {
		return fmt.Errorf("upsert variant %d failed with %w", asset.VariantNo, err)
	}
	return nil
}

// failSource 改造失败：源素材停留"改造中"并记录错误（可重试）。
func (h *Handler) failSource(sourceID string, cause error) error {
	klog.ErrorS(cause, "refine source material failed", "sourceID", sourceID)
	_, err := h.source.UpdateByID(context.Background(), sourceID, bson.D{
		{Key: "$set", Value: bson.D{
			{Key: "refine_error", Value: cause.Error()},
			{Key: "updated_at", Value: time.Now()},
		}},
	})
	if err != nil {
		klog.ErrorS(err, "record refine error failed", "sourceID", sourceID)
	}
	return cause
}

// setCaption 持久化特征描述。
func (h *Handler) setCaption(sourceID, caption string) error {
	_, err := h.source.UpdateByID(context.Background(), sourceID, bson.D{
		{Key: "$set", Value: bson.D{
			{Key: "caption", Value: caption},
			{Key: "updated_at", Value: time.Now()},
		}},
	})
	if err != nil {
		return fmt.Errorf("save caption failed with %w", err)
	}
	return nil
}

func (h *Handler) updateRefineStatus(taskID, status, errMsg string) error {
	_, err := h.refine.UpdateByID(context.Background(), taskID, bson.D{
		{Key: "$set", Value: bson.D{
			{Key: "status", Value: status},
			{Key: "error", Value: errMsg},
			{Key: "updated_at", Value: time.Now()},
		}},
	})
	return err
}

func (h *Handler) updateRefineProgress(taskID string, done, succeeded, failed int32) error {
	_, err := h.refine.UpdateByID(context.Background(), taskID, bson.D{
		{Key: "$set", Value: bson.D{
			{Key: "done_count", Value: done},
			{Key: "succeeded_count", Value: succeeded},
			{Key: "failed_count", Value: failed},
			{Key: "updated_at", Value: time.Now()},
		}},
	})
	return err
}

// failTaskBeforeRun 任务已入库但尚未开始执行时的失败收尾：
// 任务置为 failed 并记录原因，避免留下永远 pending 的任务。
func (h *Handler) failTaskBeforeRun(task mdb.RefineTask, cause error) {
	klog.ErrorS(cause, "refine task failed before run", "taskID", task.Id_)
	if err := h.updateRefineStatus(task.Id_, mdb.RefineTaskFailed, cause.Error()); err != nil {
		klog.ErrorS(err, "mark refine task failed failed", "taskID", task.Id_)
	}
}

// failRefinement 整个改造任务失败（如存储不可用）：置为 failed 并记录错误。
// 流程事件（#117）在此收口 error 级 task.finished——调用路径都在任务开始事件
// 之后（runRefinement 先置 running 再执行），时间线完整。
func (h *Handler) failRefinement(task mdb.RefineTask, cause error) {
	klog.ErrorS(cause, "refine task failed", "taskID", task.Id_)
	if err := h.updateRefineStatus(task.Id_, mdb.RefineTaskFailed, cause.Error()); err != nil {
		klog.ErrorS(err, "mark refine task failed failed", "taskID", task.Id_)
	}
	h.emitRefineTaskFinished(context.Background(), task.Id_, cause.Error())
}
