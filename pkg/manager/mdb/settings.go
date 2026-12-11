/**
 * @Time: 2026/12/12 00:30
 * @Author: jzechen
 * @File: settings.go
 * @Software: GoLand toresa
 */

package mdb

import (
	"time"

	"github.com/jzechen/toresa/pkg/manager/dto"
)

// settings 集合文档模型（ADR-0006）：一配置节一文档，`_id` 为节名。
// 配置节正文形状复用 dto 的 json/bson 双 tag 定义（spec §4：避免两套定义），
// 文档外壳（_id/updated_at）在此定义。

// GenerationSettingsDoc generation 配置节文档。
type GenerationSettingsDoc struct {
	Id_       string                       `bson:"_id"` // 恒为 "generation"
	Profiles  []dto.ProviderProfileSetting `bson:"profiles"`
	Screening dto.ScreeningSetting         `bson:"screening"`
	UpdatedAt time.Time                    `bson:"updated_at"`
}

// AgentSettingsDoc agent 配置节文档（spec §8：主备端点、apiKey、护栏上限）。
// 正文字段平铺在文档顶层，与 generation 节一致。
type AgentSettingsDoc struct {
	Id_              string                   `bson:"_id"` // 恒为 "agent"
	Primary          dto.AgentEndpointSetting `bson:"primary"`
	Fallback         dto.AgentEndpointSetting `bson:"fallback"`
	MaxToolRounds    int                      `bson:"maxToolRounds"`
	MaxRefineSources int                      `bson:"maxRefineSources"`
	UpdatedAt        time.Time                `bson:"updated_at"`
}
