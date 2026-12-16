package adk

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"strings"
	"sync"
	"time"

	"google.golang.org/adk/v2/platform"
	"google.golang.org/adk/v2/session"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// MongoSessionService ADK session.Service 的 Mongo 适配（spec #99：存储结构切到
// ADK 事件流；参照 Hades adkx 大幅简化——单会话单文档，无租户/租约/纪元）。
//
// 存储布局（同一集合，kind 字段区分文档类型）：
//   - 会话文档（kind=session）：_id = "s\0app\0user\0sessionID"，事件以 ADK Event
//     的 JSON 全文按追加序存入 events 数组（含 ID/timestamp/content/actions/
//     compaction），读回即可完整回放；state 存无前缀键；
//   - app/user 作用域 state 文档（kind=app/user）：ADK 的 app:/user: 前缀键跨
//     会话共享。
//
// 有意简化（toresa 单会话单文档场景）：跨文档更新不打包事务——agent 会话由
// runner 单写者顺序追加，无并发写同一会话；temp: 前缀键不落库（ADK 语义为单
// invocation 内有效）。存量 agent 会话数据废弃不迁移（spec #99）。
type MongoSessionService struct {
	coll *mongo.Collection
	now  func() time.Time
}

// NewMongoSessionService 构造服务；coll 为会话集合（app/user 作用域 state 以
// 独立文档存入同一集合，不额外建集合）。
func NewMongoSessionService(coll *mongo.Collection) *MongoSessionService {
	return &MongoSessionService{coll: coll, now: func() time.Time { return time.Now().UTC() }}
}

var _ session.Service = (*MongoSessionService)(nil)

// 文档 kind。
const (
	kindSession = "session"
	kindApp     = "app"
	kindUser    = "user"
)

// storedEvent 单条事件：ADK Event 的 JSON 全文（含 ID/timestamp/content/actions）。
type storedEvent struct {
	Raw string `json:"raw" bson:"raw"`
}

// sessionDoc 会话文档。
type sessionDoc struct {
	ID        string         `json:"_id" bson:"_id"`
	Kind      string         `json:"kind" bson:"kind"`
	AppName   string         `json:"app_name" bson:"app_name"`
	UserID    string         `json:"user_id" bson:"user_id"`
	State     map[string]any `json:"state" bson:"state"`
	Events    []storedEvent  `json:"events" bson:"events"`
	CreatedAt time.Time      `json:"created_at" bson:"created_at"`
	UpdatedAt time.Time      `json:"updated_at" bson:"updated_at"`
}

// scopeDoc app/user 作用域 state 文档。
type scopeDoc struct {
	ID      string         `json:"_id" bson:"_id"`
	Kind    string         `json:"kind" bson:"kind"`
	AppName string         `json:"app_name" bson:"app_name"`
	UserID  string         `json:"user_id" bson:"user_id"`
	State   map[string]any `json:"state" bson:"state"`
}

func sessionKey(app, user, id string) string { return "s\x00" + app + "\x00" + user + "\x00" + id }
func appKey(app string) string               { return "a\x00" + app }
func userKey(app, user string) string        { return "u\x00" + app + "\x00" + user }

// splitStateDelta ADK 状态键分流：app:/user: 前缀键入各自作用域，temp: 键丢弃
// （单 invocation 内有效，不落库），其余为会话级。
func splitStateDelta(m map[string]any) (app, user, sess map[string]any) {
	app, user, sess = map[string]any{}, map[string]any{}, map[string]any{}
	for k, v := range m {
		switch {
		case strings.HasPrefix(k, session.KeyPrefixTemp):
		case strings.HasPrefix(k, session.KeyPrefixApp):
			app[k] = v
		case strings.HasPrefix(k, session.KeyPrefixUser):
			user[k] = v
		default:
			sess[k] = v
		}
	}
	return app, user, sess
}

// mergeStates 状态合并：后者覆盖前者（app < user < 会话级）。
func mergeStates(states ...map[string]any) map[string]any {
	out := map[string]any{}
	for _, m := range states {
		for k, v := range m {
			out[k] = v
		}
	}
	return out
}

