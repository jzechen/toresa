/**
 * @Time: 2023/10/20 16:29
 * @Author: jzechen
 * @File: define.go
 * @Software: GoLand collector
 */

package dto

import "time"

// NullRsp a base null define.
type NullRsp struct{}

type LoginReq struct {
	UserID   string `json:"userID" binding:"required,max=32" example:"admin"`
	Password string `json:"password" binding:"required,max=32" example:"secret"`
}

// AdminLoginReq 管理端登录（ADR-0006）：单管理员账号密码。
type AdminLoginReq struct {
	Username string `json:"username" binding:"required,max=64" example:"admin"`
	Password string `json:"password" binding:"required,max=128" example:"secret"`
}

// AdminLoginRsp 管理端登录成功：HS256 JWT（Bearer）与过期时间。
type AdminLoginRsp struct {
	Token     string    `json:"token" example:"eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9..."`
	ExpiresAt time.Time `json:"expiresAt"`
}

/// TODO: add common data struct here, like the protobuf files, json struct definition...

// CreateCollectTaskReq 创建采集任务：关键词、页数、许可范围。
// mediaType 缺省 image；audio 走 Openverse 音频端点并在采集时下载入 MinIO（#63）。
// video/model 走专用开放许可源（#73）：video 可选 source=nasa|archive|commons
// （缺省 nasa，全库 PD 零许可歧义），model 仅 source=polyhaven（全库 CC0），
// 两类均采集即下载入 MinIO（缺存储配置 400）；licenses 仅 openverse 任务生效
// （PD/CC0 源的许可由源侧决定，IA/Commons 在落库侧按 NC/ND 排除硬过滤）。
// 页数上限 12：Openverse 单 query 最多可见约 12 页结果。
type CreateCollectTaskReq struct {
	Keyword   string   `json:"keyword" binding:"required,max=200" example:"sunset"`
	Pages     int      `json:"pages" binding:"required,min=1,max=12" example:"3"`
	Licenses  []string `json:"licenses" binding:"omitempty,max=16" example:"cc0,by"`
	MediaType string   `json:"mediaType" binding:"omitempty,oneof=image audio video model" example:"image" enums:"image,audio,video,model"`
	Source    string   `json:"source" binding:"omitempty,max=16" example:"nasa" enums:"openverse,nasa,archive,commons,polyhaven"`
}

// CreateCollectTaskRsp 创建采集任务的返回。
type CreateCollectTaskRsp struct {
	TaskID string `json:"taskID" example:"665f1a2b3c4d5e6f70819293"`
}

// GetCollectTaskReq 查询采集任务进度。
type GetCollectTaskReq struct {
	TaskID string `uri:"taskID" binding:"required,max=64"`
}

// ListCollectTasksReq 近期采集任务列表查询（采集页任务面板数据源）：
// 按创建时间倒序返回最近 N 条（缺省 20），无分页/筛选。
type ListCollectTasksReq struct {
	Limit int `form:"limit" binding:"omitempty,min=1,max=100" example:"20"`
}

// ListCollectTasksRsp 近期采集任务（创建时间倒序）。
type ListCollectTasksRsp struct {
	Tasks []CollectTaskRsp `json:"tasks"`
}

// CollectTaskRsp 采集任务进度。
type CollectTaskRsp struct {
	TaskID     string   `json:"taskID" example:"665f1a2b3c4d5e6f70819293"`
	MediaType  string   `json:"mediaType" example:"image" enums:"image,audio,video,model"`
	Source     string   `json:"source" example:"openverse" enums:"openverse,nasa,archive,commons,polyhaven"`
	Status     string   `json:"status" example:"running" enums:"running,succeeded,failed"`
	Keyword    string   `json:"keyword" example:"sunset"`
	Pages      int32    `json:"pages" example:"3"`
	DonePages  int32    `json:"donePages" example:"1"`
	FoundCount int32    `json:"foundCount" example:"120"`
	SavedCount int32    `json:"savedCount" example:"96"`
	Licenses   []string `json:"licenses" example:"cc0,by"`
	Error      string   `json:"error,omitempty"`
}

