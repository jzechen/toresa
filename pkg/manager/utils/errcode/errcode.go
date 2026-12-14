/**
 * @Time: 2023/10/20 16:40
 * @Author: jzechen
 * @File: errcode.go
 * @Software: GoLand collector
 */

package errcode

// ErrCode define error code
type ErrCode int

//go:generate stringer -type ErrCode -linecomment
const (
	// Common Errors
	OK              ErrCode = iota // success
	DBErr                          // database operation error
	JsonMarshal                    // json marshall or unmarshall error
	ServerErr                      // server error
	NotFound                       // not found
	InvalidArgument                // invalid argument
	Conflict                       // conflict with current state
	Unauthorized                   // unauthorized
	Forbidden                      // forbidden
	TooManyRequests                // too many requests

	// agent 确认卡（spec §8：confirmID 10 分钟有效期）
	ConfirmExpired // 确认已过期（有效期 10 分钟），请重新发起

	// TODO: add error code here
)

func (ec ErrCode) Error() string {
	return ec.String()
}