// Create 打开会话；SessionID 缺省自动生成，重复 ID 报错。
func (s *MongoSessionService) Create(ctx context.Context, req *session.CreateRequest) (*session.CreateResponse, error) {
	if req.AppName == "" || req.UserID == "" {
		return nil, fmt.Errorf("app_name and user_id are required, got app_name: %q, user_id: %q", req.AppName, req.UserID)
	}
	id := req.SessionID
	if id == "" {
		id = platform.NewUUID(ctx)
	}

	appDelta, userDelta, sessDelta := splitStateDelta(req.State)
	now := s.now()
	doc := &sessionDoc{
		ID:        sessionKey(req.AppName, req.UserID, id),
		Kind:      kindSession,
		AppName:   req.AppName,
		UserID:    req.UserID,
		State:     sessDelta,
		Events:    []storedEvent{},
		CreatedAt: now,
		UpdatedAt: now,
	}
	if _, err := s.coll.InsertOne(ctx, doc); err != nil {
		return nil, fmt.Errorf("adk: insert session: %w", err)
	}
	if err := s.writeScopes(ctx, req.AppName, req.UserID, appDelta, userDelta); err != nil {
		return nil, err
	}
	// 返回的会话视图带全量 state：已有 app/user 作用域 state 一并并入
	appState, userState, err := s.readScopes(ctx, req.AppName, req.UserID)
	if err != nil {
		return nil, err
	}
	state := mergeStates(appState, userState, sessDelta)
	return &session.CreateResponse{Session: newMongoSession(s, req.AppName, req.UserID, id, state, nil, now)}, nil
}

// Get 读回会话：合并后的 state、（按 ADK 窗口过滤后的）事件序列。
// 会话不存在或属于其他用户报 session.ErrNotFound。
func (s *MongoSessionService) Get(ctx context.Context, req *session.GetRequest) (*session.GetResponse, error) {
	if req.AppName == "" || req.UserID == "" || req.SessionID == "" {
		return nil, fmt.Errorf("app_name, user_id and session_id are required, got app_name: %q, user_id: %q, session_id: %q",
			req.AppName, req.UserID, req.SessionID)
	}
	doc, err := s.loadSession(ctx, req.AppName, req.UserID, req.SessionID)
	if err != nil {
		return nil, err
	}

	events := make([]*session.Event, 0, len(doc.Events))
	if !req.ExcludeEvents {
		for i, e := range doc.Events {
			ev := &session.Event{}
			if err := json.Unmarshal([]byte(e.Raw), ev); err != nil {
				return nil, fmt.Errorf("adk: decode stored event %d of session %q: %w", i, req.SessionID, err)
			}
			// 与 in-memory 服务一致：先保留 After 之后的，再取最近 NumRecentEvents 条
			if !req.After.IsZero() && ev.Timestamp.Before(req.After) {
				continue
			}
			events = append(events, ev)
		}
		if req.NumRecentEvents > 0 && len(events) > req.NumRecentEvents {
			events = events[len(events)-req.NumRecentEvents:]
		}
	}

	appState, userState, err := s.readScopes(ctx, req.AppName, req.UserID)
	if err != nil {
		return nil, err
	}
	state := mergeStates(appState, userState, doc.State)
	return &session.GetResponse{Session: newMongoSession(s, req.AppName, req.UserID, req.SessionID, state, events, doc.UpdatedAt)}, nil
}

// List 列出 app（可选限定 user）的会话，按最近更新时间升序（并列按 user ID、
// 会话 ID），不含事件。
func (s *MongoSessionService) List(ctx context.Context, req *session.ListRequest) (*session.ListResponse, error) {
	if req.AppName == "" {
		return nil, fmt.Errorf("app_name is required, got app_name: %q", req.AppName)
	}
	filter := bson.M{"kind": kindSession, "app_name": req.AppName}
	if req.UserID != "" {
		filter["user_id"] = req.UserID
	}
	cur, err := s.coll.Find(ctx, filter, options.Find().SetSort(bson.D{
		{Key: "updated_at", Value: 1}, {Key: "user_id", Value: 1}, {Key: "_id", Value: 1},
	}))
	if err != nil {
		return nil, fmt.Errorf("adk: list sessions: %w", err)
	}
	defer cur.Close(ctx)

	out := &session.ListResponse{Sessions: []session.Session{}}
	for cur.Next(ctx) {
		var doc sessionDoc
		if err := cur.Decode(&doc); err != nil {
			return nil, fmt.Errorf("adk: decode session: %w", err)
		}
		appState, userState, err := s.readScopes(ctx, doc.AppName, doc.UserID)
		if err != nil {
			return nil, err
		}
		state := mergeStates(appState, userState, doc.State)
		id := strings.TrimPrefix(doc.ID, sessionKey(doc.AppName, doc.UserID, ""))
		out.Sessions = append(out.Sessions, newMongoSession(s, doc.AppName, doc.UserID, id, state, nil, doc.UpdatedAt))
	}
	if err := cur.Err(); err != nil {
		return nil, fmt.Errorf("adk: iterate sessions: %w", err)
	}
	return out, nil
}

