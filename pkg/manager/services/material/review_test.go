/**
 * @Time: 2026/12/11 20:00
 * @Author: jzechen
 * @File: review_test.go
 * @Software: GoLand toresa
 */

package material_test

import (
	"net/http"
	"testing"

	"github.com/jzechen/toresa/pkg/manager/mdb"
	"github.com/stretchr/testify/require"
)

// ---------------------------------------------------------------------------
// 终审（审核页裁决）与上架浏览/下载。
// 待审数据来自真实流水线（采集 → 改造，变体直接进入待审，见 T2），
// 全部以 HTTP API 序列驱动（缝隙 A）。

// refineOneSource 先采集 1 条源素材并改造出 4 个待审变体，返回变体 assetID 列表
// （按 variantNo 升序，来自既有 ListVariants 端点）。
func refineOneSource(t *testing.T, h http.Handler, mgo mdb.Interface, keyword string) (sourceID string, assetIDs []string) {
	t.Helper()
	sourceIDs := collectSomeSources(t, h, mgo, keyword, 1)

	data := doJSON(t, h, http.MethodPost, "/v1/collector/manager/material/refinements", map[string]interface{}{
		"sourceIDs":       []string{sourceIDs[0]},
		"captionProfile":  "vlm-caption",
		"generateProfile": "image-gen",
		"variantCount":    4,
	})
	taskID, _ := data["taskID"].(string)
	require.NotEmpty(t, taskID)
	terminal := waitRefinementTerminal(t, h, taskID)
	require.Equal(t, mdb.RefineTaskSucceeded, terminal["status"], "task data: %v", terminal)

	variants := doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/sources/"+sourceIDs[0]+"/variants", nil)
	assets := variants["assets"].([]interface{})
	require.Len(t, assets, 4)
	for _, a := range assets {
		asset := a.(map[string]interface{})
		require.Equal(t, mdb.AssetPendingReview, asset["status"])
		assetIDs = append(assetIDs, asset["assetID"].(string))
	}
	return sourceIDs[0], assetIDs
}

// TestDecisionPublishAndBrowse 覆盖：待审 → 上架（终审通过），
// 浏览端点只返回已上架素材且携带许可证与署名信息，待审素材不出现。
func TestDecisionPublishAndBrowse(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	_, storageCfg := startMinIOStorage(t)
	h, mgo := newRefineTestEngine(t, fakeOV, fakeGen, storageCfg)

	sourceID, assetIDs := refineOneSource(t, h, mgo, "dog")

	// 尚无已上架素材
	browse := doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/assets", nil)
	require.Equal(t, float64(0), browse["total"])

	// 终审通过：待审 → 上架
	doJSON(t, h, http.MethodPost, "/v1/collector/manager/material/assets/"+assetIDs[0]+"/decision",
		map[string]interface{}{"decision": "publish"})

	// 浏览：仅返回该已上架素材，并携带源素材的许可证与署名信息
	browse = doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/assets", nil)
	require.Equal(t, float64(1), browse["total"])
	assets := browse["assets"].([]interface{})
	require.Len(t, assets, 1)
	published := assets[0].(map[string]interface{})
	require.Equal(t, assetIDs[0], published["assetID"])
	require.Equal(t, sourceID, published["sourceID"])
	require.Equal(t, mdb.AssetPublished, published["status"])
	require.Equal(t, "by", published["license"], "license 应来自源素材")
	require.Equal(t, "4.0", published["licenseVersion"])
	require.NotEmpty(t, published["licenseURL"])
	require.NotEmpty(t, published["creator"], "作者应来自源素材（署名义务）")
	require.NotEmpty(t, published["attribution"])
	require.NotEmpty(t, published["sourceURL"], "来源 URL 应来自源素材")
	require.Contains(t, published["downloadURL"], assetIDs[0])

	// 其余待审变体不出现在浏览端点
	require.NotContains(t, browseAssetIDs(browse), assetIDs[1])

	// 变体查询端点上该素材状态已上架（保留记录）
	variants := doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/sources/"+sourceID+"/variants", nil)
	statuses := map[string]bool{}
	for _, a := range variants["assets"].([]interface{}) {
		asset := a.(map[string]interface{})
		statuses[asset["status"].(string)] = true
	}
	require.True(t, statuses[mdb.AssetPublished], "published variant should be listed")
	require.True(t, statuses[mdb.AssetPendingReview], "pending variants should remain")
}

func browseAssetIDs(browse map[string]interface{}) []string {
	var ids []string
	if assets, ok := browse["assets"].([]interface{}); ok {
		for _, a := range assets {
			asset := a.(map[string]interface{})
			ids = append(ids, asset["assetID"].(string))
		}
	}
	return ids
}
