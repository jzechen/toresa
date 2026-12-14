/**
 * @Time: 2023/10/20 15:39
 * @Author: jzechen
 * @File: main.go
 * @Software: GoLand collector
 */

// swag general info（swag init -g 本文件）：manager 全部 HTTP 端点的 OpenAPI 描述，
// spec 生成命令见 docs/openapi.json 同目录（仓库根 docs/）。
//
//	@title						toresa manager API
//	@version					1.0
//	@description				toresa 素材采集/改造/终审/导出与 agent 会话的 manager HTTP API。
//	@description				统一 JSON 响应信封：{"code":0,"msg":"Success","data":...,"module":"..."}；
//	@description				业务错误经 ErrorHandler 映射为 4xx/5xx JSON（code 为 errcode 枚举值）。
//	@description				素材域（material）业务端匿名；管理端（admin）挂 JWT 鉴权（ADR-0006）；
//	@description				agent 域业务端匿名，发送消息与确认卡为 POST SSE 流（text/event-stream）。
//	@BasePath					/
//	@securityDefinitions.apikey	BearerAuth
//	@in							header
//	@name						Authorization
//	@description				管理端 JWT 鉴权（ADR-0006）：请求头 `Authorization: Bearer <jwt>`，
//	@description				由 POST /v1/collector/manager/admin/auth/login 签发（HS256）。
package main

import (
	"github.com/jzechen/toresa/cmd/manager/cmd"
	"k8s.io/apimachinery/pkg/util/rand"
	"k8s.io/component-base/logs"
	"os"
	"time"
)

func main() {
	rand.Seed(time.Now().UnixNano())

	command := cmd.NewCollectorManager()

	// TODO: once we switch everything over to Cobra commands, we can go back to calling
	// utilflag.InitFlags() (by removing its pflag.Parse() call). For now, we have to set the
	// normalize func and add the go flag set by hand.
	// utilflag.InitFlags()
	logs.InitLogs()
	defer logs.FlushLogs()

	if err := command.Execute(); err != nil {
		os.Exit(1)
	}
}
