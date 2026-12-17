/**
 * @Time: 2026/12/11 10:00
 * @Author: jzechen
 * @File: material.go
 * @Software: GoLand toresa
 */

package material

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/jzechen/toresa/pkg/manager/ccsources"
	"github.com/jzechen/toresa/pkg/manager/config"
	"github.com/jzechen/toresa/pkg/manager/dto"
	"github.com/jzechen/toresa/pkg/manager/mdb"
	"github.com/jzechen/toresa/pkg/manager/openverse"
	"github.com/jzechen/toresa/pkg/manager/storage"
	"github.com/jzechen/toresa/pkg/manager/utils/errcode"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
	"go.mongodb.org/mongo-driver/x/mongo/driver"
	"k8s.io/klog/v2"
)

// Handler 素材域服务实现。
type Handler struct {
	conf   *config.CollectorManager
	client *openverse.Client
	// 视频/3D 开放许可源客户端（#73）
	nasa      *ccsources.NASAClient
	archive   *ccsources.ArchiveClient
	commons   *ccsources.CommonsClient
	polyhaven *ccsources.PolyHavenClient
	store     *storage.Client   // 对象存储（MinIO），未配置时为 nil
	source    *mongo.Collection // 源素材集合
	task      *mongo.Collection // 采集任务集合
	refine    *mongo.Collection // 改造任务集合
	asset     *mongo.Collection // 素材（变体）集合
	attempt   *mongo.Collection // 改造尝试集合（票 #115，spec §2.2）
	expo      *mongo.Collection // 导出包集合
	events    *mongo.Collection // 流程事件集合（spec material-lineage §5，#116）
	// gpuMu/gpuDomains 模态域槽（ADR-0010）：key 为模态域名（generation.
	// DomainComfyUI / DomainACEStep），value 为该域运行中的本地任务数。
	// 域内不互斥（ComfyUI 域并发提交入队，串行由其自身任务队列保证）；域间
	// 互斥（8GB 单卡显存换班）；gpt-sovits 常驻与云端 Adapter 不占域
	gpuMu      sync.Mutex
	gpuDomains map[string]int
}

// NewMaterialHandler 构造素材域服务，集合与索引在构造期初始化
// （mdb.GetCollection 每次调用都会 Ping，不在请求路径反复调用）。
func NewMaterialHandler(cfg *config.CollectorManager, mongo mdb.Interface) *Handler {
	source, err := mongo.GetCollection(cfg.Mongo.Database, mdb.SourceMaterialCollection)
	if err != nil {
		klog.Fatal(err)
	}
	task, err := mongo.GetCollection(cfg.Mongo.Database, mdb.CollectTaskCollection)
	if err != nil {
		klog.Fatal(err)
	}
	refine, err := mongo.GetCollection(cfg.Mongo.Database, mdb.RefineTaskCollection)
	if err != nil {
		klog.Fatal(err)
	}
	asset, err := mongo.GetCollection(cfg.Mongo.Database, mdb.AssetCollection)
	if err != nil {
		klog.Fatal(err)
	}
	attempt, err := mongo.GetCollection(cfg.Mongo.Database, mdb.SourceAttemptCollection)
	if err != nil {
		klog.Fatal(err)
	}
	expo, err := mongo.GetCollection(cfg.Mongo.Database, mdb.ExportCollection)
	if err != nil {
		klog.Fatal(err)
	}
	events, err := mongo.GetCollection(cfg.Mongo.Database, mdb.MaterialEventCollection)
	if err != nil {
		klog.Fatal(err)
	}

	var store *storage.Client
	if cfg.Storage.Endpoint != "" {
		store, err = storage.NewClient(&cfg.Storage)
		if err != nil {
			klog.Fatalf("create storage client failed with %v", err)
		}
	}

	h := &Handler{
		conf: cfg,
		client: openverse.NewClient(&openverse.ClientConfig{
			BaseURL:         cfg.Openverse.BaseURL,
			ClientID:        cfg.Openverse.ClientID,
			ClientSecret:    cfg.Openverse.ClientSecret,
			RequestInterval: cfg.Openverse.RequestInterval,
		}),
		nasa:       ccsources.NewNASAClient(cfg.Sources.NASABaseURL, cfg.Sources.UserAgent, cfg.Sources.RequestInterval),
		archive:    ccsources.NewArchiveClient(cfg.Sources.ArchiveBaseURL, cfg.Sources.UserAgent, cfg.Sources.RequestInterval),
		commons:    ccsources.NewCommonsClient(cfg.Sources.CommonsBaseURL, cfg.Sources.UserAgent, cfg.Sources.RequestInterval),
		polyhaven:  ccsources.NewPolyHavenClient(cfg.Sources.PolyHavenBaseURL, cfg.Sources.UserAgent, cfg.Sources.RequestInterval),
		store:      store,
		source:     source,
		task:       task,
		refine:     refine,
		asset:      asset,
		attempt:    attempt,
		expo:       expo,
		events:     events,
		gpuDomains: map[string]int{},
	}
	h.ensureIndexes()
	return h
}

