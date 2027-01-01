package console

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/cloudwego/hertz/pkg/common/config"
	"github.com/cloudwego/hertz/pkg/common/ut"
	"github.com/cloudwego/hertz/pkg/route"
	"gorm.io/gorm"
	gormtests "gorm.io/gorm/utils/tests"
)

// newLoginEngine 的数据库只生成 SQL 不执行，查询总是空结果：
// 登录过了人机验证、走到账号密码校验时会得到「账号或密码不正确」。
func newLoginEngine(t *testing.T, siteKey, secretKey, hostnames string) (*route.Engine, *Console) {
	t.Helper()
	db, err := gorm.Open(gormtests.DummyDialector{}, &gorm.Config{DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(Options{
		SigningKey:         testKey,
		DB:                 func() *gorm.DB { return db },
		TurnstileSiteKey:   siteKey,
		TurnstileSecretKey: secretKey,
		TurnstileHostnames: hostnames,
	})
	if err != nil {
		t.Fatal(err)
	}
	e := route.NewEngine(config.NewOptions(nil))
	s.Register(&e.RouterGroup)
	return e, s
}

// loginMessage 用固定的账号密码加上 proof 里的人机验证字段调登录接口，返回 message。
func loginMessage(t *testing.T, e *route.Engine, proof map[string]string) string {
	t.Helper()
	req := map[string]string{"username": "u", "password": "p"}
	maps.Copy(req, proof)
	b, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	out := do(t, e, http.MethodPost, "/auth/login", "", string(b))
	msg, _ := out["message"].(string)
	return msg
}

// solvedCaptcha 返回一组正确的图片验证码字段。
func solvedCaptcha(t *testing.T) map[string]string {
	t.Helper()
	id, _, _, err := newCaptcha()
	if err != nil {
		t.Fatal(err)
	}
	return map[string]string{"captchaId": id, "captcha": captchaStore.Get(id, false)}
}

// stubSiteverify 模拟 Cloudflare：按提交的 response 决定结果，并记录收到的表单。
func stubSiteverify(t *testing.T) (*httptest.Server, *[]url.Values) {
	t.Helper()
	got := &[]url.Values{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Error(err)
		}
		*got = append(*got, r.PostForm)
		switch r.PostForm.Get("response") {
		case "good":
			_, _ = w.Write([]byte(`{"success":true,"error-codes":[],"hostname":"sf.example","action":"login"}`))
		case "other-action":
			_, _ = w.Write([]byte(`{"success":true,"hostname":"sf.example","action":"signup"}`))
		case "no-action":
			_, _ = w.Write([]byte(`{"success":true,"hostname":"sf.example"}`))
		case "other-host":
			_, _ = w.Write([]byte(`{"success":true,"hostname":"evil.example","action":"login"}`))
		case "testing-key": // 官方测试密钥的结果不带 action
			_, _ = w.Write([]byte(`{"success":true,"hostname":"sf.example","metadata":{"result_with_testing_key":true}}`))
		case "testing-key-other-host":
			_, _ = w.Write([]byte(`{"success":true,"hostname":"example.com","metadata":{"result_with_testing_key":true}}`))
		case "status":
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte(`{"success":true}`))
		case "garbage":
			_, _ = w.Write([]byte(`<html>`))
		case "wrong-secret": // Cloudflare 对填错的服务端密钥返回 400
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"success":false,"error-codes":["invalid-input-secret"]}`))
		default:
			_, _ = w.Write([]byte(`{"success":false,"error-codes":["invalid-input-response"]}`))
		}
	}))
	t.Cleanup(srv.Close)
	return srv, got
}

func TestLoginTurnstile(t *testing.T) {
	srv, got := stubSiteverify(t)
	// 白名单可写多个，忽略空格和大小写
	e, s := newLoginEngine(t, "site-key", "secret-key", "other.example, SF.Example ,")
	s.turnstile.verifyURL = srv.URL

	const (
		missing     = "请先完成人机验证"
		rejected    = "人机验证未通过，请重试"
		unavailable = "人机验证服务暂时不可用，请稍后重试"
		passed      = "账号或密码不正确" // 过了人机验证，停在账号密码校验
	)

	if msg := loginMessage(t, e, nil); msg != missing || len(*got) != 0 {
		t.Fatalf("no token: %q, cloudflare calls %d", msg, len(*got))
	}
	if msg := loginMessage(t, e, solvedCaptcha(t)); msg != missing {
		t.Fatalf("a correct image captcha must not replace turnstile: %q", msg)
	}
	for token, want := range map[string]string{
		"bad": rejected, "status": unavailable, "garbage": unavailable, "good": passed,
		"other-action": rejected, "no-action": rejected, "other-host": rejected,
		"testing-key": passed, "testing-key-other-host": rejected,
	} {
		if msg := loginMessage(t, e, map[string]string{"turnstileToken": token}); msg != want {
			t.Errorf("token %q: got %q, want %q", token, msg, want)
		}
	}

	*got = nil
	if msg := loginMessage(t, e, map[string]string{"turnstileToken": strings.Repeat("x", 2049)}); msg != rejected || len(*got) != 0 {
		t.Fatalf("over-long token: %q, cloudflare calls %d", msg, len(*got))
	}

	loginMessage(t, e, map[string]string{"turnstileToken": "good"})
	if len(*got) != 1 || (*got)[0].Get("secret") != "secret-key" || (*got)[0].Get("response") != "good" {
		t.Fatalf("siteverify form: %v", *got)
	}

	srv.Close()
	if msg := loginMessage(t, e, map[string]string{"turnstileToken": "good"}); msg != unavailable {
		t.Fatalf("unreachable siteverify must fail closed: %q", msg)
	}
}

// 密钥填错时日志里要能看到原因，不能只有一个状态码。
func TestTurnstileVerifyReportsErrorCodes(t *testing.T) {
	srv, _ := stubSiteverify(t)
	v := newTurnstile("site-key", "secret-key", "sf.example")
	v.verifyURL = srv.URL
	ok, err := v.verify(context.Background(), "wrong-secret")
	if ok || err == nil || !strings.Contains(err.Error(), "400") || !strings.Contains(err.Error(), "invalid-input-secret") {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
}

// 验证码库对不存在的 id 返回空串：随便编一个 id 再把答案留空，不能因为 "" == "" 放行。
func TestLoginCaptchaRejectsEmptyAnswer(t *testing.T) {
	e, _ := newLoginEngine(t, "", "", "")
	for name, proof := range map[string]map[string]string{
		"empty answer": {"captchaId": "no-such-id", "captcha": ""},
		"no answer":    {"captchaId": "no-such-id"},
	} {
		if msg := loginMessage(t, e, proof); msg != "验证码不正确" {
			t.Errorf("%s: %q", name, msg)
		}
	}
}

func TestLoginCaptchaWithoutTurnstile(t *testing.T) {
	for name, conf := range map[string][3]string{
		"no keys":      {"", "", ""},
		"site only":    {"site-key", "", "sf.example"},
		"secret only":  {"", "secret-key", "sf.example"},
		"no hostnames": {"site-key", "secret-key", " , "},
	} {
		e, _ := newLoginEngine(t, conf[0], conf[1], conf[2])
		wrong := solvedCaptcha(t)
		wrong["captcha"] += "x"
		if msg := loginMessage(t, e, wrong); msg != "验证码不正确" {
			t.Errorf("%s: wrong captcha: %q", name, msg)
		}
		if msg := loginMessage(t, e, map[string]string{"turnstileToken": "good"}); msg != "验证码不正确" {
			t.Errorf("%s: a turnstile token must not replace the captcha: %q", name, msg)
		}
		if msg := loginMessage(t, e, solvedCaptcha(t)); msg != "账号或密码不正确" {
			t.Errorf("%s: correct captcha: %q", name, msg)
		}
	}
}

func TestAuthOptions(t *testing.T) {
	for name, tc := range map[string]struct{ site, secret, hosts, want string }{
		"enabled":      {"site-key", "secret-key", "sf.example", "site-key"},
		"trimmed":      {" site-key\n", " secret-key\n", "sf.example\n", "site-key"},
		"disabled":     {"", "", "", ""},
		"site only":    {"site-key", "", "sf.example", ""},
		"secret only":  {"", "secret-key", "sf.example", ""},
		"blank":        {"site-key", "  ", "sf.example", ""},
		"no hostnames": {"site-key", "secret-key", "", ""},
	} {
		e, _ := newLoginEngine(t, tc.site, tc.secret, tc.hosts)
		w := ut.PerformRequest(e, http.MethodGet, "/auth/options", nil)
		var out struct {
			Code int `json:"code"`
			Data struct {
				TurnstileSiteKey *string `json:"turnstileSiteKey"`
			} `json:"data"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatalf("%s: %d %v (%s)", name, w.Code, err, w.Body.String())
		}
		if out.Code != 0 || out.Data.TurnstileSiteKey == nil || *out.Data.TurnstileSiteKey != tc.want {
			t.Errorf("%s: %s", name, w.Body.String())
		}
		if strings.Contains(w.Body.String(), "secret-key") {
			t.Errorf("%s: secret key leaked: %s", name, w.Body.String())
		}
		if got := string(w.Header().Peek("Cache-Control")); got != "no-store" {
			t.Errorf("%s: Cache-Control %q", name, got)
		}
		// 部署清单的就绪探针访问 /auth/captcha，启用 Turnstile 后也必须可用
		if w := ut.PerformRequest(e, http.MethodGet, "/auth/captcha", nil); w.Code != http.StatusOK || len(w.Header().Peek("X-Captcha-Id")) == 0 {
			t.Errorf("%s: captcha endpoint: %d", name, w.Code)
		}
	}
}
