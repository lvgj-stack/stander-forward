package console

import (
	"context"
	"crypto/md5"
	"fmt"

	"github.com/cloudwego/hertz/pkg/app"
)

type loginReq struct {
	Username  string `json:"username,required"`
	Password  string `json:"password,required"`
	Captcha   string `json:"captcha,required"`
	CaptchaID string `json:"captchaId,required"`
}

type loginResp struct {
	AccessToken string `json:"accessToken"`
}

// hashPassword 与原 naive-admin-go 一致（md5 十六进制）。更换算法需要另开 spec 处理存量密码。
func hashPassword(p string) string { return fmt.Sprintf("%x", md5.Sum([]byte(p))) }

func (s *Console) login(ctx context.Context, c *app.RequestContext) {
	var r loginReq
	if err := c.BindAndValidate(&r); err != nil {
		fail(c, codeFailed, err.Error())
		return
	}
	if !verifyCaptcha(r.CaptchaID, r.Captcha) {
		fail(c, codeFailed, "验证码不正确")
		return
	}
	db := s.db().WithContext(ctx)
	var u userRow
	if err := db.Where("username = ? AND password = ?", r.Username, hashPassword(r.Password)).Limit(1).Find(&u).Error; err != nil {
		fail(c, codeFailed, err.Error())
		return
	}
	if u.ID == 0 {
		fail(c, codeFailed, "账号或密码不正确")
		return
	}
	var roles []string
	if err := db.Model(&roleRow{}).
		Where("id IN (?)", db.Model(&userRoleRow{}).Where("userId = ?", u.ID).Select("roleId")).
		Order("id asc").Pluck("code", &roles).Error; err != nil {
		fail(c, codeFailed, err.Error())
		return
	}
	current := ""
	if len(roles) > 0 {
		current = roles[0]
	}
	s.issue(c, u.ID, u.Username, current, roles)
}

func (s *Console) logout(_ context.Context, c *app.RequestContext) { succ(c, true) }

// switchRole 切换当前角色，只能切到自己拥有的角色。
func (s *Console) switchRole(_ context.Context, c *app.RequestContext) {
	claims := claimsOf(c)
	role := c.Param("role")
	if !claims.hasRole(role) {
		fail(c, codeForbidden, "permission deny")
		return
	}
	s.issue(c, claims.UID, claims.Username, role, claims.RoleCodes)
}

func (s *Console) issue(c *app.RequestContext, uid int, username, current string, roles []string) {
	token, err := s.signer.sign(uid, username, current, roles)
	if err != nil {
		fail(c, codeFailed, err.Error())
		return
	}
	succ(c, loginResp{AccessToken: token})
}
