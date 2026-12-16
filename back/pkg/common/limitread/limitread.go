/**
 * @Time: 2026/12/16
 * @Author: jzechen
 * @File: limitread.go
 * @Software: GoLand toresa
 */

// Package limitread 限界读取（CODING_STANDARDS 规则 7）的仓库唯一实现：
// 对外部 HTTP 响应体等不可信来源读取时，读 limit+1 字节探测超限，超限报错
// 而不返回截断数据。此前 generation 与 ccsources 各持有同义变体
// （readLimitedSize/readLimitedBody/readLimited + Download 内联段），#104 收敛。
package limitread

import (
	"fmt"
	"io"
)

// OverLimitError 响应体超过 limit：读满 limit+1 字节仍未到 EOF。调用方可经
// errors.As 识别超限（如 ccsources 下载按文件语境重述错误信息）。
type OverLimitError struct {
	Limit int64
}

func (e *OverLimitError) Error() string {
	return fmt.Sprintf("response body exceeds %d bytes limit", e.Limit)
}

// Read 读取 r 全部内容但不超过 limit 字节：读 limit+1 字节探测超限，
// 超限返回 *OverLimitError（不返回截断数据），读取错误原样透传。
func Read(r io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, &OverLimitError{Limit: limit}
	}
	return data, nil
}
