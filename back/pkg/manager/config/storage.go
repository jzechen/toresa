/**
 * @Time: 2026/12/11 15:30
 * @Author: jzechen
 * @File: storage.go
 * @Software: GoLand toresa
 */

package config

// StorageConfig 对象存储配置（ADR-0004：素材文件存 MinIO，元数据存 MongoDB）。
// S3 兼容协议，将来平迁云对象存储无需改代码。
type StorageConfig struct {
	// Endpoint MinIO 服务地址，如 127.0.0.1:9000
	Endpoint string `yaml:"endpoint"`
	// AccessKey 访问密钥
	AccessKey string `yaml:"accessKey"`
	// SecretKey 私有密钥
	SecretKey string `yaml:"secretKey"`
	// Bucket 素材桶名
	Bucket string `yaml:"bucket"`
	// UseSSL 是否走 HTTPS
	UseSSL bool `yaml:"useSSL"`
}
