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
	"time"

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
	store  *storage.Client   // 对象存储（MinIO），未配置时为 nil
	source *mongo.Collection // 源素材集合
	task   *mongo.Collection // 采集任务集合
	refine *mongo.Collection // 改造任务集合
	asset  *mongo.Collection // 素材（变体）集合
	expo   *mongo.Collection // 导出包集合
	// localGPU 本地 GPU 池（容量 1，#62/#64）：本地推理 Adapter（comfyui 等）
	// 的改造任务独占同机单卡，任务级串行换班；云端 Adapter 不经此信号量
	localGPU chan struct{}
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
	expo, err := mongo.GetCollection(cfg.Mongo.Database, mdb.ExportCollection)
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
		store:    store,
		source:   source,
		task:     task,
		refine:   refine,
		asset:    asset,
		expo:     expo,
		localGPU: make(chan struct{}, 1),
	}
	h.ensureIndexes()
	return h
}

// ensureIndexes 唯一约束：重复采集不产生重复源素材；
// 同一源素材的同一变体序号只有一条记录（改造重试/并发触发不产生重复变体）。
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

	_, err = h.asset.Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys: bson.D{
			{Key: "source_id", Value: 1},
			{Key: "variant_no", Value: 1},
		},
		Options: options.Index().SetUnique(true),
	})
	if err != nil {
		klog.Fatalf("create asset unique index failed with %v", err)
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
}

// CreateCollectTask 创建采集任务并异步触发执行。
func (h *Handler) CreateCollectTask(ctx context.Context, req *dto.CreateCollectTaskReq) (*dto.CreateCollectTaskRsp, error) {
	now := time.Now()
	task := mdb.CollectTask{
		Id_:       primitive.NewObjectID().Hex(),
		Type:      mdb.CollectTaskTypeOpenverse,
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

	klog.V(2).InfoS("collect task created", "taskID", task.Id_, "keyword", task.Keyword, "pages", task.Pages)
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
	return &dto.CollectTaskRsp{
		TaskID:     task.Id_,
		Status:     task.Status,
		Keyword:    task.Keyword,
		Pages:      task.Pages,
		DonePages:  task.DonePages,
		FoundCount: task.FoundCount,
		SavedCount: task.SavedCount,
		Licenses:   task.Licenses,
		Error:      task.Error,
	}, nil
}

// run 执行采集任务：逐页串行请求 Openverse（遵循使用条款），逐条入库，
// 进度实时落库供查询；失败记录错误并停留在 failed 状态（可重试）。
func (h *Handler) run(task mdb.CollectTask) {
	ctx := context.Background() // 不随创建任务的请求结束而取消

	if err := h.updateStatus(task.Id_, mdb.CollectTaskRunning, ""); err != nil {
		klog.ErrorS(err, "mark collect task running failed", "taskID", task.Id_)
		return
	}

	licenses := strings.Join(task.Licenses, ",")
	found, saved := int32(0), int32(0)
	for page := int32(1); page <= task.Pages; page++ {
		rsp, err := h.client.SearchImages(ctx, task.Keyword, licenses, int(page), h.conf.Openverse.PageSize)
		if err != nil {
			h.fail(task.Id_, fmt.Errorf("search openverse images (page %d): %w", page, err))
			return
		}

		for _, item := range rsp.Results {
			isNew, err := h.saveSourceMaterial(ctx, task, item)
			if err != nil {
				h.fail(task.Id_, fmt.Errorf("save source material %s: %w", item.ID, err))
				return
			}
			found++
			if isNew {
				saved++
			}
		}

		// 每页完成即更新进度，查询端可见
		if err := h.updateProgress(task.Id_, page, found, saved); err != nil {
			klog.ErrorS(err, "update collect task progress failed", "taskID", task.Id_)
		}
	}

	if err := h.updateStatus(task.Id_, mdb.CollectTaskSucceeded, ""); err != nil {
		klog.ErrorS(err, "mark collect task succeeded failed", "taskID", task.Id_)
	}
	klog.V(2).InfoS("collect task succeeded", "taskID", task.Id_, "found", found, "saved", saved)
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
		return false, nil
	}
	if err != nil {
		return false, err
	}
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
}
