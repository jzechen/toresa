/**
 * @Time: 2026/12/16 22:30
 * @Author: jzechen
 * @File: dto_isomorphism_test.go
 * @Software: GoLand toresa
 */

package mdb

import (
	"reflect"
	"strings"
	"testing"

	"github.com/jzechen/toresa/pkg/manager/dto"
	"github.com/stretchr/testify/require"
)

// mdb ↔ dto 字段同构兜底（code-review S3）：两侧字段靠手工逐项拷贝（如
// materialEventToRsp 的 detail 投影），无编译期约束——一侧加了字段另一侧
// 漏加/漏拷会静默丢数据。此处反射断言两侧 tag key 集合与字段类型同构；
// 新增字段只改一侧即在此红。key 风格不同（bson snake_case / json camelCase），
// 归一化（去下划线转小写）后对照；确需差异的字段进豁免清单（当前为空）。

// isoKey 归一化 bson/json tag key，跨命名风格对照。
func isoKey(s string) string {
	return strings.ReplaceAll(strings.ToLower(s), "_", "")
}

// isoFieldMap 结构体字段的 tag key（去掉 options）→ Go 类型映射；无 tag 或
// 显式 "-" 的字段不参与对照（显式豁免）。
func isoFieldMap(t reflect.Type, tag string) map[string]reflect.Type {
	out := make(map[string]reflect.Type, t.NumField())
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		name, _, _ := strings.Cut(f.Tag.Get(tag), ",")
		if name == "" || name == "-" {
			continue
		}
		out[isoKey(name)] = f.Type
	}
	return out
}

// TestEventDetailDTOIsomorphism mdb.EventDetail（material_events.detail 落库
// 形态）与 dto.MaterialEventDetail（GET /material/events 响应形态）同构：
// detail 白名单扩字段时两侧同步，响应投影不漏项。
func TestEventDetailDTOIsomorphism(t *testing.T) {
	require.Equal(t,
		isoFieldMap(reflect.TypeOf(EventDetail{}), "bson"),
		isoFieldMap(reflect.TypeOf(dto.MaterialEventDetail{}), "json"),
		"EventDetail 与 MaterialEventDetail 字段集合同构（bson key ↔ json key 归一化后）",
	)
}

// TestExportItemDTOIsomorphism mdb.ExportItem（exports.items 落库形态）与
// dto.ExportItem（POST /material/exports 请求形态）同构：选择项契约扩字段
// 时两侧同步。
func TestExportItemDTOIsomorphism(t *testing.T) {
	require.Equal(t,
		isoFieldMap(reflect.TypeOf(ExportItem{}), "bson"),
		isoFieldMap(reflect.TypeOf(dto.ExportItem{}), "json"),
		"ExportItem 与 dto.ExportItem 字段集合同构",
	)
}
