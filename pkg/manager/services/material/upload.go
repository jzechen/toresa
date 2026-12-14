/**
 * @Time: 2026/12/14 18:00
 * @Author: jzechen
 * @File: upload.go
 * @Software: GoLand toresa
 */

package material

import (
	"context"
	"fmt"
	"path"
	"strings"
	"time"

	"github.com/jzechen/toresa/pkg/manager/dto"
	"github.com/jzechen/toresa/pkg/manager/generation"
	"github.com/jzechen/toresa/pkg/manager/mdb"
	"github.com/jzechen/toresa/pkg/manager/utils/errcode"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"k8s.io/klog/v2"
)

// MaxUploadAudioSize 单个上传音频的大小上限（字节，#79）。var 而非 const
// 仅为测试收口（真实上限 50 MiB 无法用小对象构造超限用例）。
var MaxUploadAudioSize = 50 << 20

// audioExtContentTypes 允许上传的音频扩展名 → 存储与取流用的 Content-Type。
// 扩展名白名单即"是否音频"的判定：非表内扩展名明确拒绝（400 InvalidArgument）。
var audioExtContentTypes = map[string]string{
	".mp3":  "audio/mpeg",
	".wav":  "audio/wav",
	".ogg":  "audio/ogg",
	".opus": "audio/opus",
	".m4a":  "audio/mp4",
	".flac": "audio/flac",
	".aac":  "audio/aac",
	".weba": "audio/webm",
}

// UploadAudioSource 业务端语音上传（#79，TTS 源语音的唯一来源，Openverse 无
// 语音源）：文件落 MinIO（sources/<sourceID>/audio.<ext>，ADR-0004，key 只由
// sourceID 决定，重传不产生孤儿对象），挂内置虚拟来源「自有素材」——来源记
// 上传人、许可证记 own、URL 记内部 MinIO 地址；mediaType=audio，与采集素材
// 同列可查、可取流试听、可被改造任务选中。
func (h *Handler) UploadAudioSource(ctx context.Context, req *dto.UploadAudioSourceReq) (*dto.UploadAudioSourceRsp, error) {
	// 上传人身份来自管理端 JWT（router 层注入）；缺身份属未登录，401
	if req.Uploader == "" {
		return nil, errcode.Unauthorized
	}
	// 对象存储未部署（配置缺省）：服务端能力缺失，5xx 而非 4xx（评审规则 2）
	if h.store == nil {
		return nil, errcode.ServerErr
	}

	// 非音频文件拒绝：按扩展名白名单判定（400 InvalidArgument，验收三）
	ext := strings.ToLower(path.Ext(req.Filename))
	contentType, ok := audioExtContentTypes[ext]
	if !ok {
		klog.V(4).InfoS("upload rejected: unsupported audio extension", "filename", req.Filename)
		return nil, errcode.InvalidArgument
	}
	// 超限大小拒绝：HTTP 层已按 MaxUploadAudioSize+1 限界读取，服务层再兜底
	if len(req.Data) == 0 || len(req.Data) > MaxUploadAudioSize {
		klog.V(4).InfoS("upload rejected: empty or oversize audio", "filename", req.Filename, "size", len(req.Data))
		return nil, errcode.InvalidArgument
	}

	// 先定 ID 再落对象：key 确定性由 sourceID 推导（ADR-0004/评审规则 5）
	sourceID := primitive.NewObjectID().Hex()
	key := fmt.Sprintf("sources/%s/audio%s", sourceID, ext)
	// 素材桶惰性创建（与改造链路一致，EnsureBucket 幂等）
	if err := h.store.EnsureBucket(ctx); err != nil {
		klog.ErrorS(err, "ensure bucket failed", "sourceID", sourceID, "key", key)
		return nil, errcode.ServerErr
	}
	if err := h.store.Put(ctx, key, req.Data, contentType); err != nil {
		klog.ErrorS(err, "upload audio object failed", "sourceID", sourceID, "key", key)
		return nil, errcode.ServerErr
	}

	title := strings.TrimSpace(req.Title)
	if title == "" {
		title = strings.TrimSuffix(path.Base(req.Filename), path.Ext(req.Filename))
	}

	now := time.Now()
	sm := mdb.SourceMaterial{
		Id_:         sourceID,
		MediaType:   mdb.MediaTypeAudio,
		Title:       title,
		SourceURL:   h.store.ObjectURI(key), // 内部 MinIO 地址，唯一且不依赖外部 URL（#61）
		StorageKey:  key,
		FileType:    contentType,
		License:     mdb.LicenseOwn,
		Creator:     req.Uploader, // 来源=上传人（#61）
		Source:      mdb.SourceOwnUpload,
		Status:      mdb.SourceMaterialCollected,
		CollectedAt: now,
		UpdatedAt:   now,
	}
	if _, err := h.source.InsertOne(ctx, sm); err != nil {
		// 元数据落库失败：回滚已上传对象，不留孤儿（评审规则 5 的副作用对称）
		if delErr := h.store.Delete(ctx, key); delErr != nil {
			klog.ErrorS(delErr, "delete orphan upload object failed", "sourceID", sourceID, "key", key)
		}
		return nil, errcode.DBErr
	}

	klog.V(2).InfoS("audio source uploaded", "sourceID", sourceID, "key", key,
		"size", len(req.Data), "uploader", req.Uploader)

	rsp := &dto.UploadAudioSourceRsp{
		SourceID:   sourceID,
		MediaType:  mdb.MediaTypeAudio,
		License:    mdb.LicenseOwn,
		Creator:    req.Uploader,
		StorageKey: key,
	}
	// 链路消费能力提示：50MiB 上限是上传验收语义（#79），但超过 caption/
	// 评分载荷能力（云端 omni input_audio 的 base64 上限折算的原始字节）
	// 的音频在改造链路必然客户端报错——不拒绝上传，警告随响应带回
	if len(req.Data) > generation.MaxCaptionAudioRaw {
		rsp.Warning = fmt.Sprintf("uploaded audio (%d bytes) exceeds the caption/scoring payload capacity (%d bytes); audio refinement tasks on it will fail until re-encoded to a smaller size",
			len(req.Data), generation.MaxCaptionAudioRaw)
		klog.Warningf("uploaded audio exceeds caption payload capacity (sourceID %s, size %d, capacity %d)",
			sourceID, len(req.Data), generation.MaxCaptionAudioRaw)
	}
	return rsp, nil
}
