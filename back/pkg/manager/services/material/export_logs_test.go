/**
 * @Time: 2026/12/16 21:00
 * @Author: jzechen
 * @File: export_logs_test.go
 * @Software: GoLand toresa
 */

package material_test

// 导出流程日志与完整谱系（票 #119，spec material-lineage §4.2/§4.3/§5）：
// logs/<sourceID>.jsonl 一行一事件、includeLogs 开关、log 选择项、
// includeDownstream 完整谱系、状态响应 warnings。
// 测试缝隙：HTTP API 级端到端（复用 #118 装配工具）——POST /material/exports、
// GET /material/exports/:id（状态含 warnings）、GET .../file（zip 结构与
// manifest 字段）。

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/jzechen/toresa/pkg/manager/dto"
	"github.com/jzechen/toresa/pkg/manager/mdb"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
)

// parseJSONL 解出 JSONL（一行一事件）为响应 DTO 列表（跳过空行）。
func parseJSONL(t *testing.T, raw []byte) []dto.MaterialEventRsp {
	t.Helper()
	var out []dto.MaterialEventRsp
	for _, line := range strings.Split(string(raw), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var evt dto.MaterialEventRsp
		require.NoError(t, json.Unmarshal([]byte(line), &evt), "line: %s", line)
		out = append(out, evt)
	}
	return out
}

// TestExportLogsJSONLPerSource 流程日志随包（票 #119，spec §4.2/§5）：
// includeLogs 缺省开时，涉及的每个 source 各得 logs/<sourceID>.jsonl——
// 多锚点（source + 采集/改造任务）事件全量、(at,_id) 升序、一行一事件；
// 行 detail 为白名单小对象；manifest.logs 列出文件清单。
func TestExportLogsJSONLPerSource(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	_, storageCfg := startMinIOStorage(t)
	h, mgo := newAdminRefineTestEngine(t, fakeOV, fakeGen, storageCfg)

	dogID, dogAssets := refineOneSource(t, h, mgo, "dog")
	catID, _ := refineOneSource(t, h, mgo, "cat")

	code, data := postExportItems(t, h, map[string]interface{}{
		"items": []map[string]interface{}{
			{"kind": "variant", "id": dogAssets[0]},
			{"kind": "caption", "id": catID, "attempt": 1},
		},
	})
	require.Equal(t, http.StatusOK, code, "data: %v", data)
	exportID, _ := data["exportID"].(string)
	require.NotEmpty(t, exportID)

	terminal, _ := waitExportTerminal(t, h, exportID)
	require.Equal(t, mdb.ExportReady, terminal["status"])

	files := readExportZip(t, h, exportID)
	require.Contains(t, files, "logs/"+dogID+".jsonl")
	require.Contains(t, files, "logs/"+catID+".jsonl", "涉及的每个 source 各一份 jsonl")

	raw := files["logs/"+dogID+".jsonl"]
	events := parseJSONL(t, raw)
	require.NotEmpty(t, events)
	codes := make([]string, 0, len(events))
	for _, e := range events {
		codes = append(codes, e.Event)
	}
	// 多锚点 OR（与 #117 事件查询同构）：任务级事件（只落 task_id）与条目级
	// 事件（落 source_id）一并随包（screen 阶段事件需初筛 profile，本装配不配置）
	require.Contains(t, codes, mdb.EventCollectItemSaved)
	require.Contains(t, codes, mdb.EventCaptionSucceeded)
	require.Contains(t, codes, mdb.EventRefineVariantGenerated)
	require.Contains(t, codes, mdb.EventExportCreated, "本导出包的 created 事件亦在日志中")

	// (at, _id) 升序
	for i := 1; i < len(events); i++ {
		require.False(t, events[i].At.Before(events[i-1].At), "事件应按 at 升序")
	}

	// detail 白名单（spec §5：脱敏边界，行序列化不得引入白名单之外的键）
	whitelist := map[string]bool{
		"keyword": true, "pages": true, "page": true, "found": true, "saved": true,
		"mediaType": true, "source": true, "bytes": true, "durationMs": true,
		"mode": true, "profile": true, "model": true, "variantNo": true,
		"seed": true, "score": true, "rule": true, "rejectReason": true,
		"decision": true, "reason": true, "error": true,
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var obj map[string]interface{}
		require.NoError(t, json.Unmarshal([]byte(line), &obj))
		detail, ok := obj["detail"].(map[string]interface{})
		require.True(t, ok, "每行应带 detail 对象")
		for k := range detail {
			require.True(t, whitelist[k], "detail 键 %q 不在白名单内", k)
		}
	}

	// 变体生成行携带生成参数摘要（ADR-0003 可追溯）
	var generated *dto.MaterialEventDetail
	for i := range events {
		if events[i].Event == mdb.EventRefineVariantGenerated {
			generated = &events[i].Detail
			break
		}
	}
	require.NotNil(t, generated)
	require.NotZero(t, generated.Seed)
	require.NotEmpty(t, generated.Model)
	require.Equal(t, "image-gen", generated.Profile)

	// manifest.logs 文件清单（按涉及源顺序）
	m := manifestOf(t, files)
	logs, ok := m["logs"].([]interface{})
	require.True(t, ok, "manifest.logs 应为数组")
	require.Len(t, logs, 2)
	first, ok := logs[0].(map[string]interface{})
	require.True(t, ok)
	require.Equal(t, "logs/"+dogID+".jsonl", first["file"])
	require.Equal(t, dogID, first["sourceID"])
	second, ok := logs[1].(map[string]interface{})
	require.True(t, ok)
	require.Equal(t, "logs/"+catID+".jsonl", second["file"])
	require.Equal(t, catID, second["sourceID"])
}