// TriggerRefinementReq 对一批源素材触发改造：Caption → 再生成（ADR-0003）。
// 变体数 4~8；mediaType/mode 缺省 image/regeneration（与既有行为一致）；
// sourceIDs 类型与任务媒体类型按「源类型映射」校验（#74：video 任务 ←
// video 源；#75：model 任务 ← image 源；其余一任务一类型）。
// CaptionProfile 契约（#75 显式定夺）：image/audio/video 任务必填（服务端
// 校验非空，等价旧 required 语义）；model 任务（图生 3D）无 caption 腿、
// 不需要该字段——binding 放开为 omitempty 后由服务端按 mediaType 分流。
type TriggerRefinementReq struct {
	SourceIDs       []string `json:"sourceIDs" binding:"required,min=1,max=100" example:"665f1a2b3c4d5e6f70819293"`
	MediaType       string   `json:"mediaType" binding:"omitempty,oneof=image audio video model" example:"image" enums:"image,audio,video,model"`
	Mode            string   `json:"mode" binding:"omitempty,oneof=regeneration transform" example:"regeneration" enums:"regeneration,transform"`
	CaptionProfile  string   `json:"captionProfile" binding:"omitempty,max=64" example:"caption-default"`
	GenerateProfile string   `json:"generateProfile" binding:"required,max=64" example:"gen-default"`
	VariantCount    int      `json:"variantCount" binding:"required,min=4,max=8" example:"4"`
}

// TriggerRefinementRsp 触发改造的返回。
type TriggerRefinementRsp struct {
	TaskID string `json:"taskID" example:"665f1a2b3c4d5e6f70819293"`
}

// GetRefinementReq 查询改造任务进度。
type GetRefinementReq struct {
	TaskID string `uri:"taskID" binding:"required,max=64"`
}

// ListRefinementsReq 近期改造任务列表查询（素材库改造任务面板数据源）：
// 按创建时间倒序返回最近 N 条（缺省 20），无分页/筛选。
type ListRefinementsReq struct {
	Limit int `form:"limit" binding:"omitempty,min=1,max=100" example:"20"`
}

// ListRefinementsRsp 近期改造任务（创建时间倒序）。
type ListRefinementsRsp struct {
	Refinements []RefinementRsp `json:"refinements"`
}

// RefinementRsp 改造任务进度。
type RefinementRsp struct {
	TaskID          string   `json:"taskID" example:"665f1a2b3c4d5e6f70819293"`
	MediaType       string   `json:"mediaType" example:"image" enums:"image,audio,video,model"`
	Mode            string   `json:"mode" example:"regeneration" enums:"regeneration,transform"`
	Status          string   `json:"status" example:"running" enums:"running,succeeded,failed"`
	CaptionProfile  string   `json:"captionProfile" example:"caption-default"`
	GenerateProfile string   `json:"generateProfile" example:"gen-default"`
	VariantCount    int32    `json:"variantCount" example:"4"`
	Total           int32    `json:"total" example:"4"`
	DoneCount       int32    `json:"doneCount" example:"2"`
	SucceededCount  int32    `json:"succeededCount" example:"2"`
	FailedCount     int32    `json:"failedCount" example:"0"`
	Error           string   `json:"error,omitempty"`
	SourceIDs       []string `json:"sourceIDs" example:"665f1a2b3c4d5e6f70819293"`
}

// GetSourceMaterialReq 查询单条源素材（含 Caption 与改造状态）。
type GetSourceMaterialReq struct {
	SourceID string `uri:"sourceID" binding:"required,max=64"`
	// Range 未经解析的 HTTP Range 请求头（空表示整文件）；仅对已落本地对象
	// 存储的源素材生效（音频/视频拖动播放，#112/#114），代理路径忽略。
	Range string `json:"-"`
}

// UploadAudioSourceReq 业务端语音上传（multipart 文件在 HTTP 层读出后传入，
// #79）：Filename 用于扩展名校验与缺省标题，Uploader 为上传人（管理端 JWT
// 账号），Data 为文件本体。落 MinIO sources/… key（ADR-0004），挂内置虚拟
// 来源「自有素材」，许可证 own，mediaType=audio。
type UploadAudioSourceReq struct {
	Filename string // 原始文件名（含扩展名）
	Title    string // 可选标题，缺省取文件名去扩展名
	Uploader string // 上传人（来源=上传人，#61）
	Data     []byte // 文件本体
}

