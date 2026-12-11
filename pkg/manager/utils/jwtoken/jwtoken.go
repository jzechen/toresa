/**
 * @Time: 2026/12/11 23:30
 * @Author: jzechen
 * @File: jwtoken.go
 * @Software: GoLand toresa
 */

// Package jwtoken 管理端 HS256 JWT 的签发与校验（ADR-0006）。
// services/admin 负责签发，gin 中间件负责校验，两层共用本包。
package jwtoken

import (
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// Claims 管理端会话声明：单管理员，sub 固定为账号名。
type Claims struct {
	Username string `json:"username"`
	jwt.RegisteredClaims
}

// Sign 以 HS256 签发会话 token，返回 token 字符串与过期时间。
func Sign(secret []byte, username string, ttl time.Duration) (string, time.Time, error) {
	now := time.Now()
	expiresAt := now.Add(ttl)
	claims := Claims{
		Username: username,
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   username,
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(expiresAt),
		},
	}
	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(secret)
	return token, expiresAt, err
}

// Parse 校验 HS256 JWT（仅接受 HS256，含 exp 校验），返回账号名。
func Parse(secret []byte, tokenString string) (string, error) {
	token, err := jwt.ParseWithClaims(tokenString, &Claims{}, func(t *jwt.Token) (interface{}, error) {
		return secret, nil
	}, jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}))
	if err != nil {
		return "", err
	}
	claims, ok := token.Claims.(*Claims)
	if !ok || !token.Valid {
		return "", jwt.ErrTokenInvalidClaims
	}
	return claims.Username, nil
}
