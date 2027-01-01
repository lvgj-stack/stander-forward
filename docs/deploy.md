# 构建与发布

## 镜像

```bash
docker build -t stander controller
docker build -t stander-web web
```

```
推送 main ──► GitHub Actions 按目录变化构建镜像（latest + sha-xxxxxxx，amd64 / arm64）
          ──► 测试环境每 2 分钟检查 latest，有变化自动滚动更新
          ──► 验证通过后，在 k8s-deploy 仓库把 stander/kustomization.yaml 的标签改成该 sha，kubectl apply -k stander
```

## agent release

推送 `v*` tag（如 `git tag v1.1.0 && git push origin v1.1.0`），`.github/workflows/release.yml` 会跑测试、
构建 `stander-linux-amd64` / `stander-linux-arm64`、生成 `sha256sums.txt`，连同 `install.sh` 发布到该 tag 的 release，并成为 latest。
节点如何安装 / 升级见 [agent.md](agent.md)。

## 自己部署要点

- 控制面的 `/api/v1` **没有登录鉴权**，直接信任请求头 `X-User-Id` / `X-Role-Id`，绝不能暴露到公网。公网只放行 agent 用的
  `POST /api/v1/node?Action=RegisterNode`、`POST /api/v1/data?Action=ReportNetworkTraffic` / `ReportStats` 和
  `GET /api/v1/agent/ws`（agent 常驻 WebSocket，控制面按 `X-Key` 鉴权）；用一个反向代理做白名单，并把查询参数改写成固定值，
  防止重复参数或编码参数绕过检查。其余请求一律 403。
- 再加一道：设置 `STANDER_INTERNAL_TOKEN`，控制面会要求其余 `/api/v1` 请求带 `X-Internal-Token`（见 `controller/pkg/api/auth.go`）。
- 前端走控制台接口（`/api/{auth,user,role,stander}`，JWT 鉴权，`JWT_SIGNING_KEY` 用随机值），web 镜像的 nginx 已拒绝 `/api/api/*`。
- 控制面只能单副本运行（验证码存在进程内存里）。

## 登录人机验证（Cloudflare Turnstile）

默认登录用图片验证码。改用 Turnstile：

1. Cloudflare 控制台 → Turnstile → 添加组件，模式选 Managed，主机名填控制台的域名。
2. 给控制面设置三个环境变量并重启：
   - `STANDER_TURNSTILE_SITE_KEY`：站点密钥（公开值）
   - `STANDER_TURNSTILE_SECRET_KEY`：服务端密钥
   - `STANDER_TURNSTILE_HOSTNAMES`：访问控制台用的域名，逗号分隔（如 `sf.example.com`）。从列表外的域名登录会被拒绝；生产环境不要写 `localhost`

   三个都设置才生效，启动日志会出现「控制台登录使用 Cloudflare Turnstile 人机验证」。

- **先升级 web 镜像，再设置密钥**：旧版页面没有 Turnstile 组件，配了密钥后无法登录。
- 控制面要能访问 `challenges.cloudflare.com`。访问不到时没人能新登录（已登录的不受影响）。
- 回退：删掉这些环境变量并重启控制面，恢复图片验证码。

## 域名管理与 DNS

控制面启动时会自动创建 `domains` 表。超级管理员打开「转发 → 域名管理」，添加已有域名，选择「仅查询」即可通过控制面所在主机的解析器查询 DNS。主机记录填 `@` 表示根域，填 `edge` 表示 `edge.example.com`。查询结果受该解析器缓存和所在网络影响。

### 接入 Cloudflare

1. 创建范围限定到目标区域的 API 令牌，授予区域读取（Zone Read）和 DNS 编辑（DNS Write）权限。
2. 将令牌作为环境变量 `STANDER_CLOUDFLARE_API_TOKEN` 注入控制面并重启。令牌仅由控制面读取，各超级管理员共享其授权范围。
3. 添加或编辑域名时选择「Cloudflare」。填写已有区域的完整名称，如 `example.com`。控制面会查找唯一同名区域并保存区域 ID。
4. 打开「解析记录」添加、编辑或删除记录。A / AAAA 可从入口节点填入当前地址，节点换 IP 后需更新记录。普通 TCP / UDP 端口转发使用「仅 DNS」，客户端用域名和规则的监听端口连接。TTL 选择自动或填写 60–86400 秒。

「移除」清理本地登记，重新添加后可再次读取服务商记录。「删除线上记录」会直接调用 Cloudflare 删除该条记录。

### 边缘 Nginx

超级管理员可以从域名行的「Nginx」进入配置页，也可直接打开「转发 → Nginx 配置」。接入条件、读写范围、预检与回滚见 [Nginx 接入指南](nginx/README.md)。

## 部署清单

作者自己的生产 / 测试环境清单、MySQL 备份、监控、边缘入口在私有仓库 k8s-deploy（`~/code/k8s-deploy`，2026-12 从本仓库
`deploy/` 移出，历史已保留在那边）。

## 仓库历史

本仓库由三个仓库合并而来，原提交历史均已保留：

- `controller/`：原 stander-forward（即本仓库）
- `admin/`：原 [lvgj-stack/naive-admin-go](https://github.com/lvgj-stack/naive-admin-go)（已归档），已合并进控制面（`controller/pkg/console`，见 [spec 0003](../specs/0003-merge-admin-into-controller.md)）
- `web/`：原 [lvgj-stack/stander-web](https://github.com/lvgj-stack/stander-web)（已归档）

README 中的架构图源文件在 [`diagrams/`](diagrams)（`*.html`，浅色 / 深色各一份），SVG 由其导出；
横幅在 [`assets/readme/`](assets/readme)，截图由 `web` 的 mock 后端生成（见 [development.md](development.md#跑起来)）。
