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

	// 视频/3D 开放许可采集源默认值（#73）：四个源均无鉴权 REST，
	// 统一保守自限速 1 req/s——Commons 合规 UA 上限 200/min，IA/NASA/PolyHaven
	// 无官方数字，从紧（来源核验见 docs/integrations/cc-video-3d-sources.md）。
	// UA 须可识别（Wikimedia UA 政策强制；IA bots 指南同要求）。
	DefaultSourcesUserAgent       = "toresa-collector/0.1 (+https://github.com/jzechen/toresa)"
	DefaultSourcesRequestInterval = 1 * time.Second
	DefaultSourcesPageSize        = 20
	// 视频/3D 源文件与 3D glTF 打包的下载上限（防御异常大文件；超限按失败
	// 处理不入库——CODING_STANDARDS 规则 7 限界读取）
	DefaultSourcesMaxDownloadBytes = 200 << 20 // 200 MiB

	DefaultNASABaseURL      = "https://images-api.nasa.gov"
	DefaultArchiveBaseURL   = "https://archive.org"
	DefaultCommonsBaseURL   = "https://commons.wikimedia.org"
	DefaultPolyHavenBaseURL = "https://api.polyhaven.com"

	// 管理端（ADR-0006）
	DefaultAdminUsername = "admin"
	DefaultAdminTokenTTL = 24 * time.Hour

	// agent 护栏上限（spec §8：单轮 tool-call ≤ 8 轮，改造批 sourceIDs ≤ 20）
	DefaultAgentMaxToolRounds    = 8
	DefaultAgentMaxRefineSources = 20

	// AgentContextWindow 发送给模型的上下文窗口：最近 N 条消息（spec §8：
	// 滚动窗口省 token，库内保留全量）
	AgentContextWindow = 100

	// AgentStreamDelta 流式形态开关：true = 向上游请求流式响应、逐段转发
	// delta 帧；false = 整轮完成后一次性发单 delta 帧（降级形态）。
	// tools+stream 实测留 T11 定夺（票 #37：本机无真实凭据），两种形态均实现。
	AgentStreamDelta = true

	// AgentSummaryRunes 会话列表摘要的最大字符数（取首条用户消息截断）
	AgentSummaryRunes = 50

	// AgentConfirmTTL 确认卡有效期（spec §8：confirmID 10 分钟，过期拒绝）
	AgentConfirmTTL = 10 * time.Minute
)

// DefaultOpenverseLicenses 默认许可范围（slice 无法作为 const）
var DefaultOpenverseLicenses = []string{"by", "by-sa", "cc0", "pdm"}