// Delete 删除会话；不存在（或属于其他用户）为 no-op。
func (s *MongoSessionService) Delete(ctx context.Context, req *session.DeleteRequest) error {
	if req.AppName == "" || req.UserID == "" || req.SessionID == "" {
		return fmt.Errorf("app_name, user_id and session_id are required, got app_name: %q, user_id: %q, session_id: %q",
			req.AppName, req.UserID, req.SessionID)
	}
	if _, err := s.coll.DeleteOne(ctx, bson.M{"_id": sessionKey(req.AppName, req.UserID, req.SessionID), "kind": kindSession}); err != nil {
		return fmt.Errorf("adk: delete session: %w", err)
	}
	return nil
}

// AppendEvent 追加事件并落库：无 ID 的事件就地补 ID（ADK Service 契约）；
// state delta 按 app:/user:/会话级分流持久化，temp: 键不落库；Partial 事件不
// 落库（ADK 语义：仅流式转发，不入会话历史）。会话不存在报 session.ErrNotFound。
func (s *MongoSessionService) AppendEvent(ctx context.Context, cur session.Session, ev *session.Event) error {
	if cur == nil {
		return errors.New("adk: session is nil")
	}
	if ev == nil {
		return errors.New("adk: event is nil")
	}
	if ev.Partial {
		return nil
	}
	if ev.ID == "" {
		ev.ID = platform.NewUUID(ctx)
	}
	if ev.Timestamp.IsZero() {
		ev.Timestamp = s.now()
	}

	sess, ok := cur.(*mongoSession)
	if !ok || sess.svc != s {
		return fmt.Errorf("adk: unexpected session type %T for session ID %s", cur, cur.ID())
	}
	appDelta, userDelta, sessDelta := splitStateDelta(ev.Actions.StateDelta)

	// 落库事件剔除 temp: 前缀键（与 in-memory 服务一致）；其余字段浅拷贝共享
	//（只写不读，无并发修改）。
	stored := *ev
	stored.Actions = ev.Actions
	stored.Actions.StateDelta = nil
	for k, v := range ev.Actions.StateDelta {
		if !strings.HasPrefix(k, session.KeyPrefixTemp) {
			if stored.Actions.StateDelta == nil {
				stored.Actions.StateDelta = map[string]any{}
			}
			stored.Actions.StateDelta[k] = v
		}
	}
	raw, err := json.Marshal(&stored)
	if err != nil {
		return fmt.Errorf("adk: encode event: %w", err)
	}

	filter := bson.M{"_id": sessionKey(sess.appName, sess.userID, sess.id), "kind": kindSession}
	update := bson.M{
		"$push": bson.M{"events": storedEvent{Raw: string(raw)}},
		"$set":  bson.M{"updated_at": ev.Timestamp},
	}
	if len(sessDelta) > 0 {
		// 会话级 state：读-改-写当前文档 state（键可能含点号，不能走字段路径更新）
		doc, err := s.loadSession(ctx, sess.appName, sess.userID, sess.id)
		if err != nil {
			return err
		}
		state := doc.State
		if state == nil {
			state = map[string]any{}
		}
		for k, v := range sessDelta {
			state[k] = v
		}
		update["$set"].(bson.M)["state"] = state
	}
	res, err := s.coll.UpdateOne(ctx, filter, update)
	if err != nil {
		return fmt.Errorf("adk: append event: %w", err)
	}
	if res.MatchedCount == 0 {
		return fmt.Errorf("%w: %q, cannot apply event", session.ErrNotFound, sess.id)
	}
	if err := s.writeScopes(ctx, sess.appName, sess.userID, appDelta, userDelta); err != nil {
		return err
	}

	// 就地更新内存态：完整 delta（含 temp: 键）到达本次 invocation 的会话视图
	sess.mu.Lock()
	defer sess.mu.Unlock()
	sess.events = append(sess.events, &stored)
	for k, v := range ev.Actions.StateDelta {
		sess.state[k] = v
	}
	sess.updatedAt = ev.Timestamp
	return nil
}

// loadSession 读会话文档；不存在或属于其他用户报 session.ErrNotFound。
func (s *MongoSessionService) loadSession(ctx context.Context, app, user, id string) (*sessionDoc, error) {
	var doc sessionDoc
	err := s.coll.FindOne(ctx, bson.M{"_id": sessionKey(app, user, id), "kind": kindSession}).Decode(&doc)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, fmt.Errorf("%w: %q", session.ErrNotFound, id)
	}
	if err != nil {
		return nil, fmt.Errorf("adk: read session %q: %w", id, err)
	}
	if doc.UserID != user {
		// 属于其他用户的会话按不存在处理（ADK Service 契约）
		return nil, fmt.Errorf("%w: %q", session.ErrNotFound, id)
	}
	return &doc, nil
}

