package adk

import (
	"context"
	"iter"
	"strings"
	"sync"

	"google.golang.org/adk/v2/model"
	"google.golang.org/genai"
)

// scriptStep 假模型单次 GenerateContent 产出序列中的一步：要么一个响应，要么一个错误。
type scriptStep struct {
	resp *model.LLMResponse
	err  error
}

// fakeLLM 脚本化假模型（model.LLM 测试替身）：第 n 次调用按 scripts[min(n, len-1)] 逐步 yield。
type fakeLLM struct {
	name string

	mu      sync.Mutex
	scripts [][]scriptStep
	calls   int
	reqs    []*model.LLMRequest
}

func newFakeLLM(name string, scripts ...[]scriptStep) *fakeLLM {
	return &fakeLLM{name: name, scripts: scripts}
}

// text 构造一个携带纯文本的响应（partial 标记流式增量）。
func text(s string, partial bool) *model.LLMResponse {
	return &model.LLMResponse{
		Content: genai.NewContentFromText(s, genai.RoleModel),
		Partial: partial,
	}
}

func (f *fakeLLM) Name() string { return f.name }

func (f *fakeLLM) Capabilities() model.Capabilities { return model.Capabilities{} }

func (f *fakeLLM) GenerateContent(ctx context.Context, req *model.LLMRequest, stream bool) iter.Seq2[*model.LLMResponse, error] {
	return func(yield func(*model.LLMResponse, error) bool) {
		f.mu.Lock()
		n := f.calls
		f.calls++
		f.reqs = append(f.reqs, req)
		script := f.scripts[min(n, len(f.scripts)-1)]
		f.mu.Unlock()
		for _, st := range script {
			if !yield(st.resp, st.err) {
				return
			}
		}
	}
}

// callCount 已发生的 GenerateContent 调用次数。
func (f *fakeLLM) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

// drained 消费 seq 的全部产出：deltas 为流式增量文本拼接（最终快照不计入，
// ADK 流式形态下最终响应是整轮聚合快照，文本与增量重叠）；finals 为非增量
// （整轮）响应个数；count 为响应总数。
type drained struct {
	deltas string
	finals int
	count  int
	err    error
}

// drain 消费 seq 的全部产出。
func drain(seq iter.Seq2[*model.LLMResponse, error]) drained {
	var sb strings.Builder
	out := drained{}
	for resp, err := range seq {
		if err != nil {
			out.err = err
			out.deltas = sb.String()
			return out
		}
		out.count++
		if resp.Partial {
			if resp.Content != nil {
				for _, p := range resp.Content.Parts {
					if p != nil && p.Text != "" {
						sb.WriteString(p.Text)
					}
				}
			}
			continue
		}
		out.finals++
	}
	out.deltas = sb.String()
	return out
}