// UploadAudioSourceRsp 上传结果：返回源素材 ID，后续与采集素材同构
// （同列可查、可取流试听、可被改造任务选中）。
type UploadAudioSourceRsp struct {
	SourceID   string `json:"sourceID" example:"665f1a2b3c4d5e6f70819293"`
	MediaType  string `json:"mediaType" example:"audio"`
	License    string `json:"license" example:"own"`
	Creator    string `json:"creator" example:"admin"`
	StorageKey string `json:"storageKey" example:"sources/665f1a2b3c4d5e6f70819293/audio.wav"`
	// Warning 超过 caption/评分载荷能力的提示（不拒绝上传，#79 上限语义
	// 保留；该音频的改造任务会因载荷超限失败，建议压缩后重传）
	Warning string `json:"warning,omitempty" example:""`
}

// SourceMaterialRsp 源素材详情。
type SourceMaterialRsp struct {
	SourceID          string     `json:"sourceID" example:"665f1a2b3c4d5e6f70819293"`
	MediaType         string     `json:"mediaType" example:"image"`
	Duration          int32      `json:"duration,omitempty" example:"180000"` // 音频时长毫秒（#63），图像无此值
	Filetype          string     `json:"filetype,omitempty" example:"mp3"`    // 音频容器格式（#63）
	Title             string     `json:"title" example:"Sunset over the bay"`
	SourceURL         string     `json:"sourceURL" example:"https://example.org/images/sunset.jpg"`
	ForeignLandingURL string     `json:"foreignLandingURL" example:"https://example.org/photos/sunset"`
	License           string     `json:"license" example:"cc0"`
	LicenseVersion    string     `json:"licenseVersion" example:"1.0"`
	LicenseURL        string     `json:"licenseURL" example:"https://creativecommons.org/publicdomain/zero/1.0/"`
	Creator           string     `json:"creator" example:"Jane Doe"`
	CreatorURL        string     `json:"creatorURL" example:"https://example.org/~jane"`
	Attribution       string     `json:"attribution" example:"Sunset over the bay by Jane Doe, CC0"`
	Caption           string     `json:"caption,omitempty"`
	Status            string     `json:"status" example:"collected" enums:"collected,refining,pending_review"`
	RefineError       string     `json:"refineError,omitempty"`
	ThumbnailURL      string     `json:"thumbnailURL,omitempty" example:"https://example.org/thumbs/sunset.jpg"` // 来源缩略图（外链；3D 源预览失败回退用，#114）
	ArchivedAt        *time.Time `json:"archivedAt,omitempty"`                                                   // 图片源按需归档完成时间（#114），未归档为 nil
	ArchiveError      string     `json:"archiveError,omitempty"`                                                 // 最近一次按需归档失败原因（#114）
	CollectedAt       time.Time  `json:"collectedAt"`
}

// ListSourceMaterialsReq 源素材分页列表查询（素材库页数据源）。
// 按采集任务/状态/关键词/媒体类型筛选；offset/limit 分页（limit 缺省 50）；
// order 控制按采集时间升/降序（缺省 desc）。
type ListSourceMaterialsReq struct {
	TaskID    string `form:"taskID" binding:"omitempty,max=64"`
	Status    string `form:"status" binding:"omitempty,oneof=collected refining pending_review"`
	Keyword   string `form:"keyword" binding:"omitempty,max=200"`
	MediaType string `form:"mediaType" binding:"omitempty,max=16"`
	Offset    int64  `form:"offset" binding:"omitempty,min=0"`
	Limit     int    `form:"limit" binding:"omitempty,min=1,max=200"`
	Order     string `form:"order" binding:"omitempty,oneof=asc desc"`
}

// SourceMaterialListRsp 源素材列表条目：裁剪长文本字段（Caption/来源 URL 等
// 详情字段不进列表），ThumbnailURL 由路由层补全，指向源素材 file 端点。
type SourceMaterialListRsp struct {
	SourceID     string    `json:"sourceID"`
	MediaType    string    `json:"mediaType"`
	TaskID       string    `json:"taskID"`
	Keyword      string    `json:"keyword"`
	Title        string    `json:"title"`
	License      string    `json:"license"`
	Creator      string    `json:"creator"`
	Status       string    `json:"status"`
	RefineError  string    `json:"refineError,omitempty"`
	ThumbnailURL string    `json:"thumbnailURL"`
	CollectedAt  time.Time `json:"collectedAt"`
}

