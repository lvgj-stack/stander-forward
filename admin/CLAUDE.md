# admin — 管理后端（naive-admin-go）

Gin 服务，两类职责：

1. **自有功能**：登录 / 验证码 / JWT、用户、角色、权限菜单（`api/auth.go`、`user.go`、`role.go`、`permissions.go`，数据在 admin 自己的库，`init.sql`）。
2. **控制面代理**：`POST /stander/:group?Action=` → `api/stander.go`。

## 控制面代理（不要再手写转发）

`api.Stander` 由 spec 驱动：

- 只放行 `controller/pkg/api/spec/actions.go` 中 `From: spec.Web` 的 action，其它一律 `action not found`；
- 请求体**原样**转发，JWT 中的 `uid` / `roleId` 作为 `X-User-Id` / `X-Role-Id` 透传，并带上内部令牌 `X-Internal-Token`（`STANDER_INTERNAL_TOKEN`）；
- 控制面的 `Result` 按 action 的 `View` 整形（`Page` → `{pageData,total}`、`Field` → 单个字段、`Empty` → null、默认原样）后用 `Resp.Succ` 返回。

所以给前端加接口时**只改 controller 的 spec**，admin 不用动。admin 自己需要调控制面时（例如创建用户后绑定套餐）用：

```go
client.CallJSON(c, client.Identity{UserID: uid}, "plan", "AssociatePlan", &stander_req.AssociatePlanReq{...})
```

这类内部 action 在 spec 中标 `From: spec.Internal`，不会暴露给前端。

## 约定

- 响应统一 `Resp.Succ(c, data)` / `Resp.Err(c, code, msg)`（`api/base.go`），HTTP 状态恒为 200，前端看 `code`。
- 配置全部来自环境变量（`.env.example`）：`APP_PORT`、MySQL、`JWT_SIGNING_KEY`、`STANDER_URL`、`STANDER_INTERNAL_TOKEN`、`CORS_ORIGINS`。
- `go.mod` 用 `replace github.com/Mr-LvGJ/stander => ../controller`，controller 改动立即生效；镜像构建上下文是仓库根目录。
- 测试：`api/stander_test.go` 用 httptest 假控制面验证代理，可照此为新逻辑写测试；不要写依赖真实数据库的测试。
