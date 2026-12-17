/**
 * @Time: 2026/12/17
 * @Author: jzechen
 * @File: collect_tool_internal_test.go
 * @Software: GoLand toresa
 */

package agent

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/jzechen/toresa/pkg/manager/agent"
	"github.com/jzechen/toresa/pkg/manager/dto"
	"github.com/jzechen/toresa/pkg/manager/services/material"
	"github.com/stretchr/testify/require"
)

// collectCapture 只捕获 CreateCollectTask 入参的 fake material.Interface。
type collectCapture struct {
	material.Interface
	req *dto.CreateCollectTaskReq
}

func (c *collectCapture) CreateCollectTask(_ context.Context, req *dto.CreateCollectTaskReq) (*dto.CreateCollectTaskRsp, error) {
	c.req = req
	return &dto.CreateCollectTaskRsp{TaskID: "task-1"}, nil
}

// 回归：agent 采集工具必须把 mediaType（及 video source）传到 CreateCollectTask，
// 否则后端缺省按 image 走 Openverse 图片端点（用户报「冬天音效」采成图片）。
func TestCollectToolForwardsMediaType(t *testing.T) {
	// 工具声明里必须暴露 mediaType，否则模型无从传参
	defs := ToolDefs()
	found := false
	for _, d := range defs {
		if d.Function.Name != ToolCreateCollect {
			continue
		}
		found = true
		var schema struct {
			Properties map[string]json.RawMessage `json:"properties"`
		}
		require.NoError(t, json.Unmarshal(d.Function.Parameters, &schema))
		require.Contains(t, schema.Properties, "mediaType", "create_collect_task 声明需含 mediaType")
	}
	require.True(t, found)

	// 参数解析保留 mediaType/source，摘要展示媒体类型
	args, reject := parseCollectArgs(`{"keyword":"冬天音效","mediaType":"audio"}`)
	require.Empty(t, reject)
	require.Equal(t, "audio", args.MediaType)

	cap := &collectCapture{}
	s := &turnState{h: &Handler{material: cap}}
	_ = s.executeConfirmed(context.Background(), ToolCreateCollect, `{"keyword":"冬天音效","mediaType":"audio","licenses":["by"]}`)
	require.NotNil(t, cap.req)
	require.Equal(t, "audio", cap.req.MediaType)
	require.Equal(t, "冬天音效", cap.req.Keyword)
}

// 其他采集场景：video 的 source 与 model 的 mediaType 同样需要透传。
func TestCollectToolForwardsVideoModelSource(t *testing.T) {
	cases := []struct {
		name        string
		raw         string
		wantMedia   string
		wantSource  string
		wantSummary string
	}{
		{"video archive", `{"keyword":"cat","mediaType":"video","source":"archive"}`, "video", "archive", "视频"},
		{"model", `{"keyword":"chair","mediaType":"model"}`, "model", "polyhaven", "3D"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			args, reject := parseCollectArgs(tc.raw)
			require.Empty(t, reject)
			require.Equal(t, tc.wantMedia, args.MediaType)
			require.Equal(t, tc.wantSource, args.Source)

			cap := &collectCapture{}
			s := &turnState{h: &Handler{material: cap}}
			out := s.executeConfirmed(context.Background(), ToolCreateCollect, tc.raw)
			require.NotContains(t, out, "执行失败")
			require.NotNil(t, cap.req)
			require.Equal(t, tc.wantMedia, cap.req.MediaType)
			require.Equal(t, tc.wantSource, cap.req.Source)

			// 确认卡摘要应体现媒体类型（用户确认前可见）
			call := agent.ToolCall{ID: "c1", Type: "function", Function: agent.ToolFunc{Name: ToolCreateCollect, Arguments: tc.raw}}
			outcome := s.dispatch(context.Background(), call)
			require.NotNil(t, outcome.Pause)
			require.Contains(t, outcome.Pause.Summary, tc.wantSummary)
		})
	}
}

func TestParseCollectArgsRejectsInvalidMedia(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{"非法 mediaType", `{"keyword":"x","mediaType":"music"}`, "mediaType 仅支持"},
		{"audio 非法 source", `{"keyword":"x","mediaType":"audio","source":"nasa"}`, "仅支持 source=openverse"},
		{"video 非法 source", `{"keyword":"x","mediaType":"video","source":"polyhaven"}`, "仅支持 source=nasa/archive/commons"},
		{"model 非法 source", `{"keyword":"x","mediaType":"model","source":"nasa"}`, "仅支持 source=polyhaven"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, reject := parseCollectArgs(tc.raw)
			require.Contains(t, reject, tc.want)
		})
	}
}