// ListSourceMaterialsRsp 源素材分页列表。
type ListSourceMaterialsRsp struct {
	Total   int64                   `json:"total"`
	Sources []SourceMaterialListRsp `json:"sources"`
}

// SourceFileRsp 源素材文件内容（缩略图/原图代理或对象存储取流，由 HTTP 层
// 直接写响应体）。Range 命中时 Data 为对应切片，Partial=true，Start 为切片
// 起始偏移，TotalSize 为对象完整字节数；否则 Data 为整文件。
type SourceFileRsp struct {
	Data        []byte
	ContentType string
	TotalSize   int64
	Start       int64
	Partial     bool
}

// GetSourceZipEntryReq 取 3D 源素材 zip 包内条目（#114）。
type GetSourceZipEntryReq struct {
	SourceID string `uri:"sourceID" binding:"required,max=64"`
	// Path 包内相对路径（gin 通配符原样传入，含前导 /；根路径由服务层解析
	// 包内主 gltf 文件）。规范化拒绝 `..` 与绝对路径。
	Path string `json:"-"`
}

// SourceZipEntryRsp 源素材 zip 包内条目内容（由 HTTP 层直接写响应体）。
type SourceZipEntryRsp struct {
	Data        []byte
	ContentType string
}

// ListVariantsReq 查询某源素材产出的全部变体（含完整生成参数）。
type ListVariantsReq struct {
	SourceID string `uri:"sourceID" binding:"required,max=64"`
}

// GetMaterialTraceReq 查询源素材全过程详情（聚合端点，spec §7.4）。
type GetMaterialTraceReq struct {
	SourceID string `uri:"sourceID" binding:"required,max=64"`
}

// MaterialTraceRsp 源素材全过程详情：单请求覆盖 源素材 → 采集任务 →
// 改造任务 → 全部变体（含被拒/被取代）的完整链路。
// collect 由 source.task_id 反查，任务缺失时为 null；
// refinements 为涉及该源素材的全部改造任务（含失败与重试，按创建时间升序）；
// attempts 为该源素材的改造尝试（票 #115，按开始时间倒序，最新在前）。
type MaterialTraceRsp struct {
	Source      *SourceMaterialRsp `json:"source"`
	Collect     *CollectTaskRsp    `json:"collect"`
	Refinements []RefinementRsp    `json:"refinements"`
	Attempts    []SourceAttemptRsp `json:"attempts"`
	Assets      []AssetRsp         `json:"assets"`
}

// SourceAttemptRsp 改造尝试详情（票 #115，spec material-lineage §2.1/§2.2）：
// 同一源素材每次改造的尝试记录，特征描述按尝试留存，界面可切换历次。
// 按开始时间倒序给出（最新尝试在前）。
type SourceAttemptRsp struct {
	SourceID        string    `json:"sourceID" example:"665f1a2b3c4d5e6f70819293"`
	Attempt         int32     `json:"attempt" example:"2"`
	TaskID          string    `json:"taskID" example:"665f1a2b3c4d5e6f70819444"`
	MediaType       string    `json:"mediaType" example:"image" enums:"image,audio,video,model"`
	Mode            string    `json:"mode" example:"regeneration" enums:"regeneration,transform"`
	CaptionProfile  string    `json:"captionProfile" example:"vlm-caption"`
	GenerateProfile string    `json:"generateProfile" example:"image-gen"`
	Model           string    `json:"model" example:"flux-schnell"`
	Caption         string    `json:"caption,omitempty"`
	Status          string    `json:"status" example:"succeeded" enums:"pending,running,succeeded,failed"`
	Error           string    `json:"error,omitempty"`
	StartedAt       time.Time `json:"startedAt"`
	FinishedAt      time.Time `json:"finishedAt"`
}

// ListVariantsRsp 源素材的变体列表。
type ListVariantsRsp struct {
	Assets []AssetRsp `json:"assets"`
}

