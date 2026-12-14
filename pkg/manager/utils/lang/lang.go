/**
 * 用户文案语言包（ADR-0009）：
 * - 语言包是用户可见文案的唯一来源；errcode 的 stringer 文本仅作开发者日志标识。
 * - Accept-Language 中间件按请求协商语言（缺失/不支持回退中文），Localizer 存入 gin.Context。
 * - 错误响应收口（middleware.ErrorHandler / response 包）按 errcode 名查语言包翻译 msg。
 * - agent 会话的 LLM 内容不进本语言包（内容语言由 prompt 与用户输入决定，非接口文案）。
 */
package lang

import (
	"embed"
	"encoding/json"
	"fmt"

	"github.com/gin-gonic/gin"
	"github.com/jzechen/toresa/pkg/manager/utils/errcode"
	"github.com/nicksnyder/go-i18n/v2/i18n"
	"golang.org/x/text/language"
)

//go:embed locales/*.json
var localeFS embed.FS

const localizerKey = "toresa.lang.localizer"

// bundleDefault 默认语言中文：请求缺失 Accept-Language 或语言包缺键时回退。
var (
	bundle  *i18n.Bundle
	matcher language.Matcher
)

func init() {
	bundle = i18n.NewBundle(language.Chinese)
	bundle.RegisterUnmarshalFunc("json", json.Unmarshal)
	// 默认语言（zh）的消息也走语言包文件，保证「语言包是唯一文案来源」
	if _, err := bundle.LoadMessageFileFS(localeFS, "locales/zh.json"); err != nil {
		panic(fmt.Sprintf("load zh language pack: %v", err))
	}
	if _, err := bundle.LoadMessageFileFS(localeFS, "locales/en.json"); err != nil {
		panic(fmt.Sprintf("load en language pack: %v", err))
	}
	matcher = language.NewMatcher([]language.Tag{language.Chinese, language.English})
}

// Middleware 解析 Accept-Language 并把 Localizer 存入请求上下文；
// 必须先于任何会写响应文案的中间件/处理器注册。
func Middleware() gin.HandlerFunc {
	return func(ctx *gin.Context) {
		tag, _ := language.MatchStrings(matcher, ctx.GetHeader("Accept-Language"))
		ctx.Set(localizerKey, i18n.NewLocalizer(bundle, tag.String()))
		ctx.Next()
	}
}

// T 按语言包翻译指定键；键缺失等异常时回退键名本身（最后兜底，正常不触发）。
func T(ctx *gin.Context, key string) string {
	loc := localizerOf(ctx)
	if loc == nil {
		return key
	}
	msg, err := loc.Localize(&i18n.LocalizeConfig{MessageID: key})
	if err != nil {
		return key
	}
	return msg
}

// TCode 按 errcode 名（stringer 标识）作为语言包键翻译。
func TCode(ctx *gin.Context, ec errcode.ErrCode) string {
	loc := localizerOf(ctx)
	if loc == nil {
		return ec.String()
	}
	msg, err := loc.Localize(&i18n.LocalizeConfig{MessageID: ec.String()})
	if err != nil {
		return ec.String()
	}
	return msg
}

func localizerOf(ctx *gin.Context) *i18n.Localizer {
	v, ok := ctx.Get(localizerKey)
	if !ok {
		return nil
	}
	loc, _ := v.(*i18n.Localizer)
	return loc
}
