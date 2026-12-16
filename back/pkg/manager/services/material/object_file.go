/**
 * @Time: 2026/12/16 22:00
 * @Author: jzechen
 * @File: object_file.go
 * @Software: GoLand toresa
 */

package material

import (
	"context"
	"fmt"

	"github.com/jzechen/toresa/pkg/manager/storage"
	"github.com/jzechen/toresa/pkg/manager/utils/errcode"
)

// readStoredObject 读取已落本地对象存储的文件本体（源素材文件与素材变体文件
// 两类端点共用的 file reader）：rangeHeader 非空时解析单段 Range，命中合法
// 范围先 Stat 取总长、再按偏移/长度 GetRange（不读整个大对象），非法或不可
// 满足的范围回退整文件 200。对象缺失按 404 处理（存储被清理属于数据缺失，
// 非服务端故障）；未配置对象存储属服务端故障 5xx（评审规则 2）。
// 返回数据与整文件字节数；Range 命中时 partial 为 true、start 为切片起始偏移。
// contentType 由调用方按各自素材推导后传入（源素材按 filetype/文件类型，
// 变体按对象 key 扩展名），本函数不掺和 Content-Type 语义。
func (h *Handler) readStoredObject(ctx context.Context, key, rangeHeader string) (data []byte, totalSize, start int64, partial bool, err error) {
	if h.store == nil {
		return nil, 0, 0, false, errcode.ServerErr // 未配置对象存储属服务端故障（评审规则 2）
	}
	if rangeHeader != "" {
		size, statErr := h.store.Stat(ctx, key)
		if statErr != nil {
			if storage.IsNoSuchKey(statErr) {
				return nil, 0, 0, false, errcode.NotFound
			}
			return nil, 0, 0, false, fmt.Errorf("stat object %s failed with %w", key, statErr)
		}
		if br, ok := storage.ParseRange(rangeHeader, size); ok {
			slice, getErr := h.store.GetRange(ctx, key, br.Start, br.Length)
			if getErr != nil {
				if storage.IsNoSuchKey(getErr) {
					return nil, 0, 0, false, errcode.NotFound
				}
				return nil, 0, 0, false, fmt.Errorf("get object %s range %d-%d failed with %w", key, br.Start, br.End(), getErr)
			}
			return slice, size, br.Start, true, nil
		}
	}
	full, getErr := h.store.Get(ctx, key)
	if getErr != nil {
		if storage.IsNoSuchKey(getErr) {
			return nil, 0, 0, false, errcode.NotFound // 对象缺失按 404 处理，而非服务器错误
		}
		return nil, 0, 0, false, fmt.Errorf("get object %s failed with %w", key, getErr)
	}
	return full, int64(len(full)), 0, false, nil
}
