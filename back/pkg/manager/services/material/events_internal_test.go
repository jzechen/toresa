/**
 * @Time: 2026/12/16 17:30
 * @Author: jzechen
 * @File: events_internal_test.go
 * @Software: GoLand toresa
 */

package material

// 流程事件写入口的内部用例：emit 与 Handler.events 均未导出，须同包驱动
//（同 export_size_internal_test.go 的取舍——不能经外部测试包）。

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jzechen/toresa/pkg/manager/config"
	"github.com/jzechen/toresa/pkg/manager/mdb"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/mongodb"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
)

// newEventTestColl 启动 Mongo 容器，返回 material_events 集合句柄与可断开的
// mdb 实现（emit 吞错用例需要先取句柄再断开连接）。
func newEventTestColl(t *testing.T) (*mongo.Collection, mdb.Interface) {
	t.Helper()
	ctx := context.Background()
	mongoC, err := mongodb.RunContainer(ctx, testcontainers.WithImage("mongo:6"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = mongoC.Terminate(ctx) })
	uri, err := mongoC.ConnectionString(ctx)
	require.NoError(t, err)
	mgo, err := mdb.NewMongoDBImpl(ctx, &config.MongoConfig{
		Addr:        uri,
		Database:    "toresa_test",
		DialTimeout: 10 * time.Second,
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = mgo.Close() })
	coll, err := mgo.GetCollection("toresa_test", mdb.MaterialEventCollection)
	require.NoError(t, err)
	return coll, mgo
}

// TestEmitSwallowsDBFailure 事件写入失败不得影响主流程（#116 硬要求）：
// 数据库断开后 emit 正常返回（不 panic、不外抛、不长时间阻塞），由 klog 兜底。
func TestEmitSwallowsDBFailure(t *testing.T) {
	coll, mgo := newEventTestColl(t)
	h := &Handler{events: coll}
	require.NoError(t, mgo.Close(), "预先断开数据库连接")

	h.emit(context.Background(), &mdb.MaterialEvent{
		Stage: mdb.EventStageCollect,
		Event: mdb.EventCollectTaskStarted,
		Level: mdb.EventLevelInfo,
	})
	// 走到这里即通过：emit 吞掉了写入错误
}

// TestEmitTruncatesErrorDetail 错误消息入库截断（spec §5：detail 为小对象，
// 错误消息允许入库、原始堆栈不允许）：超长错误按 rune 截到白名单上限，
// 不产生半个字符。
func TestEmitTruncatesErrorDetail(t *testing.T) {
	coll, _ := newEventTestColl(t)
	h := &Handler{events: coll}
	ctx := context.Background()

	long := strings.Repeat("查", 3000) // 多字节 rune，验证按 rune 截断
	h.emit(ctx, &mdb.MaterialEvent{
		SourceID: "trunc-me",
		Stage:    mdb.EventStageArchive,
		Event:    mdb.EventArchiveSourceFailed,
		Level:    mdb.EventLevelError,
		Detail:   mdb.EventDetail{Error: long},
	})

	var got mdb.MaterialEvent
	require.NoError(t, coll.FindOne(ctx, bson.D{{Key: "source_id", Value: "trunc-me"}}).Decode(&got))
	// 上限 512 与 mdb.maxDetailErrorRunes 对应（变更时须同步 consciously）
	require.Len(t, []rune(got.Detail.Error), 512)
}

// TestMaterialEventToRspCopiesAllFields detail 白名单逐字段拷贝兜底（code-review
// S3，与 mdb 包的字段集合同构测试配套）：反射给 mdb.EventDetail 全字段填非零值，
// 经 materialEventToRsp 投影后响应侧同名字段必须全部非零——两侧字段同名但
// 拷贝漏项在此红（集合同构测不出「两侧都有、中间没抄」的漏拷）。
func TestMaterialEventToRspCopiesAllFields(t *testing.T) {
	// 非零值填充：detail 字段均为标量（string/整数/浮点），按 kind 覆盖
	scalarNonZero := func(v reflect.Value) {
		switch v.Kind() {
		case reflect.String:
			v.SetString("x")
		case reflect.Int, reflect.Int32, reflect.Int64:
			v.SetInt(1)
		case reflect.Float64:
			v.SetFloat(0.5)
		default:
			t.Fatalf("EventDetail 出现未覆盖的字段类型 %s，请同步本用例", v.Kind())
		}
	}

	detail := mdb.EventDetail{}
	dv := reflect.ValueOf(&detail).Elem()
	for i := 0; i < dv.NumField(); i++ {
		scalarNonZero(dv.Field(i))
	}

	rsp := materialEventToRsp(&mdb.MaterialEvent{Detail: detail})
	rd := reflect.ValueOf(rsp.Detail)
	for i := 0; i < rd.NumField(); i++ {
		name := rd.Type().Field(i).Name
		require.False(t, rd.Field(i).IsZero(), "detail 字段 %s 未拷贝进响应 DTO", name)
	}
}