// AssetRsp 变体详情：生成参数（profile、模型、prompt、seed）可追溯（ADR-0003），
// 含初筛结果（美学分与淘汰原因）。fileURL/snapshotURL 由路由层补全（票 #113），
// 指向文件与 3D 快照端点，供全模态预览直引。attempt 为所属改造尝试
// （票 #115，存量数据为 1），status 含已被取代（superseded）。
type AssetRsp struct {
	AssetID      string  `json:"assetID" example:"665f1a2b3c4d5e6f70819999"`
	SourceID     string  `json:"sourceID" example:"665f1a2b3c4d5e6f70819293"`
	TaskID       string  `json:"taskID" example:"665f1a2b3c4d5e6f70819444"`
	VariantNo    int32   `json:"variantNo" example:"1"`
	Attempt      int32   `json:"attempt" example:"1"`
	MediaType    string  `json:"mediaType,omitempty" example:"image" enums:"image,audio,video,model"`
	Status       string  `json:"status" example:"generated" enums:"generated,pending_review,published,rejected,superseded"`
	StorageKey   string  `json:"storageKey" example:"assets/665f/variant-1.png"`
	Profile      string  `json:"profile" example:"gen-default"`
	Model        string  `json:"model" example:"flux-schnell"`
	Prompt       string  `json:"prompt" example:"watercolor painting of a sunset over the bay"`
	Seed         int64   `json:"seed" example:"42"`
	Score        float64 `json:"score" example:"8.1"`
	RejectReason string  `json:"rejectReason,omitempty"`
	// 终审审计三件套（票 #120，spec material-lineage §6）：谱系详情/变体列表
	// 透出；待审与存量无审计素材缺省
	ReviewedBy  string    `json:"reviewedBy,omitempty" example:"admin"`
	ReviewedAt  time.Time `json:"reviewedAt,omitempty"`
	ReviewNote  string    `json:"reviewNote,omitempty" example:"构图完整，色彩符合主题"`
	FileURL     string    `json:"fileURL,omitempty" example:"/v1/collector/manager/material/assets/665f1a2b3c4d5e6f70819999/file"`
	SnapshotURL string    `json:"snapshotURL,omitempty" example:"/v1/collector/manager/material/assets/665f1a2b3c4d5e6f70819999/snapshot"`
	CreatedAt   time.Time `json:"createdAt"`
}

// GetReviewQueueReq 审核队列查询：待审素材列表（审核页数据源）。
type GetReviewQueueReq struct {
	Limit int `form:"limit" binding:"omitempty,min=1,max=200"`
}

// ReviewItemRsp 待审素材卡片：素材与其源素材、Caption、生成参数对照。
// Score 为初筛评分（可选展示：初筛票提供时才有值，渲染时缺省不显示）。
type ReviewItemRsp struct {
	AssetID   string    `json:"assetID"`
	SourceID  string    `json:"sourceID"`
	VariantNo int32     `json:"variantNo"`
	MediaType string    `json:"mediaType"`
	Status    string    `json:"status"`
	Profile   string    `json:"profile"`
	Model     string    `json:"model"`
	Prompt    string    `json:"prompt"`
	Seed      int64     `json:"seed"`
	Score     *float64  `json:"score,omitempty"`
	CreatedAt time.Time `json:"createdAt"`

	// 源素材对照（署名义务信息一并展示）
	Caption           string `json:"caption"`
	SourceTitle       string `json:"sourceTitle"`
	SourceURL         string `json:"sourceURL"`
	SourceCreator     string `json:"sourceCreator"`
	SourceLicense     string `json:"sourceLicense"`
	Attribution       string `json:"attribution"`
	ForeignLandingURL string `json:"foreignLandingURL"`
}

// ReviewQueueRsp 审核队列。
type ReviewQueueRsp struct {
	Total int32           `json:"total"`
	Items []ReviewItemRsp `json:"items"`
}

// AssetURIReq 路径参数中的素材 ID（终审裁决、取文件、下载端点共用）。
type AssetURIReq struct {
	AssetID string `uri:"assetID" binding:"required,max=64"`
}

// DecideAssetReq 终审裁决：publish（通过 → 上架）或 reject（淘汰）。
// 同时接受 JSON 与表单编码（审核页按钮为表单 POST）；路径参数经 AssetURIReq 绑定。
// Note 为可空裁决理由（票 #120，spec material-lineage §6）：不传 = 无理由，
// 照常记录审核人与时间；Reviewer 由路由层从管理端 JWT username 注入，
// 不接受客户端传入。
type DecideAssetReq struct {
	AssetID  string `uri:"assetID" binding:"required,max=64" example:"665f1a2b3c4d5e6f70819999"`
	Decision string `json:"decision" form:"decision" binding:"required,oneof=publish reject" example:"publish" enums:"publish,reject"`
	Note     string `json:"note,omitempty" form:"note,omitempty" binding:"omitempty,max=500" example:"构图完整，色彩符合主题"`
	Reviewer string `json:"-"`
}

