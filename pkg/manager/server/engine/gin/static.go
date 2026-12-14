/**
 * @Time: 2026/12/14 10:00
 * @Author: jzechen
 * @File: static.go
 * @Software: GoLand toresa
 */

package gin

import (
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/gin-gonic/gin"
)

// apiPrefix 业务 API 路由前缀：SPA 兜底不得触碰该前缀的请求，
// API 行为与 webRoot 为空的 API-only 模式完全一致。
const apiPrefix = "/v1/"

// default404Body gin 默认 NoRoute 响应体：API 前缀与非 GET/HEAD 请求沿用，
// 保证静态托管开关不改变未匹配 API 路径的既有响应。
const default404Body = "404 page not found"

// indexPage 前端入口页文件名（SPA fallback 的回退目标）。
const indexPage = "index.html"

// assetExts 视为前端构建产物的扩展名（小写）：这类路径缺失时直接 404，
// 不回退入口页。仅此白名单生效——不能以「末段含点」判定是静态资产，
// 否则带点的业务深链（如 sourceID 含点）会被误判 404 而拿不到入口页。
var assetExts = map[string]struct{}{
	".html": {}, ".htm": {}, ".js": {}, ".mjs": {}, ".css": {}, ".map": {},
	".json": {}, ".txt": {}, ".xml": {}, ".webmanifest": {},
	".png": {}, ".jpg": {}, ".jpeg": {}, ".gif": {}, ".svg": {},
	".ico": {}, ".webp": {}, ".avif": {},
	".woff": {}, ".woff2": {}, ".ttf": {}, ".eot": {}, ".otf": {},
}

// webRoot 前端构建产物目录（server.webRoot 配置注入，SetWebRoot）。
// 为空表示不托管前端（API-only）：开发期前端由 vite dev server 提供、
// 靠 CORS 放行，不受影响。
var webRoot string

// SetWebRoot 注入静态根目录，在服务构造期与 rate.InitRateLimiter、InitCORS、
// InitJWT 一同调用。空值（默认）= API-only，不注册任何静态路由。
func SetWebRoot(dir string) {
	webRoot = dir
}

// serveWeb 静态托管兜底（spec #45 / 票 #54，仅在 webRoot 非空时注册到 NoRoute）：
//   - API 前缀与非 GET/HEAD：gin 默认 404，与 API-only 模式一致；
//   - 命中静态文件：直出（http.ServeContent，带 Content-Type/Last-Modified）；
//   - 构建资产扩展名（assetExts 白名单）但文件缺失：404——回退入口页只会让
//     浏览器拿到 HTML 报 MIME 错，真实缺失的 js/css 等构建资产明确 404；
//   - 其余路径（含末段带点的业务深链，如含点的 sourceID）：回退入口页，
//     BrowserRouter 深链与刷新不 404。
func (g *Engine) serveWeb(ctx *gin.Context) {
	req := ctx.Request
	if strings.HasPrefix(req.URL.Path, apiPrefix) ||
		(req.Method != http.MethodGet && req.Method != http.MethodHead) {
		ctx.String(http.StatusNotFound, default404Body)
		return
	}

	// path.Clean 以 "/" 起头消解 ".."，使解析结果恒为 webRoot 内的绝对子路径
	// （目录穿越防护，见下方 Rel 复核）
	rel := path.Clean("/" + req.URL.Path)
	full := filepath.Join(webRoot, filepath.FromSlash(rel))
	if sub, err := filepath.Rel(webRoot, full); err != nil || strings.HasPrefix(sub, "..") {
		ctx.String(http.StatusNotFound, default404Body)
		return
	}

	if info, err := os.Stat(full); err == nil && !info.IsDir() {
		ctx.File(full)
		return
	}

	// 静态资产缺失（构建产物扩展名白名单）不回退入口页；
	// 其余带点路径（如含点的 sourceID 深链）仍回退入口页
	if _, isAsset := assetExts[strings.ToLower(path.Ext(rel))]; isAsset {
		ctx.String(http.StatusNotFound, default404Body)
		return
	}

	ctx.File(filepath.Join(webRoot, indexPage))
}
