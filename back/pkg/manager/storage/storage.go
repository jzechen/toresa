/**
 * @Time: 2026/12/11 15:30
 * @Author: jzechen
 * @File: storage.go
 * @Software: GoLand toresa
 */

package storage

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/jzechen/toresa/pkg/manager/config"
	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

// Client 对象存储客户端（S3 兼容，MinIO 为本地部署形态，ADR-0004）。
// MongoDB 只存元数据，素材文件一律经此入桶。
type Client struct {
	mc     *minio.Client
	bucket string
}

// NewClient 构造对象存储客户端（连接惰性建立，构造不产生网络 IO）。
func NewClient(cfg *config.StorageConfig) (*Client, error) {
	mc, err := minio.New(cfg.Endpoint, &minio.Options{
		Creds:  credentials.NewStaticV4(cfg.AccessKey, cfg.SecretKey, ""),
		Secure: cfg.UseSSL,
	})
	if err != nil {
		return nil, fmt.Errorf("create minio client failed with %w", err)
	}
	return &Client{mc: mc, bucket: cfg.Bucket}, nil
}

// EnsureBucket 确保素材桶存在；已存在时幂等。并发触发（规则 5）下
// 两个 EnsureBucket 可能同时通过 exists 检查，后建者收到
// BucketAlreadyOwnedByYou——按幂等成功处理，不作为失败。
func (c *Client) EnsureBucket(ctx context.Context) error {
	exists, err := c.mc.BucketExists(ctx, c.bucket)
	if err != nil {
		return fmt.Errorf("check bucket failed with %w", err)
	}
	if exists {
		return nil
	}
	if err := c.mc.MakeBucket(ctx, c.bucket, minio.MakeBucketOptions{}); err != nil {
		var resp minio.ErrorResponse
		if errors.As(err, &resp) && resp.Code == "BucketAlreadyOwnedByYou" {
			return nil
		}
		return fmt.Errorf("create bucket failed with %w", err)
	}
	return nil
}

// Put 写入一个对象。
func (c *Client) Put(ctx context.Context, key string, data []byte, contentType string) error {
	_, err := c.mc.PutObject(ctx, c.bucket, key, bytes.NewReader(data), int64(len(data)),
		minio.PutObjectOptions{ContentType: contentType})
	if err != nil {
		return fmt.Errorf("put object %s failed with %w", key, err)
	}
	return nil
}

// Get 读取一个对象；对象不存在时返回错误（可用 IsNoSuchKey 识别）。
func (c *Client) Get(ctx context.Context, key string) ([]byte, error) {
	obj, err := c.mc.GetObject(ctx, c.bucket, key, minio.GetObjectOptions{})
	if err != nil {
		return nil, fmt.Errorf("get object %s failed with %w", key, err)
	}
	defer obj.Close()

	var buf bytes.Buffer
	if _, err := buf.ReadFrom(obj); err != nil {
		return nil, fmt.Errorf("read object %s failed with %w", key, err)
	}
	return buf.Bytes(), nil
}

// GetRange 按偏移/长度读取对象切片（服务端 Range 预览的数据源）：带
// SetRange 的 GetObject 只从对象存储取请求的字节段，不读整个大对象。
// offset/length 越界或对象实际长度不足时返回错误，避免把截断数据当作
// 完整的 206 片段返回。length 为 0 时返回空切片。
func (c *Client) GetRange(ctx context.Context, key string, offset, length int64) ([]byte, error) {
	if offset < 0 || length < 0 {
		return nil, fmt.Errorf("invalid range offset=%d length=%d for object %s", offset, length, key)
	}
	if length == 0 {
		return []byte{}, nil
	}
	opts := minio.GetObjectOptions{}
	if err := opts.SetRange(offset, offset+length-1); err != nil {
		return nil, fmt.Errorf("set range %d-%d for object %s failed with %w", offset, offset+length-1, key, err)
	}
	obj, err := c.mc.GetObject(ctx, c.bucket, key, opts)
	if err != nil {
		return nil, fmt.Errorf("get object %s range %d-%d failed with %w", key, offset, offset+length-1, err)
	}
	defer obj.Close()

	buf := bytes.NewBuffer(make([]byte, 0, length))
	n, err := buf.ReadFrom(obj)
	if err != nil {
		return nil, fmt.Errorf("read object %s range %d-%d failed with %w", key, offset, offset+length-1, err)
	}
	if n != length {
		return nil, fmt.Errorf("read object %s range %d-%d short read: got %d bytes, want %d", key, offset, offset+length-1, n, length)
	}
	return buf.Bytes(), nil
}

// Stat 返回对象大小（字节）；导出打包的体积上限校验用（真实对象大小，
// 不按源素材尺寸估算）。
func (c *Client) Stat(ctx context.Context, key string) (int64, error) {
	info, err := c.mc.StatObject(ctx, c.bucket, key, minio.StatObjectOptions{})
	if err != nil {
		return 0, fmt.Errorf("stat object %s failed with %w", key, err)
	}
	return info.Size, nil
}

// Delete 删除一个对象；对象本不存在时同样视为成功（S3 语义，删除幂等）。
func (c *Client) Delete(ctx context.Context, key string) error {
	if err := c.mc.RemoveObject(ctx, c.bucket, key, minio.RemoveObjectOptions{}); err != nil {
		return fmt.Errorf("remove object %s failed with %w", key, err)
	}
	return nil
}

// ObjectURI 返回对象的内部地址（minio://bucket/key）：自有素材等落本地
// 存储的源素材用它作 source_url 记录（#61，不依赖外部 URL），不对外可解引。
func (c *Client) ObjectURI(key string) string {
	return "minio://" + c.bucket + "/" + key
}

// ReaderAt 把对象适配成 io.ReaderAt：每次读取按需经 GetRange 取对应字节段，
// 不把整个对象读进内存（zip 包内条目按需直出：archive/zip 依 ReaderAt 随机
// 读中央目录与条目数据，一段 zip 只拉一段字节）。size 为对象字节数（先 Stat
// 取得）；读取越过对象末尾返回 io.EOF，符合 io.ReaderAt 语义。
func (c *Client) ReaderAt(ctx context.Context, key string, size int64) io.ReaderAt {
	return &objectReaderAt{c: c, ctx: ctx, key: key, size: size}
}

// objectReaderAt storage.GetRange 的 io.ReaderAt 适配（无内部游标，并发读安全）。
type objectReaderAt struct {
	c    *Client
	ctx  context.Context
	key  string
	size int64
}

// ReadAt 填满 p 或返回错误：可用字节不足时返回读到的字节数与 io.EOF；
// 起点越界返回 io.EOF（io.ReaderAt 约定）。
func (r *objectReaderAt) ReadAt(p []byte, off int64) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if off < 0 || off >= r.size {
		return 0, io.EOF
	}
	n := int64(len(p))
	if off+n > r.size {
		n = r.size - off
	}
	data, err := r.c.GetRange(r.ctx, r.key, off, n)
	if err != nil {
		return 0, err
	}
	copy(p, data)
	if int64(len(data)) < int64(len(p)) {
		return len(data), io.EOF
	}
	return len(data), nil
}

// IsNoSuchKey 判断错误是否为对象不存在（MinIO NoSuchKey），
// 供调用方把缺失对象映射为 NotFound 而非服务器错误。
func IsNoSuchKey(err error) bool {
	var resp minio.ErrorResponse
	if errors.As(err, &resp) {
		return resp.Code == "NoSuchKey"
	}
	return false
}
