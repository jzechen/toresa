/**
 * @Time: 2023/10/26 16:48
 * @Author: jzechen
 * @File: mongo_test.go
 * @Software: GoLand toresa
 */

package mdb

import (
	"context"
	"flag"
	"os"
	"testing"
	"time"

	"github.com/jzechen/toresa/pkg/manager/config"
	"k8s.io/klog/v2"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

var collect *mongo.Collection

func TestMain(m *testing.M) {
	flag.Parse()
	// 本测试依赖外部 MongoDB（默认 mongodb://root:root@172.17.0.1:27017），
	// 未提供 TORESA_TEST_MONGO 时跳过，保证 go test ./... 在任意环境可跑。
	addr := os.Getenv("TORESA_TEST_MONGO")
	if addr == "" {
		klog.Infoln("TORESA_TEST_MONGO not set, skipping mdb tests")
		os.Exit(0)
	}
	mgo, err := NewMongoDBImpl(context.Background(), &config.MongoConfig{
		Addr:        addr,
		Database:    "test",
		DialTimeout: 3 * time.Second,
	})
	if err != nil {
		panic(err)
	}
	collect, _ = mgo.GetCollection("test", "golangMongoAPI")
	m.Run()
	_ = mgo.Close()
}

func TestMongoImpl_Operation(t *testing.T) {
	docs := []interface{}{
		bson.D{{Key: "_id", Value: "1"}, {Key: "name", Value: "Alice"}, {Key: "age", Value: 18}},
		bson.D{{Key: "_id", Value: "2"}, {Key: "name", Value: "Bob"}, {Key: "age", Value: 16}},
		bson.D{{Key: "_id", Value: "3"}, {Key: "name", Value: "Caren"}, {Key: "age", Value: 20}},
	}
	res, err := collect.InsertMany(context.TODO(), docs)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("insertOne succeed, ids: %v", res.InsertedIDs)

	//filter := bson.D{{"title", "Star Wars"}}
	opts := options.Find().SetSort(bson.D{{Key: "age", Value: 1}})
	cursor, err := collect.Find(context.TODO(), bson.D{}, opts)
	if err != nil {
		t.Fatal(err)
	}

	var results []bson.M
	err = cursor.All(context.TODO(), &results)
	if err != nil {
		t.Fatal(err)
	}
	for index, result := range results {
		t.Logf("[%d] %v", index+1, result)
	}

	dRes, err := collect.DeleteMany(context.TODO(), bson.D{})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("deleteMany succeed, count: %v", dRes.DeletedCount)
}
