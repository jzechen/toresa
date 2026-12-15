/**
 * @Time: 2026/12/15 12:00
 * @Author: jzechen
 * @File: sources.go
 * @Software: GoLand toresa
 */

package config

import "time"

// SourcesConfig 视频/3D 开放许可采集源配置（#73）：NASA Image and Video
// Library / Internet Archive / Wikimedia Commons（视频）与 Poly Haven（3D）。
// 四源均无鉴权；BaseURL 留空用官方地址，测试可指向假服务。
type SourcesConfig struct {
	// UserAgent 采集请求的 User-Agent（Wikimedia UA 政策强制、IA bots 指南要求）
	UserAgent string `yaml:"userAgent"`
	// RequestInterval 相邻两次源站请求的最小间隔（客户端自限速，四源共用）
	RequestInterval time.Duration `yaml:"requestInterval"`
	// PageSize 单页/单批结果数
	PageSize int `yaml:"pageSize"`
	// MaxDownloadBytes 单个源文件（或 3D 打包）下载上限
	MaxDownloadBytes int64 `yaml:"maxDownloadBytes"`

	NASABaseURL      string `yaml:"nasaBaseURL"`
	ArchiveBaseURL   string `yaml:"archiveBaseURL"`
	CommonsBaseURL   string `yaml:"commonsBaseURL"`
	PolyHavenBaseURL string `yaml:"polyhavenBaseURL"`
}
