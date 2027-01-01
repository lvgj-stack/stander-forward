// Package console 是控制台（web 前端）的后端：登录（Turnstile 或图片验证码）/ JWT、用户与角色，以及 POST /stander/{group}。
// 原来是独立的 naive-admin-go 服务，现在跑在控制面进程里（spec 0003）。
//
// 路径、参数和 {code, message, data} 响应格式与原服务保持一致，前端无需改动。
// /stander/{group} 只放行 spec 中 From == Web 的 action，在进程内直接执行，按 View 整形返回值。
package console

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/route"
	"github.com/hertz-contrib/cors"
	"gorm.io/gorm"

	"github.com/Mr-LvGJ/stander/pkg/rpc"
)

const (
	// SigningKeyEnv 登录令牌签名密钥（必填），与原 naive-admin-go 使用同一个值，已签发的令牌继续有效。
	SigningKeyEnv = "JWT_SIGNING_KEY"
	// CORSOriginsEnv 允许跨域访问控制台的来源，逗号分隔；为空时不启用 CORS（生产经 web nginx 同源访问）。
	CORSOriginsEnv = "CORS_ORIGINS"

	superAdminRole = "SUPER_ADMIN"
	claimsKey      = "console.claims"
)

// Options 是控制台的依赖。
type Options struct {
	SigningKey string
	// Handlers 是控制面的 action 实现表（service.ControllerHandlers()）。
	Handlers rpc.Handlers
	// DB 返回控制面的数据库连接。
	DB func() *gorm.DB
	// AssociatePlan 给用户绑定套餐（新建用户时调用），planID 为 0 时不绑定。
	AssociatePlan func(ctx context.Context, userID int32, planID int64) error
	// Streams 是 GET /stream/{name} 提供的 SSE 流（service.ConsoleStreams()，spec 0016）。
	Streams map[string]StreamFunc
	// TurnstileSiteKey / TurnstileSecretKey 是 Cloudflare Turnstile 的站点密钥和服务端密钥，
	// TurnstileHostnames 是允许完成验证的控制台域名（逗号分隔）。三项都非空时启用（spec 0032）。
	TurnstileSiteKey   string
	TurnstileSecretKey string
	TurnstileHostnames string
}

// Console 持有控制台路由需要的依赖。
type Console struct {
	signer        signer
	handlers      rpc.Handlers
	db            func() *gorm.DB
	associatePlan func(ctx context.Context, userID int32, planID int64) error
	streams       map[string]StreamFunc
	turnstile     *turnstile
}

// ErrNoSigningKey 在未配置签名密钥时返回：空密钥签出的令牌任何人都能伪造。
var ErrNoSigningKey = errors.New(SigningKeyEnv + " is required")

func New(o Options) (*Console, error) {
	if o.SigningKey == "" {
		return nil, ErrNoSigningKey
	}
	return &Console{signer: signer{key: []byte(o.SigningKey)}, handlers: o.Handlers, db: o.DB, associatePlan: o.AssociatePlan, streams: o.Streams, turnstile: newTurnstile(o.TurnstileSiteKey, o.TurnstileSecretKey, o.TurnstileHostnames)}, nil
}

// Register 在 r 上注册控制台路由。
func (s *Console) Register(r *route.RouterGroup) {
	r.POST("/auth/login", s.login)
	r.GET("/auth/captcha", captcha)
	r.GET("/auth/options", s.authOptions)

	g := r.Group("", s.requireLogin)
	g.POST("/auth/logout", s.logout)
	g.POST("/auth/current-role/switch/:role", s.switchRole)

	g.GET("/user/detail", s.userDetail)
	g.PATCH("/user/profile/:id", s.updateProfile)
	g.PATCH("/user/:id", s.updateUser)
	g.GET("/user", requireSuperAdmin, s.listUsers)
	g.POST("/user", requireSuperAdmin, s.addUser)
	g.DELETE("/user/:id", requireSuperAdmin, s.deleteUser)
	g.PATCH("/user/password/reset/:id", requireSuperAdmin, s.updateUser)
	g.GET("/role", requireSuperAdmin, s.listRoles)

	// 控制面 action，可用 action 见 pkg/api/spec/actions.go（From: spec.Web）
	g.POST("/stander/:group", s.stander)
	// SSE 流，可用流见 Options.Streams
	g.GET("/stream/:name", s.stream)
}

// requireLogin 校验 Authorization: Bearer <token>，把载荷放进上下文。
func (s *Console) requireLogin(_ context.Context, c *app.RequestContext) {
	token := string(c.GetHeader("Authorization"))
	if token == "" {
		abort(c, codeUnauthorized, "请求未携带token，无权限访问")
		return
	}
	token = strings.TrimPrefix(token, "Bearer ")
	claims, err := s.signer.parse(token)
	if err != nil {
		if errors.Is(err, errTokenExpired) {
			abort(c, codeUnauthorized, "授权已过期")
			return
		}
		abort(c, codeUnauthorized, err.Error())
		return
	}
	c.Set(claimsKey, claims)
}

func requireSuperAdmin(_ context.Context, c *app.RequestContext) {
	if !claimsOf(c).superAdmin() {
		abort(c, codeForbidden, "permission deny")
	}
}

func claimsOf(c *app.RequestContext) *Claims {
	v, _ := c.Get(claimsKey)
	claims, _ := v.(*Claims)
	if claims == nil {
		return &Claims{}
	}
	return claims
}

// CORS 按逗号分隔的来源列表生成 CORS 中间件；origins 为空时返回 nil（不启用）。"*" 表示允许任意来源。
func CORS(origins string) app.HandlerFunc {
	var list []string
	for _, o := range strings.Split(origins, ",") {
		if o = strings.TrimSpace(o); o != "" {
			list = append(list, o)
		}
	}
	if len(list) == 0 {
		return nil
	}
	cfg := cors.Config{
		AllowMethods:  []string{"GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"},
		AllowHeaders:  []string{"Origin", "Content-Type", "Accept", "Authorization"},
		ExposeHeaders: []string{"Content-Length", "X-Captcha-Id"},
		MaxAge:        12 * time.Hour,
	}
	if len(list) == 1 && list[0] == "*" {
		cfg.AllowAllOrigins = true
	} else {
		cfg.AllowOrigins = list
	}
	return cors.New(cfg)
}
