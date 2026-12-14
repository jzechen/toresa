/**
 * @Time: 2026/12/14 11:00
 * @Author: jzechen
 * @File: export.go
 * @Software: GoLand toresa
 */

package material

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jzechen/toresa/pkg/manager/dto"
	"github.com/jzechen/toresa/pkg/manager/mdb"
	"github.com/jzechen/toresa/pkg/manager/storage"
	"github.com/jzechen/toresa/pkg/manager/utils/errcode"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"k8s.io/klog/v2"
)

// exportCountLimit 单包条数上限（spec §7.4 定稿），与 CreateExportReq 绑定校验一致。
const exportCountLimit = 500

// exportSizeLimit 单包体积上限 1 GiB。（var 仅为测试收口留口子，生产恒为 1 GiB）
var exportSizeLimit = int64(1) << 30

// CreateExport 发起批量导出（spec §7.4，票 #36）：勾选一批已上架素材，
// 创建导出包后异步打包（素材文件在 MinIO，同步打包会撞请求超时），
// 状态经 GetExport 轮询，zip 经 GetExportFile 下载。
//
// 上限校验在请求期完成，超限直接 400：
//   - 条数由绑定层 max=500 校验；
//   - 体积对每个素材对象 Head 真实大小求和——实际打包的是生成变体文件，
//     尺寸与源图无关，按源图宽高估算可被「源小变大」绕过；条数 ≤500 的
//     Head 开销可接受。打包期不做二次校验。
func (h *Handler) CreateExport(ctx context.Context, req *dto.CreateExportReq) (*dto.CreateExportRsp, error) {
	if h.store == nil {
		return nil, errcode.ServerErr
	}

	// 去重保序：同一素材重复勾选只打包一次
	assetIDs := dedupeStrings(req.AssetIDs)

	// 只允许导出已上架素材：区分"不存在"（404）与"存在但未上架"（400）
	found, err := h.findAssets(ctx, assetIDs)
	if err != nil {
		return nil, err
	}
	if len(found) != len(assetIDs) {
		return nil, errcode.NotFound
	}
	published := make([]mdb.Asset, 0, len(found))
	for _, id := range assetIDs {
		a := found[id]
		if a.Status != mdb.AssetPublished {
			return nil, errcode.InvalidArgument
		}
		published = append(published, a)
	}

	// 体积校验：逐素材对象 Head 真实大小求和（与源图尺寸无关）
	if err := h.checkExportSize(ctx, published); err != nil {
		return nil, err
	}

	now := time.Now()
	exp := mdb.Export{
		Id_:       primitive.NewObjectID().Hex(),
		AssetIDs:  assetIDs,
		Status:    mdb.ExportPending,
		CreatedAt: now,
		UpdatedAt: now,
	}
	if _, err := h.expo.InsertOne(ctx, exp); err != nil {
		return nil, fmt.Errorf("insert export failed with %w", err)
	}

	// 异步打包：进度通过 GetExport 轮询
	go h.runExport(exp)

	klog.V(2).InfoS("export created", "exportID", exp.Id_, "assets", len(assetIDs))
	return &dto.CreateExportRsp{ExportID: exp.Id_}, nil
}

// findAssets 按 ID 批量取素材，返回 id → 素材（不筛状态，由调用方裁决）。
func (h *Handler) findAssets(ctx context.Context, assetIDs []string) (map[string]mdb.Asset, error) {
	cur, err := h.asset.Find(ctx, bson.D{
		{Key: "_id", Value: bson.D{{Key: "$in", Value: assetIDs}}},
	})
	if err != nil {
		return nil, fmt.Errorf("find assets failed with %w", err)
	}
	var found []mdb.Asset
	if err := cur.All(ctx, &found); err != nil {
		return nil, fmt.Errorf("decode assets failed with %w", err)
	}
	byID := make(map[string]mdb.Asset, len(found))
	for _, a := range found {
		byID[a.Id_] = a
	}
	return byID, nil
}

// checkExportSize 请求期对每个素材对象 Head 真实大小求和，超过 exportSizeLimit
// 拒绝（400）。实际打包的是生成变体文件，尺寸与源图无关——按源图宽高估算
// 可被「源小变大」绕过（500 张 1024×1024 变体配 100×100 源图 ≈ 估算 20MB
// → 放行 → 内存里打包 >1GiB）；条数 ≤500，Head 开销可接受。
// 对象缺失（数据不一致）按 404 处理，与素材不存在同语义，不创建导出包。
func (h *Handler) checkExportSize(ctx context.Context, assets []mdb.Asset) error {
	var total int64
	for _, a := range assets {
		size, err := h.store.Stat(ctx, a.StorageKey)
		if err != nil {
			if storage.IsNoSuchKey(err) {
				return errcode.NotFound
			}
			return fmt.Errorf("stat asset %s object %s: %w", a.Id_, a.StorageKey, err)
		}
		total += size
	}
	if total > exportSizeLimit {
		klog.InfoS("export size limit exceeded", "assets", len(assets), "bytes", total)
		return errcode.InvalidArgument
	}
	return nil
}