// writeScopes 合并 upsert app/user 作用域 state（空 delta 跳过）。
func (s *MongoSessionService) writeScopes(ctx context.Context, app, user string, appDelta, userDelta map[string]any) error {
	if len(appDelta) > 0 {
		if err := s.mergeScope(ctx, appKey(app), kindApp, app, "", appDelta); err != nil {
			return err
		}
	}
	if len(userDelta) > 0 {
		if err := s.mergeScope(ctx, userKey(app, user), kindUser, app, user, userDelta); err != nil {
			return err
		}
	}
	return nil
}

// mergeScope 读-改-写一个作用域 state 文档（键可能含点号，不能走字段路径更新）。
func (s *MongoSessionService) mergeScope(ctx context.Context, id, kind, app, user string, delta map[string]any) error {
	var doc scopeDoc
	err := s.coll.FindOne(ctx, bson.M{"_id": id}).Decode(&doc)
	if err != nil && !errors.Is(err, mongo.ErrNoDocuments) {
		return fmt.Errorf("adk: read state scope %q: %w", id, err)
	}
	state := doc.State
	if state == nil {
		state = map[string]any{}
	}
	for k, v := range delta {
		state[k] = v
	}
	doc = scopeDoc{ID: id, Kind: kind, AppName: app, UserID: user, State: state}
	if _, err := s.coll.ReplaceOne(ctx, bson.M{"_id": id}, &doc, options.Replace().SetUpsert(true)); err != nil {
		return fmt.Errorf("adk: write state scope %q: %w", id, err)
	}
	return nil
}

// readScopes 读 app/user 作用域 state（无文档视为空）。
func (s *MongoSessionService) readScopes(ctx context.Context, app, user string) (map[string]any, map[string]any, error) {
	cur, err := s.coll.Find(ctx, bson.M{"kind": bson.M{"$in": bson.A{kindApp, kindUser}}, "app_name": app})
	if err != nil {
		return nil, nil, fmt.Errorf("adk: read state scopes: %w", err)
	}
	defer cur.Close(ctx)

	appState, userState := map[string]any{}, map[string]any{}
	for cur.Next(ctx) {
		var doc scopeDoc
		if err := cur.Decode(&doc); err != nil {
			return nil, nil, fmt.Errorf("adk: decode state scope: %w", err)
		}
		switch doc.Kind {
		case kindApp:
			for k, v := range doc.State {
				appState[k] = v
			}
		case kindUser:
			if doc.UserID == user {
				for k, v := range doc.State {
					userState[k] = v
				}
			}
		}
	}
	if err := cur.Err(); err != nil {
		return nil, nil, fmt.Errorf("adk: iterate state scopes: %w", err)
	}
	return appState, userState, nil
}

// mongoSession ADK session.Session 的 Mongo 实现：服务读出的一次性视图，
// 事件由 AppendEvent 增量维护。
type mongoSession struct {
	svc *MongoSessionService

	id      string
	appName string
	userID  string

	mu        sync.Mutex
	state     sessionState
	events    []*session.Event
	updatedAt time.Time
}

func newMongoSession(svc *MongoSessionService, app, user, id string, state map[string]any, events []*session.Event, updatedAt time.Time) *mongoSession {
	if state == nil {
		state = map[string]any{}
	}
	return &mongoSession{
		svc: svc, appName: app, userID: user, id: id,
		state: sessionState(state), events: events, updatedAt: updatedAt,
	}
}

func (s *mongoSession) ID() string      { return s.id }
func (s *mongoSession) AppName() string { return s.appName }
func (s *mongoSession) UserID() string  { return s.userID }

func (s *mongoSession) LastUpdateTime() time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.updatedAt
}

func (s *mongoSession) State() session.State {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state
}

func (s *mongoSession) Events() session.Events {
	s.mu.Lock()
	defer s.mu.Unlock()
	return storedEvents(s.events)
}

// storedEvents ADK session.Events 的切片实现。
type storedEvents []*session.Event

func (e storedEvents) All() iter.Seq[*session.Event] {
	return func(yield func(*session.Event) bool) {
		for _, ev := range e {
			if !yield(ev) {
				return
			}
		}
	}
}

func (e storedEvents) Len() int                { return len(e) }
func (e storedEvents) At(i int) *session.Event { return e[i] }

// sessionState ADK session.State 的 map 实现。
type sessionState map[string]any

func (s sessionState) Get(k string) (any, error) {
	v, ok := s[k]
	if !ok {
		return nil, fmt.Errorf("%w: %q", session.ErrStateKeyNotExist, k)
	}
	return v, nil
}

func (s sessionState) Set(k string, v any) error {
	s[k] = v
	return nil
}

func (s sessionState) All() iter.Seq2[string, any] {
	return func(yield func(string, any) bool) {
		for k, v := range s {
			if !yield(k, v) {
				return
			}
		}
	}
}
