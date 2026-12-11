/**
 * @Time: 2023/10/20 16:48
 * @Author: jzechen
 * @File: contants.go
 * @Software: GoLand collector
 */

package contants

import "time"

const (
	DefaultK8sClientQPS   = 50
	DefaultK8sClientBurst = 100

	DefaultServerAddr = "0.0.0.0"
	DefaultServerPort = 9302

	DefaultDriveType = "chrome"
	DefaultDrivePort = 9005
	DefaultDrivePath = "/browser"

	// Openverse 采集默认值：
	// 匿名 page_size 上限 20，自限速 500ms（远低于 100/min 的突发限额），
	// 许可范围默认商用安全集合（非商用定位，见 ADR-0001）
	DefaultOpenverseBaseURL         = "https://api.openverse.org/v1"
	DefaultOpenversePageSize        = 20
	DefaultOpenverseRequestInterval = 500 * time.Millisecond

	// 管理端（ADR-0006）
	DefaultAdminUsername = "admin"
	DefaultAdminTokenTTL = 24 * time.Hour

	// agent 护栏上限（spec §8：单轮 tool-call ≤ 8 轮，改造批 sourceIDs ≤ 20）
	DefaultAgentMaxToolRounds    = 8
	DefaultAgentMaxRefineSources = 20
)

// DefaultOpenverseLicenses 默认许可范围（slice 无法作为 const）
var DefaultOpenverseLicenses = []string{"by", "by-sa", "cc0", "pdm"}
