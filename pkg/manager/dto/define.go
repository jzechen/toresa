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
