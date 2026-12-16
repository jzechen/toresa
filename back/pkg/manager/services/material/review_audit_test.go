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
