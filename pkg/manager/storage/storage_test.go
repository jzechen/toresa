/**
 * @Time: 2026/12/11 15:30
 * @Author: jzechen
 * @File: storage_test.go
 * @Software: GoLand toresa
 */

package storage_test

import (
	"context"
	"testing"

	"github.com/jzechen/toresa/pkg/manager/config"
	"github.com/jzechen/toresa/pkg/manager/storage"
	"github.com/stretchr/testify/require"
	tc "github.com/testcontainers/testcontainers-go"
	miniocontainer "github.com/testcontainers/testcontainers-go/modules/minio"
)

// startMinIO 用 testcontainers 起真实 MinIO 并返回存储客户端。
func startMinIO(t *testing.T) (*storage.Client, string) {
	t.Helper()
	ctx := context.Background()
	container, err := miniocontainer.RunContainer(ctx, tc.WithImage("minio/minio:RELEASE.2024-01-16T16-07-38Z"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Terminate(ctx) })

	endpoint, err := container.ConnectionString(ctx)
	require.NoError(t, err)

	cfg := &config.StorageConfig{
		Endpoint:  endpoint,
		AccessKey: container.Username,
		SecretKey: container.Password,
		Bucket:    "toresa-test",
		UseSSL:    false,
	}
	client, err := storage.NewClient(cfg)
	require.NoError(t, err)
	return client, endpoint
}

// TestPutGetRoundtrip EnsureBucket 后写入对象，可原样读回；重复
// EnsureBucket 幂等。
func TestPutGetRoundtrip(t *testing.T) {
	client, _ := startMinIO(t)
	ctx := context.Background()

	require.NoError(t, client.EnsureBucket(ctx))
	require.NoError(t, client.EnsureBucket(ctx), "second ensure should be idempotent")

	data := []byte("fake png bytes")
	key := "assets/source-1/task-1/v1.png"
	require.NoError(t, client.Put(ctx, key, data, "image/png"))

	got, err := client.Get(ctx, key)
	require.NoError(t, err)
	require.Equal(t, data, got)

	_, err = client.Get(ctx, "assets/no-such.png")
	require.Error(t, err, "missing object should error")
}

// TestEnsureBucketConcurrent 并发触发（规则 5）下多个改造任务同时建桶：
// BucketExists→MakeBucket 的 check-then-act 窗口内，输家会收到
// BucketAlreadyOwnedByYou，必须按幂等成功处理（曾致改造任务假失败、
// 源素材停留改造中，见 #41 的 CI 记录）。
func TestEnsureBucketConcurrent(t *testing.T) {
	client, _ := startMinIO(t)
	ctx := context.Background()

	const n = 8
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		go func() { errs <- client.EnsureBucket(ctx) }()
	}
	for i := 0; i < n; i++ {
		require.NoError(t, <-errs, "concurrent EnsureBucket must be idempotent-safe")
	}
}
