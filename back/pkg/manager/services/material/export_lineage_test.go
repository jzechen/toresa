/**
 * @Time: 2026/12/16 20:00
 * @Author: jzechen
 * @File: export_lineage_test.go
 * @Software: GoLand toresa
 */

package material_test

// 按谱系导出（票 #118，spec material-lineage §4）：items 契约
// （source/caption/variant/snapshot）+ includeUpstream 上游补全 + 旧 assetIDs
// 兼容 + 任意状态可导出 + 图片源按需归档与 warning + 限额。
// 测试缝隙：HTTP API 级端到端（复用 material_test.go 全套装配工具），
// zip 结构与 manifest 字段按 spec §4.2/§4.3。

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/jzechen/toresa/pkg/manager/mdb"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
)

// fakeCaptionText 假生成服务的固定 caption 文案（material_test.go 注入的缺省值）。
const fakeCaptionText = "A watercolor painting of a golden retriever running in a sunny meadow."

// postExportItems 以任意请求体发起导出（items 契约与异常用例共用），返回
// HTTP 状态码与响应 data（不要求成功）。
func postExportItems(t *testing.T, h http.Handler, body map[string]interface{}) (int, map[string]interface{}) {
	t.Helper()
	payload, err := json.Marshal(body)
	require.NoError(t, err)
	req := httptest.NewRequest(http.MethodPost, "/v1/collector/manager/material/exports", bytes.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	var envelope struct {
		Code int                    `json:"code"`
		Data map[string]interface{} `json:"data"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &envelope)
	return rec.Code, envelope.Data
}

// readExportZip 下载 ready 的导出包并展开为 路径 → 内容。
func readExportZip(t *testing.T, h http.Handler, exportID string) map[string][]byte {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/v1/collector/manager/material/exports/"+exportID+"/file", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code, "body: %s", rec.Body.String())
	zr, err := zip.NewReader(bytes.NewReader(rec.Body.Bytes()), int64(rec.Body.Len()))
	require.NoError(t, err)
	files := map[string][]byte{}
	for _, f := range zr.File {
		rc, err := f.Open()
		require.NoError(t, err)
		content, err := io.ReadAll(rc)
		require.NoError(t, rc.Close())
		require.NoError(t, err)
		files[f.Name] = content
	}
	return files
}

// getExportDoc 读回导出包文档（items/flags/warnings 落库断言用）。
func getExportDoc(t *testing.T, mgo mdb.Interface, exportID string) mdb.Export {
	t.Helper()
	coll, err := mgo.GetCollection("toresa_test", mdb.ExportCollection)
	require.NoError(t, err)
	var exp mdb.Export
	require.NoError(t, coll.FindOne(context.Background(), bson.D{{Key: "_id", Value: exportID}}).Decode(&exp))
	return exp
}

// repointSourceURL 把源素材原文件改指向测试服务器（导出触发按需归档用）；
// source_url 唯一索引要求各源素材地址互异。
func repointSourceURL(t *testing.T, mgo mdb.Interface, sourceID, rawURL string) {
	t.Helper()
	coll, err := mgo.GetCollection("toresa_test", mdb.SourceMaterialCollection)
	require.NoError(t, err)
	_, err = coll.UpdateOne(context.Background(), bson.D{{Key: "_id", Value: sourceID}},
		bson.D{{Key: "$set", Value: bson.D{{Key: "source_url", Value: rawURL}}}})
	require.NoError(t, err)
}

// newImageUpstream 起一个返回确定性 PNG 的图片服务器（源站原文件替身）。
func newImageUpstream(t *testing.T, img []byte) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(img)
	}))
	t.Cleanup(srv.Close)
	return srv
}

// manifestOf 解出包内 manifest.json 顶层结构。
func manifestOf(t *testing.T, files map[string][]byte) map[string]interface{} {
	t.Helper()
	raw, ok := files["manifest.json"]
	require.True(t, ok, "manifest.json 应在包内")
	var m map[string]interface{}
	require.NoError(t, json.Unmarshal(raw, &m))
	return m
}

// manifestItemByFile 按 file 路径取 manifest 清单条目。
func manifestItemByFile(t *testing.T, m map[string]interface{}, file string) map[string]interface{} {
	t.Helper()
	items, ok := m["items"].([]interface{})
	require.True(t, ok, "manifest items 应为数组")
	for _, it := range items {
		item := it.(map[string]interface{})
		if item["file"] == file {
			return item
		}
	}
	require.FailNow(t, "manifest item not found", "file: %s", file)
	return nil
}

// TestExportItemsContractLineage items 契约核心（票 #118，spec §4.1/§4.2/§4.3）：
// 跨两来源勾选 variant/caption/source 导出；variant 经 includeUpstream（默认开）
// 补全源文件与对应尝试 caption；图片源未归档时导出触发按需归档；zip 目录结构与
// manifest 字段完整；选择项落库（items/asset_ids/开关缺省值）。
func TestExportItemsContractLineage(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	_, storageCfg := startMinIOStorage(t)
	h, mgo := newAdminRefineTestEngine(t, fakeOV, fakeGen, storageCfg)

	dogID, dogAssets := refineOneSource(t, h, mgo, "dog")
	catID, _ := refineOneSource(t, h, mgo, "cat")

	// 图片源未归档：原文件指向本地图片服务器，导出时应触发按需归档
	img := testPNG(t)
	upstream := newImageUpstream(t, img)
	repointSourceURL(t, mgo, dogID, upstream.URL+"/original-dog.png")
	repointSourceURL(t, mgo, catID, upstream.URL+"/original-cat.png")

	code, data := postExportItems(t, h, map[string]interface{}{
		"items": []map[string]interface{}{
			{"kind": "variant", "id": dogAssets[0]},
			{"kind": "caption", "id": catID, "attempt": 1},
			{"kind": "source", "id": catID},
		},
	})
	require.Equal(t, http.StatusOK, code, "data: %v", data)
	exportID, _ := data["exportID"].(string)
	require.NotEmpty(t, exportID)

	terminal, _ := waitExportTerminal(t, h, exportID)
	require.Equal(t, mdb.ExportReady, terminal["status"])

	files := readExportZip(t, h, exportID)

	// zip 结构（spec §4.2）：1 个 variant + 上游源文件×2 + caption×2 + manifest
	require.Contains(t, files, "variants/"+dogID+"/a1/v1.png")
	require.Equal(t, testPNG(t), files["variants/"+dogID+"/a1/v1.png"])
	require.Equal(t, testPNG(t), files["sources/"+dogID+"/original.png"], "源素材未归档时导出应触发按需归档")
	require.Equal(t, testPNG(t), files["sources/"+catID+"/original.png"])
	require.Equal(t, fakeCaptionText, string(files["captions/"+dogID+"/a1.txt"]), "variant 上游应补全对应尝试 caption")
	require.Equal(t, fakeCaptionText, string(files["captions/"+catID+"/a1.txt"]))
	require.Len(t, files, 6, "应恰好 5 个内容文件 + manifest.json")

	// manifest（spec §4.3）
	m := manifestOf(t, files)
	require.Equal(t, true, m["includeUpstream"], "缺省 includeUpstream=true")
	require.Equal(t, false, m["includeDownstream"], "includeDownstream 为 #119 范围，恒 false")
	require.NotNil(t, m["logs"], "logs 节占位（#119 填充）")
	require.Empty(t, m["logs"])
	require.Empty(t, m["warnings"])
	exportedAt, err := time.Parse(time.RFC3339, m["exportedAt"].(string))
	require.NoError(t, err)
	require.WithinDuration(t, time.Now(), exportedAt, time.Minute)

	// variant 条目：谱系与生成参数、署名与许可证、归档状态
	v := manifestItemByFile(t, m, "variants/"+dogID+"/a1/v1.png")
	require.Equal(t, "variant", v["kind"])
	require.Equal(t, dogAssets[0], v["id"])
	require.Equal(t, "refine", v["stage"])
	require.Equal(t, mdb.AssetPendingReview, v["status"], "任意状态可导出且 manifest 如实标注")
	require.Equal(t, dogID, v["sourceID"])
	require.Equal(t, float64(1), v["attempt"])
	require.Equal(t, float64(1), v["variantNo"])
	require.Equal(t, mdb.ModeRegeneration, v["mode"])
	require.Equal(t, "image-gen", v["profile"])
	require.Equal(t, "wanx-v1", v["model"])
	require.Equal(t, fakeCaptionText, v["prompt"])
	require.NotZero(t, v["seed"])
	require.Equal(t, "by", v["license"])
	require.Equal(t, "4.0", v["licenseVersion"])
	require.NotEmpty(t, v["licenseURL"])
	require.NotEmpty(t, v["creator"])
	require.NotEmpty(t, v["attribution"])
	require.NotEmpty(t, v["sourceURL"])
	require.NotEmpty(t, v["landingURL"])
	require.Equal(t, true, v["archived"])
	require.Equal(t, false, v["externalOnly"])
	createdAt, err := time.Parse(time.RFC3339, v["createdAt"].(string))
	require.NoError(t, err)
	require.WithinDuration(t, time.Now(), createdAt, time.Minute)

	// caption 条目：kind/id/stage/attempt
	cs := manifestItemByFile(t, m, "captions/"+catID+"/a1.txt")
	require.Equal(t, "caption", cs["kind"])
	require.Equal(t, catID, cs["id"])
	require.Equal(t, "caption", cs["stage"])
	require.Equal(t, float64(1), cs["attempt"])

	// source 条目：kind/id/stage/status（改造后为待审）
	sd := manifestItemByFile(t, m, "sources/"+dogID+"/original.png")
	require.Equal(t, "source", sd["kind"])
	require.Equal(t, dogID, sd["id"])
	require.Equal(t, "source", sd["stage"])
	require.Equal(t, mdb.SourceMaterialPendingReview, sd["status"])

	// 选择项落库：items 归一保存、asset_ids 为 variant 项 id、开关缺省 true
	exp := getExportDoc(t, mgo, exportID)
	require.Len(t, exp.Items, 3)
	require.Equal(t, []string{dogAssets[0]}, exp.AssetIDs)
	require.True(t, exp.IncludeUpstream)
	require.True(t, exp.IncludeLogs)
}
