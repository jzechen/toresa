/**
 * @Time: 2026/12/11 10:00
 * @Author: jzechen
 * @File: interface.go
 * @Software: GoLand toresa
 */

package material

import (
	"context"

	"github.com/jzechen/toresa/pkg/manager/dto"
)

// Interface 素材域服务接口：覆盖采集任务、改造触发、审核队列、终审裁决、
// 上架浏览五组端点。
type Interface interface {
	// CreateCollectTask 创建并触发一次源素材采集任务（image/audio/video/model）
	CreateCollectTask(ctx context.Context, req *dto.CreateCollectTaskReq) (*dto.CreateCollectTaskRsp, error)
	// GetCollectTask 查询采集任务进度
	GetCollectTask(ctx context.Context, req *dto.GetCollectTaskReq) (*dto.CollectTaskRsp, error)
	// ListCollectTasks 近期采集任务列表（创建时间倒序，任务面板数据源）
	ListCollectTasks(ctx context.Context, req *dto.ListCollectTasksReq) (*dto.ListCollectTasksRsp, error)

	// TriggerRefinement 对一批源素材触发改造：Caption → 再生成，变体直接进入待审
	TriggerRefinement(ctx context.Context, req *dto.TriggerRefinementReq) (*dto.TriggerRefinementRsp, error)
	// GetRefinement 查询改造任务进度
	GetRefinement(ctx context.Context, req *dto.GetRefinementReq) (*dto.RefinementRsp, error)
	// ListRefinements 近期改造任务列表（创建时间倒序，任务面板数据源）
	ListRefinements(ctx context.Context, req *dto.ListRefinementsReq) (*dto.ListRefinementsRsp, error)
	// GetSourceMaterial 查询单条源素材（含 Caption 与改造状态）
	GetSourceMaterial(ctx context.Context, req *dto.GetSourceMaterialReq) (*dto.SourceMaterialRsp, error)
	// ListSourceMaterials 源素材分页列表（素材库页数据源，按任务/状态/关键词/媒体类型筛选）
	ListSourceMaterials(ctx context.Context, req *dto.ListSourceMaterialsReq) (*dto.ListSourceMaterialsRsp, error)
	// GetSourceMaterialFile 读取源素材文件（缩略图/原图代理、按需归档与对象流）
	GetSourceMaterialFile(ctx context.Context, req *dto.GetSourceMaterialReq) (*dto.SourceFileRsp, error)
	// GetSourceZipEntry 直出 3D 源素材 zip 包内条目（仅 model 且 .zip 源开放，#114）
	GetSourceZipEntry(ctx context.Context, req *dto.GetSourceZipEntryReq) (*dto.SourceZipEntryRsp, error)
	// UploadAudioSource 业务端语音上传（#79）：落 MinIO，挂虚拟来源「自有素材」
	UploadAudioSource(ctx context.Context, req *dto.UploadAudioSourceReq) (*dto.UploadAudioSourceRsp, error)
	// ListVariants 查询某源素材产出的全部变体（含完整生成参数）
	ListVariants(ctx context.Context, req *dto.ListVariantsReq) (*dto.ListVariantsRsp, error)
	// GetMaterialTrace 源素材全过程详情聚合（源素材/采集任务/改造任务/全部变体）
	GetMaterialTrace(ctx context.Context, req *dto.GetMaterialTraceReq) (*dto.MaterialTraceRsp, error)
	// ListMaterialEvents 流程事件查询（谱系锚点过滤 + 增量游标，spec material-lineage §5）
	ListMaterialEvents(ctx context.Context, req *dto.ListMaterialEventsReq) (*dto.ListMaterialEventsRsp, error)

	// ListReviewQueue 审核队列：待审素材与其源素材、Caption、生成参数对照
	ListReviewQueue(ctx context.Context, req *dto.GetReviewQueueReq) (*dto.ReviewQueueRsp, error)
	// DecideAsset 终审裁决：通过（上架）或淘汰
	DecideAsset(ctx context.Context, req *dto.DecideAssetReq) (*dto.NullRsp, error)
	// BrowseAssets 浏览已上架素材（含许可证与署名信息）
	BrowseAssets(ctx context.Context, req *dto.BrowseAssetsReq) (*dto.BrowseAssetsRsp, error)
	// GetAssetFile 读取素材文件（详情页/审核页预览，含已淘汰变体）
	GetAssetFile(ctx context.Context, req *dto.GetAssetFileReq) (*dto.AssetFileRsp, error)
	// GetAssetSnapshot 读取 3D 变体快照（model-viewer 加载失败的回退图）
	GetAssetSnapshot(ctx context.Context, req *dto.AssetURIReq) (*dto.AssetFileRsp, error)
	// DownloadAsset 下载已上架素材文件，附许可证与署名元数据
	DownloadAsset(ctx context.Context, req *dto.AssetURIReq) (*dto.DownloadAssetRsp, error)

	// CreateExport 发起批量导出：按谱系勾选阶段产物（items 契约，旧 assetIDs
	// 兼容），创建导出包并异步打包（spec material-lineage §4，票 #118）
	CreateExport(ctx context.Context, req *dto.CreateExportReq) (*dto.CreateExportRsp, error)
	// GetExport 查询导出包打包状态（pending|packing|ready|failed）
	GetExport(ctx context.Context, req *dto.GetExportReq) (*dto.ExportRsp, error)
	// GetExportFile 读取导出包 zip（阶段产物 + manifest.json 清单）
	GetExportFile(ctx context.Context, req *dto.GetExportReq) (*dto.ExportFileRsp, error)
}
