package adk

import (
	"testing"

	"github.com/stretchr/testify/require"

	"google.golang.org/adk/v2/session"
	"google.golang.org/adk/v2/session/sessiontestsuite"
	"google.golang.org/genai"
)

// genaiText 纯文本内容。
func genaiText(s string) *genai.Content {
	return genai.NewContentFromText(s, genai.RoleUser)
}

// 用 ADK 官方 session.Service 一致性套件验证 Mongo 适配（create/get/list/delete/
// append/state 作用域/compaction round-trip 等标准行为面）。
func TestMongoSessionADKConformanceSuite(t *testing.T) {
	sessiontestsuite.RunServiceTests(t, sessiontestsuite.SuiteOptions{
		SupportsUserProvidedSessionID: true,
		ProvidesServerAssignedEventID: false,
	}, func(t *testing.T) session.Service {
		return NewMongoSessionService(startMongo(t))
	})
}

// 并发 AppendEvent 不丢事件不损坏状态（runner 单写者，但防御性保证线程安全）。
func TestMongoSessionConcurrentAppend(t *testing.T) {
	svc := NewMongoSessionService(startMongo(t))
	ctx := t.Context()

	created, err := svc.Create(ctx, &session.CreateRequest{AppName: "toresa", UserID: "user-1", SessionID: "conv-1"})
	require.NoError(t, err)

	const n = 20
	done := make(chan error, n)
	for i := range n {
		go func(i int) {
			ev := session.NewEvent(ctx, "inv-concurrent")
			ev.Author = "user"
			ev.Content = genaiText("msg")
			ev.Actions.StateDelta = map[string]any{"seen": ev.ID}
			done <- svc.AppendEvent(ctx, created.Session, ev)
		}(i)
	}
	for range n {
		require.NoError(t, <-done)
	}

	got, err := svc.Get(ctx, &session.GetRequest{AppName: "toresa", UserID: "user-1", SessionID: "conv-1"})
	require.NoError(t, err)
	require.Len(t, readEvents(t, got.Session), n)
}
