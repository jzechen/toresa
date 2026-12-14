/**
 * @Time: 2026/12/11 21:00
 * @Author: jzechen
 * @File: browse_test.go
 * @Software: GoLand toresa
 */

package material_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/jzechen/toresa/pkg/manager/mdb"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
)

// ---------------------------------------------------------------------------
// 已上架素材浏览（web 网格页数据源）：keyword/mediaType/license 过滤、
// createdAt/score 排序与分页。已上架数据来自真实流水线
// （采集 → 改造 → 终审 publish，缝隙 A）。

// publishAll 依次终审通过一组待审素材（decision 端点已迁入管理端 JWT 组，票 #39）。
func publishAll(t *testing.T, h http.Handler, token string, assetIDs []string) {
	t.Helper()
	for _, id := range assetIDs {
		require.Equal(t, http.StatusOK, postDecision(t, h, token, id, "publish", "json"))
	}
}

// shapePublishedAssets 直查 Mongo，为已上架素材写入确定的初筛分数与 created_at，
// 并把指定源素材的 license 改写为给定值（fake 采集统一为 by），
// 使过滤/排序结果可被独立预期（测试的期望值来自此处给定的字面量，而非实现推算）。
func shapePublishedAssets(t *testing.T, mgo mdb.Interface, scores map[string]float64, createdAt map[string]time.Time, licenseBySource map[string]string) {
	t.Helper()
	assetColl, err := mgo.GetCollection("toresa_test", mdb.AssetCollection)
	require.NoError(t, err)
	for id, score := range scores {
		set := bson.D{{Key: "score", Value: score}}
		if at, ok := createdAt[id]; ok {
			set = append(set, bson.E{Key: "created_at", Value: at})
		}
		res, err := assetColl.UpdateOne(context.Background(), bson.D{{Key: "_id", Value: id}}, bson.D{{Key: "$set", Value: set}})
		require.NoError(t, err)
		require.Equal(t, int64(1), res.MatchedCount, "asset %s should exist", id)
	}
	sourceColl, err := mgo.GetCollection("toresa_test", mdb.SourceMaterialCollection)
	require.NoError(t, err)
	for sourceID, license := range licenseBySource {
		res, err := sourceColl.UpdateOne(context.Background(),
			bson.D{{Key: "_id", Value: sourceID}},
			bson.D{{Key: "$set", Value: bson.D{{Key: "license", Value: license}}}})
		require.NoError(t, err)
		require.Equal(t, int64(1), res.MatchedCount, "source %s should exist", sourceID)
	}
}

