/**
 * @Time: 2023/10/20 16:29
 * @Author: jzechen
 * @File: define.go
 * @Software: GoLand collector
 */

package dto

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
