package console

import (
	"context"
	"crypto/md5"
	"fmt"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/common/hlog"
)

type loginReq struct {
	Username string `json:"username,required"`
	Password string `json:"password,required"`
	// 人机验证字段按启用的方式二选一，见 checkHuman。
	Captcha        string `json:"captcha"`
	CaptchaID      string `json:"captchaId"`
	TurnstileToken string `json:"turnstileToken"`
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
	if reason := s.checkHuman(ctx, &r); reason != "" {
		fail(c, codeFailed, reason)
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

// checkHuman 是密码校验前的人机验证，返回给用户看的拒绝原因，通过时返回空串。
// 用哪一种由配置决定，客户端不能选：启用 Turnstile 后图片验证码字段被忽略。
func (s *Console) checkHuman(ctx context.Context, r *loginReq) string {
	if s.turnstile == nil {
		if !verifyCaptcha(r.CaptchaID, r.Captcha) {
			return "验证码不正确"
		}
		return ""
	}
	if r.TurnstileToken == "" {
		return "请先完成人机验证"
	}
	ok, err := s.turnstile.verify(ctx, r.TurnstileToken)
	if err != nil {
		hlog.CtxErrorf(ctx, "turnstile siteverify failed: %v", err)
		return "人机验证服务暂时不可用，请稍后重试"
	}
	if !ok {
		return "人机验证未通过，请重试"
	}
	return ""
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