// TestBrowseAssetsKeywordLicenseFilter 覆盖：keyword（prompt/title 模糊、大小写不敏感）
// 与 license（多值逗号分隔）过滤，以及网格数据正确性（Caption/署名/生成参数随行返回）。
func TestBrowseAssetsKeywordLicenseFilter(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	_, storageCfg := startMinIOStorage(t)
	h, mgo := newAdminRefineTestEngine(t, fakeOV, fakeGen, storageCfg)
	token := reviewQueueLogin(t, h)

	_, dogAssets := refineOneSource(t, h, mgo, "dog")
	sourceCat, catAssets := refineOneSource(t, h, mgo, "cat")
	require.Len(t, dogAssets, 4)
	require.Len(t, catAssets, 4)

	// 终审：dog 全部上架（4），cat 上架前 2 个（共 6 个已上架）
	publishAll(t, h, token, dogAssets)
	publishAll(t, h, token, catAssets[:2])

	// cat 源素材 license 改为 cc0（fake 采集统一为 by）
	base := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	shapePublishedAssets(t, mgo,
		map[string]float64{
			dogAssets[0]: 4.5, dogAssets[1]: 3.0, dogAssets[2]: 3.9, dogAssets[3]: 4.1,
			catAssets[0]: 2.5, catAssets[1]: 5.0,
		},
		map[string]time.Time{
			dogAssets[0]: base.Add(10 * time.Minute), dogAssets[1]: base.Add(20 * time.Minute),
			dogAssets[2]: base.Add(30 * time.Minute), dogAssets[3]: base.Add(40 * time.Minute),
			catAssets[0]: base.Add(50 * time.Minute), catAssets[1]: base.Add(60 * time.Minute),
		},
		map[string]string{sourceCat: "cc0"},
	)

	// 无过滤：全部已上架素材，按 createdAt 降序
	browse := doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/assets", nil)
	require.Equal(t, float64(6), browse["total"])
	require.Equal(t, []string{catAssets[1], catAssets[0], dogAssets[3], dogAssets[2], dogAssets[1], dogAssets[0]},
		browseAssetIDs(browse), "默认按上架时间（变体生成时间）降序")

	// keyword 命中源素材 title（fake 的 title 为 "title of <keyword>-p1-rN"）
	browse = doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/assets?keyword=dog", nil)
	require.Equal(t, float64(4), browse["total"])
	require.ElementsMatch(t, dogAssets, browseAssetIDs(browse))

	// keyword 大小写不敏感
	browse = doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/assets?keyword=DOG", nil)
	require.Equal(t, float64(4), browse["total"])

	// keyword 命中 prompt（所有变体 prompt 同为 caption 驱动的固定文本）
	browse = doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/assets?keyword=GOLDEN%20RETRIEVER", nil)
	require.Equal(t, float64(6), browse["total"])

	// keyword 无命中
	browse = doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/assets?keyword=no-such-keyword", nil)
	require.Equal(t, float64(0), browse["total"])
	require.Empty(t, browse["assets"])

	// license 单值：by → 仅 dog（4）；cc0 → 仅 cat（2）
	browse = doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/assets?license=by", nil)
	require.Equal(t, float64(4), browse["total"])
	require.ElementsMatch(t, dogAssets, browseAssetIDs(browse))

	browse = doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/assets?license=cc0", nil)
	require.Equal(t, float64(2), browse["total"])
	require.ElementsMatch(t, catAssets[:2], browseAssetIDs(browse))

	// license 多值逗号分隔
	browse = doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/assets?license=by,cc0", nil)
	require.Equal(t, float64(6), browse["total"])

	// 过滤组合：keyword 与 license 同时生效
	browse = doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/assets?keyword=dog&license=cc0", nil)
	require.Equal(t, float64(0), browse["total"])
	browse = doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/assets?keyword=cat&license=cc0", nil)
	require.Equal(t, float64(2), browse["total"])
	require.ElementsMatch(t, catAssets[:2], browseAssetIDs(browse))

	// 网格数据正确性：Caption、署名与生成参数随行返回（单张详情数据源）
	browse = doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/assets?keyword=cat", nil)
	assets := browse["assets"].([]interface{})
	require.NotEmpty(t, assets)
	published := assets[0].(map[string]interface{})
	require.Equal(t, "A watercolor painting of a golden retriever running in a sunny meadow.", published["caption"], "Caption 应来自源素材")
	require.Equal(t, "image-gen", published["profile"])
	require.Equal(t, "wanx-v1", published["model"])
	require.NotEmpty(t, published["prompt"])
	_, hasSeed := published["seed"]
	require.True(t, hasSeed, "生成参数 seed 应随行返回")
	_, hasScore := published["score"]
	require.True(t, hasScore, "初筛评分应随行返回")
	require.Equal(t, "cc0", published["license"])
	require.NotEmpty(t, published["creator"], "署名义务信息应随行返回")
	require.Contains(t, published["fileURL"], published["assetID"], "缩略图应直引文件端点")
}

// TestBrowseAssetsMediaTypeFilter 覆盖：mediaType 过滤（现网流水线只产 image，
// 变体 media_type 直改 Mongo 以覆盖非命中与命中两个方向）。
func TestBrowseAssetsMediaTypeFilter(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	_, storageCfg := startMinIOStorage(t)
	h, mgo := newAdminRefineTestEngine(t, fakeOV, fakeGen, storageCfg)
	token := reviewQueueLogin(t, h)

	_, assetIDs := refineOneSource(t, h, mgo, "lake")
	publishAll(t, h, token, assetIDs[:2])

	// mediaType=image：全部命中
	browse := doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/assets?mediaType=image", nil)
	require.Equal(t, float64(2), browse["total"])

	// mediaType=video：无命中
	browse = doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/assets?mediaType=video", nil)
	require.Equal(t, float64(0), browse["total"])

	// 把其中一个已上架素材标记为 video（音频/视频为 mdb 预留类型）
	assetColl, err := mgo.GetCollection("toresa_test", mdb.AssetCollection)
	require.NoError(t, err)
	_, err = assetColl.UpdateOne(context.Background(),
		bson.D{{Key: "_id", Value: assetIDs[1]}},
		bson.D{{Key: "$set", Value: bson.D{{Key: "media_type", Value: "video"}}}})
	require.NoError(t, err)

	browse = doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/assets?mediaType=image", nil)
	require.Equal(t, float64(1), browse["total"])
	require.Equal(t, []string{assetIDs[0]}, browseAssetIDs(browse))

	browse = doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/assets?mediaType=video", nil)
	require.Equal(t, []string{assetIDs[1]}, browseAssetIDs(browse))
}

