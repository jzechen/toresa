/**
 * @Time: 2026/12/11 10:00
 * @Author: jzechen
 * @File: openverse.go
 * @Software: GoLand toresa
 */

package config

import "time"

// OpenverseConfig Openverse 聚合 API 采集配置：
// API key（OAuth2 client credentials，匿名也可跑）、限速参数与许可范围。
type OpenverseConfig struct {
	// BaseURL Openverse API 根地址，默认官方地址，测试可指向假服务
	BaseURL string `yaml:"baseURL"`
	// ClientID OAuth2 client_id，留空则匿名访问（受更严限速）
	ClientID string `yaml:"clientID"`
	// ClientSecret OAuth2 client_secret
	ClientSecret string `yaml:"clientSecret"`
	// PageSize 单页结果数，匿名上限 20
	PageSize int `yaml:"pageSize"`
	// RequestInterval 相邻两次 Openverse 请求的最小间隔（客户端自限速）
	RequestInterval time.Duration `yaml:"requestInterval"`
	// Licenses 采集的许可范围，如 by/by-sa/cc0/pdm
	Licenses []string `yaml:"licenses"`
}