// acquireGPUDomain 非阻塞获取模态域槽（ADR-0010）：目标域当前无占用（或仅
// 被同域任务占用）时登记本任务并返回释放函数；任一其他域占用中时返回 false
// ——触发侧以 409 拒绝（语义为「目标域被另一域占用」）。同域并发放行：
// ComfyUI 域的串行由其自身任务队列保证，manager 不另建排队组件。
func (h *Handler) acquireGPUDomain(domain string) (release func(), ok bool) {
	h.gpuMu.Lock()
	defer h.gpuMu.Unlock()
	for d, n := range h.gpuDomains {
		if d != domain && n > 0 {
			return nil, false
		}
	}
	h.gpuDomains[domain]++
	return func() {
		h.gpuMu.Lock()
		h.gpuDomains[domain]--
		h.gpuMu.Unlock()
	}, true
}

// ensureIndexes 唯一约束：重复采集不产生重复源素材；同一源素材同一尝试的
// 同一变体序号只有一条记录（改造重试/并发触发不产生重复变体）。
// 变体唯一索引随尝试留史（票 #115）由 migrateAssetAttempts 迁移：
// (source_id, variant_no) → (source_id, attempt, variant_no)，存量回填 attempt=1。
func (h *Handler) ensureIndexes() {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	_, err := h.source.Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys:    bson.D{{Key: "source_url", Value: 1}},
		Options: options.Index().SetUnique(true),
	})
	if err != nil {
		klog.Fatalf("create source_material unique index failed with %v", err)
	}

	if err := h.migrateAssetAttempts(ctx); err != nil {
		klog.Fatalf("migrate asset attempts failed with %v", err)
	}

	// 上架网格查询（票 #35）：keyword 过滤 prompt/title（大小写不敏感），
	// license 过滤 license；浏览端点恒以 status + 排序键查询
	for _, idx := range []mongo.IndexModel{
		{Keys: bson.D{{Key: "title", Value: 1}}},
		{Keys: bson.D{{Key: "license", Value: 1}}},
	} {
		if _, err := h.source.Indexes().CreateOne(ctx, idx); err != nil {
			klog.Fatalf("create source_material browse index failed with %v", err)
		}
	}
	for _, idx := range []mongo.IndexModel{
		{Keys: bson.D{{Key: "prompt", Value: 1}}},
		{Keys: bson.D{{Key: "status", Value: 1}, {Key: "created_at", Value: -1}}},
		{Keys: bson.D{{Key: "status", Value: 1}, {Key: "score", Value: -1}}},
	} {
		if _, err := h.asset.Indexes().CreateOne(ctx, idx); err != nil {
			klog.Fatalf("create asset browse index failed with %v", err)
		}
	}

	// 源素材列表（素材库页）：按采集任务筛选、按采集时间排序
	_, err = h.source.Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys: bson.D{{Key: "task_id", Value: 1}},
	})
	if err != nil {
		klog.Fatalf("create source_material task_id index failed with %v", err)
	}
	_, err = h.source.Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys: bson.D{{Key: "collected_at", Value: -1}},
	})
	if err != nil {
		klog.Fatalf("create source_material collected_at index failed with %v", err)
	}

	// 全过程详情聚合：反查涉及某源素材的改造任务（source_ids 多键索引）
	_, err = h.refine.Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys: bson.D{{Key: "source_ids", Value: 1}},
	})
	if err != nil {
		klog.Fatalf("create refine_task source_ids index failed with %v", err)
	}

	// 流程事件（spec material-lineage §2.2，#116）：三个谱系锚点各配 (锚点, at)
	// 复合索引，供按时间升序的增量查询；只增日志无 TTL，随素材长期保留
	for _, idx := range []mongo.IndexModel{
		{Keys: bson.D{{Key: "source_id", Value: 1}, {Key: "at", Value: 1}}},
		{Keys: bson.D{{Key: "task_id", Value: 1}, {Key: "at", Value: 1}}},
		{Keys: bson.D{{Key: "asset_id", Value: 1}, {Key: "at", Value: 1}}},
	} {
		if _, err := h.events.Indexes().CreateOne(ctx, idx); err != nil {
			klog.Fatalf("create material_events index failed with %v", err)
		}
	}
}

