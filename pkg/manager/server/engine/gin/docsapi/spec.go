/**
 * OpenAPI spec 原文件（手写维护，非 swag 生成产物；swag init 只覆盖 docs.go/swagger.json）。
 * 供 gin 端点裸输出 spec（router.go 的 openapiSpec handler），spec 由 `make openapi`
 * 重新生成并同步到 docs/openapi.json（CI 校验未过期）。
 */
package docsapi

import _ "embed"

//go:embed swagger.json
var Spec []byte
