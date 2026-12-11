/**
 * @Time: 2026/12/11 23:30
 * @Author: jzechen
 * @File: interface.go
 * @Software: GoLand toresa
 */

package admin

import (
	"context"

	"github.com/jzechen/toresa/pkg/manager/dto"
)

// Interface 管理端域服务接口：登录与受保护的管理端能力。
type Interface interface {
	// AdminLogin 校验管理员账号密码，签发 HS256 JWT
	AdminLogin(ctx context.Context, req *dto.AdminLoginReq) (*dto.AdminLoginRsp, error)
	// Ping 受保护路由占位：T3（settings）/ T4 的管理端端点挂在同一 JWT 组下
	Ping(ctx context.Context, req *dto.NullRsp) (*dto.NullRsp, error)
	// GetGenerationSettings 查看生成配置（密钥掩码，settings 文档覆盖 yaml）
	GetGenerationSettings(ctx context.Context, req *dto.NullRsp) (*dto.GenerationSettings, error)
	// PutGenerationSettings 保存生成配置并热生效（apiKey 传 "" 保留旧值）
	PutGenerationSettings(ctx context.Context, req *dto.GenerationSettings) (*dto.ApplySettingsRsp, error)
	// GetAgentSettings 查看 agent 配置（密钥掩码，T10 agent 票的配置来源）
	GetAgentSettings(ctx context.Context, req *dto.NullRsp) (*dto.AgentSettings, error)
	// PutAgentSettings 保存 agent 配置并热生效（apiKey 传 "" 保留旧值）
	PutAgentSettings(ctx context.Context, req *dto.AgentSettings) (*dto.ApplySettingsRsp, error)
}