// runExport 执行打包：逐条取素材文件与源素材署名/生成参数写入 zip，
// 产物入 MinIO（key 只由 exportID 决定，重试复写同一对象，CODING_STANDARDS #5），
// 状态 pending → packing → ready；任一步失败置 failed 并记录原因。
func (h *Handler) runExport(exp mdb.Export) {
	ctx := context.Background() // 不随创建请求结束而取消

	if err := h.updateExportStatus(exp.Id_, mdb.ExportPacking, ""); err != nil {
		klog.ErrorS(err, "mark export packing failed", "exportID", exp.Id_)
		return
	}

	buf := &bytes.Buffer{}
	if err := h.packExportZip(ctx, exp, buf); err != nil {
		h.failExport(exp.Id_, err)
		return
	}

	// 产物入 MinIO；key 确定性生成（exports/<exportID>.zip）
	key := fmt.Sprintf("exports/%s.zip", exp.Id_)
	if err := h.store.Put(ctx, key, buf.Bytes(), "application/zip"); err != nil {
		h.failExport(exp.Id_, fmt.Errorf("put export object: %w", err))
		return
	}

	if err := h.completeExport(exp.Id_, key, int64(buf.Len())); err != nil {
		klog.ErrorS(err, "mark export ready failed", "exportID", exp.Id_)
		return
	}
	klog.V(2).InfoS("export ready", "exportID", exp.Id_, "assets", len(exp.AssetIDs), "bytes", buf.Len())
}

// packExportZip 把全部素材文件与 metadata.json 清单打包进 zip（按勾选顺序）。
func (h *Handler) packExportZip(ctx context.Context, exp mdb.Export, buf *bytes.Buffer) error {
	// 全部素材与源素材一次取齐（署名/许可证在源素材上，生成参数在素材上）；
	// 创建后素材被删除（数据不一致）时按缺对象失败处理
	assets, err := h.findAssets(ctx, exp.AssetIDs)
	if err != nil {
		return fmt.Errorf("load export assets: %w", err)
	}
	ordered := make([]mdb.Asset, 0, len(exp.AssetIDs))
	for _, id := range exp.AssetIDs {
		a, ok := assets[id]
		if !ok {
			return fmt.Errorf("asset %s not found at packing time", id)
		}
		ordered = append(ordered, a)
	}
	sources, err := h.loadSources(ctx, ordered)
	if err != nil {
		return err
	}

	zw := zip.NewWriter(buf)
	items := make([]exportMetaItem, 0, len(ordered))
	for _, a := range ordered {
		data, err := h.store.Get(ctx, a.StorageKey)
		if err != nil {
			return fmt.Errorf("get asset %s object %s: %w", a.Id_, a.StorageKey, err)
		}
		// 包内文件名：素材 ID + 原 key 扩展名，保证包内唯一且可追溯
		name := "assets/" + a.Id_ + fileExtension(a.StorageKey)
		w, err := zw.Create(name)
		if err != nil {
			return fmt.Errorf("create zip entry %s: %w", name, err)
		}
		if _, err := w.Write(data); err != nil {
			return fmt.Errorf("write zip entry %s: %w", name, err)
		}

		sm := sources[a.SourceID]
		items = append(items, exportMetaItem{
			File:              name,
			AssetID:           a.Id_,
			SourceID:          a.SourceID,
			MediaType:         a.MediaType,
			Title:             sm.Title,
			Profile:           a.Profile,
			Model:             a.Model,
			Prompt:            a.Prompt,
			Seed:              a.Seed,
			License:           sm.License,
			LicenseVersion:    sm.LicenseVersion,
			LicenseURL:        sm.LicenseURL,
			Creator:           sm.Creator,
			CreatorURL:        sm.CreatorURL,
			Attribution:       sm.Attribution,
			SourceURL:         sm.SourceURL,
			ForeignLandingURL: sm.ForeignLandingURL,
		})
	}

	// metadata.json 清单：署名（creator/creatorURL/attribution/来源落地页）、
	// 许可证（license/version/文本链接）与生成参数（profile/model/prompt/seed）
	meta, err := json.MarshalIndent(exportMetadata{ExportedAt: time.Now().UTC(), Items: items}, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal export metadata: %w", err)
	}
	w, err := zw.Create("metadata.json")
	if err != nil {
		return fmt.Errorf("create zip entry metadata.json: %w", err)
	}
	if _, err := w.Write(meta); err != nil {
		return fmt.Errorf("write zip entry metadata.json: %w", err)
	}
	if err := zw.Close(); err != nil {
		return fmt.Errorf("close zip: %w", err)
	}
	return nil
}

