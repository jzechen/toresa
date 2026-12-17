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
	"fmt"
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
	// 无警告时状态响应不带 warnings 键（票 #119：warnings 随状态响应透出）
	_, hasWarnings := terminal["warnings"]
	require.False(t, hasWarnings, "归档成功不应有警告")

	files := readExportZip(t, h, exportID)

	// zip 结构（spec §4.2）：1 个 variant + 上游源文件×2 + caption×2 + manifest
	require.Contains(t, files, "variants/"+dogID+"/a1/v1.png")
	require.Equal(t, testPNG(t), files["variants/"+dogID+"/a1/v1.png"])
	require.Equal(t, testPNG(t), files["sources/"+dogID+"/original.png"], "源素材未归档时导出应触发按需归档")
	require.Equal(t, testPNG(t), files["sources/"+catID+"/original.png"])
	require.Equal(t, fakeCaptionText, string(files["captions/"+dogID+"/a1.txt"]), "variant 上游应补全对应尝试 caption")
	require.Equal(t, fakeCaptionText, string(files["captions/"+catID+"/a1.txt"]))
	require.Len(t, files, 8, "应恰好 7 个内容文件（含每源一份日志）+ manifest.json")

	// manifest（spec §4.3）
	m := manifestOf(t, files)
	require.Equal(t, true, m["includeUpstream"], "缺省 includeUpstream=true")
	require.Equal(t, false, m["includeDownstream"])
	require.NotNil(t, m["logs"], "logs 节随包（#119：每涉及源一份 jsonl）")
	require.Len(t, m["logs"], 2, "dog/cat 两个涉及源各一份日志")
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

// TestExportItemsNoUpstream includeUpstream=false（spec §4.1）：只打包选中项
// 本身，不补全源文件与 caption；开关如实落库。
func TestExportItemsNoUpstream(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	_, storageCfg := startMinIOStorage(t)
	h, mgo := newAdminRefineTestEngine(t, fakeOV, fakeGen, storageCfg)

	sourceID, assetIDs := refineOneSource(t, h, mgo, "dog")

	code, data := postExportItems(t, h, map[string]interface{}{
		"items":           []map[string]interface{}{{"kind": "variant", "id": assetIDs[0]}},
		"includeUpstream": false,
		"includeLogs":     false,
	})
	require.Equal(t, http.StatusOK, code, "data: %v", data)
	exportID, _ := data["exportID"].(string)
	require.NotEmpty(t, exportID)

	terminal, _ := waitExportTerminal(t, h, exportID)
	require.Equal(t, mdb.ExportReady, terminal["status"])

	files := readExportZip(t, h, exportID)
	require.Len(t, files, 2, "仅变体文件 + manifest.json，不补全上游")
	require.Contains(t, files, "variants/"+sourceID+"/a1/v1.png")

	m := manifestOf(t, files)
	require.Equal(t, false, m["includeUpstream"])
	items, _ := m["items"].([]interface{})
	require.Len(t, items, 1, "manifest 只列实际打包的文件")

	exp := getExportDoc(t, mgo, exportID)
	require.False(t, exp.IncludeUpstream)
	require.False(t, exp.IncludeLogs)
}

