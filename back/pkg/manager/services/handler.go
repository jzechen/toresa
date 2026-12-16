/**
 * @Time: 2026/12/11 10:00
 * @Author: jzechen
 * @File: handler.go
 * @Software: GoLand toresa
 */

package services

import (
	"context"

	"github.com/jzechen/toresa/pkg/manager/config"
	"github.com/jzechen/toresa/pkg/manager/dto"
	"github.com/jzechen/toresa/pkg/manager/mdb"
	"github.com/jzechen/toresa/pkg/manager/services/admin"
	agentdomain "github.com/jzechen/toresa/pkg/manager/services/agent"
	"github.com/jzechen/toresa/pkg/manager/services/material"
	"github.com/jzechen/toresa/pkg/manager/services/sina"
)

// Handler 聚合各域的子 Handler，统一实现 services.Interface 供 gin 引擎注入。
type Handler struct {
	Sina     *sina.Handler
	Material *material.Handler
	Admin    *admin.Handler
	Agent    *agentdomain.Handler
}

// NewHandler 构造聚合服务。agent 工具经 material 子服务进程内直调
// （不经 HTTP 自环），故先构造 Material 再注入 Agent。
func NewHandler(cfg *config.CollectorManager, mgo mdb.Interface) *Handler {
	mat := material.NewMaterialHandler(cfg, mgo)
	return &Handler{
		Sina:     sina.NewSinaHandler(cfg, mgo),
		Material: mat,
		Admin:    admin.NewAdminHandler(cfg, mgo),
		Agent:    agentdomain.NewAgentHandler(cfg, mgo, mat),
	}
}

var _ Interface = (*Handler)(nil)

func (h *Handler) Hello(ctx context.Context, req *dto.NullRsp) (*dto.NullRsp, error) {
	return h.Sina.Hello(ctx, req)
}

func (h *Handler) Login(ctx context.Context, req *dto.LoginReq) (*dto.NullRsp, error) {
	return h.Sina.Login(ctx, req)
}

func (h *Handler) AdminLogin(ctx context.Context, req *dto.AdminLoginReq) (*dto.AdminLoginRsp, error) {
	return h.Admin.AdminLogin(ctx, req)
}

func (h *Handler) Ping(ctx context.Context, req *dto.NullRsp) (*dto.NullRsp, error) {
	return h.Admin.Ping(ctx, req)
}

func (h *Handler) GetGenerationSettings(ctx context.Context, req *dto.NullRsp) (*dto.GenerationSettings, error) {
	return h.Admin.GetGenerationSettings(ctx, req)
}

func (h *Handler) PutGenerationSettings(ctx context.Context, req *dto.GenerationSettings) (*dto.ApplySettingsRsp, error) {
	return h.Admin.PutGenerationSettings(ctx, req)
}

func (h *Handler) GetAgentSettings(ctx context.Context, req *dto.NullRsp) (*dto.AgentSettings, error) {
	return h.Admin.GetAgentSettings(ctx, req)
}

func (h *Handler) PutAgentSettings(ctx context.Context, req *dto.AgentSettings) (*dto.ApplySettingsRsp, error) {
	return h.Admin.PutAgentSettings(ctx, req)
}

func (h *Handler) CreateCollectTask(ctx context.Context, req *dto.CreateCollectTaskReq) (*dto.CreateCollectTaskRsp, error) {
	return h.Material.CreateCollectTask(ctx, req)
}

func (h *Handler) GetCollectTask(ctx context.Context, req *dto.GetCollectTaskReq) (*dto.CollectTaskRsp, error) {
	return h.Material.GetCollectTask(ctx, req)
}

func (h *Handler) ListCollectTasks(ctx context.Context, req *dto.ListCollectTasksReq) (*dto.ListCollectTasksRsp, error) {
	return h.Material.ListCollectTasks(ctx, req)
}

func (h *Handler) TriggerRefinement(ctx context.Context, req *dto.TriggerRefinementReq) (*dto.TriggerRefinementRsp, error) {
	return h.Material.TriggerRefinement(ctx, req)
}

func (h *Handler) GetRefinement(ctx context.Context, req *dto.GetRefinementReq) (*dto.RefinementRsp, error) {
	return h.Material.GetRefinement(ctx, req)
}

func (h *Handler) ListRefinements(ctx context.Context, req *dto.ListRefinementsReq) (*dto.ListRefinementsRsp, error) {
	return h.Material.ListRefinements(ctx, req)
}