// BrowseAssetsReq 浏览已上架素材。
// keyword 对 prompt（变体）与 title（源素材）做模糊匹配；license 为多值逗号分隔；
// sortBy/order 控制排序（默认 createdAt 降序）。
type BrowseAssetsReq struct {
	Limit     int    `form:"limit" binding:"omitempty,min=1,max=200"`
	Offset    int64  `form:"offset" binding:"omitempty,min=0"`
	Keyword   string `form:"keyword" binding:"omitempty,max=200"`
	MediaType string `form:"mediaType" binding:"omitempty,max=32"`
	Licenses  string `form:"license" binding:"omitempty,max=200"`
	SortBy    string `form:"sortBy" binding:"omitempty,oneof=createdAt score"`
	Order     string `form:"order" binding:"omitempty,oneof=asc desc"`
}

// PublishedAssetRsp 已上架素材：含来自源素材的许可证与署名信息
// （来源 URL、作者、license，履行署名义务，ADR-0001）。
// SnapshotURL 由路由层补全（票 #113），3D 变体加载失败时回退快照。
type PublishedAssetRsp struct {
	AssetID     string    `json:"assetID"`
	SourceID    string    `json:"sourceID"`
	MediaType   string    `json:"mediaType"`
	VariantNo   int32     `json:"variantNo"`
	Status      string    `json:"status"`
	Profile     string    `json:"profile"`
	Model       string    `json:"model"`
	Prompt      string    `json:"prompt"`
	Seed        int64     `json:"seed"`
	Score       *float64  `json:"score,omitempty"`
	DownloadURL string    `json:"downloadURL"`
	FileURL     string    `json:"fileURL"`
	SnapshotURL string    `json:"snapshotURL,omitempty"`
	CreatedAt   time.Time `json:"createdAt"`

	// Caption 来自源素材（改造阶段生成，ADR-0003），详情页与署名信息一并展示
	Caption string `json:"caption"`

	// 许可证与署名（来自源素材）
	License           string `json:"license"`
	LicenseVersion    string `json:"licenseVersion"`
	LicenseURL        string `json:"licenseURL"`
	Creator           string `json:"creator"`
	CreatorURL        string `json:"creatorURL"`
	Attribution       string `json:"attribution"`
	SourceURL         string `json:"sourceURL"`
	ForeignLandingURL string `json:"foreignLandingURL"`
}

// BrowseAssetsRsp 已上架素材列表。
type BrowseAssetsRsp struct {
	Total  int64               `json:"total"`
	Assets []PublishedAssetRsp `json:"assets"`
}

// GetAssetFileReq 取素材文件：路径参数 + 原始 HTTP Range 头（空表示整文件）。
type GetAssetFileReq struct {
	AssetID string `uri:"assetID" binding:"required,max=64"`
	// Range 未经解析的 Range 请求头，服务层解析为偏移/长度后按段读取对象。
	Range string `json:"-"`
}

// AssetFileRsp 素材文件内容。Range 命中时 Data 为对应切片，Partial=true，
// Start 为切片起始偏移，TotalSize 为对象完整字节数；否则 Data 为整文件。
type AssetFileRsp struct {
	Data        []byte
	ContentType string
	TotalSize   int64
	Start       int64
	Partial     bool
}

// DownloadAssetRsp 下载已上架素材：文件内容 + 许可证与署名元数据
// （由 HTTP 层写入响应头）。
type DownloadAssetRsp struct {
	AssetFileRsp
	FileName       string
	SourceURL      string
	Creator        string
	CreatorURL     string
	License        string
	LicenseVersion string
	LicenseURL     string
	Attribution    string
}

// ExportItem 导出选择项（票 #118，spec material-lineage §4.1）：谱系上的
// 阶段产物。kind 覆盖 source/caption/variant/snapshot/log；caption 的 attempt
// 指第几次尝试（缺省最新），variant/snapshot 的 attempt 随素材文档。
type ExportItem struct {
	Kind    string `json:"kind" binding:"required,oneof=source caption variant snapshot log" example:"variant"`
	ID      string `json:"id" binding:"required,max=128" example:"665f1a2b3c4d5e6f70819999"`
	Attempt int32  `json:"attempt,omitempty" example:"2"`
}