// exportMetadata 导出包 metadata.json 顶层结构。
type exportMetadata struct {
	ExportedAt time.Time        `json:"exportedAt"`
	Items      []exportMetaItem `json:"items"`
}

// exportMetaItem 导出清单条目：包内文件 + 素材溯源信息
// （署名与许可证来自源素材，生成参数来自变体，均随包分发以满足署名义务）。
type exportMetaItem struct {
	File              string `json:"file"` // 包内文件路径
	AssetID           string `json:"assetID"`
	SourceID          string `json:"sourceID"`
	MediaType         string `json:"mediaType"`
	Title             string `json:"title"`
	Profile           string `json:"profile"`
	Model             string `json:"model"`
	Prompt            string `json:"prompt"`
	Seed              int64  `json:"seed"`
	License           string `json:"license"`
	LicenseVersion    string `json:"licenseVersion"`
	LicenseURL        string `json:"licenseURL"`
	Creator           string `json:"creator"`
	CreatorURL        string `json:"creatorURL"`
	Attribution       string `json:"attribution"`
	SourceURL         string `json:"sourceURL"`
	ForeignLandingURL string `json:"foreignLandingURL"`
}

// GetExport 查询导出包状态（pending|packing|ready|failed）。
func (h *Handler) GetExport(ctx context.Context, req *dto.GetExportReq) (*dto.ExportRsp, error) {
	exp, err := h.getExport(ctx, req.ExportID)
	if err != nil {
		return nil, err
	}
	return &dto.ExportRsp{ExportID: exp.Id_, Status: exp.Status}, nil
}

// getExport 按 ID 取导出包，不存在返回 NotFound。
func (h *Handler) getExport(ctx context.Context, exportID string) (*mdb.Export, error) {
	var exp mdb.Export
	err := h.expo.FindOne(ctx, bson.D{{Key: "_id", Value: exportID}}).Decode(&exp)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, errcode.NotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find export failed with %w", err)
	}
	return &exp, nil
}

// GetExportFile 读取导出包 zip（素材文件 + metadata.json 清单）。
// 仅打包完成（ready）的导出包可下载。
func (h *Handler) GetExportFile(ctx context.Context, req *dto.GetExportReq) (*dto.ExportFileRsp, error) {
	if h.store == nil {
		return nil, errcode.ServerErr
	}
	exp, err := h.getExport(ctx, req.ExportID)
	if err != nil {
		return nil, err
	}
	if exp.Status != mdb.ExportReady {
		return nil, errcode.NotFound
	}
	data, err := h.store.Get(ctx, exp.ObjectKey)
	if err != nil {
		if storage.IsNoSuchKey(err) {
			return nil, errcode.NotFound
		}
		return nil, fmt.Errorf("get export object %s failed with %w", exp.ObjectKey, err)
	}
	return &dto.ExportFileRsp{
		Data:        data,
		ContentType: "application/zip",
		FileName:    "toresa-export-" + exp.Id_ + ".zip",
	}, nil
}

// updateExportStatus 更新导出包状态与错误信息。
func (h *Handler) updateExportStatus(exportID, status, errMsg string) error {
	_, err := h.expo.UpdateByID(context.Background(), exportID, bson.D{
		{Key: "$set", Value: bson.D{
			{Key: "status", Value: status},
			{Key: "error", Value: errMsg},
			{Key: "updated_at", Value: time.Now()},
		}},
	})
	return err
}

// completeExport 打包完成：记录产物 key 与字节数，置为 ready。
func (h *Handler) completeExport(exportID, objectKey string, size int64) error {
	_, err := h.expo.UpdateByID(context.Background(), exportID, bson.D{
		{Key: "$set", Value: bson.D{
			{Key: "status", Value: mdb.ExportReady},
			{Key: "object_key", Value: objectKey},
			{Key: "size_bytes", Value: size},
			{Key: "error", Value: ""},
			{Key: "updated_at", Value: time.Now()},
		}},
	})
	return err
}

// failExport 打包失败：置为 failed 并记录原因（可重新发起导出）。
func (h *Handler) failExport(exportID string, cause error) {
	klog.ErrorS(cause, "export packing failed", "exportID", exportID)
	if err := h.updateExportStatus(exportID, mdb.ExportFailed, cause.Error()); err != nil {
		klog.ErrorS(err, "mark export failed failed", "exportID", exportID)
	}
}

// dedupeStrings 去重保序。
func dedupeStrings(in []string) []string {
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, v := range in {
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}
