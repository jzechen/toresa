/**
 * @Time: 2026/12/14 18:00
 * @Author: jzechen
 * @File: sourceupload.go
 * @Software: GoLand toresa
 */

package gin

import (
	"io"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/jzechen/toresa/pkg/manager/dto"
	"github.com/jzechen/toresa/pkg/manager/server/engine/gin/response"
	"github.com/jzechen/toresa/pkg/manager/services/material"
	"github.com/jzechen/toresa/pkg/manager/utils/errcode"
	"k8s.io/klog/v2"
)

// uploadAudioSource 业务端语音上传（multipart，#79）：音频文件落 MinIO
// （sources/… key，ADR-0004），挂内置虚拟来源「自有素材」——来源记上传人
// （管理端 JWT 账号，ADR-0006）、许可证记 own、mediaType=audio；与采集素材
// 同列可查、可取流试听、可被改造任务选中。上传消耗存储属写操作，挂管理端
// JWT 门禁（materialAuthed 组），业务端现有身份仅 sina 旧入口，无会话中间件。
//
//	@Summary		上传自有语音素材
//	@Description	上传音频文件作为源素材（TTS 源语音的唯一入口）：落 MinIO 内部存储，挂虚拟来源「自有素材」——来源记上传人、许可证记 own，mediaType=audio；与采集素材同列可查、可取流试听、可被改造任务选中。仅接受音频扩展名（mp3/wav/ogg/opus/m4a/flac/aac/weba），非音频或超过 50 MiB 明确拒绝。
//	@Tags			material
//	@Accept			multipart/form-data
//	@Produce		json
//	@Security		BearerAuth
//	@Param			file	formData	file	true	"音频文件（mp3/wav/ogg/opus/m4a/flac/aac/weba，≤50 MiB）"
//	@Param			title	formData	string	false	"标题，缺省取文件名去扩展名"
//	@Success		200		{object}	response.Envelope{data=dto.UploadAudioSourceRsp}	"上传成功，返回源素材 ID 与存储 key"
//	@Failure		400		{object}	response.Envelope	"非音频文件、超限大小或空文件（InvalidArgument）"
//	@Failure		401		{object}	response.Envelope	"缺失/无效/过期 JWT"
//	@Failure		429		{object}	response.Envelope	"触发限流"
//	@Failure		500		{object}	response.Envelope	"对象存储未部署或写入失败"
//	@Router			/v1/collector/manager/material/sources/upload [post]
func (g *Engine) uploadAudioSource(ctx *gin.Context) {
	fileHeader, err := ctx.FormFile("file")
	if err != nil {
		// 缺 file 字段或 multipart 解析失败：客户端错误
		response.CheckError(ctx, http.StatusBadRequest, "material/uploadAudioSource", "validate", err)
		return
	}
	f, err := fileHeader.Open()
	if err != nil {
		response.CheckError(ctx, http.StatusBadRequest, "material/uploadAudioSource", "validate", err)
		return
	}
	defer f.Close()

	// 限界读取并探测超限（评审规则 7）：多读 1 字节识别超限，不静默截断
	data, err := io.ReadAll(io.LimitReader(f, int64(material.MaxUploadAudioSize+1)))
	if err != nil {
		ctx.Error(errcode.InvalidArgument)
		return
	}

	req := dto.UploadAudioSourceReq{
		Filename: fileHeader.Filename,
		Title:    ctx.PostForm("title"),
		Uploader: ctx.GetString("adminUsername"),
		Data:     data,
	}
	klog.V(4).InfoS("material/uploadAudioSource", "filename", req.Filename, "size", len(data))
	rsp, err := g.services.UploadAudioSource(ctx.Request.Context(), &req)
	response.JsonResponse(ctx, "material/uploadAudioSource", rsp, err)
}