// CreateCollectTask 创建采集任务并异步触发执行。
// audio/video/model 任务要求对象存储已配置（采集时即下载入 MinIO，
// #61/#63/#73），缺配置在创建期拒绝；video/model 的采集源由 mediaType+source
// 决定（video 缺省 nasa，model 仅 polyhaven，#73）。
func (h *Handler) CreateCollectTask(ctx context.Context, req *dto.CreateCollectTaskReq) (*dto.CreateCollectTaskRsp, error) {
	mediaType := req.MediaType
	if mediaType == "" {
		mediaType = mdb.MediaTypeImage // 历史行为：缺省图像，实时代理不落盘
	}

	// 源选择：openverse 覆盖 image/audio；video/model 走专用开放许可源
	source := req.Source
	switch mediaType {
	case mdb.MediaTypeImage, mdb.MediaTypeAudio:
		if source != "" && source != mdb.CollectTaskTypeOpenverse {
			return nil, errcode.InvalidArgument
		}
		source = mdb.CollectTaskTypeOpenverse
	case mdb.MediaTypeVideo:
		if source == "" {
			source = mdb.CollectTaskTypeNASA // 缺省主力源：全库 PD 零许可歧义（#70）
		}
		switch source {
		case mdb.CollectTaskTypeNASA, mdb.CollectTaskTypeArchive, mdb.CollectTaskTypeCommons:
		default:
			return nil, errcode.InvalidArgument
		}
	case mdb.MediaTypeModel:
		if source != "" && source != mdb.CollectTaskTypePolyHaven {
			return nil, errcode.InvalidArgument
		}
		source = mdb.CollectTaskTypePolyHaven
	default:
		return nil, errcode.InvalidArgument
	}
	if mediaType != mdb.MediaTypeImage && h.store == nil {
		// audio（#63）与 video/model（#73）采集时即下载入 MinIO，缺存储配置在创建期拒绝
		return nil, errcode.InvalidArgument
	}

	now := time.Now()
	task := mdb.CollectTask{
		Id_:       primitive.NewObjectID().Hex(),
		Type:      source,
		MediaType: mediaType,
		Keyword:   req.Keyword,
		Pages:     int32(req.Pages),
		Licenses:  req.Licenses,
		Status:    mdb.CollectTaskPending,
		CreatedAt: now,
		UpdatedAt: now,
	}
	if _, err := h.task.InsertOne(ctx, task); err != nil {
		return nil, fmt.Errorf("insert collect task failed with %w", err)
	}

	// 异步执行：任务进度通过 GetCollectTask 轮询
	go h.run(task)

	klog.V(2).InfoS("collect task created", "taskID", task.Id_, "type", task.Type, "mediaType", task.MediaType, "keyword", task.Keyword, "pages", task.Pages)
	return &dto.CreateCollectTaskRsp{TaskID: task.Id_}, nil
}

// GetCollectTask 查询采集任务进度。
func (h *Handler) GetCollectTask(ctx context.Context, req *dto.GetCollectTaskReq) (*dto.CollectTaskRsp, error) {
	var task mdb.CollectTask
	err := h.task.FindOne(ctx, bson.D{{Key: "_id", Value: req.TaskID}}).Decode(&task)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, errcode.NotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find collect task failed with %w", err)
	}
	return collectTaskToRsp(&task), nil
}

// collectTaskToRsp 采集任务 → 进度响应（单查与列表共用投影）。
// 历史任务（mediaType 落库前创建）缺省视为 image。
func collectTaskToRsp(task *mdb.CollectTask) *dto.CollectTaskRsp {
	mediaType := task.MediaType
	if mediaType == "" {
		mediaType = mdb.MediaTypeImage
	}
	return &dto.CollectTaskRsp{
		TaskID:     task.Id_,
		MediaType:  mediaType,
		Source:     task.Type,
		Status:     task.Status,
		Keyword:    task.Keyword,
		Pages:      task.Pages,
		DonePages:  task.DonePages,
		FoundCount: task.FoundCount,
		SavedCount: task.SavedCount,
		Licenses:   task.Licenses,
		Error:      task.Error,
	}
}

