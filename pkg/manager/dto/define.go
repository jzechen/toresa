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
	UserID   string `json:"userID" binding:"required,max=32"`
	Password string `json:"password" binding:"required,max=32"`
}

/// TODO: add common data struct here, like the protobuf files, json struct definition...

// CreateCollectTaskReq 创建采集任务：关键词、页数、许可范围。
// 页数上限 12：Openverse 单 query 最多可见约 12 页结果。
type CreateCollectTaskReq struct {
	Keyword  string   `json:"keyword" binding:"required,max=200"`
	Pages    int      `json:"pages" binding:"required,min=1,max=12"`
	Licenses []string `json:"licenses" binding:"required,min=1,max=16"`
}

// CreateCollectTaskRsp 创建采集任务的返回。
type CreateCollectTaskRsp struct {
	TaskID string `json:"taskID"`
}

// GetCollectTaskReq 查询采集任务进度。
type GetCollectTaskReq struct {
	TaskID string `uri:"taskID" binding:"required,max=64"`
}

// CollectTaskRsp 采集任务进度。
type CollectTaskRsp struct {
	TaskID     string   `json:"taskID"`
	Status     string   `json:"status"`
	Keyword    string   `json:"keyword"`
	Pages      int32    `json:"pages"`
	DonePages  int32    `json:"donePages"`
	FoundCount int32    `json:"foundCount"`
	SavedCount int32    `json:"savedCount"`
	Licenses   []string `json:"licenses"`
	Error      string   `json:"error,omitempty"`
}

// TriggerRefinementReq 对一批源素材触发改造：Caption → 再生成（ADR-0003）。
// 变体数 4~8；本票不做初筛，全部变体直接进入待审。
type TriggerRefinementReq struct {
	SourceIDs       []string `json:"sourceIDs" binding:"required,min=1,max=100"`
	CaptionProfile  string   `json:"captionProfile" binding:"required,max=64"`
	GenerateProfile string   `json:"generateProfile" binding:"required,max=64"`
	VariantCount    int      `json:"variantCount" binding:"required,min=4,max=8"`
}

// TriggerRefinementRsp 触发改造的返回。
type TriggerRefinementRsp struct {
	TaskID string `json:"taskID"`
}

// GetRefinementReq 查询改造任务进度。
type GetRefinementReq struct {
	TaskID string `uri:"taskID" binding:"required,max=64"`
}

// RefinementRsp 改造任务进度。
type RefinementRsp struct {
	TaskID          string   `json:"taskID"`
	Status          string   `json:"status"`
	CaptionProfile  string   `json:"captionProfile"`
	GenerateProfile string   `json:"generateProfile"`
	VariantCount    int32    `json:"variantCount"`
	Total           int32    `json:"total"`
	DoneCount       int32    `json:"doneCount"`
	SucceededCount  int32    `json:"succeededCount"`
	FailedCount     int32    `json:"failedCount"`
	Error           string   `json:"error,omitempty"`
	SourceIDs       []string `json:"sourceIDs"`
}

// GetSourceMaterialReq 查询单条源素材（含 Caption 与改造状态）。
type GetSourceMaterialReq struct {
	SourceID string `uri:"sourceID" binding:"required,max=64"`
}

// SourceMaterialRsp 源素材详情。
type SourceMaterialRsp struct {
	SourceID          string    `json:"sourceID"`
	MediaType         string    `json:"mediaType"`
	Title             string    `json:"title"`
	SourceURL         string    `json:"sourceURL"`
	ForeignLandingURL string    `json:"foreignLandingURL"`
	License           string    `json:"license"`
	LicenseVersion    string    `json:"licenseVersion"`
	LicenseURL        string    `json:"licenseURL"`
	Creator           string    `json:"creator"`
	CreatorURL        string    `json:"creatorURL"`
	Attribution       string    `json:"attribution"`
	Caption           string    `json:"caption,omitempty"`
	Status            string    `json:"status"`
	RefineError       string    `json:"refineError,omitempty"`
	CollectedAt       time.Time `json:"collectedAt"`
}

// ListVariantsReq 查询某源素材产出的全部变体（含完整生成参数）。
type ListVariantsReq struct {
	SourceID string `uri:"sourceID" binding:"required,max=64"`
}

// ListVariantsRsp 源素材的变体列表。
type ListVariantsRsp struct {
	Assets []AssetRsp `json:"assets"`
}

// AssetRsp 变体详情：生成参数（profile、模型、prompt、seed）可追溯（ADR-0003），
// 含初筛结果（美学分与淘汰原因）。
type AssetRsp struct {
	AssetID      string    `json:"assetID"`
	SourceID     string    `json:"sourceID"`
	TaskID       string    `json:"taskID"`
	VariantNo    int32     `json:"variantNo"`
	Status       string    `json:"status"`
	StorageKey   string    `json:"storageKey"`
	Profile      string    `json:"profile"`
	Model        string    `json:"model"`
	Prompt       string    `json:"prompt"`
	Seed         int64     `json:"seed"`
	Score        float64   `json:"score"`
	RejectReason string    `json:"rejectReason,omitempty"`
	CreatedAt    time.Time `json:"createdAt"`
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
type DecideAssetReq struct {
	AssetID  string `uri:"assetID" binding:"required,max=64"`
	Decision string `json:"decision" form:"decision" binding:"required,oneof=publish reject"`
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

// GetAssetFileReq 取素材文件（审核页预览与下载共用路径参数）。
type GetAssetFileReq = AssetURIReq

// AssetFileRsp 素材文件内容。
type AssetFileRsp struct {
	Data        []byte
	ContentType string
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