// TestExportCaptionLatestAttemptAndSuperseded caption 项缺省取最新尝试（spec
// §4.1 attempt 可省略）；已被取代的旧尝试变体可显式导出，manifest 如实标注
// 状态（任意状态可导出，票 #118）。
func TestExportCaptionLatestAttemptAndSuperseded(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	_, storageCfg := startMinIOStorage(t)
	h, mgo := newAdminRefineTestEngine(t, fakeOV, fakeGen, storageCfg)

	sourceID, firstAssets := refineOneSource(t, h, mgo, "dog")

	// 同参重发触发第二次改造（票 #115）：caption 换文案，旧待审变体被取代
	const captionV2 = "A second-attempt watercolor of a golden retriever in the park."
	fakeGen.setCaptionText(captionV2)
	data := doJSON(t, h, http.MethodPost, "/v1/collector/manager/material/refinements", map[string]interface{}{
		"sourceIDs":       []string{sourceID},
		"captionProfile":  "vlm-caption",
		"generateProfile": "image-gen",
		"variantCount":    4,
	})
	taskID, _ := data["taskID"].(string)
	waitRefinementTerminal(t, h, taskID)

	variants := doJSON(t, h, http.MethodGet,
		"/v1/collector/manager/material/sources/"+sourceID+"/variants", nil)
	secondAssetID := ""
	secondVariantNo := 0
	for _, a := range variants["assets"].([]interface{}) {
		asset := a.(map[string]interface{})
		if int(asset["attempt"].(float64)) == 2 && secondAssetID == "" {
			secondAssetID = asset["assetID"].(string)
			secondVariantNo = int(asset["variantNo"].(float64))
		}
	}
	require.NotEmpty(t, secondAssetID, "第二次尝试应产出变体")

	code, data := postExportItems(t, h, map[string]interface{}{
		"items": []map[string]interface{}{
			{"kind": "caption", "id": sourceID}, // 未指明尝试：取最新
			{"kind": "variant", "id": firstAssets[0]},
			{"kind": "variant", "id": secondAssetID},
		},
	})
	require.Equal(t, http.StatusOK, code, "data: %v", data)
	exportID, _ := data["exportID"].(string)
	require.NotEmpty(t, exportID)

	terminal, _ := waitExportTerminal(t, h, exportID)
	require.Equal(t, mdb.ExportReady, terminal["status"])

	files := readExportZip(t, h, exportID)
	// caption 项取最新尝试（attempt 2）；attempt 1 的 caption 经旧尝试变体的
	// 上游补全一并随包（两次尝试的 caption 都可追溯）
	require.Equal(t, captionV2, string(files["captions/"+sourceID+"/a2.txt"]))
	require.Equal(t, fakeCaptionText, string(files["captions/"+sourceID+"/a1.txt"]))
	require.Contains(t, files, "variants/"+sourceID+"/a1/v1.png", "旧尝试变体可导出")
	require.Contains(t, files, fmt.Sprintf("variants/%s/a2/v%d.png", sourceID, secondVariantNo), "新尝试变体可导出")

	m := manifestOf(t, files)
	superseded := manifestItemByFile(t, m, "variants/"+sourceID+"/a1/v1.png")
	require.Equal(t, mdb.AssetSuperseded, superseded["status"], "被取代状态如实标注")
	second := manifestItemByFile(t, m, fmt.Sprintf("variants/%s/a2/v%d.png", sourceID, secondVariantNo))
	require.Equal(t, float64(2), second["attempt"])
	require.Equal(t, captionV2, second["prompt"], "attempt 2 变体的 prompt 为本次尝试 caption")
	cs := manifestItemByFile(t, m, "captions/"+sourceID+"/a2.txt")
	require.Equal(t, float64(2), cs["attempt"], "caption 项缺省解析为最新尝试")
}

// TestExportArchiveFailureWarning 图片源归档失败（源站 500，spec §4.1）：
// 仅 warning 不阻断——其余项照常打包置 ready；manifest 无该源条目，
// manifest.warnings 与 exports.warnings 均记录。
func TestExportArchiveFailureWarning(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	_, storageCfg := startMinIOStorage(t)
	h, mgo := newAdminRefineTestEngine(t, fakeOV, fakeGen, storageCfg)

	sourceID, assetIDs := refineOneSource(t, h, mgo, "dog")

	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "gone", http.StatusInternalServerError)
	}))
	t.Cleanup(bad.Close)
	repointSourceURL(t, mgo, sourceID, bad.URL+"/original.png")

	code, data := postExportItems(t, h, map[string]interface{}{
		"items": []map[string]interface{}{{"kind": "variant", "id": assetIDs[0]}},
	})
	require.Equal(t, http.StatusOK, code, "归档失败不阻断导出")
	exportID, _ := data["exportID"].(string)
	require.NotEmpty(t, exportID)

	terminal, _ := waitExportTerminal(t, h, exportID)
	require.Equal(t, mdb.ExportReady, terminal["status"])
	// 状态响应同步 warnings（票 #119：GET /material/exports/:id 与 manifest 同源）
	require.Equal(t, []interface{}{"source " + sourceID + ": external only (fetch failed)"}, terminal["warnings"])

	files := readExportZip(t, h, exportID)
	require.Len(t, files, 4, "变体 + 上游 caption + 该源日志 + manifest，源文件缺席")
	require.NotContains(t, files, "sources/"+sourceID+"/original.png")
	require.Contains(t, files, "logs/"+sourceID+".jsonl", "归档失败仅跳过源文件，日志照常随包")

	m := manifestOf(t, files)
	require.Equal(t, []interface{}{"source " + sourceID + ": external only (fetch failed)"}, m["warnings"])
	for _, it := range m["items"].([]interface{}) {
		require.NotEqual(t, "source", it.(map[string]interface{})["kind"], "归档失败的源不进 manifest 条目")
	}

	// exports 记录同步落 warnings
	exp := getExportDoc(t, mgo, exportID)
	require.Equal(t, []string{"source " + sourceID + ": external only (fetch failed)"}, exp.Warnings)
}