// TestExportLogsDisabledOmitsSection includeLogs=false（票 #119 验收）：
// 不生成任何日志文件且 manifest 无 logs 节。对照组：includeUpstream=false 且
// 只有 variant 项时无涉及源——includeLogs 开但 logs 节为空数组（节仍在）。
func TestExportLogsDisabledOmitsSection(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	_, storageCfg := startMinIOStorage(t)
	h, mgo := newAdminRefineTestEngine(t, fakeOV, fakeGen, storageCfg)

	sourceID, assetIDs := refineOneSource(t, h, mgo, "dog")

	// includeLogs=false：无日志文件、manifest 无 logs 节
	code, data := postExportItems(t, h, map[string]interface{}{
		"items":       []map[string]interface{}{{"kind": "variant", "id": assetIDs[0]}},
		"includeLogs": false,
	})
	require.Equal(t, http.StatusOK, code, "data: %v", data)
	exportID, _ := data["exportID"].(string)
	require.NotEmpty(t, exportID)

	terminal, _ := waitExportTerminal(t, h, exportID)
	require.Equal(t, mdb.ExportReady, terminal["status"])

	files := readExportZip(t, h, exportID)
	for name := range files {
		require.NotEqual(t, "logs", strings.SplitN(name, "/", 2)[0], "不应有任何日志文件")
	}
	require.NotContains(t, files, "logs/"+sourceID+".jsonl")
	m := manifestOf(t, files)
	_, ok := m["logs"]
	require.False(t, ok, "includeLogs=false 时 manifest 无 logs 节")

	// 对照：includeUpstream=false（无涉及源）+ includeLogs 缺省开 → 无日志文件
	code, data = postExportItems(t, h, map[string]interface{}{
		"items":           []map[string]interface{}{{"kind": "variant", "id": assetIDs[0]}},
		"includeUpstream": false,
	})
	require.Equal(t, http.StatusOK, code, "data: %v", data)
	exportID, _ = data["exportID"].(string)
	terminal, _ = waitExportTerminal(t, h, exportID)
	require.Equal(t, mdb.ExportReady, terminal["status"])

	files = readExportZip(t, h, exportID)
	for name := range files {
		require.NotEqual(t, "logs", strings.SplitN(name, "/", 2)[0], "无涉及源则无日志文件")
	}
	// manifest.logs 与包内日志文件一致（无文件即无该节）
	m = manifestOf(t, files)
	_, ok = m["logs"]
	require.False(t, ok, "无日志文件则 manifest 无 logs 节")
}

