/**
 * @Time: 2026/12/14 11:00
 * @Author: jzechen
 * @File: export_test.go
 * @Software: GoLand toresa
 */

package material_test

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

// ---------------------------------------------------------------------------
// 批量导出（spec §7.4，票 #36）：POST /material/exports 异步打包，
// GET /material/exports/:exportID 轮询状态，GET .../file 拉取 zip。
// 业务端匿名端点；已上架数据来自真实流水线（采集 → 改造 → 终审 publish）。

// publishAssets 终审通过全部待审变体（裁决端点挂 JWT，票 #39）。
func publishAssets(t *testing.T, h http.Handler, token string, assetIDs []string) {
	t.Helper()
	for _, id := range assetIDs {
		require.Equal(t, http.StatusOK, postDecision(t, h, token, id, "publish", "json"))
	}
}

// postExport 发起导出请求，返回 HTTP 状态码与响应 data（不要求成功）。
func postExport(t *testing.T, h http.Handler, assetIDs []string) (int, map[string]interface{}) {
	t.Helper()
	body, err := json.Marshal(map[string]interface{}{"assetIDs": assetIDs})
	require.NoError(t, err)
	req := httptest.NewRequest(http.MethodPost, "/v1/collector/manager/material/exports", bytes.NewReader(body))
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

// waitExportTerminal 轮询导出状态直到 ready/failed，返回终态 data 与观察到的
// 全部中间状态（状态机核对用）。
func waitExportTerminal(t *testing.T, h http.Handler, exportID string) (map[string]interface{}, []string) {
	t.Helper()
	var seen []string
	deadline := time.Now().Add(90 * time.Second)
	for {
		data := doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/exports/"+exportID, nil)
		status, _ := data["status"].(string)
		if len(seen) == 0 || seen[len(seen)-1] != status {
			seen = append(seen, status)
		}
		if status == mdb.ExportReady || status == mdb.ExportFailed {
			return data, seen
		}
		if time.Now().After(deadline) {
			t.Fatalf("export %s not terminal in time, seen: %v", exportID, seen)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// TestExportOverCountLimit 单包条数上限 500（spec §7.4 定稿）：超限直接 400。
func TestExportOverCountLimit(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	_, storageCfg := startMinIOStorage(t)
	h, _ := newAdminRefineTestEngine(t, fakeOV, fakeGen, storageCfg)

	ids := make([]string, 501)
	for i := range ids {
		ids[i] = "asset-overflow"
	}
	code, _ := postExport(t, h, ids)
	require.Equal(t, http.StatusBadRequest, code, "501 条应超上限 400")
}

// TestExportFlowReadyAndZip 覆盖：旧 assetIDs 契约（票 #36）→ 归一为 variant 项
// （票 #118）→ 发起导出 → 轮询状态机（pending → packing → ready）→ 下载 zip；
// 包内含全部变体文件与 manifest.json 清单（谱系标注、署名/license/生成参数，
// ADR-0001/0013）。
func TestExportFlowReadyAndZip(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	_, storageCfg := startMinIOStorage(t)
	h, mgo := newAdminRefineTestEngine(t, fakeOV, fakeGen, storageCfg)
	token := reviewQueueLogin(t, h)

	sourceID, assetIDs := refineOneSource(t, h, mgo, "dog")
	publishAssets(t, h, token, assetIDs)

	code, data := postExport(t, h, assetIDs)
	require.Equal(t, http.StatusOK, code)
	exportID, _ := data["exportID"].(string)
	require.NotEmpty(t, exportID, "create export should return exportID")

	// 轮询到终态，状态机只允许四个状态
	terminal, seen := waitExportTerminal(t, h, exportID)
	require.Equal(t, mdb.ExportReady, terminal["status"], "seen: %v", seen)
	for _, st := range seen {
		require.Contains(t, []string{mdb.ExportPending, mdb.ExportPacking, mdb.ExportReady, mdb.ExportFailed}, st)
	}
	require.Contains(t, terminal["downloadURL"], exportID+"/file", "downloadURL 应指向 zip 端点")

	// 落库：zip 字节数已记录，旧契约选择项已归一为 variant 项
	exp := getExportDoc(t, mgo, exportID)
	require.Positive(t, exp.SizeBytes)
	require.Equal(t, assetIDs, exp.AssetIDs)
	require.Len(t, exp.Items, len(assetIDs))
	for i, it := range exp.Items {
		require.Equal(t, mdb.ExportKindVariant, it.Kind)
		require.Equal(t, assetIDs[i], it.ID)
	}

	// 下载 zip：4 个变体文件 + 上游 caption + 该源日志 + 源图归档 + manifest.json
	//（假源站现在服务图像字节（#66 caption 内嵌改造连带），导出时
	// archiveSourceImage 抓源图成功入包：sources/{id}/original；源站不可达
	// 时的 warning 语义另见 TestExportArchiveFailureWarning）
	req := httptest.NewRequest(http.MethodGet, "/v1/collector/manager/material/exports/"+exportID+"/file", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Header().Get("Content-Type"), "application/zip")
	require.Contains(t, rec.Header().Get("Content-Disposition"), ".zip")

	zr, err := zip.NewReader(bytes.NewReader(rec.Body.Bytes()), int64(rec.Body.Len()))
	require.NoError(t, err)
	files := map[string][]byte{}
	for _, f := range zr.File {
		rc, err := f.Open()
		require.NoError(t, err)
		content, err := io.ReadAll(rc)
		require.NoError(t, err)
		require.NoError(t, rc.Close())
		files[f.Name] = content
	}
	require.Len(t, files, len(assetIDs)+4, "应含全部变体文件 + 上游 caption + 该源日志 + 源图归档 + manifest.json")
	require.Contains(t, files, "sources/"+sourceID+"/original.jpg", "源站可达时源图归档应入包（spec §3.1）")
	require.Contains(t, files, "captions/"+sourceID+"/a1.txt", "变体上游应补全对应尝试 caption")
	require.Contains(t, files, "logs/"+sourceID+".jsonl", "随包每源一份流程日志（#119）")
	require.Contains(t, files, "manifest.json")

	var meta struct {
		ExportedAt string `json:"exportedAt"`
		Items      []struct {
			File           string `json:"file"`
			Kind           string `json:"kind"`
			ID             string `json:"id"`
			Stage          string `json:"stage"`
			Status         string `json:"status"`
			SourceID       string `json:"sourceID"`
			Attempt        int    `json:"attempt"`
			VariantNo      int    `json:"variantNo"`
			Mode           string `json:"mode"`
			Profile        string `json:"profile"`
			Model          string `json:"model"`
			Prompt         string `json:"prompt"`
			Seed           int64  `json:"seed"`
			License        string `json:"license"`
			LicenseVersion string `json:"licenseVersion"`
			LicenseURL     string `json:"licenseURL"`
			Creator        string `json:"creator"`
			Attribution    string `json:"attribution"`
			SourceURL      string `json:"sourceURL"`
		} `json:"items"`
		Warnings []string `json:"warnings"`
	}
	require.NoError(t, json.Unmarshal(files["manifest.json"], &meta), "manifest.json 应在包内")
	require.Len(t, meta.Items, len(assetIDs)+2, "4 个 variant 条目 + 上游 caption 条目 + 源图条目")
	byAsset := map[string]int{}
	variantCount := 0
	for _, item := range meta.Items {
		require.Contains(t, files, item.File, "清单中的文件应在包内")
		if item.Kind == "source" {
			// 源图归档条目（spec §3.1）：源站可达时抓源图入包
			require.Equal(t, "sources/"+sourceID+"/original.jpg", item.File)
			require.Equal(t, sourceID, item.ID)
			continue
		}
		if item.Kind != "variant" {
			// 上游 caption 条目：谱系标注（票 #118）
			require.Equal(t, "caption", item.Kind)
			require.Equal(t, "captions/"+sourceID+"/a1.txt", item.File)
			require.Equal(t, sourceID, item.ID)
			require.Equal(t, "caption", item.Stage)
			require.Equal(t, 1, item.Attempt)
			continue
		}
		variantCount++
		byAsset[item.ID] = variantCount
		// 变体文件本体与 MinIO 落库对象一致（spec §4.2 目录结构）
		require.Equal(t, fmt.Sprintf("variants/%s/a1/v%d.png", sourceID, item.VariantNo), item.File)
		require.Equal(t, testPNG(t), files[item.File])
		// 谱系标注：任意状态可导出且如实记录
		require.Equal(t, "refine", item.Stage)
		require.Equal(t, mdb.AssetPublished, item.Status)
		require.Equal(t, sourceID, item.SourceID)
		require.Equal(t, 1, item.Attempt)
		require.Equal(t, mdb.ModeRegeneration, item.Mode)
		// 署名与许可证（ADR-0001 署名义务）
		require.Equal(t, "by", item.License)
		require.Equal(t, "4.0", item.LicenseVersion)
		require.NotEmpty(t, item.LicenseURL)
		require.NotEmpty(t, item.Creator)
		require.NotEmpty(t, item.Attribution)
		require.NotEmpty(t, item.SourceURL)
		// 生成参数（可追溯，ADR-0003）
		require.Equal(t, "image-gen", item.Profile)
		require.Equal(t, "wanx-v1", item.Model)
		require.NotZero(t, item.Seed)
		require.NotEmpty(t, item.Prompt)
	}
	require.Equal(t, len(assetIDs), variantCount)
	for _, id := range assetIDs {
		require.Contains(t, byAsset, id, "每个勾选素材都应在清单中")
	}
}

// TestExportSummaryExpandedCounts 展开后的清单摘要（spec §2.2「存储展开后的
// 清单摘要与 warnings，供状态查询回读」，code-review P-a1）：打包完成时按
// manifest 实际打包条目按 kind 计数落库并随状态响应回读——计数面向展开后的
// 全量（includeDownstream 补全项计入），非请求侧 items。
func TestExportSummaryExpandedCounts(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	_, storageCfg := startMinIOStorage(t)
	h, mgo := newAdminRefineTestEngine(t, fakeOV, fakeGen, storageCfg)

	sourceID, _ := refineOneSource(t, h, mgo, "dog")

	// 图片源未归档：原文件指向本地图片服务器（导出触发按需归档，源文件计入）
	upstream := newImageUpstream(t, testPNG(t))
	repointSourceURL(t, mgo, sourceID, upstream.URL+"/original-dog.png")

	// 请求侧只勾 1 条 source，includeDownstream 展开该源全部产物
	code, data := postExportItems(t, h, map[string]interface{}{
		"items":             []map[string]interface{}{{"kind": "source", "id": sourceID}},
		"includeDownstream": true,
	})
	require.Equal(t, http.StatusOK, code, "data: %v", data)
	exportID, _ := data["exportID"].(string)
	require.NotEmpty(t, exportID)

	terminal, _ := waitExportTerminal(t, h, exportID)
	require.Equal(t, mdb.ExportReady, terminal["status"])

	// 状态响应透出展开后的摘要：1 源文件 + 1 caption + 4 变体 + 0 快照 + 1 日志
	summary, ok := terminal["summary"].(map[string]interface{})
	require.True(t, ok, "ready 状态响应应透出 summary，got: %v", terminal)
	require.Equal(t, float64(1), summary["sourceCount"])
	require.Equal(t, float64(1), summary["captionCount"])
	require.Equal(t, float64(4), summary["variantCount"])
	require.Equal(t, float64(0), summary["snapshotCount"])
	require.Equal(t, float64(1), summary["logCount"])

	// 落库摘要与响应一致；请求侧 items 保持不展开（摘要才是展开后口径）
	exp := getExportDoc(t, mgo, exportID)
	require.NotNil(t, exp.Summary)
	require.Equal(t, mdb.ExportSummary{
		SourceCount:   1,
		CaptionCount:  1,
		VariantCount:  4,
		SnapshotCount: 0,
		LogCount:      1,
	}, *exp.Summary)
	require.Len(t, exp.Items, 1, "请求侧 items 不展开")
}

// TestExportSizeIndependentOfSourceDims 体积校验只看素材对象的真实大小
// （请求期逐对象 Head），与源素材宽高元数据无关——源图小、变体大的组合
// 不再因源图尺寸被误判，也不得以源图尺寸放行真正超限的包（见
// export_size_internal_test.go 的收口用例）。
func TestExportSizeIndependentOfSourceDims(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	_, storageCfg := startMinIOStorage(t)
	h, mgo := newAdminRefineTestEngine(t, fakeOV, fakeGen, storageCfg)
	token := reviewQueueLogin(t, h)

	sourceID, assetIDs := refineOneSource(t, h, mgo, "lake")
	publishAssets(t, h, token, assetIDs)

	// 抬高源素材尺寸元数据：40000×7000×4 = 1.12e9 字节 > 1 GiB——
	// 若仍按源图宽高估算，这里会 400；实际对象远小于上限，应照常导出
	coll, err := mgo.GetCollection("toresa_test", mdb.SourceMaterialCollection)
	require.NoError(t, err)
	_, err = coll.UpdateOne(context.Background(),
		bson.D{{Key: "_id", Value: sourceID}},
		bson.D{{Key: "$set", Value: bson.D{{Key: "width", Value: 40000}, {Key: "height", Value: 7000}}}})
	require.NoError(t, err)

	code, data := postExport(t, h, assetIDs)
	require.Equal(t, http.StatusOK, code, "体积校验应基于对象真实大小而非源图尺寸")
	exportID, _ := data["exportID"].(string)
	require.NotEmpty(t, exportID)

	terminal, _ := waitExportTerminal(t, h, exportID)
	require.Equal(t, mdb.ExportReady, terminal["status"])
}

// TestExportValidation 覆盖：混入不存在素材 404、任意状态可导出（待审素材
// 直接导出，票 #118 取消旧契约的「已上架」门槛）、不存在的导出包状态/文件 404、
// 未就绪的导出包文件不可下载。
func TestExportValidation(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	_, storageCfg := startMinIOStorage(t)
	h, mgo := newAdminRefineTestEngine(t, fakeOV, fakeGen, storageCfg)

	_, assetIDs := refineOneSource(t, h, mgo, "rain")

	// 混入不存在的素材：404
	code, _ := postExport(t, h, append(assetIDs, "no-such-asset"))
	require.Equal(t, http.StatusNotFound, code)

	// 待审素材可直接导出（票 #118：任意状态可导出，manifest 如实标注）
	code, data := postExport(t, h, assetIDs)
	require.Equal(t, http.StatusOK, code, "待审素材可导出")
	exportID, _ := data["exportID"].(string)
	require.NotEmpty(t, exportID)

	// 未就绪（pending/packing）不可下载
	req := httptest.NewRequest(http.MethodGet, "/v1/collector/manager/material/exports/"+exportID+"/file", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	require.NotEqual(t, http.StatusOK, rec.Code, "未就绪的导出包不应可下载")

	// 不存在的导出包：状态 404、文件 404
	for _, path := range []string{
		"/v1/collector/manager/material/exports/no-such-export",
		"/v1/collector/manager/material/exports/no-such-export/file",
	} {
		req = httptest.NewRequest(http.MethodGet, path, nil)
		rec = httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		require.Equal(t, http.StatusNotFound, rec.Code, "path: %s", path)
	}

	// 终态核对：合法导出仍应走到 ready
	terminal, _ := waitExportTerminal(t, h, exportID)
	require.Equal(t, mdb.ExportReady, terminal["status"])
}

// TestExportFailedWhenObjectMissing 请求期 MinIO 对象缺失：Head 校验直接 404，
// 不创建导出包、不进入异步打包（打包期对象缺失 → failed 的状态机分支由
// export_size_internal_test.go 的 TestRunExportMarksFailedWhenObjectMissing 同包钉住）。
func TestExportFailedWhenObjectMissing(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	store, storageCfg := startMinIOStorage(t)
	h, mgo := newAdminRefineTestEngine(t, fakeOV, fakeGen, storageCfg)
	token := reviewQueueLogin(t, h)

	_, assetIDs := refineOneSource(t, h, mgo, "storm")
	publishAssets(t, h, token, assetIDs)

	// 删掉一个素材的对象文件，模拟存储侧缺对象
	coll, err := mgo.GetCollection("toresa_test", mdb.AssetCollection)
	require.NoError(t, err)
	var asset mdb.Asset
	require.NoError(t, coll.FindOne(context.Background(),
		bson.D{{Key: "_id", Value: assetIDs[0]}}).Decode(&asset))
	require.NoError(t, store.Delete(context.Background(), asset.StorageKey))

	code, _ := postExport(t, h, assetIDs)
	require.Equal(t, http.StatusNotFound, code, "请求期对象缺失应 404，不创建导出包")

	// 未创建任何导出包记录
	// （HTTP 层无列表端点，这里经 Mongo 直接核对）
	expoColl, err := mgo.GetCollection("toresa_test", mdb.ExportCollection)
	require.NoError(t, err)
	count, err := expoColl.CountDocuments(context.Background(), bson.D{{Key: "asset_ids", Value: assetIDs[0]}})
	require.NoError(t, err)
	require.Zero(t, count)
}
