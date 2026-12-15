/**
 * @Time: 2026/12/15 18:30
 * @Author: jzechen
 * @File: collect_list_test.go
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
)

// TestListCollectTasks 近期采集任务列表：创建时间倒序、字段齐备——
// 采集页任务面板数据源（此前仅创建方持有 taskID 才能看到进度）。
func TestListCollectTasks(t *testing.T) {
	fake := newFakeOpenverse(t)
	h, _ := newAudioTestEngine(t, fake, nil)

	// 两个 image 任务（无需对象存储），先创建的先完成，保证 createdAt 有先后
	createTask := func(keyword string) string {
		data := doJSON(t, h, http.MethodPost, "/v1/collector/manager/material/collections", map[string]interface{}{
			"keyword":  keyword,
			"pages":    1,
			"licenses": []string{"cc0"},
		})
		taskID, _ := data["taskID"].(string)
		require.NotEmpty(t, taskID)
		return taskID
	}
	first := createTask("red")
	waitTaskDone(t, h, first)
	second := createTask("blue")
	waitTaskDone(t, h, second)

	data := doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/collections", nil)
	tasks, ok := data["tasks"].([]interface{})
	require.True(t, ok, "tasks should be an array, got: %v", data)
	require.Len(t, tasks, 2)

	newest, ok := tasks[0].(map[string]interface{})
	require.True(t, ok)
	require.Equal(t, second, newest["taskID"], "列表应按创建时间倒序（新任务在前）")
	require.Equal(t, "blue", newest["keyword"])
	require.Equal(t, "image", newest["mediaType"])
	require.Equal(t, float64(2), newest["savedCount"], "测试 fake page_size=2，单页两条入库")

	oldest, ok := tasks[1].(map[string]interface{})
	require.True(t, ok)
	require.Equal(t, first, oldest["taskID"])
}

// TestListRefinements 近期改造任务列表：创建时间倒序、字段齐备——
// 素材库改造任务面板数据源（含 agent 触发的任务）。任务经直接落库构造，
// 只验证列表端点的查询与投影，不依赖生成服务。
func TestListRefinements(t *testing.T) {
	fake := newFakeOpenverse(t)
	h, mgo := newAudioTestEngine(t, fake, nil)

	coll, err := mgo.GetCollection("toresa_test", mdb.RefineTaskCollection)
	require.NoError(t, err)
	now := time.Now()
	for _, task := range []mdb.RefineTask{
		{
			Id_:             "task-old",
			MediaType:       "image",
			Mode:            "regeneration",
			CaptionProfile:  "caption-default",
			GenerateProfile: "gen-default",
			VariantCount:    4,
			SourceIDs:       []string{"src-1", "src-2"},
			Status:          mdb.RefineTaskSucceeded,
			DoneCount:       2,
			SucceededCount:  2,
			CreatedAt:       now.Add(-time.Minute),
			UpdatedAt:       now.Add(-time.Minute),
		},
		{
			Id_:             "task-new",
			MediaType:       "audio",
			Mode:            "transform",
			GenerateProfile: "gen-audio",
			VariantCount:    4,
			SourceIDs:       []string{"src-3"},
			Status:          mdb.RefineTaskRunning,
			DoneCount:       0,
			CreatedAt:       now,
			UpdatedAt:       now,
		},
	} {
		_, err := coll.InsertOne(context.Background(), task)
		require.NoError(t, err)
	}

	data := doJSON(t, h, http.MethodGet, "/v1/collector/manager/material/refinements", nil)
	refinements, ok := data["refinements"].([]interface{})
	require.True(t, ok, "refinements should be an array, got: %v", data)
	require.Len(t, refinements, 2)

	newest, ok := refinements[0].(map[string]interface{})
	require.True(t, ok)
	require.Equal(t, "task-new", newest["taskID"], "列表应按创建时间倒序（新任务在前）")
	require.Equal(t, "audio", newest["mediaType"])
	require.Equal(t, "transform", newest["mode"])
	require.Equal(t, "running", newest["status"])

	oldest, ok := refinements[1].(map[string]interface{})
	require.True(t, ok)
	require.Equal(t, "task-old", oldest["taskID"])
	require.Equal(t, float64(2), oldest["total"], "total 应为源素材数（len(source_ids)）")
}