// TestExportLogItemExplicitSelection log 选择项（spec §4.1，票 #119）：
// includeLogs=false 时显式勾选 log 仍随包该源日志（显式勾选优先于全局开关），
// 但只锚定日志——不带入源文件、不触发按需归档；源不存在 404。
func TestExportLogItemExplicitSelection(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	_, storageCfg := startMinIOStorage(t)
	h, mgo := newAdminRefineTestEngine(t, fakeOV, fakeGen, storageCfg)

	dogID, _ := refineOneSource(t, h, mgo, "dog")

	code, data := postExportItems(t, h, map[string]interface{}{
		"items":       []map[string]interface{}{{"kind": "log", "id": dogID}},
		"includeLogs": false,
	})
	require.Equal(t, http.StatusOK, code, "data: %v", data)
	exportID, _ := data["exportID"].(string)
	require.NotEmpty(t, exportID)

	terminal, _ := waitExportTerminal(t, h, exportID)
	require.Equal(t, mdb.ExportReady, terminal["status"])

	files := readExportZip(t, h, exportID)
	require.Contains(t, files, "logs/"+dogID+".jsonl")
	require.NotContains(t, files, "sources/"+dogID+"/original.png", "log 项不带入源文件")

	m := manifestOf(t, files)
	logs, ok := m["logs"].([]interface{})
	require.True(t, ok)
	require.Len(t, logs, 1)
	entry, ok := logs[0].(map[string]interface{})
	require.True(t, ok)
	require.Equal(t, "logs/"+dogID+".jsonl", entry["file"])
	require.Equal(t, dogID, entry["sourceID"])
	require.Empty(t, m["warnings"], "log-only 锚点不触发源文件按需归档")
	for _, it := range m["items"].([]interface{}) {
		require.NotEqual(t, "source", it.(map[string]interface{})["kind"], "manifest 不应有 source 条目")
	}

	// 引用不存在的源：404（与其他类别同语义）
	code, _ = postExportItems(t, h, map[string]interface{}{
		"items": []map[string]interface{}{{"kind": "log", "id": "no-such-source"}},
	})
	require.Equal(t, http.StatusNotFound, code)
}

// TestExportLogItemSourceAnchors jsonl 事件锚点完整性（票 #119）：行内保留
// 事件谱系锚点（sourceID/taskID/assetID/attempt），消费方可按谱系重组。
func TestExportLogItemSourceAnchors(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	_, storageCfg := startMinIOStorage(t)
	h, mgo := newAdminRefineTestEngine(t, fakeOV, fakeGen, storageCfg)

	dogID, dogAssets := refineOneSource(t, h, mgo, "dog")

	code, data := postExportItems(t, h, map[string]interface{}{
		"items": []map[string]interface{}{{"kind": "variant", "id": dogAssets[0]}},
	})
	require.Equal(t, http.StatusOK, code)
	exportID, _ := data["exportID"].(string)
	terminal, _ := waitExportTerminal(t, h, exportID)
	require.Equal(t, mdb.ExportReady, terminal["status"])

	files := readExportZip(t, h, exportID)
	events := parseJSONL(t, files["logs/"+dogID+".jsonl"])
	sawSourceAnchored, sawTaskAnchored := false, false
	generatedAssets := map[string]bool{}
	for _, e := range events {
		switch e.Event {
		case mdb.EventRefineVariantGenerated:
			require.Equal(t, dogID, e.SourceID)
			require.NotEmpty(t, e.TaskID)
			require.Equal(t, int32(1), e.Attempt)
			generatedAssets[e.AssetID] = true
			sawSourceAnchored = true
		case mdb.EventCollectTaskStarted:
			require.Empty(t, e.SourceID, "任务级事件只有 task 锚点")
			require.NotEmpty(t, e.TaskID)
			sawTaskAnchored = true
		}
	}
	require.True(t, sawSourceAnchored, "应含条目级事件")
	require.True(t, sawTaskAnchored, "应含任务级事件")
	require.Contains(t, generatedAssets, dogAssets[0], "变体级事件带 asset 锚点")
}

// insertAssets 直接为源素材插入 n 条变体文档（downstream 展开条数上限用例：
// 条数校验先于体积校验，无需 MinIO 对象）。
func insertAssets(t *testing.T, mgo mdb.Interface, sourceID string, n int) {
	t.Helper()
	coll, err := mgo.GetCollection("toresa_test", mdb.AssetCollection)
	require.NoError(t, err)
	ctx := context.Background()
	for i := 1; i <= n; i++ {
		_, err := coll.InsertOne(ctx, mdb.Asset{
			Id_:       fmt.Sprintf("asset-%s-%d", sourceID, i),
			SourceID:  sourceID,
			VariantNo: int32(i),
			Attempt:   1,
			Status:    mdb.AssetPendingReview,
		})
		require.NoError(t, err)
	}
}

// countExportDoc 统计某导出包文档是否存在（超限用例：不应创建导出包）。
func countExportDoc(t *testing.T, mgo mdb.Interface, exportID string) int64 {
	t.Helper()
	coll, err := mgo.GetCollection("toresa_test", mdb.ExportCollection)
	require.NoError(t, err)
	n, err := coll.CountDocuments(context.Background(), bson.D{{Key: "_id", Value: exportID}})
	require.NoError(t, err)
	return n
}
