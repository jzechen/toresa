package adk

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/jzechen/toresa/pkg/manager/config"
	"github.com/jzechen/toresa/pkg/manager/mdb"

	"google.golang.org/adk/v2/session"
	"google.golang.org/genai"

	"go.mongodb.org/mongo-driver/mongo"

	testcontainers "github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/mongodb"
)

// startMongo 起一个一次性 MongoDB 容器并返回会话集合（测试结束销毁）。
func startMongo(t *testing.T) *mongo.Collection {
	t.Helper()
	ctx := context.Background()
	container, err := mongodb.RunContainer(ctx, testcontainers.WithImage("mongo:6"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Terminate(ctx) })

	uri, err := container.ConnectionString(ctx)
	require.NoError(t, err)
	mgo, err := mdb.NewMongoDBImpl(ctx, &config.MongoConfig{
		Addr:        uri,
		Database:    "toresa_test",
		DialTimeout: 10 * time.Second,
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = mgo.Close() })

	coll, err := mgo.GetCollection("toresa_test", "agent_sessions")
	require.NoError(t, err)
	return coll
}

// 会话落库 → 读回：身份与初始 state 一致；不存在报 session.ErrNotFound。
func TestMongoSessionCreateGetRoundTrip(t *testing.T) {
	svc := NewMongoSessionService(startMongo(t))
	ctx := context.Background()

	created, err := svc.Create(ctx, &session.CreateRequest{
		AppName:   "toresa",
		UserID:    "user-1",
		SessionID: "conv-1",
		State:     map[string]any{"topic": "minio"},
	})
	require.NoError(t, err)
	require.Equal(t, "conv-1", created.Session.ID())
	require.Equal(t, "toresa", created.Session.AppName())
	require.Equal(t, "user-1", created.Session.UserID())

	got, err := svc.Get(ctx, &session.GetRequest{AppName: "toresa", UserID: "user-1", SessionID: "conv-1"})
	require.NoError(t, err)
	require.Equal(t, "conv-1", got.Session.ID())
	v, err := got.Session.State().Get("topic")
	require.NoError(t, err)
	require.Equal(t, "minio", v)

	// 不存在的会话
	_, err = svc.Get(ctx, &session.GetRequest{AppName: "toresa", UserID: "user-1", SessionID: "nope"})
	require.ErrorIs(t, err, session.ErrNotFound)

	// 重复创建同一 ID
	_, err = svc.Create(ctx, &session.CreateRequest{AppName: "toresa", UserID: "user-1", SessionID: "conv-1"})
	require.Error(t, err)
}

// 事件落库可回放：append → Get 读回同一事件序列（含 ID 分配、内容 round-trip），
// 续聊再 append 后读回完整序列。
func TestMongoSessionEventReplay(t *testing.T) {
	svc := NewMongoSessionService(startMongo(t))
	ctx := context.Background()

	created, err := svc.Create(ctx, &session.CreateRequest{AppName: "toresa", UserID: "user-1", SessionID: "conv-1"})
	require.NoError(t, err)
	sess := created.Session

	userMsg := session.NewEvent(ctx, "inv-1")
	userMsg.Author = "user"
	userMsg.Content = genai.NewContentFromText("列出未归档素材", genai.RoleUser)
	require.NoError(t, svc.AppendEvent(ctx, sess, userMsg))
	require.NotEmpty(t, userMsg.ID, "append 必须在调用方事件上就地补 ID")

	modelMsg := session.NewEvent(ctx, "inv-1")
	modelMsg.Author = "toresa-agent"
	modelMsg.Content = genai.NewContentFromText("好的，共 3 条", genai.RoleModel)
	require.NoError(t, svc.AppendEvent(ctx, sess, modelMsg))

	got, err := svc.Get(ctx, &session.GetRequest{AppName: "toresa", UserID: "user-1", SessionID: "conv-1"})
	require.NoError(t, err)
	events := readEvents(t, got.Session)
	require.Len(t, events, 2)
	require.Equal(t, userMsg.ID, events[0].ID)
	require.Equal(t, "列出未归档素材", textOf(t, events[0]))
	require.Equal(t, "toresa-agent", events[1].Author)
	require.Equal(t, "好的，共 3 条", textOf(t, events[1]))

	// 续聊：新一轮落库后读回完整序列（回放能力）
	turn2 := session.NewEvent(ctx, "inv-2")
	turn2.Author = "user"
	turn2.Content = genai.NewContentFromText("归档第 1 条", genai.RoleUser)
	require.NoError(t, svc.AppendEvent(ctx, got.Session, turn2))

	reGot, err := svc.Get(ctx, &session.GetRequest{AppName: "toresa", UserID: "user-1", SessionID: "conv-1"})
	require.NoError(t, err)
	require.Len(t, readEvents(t, reGot.Session), 3)
}