// TestBrowseAssetsSortOrderPagination 覆盖：sortBy=createdAt|score 与 asc/desc
// 组合排序、offset/limit 分页（total 不随分页变化），及非法排序参数校验。
func TestBrowseAssetsSortOrderPagination(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	_, storageCfg := startMinIOStorage(t)
	h, mgo := newAdminRefineTestEngine(t, fakeOV, fakeGen, storageCfg)
	token := reviewQueueLogin(t, h)

	_, dogAssets := refineOneSource(t, h, mgo, "dog")
	_, catAssets := refineOneSource(t, h, mgo, "cat")
	require.Len(t, dogAssets, 4)
	require.Len(t, catAssets, 4)

	publishAll(t, h, token, dogAssets)
	publishAll(t, h, token, catAssets[:2])

	// 确定的分数与 created_at（期望序列来自这些字面量）
	base := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	shapePublishedAssets(t, mgo,
		map[string]float64{
			dogAssets[0]: 4.5, dogAssets[1]: 3.0, dogAssets[2]: 3.9, dogAssets[3]: 4.1,
			catAssets[0]: 2.5, catAssets[1]: 5.0,
		},
		map[string]time.Time{
			dogAssets[0]: base.Add(10 * time.Minute), dogAssets[1]: base.Add(20 * time.Minute),
			dogAssets[2]: base.Add(30 * time.Minute), dogAssets[3]: base.Add(40 * time.Minute),
			catAssets[0]: base.Add(50 * time.Minute), catAssets[1]: base.Add(60 * time.Minute),
		},
		nil,
	)

	// createdAt 降序（默认）
	browse := doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/assets", nil)
	require.Equal(t, []string{catAssets[1], catAssets[0], dogAssets[3], dogAssets[2], dogAssets[1], dogAssets[0]}, browseAssetIDs(browse))

	// createdAt 升序
	browse = doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/assets?sortBy=createdAt&order=asc", nil)
	require.Equal(t, []string{dogAssets[0], dogAssets[1], dogAssets[2], dogAssets[3], catAssets[0], catAssets[1]}, browseAssetIDs(browse))

	// score 降序：5.0, 4.5, 4.1, 3.9, 3.0, 2.5
	browse = doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/assets?sortBy=score", nil)
	require.Equal(t, []string{catAssets[1], dogAssets[0], dogAssets[3], dogAssets[2], dogAssets[1], catAssets[0]}, browseAssetIDs(browse))

	// score 升序
	browse = doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/assets?sortBy=score&order=asc", nil)
	require.Equal(t, []string{catAssets[0], dogAssets[1], dogAssets[2], dogAssets[3], dogAssets[0], catAssets[1]}, browseAssetIDs(browse))

	// 分页：limit=2&offset=2（createdAt 降序下取第 3、4 条），total 不变
	browse = doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/assets?limit=2&offset=2", nil)
	require.Equal(t, float64(6), browse["total"])
	require.Equal(t, []string{dogAssets[3], dogAssets[2]}, browseAssetIDs(browse))

	// 越界 offset：空页但 total 不变
	browse = doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/assets?limit=2&offset=100", nil)
	require.Equal(t, float64(6), browse["total"])
	require.Empty(t, browse["assets"])

	// 非法 sortBy / order：400（绑定层 oneof 拒绝）
	for _, q := range []string{"sortBy=popularity", "order=upwards", "sortBy=score&order=sideways"} {
		req := httptest.NewRequest(http.MethodGet, "/v1/collector/manager/material/assets?"+q, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		require.Equal(t, http.StatusBadRequest, rec.Code, "query %s should be rejected", q)
	}
}
