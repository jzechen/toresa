/**
 * @Time: 2026/12/16 15:00
 * @Author: jzechen
 * @File: confirm_resume_test.go
 * @Software: GoLand toresa
 */

package agent_test

// 缝隙 A（HTTP 层）确认卡补充用例（票 #107）：同一 assistant 消息内的
// 混合批次（读工具 + 写工具 + 读工具）挂起后，确认/取消续跑请求必须为
// 全部调用补齐结果（已执行结果 + 「未执行」），满足协议配对。

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/jzechen/toresa/pkg/manager/mdb"
	"github.com/stretchr/testify/require"
)

// TestAgentConfirmResumeBatchPairsAllResults 混合批次挂起 → 确认续跑：
// 续跑请求含 读工具结果 + 写工具执行结果 + 挂起后同批剩余调用的「未执行」结果。
func TestAgentConfirmResumeBatchPairsAllResults(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	llm := newToolLLM(t, func(seq int, req toolLLMRequest) toolLLMStep {
		switch seq {
		case 0:
			return toolLLMStep{ToolCalls: []toolLLMCall{
				{ID: "call-r1", Name: "list_sources", Args: `{"keyword":"sunset"}`},
				{ID: "call-w1", Name: "create_collect_task", Args: `{"keyword":"sunset","pages":1}`},
				{ID: "call-r2", Name: "list_sources", Args: `{}`},
			}}
		default:
			return toolLLMStep{Content: "采集任务已创建，查询结果已说明。"}
		}
	})
	h, mgo := newToolEngine(t, llm, fakeOV, fakeGen, 0, 0)

	d := doJSON(t, h, http.MethodPost, agentBase+"/chats", nil)
	chatID, _ := d["chatID"].(string)
	frames, _ := postMessage(t, h, chatID, map[string]string{"content": "查一下再采集日落素材"})
	cf, ok := frameOf(t, frames, "pending_confirm")
	require.True(t, ok, "写工具应挂起出确认卡，实际帧: %+v", frames)
	cid, tool, _, _ := confirmPayload(t, cf)
	require.Equal(t, "create_collect_task", tool)

	// 确认：写工具执行，续跑请求补齐全部调用结果
	frames, code := postConfirm(t, h, chatID, fmt.Sprintf(`{"confirmID":%q,"action":"confirm"}`, cid))
	require.Equal(t, http.StatusOK, code)
	_, hasDone := frameOf(t, frames, "done")
	require.True(t, hasDone)

	results := llm.toolResultContents(1)
	require.Len(t, results, 3, "读工具结果 + 写工具执行结果 + 剩余调用「未执行」结果")
	require.Contains(t, results[0], "sources", "首个读工具结果在执行结果之前")
	require.Contains(t, results[1], "taskID", "确认执行的写工具结果回灌")
	require.Contains(t, results[2], "未执行", "挂起后同批剩余调用补「未执行」结果")

	// 写操作真实执行：采集任务落库（1 个）
	require.EqualValues(t, 1, countDocs(t, mgo, mdb.CollectTaskCollection))
}

// TestAgentCancelResumeBatchPairsAllResults 混合批次挂起 → 取消续跑：
// 续跑请求含 读工具结果 + 「用户取消」结果 + 剩余调用「未执行」结果；
// 写操作不执行。
func TestAgentCancelResumeBatchPairsAllResults(t *testing.T) {
	fakeOV := newFakeOpenverse(t)
	fakeGen := newFakeGeneration(t)
	llm := newToolLLM(t, func(seq int, req toolLLMRequest) toolLLMStep {
		switch seq {
		case 0:
			return toolLLMStep{ToolCalls: []toolLLMCall{
				{ID: "call-r1", Name: "list_sources", Args: `{"keyword":"cat"}`},
				{ID: "call-w1", Name: "create_collect_task", Args: `{"keyword":"cat"}`},
				{ID: "call-r2", Name: "list_sources", Args: `{}`},
			}}
		default:
			return toolLLMStep{Content: "好的，已取消，未创建任何任务。"}
		}
	})
	h, mgo := newToolEngine(t, llm, fakeOV, fakeGen, 0, 0)

	d := doJSON(t, h, http.MethodPost, agentBase+"/chats", nil)
	chatID, _ := d["chatID"].(string)
	frames, _ := postMessage(t, h, chatID, map[string]string{"content": "采集猫"})
	cf, ok := frameOf(t, frames, "pending_confirm")
	require.True(t, ok)
	cid, _, _, _ := confirmPayload(t, cf)

	frames, code := postConfirm(t, h, chatID, fmt.Sprintf(`{"confirmID":%q,"action":"cancel"}`, cid))
	require.Equal(t, http.StatusOK, code)
	_, hasDone := frameOf(t, frames, "done")
	require.True(t, hasDone)

	results := llm.toolResultContents(1)
	require.Len(t, results, 3)
	require.Contains(t, results[0], "sources")
	require.Contains(t, results[1], "取消", "取消结果回灌")
	require.Contains(t, results[2], "未执行", "挂起后同批剩余调用补「未执行」结果")

	// 写操作未执行，Openverse 未被触达
	require.EqualValues(t, 0, countDocs(t, mgo, mdb.CollectTaskCollection))
	require.Equal(t, 0, fakeOV.requestCount())
}