// CreateExportReq 发起批量导出（票 #36 引入；票 #118 扩展为按谱系选择，spec
// material-lineage §4.1）：items 勾选阶段产物，assetIDs 为旧契约（兼容，折算为
// variant 项与 items 合并）。单包选择项上限 500 条且打包字节上限 1 GiB（条数
// 绑定层逐字段校验 + 服务层合并总数校验；体积由服务层对对象 Head 真实大小求和）。
// 任意状态可导出；未上架项由调用方显式选择。
type CreateExportReq struct {
	Items []ExportItem `json:"items,omitempty" binding:"omitempty,max=500,dive"`
	// 旧契约（票 #36）：等价于一组 variant 项，与 items 合并后归一
	AssetIDs []string `json:"assetIDs,omitempty" binding:"omitempty,max=500,dive,max=128" example:"665f1a2b3c4d5e6f70819999,665f1a2b3c4d5e6f70819998"`
	// IncludeUpstream 补全选中项的上游（源文件与对应尝试 caption），缺省 true
	IncludeUpstream *bool `json:"includeUpstream,omitempty" example:"true"`
	// IncludeDownstream 完整谱系（#119）：选中 source 时带入该源全部尝试的
	// 变体/快照/caption/日志（含 superseded 与 rejected），缺省 false
	IncludeDownstream *bool `json:"includeDownstream,omitempty" example:"false"`
	// IncludeLogs 随包附流程日志（每源一份 JSONL，spec §5），缺省 true
	IncludeLogs *bool `json:"includeLogs,omitempty" example:"true"`
}

// CreateExportRsp 发起导出的返回：导出包 ID，状态经轮询端点查询。
type CreateExportRsp struct {
	ExportID string `json:"exportID" example:"665f1a2b3c4d5e6f70819777"`
}

// GetExportReq 查询导出包状态。
type GetExportReq struct {
	ExportID string `uri:"exportID" binding:"required,max=64"`
}

// ExportRsp 导出包状态（打包异步进行，轮询直到 ready/failed）。
// DownloadURL 由路由层补全，指向 zip 流端点。Warnings 为打包警告（图片源
// 归档失败等，票 #119：与 manifest.warnings 同步透出，其余项照常打包）。
type ExportRsp struct {
	ExportID    string   `json:"exportID" example:"665f1a2b3c4d5e6f70819777"`
	Status      string   `json:"status" example:"ready" enums:"packing,ready,failed"`
	DownloadURL string   `json:"downloadURL" example:"/v1/collector/manager/material/exports/665f1a2b3c4d5e6f70819777/file"`
	Warnings    []string `json:"warnings,omitempty"`
	// Summary 展开后的清单摘要（spec §2.2，票 #119）：打包完成后按 manifest
	// 实际打包条目按 kind 计数回读（含 upstream/downstream 补全项）
	Summary *ExportSummaryRsp `json:"summary,omitempty"`
}

// ExportSummaryRsp 导出包展开后的清单摘要（打包完成 ready 后回读；spec §2.2）：
// 按 manifest 实际打包条目按 kind 计数，warnings 与 zip 字节数在响应顶层。
type ExportSummaryRsp struct {
	SourceCount   int32 `json:"sourceCount" example:"1"`
	CaptionCount  int32 `json:"captionCount" example:"2"`
	VariantCount  int32 `json:"variantCount" example:"8"`
	SnapshotCount int32 `json:"snapshotCount" example:"1"`
	LogCount      int32 `json:"logCount" example:"1"`
}

// ExportFileRsp 导出包 zip 内容（HTTP 层直接写响应体）。
type ExportFileRsp struct {
	Data        []byte
	ContentType string
	FileName    string
}

