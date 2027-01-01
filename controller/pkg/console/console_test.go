package console

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image/png"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/common/config"
	"github.com/cloudwego/hertz/pkg/common/ut"
	"github.com/cloudwego/hertz/pkg/route"
	"github.com/golang-jwt/jwt/v4"

	"github.com/Mr-LvGJ/stander/pkg/common"
	"github.com/Mr-LvGJ/stander/pkg/rpc"
)

const testKey = "test-key"

// legacyClaims 与原 naive-admin-go（admin/utils/jwt.go）GenerateToken 中签名用的结构完全一致：
// 字段无 json tag，JSON key 即字段名。用它签出的令牌模拟合并前已签发的令牌。
type legacyClaims struct {
	UID             int
	UserId          int
	Username        string
	RoleCodes       []string
	CurrentRoleCode string
	jwt.RegisteredClaims
}

type echoReq struct {
	PageNo   int
	NodeType string `json:"nodeType"`
}

// 用真实 spec 中的 action 名，handler 换成假的（不碰数据库）。
var fakeHandlers = rpc.Handlers{
	"node/ListNodes": rpc.H(func(_ context.Context, c *app.RequestContext, r *echoReq) (any, error) {
		return map[string]any{
			"Nodes":      []any{map[string]any{"id": json.Number("9007199254740993"), "uid": c.GetInt32(common.HeaderUserKey), "role": c.GetString(common.HeaderRoleKey), "page": r.PageNo, "type": r.NodeType}},
			"TotalCount": 1,
		}, nil
	}),
	"node/AddNode": rpc.H(func(context.Context, *app.RequestContext, *echoReq) (any, error) {
		return map[string]string{"Key": "abc"}, nil
	}),
	"node/DeleteNode": rpc.H(func(context.Context, *app.RequestContext, *echoReq) (any, error) { return nil, errBoom }),
	"node/RegisterNode": rpc.H(func(context.Context, *app.RequestContext, *echoReq) (any, error) {
		panic("non-web action must not run")
	}),
	"plan/AssociatePlan": rpc.H(func(context.Context, *app.RequestContext, *echoReq) (any, error) {
		panic("internal action must not run")
	}),
}

var errBoom = errors.New("boom")

func newEngine(t *testing.T) (*route.Engine, *Console) {
	t.Helper()
	s, err := New(Options{SigningKey: testKey, Handlers: fakeHandlers})
	if err != nil {
		t.Fatal(err)
	}
	e := route.NewEngine(config.NewOptions(nil))
	s.Register(&e.RouterGroup)
	return e, s
}

func token(t *testing.T, s *Console, uid int, current string, roles ...string) string {
	t.Helper()
	tok, err := s.signer.sign(uid, "u", current, roles)
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

func do(t *testing.T, e *route.Engine, method, path, tok, body string) map[string]any {
	t.Helper()
	headers := []ut.Header{{Key: "Content-Type", Value: "application/json"}}
	if tok != "" {
		headers = append(headers, ut.Header{Key: "Authorization", Value: "Bearer " + tok})
	}
	w := ut.PerformRequest(e, method, path, &ut.Body{Body: strings.NewReader(body), Len: len(body)}, headers...)
	if w.Code != http.StatusOK {
		t.Fatalf("%s %s: http status %d, body %s", method, path, w.Code, w.Body.String())
	}
	var out map[string]any
	d := json.NewDecoder(w.Body)
	d.UseNumber()
	if err := d.Decode(&out); err != nil {
		t.Fatalf("%s %s: %v (%s)", method, path, err, w.Body.String())
	}
	return out
}

func TestConsoleRequiresKey(t *testing.T) {
	if _, err := New(Options{}); err != ErrNoSigningKey {
		t.Fatalf("empty signing key should be rejected, got %v", err)
	}
}

func TestJWTCompatible(t *testing.T) {
	legacyToken, err := jwt.NewWithClaims(jwt.SigningMethodHS256, legacyClaims{
		UID: 7, UserId: 7, Username: "alice", RoleCodes: []string{"SUPER_ADMIN", "USER"}, CurrentRoleCode: "USER",
		RegisteredClaims: jwt.RegisteredClaims{ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour))},
	}).SignedString([]byte("legacy-key"))
	if err != nil {
		t.Fatal(err)
	}
	claims, err := signer{key: []byte("legacy-key")}.parse(legacyToken)
	if err != nil {
		t.Fatal(err)
	}
	if claims.UID != 7 || claims.Username != "alice" || claims.CurrentRoleCode != "USER" || !claims.hasRole("SUPER_ADMIN") {
		t.Fatalf("legacy claims: %+v", claims)
	}
	// 新签发的令牌 JSON key 与旧令牌一致
	tok, _ := signer{key: []byte("k")}.sign(7, "alice", "USER", []string{"USER"})
	payload, _ := jwt.DecodeSegment(strings.Split(tok, ".")[1])
	for _, k := range []string{`"UID":7`, `"UserId":7`, `"Username":"alice"`, `"RoleCodes":["USER"]`, `"CurrentRoleCode":"USER"`} {
		if !strings.Contains(string(payload), k) {
			t.Fatalf("payload %s missing %s", payload, k)
		}
	}
}

