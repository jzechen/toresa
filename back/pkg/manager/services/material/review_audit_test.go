/**
 * @Time: 2026/12/16 21:00
 * @Author: jzechen
 * @File: review_audit_test.go
 * @Software: GoLand toresa
 */

package material_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/jzechen/toresa/pkg/manager/mdb"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
)

// ---------------------------------------------------------------------------
// 终审审计（票 #120，spec material-lineage §6）：终审可填理由（可选），系统
// 记录审核人（管理端 JWT username）与裁决时间；旧调用（不带 note）兼容。

// TestDecisionAuditFields 裁决落审计三件套：带 note 的裁决写入
// reviewed_by/reviewed_at/review_note；不带 note 的旧调用理由为空但审核人
// 与时间照常记录（空理由兼容口径，验收「空理由兼容旧调用」）。
func TestDecisionAuditFields(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	_, storageCfg := startMinIOStorage(t)
	h, mgo := newAdminRefineTestEngine(t, fakeOV, fakeGen, storageCfg)
	token := reviewQueueLogin(t, h)

	_, assetIDs := refineOneSource(t, h, mgo, "aurora")
	assetColl, err := mgo.GetCollection("toresa_test", mdb.AssetCollection)
	require.NoError(t, err)

	readAsset := func(assetID string) mdb.Asset {
		t.Helper()
		var a mdb.Asset
		require.NoError(t, assetColl.FindOne(context.Background(),
			bson.D{{Key: "_id", Value: assetID}}).Decode(&a))
		return a
	}

	// 带 note（JSON 编码）：审核人/时间/理由三件套齐
	require.Equal(t, http.StatusOK,
		postDecisionWithNote(t, h, token, assetIDs[0], "publish", "构图完整，色彩符合主题", "json"))
	a := readAsset(assetIDs[0])
	require.Equal(t, mdb.AssetPublished, a.Status)
	require.Equal(t, "admin", a.ReviewedBy, "审核人应取管理端 JWT username")
	require.False(t, a.ReviewedAt.IsZero(), "应记录裁决时间")
	require.WithinDuration(t, time.Now(), a.ReviewedAt, 2*time.Minute)
	require.Equal(t, "构图完整，色彩符合主题", a.ReviewNote)

	// 带 note（表单编码，与审核页按钮同路径）
	require.Equal(t, http.StatusOK,
		postDecisionWithNote(t, h, token, assetIDs[1], "reject", "主体与主题不符", "form"))
	b := readAsset(assetIDs[1])
	require.Equal(t, mdb.AssetRejected, b.Status)
	require.Equal(t, "admin", b.ReviewedBy)
	require.Equal(t, "主体与主题不符", b.ReviewNote)

	// 旧调用（不带 note）：理由为空，审核人与时间照常记录
	require.Equal(t, http.StatusOK, postDecision(t, h, token, assetIDs[2], "publish", "json"))
	c := readAsset(assetIDs[2])
	require.Equal(t, mdb.AssetPublished, c.Status)
	require.Empty(t, c.ReviewNote, "未传 note 应为空理由")
	require.Equal(t, "admin", c.ReviewedBy)
	require.False(t, c.ReviewedAt.IsZero())
}

// TestReviewDecisionEventAuditDetail 终审裁决事件带审计摘要（票 #120，spec §6：
// 事件含决策、审核人、note 摘要）：带 note 的裁决 detail 带决策值 + 审核人 +
// 理由；不带 note 的旧调用审核人照记，理由字段缺省（omitempty）。全锚点
// （asset/source/task/attempt）由 #117 保证，不在此重复。
func TestReviewDecisionEventAuditDetail(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	_, storageCfg := startMinIOStorage(t)
	h, mgo := newAdminRefineTestEngine(t, fakeOV, fakeGen, storageCfg)
	token := reviewQueueLogin(t, h)

	sourceID, assetIDs := refineOneSource(t, h, mgo, "harbor")

	// 带 note 上架：detail 三件套齐
	require.Equal(t, http.StatusOK,
		postDecisionWithNote(t, h, token, assetIDs[0], "publish", "构图完整", "json"))
	events := listEvents(t, h, "sourceID="+sourceID+"&stage=review&limit=200")
	require.Len(t, events, 1)
	evt := events[0]
	require.Equal(t, "review.decision", eventStr(evt, "event"))
	detail := evt["detail"].(map[string]interface{})
	require.Equal(t, "publish", detail["decision"])
	require.Equal(t, "admin", detail["reviewer"], "审核人应进事件 detail")
	require.Equal(t, "构图完整", detail["note"], "裁决理由应进事件 detail")

	// 旧调用（无 note）：审核人照记，理由字段缺省
	require.Equal(t, http.StatusOK, postDecision(t, h, token, assetIDs[1], "reject", "json"))
	events = listEvents(t, h, "sourceID="+sourceID+"&stage=review&limit=200")
	require.Len(t, events, 2)
	lastDetail := events[len(events)-1]["detail"].(map[string]interface{})
	require.Equal(t, "reject", lastDetail["decision"])
	require.Equal(t, "admin", lastDetail["reviewer"])
	require.NotContains(t, lastDetail, "note", "空理由序列化省略")
}

