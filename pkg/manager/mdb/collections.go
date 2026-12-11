/**
 * @Time: 2026/12/11 10:00
 * @Author: jzechen
 * @File: collections.go
 * @Software: GoLand toresa
 */

package mdb

// MongoDB 集合名集中定义，避免散落各处的裸字符串。
const (
	// SourceMaterialCollection 源素材集合
	SourceMaterialCollection = "source_material"
	// CollectTaskCollection 采集任务集合
	CollectTaskCollection = "collect_task"
	// RefineTaskCollection 改造任务集合
	RefineTaskCollection = "refine_task"
	// AssetCollection 素材（变体）集合
	AssetCollection = "asset"
)