func TestJWTMiddleware(t *testing.T) {
	e, s := newEngine(t)
	expired, _ := jwt.NewWithClaims(jwt.SigningMethodHS256, Claims{UID: 1, RegisteredClaims: jwt.RegisteredClaims{
		ExpiresAt: jwt.NewNumericDate(time.Now().Add(-time.Hour)),
	}}).SignedString([]byte(testKey))
	otherKey, _ := signer{key: []byte("other")}.sign(1, "u", superAdminRole, []string{superAdminRole})
	none, _ := jwt.NewWithClaims(jwt.SigningMethodNone, Claims{UID: 1, CurrentRoleCode: superAdminRole}).SignedString(jwt.UnsafeAllowNoneSignatureType)

	for name, tc := range map[string]struct{ tok, msg string }{
		"missing":   {"", "请求未携带token，无权限访问"},
		"garbage":   {"abc", errTokenMalformed.Error()},
		"expired":   {expired, "授权已过期"},
		"other key": {otherKey, errTokenInvalid.Error()},
		"alg none":  {none, errTokenInvalid.Error()},
	} {
		out := do(t, e, http.MethodPost, "/auth/logout", tc.tok, "")
		if out["code"] != json.Number("401") || out["message"] != tc.msg {
			t.Errorf("%s: %v", name, out)
		}
	}
	if out := do(t, e, http.MethodPost, "/auth/logout", token(t, s, 1, "USER", "USER"), ""); out["code"] != json.Number("0") {
		t.Fatalf("valid token: %v", out)
	}
}

func TestSwitchRole(t *testing.T) {
	e, s := newEngine(t)
	tok := token(t, s, 7, "USER", "USER")
	if out := do(t, e, http.MethodPost, "/auth/current-role/switch/SUPER_ADMIN", tok, ""); out["code"] != json.Number("403") {
		t.Fatalf("switching to a role the user does not have must fail: %v", out)
	}
	out := do(t, e, http.MethodPost, "/auth/current-role/switch/SUPER_ADMIN", token(t, s, 7, "USER", "USER", "SUPER_ADMIN"), "")
	data, _ := out["data"].(map[string]any)
	claims, err := s.signer.parse(data["accessToken"].(string))
	if err != nil || claims.CurrentRoleCode != "SUPER_ADMIN" || claims.UID != 7 {
		t.Fatalf("switch: %v %+v %v", out, claims, err)
	}
}

func TestSuperAdminRoutes(t *testing.T) {
	e, s := newEngine(t)
	// 带 SUPER_ADMIN 角色但当前角色是 USER，同样不能访问
	tok := token(t, s, 7, "USER", "USER", "SUPER_ADMIN")
	for _, r := range [][2]string{
		{http.MethodGet, "/user"}, {http.MethodPost, "/user"}, {http.MethodDelete, "/user/3"},
		{http.MethodPatch, "/user/password/reset/3"}, {http.MethodGet, "/role"},
	} {
		if out := do(t, e, r[0], r[1], tok, `{"id":3,"password":"x"}`); out["code"] != json.Number("403") {
			t.Errorf("%s %s should require SUPER_ADMIN: %v", r[0], r[1], out)
		}
	}
}