// TestTraceExposesAuditInfo 谱系详情透出审计三件套（票 #120，验收「谱系详情
// 展示审计信息」）：trace 端点变体带 reviewedBy/reviewedAt/reviewNote（与
// variants 端点同构，共用 assetToRsp）；未审素材字段缺省（omitempty）。
func TestTraceExposesAuditInfo(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	_, storageCfg := startMinIOStorage(t)
	h, mgo := newAdminRefineTestEngine(t, fakeOV, fakeGen, storageCfg)
	token := reviewQueueLogin(t, h)

	sourceID, assetIDs := refineOneSource(t, h, mgo, "meadow")

	require.Equal(t, http.StatusOK,
		postDecisionWithNote(t, h, token, assetIDs[0], "publish", "构图完整", "json"))

	trace := doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/trace/"+sourceID, nil)
	assets := trace["assets"].([]interface{})
	require.GreaterOrEqual(t, len(assets), 2)
	audited := 0
	for _, raw := range assets {
		a := raw.(map[string]interface{})
		if a["assetID"] == assetIDs[0] {
			audited++
			require.Equal(t, "admin", a["reviewedBy"])
			require.Equal(t, "构图完整", a["reviewNote"])
			require.NotEmpty(t, a["reviewedAt"])
		} else {
			require.NotContains(t, a, "reviewedBy", "未审素材审计字段应缺省")
		}
	}
	require.Equal(t, 1, audited, "已审变体应带审计字段")
}

// TestExportManifestAuditFields 导出 manifest 带终审审计字段（票 #120，spec §4.3，
// 验收「manifest 含审计字段」）：已审变体条目带 reviewedBy/reviewedAt/reviewNote
// （reviewedAt 为 RFC3339）；无审计的变体（未审/存量）条目缺省，不报错。
func TestExportManifestAuditFields(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	_, storageCfg := startMinIOStorage(t)
	h, mgo := newAdminRefineTestEngine(t, fakeOV, fakeGen, storageCfg)
	token := reviewQueueLogin(t, h)

	sourceID, assetIDs := refineOneSource(t, h, mgo, "dock")
	// 变体 1：带理由上架；变体 2：保持待审（无审计，存量形态）
	require.Equal(t, http.StatusOK,
		postDecisionWithNote(t, h, token, assetIDs[0], "publish", "构图完整", "json"))

	code, data := postExportItems(t, h, map[string]interface{}{
		"items": []map[string]interface{}{
			{"kind": "variant", "id": assetIDs[0]},
			{"kind": "variant", "id": assetIDs[1]},
		},
	})
	require.Equal(t, http.StatusOK, code, "data: %v", data)
	exportID, _ := data["exportID"].(string)
	require.NotEmpty(t, exportID)
	terminal, _ := waitExportTerminal(t, h, exportID)
	require.Equal(t, mdb.ExportReady, terminal["status"])

	files := readExportZip(t, h, exportID)
	m := manifestOf(t, files)

	// 已审变体：审计三件套齐
	audited := manifestItemByFile(t, m, "variants/"+sourceID+"/a1/v1.png")
	require.Equal(t, "admin", audited["reviewedBy"])
	require.Equal(t, "构图完整", audited["reviewNote"])
	reviewedAt, err := time.Parse(time.RFC3339, audited["reviewedAt"].(string))
	require.NoError(t, err)
	require.WithinDuration(t, time.Now(), reviewedAt, time.Minute)

	// 未审变体：审计字段缺省（无审计的存量素材同形态，不报错）
	pending := manifestItemByFile(t, m, "variants/"+sourceID+"/a1/v2.png")
	require.NotContains(t, pending, "reviewedBy")
	require.NotContains(t, pending, "reviewedAt")
	require.NotContains(t, pending, "reviewNote")
}