// ListMaterialEventsReq 流程事件查询（spec material-lineage §5，票 #116/#117）：
// 谱系锚点 sourceID/taskID/assetID 均可省略——全省略即全局事件流（审计日志
// 页，最新在前）；给锚点时多锚点之间为 OR（同一素材的谱系事件分散在三个
// 维度，详情页按谱系聚合一次取全）；taskID 可重复传（?taskID=a&taskID=b，
// #117：日志页签把采集任务与历次改造任务一并纳入，任务级事件只落 task_id）；
// stage 可选过滤、after 为 RFC3339 增量游标（返回 at > after 的事件）与锚点
// 取值为 AND；order 缺省 asc（游标轮询语义），desc 供全局页最新在前；
// offset/limit 分页，limit ≤200。
type ListMaterialEventsReq struct {
	SourceID string   `form:"sourceID" binding:"omitempty,max=64"`
	TaskIDs  []string `form:"taskID" binding:"omitempty,max=64,dive,max=64"`
	AssetID  string   `form:"assetID" binding:"omitempty,max=64"`
	Stage    string   `form:"stage" binding:"omitempty,oneof=collect archive caption refine screen review export"`
	Level    string   `form:"level" binding:"omitempty,oneof=info warn error"`
	Order    string   `form:"order" binding:"omitempty,oneof=asc desc"`
	After    string   `form:"after" binding:"omitempty,max=64"` // RFC3339，服务端解析
	Offset   int64    `form:"offset" binding:"omitempty,min=0"`
	Limit    int      `form:"limit" binding:"omitempty,min=1,max=200"`
}

// MaterialEventDetail 流程事件详情摘要（白名单字段，spec §5）：
// 与 mdb.EventDetail 同构（写入侧已脱敏，读取端原样透出）。
type MaterialEventDetail struct {
	Keyword    string `json:"keyword,omitempty" example:"sunset"`
	Pages      int32  `json:"pages,omitempty" example:"3"`
	Page       int32  `json:"page,omitempty" example:"2"`
	Found      int32  `json:"found,omitempty" example:"20"`
	Saved      int32  `json:"saved,omitempty" example:"15"`
	MediaType  string `json:"mediaType,omitempty" example:"image"`
	Source     string `json:"source,omitempty" example:"openverse"`
	Bytes      int64  `json:"bytes,omitempty" example:"1048576"`
	DurationMs int64  `json:"durationMs,omitempty" example:"1250"`
	// 改造/初筛/终审摘要（#117，与 mdb.EventDetail 同步扩展）
	Mode         string  `json:"mode,omitempty" example:"regeneration"`
	Profile      string  `json:"profile,omitempty" example:"image-gen"`
	Model        string  `json:"model,omitempty" example:"wanx-v1"`
	VariantNo    int32   `json:"variantNo,omitempty" example:"1"`
	Seed         int64   `json:"seed,omitempty" example:"123456789"`
	Score        float64 `json:"score,omitempty" example:"7.2"`
	Rule         string  `json:"rule,omitempty" example:"min_duration"`
	RejectReason string  `json:"rejectReason,omitempty" example:"score_below_threshold"`
	Decision     string  `json:"decision,omitempty" example:"publish" enums:"publish,reject"`
	// 终审审计摘要（票 #120，spec §6）：审核人与理由摘要随 review.decision
	// 事件透出；空理由（旧调用）缺省
	Reviewer string `json:"reviewer,omitempty" example:"admin"`
	Note     string `json:"note,omitempty" example:"构图完整，色彩符合主题"`
	Reason   string `json:"reason,omitempty" example:"duplicate"`
	Error    string `json:"error,omitempty"`
}

// MaterialEventRsp 流程事件条目（业务端与管理端同形：detail 写入侧已脱敏）。
type MaterialEventRsp struct {
	ID       string              `json:"id" example:"665f1a2b3c4d5e6f70819293"`
	SourceID string              `json:"sourceID,omitempty" example:"665f1a2b3c4d5e6f70819293"`
	TaskID   string              `json:"taskID,omitempty" example:"665f1a2b3c4d5e6f70819444"`
	AssetID  string              `json:"assetID,omitempty" example:"665f1a2b3c4d5e6f70819999"`
	Attempt  int32               `json:"attempt,omitempty" example:"1"`
	Stage    string              `json:"stage" example:"collect" enums:"collect,archive,caption,refine,screen,review,export"`
	Event    string              `json:"event" example:"collect.task.started"`
	Level    string              `json:"level" example:"info" enums:"info,warn,error"`
	At       time.Time           `json:"at"`
	Detail   MaterialEventDetail `json:"detail"`
}

// ListMaterialEventsRsp 流程事件列表（按 at 升序）。
type ListMaterialEventsRsp struct {
	Events []MaterialEventRsp `json:"events"`
}