func TestCheckUpdateUser(t *testing.T) {
	str := func(s string) *string { return &s }
	yes := true
	admin := &Claims{UID: 1, CurrentRoleCode: superAdminRole}
	user := &Claims{UID: 7, CurrentRoleCode: "USER"}
	for name, tc := range map[string]struct {
		c  *Claims
		r  updateUserReq
		ok bool
	}{
		"admin edits anyone":          {admin, updateUserReq{ID: 3, Enable: &yes, Password: str("x")}, true},
		"user changes own password":   {user, updateUserReq{ID: 7, OldPassword: str("a"), NewPassword: str("b")}, true},
		"user without old password":   {user, updateUserReq{ID: 7, NewPassword: str("b")}, false},
		"user sets password directly": {user, updateUserReq{ID: 7, Password: str("b")}, false},
		"user changes other password": {user, updateUserReq{ID: 3, OldPassword: str("a"), NewPassword: str("b")}, false},
		"user grants self roles":      {user, updateUserReq{ID: 7, OldPassword: str("a"), NewPassword: str("b"), RoleIDs: &[]int{1}}, false},
		"user enables self":           {user, updateUserReq{ID: 7, Enable: &yes}, false},
	} {
		if err := checkUpdateUser(tc.c, &tc.r); (err == nil) != tc.ok {
			t.Errorf("%s: got %v", name, err)
		}
	}
}

func TestCaptcha(t *testing.T) {
	e, _ := newEngine(t)
	w := ut.PerformRequest(e, http.MethodGet, "/auth/captcha", nil)
	id := string(w.Header().Peek("X-Captcha-Id"))
	if w.Code != http.StatusOK || id == "" || !strings.HasPrefix(string(w.Header().ContentType()), "image/") || len(w.Body.Bytes()) == 0 {
		t.Fatalf("captcha: %d %q %s", w.Code, id, w.Header().ContentType())
	}
	answer := captchaStore.Get(id, false)
	if verifyCaptcha(id, "wrong") || verifyCaptcha("", "") {
		t.Fatal("wrong answer must not verify")
	}
	// 上面的错误答案已经让这个验证码失效（一次性），重新生成一个验证
	id2, _, _, _ := newCaptcha()
	if !verifyCaptcha(id2, strings.ToUpper(captchaStore.Get(id2, false))) || verifyCaptcha(id2, answer) {
		t.Fatal("captcha should verify case-insensitively and only once")
	}
}

// 登录页按 120×40 铺满显示验证码图片（web/src/views/Login.vue），比例不一致会被裁掉一截。
func TestCaptchaImageSize(t *testing.T) {
	_, _, img, err := newCaptcha()
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(img))
	if err != nil || cfg.Width != 120 || cfg.Height != 40 {
		t.Fatalf("captcha image %dx%d, %v", cfg.Width, cfg.Height, err)
	}
}

func TestConsoleStander(t *testing.T) {
	e, s := newEngine(t)
	tok := token(t, s, 7, "ADMIN", "ADMIN")

	out := do(t, e, http.MethodPost, "/stander/node?Action=ListNodes", tok, `{"PageNo":2,"nodeType":"inbound"}`)
	data, _ := json.Marshal(out["data"])
	want := `{"pageData":[{"id":9007199254740993,"page":2,"role":"ADMIN","type":"inbound","uid":7}],"total":1}`
	if out["code"] != json.Number("0") || string(data) != want {
		t.Fatalf("ListNodes:\n got %s %v\nwant %s", data, out, want)
	}
	if out := do(t, e, http.MethodPost, "/stander/node?Action=AddNode", tok, `{}`); out["data"] != "abc" {
		t.Fatalf("AddNode: %v", out)
	}
	if out := do(t, e, http.MethodPost, "/stander/node?Action=DeleteNode", tok, `{}`); out["code"] != json.Number("20001") || out["message"] != errBoom.Error() {
		t.Fatalf("action error should surface: %v", out)
	}
	// 非 Web 调用方的 action 不对前端开放
	for _, path := range []string{"/stander/node?Action=RegisterNode", "/stander/plan?Action=AssociatePlan", "/stander/nope?Action=X", "/stander/node"} {
		if out := do(t, e, http.MethodPost, path, tok, `{}`); out["code"] == json.Number("0") || !strings.Contains(out["message"].(string), "action not found") {
			t.Fatalf("%s should be rejected: %v", path, out)
		}
	}
	if out := do(t, e, http.MethodPost, "/stander/node?Action=ListNodes", "", `{}`); out["code"] != json.Number("401") {
		t.Fatalf("stander requires login: %v", out)
	}
}
