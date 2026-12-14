/**
 * OpenAPI spec 端点（ADR：spec 由 swag 注解生成并提交 docs/openapi.json）。
 * 仅暴露 raw JSON，不提供 Swagger UI（避免引入 gin-swagger 依赖）。
 */
package gin

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/jzechen/toresa/pkg/manager/server/engine/gin/docsapi"
)

// openapiSpec 返回 manager 全部 HTTP 端点的 OpenAPI(Swagger 2.0) spec。
func (g *Engine) openapiSpec(ctx *gin.Context) {
	ctx.Data(http.StatusOK, "application/json; charset=utf-8", docsapi.Spec)
}
