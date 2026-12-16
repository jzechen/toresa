package adk

import (
	"context"
	"errors"
	"testing"

	"google.golang.org/adk/v2/model"
	"google.golang.org/genai"
)

// 语义基准：原 agent/loop.go 的主备切换语义（该文件已随 #108 退役，语义
// 由本包 Failover 承接）——主控失败且尚未产出任何增量时切后备重试一次；
// 流中段失败不切（重跑会重复输出）；双失败返回合并错误。

func newReq() *model.LLMRequest {
	return &model.LLMRequest{Model: "test-model", Contents: []*genai.Content{genai.NewContentFromText("hi", genai.RoleUser)}}
}

// 主控正常：产出原样透传，后备不被触碰。
func TestFailoverPrimaryServesPassthrough(t *testing.T) {
	primary := newFakeLLM("primary", []scriptStep{
		{resp: text("Hel", true)},
		{resp: text("lo", true)},
		{resp: text("Hello", false)},
	})
	fallback := newFakeLLM("fallback", []scriptStep{
		{resp: text("SHOULD NOT APPEAR", false)},
	})
	f := NewFailover(primary, fallback)

	got := drain(f.GenerateContent(context.Background(), newReq(), true))
	if got.err != nil {
		t.Fatalf("GenerateContent() error = %v", got.err)
	}
	if got.deltas != "Hello" || got.count != 3 || got.finals != 1 {
		t.Fatalf("drain() = %+v; want deltas %q, 3 responses, 1 final", got, "Hello")
	}
	if n := fallback.callCount(); n != 0 {
		t.Fatalf("fallback called %d times, want 0", n)
	}
	if f.Name() != "primary" {
		t.Fatalf("Name() = %q, want primary's", f.Name())
	}
}

// 主控在产出任何增量前失败：切后备，输出不重复、错误不上抛。
func TestFailoverSwitchesBeforeAnyDelta(t *testing.T) {
	boom := errors.New("connection refused")
	primary := newFakeLLM("primary", []scriptStep{
		{err: boom},
	})
	fallback := newFakeLLM("fallback", []scriptStep{
		{resp: text("Hel", true)},
		{resp: text("lo", true)},
		{resp: text("Hello", false)},
	})
	f := NewFailover(primary, fallback)

	got := drain(f.GenerateContent(context.Background(), newReq(), true))
	if got.err != nil {
		t.Fatalf("GenerateContent() error = %v, want fallback output", got.err)
	}
	if got.deltas != "Hello" || got.count != 3 || got.finals != 1 {
		t.Fatalf("drain() = %+v; want fallback output exactly once, no duplicated deltas", got)
	}
}

// 主控流中段失败（已产出增量）：直接报错，不切后备，不重复输出。
func TestFailoverStaysAfterDeltaEmitted(t *testing.T) {
	boom := errors.New("read stream failed")
	primary := newFakeLLM("primary", []scriptStep{
		{resp: text("Hel", true)},
		{err: boom},
	})
	fallback := newFakeLLM("fallback", []scriptStep{
		{resp: text("Hello", false)},
	})
	f := NewFailover(primary, fallback)

	got := drain(f.GenerateContent(context.Background(), newReq(), true))
	if !errors.Is(got.err, boom) {
		t.Fatalf("GenerateContent() error = %v, want %v", got.err, boom)
	}
	// 已发出的增量只此一份
	if got.deltas != "Hel" || got.count != 1 {
		t.Fatalf("drain() = %+v; want exactly the emitted delta %q, no fallback output", got, "Hel")
	}
	if n := fallback.callCount(); n != 0 {
		t.Fatalf("fallback called %d times, want 0 (mid-stream failure must not switch)", n)
	}
}

// 双端点都在出流前失败：返回合并两边错误的单一错误。
func TestFailoverBothFailBeforeDelta(t *testing.T) {
	pBoom := errors.New("primary down")
	fBoom := errors.New("fallback down")
	primary := newFakeLLM("primary", []scriptStep{{err: pBoom}})
	fallback := newFakeLLM("fallback", []scriptStep{{err: fBoom}})
	f := NewFailover(primary, fallback)

	got := drain(f.GenerateContent(context.Background(), newReq(), true))
	if got.err == nil {
		t.Fatal("GenerateContent() error = nil, want combined failure")
	}
	if !errors.Is(got.err, pBoom) || !errors.Is(got.err, fBoom) {
		t.Fatalf("error %v should wrap both primary (%v) and fallback (%v) failures", got.err, pBoom, fBoom)
	}
}

// 非流式形态同样适用切换语义（现状 loop.go 两种形态并存）。
func TestFailoverNonStreamingSwitch(t *testing.T) {
	boom := errors.New("5xx")
	primary := newFakeLLM("primary", []scriptStep{{err: boom}})
	fallback := newFakeLLM("fallback", []scriptStep{{resp: text("Hello", false)}})
	f := NewFailover(primary, fallback)

	got := drain(f.GenerateContent(context.Background(), newReq(), false))
	if got.err != nil || got.finals != 1 {
		t.Fatalf("drain() = %+v; want fallback final answer, nil error", got)
	}
}

// 主控整轮响应已产出后才失败（非流式：先 yield 结果再报错）：不切换、不重复。
func TestFailoverStaysAfterFinalEmitted(t *testing.T) {
	boom := errors.New("post-response failure")
	primary := newFakeLLM("primary", []scriptStep{
		{resp: text("Hello", false)},
		{err: boom},
	})
	fallback := newFakeLLM("fallback", []scriptStep{
		{resp: text("Hello", false)},
	})
	f := NewFailover(primary, fallback)

	got := drain(f.GenerateContent(context.Background(), newReq(), false))
	if !errors.Is(got.err, boom) {
		t.Fatalf("GenerateContent() error = %v, want %v", got.err, boom)
	}
	if got.finals != 1 {
		t.Fatalf("downstream got %d finals, want exactly 1 (no duplicated output)", got.finals)
	}
	if n := fallback.callCount(); n != 0 {
		t.Fatalf("fallback called %d times, want 0", n)
	}
}