func (h *Handler) GetSourceMaterial(ctx context.Context, req *dto.GetSourceMaterialReq) (*dto.SourceMaterialRsp, error) {
	return h.Material.GetSourceMaterial(ctx, req)
}

func (h *Handler) ListSourceMaterials(ctx context.Context, req *dto.ListSourceMaterialsReq) (*dto.ListSourceMaterialsRsp, error) {
	return h.Material.ListSourceMaterials(ctx, req)
}

func (h *Handler) GetSourceMaterialFile(ctx context.Context, req *dto.GetSourceMaterialReq) (*dto.SourceFileRsp, error) {
	return h.Material.GetSourceMaterialFile(ctx, req)
}

func (h *Handler) GetSourceZipEntry(ctx context.Context, req *dto.GetSourceZipEntryReq) (*dto.SourceZipEntryRsp, error) {
	return h.Material.GetSourceZipEntry(ctx, req)
}

func (h *Handler) UploadAudioSource(ctx context.Context, req *dto.UploadAudioSourceReq) (*dto.UploadAudioSourceRsp, error) {
	return h.Material.UploadAudioSource(ctx, req)
}

func (h *Handler) ListVariants(ctx context.Context, req *dto.ListVariantsReq) (*dto.ListVariantsRsp, error) {
	return h.Material.ListVariants(ctx, req)
}

func (h *Handler) GetMaterialTrace(ctx context.Context, req *dto.GetMaterialTraceReq) (*dto.MaterialTraceRsp, error) {
	return h.Material.GetMaterialTrace(ctx, req)
}

func (h *Handler) ListMaterialEvents(ctx context.Context, req *dto.ListMaterialEventsReq) (*dto.ListMaterialEventsRsp, error) {
	return h.Material.ListMaterialEvents(ctx, req)
}

func (h *Handler) ListReviewQueue(ctx context.Context, req *dto.GetReviewQueueReq) (*dto.ReviewQueueRsp, error) {
	return h.Material.ListReviewQueue(ctx, req)
}

func (h *Handler) DecideAsset(ctx context.Context, req *dto.DecideAssetReq) (*dto.NullRsp, error) {
	return h.Material.DecideAsset(ctx, req)
}

func (h *Handler) BrowseAssets(ctx context.Context, req *dto.BrowseAssetsReq) (*dto.BrowseAssetsRsp, error) {
	return h.Material.BrowseAssets(ctx, req)
}

func (h *Handler) GetAssetFile(ctx context.Context, req *dto.GetAssetFileReq) (*dto.AssetFileRsp, error) {
	return h.Material.GetAssetFile(ctx, req)
}

func (h *Handler) GetAssetSnapshot(ctx context.Context, req *dto.AssetURIReq) (*dto.AssetFileRsp, error) {
	return h.Material.GetAssetSnapshot(ctx, req)
}

func (h *Handler) DownloadAsset(ctx context.Context, req *dto.AssetURIReq) (*dto.DownloadAssetRsp, error) {
	return h.Material.DownloadAsset(ctx, req)
}

func (h *Handler) CreateExport(ctx context.Context, req *dto.CreateExportReq) (*dto.CreateExportRsp, error) {
	return h.Material.CreateExport(ctx, req)
}

func (h *Handler) GetExport(ctx context.Context, req *dto.GetExportReq) (*dto.ExportRsp, error) {
	return h.Material.GetExport(ctx, req)
}

func (h *Handler) GetExportFile(ctx context.Context, req *dto.GetExportReq) (*dto.ExportFileRsp, error) {
	return h.Material.GetExportFile(ctx, req)
}

func (h *Handler) CreateChat(ctx context.Context, req *dto.NullRsp) (*dto.CreateChatRsp, error) {
	return h.Agent.CreateChat(ctx, req)
}

func (h *Handler) ListChats(ctx context.Context, req *dto.ListChatsReq) (*dto.ListChatsRsp, error) {
	return h.Agent.ListChats(ctx, req)
}

func (h *Handler) GetMessages(ctx context.Context, req *dto.GetChatReq) (*dto.ChatMessagesRsp, error) {
	return h.Agent.GetMessages(ctx, req)
}

func (h *Handler) AppendAgentMessage(ctx context.Context, req *dto.SendAgentMessageReq, emit func(*dto.AgentEvent)) error {
	return h.Agent.AppendAgentMessage(ctx, req, emit)
}

func (h *Handler) ResolveConfirm(ctx context.Context, req *dto.ConfirmAgentReq, emit func(*dto.AgentEvent)) error {
	return h.Agent.ResolveConfirm(ctx, req, emit)
}
