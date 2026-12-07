package console

import (
	"errors"
	"time"

	"github.com/golang-jwt/jwt/v4"
)

var (
	errTokenExpired   = errors.New("token is expired")
	errTokenMalformed = errors.New("that's not even a token")
	errTokenInvalid   = errors.New("couldn't handle this token")
)

const tokenTTL = 30 * 24 * time.Hour

// Claims 是登录令牌的载荷。字段名（即 JSON key）与原 naive-admin-go 签发的令牌完全一致，
// 合并前签发的令牌在合并后仍然有效，不要改名。
type Claims struct {
	UID             int
	UserId          int
	Username        string
	RoleCodes       []string
	CurrentRoleCode string
	jwt.RegisteredClaims
}

func (c *Claims) superAdmin() bool { return c.CurrentRoleCode == superAdminRole }

func (c *Claims) hasRole(code string) bool {
	for _, r := range c.RoleCodes {
		if r == code {
			return true
		}
	}
	return false
}

type signer struct{ key []byte }

func (s signer) sign(uid int, username, current string, roles []string) (string, error) {
	return jwt.NewWithClaims(jwt.SigningMethodHS256, Claims{
		UID:              uid,
		UserId:           uid,
		Username:         username,
		RoleCodes:        roles,
		CurrentRoleCode:  current,
		RegisteredClaims: jwt.RegisteredClaims{ExpiresAt: jwt.NewNumericDate(time.Now().Add(tokenTTL))},
	}).SignedString(s.key)
}

func (s signer) parse(token string) (*Claims, error) {
	t, err := jwt.ParseWithClaims(token, &Claims{}, func(t *jwt.Token) (any, error) {
		if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, errTokenInvalid
		}
		return s.key, nil
	})
	if err != nil {
		var ve *jwt.ValidationError
		switch {
		case errors.As(err, &ve) && ve.Errors&jwt.ValidationErrorMalformed != 0:
			return nil, errTokenMalformed
		case errors.As(err, &ve) && ve.Errors&jwt.ValidationErrorExpired != 0:
			return nil, errTokenExpired
		default:
			return nil, errTokenInvalid
		}
	}
	if claims, ok := t.Claims.(*Claims); ok && t.Valid {
		return claims, nil
	}
	return nil, errTokenInvalid
}
