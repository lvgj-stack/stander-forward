# Stander Web

stander 转发控制台前端，后端为同仓库的 [controller](../controller)（stander 控制面，控制台接口见 `controller/pkg/console`）。

技术栈：Vue 3 · TypeScript · Vite · Naive UI · Pinia · ECharts

## 功能

| 页面 | 说明 |
| --- | --- |
| 登录 | 用户名 / 密码 + 人机验证（Cloudflare Turnstile，未配置时为图片验证码），记住用户名 |
| 概览 | 规则/节点/隧道/流量统计、近 30 天流量曲线、套餐用量环、流量排行、节点状态 |
| 转发规则 | 链路可视化（入口:端口 → 隧道 → 目标）、按流量排序、新建/编辑（实时链路预览）、分段测速 |
| 节点 | 入口/出口筛选、接入状态、IPv4/IPv6 一键复制、流量倍率、可用隧道展开、一键安装命令 |
| 隧道 | TLS/TCP 筛选、在出口节点上创建隧道（支持优先 IPv6）、重命名、删除 |
| 隧道组 | 权重占比 / 备用隧道可视化，动态添加成员 |
| 用户与套餐（管理员） | 账号 + 角色 + 套餐 + 本期用量 + 到期时间，续期快捷按钮、重置密码、启用/禁用 |
| 个人设置 | 资料、修改密码、深色模式、控制端地址（用于生成安装命令） |

多角色账号可在顶栏切换当前角色（调用 `/auth/current-role/switch/:role`）。

## 开发

```bash
pnpm install
# 连接真实后端：在 .env 中设置 VITE_PROXY_TARGET（默认 http://localhost:8123，即 make dev-controller）
pnpm dev            # http://localhost:3200

# 没有数据库时可用内置 mock 后端预览（账号 admin / 123456，验证码任意）
pnpm mock & pnpm dev
# 预览 Turnstile 登录页（Cloudflare 官方测试站点密钥）
MOCK_TURNSTILE_SITE_KEY=1x00000000000000000000AA pnpm mock & pnpm dev
```

## 访问后端的两种方式

1. **同源代理（默认）**：`VITE_API_BASE_URL` 留空，请求发往 `/api`，开发时由 Vite proxy、生产时由 nginx 转发。
2. **直接跨域**：构建时设置 `VITE_API_BASE_URL=https://api.example.com`，前端直接请求控制面。
   需要在控制面设置环境变量 `CORS_ORIGINS=https://console.example.com`（逗号分隔，`*` 表示任意来源；留空不启用 CORS）。

登录页先请求 `GET /auth/options`：返回了 `turnstileSiteKey` 就显示 Cloudflare Turnstile 组件，登录时提交 `turnstileToken`；
否则用图片验证码（不依赖 cookie：`GET /auth/captcha` 在响应头 `X-Captcha-Id` 中返回 id，随 `captchaId` 一起提交）。

## 部署

```bash
pnpm build                                            # 同源代理模式
VITE_API_BASE_URL=https://api.example.com pnpm build  # 跨域直连模式
```

或使用 Docker：

```bash
docker build -t stander-web .
docker run -d -p 80:80 -e BACKEND_HOST=<控制面地址:端口> stander-web
```

nginx 配置见 `deploy/nginx.conf`：`/api/*` 去掉前缀后转发到控制面（`/api/api/*` 一律 403，控制面内部接口 `/api/v1` 不经 web 暴露）。