// state 持久化：AppendEvent 的 stateDelta 落库，Get 读回后可见。
func TestMongoSessionStateDeltaRoundTrip(t *testing.T) {
	svc := NewMongoSessionService(startMongo(t))
	ctx := context.Background()

	created, err := svc.Create(ctx, &session.CreateRequest{AppName: "toresa", UserID: "user-1", SessionID: "conv-1"})
	require.NoError(t, err)

	ev := session.NewEvent(ctx, "inv-1")
	ev.Author = "toresa-agent"
	ev.Actions.StateDelta = map[string]any{"collected": float64(3)}
	require.NoError(t, svc.AppendEvent(ctx, created.Session, ev))

	got, err := svc.Get(ctx, &session.GetRequest{AppName: "toresa", UserID: "user-1", SessionID: "conv-1"})
	require.NoError(t, err)
	v, err := got.Session.State().Get("collected")
	require.NoError(t, err)
	require.Equal(t, float64(3), v)
}

// Delete 删除后 Get 报 ErrNotFound；再 Delete 幂等。
func TestMongoSessionDelete(t *testing.T) {
	svc := NewMongoSessionService(startMongo(t))
	ctx := context.Background()

	_, err := svc.Create(ctx, &session.CreateRequest{AppName: "toresa", UserID: "user-1", SessionID: "conv-1"})
	require.NoError(t, err)

	require.NoError(t, svc.Delete(ctx, &session.DeleteRequest{AppName: "toresa", UserID: "user-1", SessionID: "conv-1"}))
	_, err = svc.Get(ctx, &session.GetRequest{AppName: "toresa", UserID: "user-1", SessionID: "conv-1"})
	require.ErrorIs(t, err, session.ErrNotFound)

	// 不存在的会话删除是 no-op
	require.NoError(t, svc.Delete(ctx, &session.DeleteRequest{AppName: "toresa", UserID: "user-1", SessionID: "conv-1"}))
}

// List 按 app（可选 user）过滤，按最近更新时间升序。
func TestMongoSessionList(t *testing.T) {
	svc := NewMongoSessionService(startMongo(t))
	ctx := context.Background()

	for i, id := range []string{"a", "b", "c"} {
		_, err := svc.Create(ctx, &session.CreateRequest{AppName: "toresa", UserID: "user-1", SessionID: id})
		require.NoError(t, err)
		_, err = svc.Create(ctx, &session.CreateRequest{AppName: "toresa", UserID: "user-2", SessionID: id + "-x"})
		require.NoError(t, err)
		_ = i
	}

	all, err := svc.List(ctx, &session.ListRequest{AppName: "toresa"})
	require.NoError(t, err)
	require.Len(t, all.Sessions, 6)

	onlyUser1, err := svc.List(ctx, &session.ListRequest{AppName: "toresa", UserID: "user-1"})
	require.NoError(t, err)
	require.Len(t, onlyUser1.Sessions, 3)
	for _, s := range onlyUser1.Sessions {
		require.Equal(t, "user-1", s.UserID())
	}
}

// readEvents 读回会话的全部事件。
func readEvents(t *testing.T, s session.Session) []*session.Event {
	t.Helper()
	var out []*session.Event
	for ev := range s.Events().All() {
		out = append(out, ev)
	}
	return out
}

// textOf 事件的纯文本内容。
func textOf(t *testing.T, ev *session.Event) string {
	t.Helper()
	if ev.Content == nil {
		return ""
	}
	var sb = ""
	for _, p := range ev.Content.Parts {
		if p != nil && p.Text != "" {
			sb += p.Text
		}
	}
	return sb
}
