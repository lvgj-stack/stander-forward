# Stander Web

为 [naive-admin-go](https://github.com/lvgj-stack/naive-admin-go) + [stander-forward](https://github.com/lvgj-stack/stander-forward) 重新编写的转发控制台前端。

技术栈：Vue 3 · TypeScript · Vite · Naive UI · Pinia · ECharts

## 功能

| 页面 | 说明 |
| --- | --- |
| 登录 | 用户名 / 密码 / 图形验证码，记住用户名，深浅色切换 |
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
# 连接真实后端：在 .env 中设置 VITE_PROXY_TARGET（默认 http://localhost:8085）
pnpm dev            # http://localhost:3200

# 没有数据库时可用内置 mock 后端预览（账号 admin / 123456，验证码任意）
pnpm mock & pnpm dev
```

## 访问后端的两种方式

1. **同源代理（默认）**：`VITE_API_BASE_URL` 留空，请求发往 `/api`，开发时由 Vite proxy、生产时由 nginx 转发。
2. **直接跨域**：构建时设置 `VITE_API_BASE_URL=https://api.example.com`，前端直接请求 naive-admin-go。
   后端需要带上 `feat/cors-stateless-captcha` 分支的改动（CORS 放行 `Authorization`/`PATCH`、验证码改为无状态），
   并在后端 `.env` 中设置 `CORS_ORIGINS=https://console.example.com`（留空表示允许任意来源）。

验证码不再依赖 cookie：`GET /auth/captcha` 在响应头 `X-Captcha-Id` 中返回 id，登录时随 `captchaId` 一起提交。

## 部署

```bash
pnpm build                                            # 同源代理模式
VITE_API_BASE_URL=https://api.example.com pnpm build  # 跨域直连模式
```

或使用 Docker：

```bash
docker build -t stander-web .
docker run -d -p 80:80 -e BACKEND_HOST=<naive-admin-go 地址:端口> stander-web
```

nginx 配置见 `deploy/nginx.conf`：`/api/*` 去掉前缀后转发到 naive-admin-go。
