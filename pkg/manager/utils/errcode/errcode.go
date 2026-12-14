/**
 * @Time: 2023/10/20 16:40
 * @Author: jzechen
 * @Software: GoLand collector
 */

package errcode

// ErrCode define error code.
//
// 命名即开发者标识（stringer 生成的 String() 返回常量名）；
// 用户可见文案一律出自语言包（pkg/manager/utils/lang，ADR-0009），
// 不要在这里为常量加 linecomment 充当文案——那会改变 String() 的输出。
type ErrCode int

//go:generate stringer -type ErrCode
const (
	// Common Errors
	OK ErrCode = iota
	// DBErr database operation error
	DBErr
	// JsonMarshal json marshall or unmarshall error
	JsonMarshal
	// ServerErr server error
	ServerErr
	// NotFound not found
	NotFound
	// InvalidArgument invalid argument
	InvalidArgument
	// Conflict conflict with current state
	Conflict
	// Unauthorized unauthorized
	Unauthorized
	// Forbidden forbidden
	Forbidden
	// TooManyRequests too many requests
	TooManyRequests

	// Agent 域
	// ConfirmExpired 确认卡过期：confirmID 有效期 10 分钟（spec §8）
	ConfirmExpired

	// TODO: add error code here
)

func (ec ErrCode) Error() string {
	return ec.String()
}
