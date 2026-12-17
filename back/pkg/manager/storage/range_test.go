/**
 * @Time: 2026/12/16 10:00
 * @Author: jzechen
 * @File: range_test.go
 * @Software: GoLand toresa
 */

package storage_test

import (
	"context"
	"io"
	"testing"

	"github.com/jzechen/toresa/pkg/manager/storage"
	"github.com/stretchr/testify/require"
)

// TestParseRange 单段 HTTP Range 解析：合法范围给出偏移/长度，非法或
// 不可满足的范围返回 ok=false，由调用方回退整文件 200（不回 500）。
func TestParseRange(t *testing.T) {
	tests := []struct {
		name   string
		header string
		size   int64
		want   storage.ByteRange
		ok     bool
	}{
		{name: "open end", header: "bytes=0-1023", size: 4096, want: storage.ByteRange{Start: 0, Length: 1024}, ok: true},
		{name: "middle", header: "bytes=100-199", size: 4096, want: storage.ByteRange{Start: 100, Length: 100}, ok: true},
		{name: "from offset to end", header: "bytes=4000-", size: 4096, want: storage.ByteRange{Start: 4000, Length: 96}, ok: true},
		{name: "suffix", header: "bytes=-100", size: 4096, want: storage.ByteRange{Start: 3996, Length: 100}, ok: true},
		{name: "suffix larger than object", header: "bytes=-9999", size: 4096, want: storage.ByteRange{Start: 0, Length: 4096}, ok: true},
		{name: "end clamped to object", header: "bytes=4000-9999", size: 4096, want: storage.ByteRange{Start: 4000, Length: 96}, ok: true},
		{name: "whole object", header: "bytes=0-", size: 4096, want: storage.ByteRange{Start: 0, Length: 4096}, ok: true},
		{name: "surrounding space", header: " bytes=0-9 ", size: 100, want: storage.ByteRange{Start: 0, Length: 10}, ok: true},

		{name: "empty header", header: "", size: 100, ok: false},
		{name: "wrong unit", header: "items=0-9", size: 100, ok: false},
		{name: "missing equals", header: "bytes0-9", size: 100, ok: false},
		{name: "missing dash", header: "bytes=9", size: 100, ok: false},
		{name: "open both ends", header: "bytes=-", size: 100, ok: false},
		{name: "multiple ranges unsupported", header: "bytes=0-9,20-29", size: 100, ok: false},
		{name: "start beyond object", header: "bytes=100-", size: 100, ok: false},
		{name: "start beyond object with end", header: "bytes=100-200", size: 100, ok: false},
		{name: "reversed", header: "bytes=20-10", size: 100, ok: false},
		{name: "negative start", header: "bytes=-20-30", size: 100, ok: false},
		{name: "zero suffix", header: "bytes=-0", size: 100, ok: false},
		{name: "empty object", header: "bytes=0-", size: 0, ok: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := storage.ParseRange(tt.header, tt.size)
			require.Equal(t, tt.ok, ok)
			if tt.ok {
				require.Equal(t, tt.want, got)
				require.Equal(t, tt.want.Start+tt.want.Length-1, got.End())
			}
		})
	}
}

// TestGetRangeReadsExactSlice 按偏移/长度从对象存储取数：只返回请求的
// 字节切片（服务端 Range 响应的数据源），不把整个对象读出来。
func TestGetRangeReadsExactSlice(t *testing.T) {
	client, _ := startMinIO(t)
	ctx := context.Background()
	require.NoError(t, client.EnsureBucket(ctx))

	data := []byte("abcdefghijklmnopqrstuvwxyz")
	key := "assets/source-1/v1.wav"
	require.NoError(t, client.Put(ctx, key, data, "audio/wav"))

	got, err := client.GetRange(ctx, key, 5, 4)
	require.NoError(t, err)
	require.Equal(t, []byte("fghi"), got)

	got, err = client.GetRange(ctx, key, 20, 6)
	require.NoError(t, err)
	require.Equal(t, []byte("uvwxyz"), got)

	got, err = client.GetRange(ctx, key, 0, int64(len(data)))
	require.NoError(t, err)
	require.Equal(t, data, got)

	_, err = client.GetRange(ctx, "assets/missing.wav", 0, 1)
	require.Error(t, err, "missing object should error")
}

// TestReaderAtSlicesObject ReaderAt 适配 io.ReaderAt 语义：随机访问分段读取
// （zip 包内条目按需直出的数据源），越过对象末尾返回 io.EOF，起点越界返回
// (0, io.EOF)，全程不把整个对象读进内存。
func TestReaderAtSlicesObject(t *testing.T) {
	client, _ := startMinIO(t)
	ctx := context.Background()
	require.NoError(t, client.EnsureBucket(ctx))

	data := []byte("abcdefghijklmnopqrstuvwxyz")
	key := "assets/source-1/bundle.zip"
	require.NoError(t, client.Put(ctx, key, data, "application/zip"))

	ra := client.ReaderAt(ctx, key, int64(len(data)))

	// 中段读取：填满缓冲
	buf := make([]byte, 4)
	n, err := ra.ReadAt(buf, 10)
	require.NoError(t, err)
	require.Equal(t, 4, n)
	require.Equal(t, []byte("klmn"), buf)

	// 尾段不足：读到末尾并返回 io.EOF
	buf = make([]byte, 10)
	n, err = ra.ReadAt(buf, 22)
	require.Equal(t, io.EOF, err)
	require.Equal(t, 4, n)
	require.Equal(t, []byte("wxyz"), buf[:n])

	// 起点越界：(0, io.EOF)
	n, err = ra.ReadAt(buf, int64(len(data)))
	require.Equal(t, 0, n)
	require.Equal(t, io.EOF, err)

	// 空缓冲：(0, nil)
	n, err = ra.ReadAt(nil, 0)
	require.NoError(t, err)
	require.Equal(t, 0, n)
}
