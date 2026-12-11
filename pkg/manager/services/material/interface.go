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

// Interface 素材域服务接口：本票覆盖采集任务端点，
// 改造触发、审核队列、裁决、上架浏览由后续服务/端点在同一域内扩展。
type Interface interface {
	// CreateCollectTask 创建并触发一次 Openverse 源素材采集任务
	CreateCollectTask(ctx context.Context, req *dto.CreateCollectTaskReq) (*dto.CreateCollectTaskRsp, error)
	// GetCollectTask 查询采集任务进度
	GetCollectTask(ctx context.Context, req *dto.GetCollectTaskReq) (*dto.CollectTaskRsp, error)
}