// ListCollectTasks 近期采集任务（按创建时间倒序，缺省 20 条，无分页/筛选）：
// 采集页任务面板数据源，进行中与历史任务同列可见——含 agent 经工具创建
// 的任务（此前仅创建方持有 taskID 才能看到进度）。
func (h *Handler) ListCollectTasks(ctx context.Context, req *dto.ListCollectTasksReq) (*dto.ListCollectTasksRsp, error) {
	limit := int64(req.Limit)
	if limit <= 0 {
		limit = 20
	}
	opts := options.Find().SetSort(bson.D{{Key: "created_at", Value: -1}}).SetLimit(limit)
	cur, err := h.task.Find(ctx, bson.D{}, opts)
	if err != nil {
		return nil, fmt.Errorf("list collect tasks failed with %w", err)
	}
	defer cur.Close(ctx)
	var tasks []mdb.CollectTask
	if err := cur.All(ctx, &tasks); err != nil {
		return nil, fmt.Errorf("decode collect tasks failed with %w", err)
	}
	rsp := &dto.ListCollectTasksRsp{Tasks: make([]dto.CollectTaskRsp, 0, len(tasks))}
	for i := range tasks {
		rsp.Tasks = append(rsp.Tasks, *collectTaskToRsp(&tasks[i]))
	}
	return rsp, nil
}

// run 执行采集任务：逐页串行请求源站（遵循各源使用条款），逐条入库，
// 进度实时落库供查询；失败记录错误并停留在 failed 状态（可重试）。
// 按任务类型分发：openverse 按 mediaType 走 images（实时代理）/audio
// （采集即下载，#61/#63）；nasa/archive/commons/polyhaven 为视频/3D
// 专用源，采集即下载（#73）。
func (h *Handler) run(task mdb.CollectTask) {
	ctx := context.Background() // 不随创建任务的请求结束而取消

	if err := h.updateStatus(task.Id_, mdb.CollectTaskRunning, ""); err != nil {
		klog.ErrorS(err, "mark collect task running failed", "taskID", task.Id_)
		return
	}
	h.emitCollectTaskStarted(ctx, task)

	if task.MediaType != mdb.MediaTypeImage {
		// 音频（#63）与视频/3D（#73）采集把文件下载入 MinIO；桶在任务级确保一次
		if err := h.store.EnsureBucket(ctx); err != nil {
			h.fail(task.Id_, fmt.Errorf("ensure bucket: %w", err))
			return
		}
	}
	found, saved := int32(0), int32(0)
	for page := int32(1); page <= task.Pages; page++ {
		prevFound, prevSaved := found, saved
		var err error
		switch task.Type {
		case mdb.CollectTaskTypeNASA:
			found, saved, err = h.collectNASAPage(ctx, task, page, found, saved)
		case mdb.CollectTaskTypeArchive:
			found, saved, err = h.collectArchivePage(ctx, task, page, found, saved)
		case mdb.CollectTaskTypeCommons:
			found, saved, err = h.collectCommonsPage(ctx, task, page, found, saved)
		case mdb.CollectTaskTypePolyHaven:
			found, saved, err = h.collectPolyHavenPage(ctx, task, page, found, saved)
		default:
			licenses := strings.Join(task.Licenses, ",")
			if task.MediaType == mdb.MediaTypeAudio {
				found, saved, err = h.collectAudioPage(ctx, task, page, licenses, found, saved)
			} else {
				found, saved, err = h.collectImagePage(ctx, task, page, licenses, found, saved)
			}
		}
		if err != nil {
			h.fail(task.Id_, err)
			return
		}

		// 每页完成即更新进度，查询端可见
		if err := h.updateProgress(task.Id_, page, found, saved); err != nil {
			klog.ErrorS(err, "update collect task progress failed", "taskID", task.Id_)
		}
		// 流程事件（#116）：页级命中/入库数（页内增量，非累计）
		h.emitCollectPageDone(ctx, task.Id_, page, found-prevFound, saved-prevSaved)
	}

	if err := h.updateStatus(task.Id_, mdb.CollectTaskSucceeded, ""); err != nil {
		klog.ErrorS(err, "mark collect task succeeded failed", "taskID", task.Id_)
	}
	klog.V(2).InfoS("collect task succeeded", "taskID", task.Id_, "found", found, "saved", saved)
}

