package console

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/common/hlog"
)

// Cloudflare Turnstile 人机验证（spec 0032）：两个密钥和域名白名单都配置时，登录用它代替图片验证码。
const (
	// TurnstileSiteKeyEnv 站点密钥，公开值，经 GET /auth/options 下发给登录页。
	TurnstileSiteKeyEnv = "STANDER_TURNSTILE_SITE_KEY"
	// TurnstileSecretKeyEnv 服务端密钥，只用于向 Cloudflare 核验令牌。
	TurnstileSecretKeyEnv = "STANDER_TURNSTILE_SECRET_KEY"
	// TurnstileHostnamesEnv 允许完成验证的控制台域名，逗号分隔；生产环境不要写 localhost。
	TurnstileHostnamesEnv = "STANDER_TURNSTILE_HOSTNAMES"

	// turnstileAction 与登录页组件的 action 一致（web/src/components/TurnstileWidget.vue）。
	turnstileAction   = "login"
	turnstileMaxToken = 2048

	turnstileVerifyURL = "https://challenges.cloudflare.com/turnstile/v0/siteverify"
)

type turnstile struct {
	siteKey   string
	secretKey string
	hostnames map[string]bool
	verifyURL string
	client    *http.Client
}

// newTurnstile 在两个密钥和域名白名单都配置时启用 Turnstile，否则返回 nil（登录用图片验证码）。
func newTurnstile(siteKey, secretKey, hostnames string) *turnstile {
	siteKey, secretKey = strings.TrimSpace(siteKey), strings.TrimSpace(secretKey)
	allowed := map[string]bool{}
	for _, h := range strings.Split(hostnames, ",") {
		if h = strings.ToLower(strings.TrimSpace(h)); h != "" {
			allowed[h] = true
		}
	}
	if siteKey == "" || secretKey == "" || len(allowed) == 0 {
		if siteKey != "" || secretKey != "" || len(allowed) > 0 {
			hlog.Warnf("%s、%s、%s 没有配齐，登录仍使用图片验证码", TurnstileSiteKeyEnv, TurnstileSecretKeyEnv, TurnstileHostnamesEnv)
		}
		return nil
	}
	hlog.Infof("控制台登录使用 Cloudflare Turnstile 人机验证")
	return &turnstile{siteKey: siteKey, secretKey: secretKey, hostnames: allowed, verifyURL: turnstileVerifyURL, client: &http.Client{Timeout: 10 * time.Second}}
}

// verify 向 Cloudflare 核验一次性令牌。令牌无效时返回 (false, nil)，返回 error 表示核验服务不可用。
func (t *turnstile) verify(ctx context.Context, token string) (bool, error) {
	if len(token) > turnstileMaxToken {
		return false, nil
	}
	form := url.Values{"secret": {t.secretKey}, "response": {token}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.verifyURL, strings.NewReader(form.Encode()))
	if err != nil {
		return false, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := t.client.Do(req)
	if err != nil {
		return false, err
	}
	defer res.Body.Close()
	var out struct {
		Success    bool     `json:"success"`
		ErrorCodes []string `json:"error-codes"`
		Hostname   string   `json:"hostname"`
		Action     string   `json:"action"`
		Metadata   struct {
			TestingKey bool `json:"result_with_testing_key"`
		} `json:"metadata"`
	}
	err = json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&out)
	if res.StatusCode != http.StatusOK {
		// 服务端密钥填错是 400 + invalid-input-secret，错误码带进日志
		return false, fmt.Errorf("siteverify: http status %d %v", res.StatusCode, out.ErrorCodes)
	}
	if err != nil {
		return false, fmt.Errorf("siteverify: %w", err)
	}
	switch {
	case !out.Success:
		hlog.CtxWarnf(ctx, "turnstile rejected: %v", out.ErrorCodes)
	case !t.hostnames[strings.ToLower(out.Hostname)]:
		hlog.CtxWarnf(ctx, "turnstile rejected: hostname %q 不在 %s 中", out.Hostname, TurnstileHostnamesEnv)
	// 官方测试密钥不返回 action；生产误配测试密钥时，上面的域名校验会拦住（它返回 example.com）
	case out.Action != turnstileAction && !out.Metadata.TestingKey:
		hlog.CtxWarnf(ctx, "turnstile rejected: action %q", out.Action)
	default:
		return true, nil
	}
	return false, nil
}

type authOptionsResp struct {
	TurnstileSiteKey string `json:"turnstileSiteKey"`
}

// authOptions 告诉登录页用哪种人机验证：turnstileSiteKey 为空表示图片验证码。
func (s *Console) authOptions(_ context.Context, c *app.RequestContext) {
	var o authOptionsResp
	if s.turnstile != nil {
		o.TurnstileSiteKey = s.turnstile.siteKey
	}
	c.Header("Cache-Control", "no-store")
	succ(c, o)
}