// TestExportItemsLimits 限额与参数校验（spec §4.1）：items 超 500 上限 400、
// items+assetIDs 合并超限 400、空选择 400、非法 kind 400（log 类别为 #119
// 范围）——超限明确报错，不静默截断。
func TestExportItemsLimits(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	_, storageCfg := startMinIOStorage(t)
	h, _ := newAdminRefineTestEngine(t, fakeOV, fakeGen, storageCfg)

	item := func(id string) map[string]interface{} { return map[string]interface{}{"kind": "variant", "id": id} }

	// 501 个 items：绑定层逐字段上限
	ids := make([]string, 501)
	for i := range ids {
		ids[i] = fmt.Sprintf("asset-%d", i)
	}
	items := make([]map[string]interface{}, len(ids))
	for i, id := range ids {
		items[i] = item(id)
	}
	code, _ := postExportItems(t, h, map[string]interface{}{"items": items})
	require.Equal(t, http.StatusBadRequest, code, "501 个 items 应超上限 400")

	// 合并超限：300 items + 201 assetIDs（各自都在绑定层上限内）
	mixed := make([]map[string]interface{}, 300)
	for i := range mixed {
		mixed[i] = item(fmt.Sprintf("item-%d", i))
	}
	legacy := make([]string, 201)
	for i := range legacy {
		legacy[i] = fmt.Sprintf("legacy-%d", i)
	}
	code, _ = postExportItems(t, h, map[string]interface{}{"items": mixed, "assetIDs": legacy})
	require.Equal(t, http.StatusBadRequest, code, "items+assetIDs 合并 501 应超上限 400")

	// 空选择
	code, _ = postExportItems(t, h, map[string]interface{}{})
	require.Equal(t, http.StatusBadRequest, code)

	// 非法 kind（log 已随 #119 纳入契约）
	code, _ = postExportItems(t, h, map[string]interface{}{"items": []map[string]interface{}{{"kind": "bogus", "id": "x"}}})
	require.Equal(t, http.StatusBadRequest, code)
}

// TestExportEvents 导出事件（spec §5 export 阶段，票 #118）：创建与就绪按涉及
// 源各落一条（source_id 锚定，详情页时间线可见）。
func TestExportEvents(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	_, storageCfg := startMinIOStorage(t)
	h, mgo := newAdminRefineTestEngine(t, fakeOV, fakeGen, storageCfg)

	sourceID, assetIDs := refineOneSource(t, h, mgo, "dog")

	code, data := postExportItems(t, h, map[string]interface{}{
		"items": []map[string]interface{}{{"kind": "variant", "id": assetIDs[0]}},
	})
	require.Equal(t, http.StatusOK, code)
	exportID, _ := data["exportID"].(string)
	require.NotEmpty(t, exportID)

	terminal, _ := waitExportTerminal(t, h, exportID)
	require.Equal(t, mdb.ExportReady, terminal["status"])

	events := listEvents(t, h, "sourceID="+sourceID+"&stage=export")
	codes := make([]string, 0, len(events))
	for _, e := range events {
		codes = append(codes, eventStr(e, "event"))
	}
	require.Contains(t, codes, mdb.EventExportCreated)
	require.Contains(t, codes, mdb.EventExportReady)
}