// collectImagePage 采集一页图像结果并逐条入库；返回累计 found/saved。
func (h *Handler) collectImagePage(ctx context.Context, task mdb.CollectTask, page int32, licenses string, found, saved int32) (int32, int32, error) {
	rsp, err := h.client.SearchImages(ctx, task.Keyword, licenses, int(page), h.conf.Openverse.PageSize)
	if err != nil {
		return found, saved, fmt.Errorf("search openverse images (page %d): %w", page, err)
	}
	for _, item := range rsp.Results {
		isNew, err := h.saveSourceMaterial(ctx, task, item)
		if err != nil {
			return found, saved, fmt.Errorf("save source material %s: %w", item.ID, err)
		}
		found++
		if isNew {
			saved++
		}
	}
	return found, saved, nil
}

// saveSourceMaterial 落库一条源素材；来源 URL 唯一约束冲突视为重复，跳过不报错。
// 返回是否为新入库。
func (h *Handler) saveSourceMaterial(ctx context.Context, task mdb.CollectTask, item openverse.ImageResult) (bool, error) {
	sm := mdb.SourceMaterial{
		Id_:               item.ID,
		MediaType:         "image",
		TaskID:            task.Id_,
		Keyword:           task.Keyword,
		Title:             item.Title,
		SourceURL:         item.URL,
		Thumbnail:         item.Thumbnail,
		ForeignLandingURL: item.ForeignLandingURL,
		License:           item.License,
		LicenseVersion:    item.LicenseVersion,
		LicenseURL:        item.LicenseURL,
		Creator:           item.Creator,
		CreatorURL:        item.CreatorURL,
		Attribution:       item.Attribution,
		Provider:          item.Provider,
		Source:            item.Source,
		Width:             int32(item.Width),
		Height:            int32(item.Height),
		Status:            mdb.SourceMaterialCollected,
		CollectedAt:       time.Now(),
		UpdatedAt:         time.Now(),
	}
	_, err := h.source.InsertOne(ctx, sm)
	if isDuplicateKeyError(err) {
		klog.V(4).InfoS("skip duplicated source material", "sourceURL", sm.SourceURL)
		h.emitCollectItemSkipped(ctx, task.Id_, sm.Id_, "duplicate", "")
		return false, nil
	}
	if err != nil {
		return false, err
	}
	h.emitCollectItemSaved(ctx, task.Id_, sm.Id_)
	return true, nil
}

func isDuplicateKeyError(err error) bool {
	var cmdErr mongo.CommandError
	if errors.As(err, &cmdErr) && cmdErr.Code == 11000 {
		return true
	}
	var wErr mongo.WriteException
	if errors.As(err, &wErr) {
		for _, we := range wErr.WriteErrors {
			if we.Code == 11000 {
				return true
			}
		}
	}
	var srvErr driver.Error
	if errors.As(err, &srvErr) && srvErr.Code == 11000 {
		return true
	}
	return false
}

func (h *Handler) updateStatus(taskID, status, errMsg string) error {
	_, err := h.task.UpdateByID(context.Background(), taskID, bson.D{
		{Key: "$set", Value: bson.D{
			{Key: "status", Value: status},
			{Key: "error", Value: errMsg},
			{Key: "updated_at", Value: time.Now()},
		}},
	})
	return err
}

func (h *Handler) updateProgress(taskID string, donePages, found, saved int32) error {
	_, err := h.task.UpdateByID(context.Background(), taskID, bson.D{
		{Key: "$set", Value: bson.D{
			{Key: "done_pages", Value: donePages},
			{Key: "found_count", Value: found},
			{Key: "saved_count", Value: saved},
			{Key: "updated_at", Value: time.Now()},
		}},
	})
	return err
}

func (h *Handler) fail(taskID string, cause error) {
	klog.ErrorS(cause, "collect task failed", "taskID", taskID)
	if err := h.updateStatus(taskID, mdb.CollectTaskFailed, cause.Error()); err != nil {
		klog.ErrorS(err, "mark collect task failed failed", "taskID", taskID)
	}
	// 流程事件（#116）：任务失败落错误消息（emit 内截断，旁路不中断）
	h.emitCollectTaskFailed(context.Background(), taskID, cause.Error())
}
